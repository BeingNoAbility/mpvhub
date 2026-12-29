"""Shared cross-platform E2E test harness for mpvhub Python integration & smoke suites.

Pure Python 3 stdlib at import time (`jsonschema` is imported lazily inside
schema validation helpers so zero-dep suites such as test-windows-smoke.py stay
100% stdlib-only).
"""

import contextlib
import http.client
import json
import os
import platform
import re
import shutil
import socket
import socketserver
import subprocess
import sys
import time
from http.server import HTTPServer

_ADMIN_ONLY_KEYS = frozenset(
    {
        "configFile",
        "configMode",
        "adminSchema",
        "adminTune",
        "adminSave",
        "adminAction",
        "secretState",
        "rpcSecret",
        "mpvSocket",
        "mpvConfigDir",
    }
)
_ADMIN_ONLY_FILENAMES = ("uvu_plugin.json", "mpvhub_bookmarks.json", "mpvhub_file_remote.conf")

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
    _PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
    _STILL_ACTIVE = 259
    _ULONG_PTR = ctypes.c_uint64 if ctypes.sizeof(ctypes.c_void_p) == 8 else ctypes.c_uint32

    class _OVERLAPPED(ctypes.Structure):
        _fields_ = [
            ("Internal", _ULONG_PTR),
            ("InternalHigh", _ULONG_PTR),
            ("Offset", wintypes.DWORD),
            ("OffsetHigh", wintypes.DWORD),
            ("hEvent", wintypes.HANDLE),
        ]

    def _init_kernel32():
        ov_p = ctypes.POINTER(_OVERLAPPED)
        dw_p = ctypes.POINTER(wintypes.DWORD)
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
            ("ReadFile", [wintypes.HANDLE, wintypes.LPVOID, wintypes.DWORD, dw_p, ov_p], wintypes.BOOL),
            ("WriteFile", [wintypes.HANDLE, wintypes.LPCVOID, wintypes.DWORD, dw_p, ov_p], wintypes.BOOL),
            ("WaitForSingleObject", [wintypes.HANDLE, wintypes.DWORD], wintypes.DWORD),
            ("GetOverlappedResult", [wintypes.HANDLE, ov_p, dw_p, wintypes.BOOL], wintypes.BOOL),
            ("CancelIoEx", [wintypes.HANDLE, ov_p], wintypes.BOOL),
            ("CloseHandle", [wintypes.HANDLE], wintypes.BOOL),
            ("OpenProcess", [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD], wintypes.HANDLE),
            ("GetExitCodeProcess", [wintypes.HANDLE, dw_p], wintypes.BOOL),
        ]
        for name, argtypes, restype in sigs:
            fn = getattr(_kernel32, name)
            fn.argtypes = argtypes
            fn.restype = restype

    _init_kernel32()


def read_text(path: str) -> str:
    with open(path, encoding="utf-8") as fh:
        return fh.read()


def read_json(path: str):
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def host_goos() -> str:
    if sys.platform.startswith("linux"):
        return "linux"
    if sys.platform == "darwin":
        return "darwin"
    if os.name == "nt":
        return "windows"
    return sys.platform


def host_goarch() -> str:
    m = (platform.machine() or "").lower()
    if m in ("x86_64", "amd64", "x64"):
        return "amd64"
    if m in ("aarch64", "arm64"):
        return "arm64"
    raise RuntimeError(f"Unsupported host architecture for E2E pack: {m!r}")


def normalize_win_pipe(name: str) -> str:
    s = (name or "").strip().replace("/", "\\")
    if s.lower().startswith("\\\\.\\pipe\\"):
        return s
    return "\\\\.\\pipe\\" + s.lstrip("\\")


def pipe_exists(pipe_name: str) -> bool:
    if os.name != "nt":
        return os.path.exists(pipe_name)
    return bool(_kernel32.WaitNamedPipeW(normalize_win_pipe(pipe_name), 50))


