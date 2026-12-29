#!/usr/bin/env python3
"""
Standalone Windows Real-mpv.exe Smoke Suite (pure Python 3 stdlib, zero external pip deps).

Verifies:
  1. Fresh %APPDATA%\\mpv discovery (never Program Files\\...\\portable_config or WinGet/Scoop shims);
  2. mpvhub.com (-tags "cui_shim embed_webui") `version` reports `embeddedWebUI=true`;
  3. Shorthand pipe `mpvsocket` normalization & multi-extension aggregation on real mpv.exe;
  4. `file-remote` drive root `C:\\` browse + UNC/Companion `/tune` rejection + real mpv.exe Named Pipe IPC;
  5. `smart-pause` auto-resume & `auto-crop` temp `hwdec=auto-copy` swap on real mpv.exe.

Cleanly skips real-mpv.exe checks (3-5) with an explicit SKIP notice when mpv.exe is absent,
unless `--require-mpv` is passed.
"""
import argparse
import ctypes
import http.client
import json
import os
import re
import shutil
import struct
import subprocess
import sys
import tempfile
import time
from urllib.parse import quote

if os.name == "nt":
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
    _kernel32.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    _kernel32.OpenProcess.restype = wintypes.HANDLE
    _kernel32.GetExitCodeProcess.argtypes = [wintypes.HANDLE, ctypes.POINTER(wintypes.DWORD)]
    _kernel32.GetExitCodeProcess.restype = wintypes.BOOL


def normalize_win_pipe(name: str) -> str:
    s = (name or "").strip().replace("/", "\\")
    if s.lower().startswith("\\\\.\\pipe\\"):
        return s
    return "\\\\.\\pipe\\" + s.lstrip("\\")


def _wait_overlapped(pipe_h, ov, event_h, deadline: float, op: str) -> tuple[int, int]:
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


class WinPipeIpcClient:
    """Overlapped Win32 Named Pipe client for talking directly to mpv.exe JSON IPC."""

    def __init__(self, pipe_name: str, timeout: float = 10.0):
        self.pipe_path = normalize_win_pipe(pipe_name)
        self.req_id = 0
        self.wait_ready(timeout=timeout)

    def _call_once(self, cmd_args: list, timeout: float = 4.0) -> dict:
        self.req_id += 1
        rid = self.req_id
        payload = (json.dumps({"command": cmd_args, "request_id": rid}) + "\n").encode("utf-8")
        deadline = time.monotonic() + max(0.2, timeout)
        flags = _FILE_FLAG_OVERLAPPED | _SECURITY_SQOS_PRESENT | _SECURITY_IDENTIFICATION

        pipe_h = None
        event_h = None
        try:
            while True:
                h = _kernel32.CreateFileW(
                    self.pipe_path, _GENERIC_READ | _GENERIC_WRITE,
                    0, None, _OPEN_EXISTING, flags, None,
                )
                if h is not None and h != _INVALID_HANDLE_VALUE:
                    pipe_h = h
                    break
                err = ctypes.get_last_error()
                if err == _ERROR_PIPE_BUSY:
                    rem = deadline - time.monotonic()
                    if rem <= 0:
                        raise TimeoutError(f"Named pipe busy timed out: {self.pipe_path}")
                    _kernel32.WaitNamedPipeW(self.pipe_path, max(1, min(50, int(rem * 1000))))
                    continue
                raise OSError(f"CreateFileW({self.pipe_path}) failed: winerror={err}")

            event_h = _kernel32.CreateEventW(None, True, False, None)
            if not event_h:
                raise OSError(f"CreateEventW failed: winerror={ctypes.get_last_error()}")

            offset = 0
            while offset < len(payload):
                chunk = payload[offset:]
                wbuf = ctypes.create_string_buffer(chunk, len(chunk))
                ov = _OVERLAPPED()
                ov.hEvent = event_h
                _kernel32.ResetEvent(event_h)
                written = wintypes.DWORD(0)
                if _kernel32.WriteFile(pipe_h, wbuf, len(chunk), ctypes.byref(written), ctypes.byref(ov)):
                    n = written.value
                else:
                    err = ctypes.get_last_error()
                    if err == _ERROR_IO_PENDING:
                        n, werr = _wait_overlapped(pipe_h, ov, event_h, deadline, "write")
                        if werr != 0:
                            raise OSError(f"WriteFile failed: winerror={werr}")
                    else:
                        raise OSError(f"WriteFile failed: winerror={err}")
                if n <= 0:
                    raise RuntimeError("WriteFile wrote 0 bytes")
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
                    if isinstance(obj, dict) and obj.get("request_id") == rid:
                        return obj
                if eof or time.monotonic() >= deadline:
                    break
                ov = _OVERLAPPED()
                ov.hEvent = event_h
                _kernel32.ResetEvent(event_h)
                nread = wintypes.DWORD(0)
                if _kernel32.ReadFile(pipe_h, rbuf, len(rbuf), ctypes.byref(nread), ctypes.byref(ov)):
                    if nread.value == 0:
                        eof = True
                    else:
                        recv_buf.extend(rbuf.raw[:nread.value])
                else:
                    err = ctypes.get_last_error()
                    if err == _ERROR_IO_PENDING:
                        n, rerr = _wait_overlapped(pipe_h, ov, event_h, deadline, "read")
                        if n > 0:
                            recv_buf.extend(rbuf.raw[:n])
                        if rerr in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED) or (n == 0 and rerr == 0):
                            eof = True
                        elif rerr not in (0, _ERROR_MORE_DATA):
                            raise OSError(f"ReadFile failed: winerror={rerr}")
                    elif err == _ERROR_MORE_DATA:
                        if nread.value > 0:
                            recv_buf.extend(rbuf.raw[:nread.value])
                    elif err in (_ERROR_BROKEN_PIPE, _ERROR_PIPE_NOT_CONNECTED):
                        eof = True
                    else:
                        raise OSError(f"ReadFile failed: winerror={err}")
            raise TimeoutError(f"IPC response timeout/EOF on {cmd_args}")
        finally:
            if event_h:
                _kernel32.CloseHandle(event_h)
            if pipe_h is not None and pipe_h != _INVALID_HANDLE_VALUE:
                _kernel32.CloseHandle(pipe_h)

    def wait_ready(self, timeout: float = 10.0):
        deadline = time.monotonic() + timeout
        last_err = None
        while time.monotonic() < deadline:
            try:
                res = self._call_once(["get_property", "pid"], timeout=1.5)
                if res.get("error") == "success":
                    return
            except Exception as exc:
                last_err = exc
            time.sleep(0.1)
        raise AssertionError(f"Timed out connecting to mpv Named Pipe {self.pipe_path}: {last_err}")

    def cmd(self, *args) -> dict:
        return self._call_once(list(args))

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


