-- mpvhub pure neutral bridge for Vanilla mpv (>= 0.37)
-- Zero key hijacking by default: exposes `script-message mpvhub-open` and optional `open_key` in script-opts/mpvhub.conf.

local mp = require 'mp'
local utils = require 'mp.utils'
local options = require 'mp.options'

local opts = {
    mpvhub_bin = "",
    open_key = "",
    locale = "",
}

local function normalize_locale(raw)
    if type(raw) ~= "string" then return "" end
    local s = raw:gsub("^%s+", ""):gsub("%s+$", "")
    if s == "" then return "" end
    s = s:gsub("%..*$", ""):gsub("@.*$", ""):gsub("_", "-")
    local low = s:lower()
    if low == "c" or low == "posix" then return "" end
    if low:sub(1, 2) == "zh" then return "zh-CN" end
    if low:sub(1, 2) == "en" then return "en" end
    if s:match("^[A-Za-z][A-Za-z][A-Za-z]?[A-Za-z0-9%-]*$") then
        return s
    end
    return ""
end

local function resolve_effective_locale()
    local cands = {
        opts.locale,
        os.getenv("MPVHUB_LOCALE"),
        os.getenv("LC_ALL"),
        os.getenv("LC_MESSAGES"),
        os.getenv("LANG"),
    }
    for _, c in ipairs(cands) do
        local n = normalize_locale(c)
        if n ~= "" then return n end
    end
    return "en"
end

local function sync_mpvhub_locale()
    mp.set_property("user-data/mpvhub-locale", resolve_effective_locale())
end

options.read_options(opts, "mpvhub", function(list)
    if list and list.locale then
        sync_mpvhub_locale()
    end
end)
sync_mpvhub_locale()

local is_windows = package.config:sub(1, 1) == '\\'

local function file_exists(p)
    if not p or p == "" then return false end
    local info = utils.file_info(p)
    return info ~= nil and not info.is_dir
end

local function resolve_mpv_config_dir()
    local ok, expanded = pcall(mp.command_native, { "expand-path", "~~/" })
    if ok and type(expanded) == "string" and expanded ~= "" then
        return (expanded:gsub("[\\/]+$", ""))
    end
    return ""
end

local function read_host_json_bin()
    local ok, p = pcall(mp.command_native, { "expand-path", "~~/.mpvhub/host.json" })
    if not ok or type(p) ~= "string" or p == "" then return "" end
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

local function find_mpvhub_bin()
    local env_bin = os.getenv("MPVHUB_BIN")
    if env_bin and env_bin ~= "" then return env_bin end
    if opts.mpvhub_bin and opts.mpvhub_bin ~= "" then
        if not opts.mpvhub_bin:find("[/\\]") or file_exists(opts.mpvhub_bin) then
            return opts.mpvhub_bin
        end
    end
    local host_bin = read_host_json_bin()
    if host_bin ~= "" and file_exists(host_bin) then
        return host_bin
    end

    local exe = is_windows and "mpvhub.exe" or "mpvhub"
    local ok, local_bin = pcall(mp.command_native, { "expand-path", "~~/.mpvhub/bin/" .. exe })
    if ok and type(local_bin) == "string" and file_exists(local_bin) then
        return local_bin
    end
    local sdir = mp.get_script_directory()
    if sdir and sdir ~= "" then
        local sep = is_windows and "\\" or "/"
        local sibling = sdir .. sep .. exe
        if file_exists(sibling) then return sibling end
    end
    return exe
end

local function expand_path(p)
    if not p or p == "" then return "" end
    local ok, expanded = pcall(mp.command_native, { "expand-path", p })
    if ok and type(expanded) == "string" and expanded ~= "" then
        return expanded
    end
    return p
end

local function normalize_ipc_socket(sock)
    if type(sock) ~= "string" then return "" end
    local s = sock:gsub("^%s+", ""):gsub("%s+$", "")
    if s == "" then return "" end
    if not is_windows then
        return expand_path(s)
    end
    local low = s:lower()
    if low:sub(1, 9) == "\\\\.\\pipe\\" or low:sub(1, 9) == "\\\\?\\pipe\\" or s:find("://", 1, true) then
        return s
    end
    local trimmed = s:gsub("^[/\\]+", "")
    if trimmed == "" then return s end
    trimmed = trimmed:gsub("/", "\\")
    return "\\\\.\\pipe\\" .. trimmed
