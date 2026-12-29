-- mpvhub/smart-pause — Minimize/unfocus auto-pause & resume for vanilla mpv (>= 0.37).
-- Pure Lua L2 plugin: video-track guard (ignores album art) + strict user-pause state machine.

local mp = require 'mp'
local options = require 'mp.options'

local opts = {
    enabled = true,
    pause_on_minimize = true,
    pause_on_unfocus = false,
    auto_resume = true,
    video_only = true,
    resume_delay_ms = 150,
    show_osd = true,
    osd_language = "auto", -- auto | zh-CN | en
    osd_color = "#60A5FA",
}

local PENDING_PAUSE_TIMEOUT_SEC = 1.0

local mpvhub_locale = ""
local is_minimized = false
local is_focused = true
local focused_observed = false
local auto_paused = false
local expected_pause_target = nil
local expected_pause_deadline = 0
local resume_timer = nil

local MESSAGES = {
    ["zh-CN"] = {
        toggle_on = "智能自动暂停：已开启",
        toggle_off = "智能自动暂停：已关闭",
    },
    ["en"] = {
        toggle_on = "Smart Pause: ON",
        toggle_off = "Smart Pause: OFF",
    },
}

local function normalize_lang(raw)
    if type(raw) ~= "string" then return nil end
    local low = raw:gsub("^%s+", ""):gsub("%s+$", ""):lower()
    if low == "" then return nil end
    if low:sub(1, 2) == "zh" then return "zh-CN" end
    if low:sub(1, 2) == "en" then return "en" end
    return nil
end

local function resolve_lang()
    local pref = tostring(opts.osd_language or "auto"):gsub("^%s+", ""):gsub("%s+$", "")
    local low = pref:lower()
    if low ~= "" and low ~= "auto" then
        return normalize_lang(pref) or "en"
    end
    local live = mpvhub_locale
    if type(live) ~= "string" or live == "" then
        live = mp.get_property_native("user-data/mpvhub-locale")
    end
    return normalize_lang(live) or "en"
end

local function tr(key)
    local lang = resolve_lang()
    return (MESSAGES[lang] and MESSAGES[lang][key]) or MESSAGES["en"][key] or key
end

local function osd_colored(msg, dur)
    if not opts.show_osd then return end
    local hex = tostring(opts.osd_color or ""):gsub("^#", "")
    if #hex == 6 and hex:match("^[0-9a-fA-F]+$") then
        local bgr = hex:sub(5, 6) .. hex:sub(3, 4) .. hex:sub(1, 2)
        local p0 = mp.get_property("osd-ass-cc/0") or ""
        local p1 = mp.get_property("osd-ass-cc/1") or ""
        if p0 ~= "" then
            mp.osd_message(p0 .. "{\\c&H" .. bgr .. "&}" .. msg .. p1, dur or 1.5)
            return
        end
    end
    mp.osd_message(msg, dur or 1.5)
end

local function publish_state()
    mp.set_property("user-data/mpvhub-smart-pause-enabled", opts.enabled and "yes" or "no")
    mp.set_property("user-data/mpvhub-smart-pause-auto-paused", auto_paused and "yes" or "no")
end

local function cancel_resume_timer()
    if resume_timer then
        resume_timer:kill()
        resume_timer = nil
    end
end

local function has_real_video()
    local vid = mp.get_property("vid")
    if not vid or vid == "no" or vid == "" then
        return false
    end
    local tracks = mp.get_property_native("track-list")
    if type(tracks) ~= "table" then
        return true
    end
    for _, t in ipairs(tracks) do
        if t.type == "video" and t.selected then
            if t.albumart then
                return false
            end
            return true
        end
    end
    return false
end

local function should_auto_pause()
    if not opts.enabled then return false end
    if opts.pause_on_minimize and is_minimized then return true end
    if opts.pause_on_unfocus and not is_focused then return true end
    return false
end

local function clear_expected_pause()
    expected_pause_target = nil
    expected_pause_deadline = 0
end

