#!/usr/bin/env python3
"""
Real Vanilla mpv End-to-End Proof Suite for ALL First-Party Plugins:
  1. mpvhub/sub-pause     (L1 · Pure MuJS .js, zero optionsSchema, Preexisting preservation)
  2. mpvhub/chapter-skip  (L2 · Pure Lua, full optionsSchema + offline 0600 secret + slot:sponsor-skip)
  3. mpvhub/sharpen-lite  (Shader · GLSL, 5-stage deterministic shader ordering)
  4. mpvhub/file-remote   (L3 · Pure Python 3 stdlib, TCP loopback + non-JSON .conf save + N-level Unicode browser + negative security tests)
  5. mpvhub/bookmarks     (L3 · Zero-dep Go, Unix 0600 + write-only 0600 secret env-never-written + controls)
  6. 6 Core Lua L2 Plugins:
     - mpvhub/smart-pause   (minimize/restore auto-resume + manual override)
     - mpvhub/stream-reload (local HTTP Range fault-injection multi-retry resume + max_retries stop)
     - mpvhub/auto-crop     (21:9 letterbox crop + paused guard + user crop preservation)
     - mpvhub/hold-speed    (hold boost + focused=false & minimize release)
     - mpvhub/night-audio   (night/voice @mpvhub_night_audio filter attach/remove + user af preservation)
     - mpvhub/sleep-timer   (EOF fade_seconds=0 keep-open restore + Alt+x cancel)
  + TRIPLE CONCURRENT L3 extensions (uvu/uvu-anime + mpvhub/file-remote + mpvhub/bookmarks) in ONE real mpv window!

Also validates live wire responses (including /ext/v1/health displayNameL10n & /ext/v1/admin/reload)
against docs/schemas/ext-v1.schema.json with jsonschema (Draft 2020-12).
"""
import http.client
import json
import os
import platform
import re
import shutil
import socket
import socketserver
import stat
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import quote

import jsonschema
from jsonschema import Draft202012Validator


def read_text(path):
    with open(path, encoding="utf-8") as fh:
        return fh.read()


def read_json(path):
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def host_goos():
    if sys.platform.startswith("linux"):
        return "linux"
    if sys.platform == "darwin":
        return "darwin"
    if os.name == "nt":
        return "windows"
    return sys.platform


def host_goarch():
    m = (platform.machine() or "").lower()
    if m in ("x86_64", "amd64", "x64"):
        return "amd64"
    if m in ("aarch64", "arm64"):
        return "arm64"
    raise RuntimeError(f"Unsupported host architecture for E2E pack: {m!r}")


class QuietHTTPServer(HTTPServer):
    def handle_error(self, request, client_address):
        _, exc, _ = sys.exc_info()
        if isinstance(exc, (BrokenPipeError, ConnectionResetError)):
            return
        super().handle_error(request, client_address)


class ThreadingQuietHTTPServer(socketserver.ThreadingMixIn, QuietHTTPServer):
    daemon_threads = True


class MockAnimeHandler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def _send(self, code, obj):
        raw = json.dumps(obj).encode("utf-8")
        try:
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)
        except BrokenPipeError:
            pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", "0"))
        if n > 0:
            self.rfile.read(n)
        if self.path == "/api/v2/match":
            self._send(200, {
                "isMatched": True,
                "matches": [{
                    "episodeId": 9001, "animeId": 100,
                    "animeTitle": "葬送的芙莉莲", "episodeTitle": "第1话",
                }],
            })
        else:
            self._send(200, {"data": []})

    def do_GET(self):
        if self.path.startswith("/api/v2/comment/9001"):
            self._send(200, {
                "count": 2,
                "comments": [
                    {"cid": 1, "p": "0.5,1,16777215", "m": "triple L3 test 1"},
                    {"cid": 2, "p": "1.5,1,16777215", "m": "triple L3 test 2"},
                ],
            })
        else:
            self._send(200, {"data": [], "total": 0})


class UnixHTTPConnection(http.client.HTTPConnection):
    def __init__(self, unix_socket_path, timeout=10):
        super().__init__("localhost", timeout=timeout)
        self._unix_socket_path = unix_socket_path

    def connect(self):
        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        sock.settimeout(self.timeout)
        sock.connect(self._unix_socket_path)
        self.sock = sock


def ext_rpc_req(rec, method, path, body=None, headers=None):
    net = rec.get("rpcNetwork")
    addr = rec.get("rpcAddr")
    if net == "unix":
        conn = UnixHTTPConnection(addr, timeout=10)
    elif net == "tcp":
        conn = http.client.HTTPConnection(addr, timeout=10)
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
        raw = resp.read()
        return resp.status, raw
    finally:
        conn.close()


class IpcClient:
    def __init__(self, sock_path, timeout=10.0):
        self.s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.s.settimeout(5.0)
        deadline = time.time() + timeout
        while True:
            try:
                self.s.connect(sock_path)
                break
            except OSError:
                if time.time() > deadline:
                    raise
                time.sleep(0.05)
        self.f = self.s.makefile("r", encoding="utf-8", errors="replace")
        self.req_id = 0

    def cmd(self, *args):
        self.req_id += 1
        rid = self.req_id
        self.s.sendall((json.dumps({"command": list(args), "request_id": rid}) + "\n").encode("utf-8"))
        deadline = time.time() + 5.0
        while time.time() < deadline:
            line = self.f.readline()
            if not line:
                raise RuntimeError("IPC EOF")
            obj = json.loads(line)
            if obj.get("request_id") == rid:
                return obj
        raise TimeoutError(f"IPC timeout on {args}")

    def get_prop(self, name):
        return self.cmd("get_property", name).get("data")

    def wait_prop(self, name, pred, desc, timeout=8.0):
        deadline = time.time() + timeout
        last = None
        while time.time() < deadline:
            last = self.get_prop(name)
            if pred(last):
                return last
            time.sleep(0.1)
        raise AssertionError(f"Timeout waiting for {desc} (prop {name!r}, last={last!r})")

    def close(self):
        try:
            self.f.close()
        finally:
            self.s.close()


def http_req(host, method, path, body=None, headers=None):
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


def wait_until(fn, desc, timeout=10.0, interval=0.15):
    deadline = time.time() + timeout
    last_err = None
    while time.time() < deadline:
        try:
            res = fn()
            if res:
                return res
        except Exception as exc:
            last_err = exc
        time.sleep(interval)
    raise AssertionError(f"Timeout waiting for {desc}; last_err={last_err}")


def is_pid_alive(pid):
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False


def _validator_for_def(schema_doc, def_name):
    return Draft202012Validator({
        "$schema": schema_doc["$schema"],
        "$defs": schema_doc["$defs"],
        "$ref": f"#/$defs/{def_name}",
    })


def validate_def(schema_doc, def_name, instance, label):
    try:
        _validator_for_def(schema_doc, def_name).validate(instance)
    except jsonschema.ValidationError as exc:
        raise AssertionError(
            f"JSON Schema validation failed for {label} (#/$defs/{def_name}): {exc.message}\n"
            f"Payload: {json.dumps(instance, ensure_ascii=False, indent=2)}"
        ) from exc


def validate_def_rejects(schema_doc, def_name, instance, label):
    try:
        _validator_for_def(schema_doc, def_name).validate(instance)
    except jsonschema.ValidationError:
        return
    raise AssertionError(
        f"Expected JSON Schema #/$defs/{def_name} to REJECT {label}, but it validated!\n"
        f"Payload: {json.dumps(instance, ensure_ascii=False, indent=2)}"
    )


