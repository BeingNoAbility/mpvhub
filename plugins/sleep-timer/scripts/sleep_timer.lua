-- mpvhub/sleep-timer — Pure Lua L2 bedtime countdown & gentle fade-out plugin for mpv >= 0.37.
-- SAFETY: Strictly in-mpv actions only (pause or quit). NEVER invokes OS shutdown/sleep/subprocess.
-- Guarantees automatic volume restoration when cancelled, resumed after faded pause, or switching files.

local mp = require 'mp'
local options = require 'mp.options'

local TICK_SEC = 0.25

local opts = {
    default_minutes = 30,
    presets_minutes = "15,30,45,60",
    fade_seconds = 15,
    finish_action = "pause", -- pause | quit
    show_countdown_osd = true,
    osd_language = "auto",   -- auto | zh-CN | en
    osd_color = "#B39DDB",
}

local mpvhub_locale = ""
local cached_presets = { 15, 30, 45, 60 }

local state = {
    mode = "off",                -- off | countdown | eof | faded_paused
    preset_index = 0,            -- 0 means off / custom
    end_time = 0,                -- monotonic mp.get_time() target for countdown
    total_sec = 0,               -- initial countdown length (for clamping fade window)
    tick_timer = nil,
    fading = false,
    fade_window_sec = 0,
    saved_volume = nil,          -- original volume before fade began
    last_fade_volume = nil,      -- last volume value we wrote during fade
    notified_one_min = false,
    notified_fade = false,
    prev_keep_open = nil,        -- restored if eof mode is cancelled
    triggered_pause = false,     -- true when waiting for user resume to restore volume
}