end

local function ensure_ipc_socket(bin)
    local existing = normalize_ipc_socket(mp.get_property("input-ipc-server"))
    if existing ~= "" then return existing end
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
        if not res or res.status ~= 0 or not res.stdout then return nil end
        local base = res.stdout:gsub("%s+$", ""):gsub("/+$", "")
        if base == "" then return nil end
        sock = string.format("%s/m-%d.sock", base, pid)
    end
    mp.set_property("input-ipc-server", sock)
    return sock
end

local function current_pid()
    if utils.getpid then return utils.getpid() end
    return 0
end

local function current_media_title()
    local t = mp.get_property("media-title")
    if t and t ~= "" then return t end
    local f = mp.get_property("filename")
    if f and f ~= "" then return f end
    return ""
end

local function open_studio()
    local bin = find_mpvhub_bin()
    local sock = ensure_ipc_socket(bin)
    local args = { bin, "studio" }
    local cfg_dir = resolve_mpv_config_dir()
    if cfg_dir ~= "" then
        table.insert(args, "--mpv-config-dir")
        table.insert(args, cfg_dir)
    end
    local pid = current_pid()
    if sock and sock ~= "" and pid > 0 then
        table.insert(args, "--attach-socket")
        table.insert(args, sock)
        table.insert(args, "--attach-pid")
        table.insert(args, tostring(pid))
        local title = current_media_title()
        if title ~= "" then
            table.insert(args, "--attach-title")
            table.insert(args, title)
        end
    end
    mp.command_native_async({
        name = "subprocess",
        args = args,
        playback_only = false,
        capture_stdout = false,
        capture_stderr = false,
        detach = true,
    }, function(ok, res)
        if (not ok) or (res and res.status and res.status ~= 0) then
            local loc = mp.get_property_native("user-data/mpvhub-locale") or resolve_effective_locale()
            if type(loc) == "string" and loc:lower():sub(1, 2) == "zh" then
                mp.osd_message("无法启动 mpvhub Studio（请确认 mpvhub 已在 PATH 或 ~~/.mpvhub/bin/ 中）", 3.5)
            else
                mp.osd_message("Failed to launch mpvhub Studio (ensure mpvhub is in PATH or ~~/.mpvhub/bin/)", 3.5)
            end
        end
    end)
end

-- Keep title synchronized for plain mpv instances when switching files,
-- and register automatically if input-ipc-server is already configured at startup.
local registered_once = false
local function sync_mpv_registration()
    local bin = find_mpvhub_bin()
    local sock = normalize_ipc_socket(mp.get_property("input-ipc-server"))
    local pid = current_pid()
    if sock == "" or pid <= 0 then return end
    registered_once = true
    local args = { bin, "register-mpv", "--mpv-pid", tostring(pid), "--mpv-socket", sock }
    local cfg_dir = resolve_mpv_config_dir()
    if cfg_dir ~= "" then
        table.insert(args, "--mpv-config-dir")
        table.insert(args, cfg_dir)
    end
    local title = current_media_title()
    if title ~= "" then
        table.insert(args, "--title")
        table.insert(args, title)
    end
    mp.command_native_async({ name = "subprocess", args = args, playback_only = false, detach = true }, function() end)
end

mp.register_event("file-loaded", function()
    if registered_once or normalize_ipc_socket(mp.get_property("input-ipc-server")) ~= "" then
        sync_mpv_registration()
    end
end)

mp.register_event("shutdown", function()
    if not registered_once then return end
    local pid = current_pid()
    if pid <= 0 then return end
    local bin = find_mpvhub_bin()
    pcall(mp.command_native, {
        name = "subprocess",
        args = { bin, "unregister-mpv", "--mpv-pid", tostring(pid) },
        playback_only = false,
        capture_stdout = false,
        capture_stderr = false,
    })
end)

mp.set_property("user-data/mpvhub-ready", "1")

mp.register_script_message("mpvhub-open", function()
    registered_once = true
    open_studio()
end)
if opts.open_key and opts.open_key ~= "" then
    mp.add_key_binding(opts.open_key, "mpvhub-open", function()
        registered_once = true
        open_studio()
    end)
end
