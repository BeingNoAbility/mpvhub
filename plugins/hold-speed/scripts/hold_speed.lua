-- mpvhub/hold-speed — Press-and-hold temporary fast-forward for vanilla mpv (>= 0.37).
-- Pure Lua L2 plugin: zero subprocesses, zero network, clean speed restoration.

local mp = require 'mp'
local options = require 'mp.options'

local opts = {
    hold_speed = 2.0,
    cycle_speeds = "1.5,2.0,2.5,3.0",
    hold_threshold_ms = 180,
    short_press_action = "none", -- none | seek_forward | toggle_pause
    show_osd = true,
    osd_language = "auto", -- auto | zh-CN | en
    osd_color = "#F59E0B",
    hold_key = "",
}

local DEFAULT_SPEED_PRESETS = { 1.5, 2.0, 2.5, 3.0 }
local speed_presets = { 1.5, 2.0, 2.5, 3.0 }
local mpvhub_locale = ""

local is_holding = false
local is_latched = false
local orig_speed = 1.0
local hold_timer = nil
local osd_timer = nil
local custom_bound_key = ""

local MESSAGES = {
    ["zh-CN"] = {
        boost = "» 长按倍速 %s",
        restore = "▶ 恢复 %s",
        cycle = "长按倍速倍率：%s",
    },
    ["en"] = {
        boost = "» %s",
        restore = "▶ %s",
        cycle = "Hold Speed: %s",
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

local function clamp_speed(v)
    local n = tonumber(v) or 2.0
    if n < 1.25 then return 1.25 end
    if n > 4.0 then return 4.0 end
    return n
end

local function clamp_threshold_ms(v)
    local n = tonumber(v) or 180
    if n < 0 then return 0 end
    if n > 2000 then return 2000 end
    return n
end

local function parse_cycle_speeds(raw)
    local list = {}
    local seen = {}
    for tok in string.gmatch(tostring(raw or ""), "[^,;]+") do
        local n = tonumber((tok:gsub("^%s+", ""):gsub("%s+$", "")))
        if n then
            n = math.floor(clamp_speed(n) * 100 + 0.5) / 100
            local k = string.format("%.2f", n)
            if not seen[k] then
                seen[k] = true
                table.insert(list, n)
            end
        end
    end
    if #list == 0 then
        return { DEFAULT_SPEED_PRESETS[1], DEFAULT_SPEED_PRESETS[2], DEFAULT_SPEED_PRESETS[3], DEFAULT_SPEED_PRESETS[4] }
    end
    table.sort(list)
    return list
end

local function format_speed(v)
    local s = string.format("%.2f", v)
    s = s:gsub("0+$", ""):gsub("%.$", ".0")
    return s .. "x"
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
    local active = is_holding or is_latched
    mp.set_property("user-data/mpvhub-hold-speed-active", active and "yes" or "no")
    mp.set_property("user-data/mpvhub-hold-speed-rate", string.format("%.2f", clamp_speed(opts.hold_speed)))
    mp.set_property("user-data/mpvhub-hold-speed-orig", string.format("%.2f", orig_speed))
end

local function stop_timers()
    if hold_timer then
        hold_timer:kill()
        hold_timer = nil
    end
    if osd_timer then
        osd_timer:kill()
        osd_timer = nil
    end
end

local function activate_boost(latched)
    if is_holding or is_latched then
        return
    end
    orig_speed = mp.get_property_number("speed") or 1.0
    local target = clamp_speed(opts.hold_speed)
    if latched then
        is_latched = true
    else
        is_holding = true
    end
    mp.set_property_number("speed", target)
    publish_state()
    osd_colored(tr("boost", format_speed(target)), 2.0)

    if not latched and opts.show_osd then
        if osd_timer then osd_timer:kill() end
        osd_timer = mp.add_periodic_timer(1.2, function()
            if is_holding then
                osd_colored(tr("boost", format_speed(clamp_speed(opts.hold_speed))), 1.6)
            elseif osd_timer then
                osd_timer:kill()
                osd_timer = nil
            end
        end)
    end
end

local function deactivate_boost(show_restore)
    stop_timers()
    if not is_holding and not is_latched then
        return
    end
    is_holding = false
    is_latched = false
    mp.set_property_number("speed", orig_speed)
    publish_state()
    if show_restore then
        osd_colored(tr("restore", format_speed(orig_speed)), 1.0)
    end
end

local function run_short_press_action()
    local act = tostring(opts.short_press_action or "none")
    if act == "seek_forward" then
        mp.commandv("seek", "5")
    elseif act == "toggle_pause" then
        mp.commandv("cycle", "pause")
    end
end

local function on_hold_key(tbl)
    local ev = tbl and tbl.event or "press"
    if ev == "down" then
        if is_latched then
            deactivate_boost(true)
            return
        end
        if is_holding or hold_timer then
            return
        end
        local delay_sec = clamp_threshold_ms(opts.hold_threshold_ms) / 1000.0
        if delay_sec <= 0 then
            activate_boost(false)
        else
            hold_timer = mp.add_timeout(delay_sec, function()
                hold_timer = nil
                activate_boost(false)
            end)
        end
    elseif ev == "up" then
        if hold_timer then
            -- Released before long-press threshold -> treat as short press
            hold_timer:kill()
            hold_timer = nil
            run_short_press_action()
        elseif is_holding then
            deactivate_boost(true)
        end
    elseif ev == "press" then
        -- Non-complex synthetic trigger fallback: execute short-press action if configured
        run_short_press_action()
    end
end

local function sync_custom_key()
    local desired = tostring(opts.hold_key or ""):gsub("^%s+", ""):gsub("%s+$", "")
    if desired == custom_bound_key then
        return
    end
    if custom_bound_key ~= "" then
        mp.remove_key_binding("mpvhub_hold_speed_custom")
        custom_bound_key = ""
    end
    if desired ~= "" then
        mp.add_forced_key_binding(desired, "mpvhub_hold_speed_custom", on_hold_key, { complex = true })
        custom_bound_key = desired
    end
end

local function on_opts_update()
    opts.hold_speed = clamp_speed(opts.hold_speed)
    opts.hold_threshold_ms = clamp_threshold_ms(opts.hold_threshold_ms)
    speed_presets = parse_cycle_speeds(opts.cycle_speeds)
    if is_holding or is_latched then
        mp.set_property_number("speed", opts.hold_speed)
    end
    sync_custom_key()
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

options.read_options(opts, "hold_speed", on_opts_update)
on_opts_update()

-- Primary complex binding referenced by manifest inputBindings (`script-binding hold_speed/hold`)
mp.add_key_binding(nil, "hold", on_hold_key, { complex = true })

mp.register_script_message("mpvhub-hold-speed-cycle", function()
    local cur = clamp_speed(opts.hold_speed)
    local presets = (#speed_presets > 0) and speed_presets or DEFAULT_SPEED_PRESETS
    local next_rate = presets[1]
    for i, preset in ipairs(presets) do
        if cur < preset - 0.01 then
            next_rate = preset
            break
        end
        if i == #presets then
            next_rate = presets[1]
        end
    end
    opts.hold_speed = next_rate
    if is_holding or is_latched then
        mp.set_property_number("speed", next_rate)
    end
    publish_state()
    osd_colored(tr("cycle", format_speed(next_rate)), 1.5)
end)

mp.register_script_message("mpvhub-hold-speed-toggle", function()
    if is_holding or is_latched then
        deactivate_boost(true)
    else
        activate_boost(true)
    end
end)

mp.register_event("end-file", function()
    deactivate_boost(false)
end)

mp.register_event("shutdown", function()
    stop_timers()
end)
