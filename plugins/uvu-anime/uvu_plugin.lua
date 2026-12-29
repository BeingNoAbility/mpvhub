-- UvU Danmaku & Bangumi Comment Plugin for Vanilla mpv (>= 0.37)
-- Thin IPC bridge: all heavy logic (16MB hash, Dandanplay, Bangumi, ASS/OSD math) lives in uvu-anime.

local mp = require 'mp'
local utils = require 'mp.utils'
local options = require 'mp.options'
local has_mp_input, mp_input = pcall(require, 'mp.input')

local opts = {
    daemon_path = "",
    config_path = "",
    cache_dir = "",
    debug_state = false,
    prefer_external_prompt = false,
    osd_language = "auto",
    key_studio = "",
    key_comments = "Shift+c",
    key_manual = "Shift+m",
    key_danmaku = "Shift+d",
    key_offset_minus = "Alt+[",
    key_offset_plus = "Alt+]",
    key_sub_next = "j",
    key_sub_prev = "Shift+j",
    key_sec_sub_next = "Alt+j",
    key_sec_sub_prev = "Alt+Shift+j",
}
local refresh_locale
local register_main_key_bindings

local function on_options_updated(list)
    if type(list) ~= "table" then return end
    if list.osd_language and refresh_locale then
        refresh_locale(nil)
    end
    if register_main_key_bindings and (
        list.key_studio or list.key_comments or list.key_manual or list.key_danmaku or
        list.key_offset_minus or list.key_offset_plus or list.key_sub_next or
        list.key_sub_prev or list.key_sec_sub_next or list.key_sec_sub_prev
    ) then
        register_main_key_bindings()
    end
end

options.read_options(opts, "uvu_plugin", on_options_updated)

local is_windows = package.config:sub(1, 1) == '\\'
local is_macos = (not is_windows) and ((os.getenv("HOME") or ""):sub(1, 7) == "/Users/" or (os.getenv("OSTYPE") or ""):find("darwin") ~= nil)
local cmd_seq = 0
local hud_bindings_active = false
local predicted_hud = "none"
local daemon_started = false
local mp_input_active = false
local shutting_down = false
local reconnect_attempts = 0
local reconnect_timer = nil
local max_reconnect_attempts = 5
local effective_locale = ""

local function detect_env_locale()
    local loc = os.getenv("MPVHUB_LOCALE") or os.getenv("LC_ALL") or os.getenv("LANG") or ""
    return tostring(loc)
end

refresh_locale = function(raw_val)
    local pref = tostring(opts.osd_language or "auto")
    if pref ~= "" and pref ~= "auto" then
        effective_locale = pref
        mp.set_property("user-data/uvu-locale", effective_locale)
        return
    end
    local val = raw_val
    if val == nil then
        val = mp.get_property_native("user-data/mpvhub-locale")
    end
    if type(val) == "string" and val ~= "" then
        effective_locale = val
        mp.set_property("user-data/uvu-locale", effective_locale)
        return
    end
    local env_loc = detect_env_locale()
    if env_loc ~= "" then
        effective_locale = env_loc
    else
        effective_locale = "zh-CN"
    end
    mp.set_property("user-data/uvu-locale", effective_locale)
end

local function is_zh_locale()
    local low = tostring(effective_locale or ""):lower()
    if low == "" then
        return true
    end
    return low:sub(1, 2) == "zh"
end

local function tr(zh, en)
    if is_zh_locale() then
        return zh
    end
    return en
end

refresh_locale(nil)
mp.observe_property("user-data/mpvhub-locale", "native", function(_, val)
    refresh_locale(val)
end)

local function file_exists(path)
    if not path or path == "" then return false end
    local info = utils.file_info(path)
    return info ~= nil and not info.is_dir
end

local function is_abs_path(p)
    if not p or p == "" then return false end
    if is_windows then
        return p:match("^%a:[\\/]") ~= nil or p:sub(1, 2) == "\\\\"
    end
    return p:sub(1, 1) == "/"
end