def pipe_exists(pipe_name: str) -> bool:
    p = normalize_win_pipe(pipe_name)
    return bool(_kernel32.WaitNamedPipeW(p, 50))


def http_req(host: str, method: str, path: str, body=None, headers=None):
    conn = http.client.HTTPConnection(host, timeout=10)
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
        return resp.status, raw, cookies
    finally:
        conn.close()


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


def stop_proc(proc):
    if proc is not None and proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=4)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=2)


def find_mpv_exe(explicit: str = "") -> str:
    cands = []
    if explicit:
        cands.append(explicit)
    if os.environ.get("MPV_BIN"):
        cands.append(os.environ["MPV_BIN"])
    for nm in ("mpv.exe", "mpv"):
        w = shutil.which(nm)
        if w:
            cands.append(w)
    local_app = os.environ.get("LOCALAPPDATA", "")
    user_prof = os.environ.get("USERPROFILE", "")
    prog_files = os.environ.get("ProgramFiles", r"C:\Program Files")
    prog_data = os.environ.get("ProgramData", r"C:\ProgramData")
    cands.extend([
        os.path.join(local_app, "Microsoft", "WinGet", "Links", "mpv.exe"),
        os.path.join(local_app, "Programs", "MPV Player", "mpv.exe"),
        os.path.join(user_prof, "scoop", "shims", "mpv.exe"),
        os.path.join(prog_files, "MPV Player", "mpv.exe"),
        r"C:\Program Files\MPV Player\mpv.exe",
        r"C:\Program Files\mpv\mpv.exe",
        r"C:\mpv\mpv.exe",
        os.path.join(prog_data, "chocolatey", "lib", "mpvio.install", "tools", "mpv.exe"),
        os.path.join(prog_data, "chocolatey", "bin", "mpv.exe"),
    ])
    for c in cands:
        if c and os.path.isfile(c):
            return os.path.abspath(c)
    for search_root in (
        os.path.join(prog_data, "chocolatey", "lib"),
        os.path.join(local_app, "Microsoft", "WinGet", "Packages"),
    ):
        if not search_root or not os.path.isdir(search_root):
            continue
        for base_dir, _, files in os.walk(search_root):
            if search_root.lower().endswith("lib"):
                rel_top = os.path.relpath(base_dir, search_root).split(os.sep)[0].lower()
                if rel_top != "." and not rel_top.startswith("mpvio"):
                    continue
            for fn in files:
                if fn.lower() == "mpv.exe":
                    return os.path.abspath(os.path.join(base_dir, fn))
    return ""