def is_win_pid_alive(pid: int) -> bool:
    h = _kernel32.OpenProcess(_PROCESS_QUERY_LIMITED_INFORMATION, False, int(pid))
    if not h:
        return False
    try:
        code = wintypes.DWORD(0)
        if not _kernel32.GetExitCodeProcess(h, ctypes.byref(code)):
            return False
        return code.value == _STILL_ACTIVE
    finally:
        _kernel32.CloseHandle(h)


def is_pid_alive(pid: int) -> bool:
    if os.name == "nt":
        return is_win_pid_alive(pid)
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False


def wait_until(fn, desc: str, timeout: float = 12.0, interval: float = 0.15):
    deadline = time.monotonic() + timeout
    last_err = None
    while time.monotonic() < deadline:
        try:
            res = fn()
            if res:
                return res
        except Exception as exc:
            last_err = exc
        time.sleep(interval)
    raise AssertionError(f"Timeout waiting for {desc}; last_err={last_err}")


def assert_stays(fn, duration: float, desc: str, interval: float = 0.08):
    """Continuously poll `fn()` for `duration` seconds, failing immediately if it becomes falsy."""
    deadline = time.monotonic() + duration
    while True:
        if not fn():
            raise AssertionError(f"Invariant failed during {duration:.2f}s check: {desc}")
        rem = deadline - time.monotonic()
        if rem <= 0:
            return
        time.sleep(min(interval, rem))


def stop_proc(proc) -> None:
    if proc is not None and proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=4)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=2)


class QuietHTTPServer(HTTPServer):
    def handle_error(self, request, client_address):
        _, exc, _ = sys.exc_info()
        if isinstance(exc, (BrokenPipeError, ConnectionResetError)):
            return
        super().handle_error(request, client_address)


class ThreadingQuietHTTPServer(socketserver.ThreadingMixIn, QuietHTTPServer):
    daemon_threads = True


class UnixHTTPConnection(http.client.HTTPConnection):
    def __init__(self, unix_socket_path: str, timeout: float = 10):
        super().__init__("localhost", timeout=timeout)
        self._unix_socket_path = unix_socket_path

    def connect(self):
        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        sock.settimeout(self.timeout)
        sock.connect(self._unix_socket_path)
        self.sock = sock


def http_req_full(host: str, method: str, path: str, body=None, headers=None, timeout: float = 10):
    conn = http.client.HTTPConnection(host, timeout=timeout)
    hdrs = dict(headers or {})
    payload = None
    if body is not None:
        payload = json.dumps(body).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    try:
        conn.request(method, path, body=payload, headers=hdrs)
        resp = conn.getresponse()
        raw = resp.read()
        cookies = resp.headers.get_all("Set-Cookie") or []
        return resp.status, raw, cookies, resp.headers
    finally:
        conn.close()


def http_req(host: str, method: str, path: str, body=None, headers=None, timeout: float = 10):
    st, raw, cookies, _ = http_req_full(host, method, path, body=body, headers=headers, timeout=timeout)
    return st, raw, cookies


def http_json(
    host: str, method: str, path: str, body=None, headers=None, expect: int = 200, timeout: float = 10
):
    st, raw, _ = http_req(host, method, path, body=body, headers=headers, timeout=timeout)
    assert st == expect, f"{method} {path} expected HTTP {expect}, got {st}: {raw!r}"
    return json.loads(raw)


def popen_mpv(args: list[str], env: dict):
    return subprocess.Popen(
        args,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )


def ext_rpc_req(rec: dict, method: str, path: str, body=None, headers=None, timeout: float = 10):
    net = rec.get("rpcNetwork")
    addr = rec.get("rpcAddr")
    if net == "unix":
        conn = UnixHTTPConnection(addr, timeout=timeout)
    elif net == "tcp":
        conn = http.client.HTTPConnection(addr, timeout=timeout)
    else:
        raise AssertionError(f"Unsupported rpcNetwork: {net!r}")
    hdrs = dict(headers or {})
    if rec.get("rpcSecret"):
        hdrs["Authorization"] = f"Bearer {rec['rpcSecret']}"
    payload = None
    if body is not None:
        payload = json.dumps(body).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    try:
        conn.request(method, path, body=payload, headers=hdrs)
        resp = conn.getresponse()
        return resp.status, resp.read()
    finally:
        conn.close()