local function set_pause_internal(val)
    local cur = mp.get_property_bool("pause", false)
    if cur == val then
        return true
    end
    expected_pause_target = val
    expected_pause_deadline = mp.get_time() + PENDING_PAUSE_TIMEOUT_SEC
    local ok = mp.set_property_bool("pause", val)
    if not ok then
        clear_expected_pause()
        return false
    end
    return true
end

local function evaluate()
    if should_auto_pause() then
        cancel_resume_timer()
        -- Never touch playback if no file is loaded or user already paused manually.
        local path = mp.get_property("path")
        if not path or path == "" then return end
        if opts.video_only and not has_real_video() then return end
        if mp.get_property_bool("eof-reached", false) then return end
        if not mp.get_property_bool("pause", false) then
            if set_pause_internal(true) then
                auto_paused = true
                publish_state()
            end
        end
    else
        if not auto_paused then return end
        if not opts.enabled or not opts.auto_resume then
            auto_paused = false
            publish_state()
            return
        end
        cancel_resume_timer()
        local delay = math.max(0, math.min(2000, tonumber(opts.resume_delay_ms) or 150)) / 1000.0
        local function do_resume()
            resume_timer = nil
            if auto_paused and not should_auto_pause() then
                auto_paused = false
                set_pause_internal(false)
                publish_state()
            end
        end
        if delay <= 0 then
            do_resume()
        else
            resume_timer = mp.add_timeout(delay, do_resume)
        end
    end
end

local function on_focused_change(_, val)
    if val == nil then return end
    is_focused = (val == true)
    evaluate()
end

local function sync_focus_observer()
    if opts.pause_on_unfocus and not focused_observed then
        focused_observed = true
        local cur = mp.get_property_bool("focused")
        if cur ~= nil then
            is_focused = cur
        else
            is_focused = true
        end
        mp.observe_property("focused", "bool", on_focused_change)
    elseif not opts.pause_on_unfocus and focused_observed then
        mp.unobserve_property(on_focused_change)
        focused_observed = false
        is_focused = true
    end
end

local function on_opts_update()
    opts.resume_delay_ms = math.max(0, math.min(2000, tonumber(opts.resume_delay_ms) or 150))
    sync_focus_observer()
    if not opts.enabled then
        cancel_resume_timer()
        clear_expected_pause()
        auto_paused = false
    else
        evaluate()
    end
    publish_state()
end

do
    local init_loc = mp.get_property_native("user-data/mpvhub-locale")
    if type(init_loc) == "string" then
        mpvhub_locale = init_loc
    end
end

mp.observe_property("user-data/mpvhub-locale", "native", function(_, val)
    mpvhub_locale = (type(val) == "string") and val or ""
end)

mp.observe_property("pause", "bool", function(_, paused)
    if expected_pause_target ~= nil then
        local now = mp.get_time()
        if now <= expected_pause_deadline then
            if paused == expected_pause_target then
                clear_expected_pause()
                return
            end
            -- Ignore stale pre-transition events if live pause still matches our pending target.
            if mp.get_property_bool("pause", false) == expected_pause_target then
                return
            end
        end
        clear_expected_pause()
    end
    -- Any manual pause/unpause invalidates our auto_paused ownership so we never override user intent.
    if auto_paused then
        cancel_resume_timer()
        auto_paused = false
        publish_state()
    end
end)

options.read_options(opts, "smart_pause", on_opts_update)
sync_focus_observer()

mp.observe_property("window-minimized", "bool", function(_, val)
    is_minimized = (val == true)
    evaluate()
end)

mp.register_event("start-file", function()
    cancel_resume_timer()
    clear_expected_pause()
    auto_paused = false
    publish_state()
end)

mp.register_event("end-file", function()
    cancel_resume_timer()
    clear_expected_pause()
    auto_paused = false
    publish_state()
end)

mp.register_script_message("mpvhub-smart-pause-toggle", function()
    opts.enabled = not opts.enabled
    if not opts.enabled then
        cancel_resume_timer()
        clear_expected_pause()
        auto_paused = false
    end
    publish_state()
    osd_colored(tr(opts.enabled and "toggle_on" or "toggle_off"), 1.5)
end)

publish_state()