-- Resolve script directory reliably in BOTH folder-script mode (scripts/uvu/main.lua)
-- AND single-file mode (--script=./uvu_plugin.lua or scripts/uvu_plugin.lua), where
-- mp.get_script_directory() returns nil.
local function resolve_script_dir()
    local dir = mp.get_script_directory()
    if dir and dir ~= "" then
        return dir
    end
    local script_file = nil
    if mp.get_script_file then
        local ok, sf = pcall(mp.get_script_file)
        if ok and sf and sf ~= "" then
            script_file = sf
        end
    end
    if not script_file and debug and debug.getinfo then
        local info = debug.getinfo(1, "S")
        if info and info.source and info.source:sub(1, 1) == "@" then
            script_file = info.source:sub(2)
        end
    end
    if script_file and script_file ~= "" then
        if not is_abs_path(script_file) and utils.getcwd then
            local cwd = utils.getcwd()
            if cwd and cwd ~= "" then
                script_file = utils.join_path(cwd, script_file)
            end
        end
        local parent = utils.split_path(script_file)
        if parent and parent ~= "" then
            parent = parent:gsub("[\\/]+$", "")
            if parent ~= "" then
                return parent
            end
        end
    end
    return ""
end

local function expand_path(p)
    if not p or p == "" then return "" end
    local ok, expanded = pcall(mp.command_native, { "expand-path", p })
    if ok and type(expanded) == "string" and expanded ~= "" then
        return expanded
    end
    return p
end

local function resolve_default_config_path()
    if opts.config_path and opts.config_path ~= "" then
        return expand_path(opts.config_path)
    end
    local env_cfg = os.getenv("UVU_PLUGIN_CONFIG")
    if env_cfg and env_cfg ~= "" then
        return expand_path(env_cfg)
    end
    -- Query mpv's own ~~ config root so Linux, macOS (~/.config/mpv), Windows %APPDATA%\mpv,
    -- AND Windows portable_config/script-opts/uvu_plugin.json all resolve identically,
    -- even before uvu_plugin.json has been created on disk.
    local ok, expanded = pcall(mp.command_native, { "expand-path", "~~/script-opts/uvu_plugin.json" })
    if ok and type(expanded) == "string" and expanded ~= "" and is_abs_path(expanded) then
        return expanded
    end
    return ""
end

local function resolve_mpv_config_dir()
    local ok, expanded = pcall(mp.command_native, { "expand-path", "~~/" })
    if ok and type(expanded) == "string" and expanded ~= "" then
        return (expanded:gsub("[\\/]+$", ""))
    end
    return ""
end

local function find_daemon_binary()
    local env_bin = os.getenv("UVU_ANIME_BIN")
    if env_bin and env_bin ~= "" then
        return env_bin
    end
    if opts.daemon_path and opts.daemon_path ~= "" then
        return opts.daemon_path
    end

    local script_dir = resolve_script_dir()
    local exe_name = is_windows and "uvu-anime.exe" or "uvu-anime"
    local candidates = {}
    if script_dir ~= "" then
        local sep = is_windows and "\\" or "/"
        table.insert(candidates, script_dir .. sep .. exe_name)
        table.insert(candidates, script_dir .. sep .. "bin" .. sep .. exe_name)
        table.insert(candidates, script_dir .. sep .. "daemon" .. sep .. exe_name)
    end
    for _, c in ipairs(candidates) do
        if file_exists(c) then
            return c
        end
    end
    return exe_name
end

local function read_host_json_bin()
    local ok, p = pcall(mp.command_native, { "expand-path", "~~/.mpvhub/host.json" })
    if not ok or type(p) ~= "string" or not file_exists(p) then
        return ""
    end
    local f = io.open(p, "r")
    if not f then return "" end
    local raw = f:read("*a")
    f:close()
    if type(raw) ~= "string" or raw == "" then return "" end
    local parsed = utils.parse_json(raw)
    if type(parsed) == "table" and type(parsed.mpvhubBin) == "string" and parsed.mpvhubBin ~= "" then
        return parsed.mpvhubBin
    end
    return ""
end

