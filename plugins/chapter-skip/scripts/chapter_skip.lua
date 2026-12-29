-- mpvhub/chapter-skip — Clean-room L2 Lua chapter auto-skipper for vanilla mpv (>= 0.37).
-- Inspired by dyphire/chapterskip (MIT). Demonstrates full L2 optionsSchema (incl. secret 0600),
-- l10n, slot:mpvhub.chapter-skip, and managed inputBindings.

local mp = require 'mp'
local options = require 'mp.options'

local opts = {
    enabled = true,
    skip_mode = "auto", -- auto | notify
    max_duration_sec = 240,
    osd_language = "auto", -- auto | zh-CN | en
    osd_color = "#FFB74D",
    custom_patterns = "opening,^op$,^op%s,^ed$,^ed%s,ending,credits,sponsor,preview,recap",
    sync_api_token = "",
}

local mpvhub_locale = ""
local compiled_patterns = {}
local skipped = {}
local notified = {}
local last_skip_from = nil

local MESSAGES = {
    ["zh-CN"] = {
        notify_chapter = "检测到可跳过章节：%s（按 Alt+Shift+k 跳过）",
        skipped_chapter = "已自动跳过章节：%s",
        skipped_ending = "已跳过片尾章节：%s",
        toggle_on = "章节自动跳过：开",
        toggle_off = "章节自动跳过：关",
        manual_skip = "已手动跳过当前章节",
        undo_done = "已退回刚跳过的章节起点",
        undo_none = "暂无可撤销的跳过记录",
    },
    ["en"] = {
        notify_chapter = "Skippable chapter detected: %s (press Alt+Shift+k to skip)",
        skipped_chapter = "Auto-skipped chapter: %s",
        skipped_ending = "Skipped ending chapter: %s",
        toggle_on = "Chapter Auto-Skip: ON",
        toggle_off = "Chapter Auto-Skip: OFF",
        manual_skip = "Skipped current chapter",
        undo_done = "Returned to previous chapter start",
        undo_none = "No recent chapter skip to undo",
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

local function strip_literal(s, sub)
    if not sub or sub == "" then return s end
    local pat = sub:gsub("([^%w])", "%%%1")
    return (s:gsub(pat, ""))
end

local HAS_ESCAPE_ASS = false
do
    local cmds = mp.get_property_native("command-list")
    if type(cmds) == "table" then
        for _, c in ipairs(cmds) do
            if type(c) == "table" and c.name == "escape-ass" then
                HAS_ESCAPE_ASS = true
                break
            end
        end
    end
end

local function escape_ass(s)
    local clean = tostring(s or ""):gsub("[\r\n]+", " ")
    if HAS_ESCAPE_ASS then
        local ok, res = pcall(mp.command_native, { "escape-ass", clean })
        if ok and type(res) == "string" then
            return res
        end
    end
    -- Fallback for mpv 0.37 without built-in escape-ass command
    clean = clean:gsub("\\", "\\\226\129\160"):gsub("{", "\\{")
    return clean
end

local function osd_colored(msg, dur)
    local clean = tostring(msg or "")
    local p0 = mp.get_property("osd-ass-cc/0") or ""
    local p1 = mp.get_property("osd-ass-cc/1") or ""
    clean = strip_literal(strip_literal(clean, p0), p1)
    local hex = tostring(opts.osd_color or ""):gsub("^#", "")
    if #hex == 6 and hex:match("^[0-9a-fA-F]+$") then
        local bgr = hex:sub(5, 6) .. hex:sub(3, 4) .. hex:sub(1, 2)
        if p0 ~= "" then
            mp.osd_message(p0 .. "{\\c&H" .. bgr .. "&}" .. escape_ass(clean) .. p1, dur or 2.0)
            return
        end
    end
    mp.osd_message(clean, dur or 2.0)
end

local function normalize_skip_mode(v)
    local low = tostring(v or "auto"):gsub("^%s+", ""):gsub("%s+$", ""):lower()
    if low == "notify" then
        return "notify"
    end
    return "auto"
end

local function publish_state(last_title)
    mp.set_property("user-data/mpvhub-chapter-skip-enabled", opts.enabled and "yes" or "no")
    mp.set_property("user-data/mpvhub-chapter-skip-mode", normalize_skip_mode(opts.skip_mode))
    if last_title ~= nil then
        mp.set_property("user-data/mpvhub-chapter-skip-last", last_title)
    end
end

local function trim(s)
    return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

local function parse_patterns(raw)
    local out = {}
    for pat in string.gmatch(tostring(raw or ""), "[^,;]+") do
        local p = trim(pat):lower()
        if p ~= "" then
            table.insert(out, p)
        end
    end
    return out
end

local function matches_chapter(title)
    if not title or title == "" then return false end
    local low = title:lower()
    for _, p in ipairs(compiled_patterns) do
        local ok, hit = pcall(string.find, low, p)
        if ok and hit then
            return true
        end
    end
    return false
end

local function check_chapter(_, idx)
    if not opts.enabled or type(idx) ~= "number" or idx < 0 then
        return
    end
    local chapters = mp.get_property_native("chapter-list")
    if type(chapters) ~= "table" then return end
    local cur = chapters[idx + 1]
    if not cur then return end
    local title = tostring(cur.title or "")
    if title == "" then return end

    local mode = normalize_skip_mode(opts.skip_mode)
    if mode == "notify" then
        if notified[idx] then return end
    else
        if skipped[idx] then return end
    end

    local next_ch = chapters[idx + 2]
    local duration = mp.get_property_number("duration") or 0
    local start_t = tonumber(cur.time) or 0
    local end_t = next_ch and (tonumber(next_ch.time) or duration) or duration
    local seg_len = end_t - start_t
    local max_dur = tonumber(opts.max_duration_sec) or 240
    if max_dur > 0 and seg_len > max_dur then
        return
    end

    if matches_chapter(title) then
        if mode == "notify" then
            notified[idx] = true
            publish_state(title)
            osd_colored(tr("notify_chapter", title), 3.0)
            return
        end
        if next_ch and next_ch.time then
            skipped[idx] = true
            last_skip_from = start_t
            publish_state(title)
            mp.set_property_number("time-pos", next_ch.time)
            osd_colored(tr("skipped_chapter", title), 2.0)
        elseif duration > 0 and end_t >= duration - 0.5 then
            skipped[idx] = true
            last_skip_from = start_t
            publish_state(title)
            mp.commandv("playlist-next", "weak")
            osd_colored(tr("skipped_ending", title), 2.0)
        end
    end
end

local function on_opts_update(changed)
    opts.skip_mode = normalize_skip_mode(opts.skip_mode)
    local max_dur = tonumber(opts.max_duration_sec) or 240
    if max_dur < 0 then max_dur = 0 end
    opts.max_duration_sec = max_dur
    compiled_patterns = parse_patterns(opts.custom_patterns)
    publish_state()
    if changed and opts.enabled and (changed.enabled or changed.custom_patterns or changed.skip_mode) then
        local cur_ch = mp.get_property_number("chapter")
        if type(cur_ch) == "number" and cur_ch >= 0 then
            check_chapter("chapter", cur_ch)
        end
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

options.read_options(opts, "chapter_skip", on_opts_update)
on_opts_update()

mp.observe_property("chapter", "number", check_chapter)
mp.register_event("start-file", function()
    skipped = {}
    notified = {}
    last_skip_from = nil
    publish_state("")
end)
mp.register_event("file-loaded", function()
    check_chapter("chapter", mp.get_property_number("chapter"))
end)

mp.register_script_message("mpvhub-chapter-skip-toggle", function()
    opts.enabled = not opts.enabled
    publish_state()
    osd_colored(tr(opts.enabled and "toggle_on" or "toggle_off"), 1.5)
end)

mp.register_script_message("mpvhub-chapter-skip-now", function()
    local idx = mp.get_property_number("chapter")
    local chapters = mp.get_property_native("chapter-list")
    if type(idx) ~= "number" or idx < 0 or type(chapters) ~= "table" or not chapters[idx + 1] then
        return
    end
    local next_ch = chapters[idx + 2]
    if next_ch and next_ch.time then
        last_skip_from = mp.get_property_number("time-pos")
        mp.set_property_number("time-pos", next_ch.time)
        osd_colored(tr("manual_skip"), 1.5)
    else
        mp.commandv("playlist-next", "weak")
        osd_colored(tr("manual_skip"), 1.5)
    end
end)

mp.register_script_message("mpvhub-chapter-skip-undo", function()
    if last_skip_from then
        mp.set_property_number("time-pos", last_skip_from)
        osd_colored(tr("undo_done"), 1.5)
    else
        osd_colored(tr("undo_none"), 1.5)
    end
end)

publish_state("")