def start_studio_and_auth(mpvhub_bin: str, cfg_dir: str, rt_dir: str, env: dict):
    """Spawn `mpvhub studio --no-browser --no-idle-exit` and exchange its bootstrap token."""
    proc = subprocess.Popen(
        [
            mpvhub_bin,
            "studio",
            "--no-browser",
            "--no-idle-exit",
            f"--mpv-config-dir={cfg_dir}",
            f"--runtime-dir={rt_dir}",
        ],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    try:
        line = proc.stdout.readline().strip()
        m = re.search(r"http://(127\.0\.0\.1:\d+)/#token=([0-9a-fA-F]+)", line)
        assert m, f"Unexpected studio startup line: {line!r}"
        admin_host, btok = m.group(1), m.group(2)
        st, raw, cks = http_req(admin_host, "POST", "/api/auth/exchange", {"token": btok})
        assert st == 200 and cks, f"Admin auth exchange failed: {st} {raw}"
        admin_ck = cks[0].split(";", 1)[0]
        admin_csrf = json.loads(raw)["csrfToken"]
        admin_h = {"Cookie": admin_ck, "X-CSRF-Token": admin_csrf}
        return proc, admin_host, admin_ck, admin_csrf, admin_h
    except Exception:
        stop_proc(proc)
        raise


def start_and_pair_companion(admin_host: str, admin_h: dict):
    st, raw, _ = http_req(admin_host, "POST", "/api/admin/companion/start", {}, headers=admin_h)
    assert st == 200, f"companion/start failed: {st} {raw}"
    comp_info = json.loads(raw)
    comp_host = f"127.0.0.1:{comp_info['port']}"
    st, raw, cc = http_req(
        comp_host, "POST", "/api/companion/pair", {"code": comp_info["pairing"]["shortCode"]}
    )
    assert st == 200 and cc, f"companion/pair failed: {st} {raw}"
    comp_ck = cc[0].split(";", 1)[0]
    comp_csrf = json.loads(raw)["csrfToken"]
    comp_h = {"Cookie": comp_ck, "X-CSRF-Token": comp_csrf}
    return comp_info, comp_host, comp_ck, comp_csrf, comp_h


def _win_wait_overlapped(pipe_h, ov, event_h, deadline: float, op: str) -> tuple[int, int]:
    rem_ms = max(0, int((deadline - time.monotonic()) * 1000))
    rc = _kernel32.WaitForSingleObject(event_h, rem_ms)
    nbytes = wintypes.DWORD(0)
    if rc == _WAIT_OBJECT_0:
        if _kernel32.GetOverlappedResult(pipe_h, ctypes.byref(ov), ctypes.byref(nbytes), False):
            return nbytes.value, 0
        return nbytes.value, ctypes.get_last_error()
    _kernel32.CancelIoEx(pipe_h, ctypes.byref(ov))
    _kernel32.GetOverlappedResult(pipe_h, ctypes.byref(ov), ctypes.byref(nbytes), True)
    if rc == _WAIT_TIMEOUT:
        raise TimeoutError(f"Named pipe {op} timed out")
    raise OSError(f"WaitForSingleObject failed on {op}: winerror={ctypes.get_last_error()}")


def _win_open_pipe(pipe_path: str, deadline: float):
    flags = _FILE_FLAG_OVERLAPPED | _SECURITY_SQOS_PRESENT | _SECURITY_IDENTIFICATION
    while True:
        h = _kernel32.CreateFileW(
            pipe_path, _GENERIC_READ | _GENERIC_WRITE, 0, None, _OPEN_EXISTING, flags, None
        )
        if h is not None and h != _INVALID_HANDLE_VALUE:
            return h
        err = ctypes.get_last_error()
        if err == _ERROR_PIPE_BUSY:
            rem = deadline - time.monotonic()
            if rem <= 0:
                raise TimeoutError(f"Named pipe busy timed out: {pipe_path}")
            _kernel32.WaitNamedPipeW(pipe_path, max(1, min(50, int(rem * 1000))))
            continue
        raise OSError(f"CreateFileW({pipe_path}) failed: winerror={err}")


def _win_write_all(pipe_h, event_h, payload: bytes, deadline: float) -> None:
    offset = 0
    while offset < len(payload):
        chunk = payload[offset:]
        wbuf = ctypes.create_string_buffer(chunk, len(chunk))
        ov = _OVERLAPPED(hEvent=event_h)
        _kernel32.ResetEvent(event_h)
        written = wintypes.DWORD(0)
        if _kernel32.WriteFile(pipe_h, wbuf, len(chunk), ctypes.byref(written), ctypes.byref(ov)):
            n = written.value
        else:
            err = ctypes.get_last_error()
            if err != _ERROR_IO_PENDING:
                raise OSError(f"WriteFile failed: winerror={err}")
            n, werr = _win_wait_overlapped(pipe_h, ov, event_h, deadline, "write")
            if werr != 0:
                raise OSError(f"WriteFile failed: winerror={werr}")
        if n <= 0:
            raise RuntimeError("WriteFile wrote 0 bytes")
        offset += n


def _win_read_chunk(pipe_h, event_h, rbuf, deadline: float) -> tuple[bytes, bool]:
    ov = _OVERLAPPED(hEvent=event_h)
    _kernel32.ResetEvent(event_h)
    nread = wintypes.DWORD(0)
    if _kernel32.ReadFile(pipe_h, rbuf, len(rbuf), ctypes.byref(nread), ctypes.byref(ov)):
        return rbuf.raw[: nread.value], nread.value == 0
    err = ctypes.get_last_error()
    if err == _ERROR_IO_PENDING:
        n, rerr = _win_wait_overlapped(pipe_h, ov, event_h, deadline, "read")
        data = rbuf.raw[:n] if n > 0 else b""
        if rerr in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED) or (n == 0 and rerr == 0):
            return data, True
        if rerr in (0, _ERROR_MORE_DATA):
            return data, False
        raise OSError(f"ReadFile failed: winerror={rerr}")
    if err == _ERROR_MORE_DATA:
        return (rbuf.raw[: nread.value] if nread.value > 0 else b""), False
    if err in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED):
        return b"", True
    raise OSError(f"ReadFile failed: winerror={err}")


