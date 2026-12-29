"""IPC transport helpers for mpvhub/file-remote (Windows Named Pipes & Unix sockets)."""

import json
import math
import os
import socket
import time
from urllib.parse import urlparse

from file_remote_fs import _has_ctrl_newline_or_nul

MAX_IPC_LINE_BYTES = 4 * 1024 * 1024

if os.name == "nt":
    import ctypes
    from ctypes import wintypes

    _kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    _GENERIC_READ = 0x80000000
    _GENERIC_WRITE = 0x40000000
    _OPEN_EXISTING = 3
    _FILE_FLAG_OVERLAPPED = 0x40000000
    _SECURITY_SQOS_PRESENT = 0x00100000
    _SECURITY_IDENTIFICATION = 0x00010000
    _INVALID_HANDLE_VALUE = ctypes.c_void_p(-1).value
    _ERROR_IO_PENDING = 997
    _ERROR_BROKEN_PIPE = 109
    _ERROR_PIPE_BUSY = 231
    _ERROR_PIPE_NOT_CONNECTED = 233
    _ERROR_MORE_DATA = 234
    _WAIT_OBJECT_0 = 0
    _WAIT_TIMEOUT = 0x00000102
    _ULONG_PTR = ctypes.c_uint64 if ctypes.sizeof(ctypes.c_void_p) == 8 else ctypes.c_uint32

    class _OVERLAPPED(ctypes.Structure):
        _fields_ = [
            ("Internal", _ULONG_PTR),
            ("InternalHigh", _ULONG_PTR),
            ("Offset", wintypes.DWORD),
            ("OffsetHigh", wintypes.DWORD),
            ("hEvent", wintypes.HANDLE),
        ]

    def _init_kernel32() -> None:
        _ov_ptr = ctypes.POINTER(_OVERLAPPED)
        _dword_ptr = ctypes.POINTER(wintypes.DWORD)
        sigs = [
            (
                "CreateFileW",
                [
                    wintypes.LPCWSTR,
                    wintypes.DWORD,
                    wintypes.DWORD,
                    wintypes.LPVOID,
                    wintypes.DWORD,
                    wintypes.DWORD,
                    wintypes.HANDLE,
                ],
                wintypes.HANDLE,
            ),
            ("WaitNamedPipeW", [wintypes.LPCWSTR, wintypes.DWORD], wintypes.BOOL),
            (
                "CreateEventW",
                [wintypes.LPVOID, wintypes.BOOL, wintypes.BOOL, wintypes.LPCWSTR],
                wintypes.HANDLE,
            ),
            ("ResetEvent", [wintypes.HANDLE], wintypes.BOOL),
            (
                "ReadFile",
                [wintypes.HANDLE, wintypes.LPVOID, wintypes.DWORD, _dword_ptr, _ov_ptr],
                wintypes.BOOL,
            ),
            (
                "WriteFile",
                [wintypes.HANDLE, wintypes.LPCVOID, wintypes.DWORD, _dword_ptr, _ov_ptr],
                wintypes.BOOL,
            ),
            ("WaitForSingleObject", [wintypes.HANDLE, wintypes.DWORD], wintypes.DWORD),
            (
                "GetOverlappedResult",
                [wintypes.HANDLE, _ov_ptr, _dword_ptr, wintypes.BOOL],
                wintypes.BOOL,
            ),
            ("CancelIoEx", [wintypes.HANDLE, _ov_ptr], wintypes.BOOL),
            ("CloseHandle", [wintypes.HANDLE], wintypes.BOOL),
        ]
        for name, argtypes, restype in sigs:
            fn = getattr(_kernel32, name)
            fn.argtypes = argtypes
            fn.restype = restype

    _init_kernel32()


