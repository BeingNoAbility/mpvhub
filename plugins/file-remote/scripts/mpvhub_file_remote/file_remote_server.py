#!/usr/bin/env python3
"""mpvhub/file-remote — Clean-room zero-dependency Python 3 ext-v1 L3 media browser extension.
Hosted via `mpvhub ext-serve` (zero OS-specific watchdog/registration boilerplate).
Inspired by cogentredtester/file-browser (MIT).
"""
import argparse, hmac, json, math, ntpath, os, posixpath, re, secrets, signal, socket, stat, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PLUGIN_ID = "mpvhub/file-remote"
DISPLAY_NAME_EN = "Remote Media Browser"
DISPLAY_NAME_ZH = "手机远程选片"
CONFIG_REL = "script-opts/mpvhub_file_remote.conf"
DEFAULT_EXTS = ["mkv", "mp4", "webm", "avi", "mov", "flac", "mp3", "m4a", "opus"]
MAX_BODY_BYTES = 1024 * 1024
MAX_IPC_LINE_BYTES = 4 * 1024 * 1024
RE_MEDIA_EXT = re.compile(r"^[a-z0-9]+$")
COMPANION_TUNE_ALLOWED_KEYS = frozenset({"loopFile", "speed", "sortBy", "clientSeq"})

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

    _kernel32.CreateFileW.argtypes = [
        wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD,
        wintypes.LPVOID, wintypes.DWORD, wintypes.DWORD, wintypes.HANDLE,
    ]
    _kernel32.CreateFileW.restype = wintypes.HANDLE
    _kernel32.WaitNamedPipeW.argtypes = [wintypes.LPCWSTR, wintypes.DWORD]
    _kernel32.WaitNamedPipeW.restype = wintypes.BOOL
    _kernel32.CreateEventW.argtypes = [wintypes.LPVOID, wintypes.BOOL, wintypes.BOOL, wintypes.LPCWSTR]
    _kernel32.CreateEventW.restype = wintypes.HANDLE
    _kernel32.ResetEvent.argtypes = [wintypes.HANDLE]
    _kernel32.ResetEvent.restype = wintypes.BOOL
    _kernel32.ReadFile.argtypes = [
        wintypes.HANDLE, wintypes.LPVOID, wintypes.DWORD,
        ctypes.POINTER(wintypes.DWORD), ctypes.POINTER(_OVERLAPPED),
    ]
    _kernel32.ReadFile.restype = wintypes.BOOL
    _kernel32.WriteFile.argtypes = [
        wintypes.HANDLE, wintypes.LPCVOID, wintypes.DWORD,
        ctypes.POINTER(wintypes.DWORD), ctypes.POINTER(_OVERLAPPED),
    ]
    _kernel32.WriteFile.restype = wintypes.BOOL
    _kernel32.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
    _kernel32.WaitForSingleObject.restype = wintypes.DWORD
    _kernel32.GetOverlappedResult.argtypes = [
        wintypes.HANDLE, ctypes.POINTER(_OVERLAPPED),
        ctypes.POINTER(wintypes.DWORD), wintypes.BOOL,
    ]
    _kernel32.GetOverlappedResult.restype = wintypes.BOOL
    _kernel32.CancelIoEx.argtypes = [wintypes.HANDLE, ctypes.POINTER(_OVERLAPPED)]
    _kernel32.CancelIoEx.restype = wintypes.BOOL
    _kernel32.CloseHandle.argtypes = [wintypes.HANDLE]
    _kernel32.CloseHandle.restype = wintypes.BOOL


def _parse_started_at(raw: str) -> int:
    try:
        val = int((raw or "").strip())
        if val > 0:
            return val
    except ValueError:
        pass
    return int(time.time() * 1000)


INSTANCE_ID = os.environ.get("MPVHUB_INSTANCE_ID") or secrets.token_hex(4)
STARTED_AT = _parse_started_at(os.environ.get("MPVHUB_STARTED_AT", ""))
RPC_SECRET = os.environ.get("MPVHUB_EXT_SECRET", "")


def is_zh(locale: str) -> bool:
    return (locale or "").strip().lower().startswith("zh")


def parse_conf_kv(text: str) -> dict:
    out = {}
    for line in text.replace("\r\n", "\n").split("\n"):
        s = line.strip()
        if not s or s.startswith("#") or "=" not in s:
            continue
        k, v = s.split("=", 1)
        out[k.strip()] = v.strip()
    return out


def _has_ctrl_newline_or_nul(s: str) -> bool:
    return "\r" in s or "\n" in s or "\x00" in s


def _validate_media_exts(raw_exts) -> list[str]:
    if not isinstance(raw_exts, list):
        raise ValueError("mediaExts must be a list")
    cleaned = []
    seen = set()
    for item in raw_exts:
        if not isinstance(item, str):
            raise ValueError("mediaExts entries must be strings")
        if _has_ctrl_newline_or_nul(item):
            raise ValueError("mediaExts entries must not contain CR, LF, or NUL")
        s = item.strip(" \t").lower()
        if s.startswith("."):
            s = s[1:]
        if not s:
            continue
        if not RE_MEDIA_EXT.match(s):
            raise ValueError(f"invalid media extension: {s!r}")
        if s not in seen:
            seen.add(s)
            cleaned.append(s)
    if not cleaned:
        raise ValueError("mediaExts must contain at least one valid extension")
    return cleaned


_WIN_HIDDEN_SYSTEM_MASK = (
    getattr(stat, "FILE_ATTRIBUTE_HIDDEN", 0x2)
    | getattr(stat, "FILE_ATTRIBUTE_SYSTEM", 0x4)
)


def _is_win_hidden_or_system_stat(st) -> bool:
    if os.name != "nt":
        return False
    return bool(getattr(st, "st_file_attributes", 0) & _WIN_HIDDEN_SYSTEM_MASK)


def _has_win_hidden_ancestor(root: str, abs_path: str) -> bool:
    """Return True if any path segment strictly below root carries Windows HIDDEN or SYSTEM attributes.

    Never inspect ``root`` itself because Windows drive roots (e.g. ``C:\\``)
    carry ``FILE_ATTRIBUTE_HIDDEN | FILE_ATTRIBUTE_SYSTEM`` (0x16).
    """
    if os.name != "nt":
        return False
    try:
        rel = os.path.relpath(abs_path, root)
    except ValueError:
        return True
    if not rel or rel == ".":
        return False
    cur = root
    for seg in re.split(r"[/\\]", rel):
        if not seg or seg == ".":
            continue
        if seg == "..":
            return True
        cur = os.path.join(cur, seg)
        try:
            st = os.lstat(cur)
        except PermissionError:
            return True
        except OSError:
            return False
        if _is_win_hidden_or_system_stat(st):
            return True
    return False