local MESSAGES = {
    ["zh-CN"] = {
        started_min = "睡前定时：%d 分钟后%s",
        started_sec = "睡前定时：%d 秒后%s",
        action_pause = "渐弱暂停",
        action_quit = "渐弱退出",
        eof_on = "睡前定时：播完当前集后自动停止",
        eof_no_file = "当前未加载影片，无法开启播完本集停止",
        cancelled = "已取消睡前定时",
        cancelled_restored = "已取消睡前定时（已恢复原音量 %d%%）",
        one_min_left = "睡前定时：剩余约 1 分钟",
        fading_now = "睡前定时即将到期，正在渐弱音量...",
        finished_pause = "睡前定时已到，已暂停播放（继续播放将自动恢复原音量）",
        volume_restored = "睡前定时：已自动恢复原音量 %d%%",
        status_off = "睡前定时：未开启",
        status_eof = "睡前定时：播完当前集后停止",
        status_rem = "睡前定时：剩余 %d 分 %02d 秒",
    },
    ["en"] = {
        started_min = "Sleep Timer: %s in %d min",
        started_sec = "Sleep Timer: %s in %d sec",
        action_pause = "fade & pause",
        action_quit = "fade & close",
        eof_on = "Sleep Timer: will stop after current episode",
        eof_no_file = "No video loaded for end-of-episode mode",
        cancelled = "Sleep Timer cancelled",
        cancelled_restored = "Sleep Timer cancelled (volume restored to %d%%)",
        one_min_left = "Sleep Timer: ~1 minute remaining",
        fading_now = "Sleep Timer ending soon, fading volume...",
        finished_pause = "Sleep Timer ended — paused (volume restores on resume)",
        volume_restored = "Sleep Timer: restored volume to %d%%",
        status_off = "Sleep Timer: Off",
        status_eof = "Sleep Timer: Stop after current episode",
        status_rem = "Sleep Timer: %d:%02d remaining",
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

local function tr(key, ...)
    local lang = resolve_lang()
    local tpl = (MESSAGES[lang] and MESSAGES[lang][key]) or MESSAGES["en"][key] or key
    if select("#", ...) > 0 then
        return string.format(tpl, ...)
    end
    return tpl
end

local function osd_colored(msg, dur)
    local hex = tostring(opts.osd_color or ""):gsub("^#", "")
    if #hex == 6 and hex:match("^[0-9a-fA-F]+$") then
        local bgr = hex:sub(5, 6) .. hex:sub(3, 4) .. hex:sub(1, 2)
        local p0 = mp.get_property("osd-ass-cc/0") or ""
        local p1 = mp.get_property("osd-ass-cc/1") or ""
        if p0 ~= "" then
            mp.osd_message(p0 .. "{\\c&H" .. bgr .. "&}" .. msg .. p1, dur or 2.2)
            return
        end
    end
    mp.osd_message(msg, dur or 2.2)
end

local function clamp(val, lo, hi)
    if val < lo then return lo end
    if val > hi then return hi end
    return val
end

local function normalize_finish_action(v)
    local low = tostring(v or "pause"):gsub("^%s+", ""):gsub("%s+$", ""):lower()
    if low == "quit" then
        return "quit"
    end
    return "pause"
end

local function parse_presets()
    local list = {}
    for tok in string.gmatch(tostring(opts.presets_minutes or "15,30,45,60"), "[^,;]+") do
        local n = tonumber((tok:gsub("^%s+", ""):gsub("%s+$", "")))
        if n and n > 0 then
            table.insert(list, n)
        end
    end
    if #list == 0 then
        return { 15, 30, 45, 60 }
    end
    return list
end

local function stop_tick_timer()
    if state.tick_timer then
        state.tick_timer:kill()
        state.tick_timer = nil
    end
end

local function restore_keep_open()
    if state.prev_keep_open ~= nil then
        pcall(mp.set_property, "file-local-options/keep-open", state.prev_keep_open)
        state.prev_keep_open = nil
    end
end

local function restore_volume_if_needed(force)
    if state.saved_volume == nil then
        return nil
    end
    local target = state.saved_volume
    local cur = mp.get_property_number("volume")
    local should_restore = force or state.last_fade_volume == nil or cur == nil
        or math.abs(cur - state.last_fade_volume) <= 2.5
    state.saved_volume = nil
    state.last_fade_volume = nil
    state.fading = false
    if should_restore then
        pcall(mp.set_property_number, "volume", target)
        return target
    end
    return nil
end

local function current_remaining_sec()
    if state.mode == "countdown" then
        return math.max(0, state.end_time - mp.get_time())
    elseif state.mode == "eof" then
        local rem = mp.get_property_number("playtime-remaining")
        if rem == nil then
            rem = mp.get_property_number("time-remaining")
        end
        if rem == nil then return nil end
        return math.max(0, rem)
    end
    return nil
end

local function publish_state()
    mp.set_property("user-data/mpvhub-sleep-timer-mode", state.mode)
    local rem = current_remaining_sec()
    mp.set_property("user-data/mpvhub-sleep-timer-remaining", rem and tostring(math.ceil(rem)) or "")
    mp.set_property("user-data/mpvhub-sleep-timer-fading", state.fading and "yes" or "no")
    mp.set_property(
        "user-data/mpvhub-sleep-timer-saved-volume",
        state.saved_volume and tostring(math.floor(state.saved_volume + 0.5)) or ""
    )
end

local function apply_fade_step(rem_sec, window_sec)
    if window_sec <= 0 then
        return
    end
    if not state.fading then
        state.fading = true
        state.fade_window_sec = window_sec
        if state.saved_volume == nil then
            state.saved_volume = mp.get_property_number("volume", 100)
        end
        if opts.show_countdown_osd and not state.notified_fade then
            state.notified_fade = true
            osd_colored(tr("fading_now"), 2.5)
        end
    end
    local base_vol = state.saved_volume or 100
    local ratio = clamp(rem_sec / math.max(0.1, state.fade_window_sec), 0, 1)
    local next_vol = math.floor(base_vol * ratio * 10 + 0.5) / 10
    state.last_fade_volume = next_vol
    pcall(mp.set_property_number, "volume", next_vol)
end

local function execute_finish()
    stop_tick_timer()
    local action = normalize_finish_action(opts.finish_action)
    if action == "quit" then
        -- Pause first to prevent any audio pop, restore saved volume cleanly, then quit mpv.
        pcall(mp.set_property_bool, "pause", true)
        restore_volume_if_needed(true)
        restore_keep_open()
        state.mode = "off"
        state.preset_index = 0
        state.triggered_pause = false
        publish_state()
        mp.command("quit")
        return
    end

    -- Default safe in-mpv pause action: keep saved_volume ready for automatic restoration on resume.
    if state.fading and state.saved_volume ~= nil then
        state.last_fade_volume = 0
        pcall(mp.set_property_number, "volume", 0)
    end
    pcall(mp.set_property_bool, "pause", true)
    restore_keep_open()
    state.fading = false
    state.preset_index = 0
    if state.saved_volume ~= nil then
        state.mode = "faded_paused"
        state.triggered_pause = true
    else
        state.mode = "off"
        state.triggered_pause = false
    end
    publish_state()
    osd_colored(tr("finished_pause"), 3.5)
end

local function on_tick()
    if state.mode == "countdown" then
        local rem = state.end_time - mp.get_time()
        if rem <= 0 then
            execute_finish()
            return
        end
        if opts.show_countdown_osd and not state.notified_one_min and state.total_sec > 75 and rem <= 60 and rem > 55 then
            state.notified_one_min = true
            osd_colored(tr("one_min_left"), 2.2)
        end
        local fade_sec = clamp(tonumber(opts.fade_seconds) or 15, 0, 60)
        local eff_fade = math.min(fade_sec, math.max(0, state.total_sec))
        if eff_fade > 0 and rem <= eff_fade then
            apply_fade_step(rem, eff_fade)
        elseif state.fading and (eff_fade <= 0 or rem > eff_fade + 1.0) then
            restore_volume_if_needed(true)
            state.notified_fade = false
        end
        publish_state()
    elseif state.mode == "eof" then
        if mp.get_property_bool("eof-reached", false) then
            execute_finish()
            return
        end
        local paused = mp.get_property_bool("pause", false)
        local rem = current_remaining_sec()
        if rem ~= nil then
            local fade_sec = clamp(tonumber(opts.fade_seconds) or 15, 0, 60)
            if not paused and fade_sec > 0 and rem <= fade_sec then
                apply_fade_step(rem, fade_sec)
            elseif state.fading and (fade_sec <= 0 or rem > fade_sec + 1.5) then
                -- User seeked backward out of the fade window (or disabled fade): restore original volume cleanly!
                restore_volume_if_needed(true)
                state.notified_fade = false
            end
        end
        publish_state()
    end
end

local function cancel_timer(show_osd)
    stop_tick_timer()
    restore_keep_open()
    local restored_vol = restore_volume_if_needed(true)
    local was_active = (state.mode ~= "off")
    state.mode = "off"
    state.preset_index = 0
    state.triggered_pause = false
    state.notified_one_min = false
    state.notified_fade = false
    publish_state()
    if show_osd then
        if restored_vol ~= nil then
            osd_colored(tr("cancelled_restored", math.floor(restored_vol + 0.5)), 2.2)
        elseif was_active then
            osd_colored(tr("cancelled"), 1.8)
        else
            osd_colored(tr("status_off"), 1.6)
        end
    end
end

local function start_countdown_minutes(minutes, preset_idx)
    -- Restore any previously faded volume before starting a fresh timer.
    stop_tick_timer()
    restore_keep_open()
    restore_volume_if_needed(true)

    local mins = tonumber(minutes)
    if not mins or mins <= 0 then
        cancel_timer(true)
        return
    end
    local sec = mins * 60.0
    state.mode = "countdown"
    state.preset_index = preset_idx or 0
    state.total_sec = sec
    state.end_time = mp.get_time() + sec
    state.fading = false
    state.notified_one_min = false
    state.notified_fade = false
    state.triggered_pause = false
    publish_state()

    state.tick_timer = mp.add_periodic_timer(TICK_SEC, on_tick)

    local act_label = (normalize_finish_action(opts.finish_action) == "quit")
        and tr("action_quit") or tr("action_pause")
    if resolve_lang() == "en" then
        if sec >= 60 and math.abs(mins - math.floor(mins + 0.5)) < 0.01 then
            osd_colored(tr("started_min", act_label, math.floor(mins + 0.5)), 2.2)
        else
            osd_colored(tr("started_sec", act_label, math.ceil(sec)), 2.2)
        end
    else
        if sec >= 60 and math.abs(mins - math.floor(mins + 0.5)) < 0.01 then
            osd_colored(tr("started_min", math.floor(mins + 0.5), act_label), 2.2)
        else
            osd_colored(tr("started_sec", math.ceil(sec), act_label), 2.2)
        end
    end
end

local function cycle_presets()
    local presets = (#cached_presets > 0) and cached_presets or parse_presets()
    local next_idx = state.preset_index + 1
    if state.mode == "eof" or state.mode == "faded_paused" then
        next_idx = 1
    end
    if next_idx > #presets then
        cancel_timer(true)
        return
    end
    start_countdown_minutes(presets[next_idx], next_idx)
end

local function toggle_eof_mode()
    if state.mode == "eof" then
        cancel_timer(true)
        return
    end
    local path = mp.get_property("path")
    if not path or path == "" then
        osd_colored(tr("eof_no_file"), 2.0)
        return
    end
    stop_tick_timer()
    restore_volume_if_needed(true)

    state.prev_keep_open = mp.get_property("keep-open", "no")
    pcall(mp.set_property, "file-local-options/keep-open", "always")

    state.mode = "eof"
    state.preset_index = 0
    state.fading = false
    state.notified_one_min = false
    state.notified_fade = false
    state.triggered_pause = false
    publish_state()

    state.tick_timer = mp.add_periodic_timer(TICK_SEC, on_tick)
    osd_colored(tr("eof_on"), 2.2)
end

local function show_status()
    if state.mode == "off" or state.mode == "faded_paused" then
        osd_colored(tr("status_off"), 1.8)
    elseif state.mode == "eof" then
        osd_colored(tr("status_eof"), 2.0)
    elseif state.mode == "countdown" then
        local rem = math.ceil(current_remaining_sec() or 0)
        local m = math.floor(rem / 60)
        local s = rem % 60
        osd_colored(tr("status_rem", m, s), 2.0)
    end
end

local function on_opts_update()
    opts.default_minutes = clamp(tonumber(opts.default_minutes) or 30, 1, 720)
    opts.fade_seconds = clamp(tonumber(opts.fade_seconds) or 15, 0, 60)
    opts.finish_action = normalize_finish_action(opts.finish_action)
    cached_presets = parse_presets()
    if state.preset_index > #cached_presets then
        state.preset_index = 0
    end
    if state.fading and opts.fade_seconds <= 0 then
        restore_volume_if_needed(true)
        state.notified_fade = false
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

options.read_options(opts, "sleep_timer", on_opts_update)
on_opts_update()

mp.observe_property("pause", "bool", function(_, paused)
    if paused == false and state.triggered_pause then
        state.triggered_pause = false
        restore_keep_open()
        local restored = restore_volume_if_needed(false)
        state.mode = "off"
        publish_state()
        if restored ~= nil then
            osd_colored(tr("volume_restored", math.floor(restored + 0.5)), 2.2)
        end
    end
end)

mp.observe_property("eof-reached", "bool", function(_, reached)
    if reached == true and state.mode == "eof" then
        execute_finish()
    end
end)

mp.register_event("start-file", function()
    if state.triggered_pause or state.mode == "faded_paused" then
        state.triggered_pause = false
        restore_keep_open()
        restore_volume_if_needed(false)
        state.mode = "off"
        publish_state()
    elseif state.mode == "eof" then
        -- User manually switched to another file while eof mode was armed:
        -- preserve prev_keep_open (capture baseline if unset) before re-arming keep-open=always.
        if state.prev_keep_open == nil then
            state.prev_keep_open = mp.get_property("keep-open", "no")
        end
        restore_volume_if_needed(true)
        state.notified_fade = false
        pcall(mp.set_property, "file-local-options/keep-open", "always")
        publish_state()
    end
end)

mp.register_event("end-file", function(ev)
    if state.mode == "eof" and ev and ev.reason == "eof" then
        execute_finish()
    end
end)

mp.register_event("shutdown", function()
    stop_tick_timer()
    restore_volume_if_needed(true)
end)

mp.register_script_message("mpvhub-sleep-timer-cycle", cycle_presets)
mp.register_script_message("mpvhub-sleep-timer-end-of-file", toggle_eof_mode)
mp.register_script_message("mpvhub-sleep-timer-cancel", function() cancel_timer(true) end)
mp.register_script_message("mpvhub-sleep-timer-status", show_status)
mp.register_script_message("mpvhub-sleep-timer-start", function(arg)
    if arg == nil or arg == "" then
        start_countdown_minutes(opts.default_minutes, 0)
        return
    end
    local low = tostring(arg):lower()
    if low == "eof" then
        toggle_eof_mode()
    elseif low == "off" or low == "cancel" or low == "0" then
        cancel_timer(true)
    else
        start_countdown_minutes(tonumber(arg), 0)
    end
end)

publish_state()