def _extract_ipc_response(recv_buf: bytearray, req_id: int):
    """Consume complete JSON lines from recv_buf and return the matching response."""
    while b"\n" in recv_buf:
        nl = recv_buf.index(b"\n")
        raw_line = bytes(recv_buf[:nl]).strip()
        del recv_buf[: nl + 1]
        if not raw_line:
            continue
        try:
            obj = json.loads(raw_line.decode("utf-8", errors="replace"))
        except json.JSONDecodeError:
            continue
        if isinstance(obj, dict) and obj.get("request_id") == req_id:
            if obj.get("error") != "success":
                raise RuntimeError(f"mpv IPC error: {obj.get('error') or 'unknown'}")
            return obj
    return None


def _win_wait_overlapped(pipe_h, ov, event_h, deadline: float, op_name: str) -> tuple[int, int]:
    rem_ms = max(0, int((deadline - time.monotonic()) * 1000))
    wait_rc = _kernel32.WaitForSingleObject(event_h, rem_ms)
    nbytes = wintypes.DWORD(0)
    if wait_rc == _WAIT_OBJECT_0:
        ok = _kernel32.GetOverlappedResult(pipe_h, ctypes.byref(ov), ctypes.byref(nbytes), False)
        if ok:
            return nbytes.value, 0
        return nbytes.value, ctypes.get_last_error()
    _kernel32.CancelIoEx(pipe_h, ctypes.byref(ov))
    _kernel32.GetOverlappedResult(pipe_h, ctypes.byref(ov), ctypes.byref(nbytes), True)
    if wait_rc == _WAIT_TIMEOUT:
        raise TimeoutError(f"mpv named pipe {op_name} timed out")
    err = ctypes.get_last_error()
    raise OSError(None, f"WaitForSingleObject failed during {op_name}", None, err)


def _win_open_pipe(pipe_path: str, deadline: float):
    flags = _FILE_FLAG_OVERLAPPED | _SECURITY_SQOS_PRESENT | _SECURITY_IDENTIFICATION
    while True:
        h = _kernel32.CreateFileW(
            pipe_path,
            _GENERIC_READ | _GENERIC_WRITE,
            0,
            None,
            _OPEN_EXISTING,
            flags,
            None,
        )
        if h is not None and h != _INVALID_HANDLE_VALUE:
            return h
        err = ctypes.get_last_error()
        if err == _ERROR_PIPE_BUSY:
            rem = deadline - time.monotonic()
            if rem <= 0:
                raise TimeoutError("mpv named pipe busy timed out")
            wait_ms = max(1, min(50, int(rem * 1000)))
            if not _kernel32.WaitNamedPipeW(pipe_path, wait_ms):
                time.sleep(min(0.02, max(0.001, deadline - time.monotonic())))
            continue
        raise OSError(None, f"failed to open mpv named pipe (winerror={err})", None, err)


def _win_write_all(pipe_h, event_h, payload: bytes, deadline: float) -> None:
    offset = 0
    while offset < len(payload):
        if time.monotonic() >= deadline:
            raise TimeoutError("mpv named pipe write timed out")
        chunk = payload[offset:]
        wbuf = ctypes.create_string_buffer(chunk, len(chunk))
        ov = _OVERLAPPED()
        ov.hEvent = event_h
        _kernel32.ResetEvent(event_h)
        written = wintypes.DWORD(0)
        ok = _kernel32.WriteFile(pipe_h, wbuf, len(chunk), ctypes.byref(written), ctypes.byref(ov))
        if ok:
            n = written.value
        else:
            err = ctypes.get_last_error()
            if err != _ERROR_IO_PENDING:
                raise OSError(None, f"mpv named pipe write failed (winerror={err})", None, err)
            n, werr = _win_wait_overlapped(pipe_h, ov, event_h, deadline, "write")
            if werr != 0:
                raise OSError(None, f"mpv named pipe write failed (winerror={werr})", None, werr)
        if n <= 0:
            raise RuntimeError("mpv named pipe write returned 0 bytes")
        offset += n