def _has_hidden_segment(rel_path: str) -> bool:
    if not rel_path:
        return False
    for seg in re.split(r"[/\\]", rel_path):
        if seg and seg != "." and seg.startswith("."):
            return True
    return False


def render_conf_preserving_comments(orig_text: str, updates: dict) -> str:
    """Line-preserving .conf serializer for non-JSON ext-v1 renderedText saves."""
    safe_updates = {}
    for k, v in updates.items():
        ks = str(k)
        vs = str(v)
        if not ks or "=" in ks or _has_ctrl_newline_or_nul(ks):
            raise ValueError("invalid config key")
        if _has_ctrl_newline_or_nul(vs):
            raise ValueError(f"invalid control character in config value for {ks}")
        safe_updates[ks] = vs

    lines = orig_text.replace("\r\n", "\n").split("\n") if orig_text.strip() else [
        "# mpvhub/file-remote configuration",
        "# Managed via mpvhub Studio (comments and unknown keys are preserved on save)",
    ]
    seen = set()
    out = []
    for line in lines:
        s = line.strip()
        if s and not s.startswith("#") and "=" in s:
            k = s.split("=", 1)[0].strip()
            if k in safe_updates:
                out.append(f"{k}={safe_updates[k]}")
                seen.add(k)
                continue
        out.append(line)
    for k, v in safe_updates.items():
        if k not in seen:
            out.append(f"{k}={v}")
    return "\n".join(out).rstrip("\n") + "\n"


def _win_wait_overlapped(pipe_h, ov, event_h, deadline: float, op_name: str) -> tuple[int, int]:
    rem_ms = max(0, int((deadline - time.monotonic()) * 1000))
    wait_rc = _kernel32.WaitForSingleObject(event_h, rem_ms)
    nbytes = wintypes.DWORD(0)
    if wait_rc == _WAIT_OBJECT_0:
        ok = _kernel32.GetOverlappedResult(pipe_h, ctypes.byref(ov), ctypes.byref(nbytes), False)
        if ok:
            return nbytes.value, 0
        err = ctypes.get_last_error()
        return nbytes.value, err
    _kernel32.CancelIoEx(pipe_h, ctypes.byref(ov))
    _kernel32.GetOverlappedResult(pipe_h, ctypes.byref(ov), ctypes.byref(nbytes), True)
    if wait_rc == _WAIT_TIMEOUT:
        raise TimeoutError(f"mpv named pipe {op_name} timed out")
    err = ctypes.get_last_error()
    raise OSError(None, f"WaitForSingleObject failed during {op_name}", None, err)


def _mpv_ipc_cmd_windows(pipe_path: str, cmd: list, timeout: float = 2.0) -> dict:
    req_id = 1
    payload = (json.dumps({"command": cmd, "request_id": req_id}) + "\n").encode("utf-8")
    deadline = time.monotonic() + max(0.05, float(timeout))
    flags = _FILE_FLAG_OVERLAPPED | _SECURITY_SQOS_PRESENT | _SECURITY_IDENTIFICATION

    pipe_h = None
    event_h = None
    try:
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
                pipe_h = h
                break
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

        event_h = _kernel32.CreateEventW(None, True, False, None)
        if not event_h:
            err = ctypes.get_last_error()
            raise OSError(None, f"CreateEventW failed (winerror={err})", None, err)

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
                if err == _ERROR_IO_PENDING:
                    n, werr = _win_wait_overlapped(pipe_h, ov, event_h, deadline, "write")
                    if werr != 0:
                        raise OSError(None, f"mpv named pipe write failed (winerror={werr})", None, werr)
                else:
                    raise OSError(None, f"mpv named pipe write failed (winerror={err})", None, err)
            if n <= 0:
                raise RuntimeError("mpv named pipe write returned 0 bytes")
            offset += n

        recv_buf = bytearray()
        rbuf = ctypes.create_string_buffer(4096)
        eof = False
        while True:
            while b"\n" in recv_buf:
                nl = recv_buf.index(b"\n")
                raw_line = bytes(recv_buf[:nl]).strip()
                del recv_buf[:nl + 1]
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
            if eof:
                break
            if time.monotonic() >= deadline:
                raise TimeoutError("mpv named pipe read timed out")
            if len(recv_buf) > MAX_IPC_LINE_BYTES:
                raise RuntimeError("mpv IPC line exceeded size limit")
            ov = _OVERLAPPED()
            ov.hEvent = event_h
            _kernel32.ResetEvent(event_h)
            nread = wintypes.DWORD(0)
            ok = _kernel32.ReadFile(pipe_h, rbuf, len(rbuf), ctypes.byref(nread), ctypes.byref(ov))
            if ok:
                n = nread.value
                if n == 0:
                    eof = True
                else:
                    recv_buf.extend(rbuf.raw[:n])
            else:
                err = ctypes.get_last_error()
                if err == _ERROR_IO_PENDING:
                    n, rerr = _win_wait_overlapped(pipe_h, ov, event_h, deadline, "read")
                    if n > 0:
                        recv_buf.extend(rbuf.raw[:n])
                    if rerr in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED):
                        eof = True
                    elif rerr not in (0, _ERROR_MORE_DATA):
                        raise OSError(None, f"mpv named pipe read failed (winerror={rerr})", None, rerr)
                    elif n == 0 and rerr == 0:
                        eof = True
                elif err == _ERROR_MORE_DATA:
                    if nread.value > 0:
                        recv_buf.extend(rbuf.raw[:nread.value])
                elif err in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED):
                    eof = True
                else:
                    raise OSError(None, f"mpv named pipe read failed (winerror={err})", None, err)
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
            while b"\n" in recv_buf:
                nl = recv_buf.index(b"\n")
                raw_line = bytes(recv_buf[:nl]).strip()
                del recv_buf[:nl + 1]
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


def default_media_root() -> str:
    """Prefer dedicated OS video library (~/Videos or ~/Movies) instead of exposing all of ~."""
    home = os.path.expanduser("~")
    for name in ("Videos", "Movies"):
        cand = os.path.join(home, name)
        if os.path.isdir(cand):
            return cand
    return ""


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


