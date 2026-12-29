-- mpvhub/stream-reload — Automatic backoff stream reconnect & position resume for vanilla mpv (>= 0.37).
-- Pure Lua L2 plugin: zero subprocesses, bounded retries, safe against local EOF false triggers.

local mp = require 'mp'
local options = require 'mp.options'

local opts = {
    enabled = true,
    stall_timeout_sec = 10,
    reload_on_premature_eof = true,
    max_retries = 5,
    retry_delay_sec = 2,
    show_osd = true,
    osd_language = "auto", -- auto | zh-CN | en
    osd_color = "#34D399",
}

local EOF_SAFETY_MARGIN_SEC = 5.0
local HEALTHY_RESET_ADVANCE_SEC = 3.0
local MAX_BACKOFF_SEC = 30.0

local NETWORK_SCHEMES = {
    "^https?://",
    "^smb://",
    "^davs?://",
    "^webdavs?://",
    "^ftps?://",
    "^sftp://",
    "^rtsps?://",
    "^rtmps?://",
    "^mms[ht]?://",
    "^hls%+",
    "^edl://",
    "^udp://",
    "^tcp://",
}

local mpvhub_locale = ""
local current_path = ""
local current_is_network = false
local last_pos = 0
local last_duration = 0
local healthy_anchor_pos = nil
local healthy_anchor_wall = nil
local prev_healthy_pos = nil
local prev_healthy_wall = nil

local retry_count = 0
local reloading_path = nil
local pending_seek_pos = nil
local pending_unpause = false
local saved_resume_path = nil
local saved_resume_pos = nil
local saved_duration = 0
local awaiting_seek_settle = false
local seek_in_flight = false
local reconnect_seek_target = nil
local saw_reconnect_seek_event = false
local status = "idle" -- idle | stalled | reconnecting | exhausted

local stall_timer = nil
local retry_timer = nil

