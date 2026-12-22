-- mpvhub/chapter-skip — Clean-room L2 Lua chapter auto-skipper for vanilla mpv (>= 0.37).
-- Inspired by dyphire/chapterskip (MIT). Demonstrates full L2 optionsSchema (incl. secret 0600),
-- l10n, slot:mpvhub.chapter-skip, and managed inputBindings.

local mp = require 'mp'
local options = require 'mp.options'

local opts = {
    enabled = true,
    skip_mode = "auto", -- auto | notify
    max_duration_sec = 240,
    osd_color = "#FFB74D",
    custom_patterns = "opening,^op$,^op%s,^ed$,^ed%s,ending,credits,sponsor,preview,recap",
    sync_api_token = "",
}
options.read_options(opts, "chapter_skip")

local skipped = {}
local last_skip_from = nil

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

local function publish_state(last_title)
    mp.set_property("user-data/mpvhub-chapter-skip-enabled", opts.enabled and "yes" or "no")
    mp.set_property("user-data/mpvhub-chapter-skip-mode", tostring(opts.skip_mode or "auto"))
    if last_title ~= nil then
        mp.set_property("user-data/mpvhub-chapter-skip-last", last_title)
    end
end

local function trim(s)
    return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

local function matches_chapter(title)
    if not title or title == "" then return false end
    local low = title:lower()
    for pat in string.gmatch(opts.custom_patterns or "", "[^,;]+") do
        local p = trim(pat):lower()
        if p ~= "" then
            local ok, hit = pcall(string.find, low, p)
            if ok and hit then
                return true
            end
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
    if title == "" or skipped[idx] then return end

    local next_ch = chapters[idx + 2]
    local duration = mp.get_property_number("duration") or 0
    local start_t = tonumber(cur.time) or 0
    local end_t = next_ch and (tonumber(next_ch.time) or duration) or duration
    local seg_len = end_t - start_t
    if opts.max_duration_sec > 0 and seg_len > opts.max_duration_sec then
        return
    end

    if matches_chapter(title) then
        skipped[idx] = true
        last_skip_from = start_t
        publish_state(title)
        if opts.skip_mode == "notify" then
            osd_colored("检测到可跳过章节: " .. title .. "（按 Alt+Shift+k 跳过）", 3.0)
            return
        end
        if next_ch and next_ch.time then
            mp.set_property_number("time-pos", next_ch.time)
            osd_colored("已自动跳过章节: " .. title, 2.0)
        elseif duration > 0 and end_t >= duration - 0.5 then
            mp.commandv("playlist-next", "weak")
            osd_colored("已跳过片尾章节: " .. title, 2.0)
        end
    end
end

mp.observe_property("chapter", "number", check_chapter)
mp.register_event("start-file", function()
    skipped = {}
    last_skip_from = nil
    publish_state("")
end)
mp.register_event("file-loaded", function()
    check_chapter("chapter", mp.get_property_number("chapter"))
end)

mp.register_script_message("mpvhub-chapter-skip-toggle", function()
    opts.enabled = not opts.enabled
    publish_state()
    osd_colored("章节自动跳过: " .. (opts.enabled and "开" or "关"), 1.5)
end)

mp.register_script_message("mpvhub-chapter-skip-now", function()
    local idx = mp.get_property_number("chapter")
    local chapters = mp.get_property_native("chapter-list")
    if type(idx) == "number" and type(chapters) == "table" and chapters[idx + 2] and chapters[idx + 2].time then
        last_skip_from = mp.get_property_number("time-pos")
        mp.set_property_number("time-pos", chapters[idx + 2].time)
        osd_colored("已手动跳过当前章节", 1.5)
    end
end)

mp.register_script_message("mpvhub-chapter-skip-undo", function()
    if last_skip_from then
        mp.set_property_number("time-pos", last_skip_from)
        osd_colored("已退回刚跳过的章节起点", 1.5)
    else
        osd_colored("暂无可撤销的跳过记录", 1.5)
    end
end)

publish_state("")
