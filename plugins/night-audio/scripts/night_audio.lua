-- mpvhub/night-audio — Pure Lua L2 late-night loudness compression & clear voice plugin for mpv >= 0.37.
-- Uses ONLY a dedicated named audio filter (@mpvhub_night_audio) via `af add` / `af remove`,
-- strictly preserving any user-configured `af` filter chain.

local mp = require 'mp'
local options = require 'mp.options'

local FILTER_LABEL = "mpvhub_night_audio"
local MODE_ORDER = { "off", "night", "voice" }

local opts = {
    default_mode = "off",        -- off | night | voice
    night_strength = "medium",   -- gentle | medium | strong
    voice_boost_db = 4,          -- 1..9 dB
    remember_across_files = true,
    osd_language = "auto",       -- auto | zh-CN | en
    osd_color = "#81C784",
}

local mpvhub_locale = ""
local current_mode = "off"

local MESSAGES = {
    ["zh-CN"] = {
        off = "深夜音效：已关闭（原声）",
        night_gentle = "深夜音效：深夜护耳（轻度柔化）",
        night_medium = "深夜音效：深夜护耳（均衡防震耳）",
        night_strong = "深夜音效：深夜护耳（强力压限）",
        voice = "深夜音效：清晰人声（+%ddB 对白增强）",
        failed = "深夜音效滤镜挂载失败，已还原",
    },
    ["en"] = {
        off = "Night Audio: Off (Original)",
        night_gentle = "Night Audio: Night Mode (Gentle)",
        night_medium = "Night Audio: Night Mode (Balanced)",
        night_strong = "Night Audio: Night Mode (Strong)",
        voice = "Night Audio: Clear Voice (+%ddB Dialogue)",
        failed = "Failed to apply Night Audio filter; restored",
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
            mp.osd_message(p0 .. "{\\c&H" .. bgr .. "&}" .. msg .. p1, dur or 2.0)
            return
        end
    end
    mp.osd_message(msg, dur or 2.0)
end

local function normalize_mode(m)
    m = tostring(m or "off"):lower()
    if m == "night" or m == "voice" or m == "off" then
        return m
    end
    return "off"
end

local function normalize_strength(s)
    s = tostring(s or "medium"):lower()
    if s == "gentle" or s == "medium" or s == "strong" then
        return s
    end
    return "medium"
end

local function clamp(val, lo, hi)
    if val < lo then return lo end
    if val > hi then return hi end
    return val
end

local function has_own_filter()
    local af = mp.get_property_native("af")
    if type(af) ~= "table" then return false end
    for _, entry in ipairs(af) do
        if type(entry) == "table" and entry.label == FILTER_LABEL then
            return true
        end
    end
    return false
end

local function remove_own_filter()
    if has_own_filter() then
        mp.commandv("af", "remove", "@" .. FILTER_LABEL)
    end
end

local function build_filter_graph(mode)
    if mode == "night" then
        local strength = normalize_strength(opts.night_strength)
        if strength == "gentle" then
            return "lavfi=[acompressor=threshold=-16dB:ratio=3:attack=20:release=250:makeup=2,dynaudnorm=f=150:g=15:p=0.9:m=6]"
        elseif strength == "strong" then
            return "lavfi=[acompressor=threshold=-24dB:ratio=6:attack=10:release=300:makeup=4,dynaudnorm=f=100:g=11:p=0.9:m=14]"
        else
            return "lavfi=[acompressor=threshold=-20dB:ratio=4:attack=15:release=250:makeup=3,dynaudnorm=f=150:g=15:p=0.9:m=10]"
        end
    elseif mode == "voice" then
        local gain = math.floor(clamp(tonumber(opts.voice_boost_db) or 4, 1, 9) + 0.5)
        return string.format(
            "lavfi=[highpass=f=85,equalizer=f=2200:t=q:w=1.0:g=%d,dynaudnorm=f=200:g=15:p=0.9:m=6]",
            gain
        )
    end
    return nil
end

local function publish_state()
    mp.set_property("user-data/mpvhub-night-audio-mode", current_mode)
    mp.set_property("user-data/mpvhub-night-audio-filter", has_own_filter() and ("@" .. FILTER_LABEL) or "")
end

local function mode_osd_text(mode)
    if mode == "night" then
        local strength = normalize_strength(opts.night_strength)
        return tr("night_" .. strength)
    elseif mode == "voice" then
        local gain = math.floor(clamp(tonumber(opts.voice_boost_db) or 4, 1, 9) + 0.5)
        return tr("voice", gain)
    end
    return tr("off")
end

local function apply_mode(mode, show_osd)
    mode = normalize_mode(mode)
    -- Always remove only our own labeled filter first; never overwrite user's other af entries.
    remove_own_filter()

    if mode == "off" then
        current_mode = "off"
        publish_state()
        if show_osd then
            osd_colored(mode_osd_text("off"), 1.8)
        end
        return true
    end

    local graph = build_filter_graph(mode)
    local spec = string.format("@%s:%s", FILTER_LABEL, graph)
    local ok = pcall(mp.commandv, "af", "add", spec)
    if not ok or not has_own_filter() then
        remove_own_filter()
        current_mode = "off"
        publish_state()
        if show_osd then
            osd_colored(tr("failed"), 2.2)
        end
        return false
    end

    current_mode = mode
    publish_state()
    if show_osd then
        osd_colored(mode_osd_text(mode), 2.0)
    end
    return true
end

local function cycle_mode()
    local next_mode = "night"
    for i, m in ipairs(MODE_ORDER) do
        if m == current_mode then
            next_mode = MODE_ORDER[(i % #MODE_ORDER) + 1]
            break
        end
    end
    apply_mode(next_mode, true)
end

local function on_opts_update(changed)
    opts.default_mode = normalize_mode(opts.default_mode)
    opts.night_strength = normalize_strength(opts.night_strength)
    opts.voice_boost_db = math.floor(clamp(tonumber(opts.voice_boost_db) or 4, 1, 9) + 0.5)
    if not changed then return end
    if (current_mode == "night" and changed.night_strength)
        or (current_mode == "voice" and changed.voice_boost_db)
    then
        apply_mode(current_mode, false)
    else
        publish_state()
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

options.read_options(opts, "night_audio", on_opts_update)
opts.default_mode = normalize_mode(opts.default_mode)
opts.night_strength = normalize_strength(opts.night_strength)
opts.voice_boost_db = math.floor(clamp(tonumber(opts.voice_boost_db) or 4, 1, 9) + 0.5)

mp.register_event("start-file", function()
    if not opts.remember_across_files then
        apply_mode(opts.default_mode, false)
    else
        publish_state()
    end
end)

mp.register_event("shutdown", function()
    remove_own_filter()
end)

mp.register_script_message("mpvhub-night-audio-cycle", cycle_mode)
mp.register_script_message("mpvhub-night-audio-off", function()
    apply_mode("off", true)
end)
mp.register_script_message("mpvhub-night-audio-set", function(mode)
    apply_mode(mode, true)
end)

-- Apply configured startup default without popping noisy OSD on launch.
apply_mode(opts.default_mode, false)
