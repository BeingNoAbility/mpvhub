-- mpvhub/bookmarks — Thin Lua bridge for zero-dep Go ext-v1 Bookmarks & A-B Loop plugin.
-- Strictly adheres to frozen v1 conventions: reuses existing input-ipc-server, zero Ctrl+, hijacking.

local mp = require 'mp'
local utils = require 'mp.utils'
local options = require 'mp.options'

local opts = {
    daemon_path = "",
    config_path = "",
    cache_dir = "",
    key_add = "",
    key_prev = "",
}
options.read_options(opts, "mpvhub_bookmarks")

local is_windows = package.config:sub(1, 1) == '\\'
local started = false
local cmd_seq = 0
local mpvhub_locale = ""

do
    local init_loc = mp.get_property_native("user-data/mpvhub-locale")
    if type(init_loc) == "string" then mpvhub_locale = init_loc end
end

mp.observe_property("user-data/mpvhub-locale", "native", function(_, val)
    mpvhub_locale = (type(val) == "string") and val or ""
end)

local function is_zh_locale()
    local loc = mpvhub_locale
    if type(loc) ~= "string" or loc == "" then
        loc = mp.get_property_native("user-data/mpvhub-locale")
            or os.getenv("MPVHUB_LOCALE")
            or os.getenv("LC_ALL")
            or os.getenv("LC_MESSAGES")
            or os.getenv("LANG")
            or ""
    end
    return tostring(loc):lower():sub(1, 2) == "zh"
end

local function normalize_ipc_socket(p)
    if not p or p == "" then return "" end
    local s = p:gsub("^%s+", ""):gsub("%s+$", "")
    if s == "" then return "" end
    if not is_windows then return s end
    local low = s:lower()
    if low:sub(1, 9) == "\\\\.\\pipe\\" or low:sub(1, 9) == "\\\\?\\pipe\\" or s:find("://", 1, true) then
        return s
    end
    local trimmed = s:gsub("^[/\\]+", "")
    if trimmed == "" then return s end
    trimmed = trimmed:gsub("/", "\\")
    return "\\\\.\\pipe\\" .. trimmed
end

local function expand_path(p)
    if not p or p == "" then return "" end
    local ok, exp = pcall(mp.command_native, { "expand-path", p })
    if ok and type(exp) == "string" and exp ~= "" then return exp end
    return p
end

local function file_exists(p)
    if not p or p == "" then return false end
    local info = utils.file_info(p)
    return info ~= nil and not info.is_dir
end

local function resolve_script_dir()
    local dir = mp.get_script_directory()
    if dir and dir ~= "" then return dir end
    if mp.get_script_file then
        local ok, sf = pcall(mp.get_script_file)
        if ok and sf and sf ~= "" then
            local parent = utils.split_path(sf)
            if parent then return (parent:gsub("[\\/]+$", "")) end
        end
    end
    return ""
end

local function find_daemon_bin()
    local env_bin = os.getenv("MPVHUB_BOOKMARKS_BIN")
    if env_bin and env_bin ~= "" then return env_bin end
    if opts.daemon_path and opts.daemon_path ~= "" then return opts.daemon_path end
    local exe = is_windows and "mpvhub-bookmarks.exe" or "mpvhub-bookmarks"
    local sdir = resolve_script_dir()
    if sdir ~= "" then
        local sep = is_windows and "\\" or "/"
        local cand = sdir .. sep .. exe
        if file_exists(cand) then return cand end
    end
    return exe
end

local function ensure_ipc_socket(bin)
    local existing = mp.get_property("input-ipc-server")
    if existing and existing ~= "" then return normalize_ipc_socket(expand_path(existing)) end
    local pid = utils.getpid and utils.getpid() or math.random(10000, 99999)
    local sock
    if is_windows then
        sock = string.format("\\\\.\\pipe\\mpvhub-%d", pid)
    else
        local base = os.getenv("MPVHUB_RUNTIME_DIR")
        if not base or base == "" then
            local res = mp.command_native({
                name = "subprocess",
                args = { bin, "print-runtime-dir" },
                capture_stdout = true, capture_stderr = false, playback_only = false,
            })
            if res and res.status == 0 and res.stdout then
                base = res.stdout:gsub("%s+$", ""):gsub("/+$", "")
            end
        end
        if not base or base == "" then return nil end
        sock = string.format("%s/m-%d.sock", base, pid)
    end
    if not mp.set_property("input-ipc-server", sock) then return nil end
    return sock
end

local function send_cmd(cmd)
    if not started then
        if is_zh_locale() then
            mp.osd_message("Bookmarks 服务未运行", 1.5)
        else
            mp.osd_message("Bookmarks service is not running", 1.5)
        end
        return
    end
    cmd_seq = cmd_seq + 1
    mp.set_property("user-data/mpvhub-bookmarks-cmd", utils.format_json({ seq = cmd_seq, cmd = cmd }))
end

if opts.key_add and opts.key_add ~= "" then
    mp.add_key_binding(opts.key_add, "mpvhub-bookmarks-add", function() send_cmd("add") end)
end
if opts.key_prev and opts.key_prev ~= "" then
    mp.add_key_binding(opts.key_prev, "mpvhub-bookmarks-prev", function() send_cmd("jump_prev") end)
end
mp.register_script_message("mpvhub-bookmarks-add", function() send_cmd("add") end)
mp.register_script_message("mpvhub-bookmarks-prev", function() send_cmd("jump_prev") end)

local function start_daemon()
    if started then return end
    local bin = find_daemon_bin()
    local sock = ensure_ipc_socket(bin)
    if not sock then return end

    local cfg_dir = expand_path("~~/"):gsub("[\\/]+$", "")
    local cfg_path = opts.config_path
    if not cfg_path or cfg_path == "" then
        cfg_path = expand_path("~~/script-opts/mpvhub_bookmarks.json")
    end
    local pid = utils.getpid and utils.getpid() or 0
    local args = {
        bin, "--socket", sock, "--parent-pid", tostring(pid),
        "--mpv-config-dir", cfg_dir, "--config", cfg_path,
    }
    if opts.cache_dir and opts.cache_dir ~= "" then
        table.insert(args, "--cache-dir")
        table.insert(args, expand_path(opts.cache_dir))
    end
    local launched_at = mp.get_time()
    started = true
    mp.command_native_async({
        name = "subprocess", args = args, playback_only = false,
        capture_stdout = false, capture_stderr = false, detach = false,
    }, function(success, result, err)
        started = false
        local bad = (not success) or (result and result.status and result.status ~= 0 and not result.killed_by_us)
        if bad then
            local detail = tostring(err or (result and result.error_string) or (result and result.status) or "unknown")
            mp.msg.warn("mpvhub_bookmarks: daemon exited (" .. detail .. ") [bin=" .. tostring(bin) .. "]")
            if mp.get_time() - launched_at < 3.0 then
                if is_zh_locale() then
                    mp.osd_message("Bookmarks 扩展启动失败：请检查 mpvhub-bookmarks 执行权限", 3.5)
                else
                    mp.osd_message("Bookmarks extension failed to start: check mpvhub-bookmarks permissions", 3.5)
                end
            end
        end
    end)
end

start_daemon()