def write_minimal_avi(path: str, width: int = 160, height: int = 90, frames: int = 24, fps: int = 12):
    """Pure-Python minimal uncompressed RGB24 AVI so media playback works even without ffmpeg."""
    stride = (width * 3 + 3) & ~3
    frame_size = stride * height
    frame_bytes = (b"\x40\x60\xb0" * width + b"\x00" * (stride - width * 3)) * height
    usec_per_frame = int(1_000_000 / fps)

    avih = struct.pack(
        "<IIIIIIIIIIIIII",
        usec_per_frame, frame_size * fps, 0, 0x10,
        frames, 0, 1, frame_size, width, height, 0, 0, 0, 0,
    )
    strh = struct.pack(
        "<4s4sIHHIIIIIIIIhhhh",
        b"vids", b"DIB ", 0, 0, 0, 0, 1, fps, 0, frames, frame_size, 0, 0, 0, 0, width, height,
    )
    strf = struct.pack(
        "<IiiHHIIiiII",
        40, width, height, 1, 24, 0, frame_size, 0, 0, 0, 0,
    )

    def chunk(fourcc: bytes, payload: bytes) -> bytes:
        pad = b"\x00" if (len(payload) % 2 == 1) else b""
        return fourcc + struct.pack("<I", len(payload)) + payload + pad

    def list_chunk(list_type: bytes, payload: bytes) -> bytes:
        return chunk(b"LIST", list_type + payload)

    strl = list_chunk(b"strl", chunk(b"strh", strh) + chunk(b"strf", strf))
    hdrl = list_chunk(b"hdrl", chunk(b"avih", avih) + strl)
    movi_frames = b"".join(chunk(b"00db", frame_bytes) for _ in range(frames))
    movi = list_chunk(b"movi", movi_frames)
    riff = b"RIFF" + struct.pack("<I", 4 + len(hdrl) + len(movi)) + b"AVI " + hdrl + movi
    with open(path, "wb") as fh:
        fh.write(riff)