local function find_mpvhub_binary()
    local env_bin = os.getenv("MPVHUB_BIN")
    if env_bin and env_bin ~= "" then
        return env_bin
    end
    local host_bin = read_host_json_bin()
    if host_bin ~= "" and file_exists(host_bin) then
        return host_bin
    end
    local exe_name = is_windows and "mpvhub.exe" or "mpvhub"
    local ok, expanded = pcall(mp.command_native, { "expand-path", "~~/.mpvhub/bin/" .. exe_name })
    if ok and type(expanded) == "string" and expanded ~= "" and file_exists(expanded) then
        return expanded
    end
    local script_dir = resolve_script_dir()
    if script_dir ~= "" then
        local sep = is_windows and "\\" or "/"
        local sibling = script_dir .. sep .. exe_name
        if file_exists(sibling) then
            return sibling
        end
    end
    return exe_name
end

-- Formats an mpv keybinding token for clear OSD display (mirrors Studio's formatMpvKeyDisplay):
-- "Shift+d" or legacy "D" -> "Shift+D", "Alt+Shift+j" or "Alt+J" -> "Alt+Shift+J".
local function format_key_display(raw)
    if type(raw) ~= "string" then return "" end
    local trimmed = raw:gsub("^%s+", ""):gsub("%s+$", "")
    if trimmed == "" then return "" end
    if trimmed == "+" then return "+" end
    local mod_parts = {}
    local last = ""
    if trimmed:sub(-2) == "++" then
        local prefix = trimmed:sub(1, -3)
        for seg in prefix:gmatch("[^+]+") do
            local s = seg:gsub("^%s+", ""):gsub("%s+$", "")
            if s ~= "" then table.insert(mod_parts, s) end
        end
        last = "+"
    else
        local parts = {}
        for seg in trimmed:gmatch("[^+]+") do
            local s = seg:gsub("^%s+", ""):gsub("%s+$", "")
            if s ~= "" then table.insert(parts, s) end
        end
        if #parts == 0 then return trimmed end
        last = parts[#parts]
        for i = 1, #parts - 1 do
            table.insert(mod_parts, parts[i])
        end
    end
    local mods = {}
    for _, m in ipairs(mod_parts) do
        mods[m:lower()] = true
    end
    if last:match("^[A-Z]$") then
        mods["shift"] = true
    elseif last:match("^[a-z]$") and mods["shift"] then
        last = last:upper()
    end
    local order = { { "ctrl", "Ctrl" }, { "alt", "Alt" }, { "shift", "Shift" }, { "meta", "Meta" } }
    local out = {}
    for _, item in ipairs(order) do
        if mods[item[1]] then
            table.insert(out, item[2])
            mods[item[1]] = nil
        end
    end
    for k, _ in pairs(mods) do
        table.insert(out, k:sub(1, 1):upper() .. k:sub(2))
    end
    table.insert(out, last)
    return table.concat(out, "+")
end

local function normalize_ipc_socket(p)
    if not p or p == "" then return "" end
    if is_windows then
        local trimmed = p:gsub("^%s+", ""):gsub("%s+$", "")
        if trimmed == "" then return "" end
        local low = trimmed:lower()
        if low:sub(1, 9) == "\\\\.\\pipe\\" or low:sub(1, 9) == "\\\\?\\pipe\\" or trimmed:find("://", 1, true) then
            return trimmed
        end
        local name = trimmed:gsub("^[\\/]+", ""):gsub("/", "\\")
        if name == "" then
            return trimmed
        end
        return "\\\\.\\pipe\\" .. name
    end
    return expand_path(p)
end

local function ensure_ipc_socket(bin)
    local existing = mp.get_property("input-ipc-server")
    if existing and existing ~= "" then
        return normalize_ipc_socket(existing)
    end
    local pid = utils.getpid and utils.getpid() or math.random(10000, 99999)
    local sock
    if is_windows then
        sock = string.format("\\\\.\\pipe\\mpvhub-%d", pid)
    else
        local res = mp.command_native({
            name = "subprocess",
            args = { bin, "print-runtime-dir" },
            capture_stdout = true,
            capture_stderr = false,
            playback_only = false,
        })
        if not res or res.status ~= 0 or not res.stdout then
            mp.msg.warn("uvu_plugin: failed to resolve 0700 runtime dir via " .. tostring(bin) .. " print-runtime-dir")
            return nil
        end
        local base = res.stdout:gsub("%s+$", ""):gsub("/+$", "")
        if base == "" then
            mp.msg.warn("uvu_plugin: empty runtime dir returned by " .. tostring(bin))
            return nil
        end
        sock = string.format("%s/m-%d.sock", base, pid)
    end
    local ok, err = mp.set_property("input-ipc-server", sock)
    if not ok then
        mp.msg.warn("uvu_plugin: failed to enable input-ipc-server (" .. tostring(err) .. ")")
        return nil
    end
    return sock
end

local function send_cmd(cmd, arg)
    cmd_seq = cmd_seq + 1
    local payload = utils.format_json({
        seq = cmd_seq,
        cmd = cmd,
        arg = arg or "",
    })
    mp.set_property("user-data/uvu-cmd", payload)
end

local hud_keys = {
    { "UP",         "uvu-hud-up",       "up" },
    { "DOWN",       "uvu-hud-down",     "down" },
    { "WHEEL_UP",   "uvu-hud-wup",      "up" },
    { "WHEEL_DOWN", "uvu-hud-wdown",    "down" },
    { "LEFT",       "uvu-hud-left",     "left" },
    { "RIGHT",      "uvu-hud-right",    "right" },
    { "PGUP",       "uvu-hud-pgup",     "pgup" },
    { "PGDWN",      "uvu-hud-pgdwn",    "pgdwn" },
    { "BS",         "uvu-hud-bs",       "bs" },
    { "ENTER",      "uvu-hud-enter",    "enter" },
    { "KP_ENTER",   "uvu-hud-kpenter",  "enter" },
    { "ESC",        "uvu-hud-esc",      "esc" },
    { "TAB",        "uvu-hud-tab",      "tab" },
    { "p",          "uvu-hud-p",        "spoiler" },
    { "P",          "uvu-hud-P",        "spoiler" },
    { "s",          "uvu-hud-s",        "sort" },
    { "S",          "uvu-hud-S",        "sort" },
    { "o",          "uvu-hud-o",        "open_browser" },
    { "O",          "uvu-hud-O",        "open_browser" },
    { "b",          "uvu-hud-b",        "manual_bangumi" },
    { "B",          "uvu-hud-B",        "manual_bangumi" },
    { "r",          "uvu-hud-r",        "refresh" },
    { "R",          "uvu-hud-R",        "refresh" },
    { "k",          "uvu-hud-k",        "prompt" },
    { "K",          "uvu-hud-K",        "prompt" },
    { "1",          "uvu-hud-1",        "digit_1" },
    { "2",          "uvu-hud-2",        "digit_2" },
    { "3",          "uvu-hud-3",        "digit_3" },
    { "4",          "uvu-hud-4",        "digit_4" },
    { "5",          "uvu-hud-5",        "digit_5" },
    { "6",          "uvu-hud-6",        "digit_6" },
    { "7",          "uvu-hud-7",        "digit_7" },
    { "8",          "uvu-hud-8",        "digit_8" },
}

local function set_hud_bindings(enable)
    if enable and (not daemon_started or mp_input_active) then
        return
    end
    if enable == hud_bindings_active then return end
    hud_bindings_active = enable
    if enable then
        for _, item in ipairs(hud_keys) do
            local key, name, cmd = item[1], item[2], item[3]
            local flags = (cmd == "up" or cmd == "down" or cmd == "pgup" or cmd == "pgdwn") and { repeatable = true } or nil
            mp.add_forced_key_binding(key, name, function()
                if not daemon_started then
                    set_hud_bindings(false)
                    return
                end
                if cmd == "prompt" and predicted_hud == "manual_match" and
                   not opts.prefer_external_prompt and
                   has_mp_input and mp_input and mp_input.get and
                   (os.getenv("UVU_PROMPT_CMD") or "") == "" then
                    mp_input_active = true
                    set_hud_bindings(false)
                    local default_kw = mp.get_property("user-data/uvu-search-kw") or ""
                    local ok_input, input_err = pcall(mp_input.get, {
                        prompt = tr("UvU 搜番关键词: ", "UvU search keyword: "),
                        default_text = default_kw,
                        submit = function(text)
                            if mp_input.terminate then
                                pcall(mp_input.terminate)
                            end
                            if text and text:match("%S") then
                                send_cmd("prompt", text)
                            end
                        end,
                        closed = function()
                            mp_input_active = false
                            if predicted_hud ~= "none" and daemon_started then
                                set_hud_bindings(true)
                            end
                        end,
                    })
                    if not ok_input then
                        mp.msg.warn("uvu_plugin: mp.input.get failed (" .. tostring(input_err) .. "), falling back to daemon prompt")
                        mp_input_active = false
                        if predicted_hud ~= "none" and daemon_started then
                            set_hud_bindings(true)
                        end
                        send_cmd(cmd, "")
                    end
                    return
                end
                send_cmd(cmd, "")
            end, flags)
        end
    else
        for _, item in ipairs(hud_keys) do
            mp.remove_key_binding(item[2])
        end
    end
end

mp.observe_property("user-data/uvu-hud-mode", "native", function(_, val)
    local mode = (val == "comments" or val == "manual_match") and val or "none"
    predicted_hud = mode
    set_hud_bindings(mode ~= "none")
end)

-- Preserve primary j/v semantics while keeping internal UvU sub-add track isolated:
-- If user presses 'j' and lands on the injected UvU danmaku track when other primary tracks exist, skip over it cleanly.
local function cycle_sub_skip_danmaku(dir)
    local dm_sid = tonumber(mp.get_property_native("user-data/uvu-danmaku-sid")) or 0
    local tracks = mp.get_property_native("track-list") or {}
    local sub_count = 0
    for _, t in ipairs(tracks) do
        if t.type == "sub" and t.id ~= dm_sid then
            sub_count = sub_count + 1
        end
    end
    if dm_sid > 0 and sub_count == 0 then
        local dm_key = format_key_display(opts.key_danmaku)
        if dm_key ~= "" then
            mp.osd_message(tr("无内挂/外挂字幕轨道（按 " .. dm_key .. " 开关弹幕）", "No subtitle tracks available (press " .. dm_key .. " to toggle danmaku)"), 1.5)
        else
            mp.osd_message(tr("无内挂/外挂字幕轨道", "No subtitle tracks available"), 1.5)
        end
        return
    end
    local was_on_dm = dm_sid > 0 and mp.get_property_number("sid") == dm_sid
    mp.commandv("cycle", "sub", dir)
    if dm_sid <= 0 or sub_count == 0 then return end
    local cur_sid = mp.get_property_number("sid")
    if cur_sid == dm_sid or (was_on_dm and cur_sid == nil) then
        mp.commandv("cycle", "sub", dir)
    end
end

-- Mirror j/J skipping logic for secondary subtitle cycling (Alt+j / Alt+J) so injected UvU danmaku track stays invisible.
local function cycle_secondary_sub_skip_danmaku(dir)
    local dm_sid = tonumber(mp.get_property_native("user-data/uvu-danmaku-sid")) or 0
    local cur_primary = mp.get_property_number("sid")
    local tracks = mp.get_property_native("track-list") or {}
    local sub_count = 0
    for _, t in ipairs(tracks) do
        if t.type == "sub" and t.id ~= dm_sid and t.id ~= cur_primary then
            sub_count = sub_count + 1
        end
    end
    if dm_sid > 0 and sub_count == 0 then
        local dm_key = format_key_display(opts.key_danmaku)
        if dm_key ~= "" then
            mp.osd_message(tr("无可选副字幕轨道（按 " .. dm_key .. " 开关弹幕）", "No secondary subtitle tracks available (press " .. dm_key .. " to toggle danmaku)"), 1.5)
        else
            mp.osd_message(tr("无可选副字幕轨道", "No secondary subtitle tracks available"), 1.5)
        end
        return
    end
    local was_on_dm = dm_sid > 0 and mp.get_property_number("secondary-sid") == dm_sid
    mp.commandv("cycle", "secondary-sid", dir)
    if dm_sid <= 0 or sub_count == 0 then return end
    local cur_sec = mp.get_property_number("secondary-sid")
    if cur_sec == dm_sid or (was_on_dm and cur_sec == nil) then
        mp.commandv("cycle", "secondary-sid", dir)
    end
end

local function bind_if_set(key, name, fn)
    mp.remove_key_binding(name)
    if key and key ~= "" then
        mp.add_key_binding(key, name, fn)
    end
end

local function dismiss_active_mp_input()
    if mp_input_active and has_mp_input and mp_input and mp_input.terminate then
        pcall(mp_input.terminate)
        mp_input_active = false
    end
end

local function open_studio()
    if mp.get_property("user-data/mpvhub-ready") == "1" then
        mp.commandv("script-message", "mpvhub-open")
        return
    end
    local hub_bin = find_mpvhub_binary()
    local args = { hub_bin, "studio" }
    local cfg_dir = resolve_mpv_config_dir()
    if cfg_dir ~= "" then
        table.insert(args, "--mpv-config-dir")
        table.insert(args, cfg_dir)
    end
    local sock = normalize_ipc_socket(mp.get_property("input-ipc-server"))
    local pid = utils.getpid and utils.getpid() or 0
    if sock ~= "" and pid > 0 then
        table.insert(args, "--attach-socket")
        table.insert(args, sock)
        table.insert(args, "--attach-pid")
        table.insert(args, tostring(pid))
    end
    mp.command_native_async({
        name = "subprocess",
        args = args,
        playback_only = false,
        capture_stdout = false,
        capture_stderr = false,
        detach = true,
    }, function(success, result)
        if (not success) or (result and result.status and result.status ~= 0) then
            mp.osd_message(tr("未找到 mpvhub：请先安装 mpvhub 控制中心", "mpvhub not found: please install mpvhub first"), 3.0)
        end
    end)
end

register_main_key_bindings = function()
    bind_if_set(opts.key_comments, "uvu-toggle-comments", function()
        if not daemon_started then
            mp.osd_message(tr("UvU 插件未运行", "UvU daemon is not running"), 1.5)
            return
        end
        dismiss_active_mp_input()
        if predicted_hud == "comments" then
            predicted_hud = "none"
            set_hud_bindings(false)
        else
            predicted_hud = "comments"
            set_hud_bindings(true)
        end
        send_cmd("toggle_comments", "")
    end)

    bind_if_set(opts.key_manual, "uvu-toggle-manual", function()
        if not daemon_started then
            mp.osd_message(tr("UvU 插件未运行", "UvU daemon is not running"), 1.5)
            return
        end
        dismiss_active_mp_input()
        if predicted_hud == "manual_match" then
            predicted_hud = "none"
            set_hud_bindings(false)
        else
            predicted_hud = "manual_match"
            set_hud_bindings(true)
        end
        send_cmd("toggle_manual", "")
    end)

    bind_if_set(opts.key_danmaku, "uvu-toggle-danmaku", function()
        if not daemon_started then
            mp.osd_message(tr("UvU 插件未运行", "UvU daemon is not running"), 1.5)
            return
        end
        send_cmd("toggle_danmaku", "")
    end)

    bind_if_set(opts.key_offset_minus, "uvu-offset-minus", function()
        if not daemon_started then
            mp.osd_message(tr("UvU 插件未运行", "UvU daemon is not running"), 1.5)
            return
        end
        send_cmd("offset_minus", "")
    end)

    bind_if_set(opts.key_offset_plus, "uvu-offset-plus", function()
        if not daemon_started then
            mp.osd_message(tr("UvU 插件未运行", "UvU daemon is not running"), 1.5)
            return
        end
        send_cmd("offset_plus", "")
    end)

    bind_if_set(opts.key_sub_next, "uvu-cycle-sub-next", function()
        cycle_sub_skip_danmaku("up")
    end)

    bind_if_set(opts.key_sub_prev, "uvu-cycle-sub-prev", function()
        cycle_sub_skip_danmaku("down")
    end)

    bind_if_set(opts.key_sec_sub_next, "uvu-cycle-secondary-sub-next", function()
        cycle_secondary_sub_skip_danmaku("up")
    end)

    bind_if_set(opts.key_sec_sub_prev, "uvu-cycle-secondary-sub-prev", function()
        cycle_secondary_sub_skip_danmaku("down")
    end)

    bind_if_set(opts.key_studio, "uvu-open-studio", open_studio)
end

register_main_key_bindings()
mp.register_script_message("uvu-open-studio", open_studio)

local start_daemon

local function schedule_reconnect()
    if shutting_down or reconnect_timer ~= nil then
        return
    end
    if reconnect_attempts >= max_reconnect_attempts then
        mp.msg.warn("uvu_plugin: max daemon reconnect attempts reached; giving up")
        return
    end
    reconnect_attempts = reconnect_attempts + 1
    local delay = math.min(30, 2 ^ (reconnect_attempts - 1))
    mp.msg.warn(string.format("uvu_plugin: scheduling daemon restart #%d in %ds", reconnect_attempts, delay))
    reconnect_timer = mp.add_timeout(delay, function()
        reconnect_timer = nil
        if not shutting_down then
            start_daemon()
        end
    end)
end

start_daemon = function()
    if daemon_started or shutting_down then return end
    if reconnect_timer ~= nil then
        reconnect_timer:kill()
        reconnect_timer = nil
    end
    local bin = find_daemon_binary()
    local sock = ensure_ipc_socket(bin)
    if not sock then return end

    local pid = utils.getpid and utils.getpid() or 0
    local args = { bin, "--socket", sock, "--parent-pid", tostring(pid) }
    local cfg_dir = resolve_mpv_config_dir()
    if cfg_dir ~= "" then
        table.insert(args, "--mpv-config-dir")
        table.insert(args, cfg_dir)
    end
    local cfg_path = resolve_default_config_path()
    if cfg_path ~= "" then
        table.insert(args, "--config")
        table.insert(args, cfg_path)
    end
    if opts.cache_dir ~= "" then
        table.insert(args, "--cache-dir")
        table.insert(args, opts.cache_dir)
    end
    if opts.debug_state then
        table.insert(args, "--debug-state")
    end

    local launched_at = mp.get_time()
    daemon_started = true
    mp.command_native_async({
        name = "subprocess",
        args = args,
        playback_only = false,
        capture_stdout = false,
        capture_stderr = false,
        detach = false,
    }, function(success, result, error)
        daemon_started = false
        set_hud_bindings(false)
        if shutting_down or (result and result.killed_by_us) then
            return
        end
        local uptime = mp.get_time() - launched_at
        if uptime >= 10.0 then
            reconnect_attempts = 0
        end
        local init_failed = result and result.error_string == "init"
        local bad_exit = (not success) or (result and result.status and result.status ~= 0)
        if bad_exit then
            local detail = tostring(error or (result and result.error_string) or (result and result.status) or "unknown")
            mp.msg.warn("uvu_plugin: uvu-anime exited (" .. detail .. ") [bin=" .. tostring(bin) .. "]")
            if uptime < 3.0 and reconnect_attempts == 0 then
                if is_macos then
                    mp.osd_message(tr("UvU 插件启动失败：请检查权限或执行 xattr -dr com.apple.quarantine", "UvU failed to start: check permissions or run xattr -dr com.apple.quarantine"), 4.0)
                else
                    mp.osd_message(tr("UvU 插件启动失败：无法启动 uvu-anime（详见终端日志）", "UvU failed to start uvu-anime (see terminal log)"), 3.5)
                end
            end
            if not init_failed then
                schedule_reconnect()
            end
        end
    end)
end

mp.register_event("shutdown", function()
    shutting_down = true
    if reconnect_timer ~= nil then
        reconnect_timer:kill()
        reconnect_timer = nil
    end
end)

start_daemon()