class FileRemoteApp:
    def __init__(self, mpv_socket: str, config_path: str, cli_root: str, admin_only: bool = False):
        self.lock = threading.Lock()
        self.admin_only = bool(admin_only)
        self.mpv_socket = "" if self.admin_only else mpv_socket
        self.config_path = config_path
        self.revision = 1
        self.last_seq = 0
        self.cfg = {
            "rootDir": cli_root or default_media_root(),
            "mediaExts": list(DEFAULT_EXTS),
            "showHidden": False,
            "sortBy": "name",
            "loopFile": False,
            "speed": 1.0,
        }
        self.current_file = ""
        self.current_file_display = ""
        self.reload_from_disk(config_path)
        if cli_root:
            self.cfg["rootDir"] = cli_root

    def sync_live_mpv_state(self, timeout: float = 0.35) -> None:
        """Best-effort on-demand sync of live mpv path, speed, and loop-file in online mode."""
        if self.admin_only or not self.mpv_socket:
            return
        sock = self.mpv_socket

        speed_known = False
        new_speed = None
        loop_known = False
        new_loop = None
        path_known = False
        live_path = ""

        try:
            resp = mpv_ipc_cmd(sock, ["get_property", "speed"], timeout=timeout)
            val = resp.get("data")
            if isinstance(val, (int, float)) and not isinstance(val, bool) and math.isfinite(float(val)):
                new_speed = max(0.25, min(4.0, round(float(val), 4)))
                speed_known = True
        except (OSError, TimeoutError):
            return
        except RuntimeError:
            pass

        try:
            resp = mpv_ipc_cmd(sock, ["get_property", "loop-file"], timeout=timeout)
            new_loop = _parse_mpv_loop_file(resp.get("data"))
            loop_known = True
        except (OSError, TimeoutError):
            return
        except RuntimeError:
            pass

        try:
            resp = mpv_ipc_cmd(sock, ["get_property", "path"], timeout=timeout)
            raw_path = resp.get("data")
            if isinstance(raw_path, str):
                live_path = raw_path.strip()
            else:
                live_path = ""
            path_known = True
        except (OSError, TimeoutError):
            return
        except RuntimeError as exc:
            if "property unavailable" in str(exc).lower():
                live_path = ""
                path_known = True

        new_rel = ""
        new_display = ""
        if path_known and live_path:
            if "://" in live_path:
                parsed_path = urlparse(live_path).path
                new_display = os.path.basename(parsed_path.rstrip("/")) or live_path
            else:
                resolved_input = live_path
                if not os.path.isabs(resolved_input):
                    try:
                        wd_resp = mpv_ipc_cmd(sock, ["get_property", "working-directory"], timeout=timeout)
                        wd = wd_resp.get("data")
                        if isinstance(wd, str) and wd.strip():
                            resolved_input = os.path.join(wd.strip(), resolved_input)
                    except (OSError, TimeoutError, RuntimeError):
                        pass
                real_path = os.path.realpath(resolved_input)
                new_display = os.path.basename(real_path) or os.path.basename(live_path)
                with self.lock:
                    raw_root = str(self.cfg.get("rootDir") or "").strip()
                if raw_root and not _has_ctrl_newline_or_nul(raw_root):
                    root = os.path.realpath(os.path.expanduser(raw_root))
                    try:
                        common = os.path.commonpath([os.path.normcase(root), os.path.normcase(real_path)])
                        if common == os.path.normcase(root) and os.path.normcase(real_path) != os.path.normcase(root):
                            new_rel = os.path.relpath(real_path, root).replace("\\", "/")
                    except ValueError:
                        pass

        with self.lock:
            changed = False
            if path_known:
                if self.current_file != new_rel or self.current_file_display != new_display:
                    self.current_file = new_rel
                    self.current_file_display = new_display
                    changed = True
            if speed_known and new_speed is not None:
                if abs(float(self.cfg["speed"]) - new_speed) > 1e-4:
                    self.cfg["speed"] = new_speed
                    changed = True
            if loop_known and new_loop is not None:
                if bool(self.cfg["loopFile"]) != new_loop:
                    self.cfg["loopFile"] = new_loop
                    changed = True
            if changed:
                self.revision += 1

    def reload_from_disk(self, path: str):
        if path and not self.config_path:
            self.config_path = path
        if not path or not os.path.isfile(path):
            return
        try:
            with open(path, encoding="utf-8") as fh:
                kv = parse_conf_kv(fh.read())
        except OSError:
            return
        with self.lock:
            if kv.get("root_dir") and not _has_ctrl_newline_or_nul(kv["root_dir"]):
                self.cfg["rootDir"] = os.path.expanduser(kv["root_dir"])
            if kv.get("media_exts"):
                exts = []
                seen_exts = set()
                for raw_e in kv["media_exts"].split(","):
                    e = raw_e.strip(" \t").lower()
                    if e.startswith("."):
                        e = e[1:]
                    if e and RE_MEDIA_EXT.match(e) and e not in seen_exts:
                        seen_exts.add(e)
                        exts.append(e)
                if exts:
                    self.cfg["mediaExts"] = exts
            if "show_hidden" in kv:
                self.cfg["showHidden"] = kv["show_hidden"].lower() in ("yes", "true", "1")
            if kv.get("sort_by") in ("name", "mtime"):
                self.cfg["sortBy"] = kv["sort_by"]
            if "loop_file" in kv:
                self.cfg["loopFile"] = kv["loop_file"].lower() in ("yes", "true", "1")
            if kv.get("speed"):
                try:
                    sp = float(kv["speed"])
                    if math.isfinite(sp):
                        self.cfg["speed"] = max(0.25, min(4.0, sp))
                except ValueError:
                    pass
            self.revision += 1

    def _safe_dir(self, rel_parent: str) -> tuple[str, str]:
        if rel_parent is None:
            rel_parent = ""
        if not isinstance(rel_parent, str):
            raise ValueError("invalid path")
        if rel_parent:
            if _has_ctrl_newline_or_nul(rel_parent):
                raise ValueError("path escapes configured root_dir")
            if rel_parent.startswith(("/", "\\")):
                raise ValueError("path escapes configured root_dir")
            if os.path.isabs(rel_parent) or ntpath.isabs(rel_parent) or posixpath.isabs(rel_parent):
                raise ValueError("path escapes configured root_dir")
            if os.path.splitdrive(rel_parent)[0] or ntpath.splitdrive(rel_parent)[0]:
                raise ValueError("path escapes configured root_dir")
            parts = re.split(r"[/\\]", rel_parent)
            if ".." in parts:
                raise ValueError("path escapes configured root_dir")

        raw_root = str(self.cfg.get("rootDir") or "").strip()
        if not raw_root:
            raise ValueError("root directory is not configured")
        if _has_ctrl_newline_or_nul(raw_root):
            raise ValueError("root directory is not available")
        root = os.path.realpath(os.path.expanduser(raw_root))
        if not os.path.isdir(root):
            raise ValueError("root directory is not available")
        target = os.path.realpath(os.path.join(root, rel_parent)) if rel_parent else root
        try:
            common = os.path.commonpath([os.path.normcase(root), os.path.normcase(target)])
        except ValueError as exc:
            raise ValueError("path escapes configured root_dir") from exc
        if common != os.path.normcase(root):
            raise ValueError("path escapes configured root_dir")
        return root, target

    def _resolve_allowed_file(self, rel_id: str) -> str:
        if not isinstance(rel_id, str) or not rel_id.strip():
            raise ValueError("file not found")
        with self.lock:
            exts = set(e.lower() for e in self.cfg["mediaExts"] if RE_MEDIA_EXT.match(str(e).lower()))
            show_hidden = bool(self.cfg["showHidden"])
            root, abs_path = self._safe_dir(rel_id)
        if not show_hidden:
            rel_resolved = os.path.relpath(abs_path, root)
            raw_target = os.path.normpath(os.path.join(root, rel_id))
            if (
                _has_hidden_segment(rel_id)
                or _has_hidden_segment(rel_resolved)
                or _has_win_hidden_ancestor(root, abs_path)
                or _has_win_hidden_ancestor(root, raw_target)
            ):
                raise ValueError("file is not allowed")
        if not os.path.isfile(abs_path):
            raise ValueError("file not found")
        ext_abs = os.path.splitext(abs_path)[1].lower().lstrip(".")
        ext_rel = os.path.splitext(rel_id)[1].lower().lstrip(".")
        if not exts or not ext_abs or ext_abs not in exts or ext_rel not in exts:
            raise ValueError("file type is not allowed")
        return abs_path

    def browse(self, parent_id: str, query: str, locale: str) -> dict:
        zh = is_zh(locale)
        self.sync_live_mpv_state()
        with self.lock:
            raw_root = str(self.cfg.get("rootDir") or "").strip()
            if not raw_root:
                return {
                    "status": "empty",
                    "header": "未配置目录" if zh else "Folder Not Configured",
                    "items": [],
                    "emptyState": {
                        "kind": "empty",
                        "message": "尚未设置影视目录：请在电脑端 mpvhub 控制中心 → 手机远程选片设置中指定媒体文件夹。" if zh else "Media folder not configured: set Root Folder in mpvhub Studio -> Remote Media Browser settings.",
                    },
                }
            exts = set(e.lower() for e in self.cfg["mediaExts"] if RE_MEDIA_EXT.match(str(e).lower()))
            show_hidden = bool(self.cfg["showHidden"])
            sort_by = self.cfg["sortBy"]
            cur_file = self.current_file
            root, target = self._safe_dir(parent_id)
        if not show_hidden:
            rel_target = os.path.relpath(target, root)
            raw_target = os.path.normpath(os.path.join(root, parent_id)) if parent_id else root
            if (
                _has_hidden_segment(parent_id)
                or _has_hidden_segment(rel_target)
                or _has_win_hidden_ancestor(root, target)
                or _has_win_hidden_ancestor(root, raw_target)
            ):
                raise ValueError("directory is not accessible")
        if not os.path.isdir(target):
            raise ValueError("directory not found")
        q = query.strip().lower()
        dirs, files = [], []
        try:
            with os.scandir(target) as entries:
                for entry in entries:
                    if not show_hidden and entry.name.startswith("."):
                        continue
                    if q and q not in entry.name.lower():
                        continue
                    try:
                        st = entry.stat(follow_symlinks=False)
                        if not show_hidden and _is_win_hidden_or_system_stat(st):
                            continue
                        is_dir = entry.is_dir(follow_symlinks=False)
                        is_file = entry.is_file(follow_symlinks=False)
                    except OSError:
                        continue
                    rel = os.path.relpath(entry.path, root).replace("\\", "/")
                    if is_dir:
                        dirs.append((entry.name.lower(), -st.st_mtime, {
                            "id": rel, "title": entry.name, "badge": "DIR", "expandable": True,
                        }))
                    elif is_file:
                        ext = os.path.splitext(entry.name)[1].lower().lstrip(".")
                        if not exts or not ext or ext not in exts:
                            continue
                        size_mb = st.st_size / (1024 * 1024)
                        files.append((entry.name.lower(), -st.st_mtime, {
                            "id": rel, "title": entry.name,
                            "subtitle": f"{size_mb:.1f} MiB" if size_mb >= 0.1 else f"{st.st_size} B",
                            "badge": ext.upper() if ext else "FILE",
                            "expandable": False,
                            "active": bool(cur_file) and os.path.normcase(rel) == os.path.normcase(cur_file),
                            "actions": [{"actionId": "enqueue_file", "label": "+队列" if zh else "+Queue"}],
                        }))
        except OSError as exc:
            raise ValueError("directory is not readable") from exc
        key_idx = 1 if sort_by == "mtime" else 0
        dirs.sort(key=lambda x: x[key_idx])
        files.sort(key=lambda x: x[key_idx])
        items = [x[2] for x in dirs] + [x[2] for x in files]
        root_hdr = os.path.basename(os.path.normpath(root)) or os.path.splitdrive(root)[0] or "/"
        resp = {
            "status": "ready" if items else "empty",
            "header": (os.path.basename(target) or root_hdr) if parent_id else root_hdr,
            "items": items,
        }
        if not items:
            resp["emptyState"] = {
                "kind": "empty",
                "message": "当前目录没有匹配的媒体文件" if zh else "No matching media files in this folder",
            }
        return resp

    def select_file(self, rel_id: str, title: str, locale: str) -> dict:
        abs_path = self._resolve_allowed_file(rel_id)
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "replace"])
        with self.lock:
            self.current_file = rel_id
            self.current_file_display = os.path.basename(abs_path)
            self.revision += 1
        rev, st = self.state_envelope(sync=False)
        name = title or os.path.basename(abs_path)
        return {
            "ok": True,
            "message": f"已切播：{name}" if is_zh(locale) else f"Playing: {name}",
            "refreshView": True,
            "revision": rev,
            "state": st,
        }

    def enqueue_file(self, rel_id: str, locale: str) -> dict:
        abs_path = self._resolve_allowed_file(rel_id)
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "append-play"])
        rev, st = self.state_envelope()
        name = os.path.basename(abs_path)
        return {
            "ok": True,
            "message": f"已加入播放队列：{name}" if is_zh(locale) else f"Queued: {name}",
            "revision": rev,
            "state": st,
        }

    def _root_label(self) -> str:
        raw = str(self.cfg.get("rootDir") or "").strip()
        if not raw:
            return "-"
        return os.path.basename(os.path.normpath(raw)) or os.path.splitdrive(raw)[0] or raw

    def _state_dict_locked(self) -> dict:
        cur_name = os.path.basename(self.current_file) if self.current_file else (self.current_file_display or "-")
        return {
            "rootLabel": self._root_label(),
            "currentFile": cur_name,
            "loopFile": self.cfg["loopFile"],
            "speed": self.cfg["speed"],
            "sortBy": self.cfg["sortBy"],
        }

    def state_envelope(self, sync: bool = True) -> tuple[int, dict]:
        if sync:
            self.sync_live_mpv_state()
        with self.lock:
            return self.revision, self._state_dict_locked()

    @staticmethod
    def _parse_client_seq(patch: dict) -> int:
        raw_seq = patch.get("clientSeq")
        if raw_seq is None:
            return 0
        if isinstance(raw_seq, bool):
            raise ValueError("clientSeq must be an integer")
        try:
            seq = int(raw_seq)
        except (TypeError, ValueError) as exc:
            raise ValueError("clientSeq must be an integer") from exc
        if seq < 0:
            raise ValueError("clientSeq must be non-negative")
        return seq

    @staticmethod
    def _parse_speed(raw_speed) -> float:
        if isinstance(raw_speed, bool):
            raise ValueError("speed must be a valid number")
        try:
            v = float(raw_speed)
        except (TypeError, ValueError) as exc:
            raise ValueError("speed must be a valid number") from exc
        if not math.isfinite(v):
            raise ValueError("speed must be a finite number")
        return max(0.25, min(4.0, v))

    def tune_companion(self, patch: dict) -> dict:
        disallowed = sorted(k for k in patch.keys() if k not in COMPANION_TUNE_ALLOWED_KEYS)
        if disallowed:
            raise ValueError(f"unsupported companion tune keys: {', '.join(disallowed)}")
        seq = self._parse_client_seq(patch)
        new_sort = None
        if "sortBy" in patch:
            if patch["sortBy"] not in ("name", "mtime"):
                raise ValueError("sortBy must be name or mtime")
            new_sort = patch["sortBy"]
        new_loop = None
        if "loopFile" in patch:
            new_loop = bool(patch["loopFile"])
        new_speed = None
        if "speed" in patch and patch["speed"] is not None:
            new_speed = self._parse_speed(patch["speed"])

        ipc_ops = []
        with self.lock:
            if seq > 0 and seq <= self.last_seq:
                return {"ok": True, "stale": True, "clientSeq": self.last_seq, "revision": self.revision, "state": self._state_dict_locked()}
            if seq > self.last_seq:
                self.last_seq = seq
            if new_sort is not None:
                self.cfg["sortBy"] = new_sort
            if new_loop is not None:
                self.cfg["loopFile"] = new_loop
                ipc_ops.append(["set_property", "loop-file", "inf" if new_loop else "no"])
            if new_speed is not None:
                self.cfg["speed"] = new_speed
                ipc_ops.append(["set_property", "speed", new_speed])
            self.revision += 1
        for op in ipc_ops:
            mpv_ipc_cmd(self.mpv_socket, op)
        rev, st = self.state_envelope(sync=False)
        return {"ok": True, "stale": False, "clientSeq": self.last_seq, "revision": rev, "state": st}

    def tune(self, patch: dict) -> dict:
        seq = self._parse_client_seq(patch)
        new_root = None
        if "rootDir" in patch:
            if not isinstance(patch["rootDir"], str):
                raise ValueError("rootDir must be a string")
            if _has_ctrl_newline_or_nul(patch["rootDir"]):
                raise ValueError("rootDir must not contain CR, LF, or NUL")
            new_root = os.path.expanduser(patch["rootDir"].strip())
        new_exts = None
        if "mediaExts" in patch:
            new_exts = _validate_media_exts(patch["mediaExts"])
        new_show_hidden = None
        if "showHidden" in patch:
            new_show_hidden = bool(patch["showHidden"])
        new_sort = None
        if "sortBy" in patch:
            if patch["sortBy"] not in ("name", "mtime"):
                raise ValueError("sortBy must be name or mtime")
            new_sort = patch["sortBy"]
        new_loop = None
        if "loopFile" in patch:
            new_loop = bool(patch["loopFile"])
        new_speed = None
        if "speed" in patch and patch["speed"] is not None:
            new_speed = self._parse_speed(patch["speed"])

        ipc_ops = []
        with self.lock:
            if seq > 0 and seq <= self.last_seq:
                return {"ok": True, "stale": True, "clientSeq": self.last_seq, "revision": self.revision, "state": self._state_dict_locked()}
            if seq > self.last_seq:
                self.last_seq = seq
            if new_root is not None:
                self.cfg["rootDir"] = new_root
            if new_exts is not None:
                self.cfg["mediaExts"] = new_exts
            if new_show_hidden is not None:
                self.cfg["showHidden"] = new_show_hidden
            if new_sort is not None:
                self.cfg["sortBy"] = new_sort
            if new_loop is not None:
                self.cfg["loopFile"] = new_loop
                ipc_ops.append(["set_property", "loop-file", "inf" if new_loop else "no"])
            if new_speed is not None:
                self.cfg["speed"] = new_speed
                ipc_ops.append(["set_property", "speed", new_speed])
            self.revision += 1
        for op in ipc_ops:
            mpv_ipc_cmd(self.mpv_socket, op)
        rev, st = self.state_envelope(sync=False)
        return {"ok": True, "stale": False, "clientSeq": self.last_seq, "revision": rev, "state": st}

    def validate_and_render(self, req: dict, locale: str) -> tuple[int, dict]:
        zh = is_zh(locale)
        vals = req.get("values") or {}
        field_errors = {}
        with self.lock:
            cur_cfg = dict(self.cfg)
        raw_root_val = vals.get("rootDir", cur_cfg["rootDir"])
        if not isinstance(raw_root_val, str) or _has_ctrl_newline_or_nul(raw_root_val):
            root_dir = ""
            field_errors["rootDir"] = "根目录不能包含换行或空字符" if zh else "Root directory must not contain CR, LF, or NUL characters"
        else:
            root_dir = os.path.expanduser(raw_root_val.strip())
            if not root_dir or not os.path.isdir(root_dir) or not os.access(root_dir, os.R_OK):
                field_errors["rootDir"] = "根目录不存在或不可访问" if zh else "Root directory does not exist or is unreadable"
        raw_exts = vals.get("mediaExts", cur_cfg["mediaExts"])
        clean_exts_list = []
        try:
            clean_exts_list = _validate_media_exts(raw_exts)
        except ValueError:
            field_errors["mediaExts"] = "媒体扩展名仅支持字母和数字且至少保留一项（如 mkv, mp4）" if zh else "Media extensions must be non-empty alphanumeric values (e.g. mkv, mp4)"
        sort_by = str(vals.get("sortBy", cur_cfg["sortBy"]))
        if sort_by not in ("name", "mtime"):
            field_errors["sortBy"] = "排序方式仅支持 name 或 mtime" if zh else "sortBy must be name or mtime"
        speed = vals.get("speed", cur_cfg["speed"])
        try:
            if isinstance(speed, bool):
                raise ValueError("bool speed")
            speed_f = float(speed)
            if not math.isfinite(speed_f) or not (0.25 <= speed_f <= 4.0):
                field_errors["speed"] = "默认倍速必须在 0.25 到 4.0 之间" if zh else "speed must be between 0.25 and 4.0"
        except (TypeError, ValueError):
            field_errors["speed"] = "默认倍速必须为数字" if zh else "speed must be a number"
            speed_f = 1.0
        if field_errors:
            return 400, {
                "valid": False, "code": "validation_failed",
                "error": "; ".join(field_errors.values()),
                "fieldErrors": field_errors, "errors": list(field_errors.values()),
            }
        clean_exts = ",".join(clean_exts_list)
        try:
            rendered = render_conf_preserving_comments(str(req.get("currentDiskText", "")), {
                "root_dir": root_dir,
                "media_exts": clean_exts,
                "show_hidden": "yes" if vals.get("showHidden") else "no",
                "sort_by": sort_by,
                "loop_file": "yes" if vals.get("loopFile") else "no",
                "speed": f"{speed_f:.2f}",
            })
        except ValueError as exc:
            return 400, {
                "valid": False, "code": "validation_failed",
                "error": str(exc),
                "fieldErrors": {}, "errors": [str(exc)],
            }
        return 200, {"valid": True, "renderedText": rendered}


