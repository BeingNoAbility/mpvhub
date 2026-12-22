-- mpvhub/file-remote — Thin Lua bridge for cross-language Python ext-v1 media browser.
-- Strictly adheres to frozen v1 conventions: reuses existing input-ipc-server, zero Ctrl+, hijacking.

local mp = require 'mp'
local utils = require 'mp.utils'
local options = require 'mp.options'

local opts = {
    python_bin = "",
    root_dir = "",
    media_exts = "mkv,mp4,webm,avi,mov,flac,mp3,m4a,opus",
    show_hidden = false,
    sort_by = "name",
    loop_file = false,
    speed = 1.0,
    config_path = "",
}
options.read_options(opts, "mpvhub_file_remote")

local is_windows = package.config:sub(1, 1) == '\\'
local started = false

local function expand_path(p)
    if not p or p == "" then return "" end
    local ok, exp = pcall(mp.command_native, { "expand-path", p })
    if ok and type(exp) == "string" and exp ~= "" then
        return exp
    end
    return p
end

local function file_exists(p)
    if not p or p == "" then return false end
    local info = utils.file_info(p)
    return info ~= nil and not info.is_dir
end

local function find_mpvhub_bin()
    local env_bin = os.getenv("MPVHUB_BIN")
    if env_bin and env_bin ~= "" then return env_bin end
    local exe = is_windows and "mpvhub.exe" or "mpvhub"
    local local_bin = expand_path("~~/.mpvhub/bin/" .. exe)
    if file_exists(local_bin) then return local_bin end
    return exe
end

local function ensure_ipc_socket()
    local existing = mp.get_property("input-ipc-server")
    if existing and existing ~= "" then
        return expand_path(existing)
    end
    local pid = utils.getpid and utils.getpid() or math.random(10000, 99999)
    local sock
    if is_windows then
        sock = string.format("\\\\.\\pipe\\mpvhub-%d", pid)
    else
        local base = os.getenv("MPVHUB_RUNTIME_DIR")
        if not base or base == "" then
            local res = mp.command_native({
                name = "subprocess",
                args = { find_mpvhub_bin(), "print-runtime-dir" },
                capture_stdout = true,
                capture_stderr = false,
                playback_only = false,
            })
            if res and res.status == 0 and res.stdout then
                base = res.stdout:gsub("%s+$", ""):gsub("/+$", "")
            end
        end
        if not base or base == "" then return nil end
        sock = string.format("%s/m-%d.sock", base, pid)
    end
    local ok = mp.set_property("input-ipc-server", sock)
    if not ok then return nil end
    return sock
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

local function start_server()
    if started then return end
    local sock = ensure_ipc_socket()
    if not sock then return end

    local py_bin = opts.python_bin
    if not py_bin or py_bin == "" then
        py_bin = os.getenv("MPVHUB_PYTHON_BIN") or (is_windows and "python" or "python3")
    end
    local sdir = resolve_script_dir()
    local sep = is_windows and "\\" or "/"
    local py_script = sdir .. sep .. "file_remote_server.py"
    if not file_exists(py_script) then
        mp.msg.warn("mpvhub_file_remote: missing " .. tostring(py_script))
        return
    end

    local cfg_dir = expand_path("~~/"):gsub("[\\/]+$", "")
    local cfg_path = opts.config_path
    if not cfg_path or cfg_path == "" then
        cfg_path = expand_path("~~/script-opts/mpvhub_file_remote.conf")
    end

    local pid = utils.getpid and utils.getpid() or 0
    local args = {
        py_bin, py_script,
        "--mpv-pid", tostring(pid),
        "--mpv-socket", sock,
        "--mpv-config-dir", cfg_dir,
        "--config", cfg_path,
    }
    if opts.root_dir and opts.root_dir ~= "" then
        table.insert(args, "--root-dir")
        table.insert(args, expand_path(opts.root_dir))
    end

    local launched_at = mp.get_time()
    started = true
    mp.command_native_async({
        name = "subprocess",
        args = args,
        playback_only = false,
        capture_stdout = false,
        capture_stderr = false,
        detach = false,
    }, function(success, result, err)
        started = false
        local bad = (not success) or (result and result.status and result.status ~= 0 and not result.killed_by_us)
        if bad then
            local detail = tostring(err or (result and result.error_string) or (result and result.status) or "unknown")
            mp.msg.warn("mpvhub_file_remote: Python 扩展启动失败 (" .. detail .. ") [python=" .. tostring(py_bin) .. "]")
            if mp.get_time() - launched_at < 3.0 then
                mp.osd_message("File Remote 启动失败：请确认已安装 python3 或配置 python_bin", 3.5)
            end
        end
    end)
end

start_server()