def _win_read_chunk(pipe_h, event_h, rbuf, deadline: float) -> tuple[bytes, bool]:
    ov = _OVERLAPPED()
    ov.hEvent = event_h
    _kernel32.ResetEvent(event_h)
    nread = wintypes.DWORD(0)
    ok = _kernel32.ReadFile(pipe_h, rbuf, len(rbuf), ctypes.byref(nread), ctypes.byref(ov))
    if ok:
        return (rbuf.raw[: nread.value], nread.value == 0)
    err = ctypes.get_last_error()
    if err == _ERROR_IO_PENDING:
        n, rerr = _win_wait_overlapped(pipe_h, ov, event_h, deadline, "read")
        data = rbuf.raw[:n] if n > 0 else b""
        if rerr in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED) or (n == 0 and rerr == 0):
            return data, True
        if rerr in (0, _ERROR_MORE_DATA):
            return data, False
        raise OSError(None, f"mpv named pipe read failed (winerror={rerr})", None, rerr)
    if err == _ERROR_MORE_DATA:
        return (rbuf.raw[: nread.value] if nread.value > 0 else b""), False
    if err in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED):
        return b"", True
    raise OSError(None, f"mpv named pipe read failed (winerror={err})", None, err)


def _mpv_ipc_cmd_windows(pipe_path: str, cmd: list, timeout: float = 2.0) -> dict:
    req_id = 1
    payload = (json.dumps({"command": cmd, "request_id": req_id}) + "\n").encode("utf-8")
    deadline = time.monotonic() + max(0.05, float(timeout))

    pipe_h = None
    event_h = None
    try:
        pipe_h = _win_open_pipe(pipe_path, deadline)
        event_h = _kernel32.CreateEventW(None, True, False, None)
        if not event_h:
            err = ctypes.get_last_error()
            raise OSError(None, f"CreateEventW failed (winerror={err})", None, err)

        _win_write_all(pipe_h, event_h, payload, deadline)

        recv_buf = bytearray()
        rbuf = ctypes.create_string_buffer(4096)
        eof = False
        while True:
            resp = _extract_ipc_response(recv_buf, req_id)
            if resp is not None:
                return resp
            if eof:
                break
            if time.monotonic() >= deadline:
                raise TimeoutError("mpv named pipe read timed out")
            if len(recv_buf) > MAX_IPC_LINE_BYTES:
                raise RuntimeError("mpv IPC line exceeded size limit")
            chunk, eof = _win_read_chunk(pipe_h, event_h, rbuf, deadline)
            if chunk:
                recv_buf.extend(chunk)
        raise RuntimeError("mpv named pipe returned EOF before response")
    finally:
        if event_h:
            _kernel32.CloseHandle(event_h)
        if pipe_h is not None and pipe_h != _INVALID_HANDLE_VALUE:
            _kernel32.CloseHandle(pipe_h)


def _mpv_ipc_cmd_unix(sock_path: str, cmd: list, timeout: float = 2.0) -> dict:
    req_id = 1
    deadline = time.monotonic() + max(0.05, float(timeout))
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    try:
        s.settimeout(max(0.05, deadline - time.monotonic()))
        s.connect(sock_path)
        payload = (json.dumps({"command": cmd, "request_id": req_id}) + "\n").encode("utf-8")
        view = memoryview(payload)
        sent = 0
        while sent < len(payload):
            rem = deadline - time.monotonic()
            if rem <= 0:
                raise TimeoutError("mpv IPC write timed out")
            s.settimeout(rem)
            n = s.send(view[sent:])
            if n <= 0:
                raise RuntimeError("mpv IPC socket closed during write")
            sent += n
        recv_buf = bytearray()
        eof = False
        while True:
            resp = _extract_ipc_response(recv_buf, req_id)
            if resp is not None:
                return resp
            if eof:
                break
            rem = deadline - time.monotonic()
            if rem <= 0:
                raise TimeoutError("mpv IPC read timed out")
            if len(recv_buf) > MAX_IPC_LINE_BYTES:
                raise RuntimeError("mpv IPC line exceeded size limit")
            s.settimeout(rem)
            chunk = s.recv(4096)
            if not chunk:
                eof = True
            else:
                recv_buf.extend(chunk)
    finally:
        s.close()
    raise RuntimeError("mpv IPC returned EOF before response")


