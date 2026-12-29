-- mpvhub/auto-crop — Pure Lua L2 automatic black-bar detector & lossless cropper for mpv >= 0.37.
-- Uses a temporary named lavfi cropdetect filter (@mpvhub_auto_crop_detect), samples the union
-- bounding box across frames, removes the filter immediately after scanning (zero lingering overhead,
-- never clobbers user vf chains), and applies lossless VO-level `video-crop`.

local mp = require 'mp'
local options = require 'mp.options'

local DETECT_LABEL = "mpvhub_auto_crop_detect"
local SAMPLE_INTERVAL_SEC = 0.15

local opts = {
    auto_detect = false,
    detect_seconds = 1.5,
    detect_delay_sec = 1.0,
    black_limit = 24,
    round_pixels = 2,
    min_crop_percent = 2,
    max_crop_percent = 40,
    reset_on_file_change = true,
    osd_language = "auto", -- auto | zh-CN | en
    osd_color = "#64B5F6",
}

local mpvhub_locale = ""

local state = {
    status = "idle",      -- idle | scanning | cropped
    applied_crop = "",    -- geometry we applied, e.g. "1920x800+0+140"
    previous_crop = "",   -- user's prior video-crop before we cropped
    sample_timer = nil,
    delay_timer = nil,
    scan_deadline = 0,
    -- Union bounding box across all valid samples during a scan
    union_x1 = nil,
    union_y1 = nil,
    union_x2 = nil,
    union_y2 = nil,
    sample_count = 0,
    src_w = 0,
    src_h = 0,
    silent_scan = false,
    saved_hwdec = nil,
    temp_hwdec_swapped = false,
}