def _pop_ipc_reply(recv_buf: bytearray, rid: int):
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
        if isinstance(obj, dict) and obj.get("request_id") == rid:
            return obj
    return None


def _win_ipc_call_once(pipe_path: str, rid: int, cmd_args: list, timeout: float = 4.0) -> dict:
    payload = (json.dumps({"command": cmd_args, "request_id": rid}) + "\n").encode("utf-8")
    deadline = time.monotonic() + max(0.2, timeout)
    pipe_h = None
    event_h = None
    try:
        pipe_h = _win_open_pipe(pipe_path, deadline)
        event_h = _kernel32.CreateEventW(None, True, False, None)
        if not event_h:
            raise OSError(f"CreateEventW failed: winerror={ctypes.get_last_error()}")
        _win_write_all(pipe_h, event_h, payload, deadline)
        recv_buf = bytearray()
        rbuf = ctypes.create_string_buffer(4096)
        eof = False
        while True:
            reply = _pop_ipc_reply(recv_buf, rid)
            if reply is not None:
                return reply
            if eof or time.monotonic() >= deadline:
                break
            chunk, eof = _win_read_chunk(pipe_h, event_h, rbuf, deadline)
            if chunk:
                recv_buf.extend(chunk)
        raise TimeoutError(f"IPC response timeout/EOF on {cmd_args}")
    finally:
        if event_h:
            _kernel32.CloseHandle(event_h)
        if pipe_h is not None and pipe_h != _INVALID_HANDLE_VALUE:
            _kernel32.CloseHandle(pipe_h)