local MESSAGES = {
    ["zh-CN"] = {
        reloading = "正在重新加载当前媒体流...",
        exhausted = "断流重连已停止（已达最大重试 %d/%d 次）",
        reconnecting = "媒体流%s — %.1f 秒后重连（%d/%d）",
        reason_stalled = "缓冲卡顿",
        reason_dropped = "异常中断",
        reason_disconnected = "连接断开",
        reason_error = "读取出错",
        no_media = "当前没有可重连的媒体",
        toggle_on = "断流自动重连：已开启",
        toggle_off = "断流自动重连：已关闭",
    },
    ["en"] = {
        reloading = "Reloading stream...",
        exhausted = "Stream reconnect stopped (%d/%d retries)",
        reconnecting = "Stream %s — reconnecting in %.1fs (%d/%d)",
        reason_stalled = "stalled",
        reason_dropped = "dropped",
        reason_disconnected = "disconnected",
        reason_error = "error",
        no_media = "No active media to reload",
        toggle_on = "Stream Auto-Reconnect: ON",
        toggle_off = "Stream Auto-Reconnect: OFF",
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
    if not opts.show_osd then return end
    local hex = tostring(opts.osd_color or ""):gsub("^#", "")
    if #hex == 6 and hex:match("^[0-9a-fA-F]+$") then
        local bgr = hex:sub(5, 6) .. hex:sub(3, 4) .. hex:sub(1, 2)
        local p0 = mp.get_property("osd-ass-cc/0") or ""
        local p1 = mp.get_property("osd-ass-cc/1") or ""
        if p0 ~= "" then
            mp.osd_message(p0 .. "{\\c&H" .. bgr .. "&}" .. msg .. p1, dur or 2.5)
            return
        end
    end
    mp.osd_message(msg, dur or 2.5)
end

local function publish_state()
    mp.set_property("user-data/mpvhub-stream-reload-enabled", opts.enabled and "yes" or "no")
    mp.set_property("user-data/mpvhub-stream-reload-retries", tostring(retry_count))
    mp.set_property("user-data/mpvhub-stream-reload-status", status)
end

local function cancel_stall_timer()
    if stall_timer then
        stall_timer:kill()
        stall_timer = nil
    end
end

local function cancel_retry_timer()
    if retry_timer then
        retry_timer:kill()
        retry_timer = nil
    end
end

local function is_network_path(path)
    if type(path) ~= "string" or path == "" then
        return false
    end
    local low = path:lower()
    for _, pat in ipairs(NETWORK_SCHEMES) do
        if low:match(pat) then
            return true
        end
    end
    return false
end

local function detect_network()
    if mp.get_property_bool("demuxer-via-network", false) then
        return true
    end
    return is_network_path(current_path)
end

local function reset_healthy_anchor()
    healthy_anchor_pos = nil
    healthy_anchor_wall = nil
    prev_healthy_pos = nil
    prev_healthy_wall = nil
end

local function clear_saved_resume()
    saved_resume_path = nil
    saved_resume_pos = nil
    saved_duration = 0
end

local function execute_reload(target_path, resume_pos, is_manual, unpause_on_load)
    if not target_path or target_path == "" then
        return
    end
    reloading_path = target_path
    if resume_pos and resume_pos > 0.5 then
        pending_seek_pos = resume_pos
    else
        pending_seek_pos = nil
    end
    pending_unpause = (unpause_on_load == true)
    awaiting_seek_settle = true
    seek_in_flight = false
    reconnect_seek_target = nil
    saw_reconnect_seek_event = false
    reset_healthy_anchor()
    -- Use 2-arg `loadfile <path> replace` + seek on `file-loaded` for 100% mpv 0.37 & 0.38+ compatibility.
    mp.commandv("loadfile", target_path, "replace")
    if is_manual then
        osd_colored(tr("reloading"), 2.0)
    end
end

local function schedule_reconnect(reason)
    if not opts.enabled then return end
    if not current_is_network or current_path == "" then return end
    if retry_timer then return end -- Already scheduled

    local max_r = math.max(1, math.floor(tonumber(opts.max_retries) or 5))
    if retry_count >= max_r then
        status = "exhausted"
        publish_state()
        osd_colored(tr("exhausted", retry_count, max_r), 3.0)
        return
    end

    retry_count = retry_count + 1
    local base_delay = math.max(1, tonumber(opts.retry_delay_sec) or 2)
    local delay = math.min(MAX_BACKOFF_SEC, base_delay * (1.5 ^ (retry_count - 1)))
    local target_path = current_path

    -- Update saved resume position only when live playback had settled, otherwise preserve
    -- the prior saved_resume_pos/saved_duration across retry #2+ failures before file-loaded.
    local eff_dur = (last_duration > 0) and last_duration or ((saved_resume_path == target_path) and saved_duration or 0)
    if not awaiting_seek_settle and eff_dur > 0 and last_pos > 0.5 then
        saved_resume_path = target_path
        saved_resume_pos = last_pos
        saved_duration = eff_dur
    elseif saved_resume_path ~= target_path then
        if eff_dur > 0 and last_pos > 0.5 then
            saved_resume_path = target_path
            saved_resume_pos = last_pos
            saved_duration = eff_dur
        else
            clear_saved_resume()
        end
    elseif last_duration > 0 then
        saved_duration = last_duration
    end

    local resume_pos = nil
    if saved_resume_path == target_path and saved_duration > 0 and saved_resume_pos and saved_resume_pos > 0.5 then
        resume_pos = saved_resume_pos
    end

    status = "reconnecting"
    publish_state()
    local reason_label = tr("reason_" .. tostring(reason or "error"))
    osd_colored(
        tr("reconnecting", reason_label, delay, retry_count, max_r),
        math.max(2.0, delay)
    )

    retry_timer = mp.add_timeout(delay, function()
        retry_timer = nil
        if not opts.enabled then
            status = "idle"
            publish_state()
            return
        end
        execute_reload(target_path, resume_pos, false, true)
    end)
end

local function on_paused_for_cache(_, stalled)
    cancel_stall_timer()
    if not opts.enabled or not current_is_network then
        return
    end
    if stalled == true then
        if mp.get_property_bool("pause", false) then
            return
        end
        status = "stalled"
        publish_state()
        local timeout = math.max(3, tonumber(opts.stall_timeout_sec) or 10)
        stall_timer = mp.add_timeout(timeout, function()
            stall_timer = nil
            if mp.get_property_bool("paused-for-cache", false) and not mp.get_property_bool("pause", false) then
                schedule_reconnect("stalled")
            end
        end)
    else
        if status == "stalled" then
            status = "idle"
            publish_state()
        end
    end
end

local function on_eof_reached(_, eof)
    if eof ~= true then return end
    if not opts.enabled or not opts.reload_on_premature_eof then return end
    if not current_is_network then return end

    local eff_dur = (last_duration > 0) and last_duration or ((saved_resume_path == current_path) and saved_duration or 0)
    local eff_pos = (last_pos > 0.5) and last_pos or ((awaiting_seek_settle and saved_resume_path == current_path and saved_resume_pos) or 0)
    if eff_dur > 0 then
        -- Never reload if playback genuinely reached the end of the file.
        if eff_pos <= 0 or eff_pos >= (eff_dur - EOF_SAFETY_MARGIN_SEC) then
            return
        end
        schedule_reconnect("dropped")
    elseif last_pos > 1.0 then
        -- Live stream with unknown duration stopped unexpectedly.
        schedule_reconnect("disconnected")
    end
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

mp.observe_property("seeking", "bool", function(_, is_seeking)
    if is_seeking == true then
        seek_in_flight = true
        if reconnect_seek_target ~= nil then
            saw_reconnect_seek_event = true
        end
        reset_healthy_anchor()
    end
end)

mp.observe_property("time-pos", "number", function(_, pos)
    if type(pos) ~= "number" or pos < 0 then return end
    last_pos = pos
    if retry_count <= 0 then return end
    if awaiting_seek_settle or seek_in_flight then return end
    if mp.get_property_bool("seeking", false) then return end
    if mp.get_property_bool("paused-for-cache", false) then return end
    if mp.get_property_bool("pause", false) then return end

    local now = mp.get_time()
    local speed = math.max(0.25, tonumber(mp.get_property_number("speed")) or 1.0)
    if healthy_anchor_pos == nil then
        healthy_anchor_pos = pos
        healthy_anchor_wall = now
        prev_healthy_pos = pos
        prev_healthy_wall = now
        return
    end

    local step_pos = pos - prev_healthy_pos
    local step_wall = math.max(0, now - prev_healthy_wall)
    -- Any backward jump or sudden discontinuity (unnoticed seek) re-anchors healthy tracking.
    if step_pos < -0.1 or step_pos > math.max(1.5, step_wall * speed * 2.0 + 0.5) then
        healthy_anchor_pos = pos
        healthy_anchor_wall = now
        prev_healthy_pos = pos
        prev_healthy_wall = now
        return
    end

    prev_healthy_pos = pos
    prev_healthy_wall = now

    local advance = pos - healthy_anchor_pos
    local elapsed_wall = now - healthy_anchor_wall
    local min_wall = (HEALTHY_RESET_ADVANCE_SEC / speed) * 0.5
    if advance >= HEALTHY_RESET_ADVANCE_SEC and elapsed_wall >= min_wall then
        retry_count = 0
        reset_healthy_anchor()
        clear_saved_resume()
        if status ~= "idle" then
            status = "idle"
        end
        publish_state()
    end
end)

mp.observe_property("duration", "number", function(_, dur)
    if type(dur) == "number" and dur > 0 then
        last_duration = dur
    end
end)

mp.observe_property("demuxer-via-network", "bool", function(_, via_net)
    if via_net == true then
        current_is_network = true
    end
end)

mp.observe_property("paused-for-cache", "bool", on_paused_for_cache)
mp.observe_property("eof-reached", "bool", on_eof_reached)

mp.register_event("seek", function()
    seek_in_flight = true
    if reconnect_seek_target ~= nil then
        saw_reconnect_seek_event = true
    end
    reset_healthy_anchor()
end)

mp.register_event("playback-restart", function()
    if mp.get_property_bool("seeking", false) then
        return
    end
    if reconnect_seek_target ~= nil and not saw_reconnect_seek_event then
        local cur_pos = mp.get_property_number("time-pos")
        if type(cur_pos) == "number" and reconnect_seek_target >= 2.0 and cur_pos < (reconnect_seek_target - 2.0) then
            -- Pre-seek initial playback-restart before our pending reconnect seek completes.
            return
        end
    end
    reconnect_seek_target = nil
    saw_reconnect_seek_event = false
    seek_in_flight = false
    awaiting_seek_settle = false
    reset_healthy_anchor()
end)

mp.register_event("start-file", function()
    cancel_stall_timer()
    local new_path = mp.get_property("path") or ""
    if reloading_path ~= nil and new_path == reloading_path then
        -- Expected reload of the same stream: keep retry_count, pending_seek_pos, and saved_resume_*.
        reloading_path = nil
        awaiting_seek_settle = true
        seek_in_flight = false
        reconnect_seek_target = nil
        saw_reconnect_seek_event = false
    else
        -- User switched to another file: reset everything cleanly.
        cancel_retry_timer()
        retry_count = 0
        pending_seek_pos = nil
        pending_unpause = false
        reloading_path = nil
        clear_saved_resume()
        awaiting_seek_settle = false
        seek_in_flight = false
        reconnect_seek_target = nil
        saw_reconnect_seek_event = false
        status = "idle"
    end
    current_path = new_path
    current_is_network = is_network_path(new_path)
    last_pos = 0
    last_duration = 0
    reset_healthy_anchor()
    publish_state()
end)

mp.register_event("file-loaded", function()
    current_is_network = detect_network()
    last_duration = mp.get_property_number("duration") or 0
    if last_duration > 0 and saved_resume_path == current_path then
        saved_duration = last_duration
    end
    if pending_seek_pos ~= nil then
        local target = pending_seek_pos
        pending_seek_pos = nil
        local seekable = mp.get_property_bool("seekable", false)
        if seekable and (last_duration <= 0 or target < last_duration - 1.0) then
            awaiting_seek_settle = true
            seek_in_flight = true
            reconnect_seek_target = target
            saw_reconnect_seek_event = false
            reset_healthy_anchor()
            local ok = mp.set_property_number("time-pos", target)
            if ok == false then
                reconnect_seek_target = nil
                seek_in_flight = false
            end
        end
    end
    if pending_unpause then
        pending_unpause = false
        mp.set_property_bool("pause", false)
    end
    if status == "reconnecting" then
        status = "idle"
        publish_state()
    end
end)

mp.register_event("end-file", function(ev)
    cancel_stall_timer()
    if not ev then return end
    if ev.reason == "error" and opts.enabled and current_is_network and current_path ~= "" then
        schedule_reconnect("error")
    elseif ev.reason == "eof" and opts.enabled and opts.reload_on_premature_eof and current_is_network then
        local eff_dur = (last_duration > 0) and last_duration or ((saved_resume_path == current_path) and saved_duration or 0)
        local eff_pos = (last_pos > 0.5) and last_pos or ((awaiting_seek_settle and saved_resume_path == current_path and saved_resume_pos) or 0)
        if eff_dur > 0 and eff_pos > 0.5 and eff_pos < (eff_dur - EOF_SAFETY_MARGIN_SEC) then
            schedule_reconnect("dropped")
        elseif eff_dur <= 0 and last_pos > 1.0 then
            schedule_reconnect("disconnected")
        end
    end
end)

local function on_opts_update(changed)
    opts.stall_timeout_sec = math.max(3, math.min(60, tonumber(opts.stall_timeout_sec) or 10))
    opts.max_retries = math.max(1, math.min(20, math.floor(tonumber(opts.max_retries) or 5)))
    opts.retry_delay_sec = math.max(1, math.min(15, tonumber(opts.retry_delay_sec) or 2))
    if not opts.enabled then
        cancel_stall_timer()
        cancel_retry_timer()
        status = "idle"
    else
        if status == "exhausted" and retry_count < opts.max_retries then
            status = "idle"
        end
        if current_is_network and mp.get_property_bool("paused-for-cache", false) and not mp.get_property_bool("pause", false) then
            if not stall_timer or (changed and (changed.stall_timeout_sec or changed.enabled)) then
                on_paused_for_cache("paused-for-cache", true)
            end
        end
    end
    publish_state()
end

options.read_options(opts, "stream_reload", on_opts_update)
on_opts_update()

mp.register_script_message("mpvhub-stream-reload-now", function()
    local path = mp.get_property("path") or current_path
    if not path or path == "" then
        osd_colored(tr("no_media"), 1.5)
        return
    end
    cancel_stall_timer()
    cancel_retry_timer()
    retry_count = 0
    local pos = mp.get_property_number("time-pos") or last_pos or 0
    local dur = mp.get_property_number("duration") or last_duration or 0
    local resume_pos = (dur > 0 and pos > 0.5) and pos or nil
    if resume_pos then
        saved_resume_path = path
        saved_resume_pos = resume_pos
        saved_duration = dur
    else
        clear_saved_resume()
    end
    status = "reconnecting"
    publish_state()
    execute_reload(path, resume_pos, true)
end)

mp.register_script_message("mpvhub-stream-reload-toggle", function()
    opts.enabled = not opts.enabled
    if not opts.enabled then
        cancel_stall_timer()
        cancel_retry_timer()
        status = "idle"
    end
    publish_state()
    osd_colored(tr(opts.enabled and "toggle_on" or "toggle_off"), 1.5)
end)

publish_state()