local MESSAGES = {
    ["zh-CN"] = {
        no_video = "当前没有可裁切的视频画面",
        paused = "播放已暂停，请恢复播放后再检测黑边",
        scanning = "正在检测黑边...",
        cancelled = "已取消黑边检测",
        no_bars = "未检测到明显黑边，保持原画面",
        hwdec_zero_copy = "零拷贝硬解模式下滤镜未收到帧，建议切换 hwdec=auto-copy 后重试",
        unsafe_crop = "画面偏暗或裁切过大，已跳过以防误裁",
        applied = "已去除黑边：%s（再按一次还原）",
        restored = "已还原原始无损画面",
        already_original = "当前已是原始画面",
        filter_failed = "黑边检测滤镜启动失败",
    },
    ["en"] = {
        no_video = "No video track available to crop",
        paused = "Playback is paused — unpause to detect black bars",
        scanning = "Detecting black bars...",
        cancelled = "Black-bar scan cancelled",
        no_bars = "No noticeable black bars found",
        hwdec_zero_copy = "No frames reached cropdetect under zero-copy hwdec; try hwdec=auto-copy",
        unsafe_crop = "Scene too dark or crop too aggressive; skipped safely",
        applied = "Black bars cropped: %s (press again to restore)",
        restored = "Restored original uncropped picture",
        already_original = "Already showing original picture",
        filter_failed = "Failed to start cropdetect filter",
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

local function publish_state()
    mp.set_property("user-data/mpvhub-auto-crop-state", state.status)
    mp.set_property("user-data/mpvhub-auto-crop-geometry", state.applied_crop or "")
end

local function clamp(val, lo, hi)
    if val < lo then return lo end
    if val > hi then return hi end
    return val
end

local function has_detect_filter()
    local vf = mp.get_property_native("vf")
    if type(vf) ~= "table" then return false end
    for _, entry in ipairs(vf) do
        if type(entry) == "table" and entry.label == DETECT_LABEL then
            return true
        end
    end
    return false
end

local function remove_detect_filter()
    if has_detect_filter() then
        mp.commandv("vf", "remove", "@" .. DETECT_LABEL)
    end
end

local function is_zero_copy_hwdec(cur)
    if type(cur) ~= "string" then return false end
    local low = cur:gsub("^%s+", ""):gsub("%s+$", ""):lower()
    if low == "" or low == "no" then return false end
    if low:sub(-5) == "-copy" then return false end
    return true
end

local function restore_temp_hwdec()
    if not state.temp_hwdec_swapped then
        return
    end
    local prev = state.saved_hwdec
    state.temp_hwdec_swapped = false
    state.saved_hwdec = nil
    if type(prev) == "string" and prev ~= "" and mp.get_property("hwdec", "") == "auto-copy" then
        pcall(mp.set_property, "hwdec", prev)
    end
end

local function stop_timers()
    if state.sample_timer then
        state.sample_timer:kill()
        state.sample_timer = nil
    end
    if state.delay_timer then
        state.delay_timer:kill()
        state.delay_timer = nil
    end
end

local function has_real_video()
    local vid = mp.get_property_native("vid")
    if not vid or vid == false then return false end
    local albumart = mp.get_property_bool("current-tracks/video/albumart", false)
    if albumart then return false end
    local w = mp.get_property_number("video-params/w", 0)
    local h = mp.get_property_number("video-params/h", 0)
    return w > 0 and h > 0
end

local function is_crop_currently_active()
    if state.status ~= "cropped" or state.applied_crop == "" then
        return false
    end
    local cur = mp.get_property("video-crop", "")
    return cur == state.applied_crop
end

local function align_even(val, step, round_up)
    step = math.max(2, math.floor(tonumber(step) or 2))
    if round_up then
        return math.ceil(val / step) * step
    end
    return math.floor(val / step) * step
end

local function finish_scan(cancelled)
    local still_zero_copy = is_zero_copy_hwdec(mp.get_property("hwdec-current", ""))
    stop_timers()
    remove_detect_filter()
    restore_temp_hwdec()

    if cancelled then
        state.status = is_crop_currently_active() and "cropped" or "idle"
        publish_state()
        if not state.silent_scan then
            osd_colored(tr("cancelled"), 1.6)
        end
        return
    end

    local src_w = state.src_w
    local src_h = state.src_h
    if state.sample_count == 0 or not state.union_x1 or src_w <= 0 or src_h <= 0 then
        state.status = "idle"
        publish_state()
        if not state.silent_scan then
            if state.sample_count == 0 and still_zero_copy then
                osd_colored(tr("hwdec_zero_copy"), 2.8)
            else
                osd_colored(tr("no_bars"), 2.0)
            end
        end
        return
    end

    local step = clamp(math.floor(tonumber(opts.round_pixels) or 2), 2, 16)
    local x1 = clamp(math.floor(state.union_x1), 0, src_w - 2)
    local y1 = clamp(math.floor(state.union_y1), 0, src_h - 2)
    local x2 = clamp(math.ceil(state.union_x2), x1 + 2, src_w)
    local y2 = clamp(math.ceil(state.union_y2), y1 + 2, src_h)

    -- Round outward so active pixels are never clipped inward, then clamp to frame bounds
    x1 = align_even(x1, step, false)
    y1 = align_even(y1, step, false)
    local w = math.min(src_w - x1, align_even(x2 - x1, step, true))
    local h = math.min(src_h - y1, align_even(y2 - y1, step, true))

    if w <= 0 or h <= 0 or x1 + w > src_w or y1 + h > src_h then
        state.status = "idle"
        publish_state()
        if not state.silent_scan then
            osd_colored(tr("no_bars"), 2.0)
        end
        return
    end

    local cut_w_pct = ((src_w - w) / src_w) * 100.0
    local cut_h_pct = ((src_h - h) / src_h) * 100.0
    local max_cut = math.max(cut_w_pct, cut_h_pct)
    local min_pct = clamp(tonumber(opts.min_crop_percent) or 2, 0.5, 30)
    local max_pct = clamp(tonumber(opts.max_crop_percent) or 40, 10, 75)

    if max_cut < min_pct then
        state.status = "idle"
        publish_state()
        if not state.silent_scan then
            osd_colored(tr("no_bars"), 2.0)
        end
        return
    end

    if cut_w_pct > max_pct or cut_h_pct > max_pct then
        state.status = "idle"
        publish_state()
        if not state.silent_scan then
            osd_colored(tr("unsafe_crop"), 2.5)
        end
        return
    end

    local geom = string.format("%dx%d+%d+%d", w, h, x1, y1)
    local prior_crop = mp.get_property("video-crop", "") or ""
    local call_ok, set_ok = pcall(mp.set_property, "video-crop", geom)
    if not (call_ok and set_ok) then
        state.status = "idle"
        publish_state()
        if not state.silent_scan then
            osd_colored(tr("filter_failed"), 2.2)
        end
        return
    end

    state.previous_crop = prior_crop
    state.applied_crop = geom
    state.status = "cropped"
    publish_state()
    osd_colored(tr("applied", geom), 2.5)
end

local function sample_cropdetect()
    if state.status ~= "scanning" then
        return
    end

    local meta = mp.get_property_native("vf-metadata/" .. DETECT_LABEL)
    if type(meta) == "table" then
        local w = tonumber(meta["lavfi.cropdetect.w"])
        local h = tonumber(meta["lavfi.cropdetect.h"])
        local x = tonumber(meta["lavfi.cropdetect.x"])
        local y = tonumber(meta["lavfi.cropdetect.y"])
        if w and h and x and y and w > 0 and h > 0 and x >= 0 and y >= 0 then
            local x2 = x + w
            local y2 = y + h
            if not state.union_x1 then
                state.union_x1, state.union_y1, state.union_x2, state.union_y2 = x, y, x2, y2
            else
                if x < state.union_x1 then state.union_x1 = x end
                if y < state.union_y1 then state.union_y1 = y end
                if x2 > state.union_x2 then state.union_x2 = x2 end
                if y2 > state.union_y2 then state.union_y2 = y2 end
            end
            state.sample_count = state.sample_count + 1
        end
    end

    if mp.get_time() >= state.scan_deadline then
        finish_scan(false)
    end
end

local function start_scan(silent)
    stop_timers()
    remove_detect_filter()

    if mp.get_property_bool("pause", false) then
        restore_temp_hwdec()
        state.status = is_crop_currently_active() and "cropped" or "idle"
        publish_state()
        if not silent then
            osd_colored(tr("paused"), 2.2)
        end
        return
    end

    if not has_real_video() then
        restore_temp_hwdec()
        state.status = "idle"
        publish_state()
        if not silent then
            osd_colored(tr("no_video"), 2.0)
        end
        return
    end

    -- Reset any crop we previously applied before measuring fresh frame dimensions
    if state.applied_crop ~= "" then
        if mp.get_property("video-crop", "") == state.applied_crop then
            pcall(mp.set_property, "video-crop", state.previous_crop or "")
        end
        state.applied_crop = ""
        state.previous_crop = ""
    end

    state.src_w = mp.get_property_number("video-params/w", 0)
    state.src_h = mp.get_property_number("video-params/h", 0)
    if state.src_w <= 0 or state.src_h <= 0 then
        restore_temp_hwdec()
        if not silent then
            osd_colored(tr("no_video"), 2.0)
        end
        return
    end

    -- lavfi=[cropdetect] is a CPU filter and receives 0 frames under zero-copy hwdec (e.g. hwdec=auto-safe / d3d11va).
    -- Temporarily switch to hwdec=auto-copy for the short scan window and restore the user's original hwdec right after.
    local extra_margin = 0
    if not state.temp_hwdec_swapped and is_zero_copy_hwdec(mp.get_property("hwdec-current", "")) then
        local orig_hwdec = mp.get_property("hwdec")
        if type(orig_hwdec) == "string" and orig_hwdec ~= "" and orig_hwdec ~= "auto-copy" then
            state.saved_hwdec = orig_hwdec
            state.temp_hwdec_swapped = true
            local call_ok, set_ok = pcall(mp.set_property, "hwdec", "auto-copy")
            if call_ok and set_ok then
                extra_margin = 0.45
            else
                state.temp_hwdec_swapped = false
                state.saved_hwdec = nil
            end
        end
    end

    local limit = clamp(math.floor(tonumber(opts.black_limit) or 24), 1, 128)
    local round_px = clamp(math.floor(tonumber(opts.round_pixels) or 2), 2, 16)
    local filter_spec = string.format(
        "@%s:lavfi=[cropdetect=limit=%d:round=%d:reset=0]",
        DETECT_LABEL, limit, round_px
    )

    local vf_call_ok, vf_ok = pcall(mp.commandv, "vf", "add", filter_spec)
    if not (vf_call_ok and vf_ok) or not has_detect_filter() then
        remove_detect_filter()
        restore_temp_hwdec()
        state.status = "idle"
        publish_state()
        if not silent then
            osd_colored(tr("filter_failed"), 2.2)
        end
        return
    end

    state.status = "scanning"
    state.silent_scan = silent and true or false
    state.union_x1, state.union_y1, state.union_x2, state.union_y2 = nil, nil, nil, nil
    state.sample_count = 0
    local scan_sec = clamp(tonumber(opts.detect_seconds) or 1.5, 0.3, 10.0)
    state.scan_deadline = mp.get_time() + scan_sec + extra_margin
    publish_state()

    if not silent then
        osd_colored(tr("scanning"), scan_sec + extra_margin + 0.3)
    end

    state.sample_timer = mp.add_periodic_timer(SAMPLE_INTERVAL_SEC, sample_cropdetect)
end

local function reset_crop(show_osd)
    stop_timers()
    remove_detect_filter()
    restore_temp_hwdec()
    local cur = mp.get_property("video-crop", "") or ""
    local had_crop = (cur ~= "")
    if had_crop then
        local target = (state.applied_crop ~= "" and cur == state.applied_crop) and (state.previous_crop or "") or ""
        pcall(mp.set_property, "video-crop", target)
    end
    state.applied_crop = ""
    state.previous_crop = ""
    state.status = "idle"
    publish_state()
    if show_osd then
        osd_colored(had_crop and tr("restored") or tr("already_original"), 1.8)
    end
end

local function toggle_crop()
    if state.status == "scanning" then
        finish_scan(true)
        return
    end
    if is_crop_currently_active() then
        reset_crop(true)
        return
    end
    start_scan(false)
end

local function on_opts_update(changed)
    opts.detect_seconds = clamp(tonumber(opts.detect_seconds) or 1.5, 0.3, 10.0)
    opts.detect_delay_sec = clamp(tonumber(opts.detect_delay_sec) or 1.0, 0, 15.0)
    opts.black_limit = clamp(math.floor(tonumber(opts.black_limit) or 24), 1, 128)
    opts.round_pixels = clamp(math.floor(tonumber(opts.round_pixels) or 2), 2, 16)
    opts.min_crop_percent = clamp(tonumber(opts.min_crop_percent) or 2, 0.5, 30)
    opts.max_crop_percent = clamp(tonumber(opts.max_crop_percent) or 40, 10, 75)

    if not opts.auto_detect and state.delay_timer then
        state.delay_timer:kill()
        state.delay_timer = nil
    end

    if state.status == "scanning" and changed and (changed.black_limit or changed.round_pixels or changed.detect_seconds) then
        start_scan(state.silent_scan)
        return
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

options.read_options(opts, "auto_crop", on_opts_update)
on_opts_update()

mp.register_event("start-file", function()
    stop_timers()
    remove_detect_filter()
    restore_temp_hwdec()
    if opts.reset_on_file_change then
        local cur = mp.get_property("video-crop", "") or ""
        if state.applied_crop ~= "" and cur == state.applied_crop then
            pcall(mp.set_property, "video-crop", state.previous_crop or "")
        end
        state.applied_crop = ""
        state.previous_crop = ""
    end
    state.status = (state.applied_crop ~= "" and mp.get_property("video-crop", "") == state.applied_crop)
        and "cropped" or "idle"
    publish_state()
end)

mp.register_event("file-loaded", function()
    if not opts.auto_detect then
        return
    end
    if not has_real_video() then
        return
    end
    local delay = clamp(tonumber(opts.detect_delay_sec) or 1.0, 0, 15)
    if delay <= 0 then
        start_scan(true)
    else
        state.delay_timer = mp.add_timeout(delay, function()
            state.delay_timer = nil
            if opts.auto_detect and has_real_video() and state.status == "idle" then
                start_scan(true)
            end
        end)
    end
end)

mp.register_event("end-file", function()
    stop_timers()
    remove_detect_filter()
    restore_temp_hwdec()
    if state.status == "scanning" then
        state.status = "idle"
        publish_state()
    end
end)

mp.register_event("shutdown", function()
    stop_timers()
    remove_detect_filter()
    restore_temp_hwdec()
end)

mp.register_script_message("mpvhub-auto-crop-toggle", toggle_crop)
mp.register_script_message("mpvhub-auto-crop-scan", function() start_scan(false) end)
mp.register_script_message("mpvhub-auto-crop-reset", function() reset_crop(true) end)

publish_state()