def make_handler(app: FileRemoteApp, instance_id: str = INSTANCE_ID, started_at: int = STARTED_AT, rpc_secret: str = RPC_SECRET):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def _send(self, code: int, obj: dict):
            raw = json.dumps(obj, ensure_ascii=False).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def _auth(self) -> bool:
            if rpc_secret and hmac.compare_digest(self.headers.get("Authorization", ""), f"Bearer {rpc_secret}"):
                return True
            self._send(401, {"code": "unauthorized", "error": "unauthorized"})
            return False

        def _body(self) -> dict:
            try:
                n = int(self.headers.get("Content-Length", "0"))
            except ValueError as exc:
                raise ValueError("invalid Content-Length") from exc
            if n < 0 or n > MAX_BODY_BYTES:
                raise OverflowError("request body too large")
            if n == 0:
                return {}
            raw = self.rfile.read(n).decode("utf-8", errors="strict")
            obj = json.loads(raw)
            if not isinstance(obj, dict):
                raise ValueError("JSON body must be an object")
            return obj

        def do_GET(self):
            if not self._auth():
                return
            u = urlparse(self.path)
            loc = self.headers.get("X-Mpvhub-Locale", "en")
            zh = is_zh(loc)

            if u.path == "/ext/v1/health":
                caps = {
                    "adminSchema": True,
                    "adminTune": not app.admin_only,
                    "adminSave": True,
                    "adminAction": True,
                    "companionManifest": not app.admin_only,
                    "companionState": not app.admin_only,
                    "companionTune": not app.admin_only,
                    "companionAction": not app.admin_only,
                }
                ext_decl = {
                    "protocolVersion": "ext-v1",
                    "pluginId": PLUGIN_ID,
                    "displayName": DISPLAY_NAME_EN,
                    "displayNameL10n": {
                        "en": DISPLAY_NAME_EN,
                        "zh-CN": DISPLAY_NAME_ZH,
                    },
                    "configFile": CONFIG_REL,
                    "configMode": "0644",
                    "capabilities": caps,
                }
                if not app.admin_only:
                    ext_decl["allowedCompanionRoutes"] = [
                        "GET /ext/v1/companion/browse",
                        "POST /ext/v1/companion/select",
                    ]
                self._send(200, {
                    "ok": True,
                    "protocolVersion": "ext-v1",
                    "instanceId": instance_id,
                    "startedAt": started_at,
                    "extensions": [ext_decl],
                })
            elif u.path == "/ext/v1/admin/schema":
                with app.lock:
                    vals = dict(app.cfg)
                raw_root = str(vals.get("rootDir") or "").strip()
                if not raw_root:
                    root_status = "未配置" if zh else "Not configured"
                elif os.path.isdir(raw_root) and os.access(raw_root, os.R_OK):
                    root_status = f"{raw_root}（有效）" if zh else f"{raw_root} (Valid)"
                else:
                    root_status = f"{raw_root}（目录不存在或不可读）" if zh else f"{raw_root} (Not found or unreadable)"
                live_flag = not app.admin_only
                self._send(200, {
                    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID,
                    "displayName": DISPLAY_NAME_ZH if zh else DISPLAY_NAME_EN,
                    "configFile": CONFIG_REL, "configMode": "0644",
                    "statusItems": [
                        {"label": "浏览根目录" if zh else "Root Folder", "value": root_status},
                        {"label": "已支持扩展名" if zh else "Extensions", "value": f"{len(vals['mediaExts'])}" + (" 种" if zh else " types")},
                    ],
                    "actions": [{"id": "validate_root", "label": "检测根目录" if zh else "Check Root Folder", "passDraftValues": True}],
                    "values": vals,
                    "groups": [{"id": "browser", "label": "远程文件浏览设置" if zh else "Remote Media Browser Settings"}],
                    "fields": [
                        {"key": "rootDir", "group": "browser", "label": "媒体浏览根目录" if zh else "Media Root Folder", "type": "string", "placeholder": "/path/to/videos"},
                        {"key": "mediaExts", "group": "browser", "label": "显示媒体扩展名" if zh else "Media Extensions", "description": "逗号或换行分隔（如 mkv, mp4, flac）" if zh else "Comma or newline separated (e.g. mkv, mp4, flac)", "type": "tags", "live": live_flag},
                        {"key": "sortBy", "group": "browser", "label": "默认排序" if zh else "Default Sort", "type": "select", "live": live_flag, "options": [
                            {"value": "name", "label": "按文件名排序" if zh else "Sort by Name"},
                            {"value": "mtime", "label": "按修改时间倒序" if zh else "Newest Modified First"},
                        ]},
                        {"key": "showHidden", "group": "browser", "label": "显示隐藏文件/目录" if zh else "Show Hidden Entries", "type": "bool", "live": live_flag},
                        {"key": "loopFile", "group": "browser", "label": "单文件循环" if zh else "Loop Current File", "type": "bool", "live": live_flag},
                        {"key": "speed", "group": "browser", "label": "播放倍速" if zh else "Playback Speed", "type": "range", "min": 0.5, "max": 2.0, "step": 0.25, "unit": "x", "live": live_flag},
                    ],
                })
            elif not app.admin_only and u.path == "/ext/v1/companion/manifest":
                self._send(200, {
                    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID,
                    "displayName": DISPLAY_NAME_ZH if zh else DISPLAY_NAME_EN,
                    "statusMetric": {"key": "rootLabel", "label": "目录" if zh else "Folder"},
                    "quickActions": [{"actionId": "toggle_loop", "key": "loopFile", "onLabel": "循环:开" if zh else "Loop:On", "offLabel": "循环:关" if zh else "Loop:Off"}],
                    "tabs": [
                        {
                            "id": "files", "label": "选片浏览" if zh else "Browse", "primitive": "browser",
                            "searchable": True, "initialLoad": True,
                            "placeholder": "筛选当前目录文件名..." if zh else "Filter files in folder...",
                            "browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select",
                        },
                        {
                            "id": "ctrl", "label": "播放控制" if zh else "Controls", "primitive": "controls",
                            "title": "快速切播与倍速控制" if zh else "Quick Playback & Speed",
                            "metrics": [{"key": "currentFile", "label": "当前文件" if zh else "Current File"}],
                            "toggles": [{"key": "loopFile", "onLabel": "单文件循环：开" if zh else "Loop File: On", "offLabel": "单文件循环：关" if zh else "Loop File: Off"}],
                            "selects": [{"key": "speed", "label": "倍速" if zh else "Speed", "options": [
                                {"value": 0.75, "label": "0.75x"}, {"value": 1.0, "label": "1.0x"},
                                {"value": 1.25, "label": "1.25x"}, {"value": 1.5, "label": "1.5x"}, {"value": 2.0, "label": "2.0x"},
                            ]}],
                            "actions": [
                                {"actionId": "playlist_prev", "label": "上一项" if zh else "Prev"},
                                {"actionId": "playlist_next", "label": "下一项" if zh else "Next", "variant": "primary"},
                            ],
                        },
                    ],
                })
            elif not app.admin_only and u.path == "/ext/v1/companion/state":
                rev, st = app.state_envelope()
                self._send(200, {"revision": rev, "state": st})
            elif not app.admin_only and u.path == "/ext/v1/companion/browse":
                qs = parse_qs(u.query)
                try:
                    self._send(200, app.browse((qs.get("parentId") or [""])[0], (qs.get("q") or [""])[0], loc))
                except ValueError as exc:
                    self._send(400, {"code": "browse_failed", "error": str(exc)})
                except Exception:
                    self._send(400, {"code": "browse_failed", "error": "failed to browse directory"})
            else:
                self._send(404, {"code": "not_found", "error": "not_found"})

        def do_POST(self):
            if not self._auth():
                return
            p = urlparse(self.path).path
            loc = self.headers.get("X-Mpvhub-Locale", "en")
            zh = is_zh(loc)
            try:
                body = self._body()
            except OverflowError:
                self._send(413, {"code": "body_too_large", "error": "request body exceeds 1 MiB limit"})
                return
            except (ValueError, UnicodeDecodeError, json.JSONDecodeError) as exc:
                self._send(400, {"code": "invalid_json", "error": str(exc)})
                return

            if p == "/ext/v1/admin/tune":
                if app.admin_only:
                    self._send(400, {"code": "offline_tune_unsupported", "error": "live tuning is disabled in offline admin-only mode"})
                    return
                try:
                    res = app.tune(body)
                except ValueError as exc:
                    self._send(400, {"code": "invalid_param", "error": str(exc)})
                    return
                except (OSError, RuntimeError) as exc:
                    self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})
                    return
                self._send(200, res)
            elif p == "/ext/v1/companion/tune":
                if app.admin_only:
                    self._send(404, {"code": "not_found", "error": "not_found"})
                    return
                try:
                    res = app.tune_companion(body)
                except ValueError as exc:
                    self._send(400, {"code": "invalid_param", "error": str(exc)})
                    return
                except (OSError, RuntimeError):
                    self._send(502, {"code": "mpv_ipc_failed", "error": "mpv IPC command failed"})
                    return
                self._send(200, res)
            elif p == "/ext/v1/admin/validate":
                code, res = app.validate_and_render(body, loc)
                self._send(code, res)
            elif p == "/ext/v1/admin/reload":
                app.reload_from_disk(body.get("configPath") or app.config_path)
                rev, st = app.state_envelope(sync=False)
                self._send(200, {"ok": True, "revision": rev, "state": st})
            elif p == "/ext/v1/admin/action":
                if body.get("actionId") == "validate_root":
                    draft = body.get("draftValues") or {}
                    with app.lock:
                        fallback_root = app.cfg["rootDir"]
                    raw_rd = draft.get("rootDir", fallback_root)
                    if not isinstance(raw_rd, str) or _has_ctrl_newline_or_nul(raw_rd):
                        self._send(200, {
                            "ok": False,
                            "message": "根目录无效" if zh else "Invalid root directory",
                            "fieldErrors": {"rootDir": "根目录不能包含换行或空字符" if zh else "Root directory must not contain CR, LF, or NUL"},
                        })
                        return
                    rd = os.path.expanduser(raw_rd.strip())
                    if not rd or not os.path.isdir(rd):
                        self._send(200, {
                            "ok": False,
                            "message": "根目录无效" if zh else "Invalid root directory",
                            "fieldErrors": {"rootDir": "目录不存在或无权限访问" if zh else "Directory does not exist or cannot be read"},
                        })
                    else:
                        try:
                            cnt = len(os.listdir(rd))
                        except OSError:
                            self._send(200, {
                                "ok": False,
                                "message": "根目录无法读取" if zh else "Root directory is unreadable",
                                "fieldErrors": {"rootDir": "目录无权限访问" if zh else "Directory cannot be read"},
                            })
                        else:
                            self._send(200, {"ok": True, "message": f"根目录有效：{rd}（顶层 {cnt} 项）" if zh else f"Valid root: {rd} ({cnt} entries)"})
                else:
                    self._send(400, {"code": "unknown_action", "error": "unknown_action"})
            elif not app.admin_only and p == "/ext/v1/companion/select":
                try:
                    self._send(200, app.select_file(str(body.get("id", "")), str(body.get("title", "")), loc))
                except ValueError as exc:
                    self._send(400, {"code": "select_failed", "error": str(exc)})
                except (OSError, RuntimeError):
                    self._send(502, {"code": "mpv_ipc_failed", "error": "mpv IPC command failed"})
            elif not app.admin_only and p == "/ext/v1/companion/action":
                aid = body.get("actionId")
                try:
                    if aid == "toggle_loop":
                        app.sync_live_mpv_state()
                        with app.lock:
                            next_loop = not app.cfg["loopFile"]
                        res = app.tune_companion({"loopFile": next_loop})
                        self._send(200, {"ok": True, "message": "已切换单文件循环" if zh else "Toggled file loop", "revision": res["revision"], "state": res["state"]})
                    elif aid == "playlist_next":
                        mpv_ipc_cmd(app.mpv_socket, ["playlist-next", "weak"])
                        rev, st = app.state_envelope()
                        self._send(200, {"ok": True, "message": "已请求下一项" if zh else "Next playlist item", "revision": rev, "state": st})
                    elif aid == "playlist_prev":
                        mpv_ipc_cmd(app.mpv_socket, ["playlist-prev", "weak"])
                        rev, st = app.state_envelope()
                        self._send(200, {"ok": True, "message": "已请求上一项" if zh else "Previous playlist item", "revision": rev, "state": st})
                    elif aid == "enqueue_file":
                        try:
                            self._send(200, app.enqueue_file(str(body.get("itemId", "")), loc))
                        except ValueError as exc:
                            self._send(400, {"code": "enqueue_failed", "error": str(exc)})
                    else:
                        self._send(400, {"code": "unknown_action", "error": "unknown_action"})
                except (OSError, RuntimeError):
                    self._send(502, {"code": "mpv_ipc_failed", "error": "mpv IPC command failed"})
            else:
                self._send(404, {"code": "not_found", "error": "not_found"})

    return Handler


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--mpv-socket", default=os.environ.get("MPVHUB_MPV_SOCKET", ""))
    ap.add_argument("--config", default="")
    ap.add_argument("--root-dir", default="")
    ap.add_argument("--admin-only", action="store_true", help="run offline admin-only settings RPC server without connecting to mpv")
    args = ap.parse_args()

    admin_only = bool(args.admin_only or os.environ.get("MPVHUB_EXT_MODE", "").strip().lower() == "admin-only")
    ready_file = os.environ.get("MPVHUB_EXT_READY_FILE", "").strip()
    rpc_secret = os.environ.get("MPVHUB_EXT_SECRET", "").strip()
    instance_id = os.environ.get("MPVHUB_INSTANCE_ID", "").strip() or (
        f"offline-{secrets.token_hex(6)}" if admin_only else secrets.token_hex(4)
    )
    started_at = _parse_started_at(os.environ.get("MPVHUB_STARTED_AT", ""))

    if not ready_file:
        sys.stderr.write("mpvhub_file_remote: MPVHUB_EXT_READY_FILE must be set.\n")
        if admin_only:
            sys.exit(1)
        return
    if not rpc_secret:
        sys.stderr.write("mpvhub_file_remote: MPVHUB_EXT_SECRET must be set.\n")
        sys.exit(1)

    cfg_path = args.config.strip()
    if not cfg_path:
        mpv_cfg_dir = os.environ.get("MPVHUB_MPV_CONFIG_DIR", "").strip()
        if mpv_cfg_dir:
            cfg_path = os.path.join(mpv_cfg_dir, "script-opts", "mpvhub_file_remote.conf")

    app = FileRemoteApp(
        "" if admin_only else args.mpv_socket,
        cfg_path,
        args.root_dir,
        admin_only=admin_only,
    )
    srv = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(app, instance_id, started_at, rpc_secret))

    shutdown_once = threading.Event()

    def trigger_shutdown():
        if not shutdown_once.is_set():
            shutdown_once.set()
            threading.Thread(target=srv.shutdown, daemon=True).start()

    for sig in (signal.SIGINT, signal.SIGTERM):
        try:
            signal.signal(sig, lambda *_args: trigger_shutdown())
        except (ValueError, OSError):
            pass

    if admin_only:
        def watch_stdin():
            try:
                sys.stdin.read()
            except Exception:
                pass
            trigger_shutdown()

        threading.Thread(target=watch_stdin, daemon=True).start()

    tmp = f"{ready_file}.{secrets.token_hex(4)}.tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as fh:
        json.dump({
            "rpcNetwork": "tcp",
            "rpcAddr": f"127.0.0.1:{srv.server_address[1]}",
            "startedAt": started_at,
        }, fh)
    if os.name != "nt":
        os.chmod(tmp, 0o600)
    for attempt in range(6):
        try:
            os.replace(tmp, ready_file)
            break
        except PermissionError:
            if attempt == 5:
                raise
            time.sleep(0.015)

    try:
        srv.serve_forever()
    finally:
        srv.server_close()


if __name__ == "__main__":
    main()