def synthesize_media(td):
    base_clip = os.path.join(td, "base_6s.mkv")
    subprocess.run(
        ["ffmpeg", "-y", "-f", "lavfi", "-i", "color=c=navy:s=320x180:d=6:r=24",
         "-c:v", "libx264", "-pix_fmt", "yuv420p", base_clip],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    # 1) SRT subtitle video for L1 mpvhub/sub-pause (line 0.3s -> 1.3s)
    srt_path = os.path.join(td, "learn.srt")
    with open(srt_path, "w", encoding="utf-8") as fh:
        fh.write("1\n00:00:00,300 --> 00:00:01,300\nHello mpvhub sub-pause\n\n2\n00:00:02,500 --> 00:00:04,500\nSecond line\n")
    sub_mkv = os.path.join(td, "sub_pause_sample.mkv")
    subprocess.run(
        ["ffmpeg", "-y", "-i", base_clip, "-i", srt_path,
         "-c:v", "copy", "-c:s", "srt", "-disposition:s:0", "default", sub_mkv],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    # 2) Chaptered MKV for L2 mpvhub/chapter-skip (0-2s Opening, 2-4.5s Main, 4.5-6s Ending)
    meta_path = os.path.join(td, "chapters.ffmeta")
    with open(meta_path, "w", encoding="utf-8") as fh:
        fh.write(
            ";FFMETADATA1\n"
            "[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=2000\ntitle=Opening\n"
            "[CHAPTER]\nTIMEBASE=1/1000\nSTART=2000\nEND=4500\ntitle=Episode 01 Main\n"
            "[CHAPTER]\nTIMEBASE=1/1000\nSTART=4500\nEND=6000\ntitle=Ending\n"
        )
    chap_mkv = os.path.join(td, "chapter_skip_sample.mkv")
    subprocess.run(
        ["ffmpeg", "-y", "-i", base_clip, "-i", meta_path, "-map_metadata", "1", "-c", "copy", chap_mkv],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    # 3) Nested media library with Unicode/spaces/brackets + negative-security fixtures for mpvhub/file-remote
    media_root = os.path.join(td, "media_root")
    sub_dir = os.path.join(media_root, "测试目录")
    hidden_dir = os.path.join(media_root, ".hidden_dir")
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

    # 4) 15s 21:9 letterbox (320x120 bright band centered in 320x180 black) with 440Hz audio
    #    Used by auto-crop, smart-pause, hold-speed, and night-audio.
    letterbox_mkv = os.path.join(td, "letterbox_15s_av.mkv")
    subprocess.run(
        ["ffmpeg", "-y",
         "-f", "lavfi", "-i", "color=c=gold:s=320x120:d=15:r=24,pad=320:180:0:30:black",
         "-f", "lavfi", "-i", "sine=frequency=440:duration=15",
         "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", letterbox_mkv],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    # 5) Short 2.5s video+audio clip for sleep-timer EOF test
    short_av_mkv = os.path.join(td, "short_2s_av.mkv")
    subprocess.run(
        ["ffmpeg", "-y",
         "-f", "lavfi", "-i", "color=c=teal:s=320x180:d=2.5:r=24",
         "-f", "lavfi", "-i", "sine=frequency=330:duration=2.5",
         "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", short_av_mkv],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    # 6) 20s faststart MP4 with keyframes every 1s for stream-reload HTTP Range fault injection
    stream_mp4 = os.path.join(td, "stream_20s.mp4")
    subprocess.run(
        ["ffmpeg", "-y", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=20",
         "-c:v", "libx264", "-g", "24", "-keyint_min", "24", "-movflags", "+faststart",
         "-pix_fmt", "yuv420p", stream_mp4],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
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


def make_fault_range_handler(stream_bytes, state):
    total = len(stream_bytes)

    class FaultRangeHandler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, *_):
            pass

        def do_GET(self):
            if self.path == "/always-fail.mp4":
                with state["lock"]:
                    state["fail_reqs"] += 1
                body = b"service unavailable"
                self.send_response(503)
                self.send_header("Content-Length", str(len(body)))
                self.send_header("Connection", "close")
                self.end_headers()
                self.wfile.write(body)
                return

            if self.path != "/resume.mp4":
                self.send_response(404)
                self.send_header("Content-Length", "0")
                self.send_header("Connection", "close")
                self.end_headers()
                return

            rng = self.headers.get("Range")
            with state["lock"]:
                if not rng or rng.startswith("bytes=0-"):
                    state["resume_reqs"] += 1
                req_num = state["resume_reqs"]

            # Retry #1 fails with 503 BEFORE file-loaded to prove saved_resume_pos survives across multi-retry!
            if req_num == 2:
                body = b"temporary 503"
                self.send_response(503)
                self.send_header("Content-Length", str(len(body)))
                self.send_header("Connection", "close")
                self.end_headers()
                self.wfile.write(body)
                return

            start, end = 0, total - 1
            status = 200
            if rng:
                m = re.match(r"bytes=(\d+)-(\d*)", rng)
                if m:
                    start = int(m.group(1))
                    if m.group(2):
                        end = min(total - 1, int(m.group(2)))
                    status = 206

            length = max(0, end - start + 1)
            self.send_response(status)
            self.send_header("Content-Type", "video/mp4")
            self.send_header("Accept-Ranges", "bytes")
            if status == 206:
                self.send_header("Content-Range", f"bytes {start}-{end}/{total}")
            self.send_header("Content-Length", str(length))
            self.send_header("Connection", "close")
            self.end_headers()

            try:
                if req_num == 1:
                    # Send first 25% (~5s of 20s) then abruptly disconnect -> premature EOF
                    cutoff = min(end + 1, int(total * 0.25))
                    if start < cutoff:
                        self.wfile.write(stream_bytes[start:cutoff])
                        self.wfile.flush()
                    return

                # Retry #2+ serves full requested range cleanly
                self.wfile.write(stream_bytes[start:end + 1])
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError):
                pass

    return FaultRangeHandler


def stop_proc(proc):
    if proc is not None and proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=4)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=2)


def run_six_lua_plugins_e2e(mpv_bin, mpvhub_bin, regtool_bin, root, td, media, env):
    print("[6/6] Running real-mpv E2E coverage for the 6 core Lua plugins (smart-pause, stream-reload, auto-crop, hold-speed, night-audio, sleep-timer)...")
    lua6_pkgs = os.path.join(td, "lua6_pkgs")
    lua6_cfg = os.path.join(td, "lua6_cfg")
    os.makedirs(lua6_pkgs, exist_ok=True)
    os.makedirs(os.path.join(lua6_cfg, "script-opts"), exist_ok=True)
    with open(os.path.join(lua6_cfg, "mpv.conf"), "w", encoding="utf-8") as fh:
        fh.write("# Isolated config for 6-Lua-plugin E2E\n")
    with open(os.path.join(lua6_cfg, "input.conf"), "w", encoding="utf-8") as fh:
        fh.write("# Isolated input.conf\n")

    slugs = ("smart-pause", "stream-reload", "auto-crop", "hold-speed", "night-audio", "sleep-timer")
    for slug in slugs:
        pdir = os.path.join(root, "plugins", slug)
        mpath = os.path.join(pdir, "manifest.yaml")
        subprocess.run([regtool_bin, "lint", "--draft", mpath], check=True, stdout=subprocess.PIPE)
        subprocess.run([regtool_bin, "lint", "--draft", pdir], check=True, stdout=subprocess.PIPE)
        tgz = os.path.join(lua6_pkgs, f"{slug}.tar.gz")
        subprocess.run([regtool_bin, "pack", "--src", pdir, "--out", tgz], check=True, stdout=subprocess.PIPE)
        subprocess.run(
            [mpvhub_bin, "install", "--local", f"--mpv-config-dir={lua6_cfg}", f"--mpv-bin={mpv_bin}", mpath, tgz],
            check=True, stdout=subprocess.PIPE,
        )

    lua6_inp = read_text(os.path.join(lua6_cfg, "input.conf"))
    for expected_binding in (
        "Alt+m script-message mpvhub-smart-pause-toggle",
        "Alt+r script-message mpvhub-stream-reload-now",
        "Alt+c script-message mpvhub-auto-crop-toggle",
        "Alt+RIGHT script-binding hold_speed/hold",
        "Alt+a script-message mpvhub-night-audio-cycle",
        "Alt+t script-message mpvhub-sleep-timer-cycle",
        "Alt+x script-message mpvhub-sleep-timer-cancel",
    ):
        assert expected_binding in lua6_inp, f"Missing managed binding {expected_binding!r} in lua6_cfg/input.conf:\n{lua6_inp}"

    # --- 6a) smart-pause: minimize/restore auto-resume + manual override ---
    sock_sp = os.path.join(td, "mpv_smart_pause.sock")
    p_sp = subprocess.Popen(
        [mpv_bin, f"--config-dir={lua6_cfg}", "--vo=null", "--ao=null", "--keep-open=yes",
         "--script-opts=smart_pause-resume_delay_ms=100",
         f"--input-ipc-server={sock_sp}", media["letterbox_mkv"]],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc = IpcClient(sock_sp)
        ipc.wait_prop("user-data/mpvhub-smart-pause-enabled", lambda v: v == "yes", "smart-pause enabled")
        ipc.wait_prop("pause", lambda v: v is False, "smart-pause initial playing")
        ipc.wait_prop("time-pos", lambda v: v is not None and float(v) >= 0.15, "smart-pause playback started")

        # Minimize -> auto-pause -> restore -> auto-resume
        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop("pause", lambda v: v is True, "smart-pause paused on minimize")
        ipc.wait_prop("user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "yes", "smart-pause auto_paused=yes")
        ipc.cmd("set_property", "window-minimized", False)
        ipc.wait_prop("pause", lambda v: v is False, "smart-pause auto-resumed on restore")
        ipc.wait_prop("user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "no", "smart-pause auto_paused cleared")

        # Manual pause before minimize -> restore MUST NOT override user pause
        ipc.cmd("set_property", "pause", True)
        ipc.wait_prop("pause", lambda v: v is True, "manual pause")
        ipc.cmd("set_property", "window-minimized", True)
        time.sleep(0.25)
        assert ipc.get_prop("user-data/mpvhub-smart-pause-auto-paused") == "no", "manual pause wrongly marked auto_paused"
        ipc.cmd("set_property", "window-minimized", False)
        time.sleep(0.35)
        assert ipc.get_prop("pause") is True, "smart-pause overrode user's manual pause on restore!"

        # Manual unpause while minimized invalidates auto_paused ownership
        ipc.cmd("set_property", "pause", False)
        ipc.wait_prop("pause", lambda v: v is False, "resumed before minimize")
        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop("user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "yes", "re-auto-paused")
        ipc.cmd("set_property", "pause", False)
        ipc.wait_prop("user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "no", "manual unpause cleared auto_paused")
        ipc.cmd("set_property", "window-minimized", False)
        assert ipc.get_prop("pause") is False
        ipc.cmd("quit")
        ipc.close()
        p_sp.wait(timeout=6)
        p_sp = None
        print("  PASS [6a] smart-pause (minimize/restore auto-resume + manual pause/unpause override)")
    finally:
        stop_proc(p_sp)

    # --- 6b) auto-crop: 21:9 letterbox crop + paused guard + user crop preservation ---
    sock_ac = os.path.join(td, "mpv_auto_crop.sock")
    p_ac = subprocess.Popen(
        [mpv_bin, f"--config-dir={lua6_cfg}", "--vo=null", "--ao=null", "--keep-open=yes",
         "--script-opts=auto_crop-detect_seconds=0.6,auto_crop-auto_detect=no",
         f"--input-ipc-server={sock_ac}", media["letterbox_mkv"]],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc = IpcClient(sock_ac)
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "auto-crop idle")
        ipc.wait_prop("video-params/w", lambda v: v == 320, "letterbox video params ready")

        # Paused guard: must NOT start scan while paused
        ipc.cmd("set_property", "pause", True)
        ipc.wait_prop("pause", lambda v: v is True, "paused for auto-crop guard")
        ipc.cmd("keypress", "Alt+c")
        time.sleep(0.35)
        assert ipc.get_prop("user-data/mpvhub-auto-crop-state") == "idle", "auto-crop scanned while paused!"
        assert ipc.get_prop("video-crop") in ("", None), f"auto-crop modified crop while paused: {ipc.get_prop('video-crop')!r}"

        # Unpause -> 21:9 letterbox crop detects 320x120+0+30 and cleans up @mpvhub_auto_crop_detect
        ipc.cmd("set_property", "pause", False)
        ipc.wait_prop("pause", lambda v: v is False, "unpaused for auto-crop scan")
        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "cropped", "auto-crop applied 21:9 crop", timeout=6.0)
        assert ipc.get_prop("user-data/mpvhub-auto-crop-geometry") == "320x120+0+30", f"Unexpected crop geom: {ipc.get_prop('user-data/mpvhub-auto-crop-geometry')!r}"
        assert ipc.get_prop("video-crop") == "320x120+0+30", f"Unexpected mpv video-crop: {ipc.get_prop('video-crop')!r}"
        vf_list = ipc.get_prop("vf") or []
        assert not any(isinstance(f, dict) and f.get("label") == "mpvhub_auto_crop_detect" for f in vf_list), f"cropdetect filter leaked in vf: {vf_list}"

        # Press Alt+c again -> lossless restore
        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "auto-crop restored")
        assert ipc.get_prop("video-crop") in ("", None)

        # User crop preservation across start-file (never wipe pre-existing user video-crop!)
        ipc.cmd("set_property", "video-crop", "200x100+10+10")
        ipc.wait_prop("video-crop", lambda v: v == "200x100+10+10", "user custom crop set")
        ipc.cmd("loadfile", media["base_clip"], "replace")
        ipc.wait_prop("path", lambda v: isinstance(v, str) and "base_6s.mkv" in v, "switched file with user crop")
        time.sleep(0.25)
        assert ipc.get_prop("video-crop") == "200x100+10+10", f"auto-crop wiped user video-crop on start-file: {ipc.get_prop('video-crop')!r}"

        # When auto-crop crops over a user's existing video-crop, toggling restores the user's prior crop!
        ipc.cmd("loadfile", media["letterbox_mkv"], "replace")
        ipc.wait_prop("path", lambda v: isinstance(v, str) and "letterbox_15s_av.mkv" in v, "reloaded letterbox")
        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "cropped", "cropped over user crop", timeout=6.0)
        assert ipc.get_prop("video-crop") == "320x120+0+30"
        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "restored user prior crop")
        assert ipc.get_prop("video-crop") == "200x100+10+10", f"Failed to restore user prior crop: {ipc.get_prop('video-crop')!r}"

        ipc.cmd("quit")
        ipc.close()
        p_ac.wait(timeout=6)
        p_ac = None
        print("  PASS [6b] auto-crop (21:9 letterbox crop + paused guard + user video-crop preservation)")
    finally:
        stop_proc(p_ac)

    # --- 6c) night-audio: night/voice @mpvhub_night_audio filter attach/remove + user af preservation ---
    sock_na = os.path.join(td, "mpv_night_audio.sock")
    p_na = subprocess.Popen(
        [mpv_bin, f"--config-dir={lua6_cfg}", "--vo=null", "--ao=null", "--keep-open=yes",
         "--af=@user_vol:lavfi=[volume=1.0]",
         f"--input-ipc-server={sock_na}", media["letterbox_mkv"]],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc = IpcClient(sock_na)
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "off", "night-audio initial off")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == ""

        def af_labels():
            af = ipc.get_prop("af") or []
            return {f.get("label"): f for f in af if isinstance(f, dict) and f.get("label")}

        assert "user_vol" in af_labels() and "mpvhub_night_audio" not in af_labels()

        # Cycle off -> night
        ipc.cmd("keypress", "Alt+a")
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "night", "night-audio mode=night")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == "@mpvhub_night_audio"
        lbls = af_labels()
        assert "mpvhub_night_audio" in lbls and "user_vol" in lbls, f"night mode af mismatch: {lbls}"
        assert "acompressor" in str(lbls["mpvhub_night_audio"]), f"Expected acompressor in night filter: {lbls}"

        # Cycle night -> voice
        ipc.cmd("keypress", "Alt+a")
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "voice", "night-audio mode=voice")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == "@mpvhub_night_audio"
        lbls = af_labels()
        assert "mpvhub_night_audio" in lbls and "user_vol" in lbls, f"voice mode af mismatch: {lbls}"
        assert "equalizer" in str(lbls["mpvhub_night_audio"]), f"Expected equalizer in voice filter: {lbls}"

        # Disable via Alt+Shift+a -> off, removes @mpvhub_night_audio while preserving @user_vol
        ipc.cmd("keypress", "Alt+Shift+a")
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "off", "night-audio disabled")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == ""
        lbls = af_labels()
        assert "mpvhub_night_audio" not in lbls and "user_vol" in lbls, f"off mode leaked filter or clobbered user_vol: {lbls}"

        ipc.cmd("quit")
        ipc.close()
        p_na.wait(timeout=6)
        p_na = None
        print("  PASS [6c] night-audio (night/voice @mpvhub_night_audio attach/remove + user af preserved)")
    finally:
        stop_proc(p_na)

    # --- 6d) hold-speed: hold boost + focused=false release + window-minimized release ---
    # Headless --vo=null reports `focused` as unavailable, so wrap mp.observe_property inside a thin
    # Lua harness that loads the installed hold_speed.lua and exposes `test-simulate-unfocus` to invoke
    # hold_speed.lua's real `focused` observer callback with `false` on live mpv.
    installed_hs = os.path.join(lua6_cfg, "scripts", "hold_speed.lua")
    assert os.path.isfile(installed_hs), f"Missing installed hold_speed.lua at {installed_hs}"
    # Must be named `hold_speed.lua` so mpv registers `script-binding hold_speed/hold` identically!
    hs_wrap_dir = os.path.join(td, "hs_wrap")
    os.makedirs(hs_wrap_dir, exist_ok=True)
    hs_harness = os.path.join(hs_wrap_dir, "hold_speed.lua")
    with open(hs_harness, "w", encoding="utf-8") as fh:
        fh.write(
            "local mp = require 'mp'\n"
            "local focused_cbs = {}\n"
            "local orig_obs = mp.observe_property\n"
            "mp.observe_property = function(name, typ, cb)\n"
            "  if name == 'focused' then table.insert(focused_cbs, cb) end\n"
            "  return orig_obs(name, typ, cb)\n"
            "end\n"
            f"dofile({json.dumps(installed_hs)})\n"
            "mp.set_property('user-data/test-hs-focused-observers', tostring(#focused_cbs))\n"
            "mp.register_script_message('test-simulate-unfocus', function()\n"
            "  for _, cb in ipairs(focused_cbs) do cb('focused', false) end\n"
            "end)\n"
        )
    sock_hs = os.path.join(td, "mpv_hold_speed.sock")
    p_hs = subprocess.Popen(
        [mpv_bin, "--no-config", f"--input-conf={os.path.join(lua6_cfg, 'input.conf')}",
         "--vo=null", "--ao=null", "--keep-open=yes",
         f"--script={hs_harness}", "--script-opts=hold_speed-hold_threshold_ms=100",
         f"--input-ipc-server={sock_hs}", media["letterbox_mkv"]],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc = IpcClient(sock_hs)
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed ready")
        obs_cnt = int(ipc.get_prop("user-data/test-hs-focused-observers") or "0")
        assert obs_cnt >= 1, f"hold_speed.lua did not register a 'focused' property observer! count={obs_cnt}"

        # Hold boost via keydown -> keyup restore
        ipc.cmd("keydown", "Alt+RIGHT")
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "yes", "hold-speed boost active")
        ipc.wait_prop("speed", lambda v: v is not None and abs(float(v) - 2.0) < 0.05, "hold-speed speed=2.0")
        ipc.cmd("keyup", "Alt+RIGHT")
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed released on keyup")
        ipc.wait_prop("speed", lambda v: v is not None and abs(float(v) - 1.0) < 0.05, "hold-speed speed restored to 1.0")

        # Hold boost -> focused=false releases latched boost cleanly
        ipc.cmd("keydown", "Alt+RIGHT")
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "yes", "hold-speed re-activated for unfocus test")
        ipc.cmd("script-message", "test-simulate-unfocus")
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed released on focused=false")
        ipc.wait_prop("speed", lambda v: v is not None and abs(float(v) - 1.0) < 0.05, "speed restored after focused=false")
        ipc.cmd("keyup", "Alt+RIGHT")

        # Hold boost -> window-minimized=true also releases boost
        ipc.cmd("keydown", "Alt+RIGHT")
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "yes", "hold-speed re-activated for minimize test")
        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed released on minimize")
        ipc.wait_prop("speed", lambda v: v is not None and abs(float(v) - 1.0) < 0.05, "speed restored after minimize")
        ipc.cmd("keyup", "Alt+RIGHT")

        ipc.cmd("quit")
        ipc.close()
        p_hs.wait(timeout=6)
        p_hs = None
        print("  PASS [6d] hold-speed (hold boost + keyup + focused=false & window-minimized release)")
    finally:
        stop_proc(p_hs)

    # --- 6e) sleep-timer: EOF fade_seconds=0 keep-open restore + Alt+x cancel ---
    sock_st = os.path.join(td, "mpv_sleep_timer.sock")
    p_st = subprocess.Popen(
        [mpv_bin, f"--config-dir={lua6_cfg}", "--vo=null", "--ao=null", "--keep-open=no", "--idle=yes",
         "--script-opts=sleep_timer-fade_seconds=0,sleep_timer-finish_action=pause",
         f"--input-ipc-server={sock_st}", media["letterbox_mkv"]],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc = IpcClient(sock_st)
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "off", "sleep-timer ready")

        # Alt+t starts countdown, Alt+x cancels cleanly
        ipc.cmd("keypress", "Alt+t")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "countdown", "sleep-timer countdown armed")
        ipc.cmd("keypress", "Alt+x")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "off", "sleep-timer cancelled via Alt+x")

        # EOF mode with fade_seconds=0 MUST restore file-local-options/keep-open back to original 'no'
        ipc.cmd("loadfile", media["short_av_mkv"], "replace")
        ipc.wait_prop("path", lambda v: isinstance(v, str) and "short_2s_av.mkv" in v, "loaded short_2s_av.mkv")
        assert ipc.get_prop("keep-open") in (False, "no"), f"Expected initial keep-open=no, got {ipc.get_prop('keep-open')!r}"
        ipc.cmd("keypress", "Alt+Shift+t")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "eof", "sleep-timer eof armed")
        ipc.wait_prop("keep-open", lambda v: v == "always", "sleep-timer set keep-open=always for eof")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "off", "sleep-timer finished at EOF", timeout=8.0)
        assert ipc.get_prop("pause") is True, "sleep-timer did not pause at EOF!"
        assert ipc.get_prop("keep-open") in (False, "no"), f"sleep-timer leaked keep-open=always with fade_seconds=0: {ipc.get_prop('keep-open')!r}"

        # File switch while eof armed + Alt+x cancel ALSO restores keep-open cleanly
        ipc.cmd("set_property", "pause", False)
        ipc.cmd("loadfile", media["letterbox_mkv"], "replace")
        ipc.wait_prop("path", lambda v: isinstance(v, str) and "letterbox_15s_av.mkv" in v, "loaded letterbox for eof switch")
        ipc.cmd("keypress", "Alt+Shift+t")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "eof", "re-armed eof")
        ipc.cmd("loadfile", media["base_clip"], "replace")
        ipc.wait_prop("path", lambda v: isinstance(v, str) and "base_6s.mkv" in v, "switched file while eof armed")
        ipc.cmd("keypress", "Alt+x")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "off", "cancelled eof after file switch")
        assert ipc.get_prop("keep-open") in (False, "no"), f"sleep-timer leaked keep-open after file switch + cancel: {ipc.get_prop('keep-open')!r}"

        ipc.cmd("quit")
        ipc.close()
        p_st.wait(timeout=6)
        p_st = None
        print("  PASS [6e] sleep-timer (Alt+x cancel + EOF fade_seconds=0 keep-open restore)")
    finally:
        stop_proc(p_st)

    # --- 6f) stream-reload: local HTTP Range fault-injection multi-retry resume + max_retries stop ---
    with open(media["stream_mp4"], "rb") as fh:
        stream_bytes = fh.read()
    sr_state = {"resume_reqs": 0, "fail_reqs": 0, "lock": threading.Lock()}
    sr_srv = ThreadingQuietHTTPServer(("127.0.0.1", 0), make_fault_range_handler(stream_bytes, sr_state))
    sr_port = sr_srv.server_address[1]
    threading.Thread(target=sr_srv.serve_forever, daemon=True).start()
    sock_sr = os.path.join(td, "mpv_stream_reload.sock")
    p_sr = None
    try:
        p_sr = subprocess.Popen(
            [mpv_bin, f"--config-dir={lua6_cfg}", "--vo=null", "--ao=null", "--idle=yes", "--keep-open=yes",
             "--demuxer-max-bytes=128KiB", "--demuxer-readahead-secs=1",
             "--script-opts=stream_reload-retry_delay_sec=1,stream_reload-max_retries=2",
             f"--input-ipc-server={sock_sr}",
             f"http://127.0.0.1:{sr_port}/resume.mp4"],
            env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        ipc = IpcClient(sock_sr)
        ipc.wait_prop("user-data/mpvhub-stream-reload-enabled", lambda v: v == "yes", "stream-reload enabled")

        saw_r1 = False
        saw_r2 = False
        resumed_pos = None
        deadline = time.time() + 25.0
        while time.time() < deadline:
            r = ipc.get_prop("user-data/mpvhub-stream-reload-retries")
            st = ipc.get_prop("user-data/mpvhub-stream-reload-status")
            pos = ipc.get_prop("time-pos")
            if r == "1":
                saw_r1 = True
            if r == "2":
                saw_r2 = True
            if saw_r2 and st == "idle" and pos is not None:
                fpos = float(pos)
                if resumed_pos is None and fpos >= 2.5:
                    resumed_pos = fpos
                if r == "0" and resumed_pos is not None and fpos >= resumed_pos + 2.0:
                    break
            time.sleep(0.2)
        else:
            raise AssertionError(
                f"stream-reload multi-retry resume timed out: saw_r1={saw_r1}, saw_r2={saw_r2}, "
                f"resumed_pos={resumed_pos}, retries={ipc.get_prop('user-data/mpvhub-stream-reload-retries')}, "
                f"status={ipc.get_prop('user-data/mpvhub-stream-reload-status')}, pos={ipc.get_prop('time-pos')}, "
                f"reqs={sr_state['resume_reqs']}"
            )
        assert saw_r1 and saw_r2 and resumed_pos >= 2.5, (
            f"Expected multi-retry resume >= 2.5s after retry #1 503 failure: saw_r1={saw_r1}, saw_r2={saw_r2}, resumed_pos={resumed_pos}"
        )

        # Phase B: persistent 503 hits max_retries=2 -> status=exhausted and STOPS retrying
        ipc.cmd("loadfile", f"http://127.0.0.1:{sr_port}/always-fail.mp4", "replace")
        ipc.wait_prop("user-data/mpvhub-stream-reload-status", lambda v: v == "exhausted", "stream-reload exhausted", timeout=12.0)
        assert ipc.get_prop("user-data/mpvhub-stream-reload-retries") == "2"
        reqs_at_exhausted = sr_state["fail_reqs"]
        time.sleep(2.0)
        assert sr_state["fail_reqs"] == reqs_at_exhausted, (
            f"stream-reload kept retrying after exhausted! {reqs_at_exhausted} -> {sr_state['fail_reqs']}"
        )

        ipc.cmd("quit")
        ipc.close()
        p_sr.wait(timeout=6)
        p_sr = None
        print(f"  PASS [6f] stream-reload (multi-retry resume @{resumed_pos:.1f}s across 503 + max_retries=2 exhausted stop)")
    finally:
        stop_proc(p_sr)
        sr_srv.shutdown()


def main():
    mpv_bin = shutil.which("mpv")
    assert mpv_bin, "mpv binary not found in PATH"
    assert shutil.which("ffmpeg"), "ffmpeg binary not found in PATH"
    mpv_ver = subprocess.check_output([mpv_bin, "--version"], text=True).splitlines()[0]
    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    schema_doc = read_json(os.path.join(root, "docs", "schemas", "ext-v1.schema.json"))
    goos = host_goos()
    goarch = host_goarch()

    print(f"=== mpvhub Full First-Party Real-mpv E2E Suite ({mpv_ver}, {goos}/{goarch}) ===")

    mock_srv = QuietHTTPServer(("127.0.0.1", 0), MockAnimeHandler)
    mock_port = mock_srv.server_address[1]
    threading.Thread(target=mock_srv.serve_forever, daemon=True).start()

    try:
        with tempfile.TemporaryDirectory() as td:
            # 0) Resolve or build binaries
            print("[0/6] Preparing mpvhub (embed_webui), mpvhub-regtool, mpvhub-bookmarks, uvu-anime...")
            env_hub = os.environ.get("MPVHUB_BIN", "").strip()
            if env_hub and os.path.isfile(env_hub):
                mpvhub_bin = env_hub
            else:
                mpvhub_bin = os.path.join(td, "mpvhub")
                build_tags = ["-tags", "embed_webui"] if os.path.isfile(os.path.join(root, "webui", "dist", "index.html")) else []
                subprocess.run(["go", "build", *build_tags, "-o", mpvhub_bin, "./cmd/mpvhub"], cwd=root, check=True)

            env_reg = os.environ.get("MPVHUB_REGTOOL_BIN", "").strip()
            if env_reg and os.path.isfile(env_reg):
                regtool_bin = env_reg
            else:
                regtool_bin = os.path.join(td, "mpvhub-regtool")
                subprocess.run(["go", "build", "-o", regtool_bin, "./cmd/mpvhub-regtool"], cwd=root, check=True)

            env_bm = os.environ.get("MPVHUB_BOOKMARKS_BIN", "").strip()
            if env_bm and os.path.isfile(env_bm):
                bookmarks_bin = env_bm
            else:
                bookmarks_bin = os.path.join(td, "mpvhub-bookmarks")
                subprocess.run(["go", "build", "-o", bookmarks_bin, "./plugins/bookmarks/cmd/mpvhub-bookmarks"], cwd=root, check=True)

            env_uvu = os.environ.get("UVU_ANIME_BIN", "").strip()
            if env_uvu and os.path.isfile(env_uvu):
                uvu_bin = env_uvu
            else:
                uvu_bin = os.path.join(td, "uvu-anime")
                subprocess.run(["go", "build", "-o", uvu_bin, "./plugins/uvu-anime/cmd/uvu-anime"], cwd=root, check=True)

            media = synthesize_media(td)
            base_clip = media["base_clip"]
            sub_mkv = media["sub_mkv"]
            chap_mkv = media["chap_mkv"]
            media_root = media["media_root"]

            # 1) Lint, pack deterministically, and install ALL 5 showcase plugins via `mpvhub install --local`
            print("[1/6] Linting, packing, and installing all 5 showcase plugins via mpvhub-regtool & mpvhub install --local...")
            pkgs_out = os.path.join(td, "pkgs")
            os.makedirs(pkgs_out, exist_ok=True)
            cfg_dir = os.path.join(td, "mpv_cfg")
            rt_dir = os.path.join(td, "rt")
            cache_dir = os.path.join(td, "cache")
            os.makedirs(os.path.join(cfg_dir, "script-opts"), exist_ok=True)
            os.makedirs(rt_dir, mode=0o700, exist_ok=True)
            os.makedirs(cache_dir, exist_ok=True)

            # Pre-seed user's existing script-opts/sub_pause.conf to prove Preexisting preservation!
            preexist_conf = "# My custom pre-existing config\nauto-pause=yes\nmin-duration=0.10\n"
            with open(os.path.join(cfg_dir, "script-opts", "sub_pause.conf"), "w", encoding="utf-8") as fh:
                fh.write(preexist_conf)
            with open(os.path.join(cfg_dir, "mpv.conf"), "w", encoding="utf-8") as fh:
                fh.write("# User mpv.conf\nkeep-open=yes\n")
            with open(os.path.join(cfg_dir, "input.conf"), "w", encoding="utf-8") as fh:
                fh.write("#menu: Keep User Comment\nSPACE cycle pause\n")

            # Also install a synthetic luma-upscale shader FIRST to prove 5-stage ordering vs sharpen-lite!
            stub_src = os.path.join(td, "stub_upscale_src")
            os.makedirs(os.path.join(stub_src, "shaders"), exist_ok=True)
            with open(os.path.join(stub_src, "shaders", "stub_upscale.glsl"), "w", encoding="utf-8") as fh:
                fh.write("//!HOOK LUMA\n//!BIND HOOKED\nvec4 hook() { return HOOKED_tex(HOOKED_pos); }\n")
            stub_tgz = os.path.join(pkgs_out, "stub-upscale.tar.gz")
            subprocess.run([regtool_bin, "pack", "--src", stub_src, "--out", stub_tgz], check=True, stdout=subprocess.PIPE)
            stub_manifest = os.path.join(pkgs_out, "stub-upscale.manifest.json")
            with open(stub_manifest, "w", encoding="utf-8") as fh:
                json.dump({
                    "schemaVersion": 1, "id": "demo/stub-upscale",
                    "name": "Stub Luma Upscale", "summary": "Test luma-upscale stage ordering",
                    "category": "shader", "version": "1.0.0",
                    "shaders": [{"path": "~~/shaders/stub_upscale.glsl", "stage": "luma-upscale", "order": 10}],
                    "artifacts": [],
                }, fh)
            subprocess.run([mpvhub_bin, "install", "--local", f"--mpv-config-dir={cfg_dir}", f"--mpv-bin={mpv_bin}", stub_manifest, stub_tgz], check=True, stdout=subprocess.PIPE)

            # Pack & lint 4 pure-source plugins directly from plugins/<slug>/ (NO --exclude=manifest.yaml needed!)
            for slug in ("sub-pause", "chapter-skip", "sharpen-lite", "file-remote"):
                pdir = os.path.join(root, "plugins", slug)
                mpath = os.path.join(pdir, "manifest.yaml")
                subprocess.run([regtool_bin, "lint", "--draft", mpath], check=True, stdout=subprocess.PIPE)
                subprocess.run([regtool_bin, "lint", "--draft", pdir], check=True, stdout=subprocess.PIPE)
                tgz = os.path.join(pkgs_out, f"{slug}.tar.gz")
                p1 = json.loads(subprocess.check_output(
                    [regtool_bin, "pack", "--src", pdir, "--out", tgz], text=True,
                ))
                if slug == "sub-pause":
                    tgz_dup = os.path.join(pkgs_out, f"{slug}-dup.tar.gz")
                    p2 = json.loads(subprocess.check_output(
                        [regtool_bin, "pack", "--src", pdir, "--out", tgz_dup], text=True,
                    ))
                    assert p1["sha256"] == p2["sha256"], "Deterministic pack SHA-256 mismatch!"
                subprocess.run(
                    [mpvhub_bin, "install", "--local", f"--mpv-config-dir={cfg_dir}", f"--mpv-bin={mpv_bin}", mpath, tgz],
                    check=True, stdout=subprocess.PIPE,
                )

            # Stage & pack mpvhub/bookmarks WITH compiled native binary using dynamic host OS/Arch!
            bm_src_orig = os.path.join(root, "plugins", "bookmarks")
            subprocess.run([regtool_bin, "lint", "--draft", os.path.join(bm_src_orig, "manifest.yaml")], check=True, stdout=subprocess.PIPE)
            subprocess.run([regtool_bin, "lint", "--draft", bm_src_orig], check=True, stdout=subprocess.PIPE)
            bm_stage = os.path.join(td, "bm_stage")
            shutil.copytree(os.path.join(bm_src_orig, "scripts"), os.path.join(bm_stage, "scripts"))
            shutil.copy2(os.path.join(bm_src_orig, "LICENSE"), os.path.join(bm_stage, "LICENSE"))
            shutil.copy2(os.path.join(bm_src_orig, "README.md"), os.path.join(bm_stage, "README.md"))
            shutil.copy2(bookmarks_bin, os.path.join(bm_stage, "scripts", "mpvhub_bookmarks", "mpvhub-bookmarks"))
            os.chmod(os.path.join(bm_stage, "scripts", "mpvhub_bookmarks", "mpvhub-bookmarks"), 0o755)
            bm_tgz = os.path.join(pkgs_out, "bookmarks.tar.gz")
            bm_pack_raw = subprocess.check_output(
                [regtool_bin, "pack", "--src", bm_stage, "--out", bm_tgz, "--os", goos, "--arch", goarch], text=True,
            )
            bm_pack = json.loads(bm_pack_raw)
            assert "scripts/mpvhub_bookmarks/mpvhub-bookmarks" in bm_pack["artifact"].get("executables", []), f"pack did not detect executable: {bm_pack}"
            assert "native-binary" in bm_pack["riskReport"]["capabilities"], f"pack did not detect native-binary: {bm_pack}"
            bm_pack_meta = os.path.join(pkgs_out, "bookmarks.pack.json")
            with open(bm_pack_meta, "w", encoding="utf-8") as fh:
                fh.write(bm_pack_raw)
            subprocess.run(
                [mpvhub_bin, "install", "--local", f"--mpv-config-dir={cfg_dir}", f"--mpv-bin={mpv_bin}",
                 f"--artifact-meta={bm_pack_meta}", os.path.join(bm_src_orig, "manifest.yaml"), bm_tgz],
                check=True, stdout=subprocess.PIPE,
            )

            # Verify installation invariants
            assert read_text(os.path.join(cfg_dir, "script-opts", "sub_pause.conf")) == preexist_conf, "Preexisting sub_pause.conf was overwritten!"
            assert os.path.isfile(os.path.join(cfg_dir, ".mpvhub", "templates", "mpvhub__sub-pause", "script-opts", "sub_pause.conf")), "Template was not archived!"
            for slug in ("sub-pause", "chapter-skip", "sharpen-lite", "file-remote", "bookmarks"):
                doc_dir = os.path.join(cfg_dir, ".mpvhub", "docs", f"mpvhub__{slug}")
                assert os.path.isfile(os.path.join(doc_dir, "LICENSE")) and os.path.isfile(os.path.join(doc_dir, "README.md")), f"Docs not archived for {slug}"
            assert not os.path.exists(os.path.join(cfg_dir, "README.md")), "Top-level README leaked into mpv config dir!"
            managed = read_text(os.path.join(cfg_dir, ".mpvhub", "managed.mpv.conf"))
            pos_up = managed.find("stub_upscale.glsl")
            pos_sh = managed.find("mpvhub_sharpen_lite.glsl")
            assert pos_up != -1 and pos_sh != -1 and pos_up < pos_sh, f"5-stage shader ordering failed!\n{managed}"
            inp_txt = read_text(os.path.join(cfg_dir, "input.conf"))
            assert "Alt+k script-message mpvhub-chapter-skip-toggle" in inp_txt and "Alt+Shift+k script-message mpvhub-chapter-skip-now" in inp_txt
            assert "Alt+n script-message mpvhub-sub-pause-toggle" in inp_txt
            assert "Alt+b script-message mpvhub-bookmarks-add #! Bookmarks > Add Bookmark" in inp_txt, f"uosc #! passthrough failed!\n{inp_txt}"
            installed_bm_bin = os.path.join(cfg_dir, "scripts", "mpvhub_bookmarks", "mpvhub-bookmarks")
            assert os.path.isfile(installed_bm_bin) and (os.stat(installed_bm_bin).st_mode & stat.S_IXUSR), "Installed mpvhub-bookmarks binary missing or not executable!"
            cli_list = json.loads(subprocess.check_output([mpvhub_bin, "list", f"--mpv-config-dir={cfg_dir}", "--json"], text=True))
            assert len(cli_list["packages"]) == 6, f"Expected 6 installed packages, got {list(cli_list['packages'].keys())}"
            print("  PASS [1/6] All 5 showcase plugins linted, packed, and locally installed (Preexisting, docs archive, 5-stage shader order, 0755 executable)")

            # 2) Offline / --local Studio Admin L1 (MuJS) + L2 (full schema + 0600 secret) verification
            print("[2/6] Verifying Studio Admin L1 MuJS scan & L2 offline 0600 secret handling...")
            env = os.environ.copy()
            env["MPVHUB_RUNTIME_DIR"] = rt_dir
            env["MPVHUB_BIN"] = mpvhub_bin
            env["UVU_ANIME_BIN"] = uvu_bin
            env["UVU_CACHE_DIR"] = cache_dir
            env["UVU_DANDANPLAY_BASE_URL"] = f"http://127.0.0.1:{mock_port}"
            env["UVU_BANGUMI_BASE_URL"] = f"http://127.0.0.1:{mock_port}"
            env["UVU_BANGUMI_NEXT_URL"] = f"http://127.0.0.1:{mock_port}/p1"
            env["MPVHUB_BOOKMARKS_SYNC_TOKEN"] = "ENV_ONLY_BOOKMARK_SECRET_42"

            p_studio = subprocess.Popen(
                [mpvhub_bin, "studio", "--no-browser", "--no-idle-exit",
                 f"--mpv-config-dir={cfg_dir}", f"--runtime-dir={rt_dir}"],
                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
            )
            p_mpv1 = None
            p_mpv2 = None
            try:
                line = p_studio.stdout.readline().strip()
                m = re.search(r"http://(127\.0\.0\.1:\d+)/#token=([0-9a-fA-F]+)", line)
                assert m, f"Unexpected studio startup line: {line!r}"
                admin_host, btok = m.group(1), m.group(2)

                st, raw, cks = http_req(admin_host, "POST", "/api/auth/exchange", {"token": btok})
                assert st == 200 and cks
                admin_ck = cks[0].split(";", 1)[0]
                admin_csrf = json.loads(raw)["csrfToken"]
                admin_h = {"Cookie": admin_ck, "X-CSRF-Token": admin_csrf}

                # 2.0) Verify Studio /api/admin/init installs embedded mpvhub.lua + script-opts/mpvhub.conf & /status reports upToDate!
                st, raw, _ = http_req(admin_host, "POST", "/api/admin/init", {"bindKey": "Ctrl+,"}, headers=admin_h)
                assert st == 200 and json.loads(raw)["bridge"]["installed"] is True and json.loads(raw)["bridge"]["upToDate"] is True, f"init bridge failed: {st} {raw}"
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/status", headers={"Cookie": admin_ck})
                assert st == 200 and json.loads(raw)["bridge"]["upToDate"] is True

                # 2.0b) Verify 2KB share code export via Studio API (secret-free & < 2KB) and CLI decode!
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/store/share/export?name=E2ERig", headers={"Cookie": admin_ck})
                assert st == 200, f"share export failed: {st} {raw}"
                sh_resp = json.loads(raw)
                assert sh_resp["code"].startswith("mpvhub1:") and sh_resp["byteLen"] < 2048 and "mpvhub/bookmarks" in sh_resp["bundle"]["packages"], f"unexpected share export: {sh_resp}"
                dec_cli = json.loads(subprocess.check_output([mpvhub_bin, "share", "decode", sh_resp["code"]], text=True))
                assert dec_cli["name"] == "E2ERig" and "mpvhub/sub-pause" in dec_cli["packages"]

                # 2a) L1 MuJS auto-discovered fields (zero optionsSchema)
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/sub-pause", headers={"Cookie": admin_ck})
                assert st == 200, f"L1 sub-pause GET failed: {st} {raw}"
                sp_form = json.loads(raw)
                sp_fields = {f["key"]: f for f in sp_form["fields"]}
                assert sp_fields["auto-pause"]["type"] == "bool" and sp_fields["auto-pause"]["value"] == "yes", f"Unexpected auto-pause: {sp_fields.get('auto-pause')}"
                assert sp_fields["min-duration"]["type"] == "number" and sp_fields["osd-color"]["type"] == "color", f"Unexpected L1 JS fields: {sp_fields}"

                # 2b) L2 chapter-skip full schema + offline write-only 0600 secret lifecycle
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers={"Cookie": admin_ck})
                assert st == 200, f"L2 chapter-skip GET failed: {st} {raw}"
                cs_form = json.loads(raw)
                cs_types = {f["key"]: f["type"] for f in cs_form["fields"]}
                assert "categories" not in cs_types, f"Dead field categories still present: {cs_types}"
                assert cs_types["enabled"] == "bool" and cs_types["skip_mode"] == "select" and cs_types["max_duration_sec"] == "range"
                assert cs_types["osd_color"] == "color" and cs_types["sync_api_token"] == "secret", f"L2 schema types missing: {cs_types}"

                # Write secret -> 0600 mode
                st, raw, _ = http_req(admin_host, "POST", "/api/admin/store/script-opts", {
                    "packageId": "mpvhub/chapter-skip", "scriptOptsName": "chapter_skip",
                    "updates": {"sync_api_token": "TOP_SECRET_CHAPTER_9876", "osd_color": "#FFB74D"},
                    "expectedRevision": cs_form["fileRevision"],
                }, headers=admin_h)
                assert st == 200, f"L2 secret save failed: {st} {raw}"
                cs_conf_path = os.path.join(cfg_dir, "script-opts", "chapter_skip.conf")
                assert (os.stat(cs_conf_path).st_mode & 0o777) == 0o600, f"Expected 0600 on chapter_skip.conf, got {oct(os.stat(cs_conf_path).st_mode)}"

                # GET must redact plaintext & populate field.secretState
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers={"Cookie": admin_ck})
                assert st == 200 and b"TOP_SECRET_CHAPTER_9876" not in raw, "L2 GET leaked plaintext secret!"
                cs_form2 = json.loads(raw)
                sec_field = next(f for f in cs_form2["fields"] if f["key"] == "sync_api_token")
                sec_st = sec_field.get("secretState") or {}
                assert sec_field["value"] == "" and sec_st.get("configured") is True and sec_st.get("source") == "file" and "9876" in sec_st.get("maskedHint", ""), f"Bad L2 secretState: {sec_field}"

                # Empty update preserves secret; stale CAS 409 redacts secrets
                st, raw, _ = http_req(admin_host, "POST", "/api/admin/store/script-opts", {
                    "packageId": "mpvhub/chapter-skip", "scriptOptsName": "chapter_skip",
                    "updates": {"osd_color": "#4CAF50", "sync_api_token": ""},
                    "expectedRevision": cs_form2["fileRevision"],
                }, headers=admin_h)
                assert st == 200 and "TOP_SECRET_CHAPTER_9876" in read_text(cs_conf_path), "Empty update clobbered secret!"
                stale_rev = dict(cs_form2["fileRevision"])
                stale_rev["sha256"] = "0" * 64
                st, raw, _ = http_req(admin_host, "POST", "/api/admin/store/script-opts", {
                    "packageId": "mpvhub/chapter-skip", "scriptOptsName": "chapter_skip",
                    "updates": {"osd_color": "#000000"},
                    "expectedRevision": stale_rev,
                }, headers=admin_h)
                assert st == 409 and b"TOP_SECRET_CHAPTER_9876" not in raw and json.loads(raw).get("secretsRedacted") is True, f"409 failed secret redaction: {st} {raw}"

                # Clear secret explicitly
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers={"Cookie": admin_ck})
                rev3 = json.loads(raw)["fileRevision"]
                st, raw, _ = http_req(admin_host, "POST", "/api/admin/store/script-opts", {
                    "packageId": "mpvhub/chapter-skip", "scriptOptsName": "chapter_skip",
                    "updates": {}, "clearSecrets": ["sync_api_token"], "expectedRevision": rev3,
                }, headers=admin_h)
                assert st == 200
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers={"Cookie": admin_ck})
                sec_field3 = next(f for f in json.loads(raw)["fields"] if f["key"] == "sync_api_token")
                assert (sec_field3.get("secretState") or {}).get("configured") is False
                print("  PASS [2/6] L1 MuJS form scan & L2 offline 0600 write-only secret (mask/preserve/409-redact/clear)")

                # 3) Real vanilla mpv execution of L1 sub-pause + L2 chapter-skip + GLSL sharpen-lite
                print("[3/6] Running real vanilla mpv for L1 sub-pause, L2 chapter-skip, and GLSL sharpen-lite...")
                # Write configured media_root + user comment into file-remote conf BEFORE booting mpv
                fr_conf_path = os.path.join(cfg_dir, "script-opts", "mpvhub_file_remote.conf")
                with open(fr_conf_path, "w", encoding="utf-8") as fh:
                    fh.write(
                        "# User comment preserved across ext-v1 saves\n"
                        f"root_dir={media_root}\n"
                        "media_exts=mkv,mp4,webm,flac\n"
                        "show_hidden=no\n"
                        "sort_by=name\n"
                        "loop_file=no\n"
                        "speed=1.00\n"
                    )

                sock1 = os.path.join(td, "mpv_l1l2.sock")
                p_mpv1 = subprocess.Popen(
                    [mpv_bin, f"--config-dir={cfg_dir}", "--vo=null", "--ao=null",
                     "--keep-open=yes", f"--input-ipc-server={sock1}", sub_mkv],
                    env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                )
                ipc1 = IpcClient(sock1)
                # Verify L1 MuJS sub-pause loaded user's Preexisting auto-pause=yes and auto-paused on subtitle end!
                ipc1.wait_prop("user-data/mpvhub-sub-pause-enabled", lambda v: v == "yes", "sub-pause enabled")
                ipc1.wait_prop("pause", lambda v: v is True, "sub-pause automatic pause at subtitle end", timeout=6.0)
                trig = ipc1.get_prop("user-data/mpvhub-sub-pause-last-trigger")
                assert trig == "Hello mpvhub sub-pause", f"Unexpected sub-pause trigger text: {trig!r}"
                ipc1.cmd("keypress", "Alt+n")
                ipc1.wait_prop("user-data/mpvhub-sub-pause-enabled", lambda v: v == "no", "sub-pause toggle off via managed Alt+n")

                # Verify 5-stage GLSL shader order loaded into real mpv!
                shaders = ipc1.get_prop("glsl-shaders") or []
                sh_str = " ".join(shaders) if isinstance(shaders, list) else str(shaders)
                assert sh_str.find("stub_upscale.glsl") != -1 and sh_str.find("mpvhub_sharpen_lite.glsl") != -1 and sh_str.find("stub_upscale.glsl") < sh_str.find("mpvhub_sharpen_lite.glsl"), f"Real mpv shader order mismatch: {shaders!r}"

                # Switch to chaptered MKV -> verify L2 chapter-skip automatically skips "Opening" (0..2s) -> >= 1.8s!
                ipc1.cmd("loadfile", chap_mkv, "replace")
                ipc1.cmd("set_property", "pause", False)
                ipc1.wait_prop("user-data/mpvhub-chapter-skip-last", lambda v: v == "Opening", "chapter-skip auto-skip Opening", timeout=6.0)
                pos_after_skip = float(ipc1.get_prop("time-pos") or 0.0)
                assert pos_after_skip >= 1.8, f"Expected time-pos >= 1.8 after skipping 2s Opening, got {pos_after_skip}"

                ipc1.cmd("quit")
                ipc1.close()
                p_mpv1.wait(timeout=6)
                p_mpv1 = None

                def instances_empty():
                    http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
                    rem = os.listdir(os.path.join(rt_dir, "instances"))
                    if rem:
                        raise RuntimeError(f"remaining files: {rem}")
                    return True
                wait_until(instances_empty, "p_mpv1 instance cleanup", timeout=6.0)
                print("  PASS [3/6] Real mpv executed L1 MuJS sub-pause (auto-paused on SRT!), L2 chapter-skip (auto-skipped Opening!), and GLSL 5-stage sharpen-lite")

                # 4) TRIPLE Concurrent L3 ext-v1 Extensions in ONE Real Vanilla mpv Window!
                print("[4/6] Launching ONE real mpv window with TRIPLE concurrent L3 extensions (uvu-anime + file-remote + bookmarks)...")
                sock2 = os.path.join(td, "mpv_triple_l3.sock")
                uvu_lua = os.path.join(root, "plugins", "uvu-anime", "uvu_plugin.lua")
                p_mpv2 = subprocess.Popen(
                    [mpv_bin, f"--config-dir={cfg_dir}", "--vo=null", "--ao=null", "--pause=yes", "--keep-open=yes",
                     f"--input-ipc-server={sock2}", f"--script={uvu_lua}",
                     os.path.join(media_root, "00_intro.mkv")],
                    env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                )
                ipc2 = IpcClient(sock2)

                # Wait until Studio discovers ONE window mounting ALL 3 extensions!
                def find_triple_window():
                    st_, raw_, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
                    if st_ != 200:
                        return None
                    insts = json.loads(raw_)["instances"]
                    for w in insts:
                        if w.get("mpvPid") == p_mpv2.pid:
                            pids = sorted(e["pluginId"] for e in w.get("extensions", []))
                            if pids == ["mpvhub/bookmarks", "mpvhub/file-remote", "uvu/uvu-anime"]:
                                return w
                    return None

                win = wait_until(find_triple_window, "ONE mpv window mounting all 3 L3 extensions", timeout=12.0)
                win_id = win["instanceId"]

                # Record daemon PIDs & RPC records from runtimehub registration files
                reg_dir = os.path.join(rt_dir, "instances")
                daemon_pids = []
                ext_recs_by_pid = {}
                for fn in os.listdir(reg_dir):
                    if fn.endswith(".json"):
                        rec = read_json(os.path.join(reg_dir, fn))
                        validate_def(schema_doc, "instanceRecord", rec, f"instanceRecord/{fn}")
                        if rec.get("role") == "extension" and rec.get("mpvPid") == p_mpv2.pid:
                            daemon_pids.append(rec["pid"])
                            hst, hraw = ext_rpc_req(rec, "GET", "/ext/v1/health")
                            assert hst == 200, f"GET /ext/v1/health failed for {fn}: {hst} {hraw}"
                            hobj = json.loads(hraw)
                            validate_def(schema_doc, "healthResponse", hobj, f"healthResponse/{fn}")
                            for decl in hobj["extensions"]:
                                validate_def(schema_doc, "extensionDecl", decl, f"extensionDecl/{decl['pluginId']}")
                                ext_recs_by_pid[decl["pluginId"]] = (rec, decl)
                assert len(daemon_pids) == 3, f"Expected 3 extension daemon PIDs, got {daemon_pids}"
                assert sorted(ext_recs_by_pid.keys()) == ["mpvhub/bookmarks", "mpvhub/file-remote", "uvu/uvu-anime"]

                # Verify displayNameL10n on live health declarations + negative schema rejection checks!
                fr_decl = ext_recs_by_pid["mpvhub/file-remote"][1]
                assert isinstance(fr_decl.get("displayNameL10n"), dict) and fr_decl["displayNameL10n"].get("zh-CN"), (
                    f"Expected displayNameL10n on file-remote health decl: {fr_decl}"
                )
                for bad_l10n_label, bad_l10n in (
                    ("invalid locale chars", {"zh!!bad": "Bad"}),
                    ("leading whitespace locale", {" zh-CN": "Bad"}),
                    ("empty displayNameL10n value", {"zh-CN": ""}),
                ):
                    bad_decl = dict(fr_decl)
                    bad_decl["displayNameL10n"] = bad_l10n
                    validate_def_rejects(schema_doc, "extensionDecl", bad_decl, f"displayNameL10n/{bad_l10n_label}")

                # Run `mpvhub ext-check --json` -> ALL 3 PASS!
                chk_raw = subprocess.check_output(
                    [mpvhub_bin, "ext-check", f"--runtime-dir={rt_dir}", "--json"],
                    env=env, text=True,
                )
                chk = json.loads(chk_raw)
                assert len(chk) == 3 and all(r["ok"] for r in chk), f"ext-check did not pass 3/3: {json.dumps(chk, indent=2)}"

                # Validate live admin/schema against docs/schemas/ext-v1.schema.json for ALL 3 extensions!
                schemas = {}
                for pid in ("uvu/uvu-anime", "mpvhub/file-remote", "mpvhub/bookmarks"):
                    st, raw, _ = http_req(admin_host, "GET", f"/api/admin/ext/{win_id}/{pid}/schema", headers={"Cookie": admin_ck})
                    assert st == 200, f"GET schema failed for {pid}: {st} {raw}"
                    sc = json.loads(raw)
                    schemas[pid] = sc
                    # Strip Studio-injected transport fields (fileRevision, resolvedConfigPath) before strict ext-v1 schema check
                    sc_wire = {k: v for k, v in sc.items() if k not in ("fileRevision", "resolvedConfigPath")}
                    validate_def(schema_doc, "adminSchemaResponse", sc_wire, f"adminSchema/{pid}")

                # Validate live POST /ext/v1/admin/reload request + response against ext-v1.schema.json for ALL 3 extensions!
                for pid in ("uvu/uvu-anime", "mpvhub/file-remote", "mpvhub/bookmarks"):
                    rec, decl = ext_recs_by_pid[pid]
                    cfg_path = schemas[pid].get("resolvedConfigPath") or os.path.join(cfg_dir, decl["configFile"])
                    reload_req = {"configPath": cfg_path}
                    validate_def(schema_doc, "adminReloadRequest", reload_req, f"adminReloadRequest/{pid}")
                    rst, rraw = ext_rpc_req(rec, "POST", "/ext/v1/admin/reload", reload_req)
                    assert rst == 200, f"POST /ext/v1/admin/reload failed for {pid}: {rst} {rraw}"
                    assert b"ENV_ONLY_BOOKMARK_SECRET_42" not in rraw, f"/admin/reload leaked secret for {pid}!"
                    robj = json.loads(rraw)
                    validate_def(schema_doc, "adminReloadResponse", robj, f"adminReloadResponse/{pid}")
                    assert robj.get("ok") is True, f"/admin/reload returned ok!=true for {pid}: {robj}"
                # Negative check: adminReloadResponse still enforces additionalProperties:false
                validate_def_rejects(
                    schema_doc,
                    "adminReloadResponse",
                    {"ok": True, "unexpectedSecretField": "nope"},
                    "adminReloadResponse/additionalProperties",
                )

                # 4a) Test Python L3 mpvhub/file-remote Admin action (fieldErrors) & non-JSON .conf renderedText save!
                st, raw, _ = http_req(admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/file-remote/action", {
                    "actionId": "validate_root", "draftValues": {"rootDir": "/nonexistent/mpvhub/path/xyz"},
                }, headers=admin_h)
                assert st == 200
                act_bad = json.loads(raw)
                validate_def(schema_doc, "adminActionResponse", act_bad, "file-remote/action(bad)")
                assert act_bad["ok"] is False and "rootDir" in act_bad.get("fieldErrors", {}), f"Expected fieldErrors.rootDir: {act_bad}"

                fr_vals = dict(schemas["mpvhub/file-remote"]["values"])
                fr_vals["mediaExts"] = ["mkv", "mp4", "webm", "flac", "ts"]
                st, raw, _ = http_req(admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/file-remote/save", {
                    "values": fr_vals, "expectedRevision": schemas["mpvhub/file-remote"].get("fileRevision"),
                }, headers=admin_h)
                assert st == 200, f"file-remote save failed: {st} {raw}"
                assert json.loads(raw).get("reloadedCount", 0) >= 1
                fr_disk = read_text(fr_conf_path)
                assert "# User comment preserved across ext-v1 saves" in fr_disk and "media_exts=mkv,mp4,webm,flac,ts" in fr_disk, f"Non-JSON .conf save lost comments or data:\n{fr_disk}"

                # Negative security test: .conf newline injection & malformed mediaExts rejected on Admin save!
                st, raw, _ = http_req(admin_host, "GET", f"/api/admin/ext/{win_id}/mpvhub/file-remote/schema", headers={"Cookie": admin_ck})
                assert st == 200
                fr_fresh = json.loads(raw)
                for inj_label, inj_patch in (
                    ("rootDir newline injection", {"rootDir": f"{media_root}\nshow_hidden=yes"}),
                    ("rootDir CR injection", {"rootDir": f"{media_root}\rshow_hidden=yes"}),
                    ("mediaExts newline injection", {"mediaExts": ["mkv\nroot_dir=/etc"]}),
                    ("mediaExts path chars", {"mediaExts": ["../mkv"]}),
                ):
                    bad_vals = dict(fr_fresh["values"])
                    bad_vals.update(inj_patch)
                    ist, iraw, _ = http_req(admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/file-remote/save", {
                        "values": bad_vals, "expectedRevision": fr_fresh.get("fileRevision"),
                    }, headers=admin_h)
                    assert ist == 400, f"file-remote failed to reject {inj_label}: HTTP {ist} {iraw}"
                fr_disk_after_inj = read_text(fr_conf_path)
                assert "show_hidden=no" in fr_disk_after_inj and "root_dir=/etc" not in fr_disk_after_inj, (
                    f".conf injection modified disk config:\n{fr_disk_after_inj}"
                )

                # Verify Store L1/L2 script-opts save on shared .conf ALSO broadcasts /ext/v1/admin/reload to live file-remote!
                st, raw, _ = http_req(admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/file-remote", headers={"Cookie": admin_ck})
                assert st == 200
                fr_opt_form = json.loads(raw)
                st, raw, _ = http_req(admin_host, "POST", "/api/admin/store/script-opts", {
                    "packageId": "mpvhub/file-remote", "scriptOptsName": "mpvhub_file_remote",
                    "updates": {"sort_by": "mtime"},
                    "expectedRevision": fr_opt_form["fileRevision"],
                }, headers=admin_h)
                assert st == 200, f"shared .conf Store save failed: {st} {raw}"
                st, raw, _ = http_req(admin_host, "GET", f"/api/admin/ext/{win_id}/mpvhub/file-remote/schema", headers={"Cookie": admin_ck})
                assert st == 200 and json.loads(raw)["values"]["sortBy"] == "mtime", "Shared .conf Store save did not live-reload file-remote!"

                # 4b) Test Go L3 mpvhub/bookmarks Admin secret (env never written to disk!), 0600, 409 redaction & fieldErrors!
                bm_sc = schemas["mpvhub/bookmarks"]
                assert bm_sc["values"].get("syncToken") == "", "bookmarks schema leaked syncToken!"
                assert bm_sc["secretState"]["syncToken"]["source"] == "env" and "T_42" in bm_sc["secretState"]["syncToken"]["maskedHint"]
                st, raw, _ = http_req(admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/bookmarks/action", {
                    "actionId": "validate_sync", "draftValues": {"syncEndpoint": "http://insecure.example"},
                }, headers=admin_h)
                assert st == 200
                bm_act = json.loads(raw)
                validate_def(schema_doc, "adminActionResponse", bm_act, "bookmarks/action(bad)")
                assert bm_act["ok"] is False and "syncEndpoint" in bm_act.get("fieldErrors", {})

                bm_vals = dict(bm_sc["values"])
                bm_vals["leadInSec"] = 0.5
                bm_vals["syncEndpoint"] = "https://dav.example.com/bookmarks"
                st, raw, _ = http_req(admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/bookmarks/save", {
                    "values": bm_vals, "expectedRevision": bm_sc.get("fileRevision"),
                }, headers=admin_h)
                assert st == 200, f"bookmarks save failed: {st} {raw}"
                assert json.loads(raw).get("reloadedCount", 0) >= 1
                bm_json_path = os.path.join(cfg_dir, "script-opts", "mpvhub_bookmarks.json")
                assert (os.stat(bm_json_path).st_mode & 0o777) == 0o600, f"Expected 0600 on mpvhub_bookmarks.json, got {oct(os.stat(bm_json_path).st_mode)}"
                bm_disk_txt = read_text(bm_json_path)
                assert "ENV_ONLY_BOOKMARK_SECRET_42" not in bm_disk_txt, "CRITICAL: env-injected secret was written to disk!"

                # Stale CAS 409 must redact secrets!
                stale_bm_rev = dict(bm_sc.get("fileRevision") or {})
                stale_bm_rev["exists"] = True
                stale_bm_rev["sha256"] = "0" * 64
                st, raw, _ = http_req(admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/bookmarks/save", {
                    "values": bm_vals, "expectedRevision": stale_bm_rev,
                }, headers=admin_h)
                assert st == 409 and json.loads(raw).get("secretsRedacted") is True, f"bookmarks 409 missing secretsRedacted: {st} {raw}"

                # 5) Companion LAN Plane across ALL 3 Concurrent L3 Extensions + file-remote negative security tests!
                print("[5/6] Testing Companion LAN Plane across all 3 concurrent L3 extensions & file-remote negative security...")
                st, raw, _ = http_req(admin_host, "POST", "/api/admin/companion/start", {}, headers=admin_h)
                assert st == 200
                comp_info = json.loads(raw)
                comp_host = f"127.0.0.1:{comp_info['port']}"
                st, raw, cc = http_req(comp_host, "POST", "/api/companion/pair", {"code": comp_info["pairing"]["shortCode"]})
                assert st == 200 and cc
                comp_ck = cc[0].split(";", 1)[0]
                comp_csrf = json.loads(raw)["csrfToken"]
                comp_h = {"Cookie": comp_ck, "X-CSRF-Token": comp_csrf}

                # Companion /instances must list all 3 extensions and leak ZERO Admin metadata!
                st, raw, _ = http_req(comp_host, "GET", "/api/companion/instances", headers={"Cookie": comp_ck})
                assert st == 200
                assert b"mpvhub_bookmarks.json" not in raw and b"mpvhub_file_remote.conf" not in raw and b"adminSchema" not in raw and b"0600" not in raw, f"Companion leaked Admin metadata: {raw}"
                c_win = next(w for w in json.loads(raw)["instances"] if w["instanceId"] == win_id)
                assert sorted(e["pluginId"] for e in c_win["extensions"]) == ["mpvhub/bookmarks", "mpvhub/file-remote", "uvu/uvu-anime"]

                # Validate ALL 3 Companion manifests against ext-v1.schema.json!
                for pid in ("uvu/uvu-anime", "mpvhub/file-remote", "mpvhub/bookmarks"):
                    st, raw, _ = http_req(comp_host, "GET", f"/api/companion/instances/{win_id}/ext/{pid}/ext/v1/companion/manifest", headers={"Cookie": comp_ck})
                    assert st == 200, f"Companion manifest failed for {pid}: {st} {raw}"
                    validate_def(schema_doc, "companionManifestResponse", json.loads(raw), f"companionManifest/{pid}")

                # 5a) Exercise Python mpvhub/file-remote Companion N-level Unicode drill-down + real mpv loadfile!
                st, raw, _ = http_req(comp_host, "GET", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/browse", headers={"Cookie": comp_ck})
                assert st == 200
                br_root = json.loads(raw)
                validate_def(schema_doc, "browseResponse", br_root, "file-remote/browse(root)")
                root_titles = {it["title"] for it in br_root["items"]}
                assert "playlist.m3u" not in root_titles and ".hidden_secret.mkv" not in root_titles and ".hidden_dir" not in root_titles, (
                    f"Disallowed/hidden files leaked in browse root: {root_titles}"
                )
                dir_node = next((it for it in br_root["items"] if it["title"] == "测试目录"), None)
                assert dir_node and dir_node["badge"] == "DIR" and dir_node["expandable"] is True, f"Missing DIR node: {br_root}"

                st, raw, _ = http_req(comp_host, "GET", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/browse?parentId={quote(dir_node['id'], safe='')}", headers={"Cookie": comp_ck})
                assert st == 200
                br_sub = json.loads(raw)
                validate_def(schema_doc, "browseResponse", br_sub, "file-remote/browse(sub)")
                assert all(it["title"] != "ignore.txt" for it in br_sub["items"]), "Non-media file ignore.txt was not filtered!"
                vid_node = next((it for it in br_sub["items"] if it["title"] == "番剧 第01话 [1080p].mkv"), None)
                assert vid_node and vid_node["badge"] == "MKV" and vid_node["expandable"] is False, f"Missing Unicode MKV node: {br_sub}"
                assert vid_node.get("actions") and vid_node["actions"][0]["actionId"] == "enqueue_file", f"Missing enqueue_file row action: {vid_node}"

                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/select", {
                    "id": vid_node["id"], "title": vid_node["title"],
                }, headers=comp_h)
                assert st == 200, f"file-remote select failed: {st} {raw}"
                fr_sel = json.loads(raw)
                validate_def(schema_doc, "companionMutationResponse", fr_sel, "file-remote/select")
                assert fr_sel.get("refreshView") is True, f"file-remote select should return refreshView:true: {fr_sel}"
                ipc2.wait_prop("path", lambda v: isinstance(v, str) and "番剧 第01话 [1080p].mkv" in v, "mpv switched to selected Unicode MKV")

                # Exercise BrowseNode secondary action: enqueue_file (+队列 -> append-play) increases real mpv playlist-count!
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/action", {
                    "actionId": "enqueue_file", "itemId": vid_node["id"],
                }, headers=comp_h)
                assert st == 200, f"file-remote enqueue_file failed: {st} {raw}"
                validate_def(schema_doc, "companionMutationResponse", json.loads(raw), "file-remote/enqueue_file")
                ipc2.wait_prop("playlist-count", lambda v: v is not None and int(v) >= 2, "mpv playlist-count >= 2 after enqueue_file")

                # Tune speed & toggle_loop via file-remote Companion (clientSeq > ext-check's 1)
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/tune", {"speed": 1.5, "clientSeq": 100}, headers=comp_h)
                assert st == 200
                ipc2.wait_prop("speed", lambda v: v is not None and abs(float(v) - 1.5) < 0.05, "mpv speed=1.5")
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/action", {"actionId": "toggle_loop"}, headers=comp_h)
                assert st == 200
                ipc2.wait_prop("loop-file", lambda v: v in ("inf", True), "mpv loop-file=inf")

                # 5a-sec) Negative security tests for mpvhub/file-remote!
                fr_comp_base = f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion"

                # (i) Companion /tune MUST reject rootDir, showHidden, mediaExts with HTTP 400
                for seq_i, bad_tune in enumerate((
                    {"rootDir": "/etc"},
                    {"showHidden": True},
                    {"mediaExts": ["txt", "m3u"]},
                ), start=200):
                    payload = dict(bad_tune, clientSeq=seq_i)
                    st, raw, _ = http_req(comp_host, "POST", f"{fr_comp_base}/tune", payload, headers=comp_h)
                    assert st == 400, f"Companion /tune accepted forbidden admin key {bad_tune}: HTTP {st} {raw}"

                # Verify none of those Companion /tune attempts mutated live Admin schema
                st, raw, _ = http_req(admin_host, "GET", f"/api/admin/ext/{win_id}/mpvhub/file-remote/schema", headers={"Cookie": admin_ck})
                assert st == 200
                fr_after_tune = json.loads(raw)["values"]
                assert fr_after_tune["rootDir"] == media_root and fr_after_tune["showHidden"] is False and "txt" not in fr_after_tune["mediaExts"]

                # (ii) Path traversal (../, absolute) and symlink escapes MUST be rejected with HTTP 400 and never leak root path
                for bad_parent in ("..", "测试目录/../../..", "/etc", "escape_dir", ".hidden_dir"):
                    st, raw, _ = http_req(
                        comp_host, "GET",
                        f"{fr_comp_base}/browse?parentId={quote(bad_parent, safe='')}",
                        headers={"Cookie": comp_ck},
                    )
                    assert st == 400, f"file-remote browse accepted unsafe parentId={bad_parent!r}: HTTP {st} {raw}"
                    assert media_root.encode("utf-8") not in raw and td.encode("utf-8") not in raw, (
                        f"file-remote error leaked host path for {bad_parent!r}: {raw}"
                    )

                # (iii) Traversal, symlink escape, and disallowed .txt / .m3u / hidden files in select & enqueue_file
                for bad_file in (
                    "../outside_secret.mkv",
                    "escape_link.mkv",
                    "escape_dir/outside_secret.mkv",
                    "测试目录/ignore.txt",
                    "playlist.m3u",
                    ".hidden_secret.mkv",
                    ".hidden_dir/inside.mkv",
                ):
                    st, raw, _ = http_req(comp_host, "POST", f"{fr_comp_base}/select", {"id": bad_file}, headers=comp_h)
                    assert st == 400, f"file-remote select accepted disallowed/escaped file {bad_file!r}: HTTP {st} {raw}"
                    assert media_root.encode("utf-8") not in raw and td.encode("utf-8") not in raw, (
                        f"file-remote select error leaked host path for {bad_file!r}: {raw}"
                    )
                    st, raw, _ = http_req(comp_host, "POST", f"{fr_comp_base}/action", {
                        "actionId": "enqueue_file", "itemId": bad_file,
                    }, headers=comp_h)
                    assert st == 400, f"file-remote enqueue_file accepted disallowed/escaped file {bad_file!r}: HTTP {st} {raw}"

                # 5b) Exercise Go mpvhub/bookmarks Companion add -> browse -> seek away -> select jump -> A-B loop!
                ipc2.cmd("seek", 3.0, "absolute")
                ipc2.wait_prop("time-pos", lambda v: v is not None and float(v) >= 2.8, "seek mpv to 3.0s")
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion/action", {"actionId": "add_bookmark"}, headers=comp_h)
                bm_add = json.loads(raw)
                validate_def(schema_doc, "companionMutationResponse", bm_add, "bookmarks/add_bookmark")
                assert st == 200 and bm_add["state"]["bookmarkCount"] == 1 and bm_add.get("refreshView") is True, f"bookmarks add_bookmark missing refreshView: {bm_add}"
                st, raw, _ = http_req(comp_host, "GET", f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion/browse", headers={"Cookie": comp_ck})
                assert st == 200
                bm_br = json.loads(raw)
                validate_def(schema_doc, "browseResponse", bm_br, "bookmarks/browse")
                assert len(bm_br["items"]) == 1 and ":" in bm_br["items"][0]["badge"], f"Unexpected bookmarks browse: {bm_br}"
                assert bm_br["items"][0].get("actions") and bm_br["items"][0]["actions"][0]["actionId"] == "delete_bookmark", f"Missing delete_bookmark row action: {bm_br}"
                bm_id = bm_br["items"][0]["id"]

                # Seek back to 0.2s, then select bookmark -> real mpv jumps to ~2.5s (3.0 - 0.5 leadInSec)!
                ipc2.cmd("seek", 0.2, "absolute")
                ipc2.wait_prop("time-pos", lambda v: v is not None and float(v) <= 0.6, "seek mpv to 0.2s")
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion/select", {"id": bm_id}, headers=comp_h)
                assert st == 200, f"bookmarks select failed: {st} {raw}"
                ipc2.wait_prop("time-pos", lambda v: v is not None and 2.1 <= float(v) <= 3.2, "mpv jumped to bookmark (~2.5s)")

                # Exercise BrowseNode secondary action: delete_bookmark -> refreshView:true & bookmarkCount==0!
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion/action", {
                    "actionId": "delete_bookmark", "itemId": bm_id,
                }, headers=comp_h)
                assert st == 200, f"bookmarks delete_bookmark failed: {st} {raw}"
                bm_del = json.loads(raw)
                validate_def(schema_doc, "companionMutationResponse", bm_del, "bookmarks/delete_bookmark")
                assert bm_del.get("refreshView") is True and bm_del["state"]["bookmarkCount"] == 0, f"Unexpected delete_bookmark response: {bm_del}"
                st, raw, _ = http_req(comp_host, "GET", f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion/browse", headers={"Cookie": comp_ck})
                assert st == 200 and len(json.loads(raw)["items"]) == 0, "Bookmark was not removed from browse list!"

                # Toggle A-B loop twice -> a-set -> active
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion/action", {"actionId": "toggle_ab_loop"}, headers=comp_h)
                assert st == 200 and json.loads(raw)["state"]["abStatus"] == "a-set"
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion/action", {"actionId": "toggle_ab_loop"}, headers=comp_h)
                assert st == 200 and json.loads(raw)["state"]["abStatus"] == "active"

                # 5c) Exercise direct mpvSocket Companion playback control independent of all 3 plugins!
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/playback", {"action": "toggle_pause"}, headers=comp_h)
                assert st == 200, f"direct playback toggle_pause failed: {st} {raw}"

                # Quit mpv -> verify ALL 3 L3 daemons exit cleanly with ZERO zombies and ZERO stale files!
                ipc2.cmd("quit")
                ipc2.close()
                p_mpv2.wait(timeout=6)
                p_mpv2 = None

                wait_until(lambda: all(not is_pid_alive(dp) for dp in daemon_pids), f"all 3 L3 daemons exit cleanly ({daemon_pids})", timeout=6.0)

                def final_clean():
                    st_, raw_, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
                    if st_ != 200 or json.loads(raw_).get("instances"):
                        raise RuntimeError(f"live instances still present: {raw_}")
                    rem = os.listdir(reg_dir)
                    if rem:
                        raise RuntimeError(f"remaining files after ListLive GC: {rem}")
                    return True
                wait_until(final_clean, "runtimehub instances dir empty after quit + ListLive GC", timeout=6.0)
                print("  PASS [4/6 & 5/6] TRIPLE concurrent L3 extensions, /admin/reload & displayNameL10n schema, file-remote negative security, Companion LAN isolation & zero-zombie teardown!")
            finally:
                for proc in (p_mpv1, p_mpv2, p_studio):
                    stop_proc(proc)

            # 6) Run real-mpv E2E tests for the 6 previously uncovered Lua plugins
            run_six_lua_plugins_e2e(mpv_bin, mpvhub_bin, regtool_bin, root, td, media, env)
    finally:
        mock_srv.shutdown()

    print("\nALL 11 FIRST-PARTY PLUGINS + TRIPLE CONCURRENT L3 + NEGATIVE SECURITY REAL-MPV E2E SUITE PASSED!")


if __name__ == "__main__":
    main()
