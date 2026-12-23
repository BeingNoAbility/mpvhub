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
    osd_color = "#60A5FA",
}

local is_minimized = false
local is_focused = true
local auto_paused = false
local internal_pause_op = false
local resume_timer = nil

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

local function set_pause_internal(val)
    internal_pause_op = true
    mp.set_property_bool("pause", val)
    internal_pause_op = false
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
            auto_paused = true
            set_pause_internal(true)
            publish_state()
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

local function on_opts_update()
    if not opts.enabled then
        cancel_resume_timer()
        auto_paused = false
    end
    publish_state()
end

options.read_options(opts, "smart_pause", on_opts_update)

mp.observe_property("window-minimized", "bool", function(_, val)
    is_minimized = (val == true)
    evaluate()
end)

mp.observe_property("focused", "bool", function(_, val)
    if val == nil then return end
    is_focused = (val == true)
    evaluate()
end)

mp.observe_property("pause", "bool", function(_, paused)
    if internal_pause_op then return end
    -- Any manual pause/unpause invalidates our auto_paused ownership so we never override user intent.
    if auto_paused then
        cancel_resume_timer()
        auto_paused = false
        publish_state()
    end
end)

mp.register_event("start-file", function()
    cancel_resume_timer()
    auto_paused = false
    publish_state()
end)

mp.register_event("end-file", function()
    cancel_resume_timer()
    auto_paused = false
    publish_state()
end)

mp.register_script_message("mpvhub-smart-pause-toggle", function()
    opts.enabled = not opts.enabled
    if not opts.enabled then
        cancel_resume_timer()
        auto_paused = false
    end
    publish_state()
    osd_colored("Smart Pause: " .. (opts.enabled and "ON" or "OFF"), 1.5)
end)

publish_state()