class IpcClient:
    """Cross-platform mpv JSON IPC client (AF_UNIX on POSIX, overlapped Named Pipe on Windows)."""

    def __init__(self, target: str, timeout: float = 10.0):
        self.req_id = 0
        self._is_win = os.name == "nt"
        self.s = None
        self.f = None
        if self._is_win:
            self.pipe_path = normalize_win_pipe(target)
            self._wait_win_ready(timeout)
        else:
            self._connect_unix(target, timeout)

    def _connect_unix(self, sock_path: str, timeout: float) -> None:
        self.s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.s.settimeout(5.0)
        deadline = time.monotonic() + timeout
        while True:
            try:
                self.s.connect(sock_path)
                break
            except OSError:
                if time.monotonic() > deadline:
                    raise
                time.sleep(0.05)
        self.f = self.s.makefile("r", encoding="utf-8", errors="replace")

    def _wait_win_ready(self, timeout: float) -> None:
        deadline = time.monotonic() + timeout
        last_err = None
        while time.monotonic() < deadline:
            try:
                self.req_id += 1
                res = _win_ipc_call_once(self.pipe_path, self.req_id, ["get_property", "pid"], timeout=1.5)
                if res.get("error") == "success":
                    return
            except Exception as exc:
                last_err = exc
            time.sleep(0.1)
        raise AssertionError(f"Timed out connecting to mpv Named Pipe {self.pipe_path}: {last_err}")

    def cmd(self, *args) -> dict:
        self.req_id += 1
        rid = self.req_id
        if self._is_win:
            return _win_ipc_call_once(self.pipe_path, rid, list(args))
        payload = json.dumps({"command": list(args), "request_id": rid}) + "\n"
        self.s.sendall(payload.encode("utf-8"))
        deadline = time.monotonic() + 5.0
        while time.monotonic() < deadline:
            line = self.f.readline()
            if not line:
                raise RuntimeError("IPC EOF while waiting response")
            obj = json.loads(line)
            if obj.get("request_id") == rid:
                return obj
        raise TimeoutError(f"IPC timeout on {args}")

    def get_prop(self, name: str):
        return self.cmd("get_property", name).get("data")

    def wait_prop(self, name: str, pred, desc: str, timeout: float = 8.0):
        deadline = time.monotonic() + timeout
        last = None
        while time.monotonic() < deadline:
            last = self.get_prop(name)
            if pred(last):
                return last
            time.sleep(0.1)
        raise AssertionError(f"Timeout waiting for {desc} (prop={name!r}, last={last!r})")

    def assert_prop_stays(self, name: str, pred, duration: float, desc: str, interval: float = 0.08):
        def _check():
            val = self.get_prop(name)
            if not pred(val):
                raise AssertionError(f"{desc}: prop={name!r} unexpectedly changed to {val!r}")
            return True

        assert_stays(_check, duration, desc, interval=interval)

    def get_debug(self):
        raw = self.get_prop("user-data/uvu-osd-debug")
        return json.loads(raw) if raw else None

    def wait_debug(self, pred, desc: str, timeout: float = 10.0):
        deadline = time.monotonic() + timeout
        last = None
        while time.monotonic() < deadline:
            with contextlib.suppress(OSError, ValueError, RuntimeError):
                d = self.get_debug()
                if d:
                    last = d
                    if pred(d):
                        return d
            time.sleep(0.1)
        raise AssertionError(f"Timeout waiting for {desc}; last debug={last}")

    def close(self) -> None:
        if self.f is not None:
            try:
                self.f.close()
            finally:
                self.f = None
        if self.s is not None:
            try:
                self.s.close()
            finally:
                self.s = None