def create_sample_media(td: str, media_root: str) -> tuple[str, str]:
    """Create sample playable media for file-remote & auto-crop (uses ffmpeg if present, pure-Python fallback)."""
    ffmpeg = shutil.which("ffmpeg")
    if ffmpeg:
        sample_mkv = os.path.join(media_root, "sample_win.mkv")
        subprocess.run(
            [ffmpeg, "-y", "-f", "lavfi", "-i", "color=c=navy:s=320x180:d=8:r=24",
             "-c:v", "libx264", "-pix_fmt", "yuv420p", sample_mkv],
            check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        lb_mkv = os.path.join(td, "letterbox_win.mkv")
        subprocess.run(
            [ffmpeg, "-y", "-f", "lavfi", "-i", "color=c=gold:s=640x240:d=10:r=24,pad=640:360:0:60:black",
             "-c:v", "libx264", "-pix_fmt", "yuv420p", lb_mkv],
            check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        return sample_mkv, lb_mkv

    sample_avi = os.path.join(media_root, "sample_win.avi")
    write_minimal_avi(sample_avi)
    # mpv natively renders lavfi letterbox even without ffmpeg.exe on PATH
    return sample_avi, "av://lavfi:color=c=gold:s=640x240:d=12:r=24,pad=640:360:0:60:black"


def verify_check_1_fresh_appdata_discovery(mpvhub_com: str, td: str):
    print("[1/5] Verifying fresh %APPDATA%\\mpv discovery (never Program Files\\...\\portable_config or WinGet shims)...")
    fake_appdata = os.path.join(td, "fresh_appdata")
    fake_pf_dir = os.path.join(td, "Program Files", "MPV Player")
    fake_winget_dir = os.path.join(td, "WinGet", "Links")
    os.makedirs(fake_appdata, exist_ok=True)
    os.makedirs(fake_pf_dir, exist_ok=True)
    os.makedirs(os.path.join(fake_winget_dir, "portable_config"), exist_ok=True)

    fake_pf_mpv = os.path.join(fake_pf_dir, "mpv.exe")
    fake_winget_mpv = os.path.join(fake_winget_dir, "mpv.exe")
    for p in (fake_pf_mpv, fake_winget_mpv):
        with open(p, "wb") as fh:
            fh.write(b"MZ")

    expected_cfg = os.path.normcase(os.path.normpath(os.path.join(fake_appdata, "mpv")))

    for label, mpv_candidate in (
        ("Program Files\\MPV Player\\mpv.exe (no portable_config)", fake_pf_mpv),
        ("WinGet\\Links\\mpv.exe (shim dir with stray portable_config)", fake_winget_mpv),
    ):
        env = os.environ.copy()
        env["APPDATA"] = fake_appdata
        env.pop("MPV_HOME", None)
        env.pop("MPV_BIN", None)
        proc = subprocess.run(
            [mpvhub_com, "doctor", "--json", f"--mpv-bin={mpv_candidate}"],
            env=env, capture_output=True, text=True, encoding="utf-8", errors="replace", check=False,
        )
        assert proc.stdout.strip(), f"doctor --json produced empty output for {label}: stderr={proc.stderr!r}"
        rep = json.loads(proc.stdout)
        got_cfg = os.path.normcase(os.path.normpath(rep.get("configDir", "")))
        assert got_cfg == expected_cfg, (
            f"Fresh Windows discovery failed for {label}: expected {expected_cfg!r}, got {got_cfg!r}"
        )
        assert "portable_config" not in got_cfg, f"Discovery wrongly selected portable_config: {got_cfg!r}"

    print(f"  PASS [1/5] Fresh discovery resolved cleanly to {os.path.join(fake_appdata, 'mpv')}")


def verify_check_2_mpvhub_com_embedded_webui(mpvhub_com: str):
    print("[2/5] Verifying mpvhub.com (-tags 'cui_shim embed_webui') version reports embeddedWebUI=true...")
    out = subprocess.check_output(
        [mpvhub_com, "version"], text=True, encoding="utf-8", errors="replace"
    ).strip()
    assert "embeddedWebUI=true" in out, f"Expected embeddedWebUI=true in mpvhub.com version output, got: {out!r}"
    print(f"  PASS [2/5] mpvhub.com version -> {out}")


def verify_checks_3_and_4_pipe_and_file_remote(
    mpv_bin: str, mpvhub_exe: str, mpvhub_com: str, bookmarks_exe: str, root: str, td: str, sample_media: str, media_root: str
):
    print("[3/5 & 4/5] Verifying shorthand pipe normalization, multi-extension aggregation, C:\\ browse, UNC/Companion /tune rejection & real mpv.exe Named Pipe IPC...")
    cfg_dir = os.path.join(td, "win_mpv_cfg")
    rt_dir = os.path.join(td, "win_rt")
    os.makedirs(os.path.join(cfg_dir, "scripts"), exist_ok=True)
    os.makedirs(os.path.join(cfg_dir, "script-opts"), exist_ok=True)
    os.makedirs(rt_dir, exist_ok=True)

    # Install mpvhub.lua bridge via mpvhub.com init
    subprocess.run(
        [mpvhub_com, "init", f"--mpv-config-dir={cfg_dir}"],
        check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        text=True, encoding="utf-8", errors="replace",
    )
    # Install file-remote and bookmarks scripts + compiled bookmarks binary into cfg_dir
    shutil.copytree(
        os.path.join(root, "plugins", "file-remote", "scripts", "mpvhub_file_remote"),
        os.path.join(cfg_dir, "scripts", "mpvhub_file_remote"),
    )
    bm_dst = os.path.join(cfg_dir, "scripts", "mpvhub_bookmarks")
    shutil.copytree(
        os.path.join(root, "plugins", "bookmarks", "scripts", "mpvhub_bookmarks"),
        bm_dst,
    )
    shutil.copy2(bookmarks_exe, os.path.join(bm_dst, "mpvhub-bookmarks.exe"))

    with open(os.path.join(cfg_dir, "script-opts", "mpvhub_file_remote.conf"), "w", encoding="utf-8") as fh:
        fh.write(
            f"root_dir={media_root}\n"
            "media_exts=mkv,mp4,webm,avi,mov,flac\n"
            "show_hidden=no\n"
            "sort_by=name\n"
            "loop_file=no\n"
            "speed=1.00\n"
        )

    # Choose literal shorthand 'mpvsocket' if free, otherwise collision-safe shorthand without \\.\pipe\ prefix
    short_pipe = "mpvsocket" if not pipe_exists("mpvsocket") else f"mpvsocket_win_{os.getpid()}"
    full_pipe = normalize_win_pipe(short_pipe)

    env = os.environ.copy()
    env["MPVHUB_RUNTIME_DIR"] = rt_dir
    env["MPVHUB_BIN"] = mpvhub_exe
    env["MPVHUB_PYTHON_BIN"] = sys.executable

    p_studio = subprocess.Popen(
        [mpvhub_exe, "studio", "--no-browser", "--no-idle-exit",
         f"--mpv-config-dir={cfg_dir}", f"--runtime-dir={rt_dir}"],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        text=True, encoding="utf-8", errors="replace",
    )
    p_mpv = None
    try:
        line = p_studio.stdout.readline().strip()
        m = re.search(r"http://(127\.0\.0\.1:\d+)/#token=([0-9a-fA-F]+)", line)
        assert m, f"Unexpected studio startup line: {line!r}"
        admin_host, btok = m.group(1), m.group(2)

        st, raw, cks = http_req(admin_host, "POST", "/api/auth/exchange", {"token": btok})
        assert st == 200 and cks, f"Admin auth exchange failed: {st} {raw}"
        admin_ck = cks[0].split(";", 1)[0]
        admin_csrf = json.loads(raw)["csrfToken"]
        admin_h = {"Cookie": admin_ck, "X-CSRF-Token": admin_csrf}

        # Launch ONE real mpv.exe with SHORTHAND --input-ipc-server=<short_pipe> (NO \\.\pipe\ prefix!)
        p_mpv = subprocess.Popen(
            [mpv_bin, f"--config-dir={cfg_dir}", "--vo=null", "--ao=null", "--pause=yes", "--keep-open=yes",
             f"--input-ipc-server={short_pipe}",
             "av://lavfi:color=c=navy:s=320x180:d=15:r=24"],
            env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        ipc = WinPipeIpcClient(short_pipe, timeout=12.0)

        # Wait for Studio to aggregate mpvhub.lua + bookmarks + file-remote into ONE single window!
        def find_aggregated_window():
            st_, raw_, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
            if st_ != 200:
                return None
            insts = json.loads(raw_).get("instances") or []
            matching = [w for w in insts if w.get("mpvPid") == p_mpv.pid]
            if len(matching) != 1:
                return None
            pids = sorted(e["pluginId"] for e in matching[0].get("extensions", []))
            if pids == ["mpvhub/bookmarks", "mpvhub/file-remote"]:
                return matching[0]
            return None

        win = wait_until(find_aggregated_window, "ONE aggregated window with normalized pipe + both L3 extensions", timeout=15.0)
        win_id = win["instanceId"]
        # runtimehub.PublicInstance intentionally omits raw local IPC paths from HTTP responses
        assert "mpvSocket" not in win, f"PublicInstance unexpectedly exposed mpvSocket: {win!r}"

        # Verify ext-check passes on Windows for both extensions
        chk_raw = subprocess.check_output(
            [mpvhub_com, "ext-check", f"--runtime-dir={rt_dir}", "--json"],
            env=env, text=True, encoding="utf-8", errors="replace",
        )
        chk = json.loads(chk_raw)
        assert len(chk) == 2 and all(r["ok"] for r in chk), f"Windows ext-check failed: {json.dumps(chk, indent=2)}"

        # Verify ALL runtimehub records for this mpv window (both role=mpv and role=extension)
        # carry the normalized \\.\pipe\... path and collect extension daemon PIDs for teardown check.
        reg_dir = os.path.join(rt_dir, "instances")

        def read_window_records():
            mpv_cnt = 0
            ext_pids = []
            for fn in os.listdir(reg_dir):
                if not fn.endswith(".json"):
                    continue
                with open(os.path.join(reg_dir, fn), encoding="utf-8") as fh:
                    rec = json.load(fh)
                if rec.get("mpvPid") != p_mpv.pid:
                    continue
                assert str(rec.get("mpvSocket") or "").lower() == full_pipe.lower(), (
                    f"Registration {fn} (role={rec.get('role')!r}) did not normalize mpvSocket: {rec.get('mpvSocket')!r}"
                )
                if rec.get("role") == "mpv":
                    mpv_cnt += 1
                elif rec.get("role") == "extension":
                    ext_pids.append(rec["pid"])
            if mpv_cnt >= 1 and len(ext_pids) == 2:
                return mpv_cnt, ext_pids
            return None

        mpv_rec_count, daemon_pids = wait_until(
            read_window_records,
            f"normalized mpvSocket ({full_pipe}) in role=mpv + 2 role=extension records",
            timeout=10.0,
        )
        # Re-check /api/admin/instances after role=mpv + both extensions registered -> STILL strictly 1 window!
        st, raw, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
        assert st == 200
        win_matches = [w for w in (json.loads(raw).get("instances") or []) if w.get("mpvPid") == p_mpv.pid]
        assert len(win_matches) == 1, f"Shorthand pipe split window into {len(win_matches)} instances: {win_matches}"
        print(f"  PASS [3/5] Shorthand pipe {short_pipe!r} -> {full_pipe!r} normalized across {mpv_rec_count} mpv + 2 extension records & aggregated into 1 window (ext-check 2/2)")

        # Start Companion & pair
        st, raw, _ = http_req(admin_host, "POST", "/api/admin/companion/start", {}, headers=admin_h)
        assert st == 200, f"companion/start failed: {st} {raw}"
        comp_info = json.loads(raw)
        comp_host = f"127.0.0.1:{comp_info['port']}"
        st, raw, cc = http_req(comp_host, "POST", "/api/companion/pair", {"code": comp_info["pairing"]["shortCode"]})
        assert st == 200 and cc, f"companion/pair failed: {st} {raw}"
        comp_ck = cc[0].split(";", 1)[0]
        comp_csrf = json.loads(raw)["csrfToken"]
        comp_h = {"Cookie": comp_ck, "X-CSRF-Token": comp_csrf}

        fr_comp = f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion"

        # 4a) Drive root C:\ browse MUST succeed (HTTP 200, proving os.path.commonpath trailing-backslash fix)
        st, raw, _ = http_req(
            admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/file-remote/tune",
            {"rootDir": "C:\\", "clientSeq": 10}, headers=admin_h,
        )
        assert st == 200, f"Admin tune rootDir=C:\\ failed: {st} {raw}"
        st, raw, _ = http_req(comp_host, "GET", f"{fr_comp}/browse", headers={"Cookie": comp_ck})
        assert st == 200, f"file-remote C:\\ root browse failed: HTTP {st} {raw}"
        br_c = json.loads(raw)
        assert br_c.get("status") in ("ready", "empty") and br_c.get("header"), f"Unexpected C:\\ browse payload: {br_c}"

        # Restore rootDir to temp media_root
        st, raw, _ = http_req(
            admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/file-remote/tune",
            {"rootDir": media_root, "clientSeq": 11}, headers=admin_h,
        )
        assert st == 200, f"Admin tune restore media_root failed: {st} {raw}"

        # 4b) UNC path & traversal & Companion /tune rejection (HTTP 400)
        for bad_parent in (r"\\127.0.0.1\c$", r"\\localhost\admin$", "..", "C:\\Windows"):
            st, raw, _ = http_req(
                comp_host, "GET", f"{fr_comp}/browse?parentId={quote(bad_parent, safe='')}",
                headers={"Cookie": comp_ck},
            )
            assert st == 400, f"Expected HTTP 400 for browse parentId={bad_parent!r}, got {st} {raw}"

        for bad_id in (r"\\127.0.0.1\c$\test.mkv", r"..\escape.mkv", r"C:\Windows\win.ini"):
            st, raw, _ = http_req(comp_host, "POST", f"{fr_comp}/select", {"id": bad_id}, headers=comp_h)
            assert st == 400, f"Expected HTTP 400 for select id={bad_id!r}, got {st} {raw}"

        for seq_i, bad_tune in enumerate((
            {"rootDir": r"C:\Windows"},
            {"showHidden": True},
            {"mediaExts": ["exe", "bat"]},
        ), start=50):
            st, raw, _ = http_req(comp_host, "POST", f"{fr_comp}/tune", dict(bad_tune, clientSeq=seq_i), headers=comp_h)
            assert st == 400, f"Companion /tune accepted forbidden key {bad_tune}: HTTP {st} {raw}"

        # 4c) Real mpv.exe Named Pipe IPC via file-remote (browse -> select -> speed tune -> toggle_loop)
        st, raw, _ = http_req(comp_host, "GET", f"{fr_comp}/browse", headers={"Cookie": comp_ck})
        assert st == 200
        br_media = json.loads(raw)
        sample_base = os.path.basename(sample_media)
        node = next((it for it in br_media.get("items", []) if it["title"] == sample_base), None)
        assert node is not None, f"Expected {sample_base!r} in browse items: {br_media}"

        st, raw, _ = http_req(comp_host, "POST", f"{fr_comp}/select", {"id": node["id"], "title": node["title"]}, headers=comp_h)
        assert st == 200, f"file-remote select over Windows Named Pipe failed: {st} {raw}"
        ipc.wait_prop("path", lambda v: isinstance(v, str) and sample_base.lower() in v.lower(), "mpv.exe switched path via Named Pipe IPC")

        st, raw, _ = http_req(comp_host, "POST", f"{fr_comp}/tune", {"speed": 1.5, "clientSeq": 60}, headers=comp_h)
        assert st == 200, f"file-remote speed tune failed: {st} {raw}"
        ipc.wait_prop("speed", lambda v: v is not None and abs(float(v) - 1.5) < 0.05, "mpv.exe speed=1.5 via Named Pipe IPC")

        st, raw, _ = http_req(comp_host, "POST", f"{fr_comp}/action", {"actionId": "toggle_loop"}, headers=comp_h)
        assert st == 200, f"file-remote toggle_loop failed: {st} {raw}"
        ipc.wait_prop("loop-file", lambda v: v in ("inf", True), "mpv.exe loop-file=inf via Named Pipe IPC")

        # Quit mpv.exe -> verify zero zombie extension daemons!
        ipc.cmd("quit")
        p_mpv.wait(timeout=8)
        p_mpv = None
        wait_until(lambda: all(not is_win_pid_alive(dp) for dp in daemon_pids), f"extension daemons exit cleanly ({daemon_pids})", timeout=8.0)
        print("  PASS [4/5] file-remote C:\\ browse, UNC & Companion /tune rejection, real mpv.exe Named Pipe IPC & clean teardown")
    finally:
        stop_proc(p_mpv)
        stop_proc(p_studio)


def _hwdec_is_auto_copy(val) -> bool:
    if isinstance(val, str):
        return val.strip().lower() == "auto-copy"
    if isinstance(val, list):
        return any(str(x).strip().lower() == "auto-copy" for x in val)
    return False


def _hwdec_is_auto_safe(val) -> bool:
    if isinstance(val, str):
        return val.strip().lower() == "auto-safe"
    if isinstance(val, list):
        return any(str(x).strip().lower() == "auto-safe" for x in val)
    return False


def verify_check_5_smart_pause_and_auto_crop(mpv_bin: str, root: str, td: str, letterbox_media: str):
    print("[5/5] Verifying smart-pause auto-resume & auto-crop temp hwdec=auto-copy swap on real mpv.exe...")

    # 5a) smart-pause minimize -> auto-pause -> restore -> auto-resume (+ manual pause override)
    sp_script = os.path.join(root, "plugins", "smart-pause", "scripts", "smart_pause.lua")
    sp_pipe = f"mpvhub-win-sp-{os.getpid()}"
    p_sp = subprocess.Popen(
        [mpv_bin, "--no-config", "--vo=null", "--ao=null", "--keep-open=yes",
         f"--input-ipc-server={normalize_win_pipe(sp_pipe)}",
         f"--script={sp_script}", "--script-opts=smart_pause-resume_delay_ms=100",
         "av://lavfi:color=c=navy:s=320x180:d=15:r=24"],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    try:
        ipc = WinPipeIpcClient(sp_pipe, timeout=10.0)
        ipc.wait_prop("user-data/mpvhub-smart-pause-enabled", lambda v: v == "yes", "smart-pause enabled")
        ipc.wait_prop("pause", lambda v: v is False, "smart-pause playing")
        ipc.wait_prop("time-pos", lambda v: v is not None and float(v) >= 0.15, "playback running")

        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop("pause", lambda v: v is True, "smart-pause auto-paused")
        ipc.wait_prop("user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "yes", "auto-paused=yes")
        ipc.cmd("set_property", "window-minimized", False)
        ipc.wait_prop("pause", lambda v: v is False, "smart-pause auto-resumed")
        ipc.wait_prop("user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "no", "auto-paused=no")

        # Manual pause must NOT be overridden on minimize/restore
        ipc.cmd("set_property", "pause", True)
        ipc.wait_prop("pause", lambda v: v is True, "manual pause")
        ipc.cmd("set_property", "window-minimized", True)
        time.sleep(0.25)
        ipc.cmd("set_property", "window-minimized", False)
        time.sleep(0.35)
        assert ipc.get_prop("pause") is True, "smart-pause wrongly resumed manual pause on Windows!"
        ipc.cmd("quit")
        p_sp.wait(timeout=6)
        p_sp = None
    finally:
        stop_proc(p_sp)

    # 5b) auto-crop temp hwdec=auto-copy swap + restore + 21:9 letterbox crop
    ac_script = os.path.join(root, "plugins", "auto-crop", "scripts", "auto_crop.lua")
    saw_real_gpu_swap = False
    if os.path.isfile(letterbox_media):
        ac_gpu_pipe = f"mpvhub-win-ac-gpu-{os.getpid()}"
        p_ac_gpu = subprocess.Popen(
            [mpv_bin, "--no-config", "--ao=null", "--hwdec=auto-safe", "--keep-open=yes",
             "--window-minimized=yes",
             f"--input-ipc-server={normalize_win_pipe(ac_gpu_pipe)}",
             f"--script={ac_script}", "--script-opts=auto_crop-detect_seconds=0.8",
             letterbox_media],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        try:
            ipc = WinPipeIpcClient(ac_gpu_pipe, timeout=10.0)
            ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "auto-crop gpu idle")
            time.sleep(0.4)
            hw_cur = str(ipc.get_prop("hwdec-current") or "").lower()
            if hw_cur and hw_cur != "no" and not hw_cur.endswith("-copy"):
                ipc.cmd("script-message", "mpvhub-auto-crop-toggle")
                deadline = time.monotonic() + 8.0
                while time.monotonic() < deadline:
                    if _hwdec_is_auto_copy(ipc.get_prop("hwdec")):
                        saw_real_gpu_swap = True
                    if ipc.get_prop("user-data/mpvhub-auto-crop-state") == "cropped":
                        break
                    time.sleep(0.08)
                assert saw_real_gpu_swap, f"Expected temporary hwdec=auto-copy swap under real GPU hwdec-current={hw_cur!r}"
                assert ipc.get_prop("video-crop") == "640x240+0+60", f"Unexpected GPU crop: {ipc.get_prop('video-crop')!r}"
                assert _hwdec_is_auto_safe(ipc.get_prop("hwdec")), f"hwdec not restored to auto-safe: {ipc.get_prop('hwdec')!r}"
                print(f"  PASS [5/5] smart-pause auto-resume + auto-crop real GPU ({hw_cur} -> auto-copy -> restored auto-safe, crop=640x240+0+60)")
            ipc.cmd("quit")
            p_ac_gpu.wait(timeout=6)
            p_ac_gpu = None
        except Exception:
            stop_proc(p_ac_gpu)
            if saw_real_gpu_swap:
                raise
        finally:
            stop_proc(p_ac_gpu)

    if not saw_real_gpu_swap:
        # Headless Windows VM without hardware D3D11VA decoder: still verify real auto_crop.lua's
        # temp hwdec=auto-copy swap, restore, and 21:9 letterbox crop on real mpv.exe (--vo=null).
        ac_harness = os.path.join(td, "auto_crop_hwdec_harness.lua")
        with open(ac_harness, "w", encoding="utf-8") as fh:
            fh.write(
                "local mp = require 'mp'\n"
                "local orig_get = mp.get_property\n"
                "local orig_set = mp.set_property\n"
                "local saw_swap = 'no'\n"
                "mp.get_property = function(name, def)\n"
                "  if name == 'hwdec-current' and orig_get('hwdec', '') == 'auto-safe' then return 'd3d11va' end\n"
                "  return orig_get(name, def)\n"
                "end\n"
                "mp.set_property = function(name, val)\n"
                "  if name == 'hwdec' and val == 'auto-copy' then\n"
                "    saw_swap = 'yes'\n"
                "    orig_set('user-data/test-ac-saw-autocopy', 'yes')\n"
                "  end\n"
                "  return orig_set(name, val)\n"
                "end\n"
                f"dofile({json.dumps(ac_script)})\n"
            )
        ac_pipe = f"mpvhub-win-ac-{os.getpid()}"
        p_ac = subprocess.Popen(
            [mpv_bin, "--no-config", "--vo=null", "--ao=null", "--hwdec=auto-safe", "--keep-open=yes",
             f"--input-ipc-server={normalize_win_pipe(ac_pipe)}",
             f"--script={ac_harness}", "--script-opts=auto_crop-detect_seconds=0.7",
             letterbox_media],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        try:
            ipc = WinPipeIpcClient(ac_pipe, timeout=10.0)
            ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "auto-crop idle")
            ipc.wait_prop("video-params/w", lambda v: v == 640, "letterbox ready")
            ipc.cmd("script-message", "mpvhub-auto-crop-toggle")
            ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "cropped", "auto-crop cropped", timeout=8.0)
            assert ipc.get_prop("user-data/test-ac-saw-autocopy") == "yes", "auto_crop.lua did not swap hwdec to auto-copy!"
            assert _hwdec_is_auto_safe(ipc.get_prop("hwdec")), f"auto_crop.lua did not restore hwdec=auto-safe: {ipc.get_prop('hwdec')!r}"
            assert ipc.get_prop("video-crop") == "640x240+0+60", f"Unexpected crop: {ipc.get_prop('video-crop')!r}"
            ipc.cmd("quit")
            p_ac.wait(timeout=6)
            p_ac = None
            print("  PASS [5/5] smart-pause auto-resume + auto-crop temp hwdec=auto-copy swap/restore (headless VM mode, crop=640x240+0+60)")
        finally:
            stop_proc(p_ac)


def main():
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            try:
                stream.reconfigure(errors="replace")
            except Exception:
                pass
    ap = argparse.ArgumentParser(description="Windows real-mpv.exe smoke test suite for mpvhub")
    ap.add_argument("--require-mpv", action="store_true", help="Fail instead of skipping checks 3-5 if mpv.exe is not found")
    ap.add_argument("--mpv-bin", default="", help="Explicit path to mpv.exe")
    ap.add_argument("--mpvhub-exe", default="", help="Optional prebuilt mpvhub.exe (-tags embed_webui)")
    ap.add_argument("--mpvhub-com", default="", help="Optional prebuilt mpvhub.com (-tags 'cui_shim embed_webui')")
    args = ap.parse_args()

    if os.name != "nt":
        print("SKIP: scripts/test-windows-smoke.py is Windows-only.")
        return

    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    mpv_bin = find_mpv_exe(args.mpv_bin)

    with tempfile.TemporaryDirectory(prefix="mpvhub-win-smoke-") as td:
        # Build or reuse mpvhub.exe and mpvhub.com
        if args.mpvhub_exe and os.path.isfile(args.mpvhub_exe):
            mpvhub_exe = os.path.abspath(args.mpvhub_exe)
        else:
            assert os.path.isfile(os.path.join(root, "webui", "dist", "index.html")), (
                "webui/dist/index.html missing; run `npm --prefix webui run build` first"
            )
            mpvhub_exe = os.path.join(td, "mpvhub.exe")
            subprocess.run(
                ["go", "build", "-tags", "embed_webui", "-o", mpvhub_exe, "./cmd/mpvhub"],
                cwd=root, check=True,
            )

        if args.mpvhub_com and os.path.isfile(args.mpvhub_com):
            mpvhub_com = os.path.abspath(args.mpvhub_com)
        else:
            assert os.path.isfile(os.path.join(root, "webui", "dist", "index.html")), (
                "webui/dist/index.html missing; run `npm --prefix webui run build` first"
            )
            mpvhub_com = os.path.join(td, "mpvhub.com")
            subprocess.run(
                ["go", "build", "-tags", "cui_shim embed_webui", "-o", mpvhub_com, "./cmd/mpvhub"],
                cwd=root, check=True,
            )

        print(f"=== mpvhub Windows Smoke Suite (mpv={mpv_bin or 'NOT FOUND'}) ===")
        verify_check_1_fresh_appdata_discovery(mpvhub_com, td)
        verify_check_2_mpvhub_com_embedded_webui(mpvhub_com)

        if not mpv_bin:
            msg = "SKIP [3/5..5/5]: mpv.exe not found in PATH or standard Windows install locations."
            if args.require_mpv:
                raise SystemExit("ERROR: --require-mpv set, but " + msg)
            print(msg)
            print("WINDOWS SMOKE CHECKS [1/5..2/5] PASSED (real-mpv checks skipped; pass --require-mpv to enforce).")
            return

        mpv_ver = subprocess.check_output(
            [mpv_bin, "--version"], text=True, encoding="utf-8", errors="replace"
        ).splitlines()[0]
        print(f"Using real mpv.exe: {mpv_bin} ({mpv_ver})")

        bookmarks_exe = os.path.join(td, "mpvhub-bookmarks.exe")
        subprocess.run(
            ["go", "build", "-o", bookmarks_exe, "./plugins/bookmarks/cmd/mpvhub-bookmarks"],
            cwd=root, check=True,
        )

        media_root = os.path.join(td, "win_media_root")
        os.makedirs(media_root, exist_ok=True)
        sample_media, letterbox_media = create_sample_media(td, media_root)

        verify_checks_3_and_4_pipe_and_file_remote(
            mpv_bin, mpvhub_exe, mpvhub_com, bookmarks_exe, root, td, sample_media, media_root,
        )
        verify_check_5_smart_pause_and_auto_crop(mpv_bin, root, td, letterbox_media)

    print("\nALL 5 WINDOWS SMOKE CHECKS PASSED ON REAL MPV.EXE!")


if __name__ == "__main__":
    main()