def mpv_ipc_cmd(sock_path: str, cmd: list, timeout: float = 2.0) -> dict:
    if not sock_path:
        raise RuntimeError("mpv IPC socket not configured")
    if os.name == "nt":
        return _mpv_ipc_cmd_windows(sock_path, cmd, timeout=timeout)
    return _mpv_ipc_cmd_unix(sock_path, cmd, timeout=timeout)


def _parse_mpv_loop_file(val) -> bool:
    if isinstance(val, bool):
        return val
    if isinstance(val, (int, float)):
        return val > 0
    if isinstance(val, str):
        low = val.strip().lower()
        if low in ("", "no", "false", "0"):
            return False
        if low in ("inf", "yes", "true", "force"):
            return True
        try:
            return int(low) > 0
        except ValueError:
            return False
    return False


def query_live_mpv_props(sock: str, timeout: float):
    """Best-effort query of speed, loop-file, and path from live mpv IPC."""
    speed_known, new_speed = False, None
    loop_known, new_loop = False, None
    path_known, live_path = False, ""

    try:
        val = mpv_ipc_cmd(sock, ["get_property", "speed"], timeout=timeout).get("data")
        if isinstance(val, (int, float)) and not isinstance(val, bool) and math.isfinite(float(val)):
            new_speed = max(0.25, min(4.0, round(float(val), 4)))
            speed_known = True
    except (OSError, TimeoutError):
        return None
    except RuntimeError:
        pass

    try:
        resp = mpv_ipc_cmd(sock, ["get_property", "loop-file"], timeout=timeout)
        new_loop = _parse_mpv_loop_file(resp.get("data"))
        loop_known = True
    except (OSError, TimeoutError):
        return None
    except RuntimeError:
        pass

    try:
        raw_path = mpv_ipc_cmd(sock, ["get_property", "path"], timeout=timeout).get("data")
        live_path = raw_path.strip() if isinstance(raw_path, str) else ""
        path_known = True
    except (OSError, TimeoutError):
        return None
    except RuntimeError as exc:
        if "property unavailable" in str(exc).lower():
            live_path = ""
            path_known = True

    return speed_known, new_speed, loop_known, new_loop, path_known, live_path


def resolve_live_mpv_path(sock: str, live_path: str, raw_root: str, timeout: float) -> tuple[str, str]:
    """Resolve live mpv path into (rel_under_root, display_basename)."""
    if "://" in live_path:
        parsed_path = urlparse(live_path).path
        return "", os.path.basename(parsed_path.rstrip("/")) or live_path
    resolved_input = live_path
    if not os.path.isabs(resolved_input):
        try:
            wd = mpv_ipc_cmd(sock, ["get_property", "working-directory"], timeout=timeout).get("data")
            if isinstance(wd, str) and wd.strip():
                resolved_input = os.path.join(wd.strip(), resolved_input)
        except (OSError, TimeoutError, RuntimeError):
            pass
    real_path = os.path.realpath(resolved_input)
    display = os.path.basename(real_path) or os.path.basename(live_path)
    stripped_root = str(raw_root or "").strip()
    if stripped_root and not _has_ctrl_newline_or_nul(stripped_root):
        root = os.path.realpath(os.path.expanduser(stripped_root))
        try:
            common = os.path.commonpath([os.path.normcase(root), os.path.normcase(real_path)])
            if common == os.path.normcase(root) and os.path.normcase(real_path) != os.path.normcase(root):
                return os.path.relpath(real_path, root).replace("\\", "/"), display
        except ValueError:
            pass
    return "", display