WinPipeIpcClient = IpcClient


def _validator_for_def(schema_doc: dict, def_name: str):
    from jsonschema import Draft202012Validator

    return Draft202012Validator(
        {
            "$schema": schema_doc["$schema"],
            "$defs": schema_doc["$defs"],
            "$ref": f"#/$defs/{def_name}",
        }
    )


def validate_def(schema_doc: dict, def_name: str, instance, label: str) -> None:
    import jsonschema

    try:
        _validator_for_def(schema_doc, def_name).validate(instance)
    except jsonschema.ValidationError as exc:
        raise AssertionError(
            f"JSON Schema validation failed for {label} (#/$defs/{def_name}): {exc.message}\n"
            f"Payload: {json.dumps(instance, ensure_ascii=False, indent=2)}"
        ) from exc


def validate_def_rejects(schema_doc: dict, def_name: str, instance, label: str) -> None:
    import jsonschema

    try:
        _validator_for_def(schema_doc, def_name).validate(instance)
    except jsonschema.ValidationError:
        return
    raise AssertionError(
        f"Expected JSON Schema #/$defs/{def_name} to REJECT {label}, but it validated!\n"
        f"Payload: {json.dumps(instance, ensure_ascii=False, indent=2)}"
    )


def assert_no_admin_metadata_leaked(raw, extra_forbidden_strings=()):
    """Structurally verify Companion JSON omits Admin-only keys and config filenames.

    Avoids raw-byte substring checks like `b"0600" not in raw` that randomly flake
    when Unix millisecond timestamps (`startedAt`) or hex IDs happen to contain "0600".
    """
    text = raw.decode("utf-8", errors="replace") if isinstance(raw, (bytes, bytearray)) else str(raw)
    payload = json.loads(text)
    forbidden_vals = tuple(_ADMIN_ONLY_FILENAMES) + tuple(extra_forbidden_strings)

    def _walk(node, path="$"):
        if isinstance(node, dict):
            for k, v in node.items():
                if k in _ADMIN_ONLY_KEYS:
                    raise AssertionError(f"Companion leaked Admin key {k!r} at {path}: {payload}")
                for bad in forbidden_vals:
                    if bad in str(k):
                        raise AssertionError(f"Companion leaked {bad!r} in key at {path}: {payload}")
                _walk(v, f"{path}.{k}")
        elif isinstance(node, list):
            for idx, item in enumerate(node):
                _walk(item, f"{path}[{idx}]")
        elif isinstance(node, str):
            for bad in forbidden_vals:
                if bad in node:
                    raise AssertionError(f"Companion leaked Admin metadata {bad!r} at {path}: {payload}")

    _walk(payload)
    return payload


def _run_ffmpeg(args: list[str]) -> None:
    subprocess.run(
        ["ffmpeg", "-y", *args],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )


def synthesize_media(td: str) -> dict:
    """Synthesize test media clips and file-remote fixture tree for real-mpv E2E suites."""
    base_clip = os.path.join(td, "base_6s.mkv")
    _run_ffmpeg(
        [
            "-f",
            "lavfi",
            "-i",
            "color=c=navy:s=320x180:d=6:r=24",
            "-c:v",
            "libx264",
            "-pix_fmt",
            "yuv420p",
            base_clip,
        ]
    )

    srt_path = os.path.join(td, "learn.srt")
    with open(srt_path, "w", encoding="utf-8") as fh:
        fh.write(
            "1\n00:00:00,300 --> 00:00:01,300\nHello mpvhub sub-pause\n\n"
            "2\n00:00:02,500 --> 00:00:04,500\nSecond line\n"
        )
    sub_mkv = os.path.join(td, "sub_pause_sample.mkv")
    _run_ffmpeg(
        [
            "-i",
            base_clip,
            "-i",
            srt_path,
            "-c:v",
            "copy",
            "-c:s",
            "srt",
            "-disposition:s:0",
            "default",
            sub_mkv,
        ]
    )

    meta_path = os.path.join(td, "chapters.ffmeta")
    with open(meta_path, "w", encoding="utf-8") as fh:
        fh.write(
            ";FFMETADATA1\n"
            "[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=2000\ntitle=Opening\n"
            "[CHAPTER]\nTIMEBASE=1/1000\nSTART=2000\nEND=4500\ntitle=Episode 01 Main\n"
            "[CHAPTER]\nTIMEBASE=1/1000\nSTART=4500\nEND=6000\ntitle=Ending\n"
        )
    chap_mkv = os.path.join(td, "chapter_skip_sample.mkv")
    _run_ffmpeg(["-i", base_clip, "-i", meta_path, "-map_metadata", "1", "-c", "copy", chap_mkv])

    media_root = os.path.join(td, "media_root")
    sub_dir, hidden_dir = os.path.join(media_root, "测试目录"), os.path.join(media_root, ".hidden_dir")
    os.makedirs(sub_dir, exist_ok=True)
    os.makedirs(hidden_dir, exist_ok=True)
    shutil.copy2(base_clip, os.path.join(media_root, "00_intro.mkv"))
    unicode_mkv = os.path.join(sub_dir, "番剧 第01话 [1080p].mkv")
    shutil.copy2(base_clip, unicode_mkv)
    with open(os.path.join(sub_dir, "ignore.txt"), "w", encoding="utf-8") as fh:
        fh.write("non-media text file")
    with open(os.path.join(media_root, "playlist.m3u"), "w", encoding="utf-8") as fh:
        fh.write("#EXTM3U\n00_intro.mkv\n")
    shutil.copy2(base_clip, os.path.join(media_root, ".hidden_secret.mkv"))
    shutil.copy2(base_clip, os.path.join(hidden_dir, "inside.mkv"))
    outside_mkv = os.path.join(td, "outside_secret.mkv")
    shutil.copy2(base_clip, outside_mkv)
    os.symlink(outside_mkv, os.path.join(media_root, "escape_link.mkv"))
    os.symlink(td, os.path.join(media_root, "escape_dir"))

    letterbox_mkv = os.path.join(td, "letterbox_15s_av.mkv")
    _run_ffmpeg(
        [
            "-f",
            "lavfi",
            "-i",
            "color=c=gold:s=320x120:d=15:r=24,pad=320:180:0:30:black",
            "-f",
            "lavfi",
            "-i",
            "sine=frequency=440:duration=15",
            "-c:v",
            "libx264",
            "-pix_fmt",
            "yuv420p",
            "-c:a",
            "aac",
            "-shortest",
            letterbox_mkv,
        ]
    )
    short_av_mkv = os.path.join(td, "short_2s_av.mkv")
    _run_ffmpeg(
        [
            "-f",
            "lavfi",
            "-i",
            "color=c=teal:s=320x180:d=2.5:r=24",
            "-f",
            "lavfi",
            "-i",
            "sine=frequency=330:duration=2.5",
            "-c:v",
            "libx264",
            "-pix_fmt",
            "yuv420p",
            "-c:a",
            "aac",
            "-shortest",
            short_av_mkv,
        ]
    )
    stream_mp4 = os.path.join(td, "stream_20s.mp4")
    _run_ffmpeg(
        [
            "-f",
            "lavfi",
            "-i",
            "testsrc2=size=320x180:rate=24:duration=20",
            "-c:v",
            "libx264",
            "-g",
            "24",
            "-keyint_min",
            "24",
            "-movflags",
            "+faststart",
            "-pix_fmt",
            "yuv420p",
            stream_mp4,
        ]
    )
    return {
        "base_clip": base_clip,
        "sub_mkv": sub_mkv,
        "chap_mkv": chap_mkv,
        "media_root": media_root,
        "unicode_mkv": unicode_mkv,
        "letterbox_mkv": letterbox_mkv,
        "short_av_mkv": short_av_mkv,
        "stream_mp4": stream_mp4,
    }
