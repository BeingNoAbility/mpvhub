#!/usr/bin/env python3
"""
Portable End-to-End Integration Test against real vanilla mpv binaries (>= 0.37).
Starts local Mock Dandanplay + Bangumi HTTP server, synthesizes 3 MP4/MKV streams via ffmpeg
(plain / embedded SRT / embedded ASS), builds uvu-mpv-daemon on the fly into a temp dir if
UVU_MPV_DAEMON is unset, and exercises uvu_plugin.lua + uvu-mpv-daemon over IPC (including keypresses).
"""
import argparse
import http.client
import json
import os
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer


class QuietHTTPServer(HTTPServer):
    def handle_error(self, request, client_address):
        _, exc, _ = sys.exc_info()
        if isinstance(exc, (BrokenPipeError, ConnectionResetError)):
            return
        super().handle_error(request, client_address)


class MockHandler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

    def _send_json(self, code, obj):
        body = json.dumps(obj).encode("utf-8")
        try:
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except BrokenPipeError:
            pass

    def do_POST(self):
        ln = int(self.headers.get("Content-Length", "0"))
        _ = self.rfile.read(ln) if ln > 0 else b""
        if self.path == "/api/v2/match":
            self._send_json(200, {
                "isMatched": True,
                "matches": [{
                    "episodeId": 9005,
                    "animeId": 100,
                    "animeTitle": "葬送的芙莉莲",
                    "episodeTitle": "第5话",
                }],
            })
        elif self.path.startswith("/v0/search/subjects"):
            self._send_json(200, {
                "data": [{
                    "id": 400602,
                    "type": 2,
                    "name": "Sousou no Frieren",
                    "name_cn": "葬送的芙莉莲",
                    "date": "2023-09-29",
                    "total_episodes": 28,
                }],
            })
        else:
            self._send_json(404, {})

    def do_GET(self):
        if self.path.startswith("/api/v2/comment/9005"):
            comments = []
            for t in [0.5, 1.0, 1.5, 2.0, 2.5, 3.0, 3.5, 4.0]:
                comments.append({"cid": int(t * 10), "p": f"{t},1,16777215", "m": f"测试弹幕 t={t}"})
            self._send_json(200, {"count": len(comments), "comments": comments})
        elif self.path.startswith("/api/v2/search/anime"):
            animes = [
                {"animeId": 100, "animeTitle": "葬送的芙莉莲", "type": "tvseries"},
                {"animeId": 101, "animeTitle": "葬送的芙莉莲 第二季", "type": "tvseries"},
            ]
            for i in range(3, 13):
                animes.append({"animeId": 100 + i, "animeTitle": f"分页测试番剧 {i}", "type": "tvseries"})
            self._send_json(200, {"animes": animes})
        elif self.path.startswith("/api/v2/bangumi/100"):
            self._send_json(200, {
                "bangumi": {
                    "animeId": 100,
                    "animeTitle": "葬送的芙莉莲",
                    "episodes": [{"episodeId": 9005, "episodeNumber": "5", "episodeTitle": "第5话"}],
                }
            })
        elif self.path.startswith("/v0/episodes"):
            self._send_json(200, {
                "data": [{
                    "id": 1670640, "subject_id": 400602, "type": 0, "ep": 5, "sort": 5,
                    "name": "Dead", "name_cn": "死者的幻影", "comment": 42,
                }],
                "total": 1,
            })
        elif self.path == "/p1/episodes/1670640/comments":
            self._send_json(200, [
                {
                    "id": 1, "mainID": 1670640, "createdAt": 1700000000,
                    "content": "第5话太强了 [mask]剧透测试文本[/mask]",
                    "user": {"id": 10, "nickname": "TesterA"},
                    "replies": [{"id": 2, "mainID": 1670640, "createdAt": 1700000010, "content": "赞同", "user": {"id": 11, "nickname": "TesterB"}}],
                },
                {
                    "id": 3, "mainID": 1670640, "createdAt": 1700000020,
                    "content": "第二条评论",
                    "user": {"id": 12, "nickname": "TesterC"},
                    "replies": [],
                },
            ])
        elif self.path.startswith("/p1/subjects/400602/reviews"):
            self._send_json(200, {
                "data": [{"id": 77, "user": {"id": 9, "nickname": "Reviewer"}, "entry": {"id": 888, "uid": 9, "title": "长评标题", "summary": "长评摘要", "replies": 1}}],
                "total": 1,
            })
        else:
            self._send_json(404, {})


class IpcClient:
    def __init__(self, sock_path):
        self.s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.s.settimeout(5.0)
        deadline = time.time() + 8.0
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
        payload = json.dumps({"command": list(args), "request_id": rid}) + "\n"
        self.s.sendall(payload.encode("utf-8"))
        deadline = time.time() + 5.0
        while time.time() < deadline:
            line = self.f.readline()
            if not line:
                raise RuntimeError("IPC EOF while waiting response")
            obj = json.loads(line)
            if obj.get("request_id") == rid:
                return obj
        raise TimeoutError(f"IPC timeout on {args}")

    def get_prop(self, name):
        r = self.cmd("get_property", name)
        return r.get("data")

    def get_debug(self):
        raw = self.get_prop("user-data/uvu-osd-debug")
        if not raw:
            return None
        return json.loads(raw)

    def wait_debug(self, pred, desc, timeout=10.0):
        deadline = time.time() + timeout
        last = None
        while time.time() < deadline:
            try:
                d = self.get_debug()
                if d:
                    last = d
                    if pred(d):
                        return d
            except Exception:
                pass
            time.sleep(0.1)
        raise AssertionError(f"Timeout waiting for {desc}; last debug={last}")

    def close(self):
        try:
            self.f.close()
        finally:
            self.s.close()


def synthesize_videos(td):
    plain = os.path.join(td, "[Test] 葬送的芙莉莲 S01E05_plain.mkv")
    srt_sub = os.path.join(td, "sub.srt")
    with_srt = os.path.join(td, "[Test] 葬送的芙莉莲 S01E05_srt.mkv")
    ass_sub = os.path.join(td, "sub.ass")
    with_ass = os.path.join(td, "[Test] 葬送的芙莉莲 S01E05_ass.mkv")
    with_two_subs = os.path.join(td, "[Test] 葬送的芙莉莲 S01E05_dual.mkv")

    with open(srt_sub, "w", encoding="utf-8") as fh:
        fh.write("1\n00:00:00,000 --> 00:00:05,000\nPrimary SRT line\n")
    with open(ass_sub, "w", encoding="utf-8") as fh:
        fh.write(
            "[Script Info]\nScriptType: v4.00+\nPlayResX: 1280\nPlayResY: 720\n\n"
            "[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n"
            "Style: Default,Sans,36,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1\n\n"
            "[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n"
            "Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,Primary ASS line\n"
        )
    subprocess.run(["ffmpeg", "-y", "-f", "lavfi", "-i", "color=c=black:s=640x360:d=6:r=24", "-c:v", "libx264", "-pix_fmt", "yuv420p", plain], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.run(["ffmpeg", "-y", "-i", plain, "-i", srt_sub, "-c:v", "copy", "-c:s", "srt", "-disposition:s:0", "default", with_srt], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.run(["ffmpeg", "-y", "-i", plain, "-i", ass_sub, "-c:v", "copy", "-c:s", "ass", "-disposition:s:0", "default", with_ass], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.run(["ffmpeg", "-y", "-i", plain, "-i", ass_sub, "-i", srt_sub, "-map", "0:v", "-map", "1:s", "-map", "2:s", "-c:v", "copy", "-c:s:0", "ass", "-c:s:1", "srt", "-disposition:s:0", "default", with_two_subs], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    return plain, with_srt, with_ass, with_two_subs


def is_pid_alive(pid):
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False


def run_suite_for_mpv(mpv_bin, lua_script, env_base, videos, td):
    plain, with_srt, with_ass, with_two_subs = videos
    ver_out = subprocess.check_output([mpv_bin, "--version"], text=True).splitlines()[0]
    print(f"Running integration suite on {mpv_bin} ({ver_out})...")

    # 1) Plain video + Pause/Seek + Real Lua Keypresses + Interactive HUD + clean quit
    sock1 = os.path.join(td, f"mpv1_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    p1 = subprocess.Popen(
        [mpv_bin, "--no-config", "--vo=null", "--ao=null", "--keep-open=yes",
         f"--input-ipc-server={sock1}", f"--script={lua_script}",
         "--script-opts=uvu_plugin-debug_state=yes", plain],
        env=env_base, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc = IpcClient(sock1)
        d1 = ipc.wait_debug(lambda d: d.get("renderMode") == "sub-add" and d.get("danmakuCount") == 8, "sub-add danmaku")
        assert d1.get("bangumiSubjectId", 0) == 0, f"expected lazy Bangumi attribution (subjectId=0) before opening comments HUD, got {d1}"
        assert d1["primarySid"] == "no", f"expected primarySid=no, got {d1['primarySid']}"
        assert d1["danmakuSid"] > 0, f"expected danmakuSid > 0, got {d1}"
        daemon_pid1 = d1["pid"]

        # Pressing 'j' when no primary sub exists must NOT turn off UvU Danmaku
        ipc.cmd("keypress", "j")
        time.sleep(0.3)
        d_after_j = ipc.get_debug()
        assert d_after_j["renderMode"] == "sub-add" and d_after_j["danmakuSid"] > 0, (
            f"pressing j with sub_count==0 disabled danmaku: {d_after_j}"
        )

        # Real Lua keybinding chain verification: keypress D toggles danmaku off & back on
        ipc.cmd("keypress", "D")
        ipc.wait_debug(lambda d: d.get("danmakuEnabled") is False and d.get("renderMode") == "disabled", "keypress D disable danmaku")
        ipc.cmd("keypress", "D")
        ipc.wait_debug(lambda d: d.get("danmakuEnabled") is True and d.get("renderMode") == "sub-add", "keypress D re-enable danmaku")

        # Real Lua keybinding chain verification: keypress C lazily resolves Bangumi & opens comments HUD, ESC closes it
        ipc.cmd("keypress", "C")
        ipc.wait_debug(lambda d: d.get("hudMode") == "comments" and d.get("bangumiSubjectId") == 400602 and d.get("hudTotalItems") == 2, "keypress C lazy bangumi + comments HUD")
        ipc.cmd("keypress", "ESC")
        ipc.wait_debug(lambda d: d.get("hudMode") == "none", "keypress ESC close comments HUD")

        # Real Lua keybinding chain verification: keypress M opens manual match HUD, ESC closes it
        ipc.cmd("keypress", "M")
        ipc.wait_debug(lambda d: d.get("hudMode") == "manual_match" and d.get("candidateCount", 0) >= 1, "keypress M open manual HUD")
        ipc.cmd("keypress", "ESC")
        ipc.wait_debug(lambda d: d.get("hudMode") == "none", "keypress ESC close manual HUD")

        # Positive offset (+0.5s) matches Android delay convention via real Alt+] / Alt+[ Lua keybindings
        ipc.cmd("keypress", "Alt+]")
        d_off = ipc.wait_debug(lambda d: abs(d.get("offsetSec", 0.0) - 0.5) < 1e-6, "offset_plus +0.5s")
        assert abs(d_off["offsetSec"] - 0.5) < 1e-6
        ipc.cmd("keypress", "Alt+[")
        ipc.wait_debug(lambda d: abs(d.get("offsetSec", 0.0)) < 1e-6, "offset_minus restore 0.0s")

        supports_secondary = bool(d1.get("secondarySubSupported"))
        expected_with_sub_mode = "secondary-sub" if supports_secondary else "osd-pos"

        # Switch to embedded SRT video -> secondary-sub on mpv >= 0.39 or osd-pos on mpv 0.37, NEVER touching primary sid=1
        ipc.cmd("loadfile", with_srt, "replace")
        d2 = ipc.wait_debug(
            lambda d: d.get("path") == with_srt and d.get("renderMode") == expected_with_sub_mode and d.get("primarySid") == "1",
            f"with_srt {expected_with_sub_mode}",
        )
        assert d2["osdWidth"] == 1920 and d2["osdHeight"] == 1080, f"expected 1920x1080 fallback: {d2}"
        assert ipc.get_prop("sid") == 1, f"primary SRT sid must stay 1, got {ipc.get_prop('sid')}"
        if supports_secondary:
            assert d2["danmakuSid"] > 1, f"expected secondary danmakuSid > 1, got {d2}"
            assert ipc.get_prop("secondary-sid") == d2["danmakuSid"], f"secondary-sid mismatch: {ipc.get_prop('secondary-sid')} vs {d2}"
            assert ipc.get_prop("secondary-sub-ass-override") in (False, "no"), f"expected secondary-sub-ass-override=no/False, got {ipc.get_prop('secondary-sub-ass-override')!r}"

            # Pressing 'v' (sub-visibility=False) MUST cleanly exit secondary-sub, restore override, and fall back to osd-pos
            ipc.cmd("set_property", "sub-visibility", False)
            ipc.wait_debug(lambda d: d.get("renderMode") == "osd-pos" and d.get("danmakuSid") == 0, "sub-visibility=false -> osd-pos fallback")
            assert ipc.get_prop("secondary-sub-ass-override") == "strip", f"expected restored override=strip, got {ipc.get_prop('secondary-sub-ass-override')}"
            ipc.cmd("set_property", "sub-visibility", True)
            ipc.wait_debug(lambda d: d.get("renderMode") == "secondary-sub" and d.get("danmakuSid", 0) > 1, "sub-visibility=true -> restore secondary-sub")

        # Switch to dual-sub MKV: verify primary ASS stays sid=1, and user preemption of secondary-sid yields cleanly to osd-pos!
        ipc.cmd("loadfile", with_two_subs, "replace")
        d3 = ipc.wait_debug(
            lambda d: d.get("path") == with_two_subs and d.get("renderMode") == expected_with_sub_mode and d.get("primarySid") == "1",
            f"with_two_subs {expected_with_sub_mode}",
        )
        assert ipc.get_prop("sid") == 1, "primary ASS sid must stay 1"
        if supports_secondary:
            # User selects track 2 as secondary subtitle -> daemon MUST yield to osd-pos & restore override without touching user's secondary-sid=2
            ipc.cmd("set_property", "secondary-sid", 2)
            ipc.wait_debug(
                lambda d: d.get("renderMode") == "osd-pos" and d.get("danmakuSid") == 0 and d.get("visibleDanmakuCount", 0) >= 1,
                "user secondary-sid preemption -> osd-pos",
            )
            assert ipc.get_prop("sid") == 1, "primary ASS sid must stay 1 after preemption"
            assert ipc.get_prop("secondary-sid") == 2, f"user secondary-sid=2 must be preserved, got {ipc.get_prop('secondary-sid')}"
            assert ipc.get_prop("secondary-sub-ass-override") == "strip", f"override must be restored on preemption, got {ipc.get_prop('secondary-sub-ass-override')}"
            # Clearing user secondary-sid returns cleanly to secondary-sub
            ipc.cmd("set_property", "secondary-sid", "no")
            ipc.wait_debug(lambda d: d.get("renderMode") == "secondary-sub" and d.get("danmakuSid", 0) > 2, "clearing secondary-sid restores secondary-sub")
        else:
            ipc.wait_debug(lambda d: d.get("visibleDanmakuCount", 0) >= 1, "mpv 0.37 osd-pos visible danmaku")

        # Runtime sid toggle check: disabling primary sub -> sub-add; re-enabling -> expected_with_sub_mode
        ipc.cmd("loadfile", with_ass, "replace")
        d_ass = ipc.wait_debug(lambda d: d.get("path") == with_ass and d.get("renderMode") == expected_with_sub_mode and d.get("primarySid") == "1", f"with_ass {expected_with_sub_mode}")
        if supports_secondary:
            # Pressing Alt+j on a 1-subtitle MKV (only primary sid=1 + danmaku) must NOT displace or turn off secondary danmaku
            ipc.cmd("keypress", "Alt+j")
            time.sleep(0.3)
            d_after_altj = ipc.get_debug()
            assert d_after_altj["renderMode"] == "secondary-sub" and d_after_altj["danmakuSid"] == d_ass["danmakuSid"], (
                f"Alt+j with 1 embedded sub broke secondary-sub danmaku: {d_after_altj}"
            )
        ipc.cmd("set_property", "sid", "no")
        ipc.wait_debug(lambda d: d.get("renderMode") == "sub-add" and d.get("primarySid") == "no" and d.get("danmakuSid", 0) > 0, "sid=no switches to sub-add")
        if supports_secondary:
            assert ipc.get_prop("secondary-sub-ass-override") == "strip", "leaving secondary-sub for sub-add must restore override"
        ipc.cmd("set_property", "sid", 1)
        ipc.wait_debug(
            lambda d: d.get("renderMode") == expected_with_sub_mode and d.get("primarySid") == "1",
            f"sid=1 restores {expected_with_sub_mode} cleanly",
        )

        # Pause + Seek freeze test
        ipc.cmd("set_property", "pause", True)
        ipc.cmd("seek", 2.0, "absolute")
        d_paused = ipc.wait_debug(lambda d: d.get("paused") is True and abs(d.get("timePos", 0) - 2.0) < 0.3, "paused seek 2.0s")
        t_frozen = d_paused["timePos"]
        time.sleep(0.5)
        d_paused2 = ipc.get_debug()
        assert abs(d_paused2["timePos"] - t_frozen) < 0.05, f"clock moved while paused: {t_frozen} -> {d_paused2['timePos']}"

        # Comments drawer HUD test via real keypresses (C -> check masked -> p spoiler reveal -> Enter full thread -> ESC back -> S sort -> RIGHT reviews)
        ipc.cmd("keypress", "C")
        dc = ipc.wait_debug(lambda d: d.get("hudMode") == "comments" and d.get("hudTotalItems") == 2 and not d.get("hudSpoilerRevealed"), "comments drawer")
        assert any("剧透已隐藏" in ln for ln in dc.get("hudVisibleLines", [])), f"expected spoiler masked: {dc}"

        ipc.cmd("keypress", "p")
        d_sp = ipc.wait_debug(lambda d: d.get("hudSpoilerRevealed") is True and any("剧透测试文本" in ln for ln in d.get("hudVisibleLines", [])), "spoiler revealed")
        assert d_sp["hudTab"] == "episode"

        ipc.cmd("keypress", "ENTER")
        ipc.wait_debug(lambda d: d.get("hudThreadDetail") is True, "ENTER opens full thread detail")
        ipc.cmd("keypress", "BS")
        ipc.wait_debug(lambda d: not d.get("hudThreadDetail"), "BS exits full thread detail")

        ipc.cmd("keypress", "s")
        ipc.wait_debug(lambda d: d.get("hudSortMode") == "hot", "keypress s switches comments sort to hot")

        ipc.cmd("keypress", "RIGHT")
        ipc.wait_debug(lambda d: d.get("hudTab") == "reviews" and d.get("hudTotalItems") == 1, "reviews tab")

        # Manual match HUD + full pagination (PGDWN/PGUP across 12 candidates) + custom prompt k via real keypresses
        ipc.cmd("keypress", "M")
        dm = ipc.wait_debug(lambda d: d.get("hudMode") == "manual_match" and d.get("hudTotalItems") == 12 and d.get("candidateCount") == 8 and d.get("hudPage") == 0, "manual match hud page 1/2")
        assert dm["candidateCount"] == 8
        ipc.cmd("keypress", "PGDWN")
        ipc.wait_debug(lambda d: d.get("hudMode") == "manual_match" and d.get("hudPage") == 1 and d.get("candidateCount") == 4, "keypress PGDWN page 2/2")
        ipc.cmd("keypress", "PGUP")
        ipc.wait_debug(lambda d: d.get("hudMode") == "manual_match" and d.get("hudPage") == 0 and d.get("candidateCount") == 8, "keypress PGUP back to page 1/2")

        ipc.cmd("keypress", "k")
        ipc.wait_debug(lambda d: d.get("hudMode") == "manual_match" and not d.get("customPromptActive") and d.get("candidateCount", 0) >= 1, "custom prompt K refreshed")

        ipc.cmd("quit")
        ipc.close()
        p1.wait(timeout=5)
        deadline = time.time() + 2.0
        while time.time() < deadline and is_pid_alive(daemon_pid1):
            time.sleep(0.05)
        assert not is_pid_alive(daemon_pid1), f"daemon pid {daemon_pid1} survived after clean quit!"
        print(f"  PASS clean quit + keypress C/M/D/ESC + dual-mode + HUD checks (daemon {daemon_pid1} exited cleanly)")
    except Exception:
        p1.kill()
        out, _ = p1.communicate()
        print("mpv stdout/stderr:\n", out)
        raise

    # 2) Auto-IPC (WITHOUT --input-ipc-server CLI arg) + SIGKILL anti-zombie test
    p2 = subprocess.Popen(
        [mpv_bin, "--no-config", "--vo=null", "--ao=null", "--keep-open=yes",
         f"--script={lua_script}", "--script-opts=uvu_plugin-debug_state=yes", plain],
        env=env_base, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    auto_sock = None
    for _ in range(80):
        cand = os.path.join(env_base["XDG_RUNTIME_DIR"], "mh", f"m-{p2.pid}.sock")
        if os.path.exists(cand):
            auto_sock = cand
            break
        time.sleep(0.05)
    assert auto_sock is not None, f"uvu_plugin.lua failed to auto-create IPC socket for mpv pid {p2.pid}"
    assert (os.stat(os.path.dirname(auto_sock)).st_mode & 0o077) == 0, "auto-created runtime dir must be 0700"
    ipc2 = IpcClient(auto_sock)
    d_auto = ipc2.wait_debug(lambda d: d.get("renderMode") == "sub-add", "auto-ipc sub-add")
    daemon_pid2 = d_auto["pid"]
    ipc2.close()

    # SIGKILL mpv abruptly! Watchdog + EOF MUST terminate daemon cleanly.
    os.kill(p2.pid, signal.SIGKILL)
    p2.wait(timeout=5)
    deadline = time.time() + 2.5
    while time.time() < deadline and is_pid_alive(daemon_pid2):
        time.sleep(0.05)
    assert not is_pid_alive(daemon_pid2), f"ZOMBIE daemon pid {daemon_pid2} survived after mpv SIGKILL!"
    print(f"  PASS auto-IPC socket creation + zero-zombie after mpv SIGKILL (daemon {daemon_pid2} reaped)")

    # 3) Production default (WITHOUT debug_state=yes): danmaku loads cleanly with ZERO user-data/uvu-osd-debug IPC
    sock3 = os.path.join(td, f"mpv3_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    p3 = subprocess.Popen(
        [mpv_bin, "--no-config", "--vo=null", "--ao=null", "--keep-open=yes",
         f"--input-ipc-server={sock3}", f"--script={lua_script}", plain],
        env=env_base, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc3 = IpcClient(sock3)
        deadline = time.time() + 10.0
        danmaku_sid = None
        while time.time() < deadline:
            danmaku_sid = ipc3.get_prop("user-data/uvu-danmaku-sid")
            if isinstance(danmaku_sid, (int, float)) and danmaku_sid > 0:
                break
            time.sleep(0.1)
        assert isinstance(danmaku_sid, (int, float)) and danmaku_sid > 0, (
            f"prod default failed to attach UvU Danmaku track: sid={danmaku_sid}"
        )
        time.sleep(0.35)
        debug_val = ipc3.get_prop("user-data/uvu-osd-debug")
        assert debug_val is None, f"expected no user-data/uvu-osd-debug in default prod mode, got {debug_val!r}"
        ipc3.cmd("quit")
        ipc3.close()
        p3.wait(timeout=5)
        print("  PASS default production mode emits zero user-data/uvu-osd-debug IPC")
    except Exception:
        p3.kill()
        out, _ = p3.communicate()
        print("mpv3 stdout/stderr:\n", out)
        raise

    # 4) Missing daemon anti-hijack check: pressing M/C when daemon is not running MUST NOT hijack arrow keys!
    sock4 = os.path.join(td, f"mpv4_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    env_no_daemon = env_base.copy()
    env_no_daemon.pop("UVU_ANIME_BIN", None)
    p4 = subprocess.Popen(
        [mpv_bin, "--no-config", "--vo=null", "--ao=null", "--pause=yes", "--keep-open=yes",
         f"--input-ipc-server={sock4}", f"--script={lua_script}",
         "--script-opts=uvu_plugin-daemon_path=/nonexistent/uvu-anime", plain],
        env=env_no_daemon, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc4 = IpcClient(sock4)
        time.sleep(0.4)
        ipc4.cmd("keypress", "M")
        time.sleep(0.15)
        t_before = ipc4.get_prop("time-pos") or 0.0
        ipc4.cmd("keypress", "RIGHT")
        deadline = time.time() + 3.0
        t_after = t_before
        while time.time() < deadline:
            t_after = ipc4.get_prop("time-pos") or 0.0
            if t_after > t_before + 1.0:
                break
            time.sleep(0.1)
        assert t_after > t_before + 1.0, (
            f"RIGHT arrow key was hijacked even though daemon was not started! before={t_before}, after={t_after}"
        )
        ipc4.cmd("quit")
        ipc4.close()
        p4.wait(timeout=5)
        print("  PASS !daemon_started guard prevents forced arrow-key hijacking")
    except Exception:
        p4.kill()
        out, _ = p4.communicate()
        print("mpv4 stdout/stderr:\n", out)
        raise

    # 5) Single-file auto-discovery WITHOUT UVU_ANIME_BIN + Mode A sub-ass-override=force save/restore
    single_dir = os.path.join(td, f"single_{os.path.basename(mpv_bin)}")
    os.makedirs(single_dir, exist_ok=True)
    single_lua = os.path.join(single_dir, "uvu_plugin.lua")
    shutil.copy2(lua_script, single_lua)
    shutil.copy2(env_base["UVU_ANIME_BIN"], os.path.join(single_dir, "uvu-anime"))
    sock5 = os.path.join(td, f"mpv5_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    env_autodiscover = env_base.copy()
    env_autodiscover.pop("UVU_ANIME_BIN", None)
    p5 = subprocess.Popen(
        [mpv_bin, "--no-config", "--vo=null", "--ao=null", "--keep-open=yes",
         "--sub-ass-override=force",
         f"--input-ipc-server={sock5}", f"--script={single_lua}",
         "--script-opts=uvu_plugin-debug_state=yes", plain],
        env=env_autodiscover, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        ipc5 = IpcClient(sock5)
        ipc5.wait_debug(lambda d: d.get("renderMode") == "sub-add" and d.get("danmakuCount") == 8, "single-file auto-discover sub-add")
        ov_active = ipc5.get_prop("sub-ass-override")
        assert ov_active in (False, "no"), f"expected Mode A sub-ass-override=no, got {ov_active!r}"
        ipc5.cmd("keypress", "D")
        ipc5.wait_debug(lambda d: d.get("renderMode") == "disabled", "Mode A disable restores sub-ass-override")
        ov_restored = ipc5.get_prop("sub-ass-override")
        assert ov_restored == "force", f"expected sub-ass-override restored to 'force', got {ov_restored!r}"
        ipc5.cmd("quit")
        ipc5.close()
        p5.wait(timeout=5)
        print("  PASS single-file --script auto-discovery + Mode A sub-ass-override=force save/restore")
    except Exception:
        p5.kill()
        out, _ = p5.communicate()
        print("mpv5 stdout/stderr:\n", out)
        raise

    # 6) M1A Dual-Plane E2E: 2 simultaneous real mpv windows + mpvhub studio Admin + Companion Plane
    mpvhub_bin = env_base["MPVHUB_BIN"]
    m1a_cfg_dir = os.path.join(td, f"mpv_cfg_{os.path.basename(mpv_bin)}")
    os.makedirs(os.path.join(m1a_cfg_dir, "script-opts"), exist_ok=True)
    m1a_rt_dir = os.path.join(td, f"m1a_rt_{os.getpid()}")
    os.makedirs(m1a_rt_dir, mode=0o700, exist_ok=True)

    env_m1a = env_base.copy()
    env_m1a["MPVHUB_RUNTIME_DIR"] = m1a_rt_dir
    env_m1a.pop("XDG_RUNTIME_DIR", None)

    # Also verify print-runtime-dir produces secure 0700 dir and lua auto-socket works
    rt_out = subprocess.check_output([env_base["UVU_ANIME_BIN"], "print-runtime-dir"], env=env_m1a, text=True).strip()
    assert rt_out == m1a_rt_dir, f"unexpected print-runtime-dir: {rt_out!r}"
    assert (os.stat(rt_out).st_mode & 0o077) == 0, "runtime dir must be 0700"

    sock6a = os.path.join(td, f"mpv6a_{os.getpid()}.sock")
    sock6b = os.path.join(td, f"mpv6b_{os.getpid()}.sock")
    p6a = subprocess.Popen(
        [mpv_bin, f"--config-dir={m1a_cfg_dir}", "--vo=null", "--ao=null", "--pause=yes", "--keep-open=yes",
         f"--input-ipc-server={sock6a}", f"--script={lua_script}",
         "--script-opts=uvu_plugin-debug_state=yes", plain],
        env=env_m1a, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    p6b = subprocess.Popen(
        [mpv_bin, f"--config-dir={m1a_cfg_dir}", "--vo=null", "--ao=null", "--pause=yes", "--keep-open=yes",
         f"--input-ipc-server={sock6b}", f"--script={lua_script}",
         "--script-opts=uvu_plugin-debug_state=yes", with_srt],
        env=env_m1a, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    p_studio = subprocess.Popen(
        [mpvhub_bin, "studio", "--no-browser", "--no-idle-exit",
         f"--mpv-config-dir={m1a_cfg_dir}", f"--runtime-dir={m1a_rt_dir}"],
        env=env_m1a, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )
    try:
        ipc6a = IpcClient(sock6a)
        ipc6b = IpcClient(sock6b)
        ipc6a.wait_debug(lambda d: d.get("danmakuCount") == 8, "multi-window mpv6a danmaku loaded")
        ipc6b.wait_debug(lambda d: d.get("danmakuCount") == 8, "multi-window mpv6b danmaku loaded")

        # Read studio listening line: "mpvhub studio listening: http://127.0.0.1:<port>/#token=<hex>"
        line = p_studio.stdout.readline().strip()
        m = re.search(r"http://(127\.0\.0\.1:\d+)/#token=([0-9a-fA-F]+)", line)
        assert m, f"unexpected mpvhub studio startup line: {line!r}"
        admin_host, bootstrap_token = m.group(1), m.group(2)

        def http_req(host, method, path, body=None, headers=None):
            conn = http.client.HTTPConnection(host, timeout=5)
            hdrs = dict(headers or {})
            payload = None
            if body is not None:
                payload = json.dumps(body).encode("utf-8")
                hdrs.setdefault("Content-Type", "application/json")
            conn.request(method, path, body=payload, headers=hdrs)
            resp = conn.getresponse()
            raw = resp.read()
            set_cookies = resp.headers.get_all("Set-Cookie") or []
            csp = resp.headers.get("Content-Security-Policy", "")
            cors = resp.headers.get("Access-Control-Allow-Origin", "")
            conn.close()
            return resp.status, raw, set_cookies, csp, cors

        # Anti-DNS-Rebinding check (localhost:<port> must be 403!)
        port_only = admin_host.split(":")[1]
        st, _, _, csp, cors = http_req(admin_host, "GET", "/api/auth/session", headers={"Host": f"localhost:{port_only}"})
        assert st == 403 and cors == "" and "frame-ancestors 'none'" in csp, f"DNS rebinding check failed: st={st}"

        # Exchange #token -> HttpOnly cookie + CSRF, then verify F5 GET /api/auth/session recovery
        st, raw, cookies, _, _ = http_req(admin_host, "POST", "/api/auth/exchange", {"token": bootstrap_token})
        assert st == 200 and cookies, f"admin exchange failed: {st} {raw}"
        admin_cookie = cookies[0].split(";", 1)[0]
        admin_csrf = json.loads(raw)["csrfToken"]
        st, raw, _, _, _ = http_req(admin_host, "GET", "/api/auth/session", headers={"Cookie": admin_cookie, "Sec-Fetch-Site": "same-origin"})
        assert st == 200 and json.loads(raw)["csrfToken"] == admin_csrf, "F5 session CSRF recovery failed"

        # Verify BOTH real mpv windows discovered via runtimehub (zero port clash!)
        # PLUS attach a SECOND independent L3 ext-v1 service (over TCP loopback + 64-hex secret)
        # to the SAME mpv window (p6a) to prove 1 mpv window mounts N concurrent L3 plugins cleanly!
        second_sec = "a" * 64
        second_started = int(time.time() * 1000)
        second_inst_id = "pyext01"

        class SecondExtHandler(BaseHTTPRequestHandler):
            def log_message(self, fmt, *args):
                pass
            def _auth_ok(self):
                return self.headers.get("Authorization") == f"Bearer {second_sec}"
            def _json(self, code, obj):
                data = json.dumps(obj).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)
            def do_GET(self):
                if not self._auth_ok():
                    self._json(401, {"code": "unauthorized", "error": "unauthorized"})
                    return
                if self.path == "/ext/v1/health":
                    self._json(200, {
                        "ok": True,
                        "protocolVersion": "ext-v1",
                        "instanceId": second_inst_id,
                        "startedAt": second_started,
                        "extensions": [{
                            "protocolVersion": "ext-v1",
                            "pluginId": "demo/second-ext",
                            "displayName": "Second Ext",
                            "capabilities": {"adminSchema": True, "companionManifest": True, "companionState": True},
                        }],
                    })
                elif self.path == "/ext/v1/admin/schema":
                    self._json(200, {
                        "protocolVersion": "ext-v1", "schemaVersion": 1,
                        "pluginId": "demo/second-ext", "displayName": "Second Ext",
                        "values": {"flag": True},
                        "groups": [{"id": "g", "label": "General"}],
                        "fields": [{"key": "flag", "group": "g", "label": "Flag", "type": "bool"}],
                    })
                elif self.path == "/ext/v1/companion/manifest":
                    self._json(200, {"protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": "demo/second-ext", "displayName": "Second Ext", "tabs": [{"id": "ctrl", "label": "Controls", "primitive": "controls", "toggles": [{"key": "flag", "onLabel": "On", "offLabel": "Off"}]}]})
                elif self.path == "/ext/v1/companion/state":
                    self._json(200, {"revision": 1, "state": {"flag": True}})
                else:
                    self._json(404, {"error": "not_found"})

        second_srv = QuietHTTPServer(("127.0.0.1", 0), SecondExtHandler)
        second_port = second_srv.server_address[1]
        threading.Thread(target=second_srv.serve_forever, daemon=True).start()
        second_reg_path = os.path.join(m1a_rt_dir, "instances", f"{second_inst_id}.json")
        with open(second_reg_path, "w", encoding="utf-8") as fh:
            json.dump({
                "instanceId": second_inst_id,
                "role": "extension",
                "pid": os.getpid(),
                "mpvPid": p6a.pid,
                "mpvSocket": sock6a,
                "mpvConfigDir": m1a_cfg_dir,
                "rpcNetwork": "tcp",
                "rpcAddr": f"127.0.0.1:{second_port}",
                "rpcSecret": second_sec,
                "startedAt": second_started,
            }, fh)
        os.chmod(second_reg_path, 0o600)

        st, raw, _, _, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_cookie})
        assert st == 200, f"list instances failed: {st}"
        insts = json.loads(raw)["instances"]
        assert len(insts) == 2, f"expected 2 live mpv windows, got {len(insts)}: {insts}"
        win_a = next((i for i in insts if i["mpvPid"] == p6a.pid), None)
        assert win_a is not None, f"missing window for mpv6a pid {p6a.pid}: {insts}"
        ext_ids_a = sorted(e["pluginId"] for e in win_a.get("extensions", []))
        assert ext_ids_a == ["demo/second-ext", "uvu/uvu-anime"], f"expected BOTH concurrent L3 extensions on window A, got {ext_ids_a}"
        inst_a = win_a["instanceId"]

        # Verify `mpvhub ext-check` passes against live running extensions!
        chk_out = subprocess.check_output(
            [mpvhub_bin, "ext-check", f"--runtime-dir={m1a_rt_dir}", "--json"],
            env=env_m1a, text=True,
        )
        chk_res = json.loads(chk_out)
        assert len(chk_res) >= 2 and all(r["ok"] for r in chk_res), f"ext-check failed: {chk_res}"

        # Verify flat JSON live danmaku tuning via generic ext-v1 proxy updates real mpv without touching disk!
        st, raw, _, _, _ = http_req(
            admin_host, "POST", f"/api/admin/ext/{inst_a}/uvu/uvu-anime/tune",
            {"danmakuOffsetSec": 2.5, "danmakuOpacity": 0.55},
            headers={"Cookie": admin_cookie, "X-CSRF-Token": admin_csrf},
        )
        assert st == 200, f"live tune failed: {st} {raw}"
        cfg_file = os.path.join(m1a_cfg_dir, "script-opts", "uvu_plugin.json")
        assert not os.path.exists(cfg_file), "live tune must NEVER write config file to disk!"

        # Save via Admin ext-v1 save -> validates via plugin RPC, writes uvu_plugin.json with 0600 mode, and reloads!
        st, raw, _, _, _ = http_req(
            admin_host, "GET", f"/api/admin/ext/{inst_a}/uvu/uvu-anime/schema",
            headers={"Cookie": admin_cookie},
        )
        assert st == 200, f"ext schema failed: {st}"
        schema_obj = json.loads(raw)
        assert schema_obj.get("protocolVersion") == "ext-v1" and schema_obj.get("schemaVersion") == 1
        assert "secretState" in schema_obj and "actions" in schema_obj and "statusItems" in schema_obj
        vals = schema_obj["values"]
        vals["danmakuOpacity"] = 0.62
        st, raw, _, _, _ = http_req(
            admin_host, "POST", f"/api/admin/ext/{inst_a}/uvu/uvu-anime/save",
            {"values": vals, "expectedRevision": schema_obj.get("fileRevision")},
            headers={"Cookie": admin_cookie, "X-CSRF-Token": admin_csrf},
        )
        assert st == 200 and os.path.isfile(cfg_file), f"ext save failed: {st} {raw}"
        save_resp = json.loads(raw)
        assert save_resp.get("reloadedCount", 0) >= 1, f"expected reloadedCount >= 1: {save_resp}"
        assert (os.stat(cfg_file).st_mode & 0o777) == 0o600, f"expected 0600 mode on secret config, got {oct(os.stat(cfg_file).st_mode)}"
        assert abs(json.load(open(cfg_file))["danmakuOpacity"] - 0.62) < 1e-6

        # Verify Admin action endpoint works
        st, raw, _, _, _ = http_req(
            admin_host, "POST", f"/api/admin/ext/{inst_a}/uvu/uvu-anime/action",
            {"actionId": "clear_cache"},
            headers={"Cookie": admin_cookie, "X-CSRF-Token": admin_csrf},
        )
        assert st == 200 and json.loads(raw).get("ok") is True, f"ext admin action failed: {st} {raw}"

        # Start Opt-in Companion Plane -> verify pure-Go SVG QR + pair + lazy Bangumi comments + route isolation
        st, raw, _, _, _ = http_req(
            admin_host, "POST", "/api/admin/companion/start", {},
            headers={"Cookie": admin_cookie, "X-CSRF-Token": admin_csrf},
        )
        assert st == 200, f"companion start failed: {st} {raw}"
        comp_info = json.loads(raw)
        comp_host = f"127.0.0.1:{comp_info['port']}"
        assert "<svg " in comp_info["pairing"]["qrSvg"]
        short_code = comp_info["pairing"]["shortCode"]

        # Verify Companion physically returns 404 on admin routes
        st, _, _, _, _ = http_req(comp_host, "GET", "/api/admin/status")
        assert st == 404, f"Companion must return 404 on /api/admin/status, got {st}"

        # Pair phone using 6-digit code
        st, raw, c_cookies, _, _ = http_req(comp_host, "POST", "/api/companion/pair", {"code": short_code})
        assert st == 200 and c_cookies, f"companion pair failed: {st} {raw}"
        comp_cookie = c_cookies[0].split(";", 1)[0]
        comp_csrf = json.loads(raw)["csrfToken"]

        # Verify Companion instances list strips all Admin private fields (configFile/configMode/adminSchema)!
        st, raw, _, _, _ = http_req(comp_host, "GET", "/api/companion/instances", headers={"Cookie": comp_cookie})
        assert st == 200 and len(json.loads(raw)["instances"]) == 2
        assert b"uvu_plugin.json" not in raw and b"adminSchema" not in raw and b"0600" not in raw, f"Companion leaked Admin metadata: {raw}"

        # Verify data-driven frozen ext-v1 Companion manifest (neutral 3-primitive contract: feed + browser + controls)
        st, raw, _, _, _ = http_req(
            comp_host, "GET", f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/companion/manifest",
            headers={"Cookie": comp_cookie},
        )
        assert st == 200, f"companion manifest failed: {st} {raw}"
        c_manifest = json.loads(raw)
        assert c_manifest.get("protocolVersion") == "ext-v1" and c_manifest.get("schemaVersion") == 1
        prims = {t["primitive"] for t in c_manifest.get("tabs", [])}
        assert prims == {"feed", "browser", "controls"}, f"unexpected primitives: {prims}"

        # Companion triggers lazy Bangumi comments & verifies string IDs + typed lowercase RichText AST
        comments_ready = None
        for _ in range(25):
            st, raw, _, _, _ = http_req(
                comp_host, "GET", f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/companion/comments",
                headers={"Cookie": comp_cookie},
            )
            assert st == 200, f"companion comments failed: {st} {raw}"
            obj = json.loads(raw)
            if obj.get("status") == "ready":
                comments_ready = obj
                break
            time.sleep(0.15)
        assert comments_ready and comments_ready["total"] == 2, f"lazy Bangumi comments did not reach ready: {comments_ready}"
        assert isinstance(comments_ready["items"][0]["id"], str), f"expected string ID in feed: {comments_ready['items'][0]}"
        first_nodes = comments_ready["items"][0]["body"]["nodes"]
        assert any(n.get("kind") == "styled" and n.get("style") == "masked" for n in first_nodes), f"unexpected RichText AST: {first_nodes}"

        # Verify Companion blocks /ext/v1/admin/reload with 403
        st, _, _, _, _ = http_req(
            comp_host, "POST", f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/admin/reload",
            {}, headers={"Cookie": comp_cookie, "X-CSRF-Token": comp_csrf},
        )
        assert st == 403, f"Companion must block /ext/v1/admin/reload with 403, got {st}"

        # Verify direct mpvSocket window /playback toggle works AND extension /ext/v1/companion/action works independently!
        st, raw, _, _, _ = http_req(
            comp_host, "POST", f"/api/companion/instances/{inst_a}/playback",
            {"action": "toggle_pause"}, headers={"Cookie": comp_cookie, "X-CSRF-Token": comp_csrf},
        )
        assert st == 200 and json.loads(raw)["paused"] is False
        st, raw, _, _, _ = http_req(
            comp_host, "POST", f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/companion/action",
            {"actionId": "offset_delta", "value": 0.5}, headers={"Cookie": comp_cookie, "X-CSRF-Token": comp_csrf},
        )
        assert st == 200 and json.loads(raw).get("ok") is True

        second_srv.shutdown()
        if os.path.exists(second_reg_path):
            os.remove(second_reg_path)

        ipc6a.cmd("quit")
        ipc6b.cmd("quit")
        ipc6a.close()
        ipc6b.close()
        p6a.wait(timeout=5)
        p6b.wait(timeout=5)
        p_studio.terminate()
        p_studio.wait(timeout=5)
        print("  PASS M1A multi-window real mpv + Studio ext-v1 + Companion QR/lazy Bangumi/isolation E2E")
    except Exception:
        p6a.kill()
        p6b.kill()
        p_studio.kill()
        raise

    # 7) M1B Real Vanilla mpv E2E: CLI Doctor, Dynamic Introspection, [default]+include after trailing [profile],
    #    DryRun rejecting invalid option despite mpv 0.37 EXIT=0, PropertyGuard rollback, and Snapshot rollback!
    m1b_cfg_dir = os.path.join(td, f"m1b_cfg_{os.path.basename(mpv_bin)}")
    m1b_rt_dir = os.path.join(td, f"m1b_rt_{os.getpid()}")
    os.makedirs(m1b_cfg_dir, exist_ok=True)
    os.makedirs(m1b_rt_dir, mode=0o700, exist_ok=True)
    # Seed multi-file include="~~/extra_user.conf" to prove DryRun maps sibling configs cleanly (P0-C2)!
    with open(os.path.join(m1b_cfg_dir, "extra_user.conf"), "w", encoding="utf-8") as fh:
        fh.write("keep-open=yes\n")
    orig_conf_text = "# User original mpv.conf\ninclude=\"~~/extra_user.conf\"\nprofile=gpu-hq\n\n[custom-profile]\ndeband=no\n"
    orig_conf_path = os.path.join(m1b_cfg_dir, "mpv.conf")
    with open(orig_conf_path, "w", encoding="utf-8") as fh:
        fh.write(orig_conf_text)

    # 7a. CLI `mpvhub doctor --json` must be zero-write and detect deprecated-gpu-hq
    doc_out = subprocess.check_output(
        [mpvhub_bin, "doctor", f"--mpv-config-dir={m1b_cfg_dir}", f"--mpv-bin={mpv_bin}", "--json"],
        env=env_base, text=True,
    )
    doc_json = json.loads(doc_out)
    assert any(f["id"] == "deprecated-gpu-hq" for f in doc_json["findings"]), f"Doctor missed deprecated-gpu-hq: {doc_json}"
    assert open(orig_conf_path, encoding="utf-8").read() == orig_conf_text, "Doctor must be strictly zero-write!"

    p_studio2 = subprocess.Popen(
        [mpvhub_bin, "studio", "--no-browser", "--no-idle-exit",
         f"--mpv-config-dir={m1b_cfg_dir}", f"--runtime-dir={m1b_rt_dir}"],
        env=env_base, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )
    p7 = None
    try:
        line2 = p_studio2.stdout.readline().strip()
        m2 = re.search(r"http://(127\.0\.0\.1:\d+)/#token=([0-9a-fA-F]+)", line2)
        assert m2, f"unexpected studio2 startup line: {line2!r}"
        h2, tok2 = m2.group(1), m2.group(2)

        def req2(method, path, body=None, headers=None):
            conn = http.client.HTTPConnection(h2, timeout=8)
            hdrs = dict(headers or {})
            payload = None
            if body is not None:
                payload = json.dumps(body).encode("utf-8")
                hdrs.setdefault("Content-Type", "application/json")
            conn.request(method, path, body=payload, headers=hdrs)
            resp = conn.getresponse()
            raw = resp.read()
            cookies = resp.headers.get_all("Set-Cookie") or []
            conn.close()
            return resp.status, raw, cookies

        st, raw, cks = req2("POST", "/api/auth/exchange", {"token": tok2})
        assert st == 200 and cks
        ck2 = cks[0].split(";", 1)[0]
        csrf2 = json.loads(raw)["csrfToken"]
        auth_h = {"Cookie": ck2, "X-CSRF-Token": csrf2}

        # 7b. Dynamic mpv --list-options introspection
        st, raw, _ = req2("GET", "/api/admin/env?q=deband", headers=auth_h)
        assert st == 200
        env_obj = json.loads(raw)
        assert env_obj["capabilities"]["optionCount"] > 200, f"expected >200 introspected options: {env_obj}"
        assert any(o["name"] == "deband" for o in env_obj["options"])

        # 7c. Dry-run MUST block invalid option with HTTP 422 (even when mpv 0.37 exits 0!)
        st, raw, _ = req2("GET", "/api/admin/mpvconf", headers=auth_h)
        assert st == 200
        conf_state = json.loads(raw)
        st, raw, _ = req2("POST", "/api/admin/mpvconf/commit", {
            "globalOptions": {"not-a-real-mpvhub-opt": "999"},
            "expectedMpvConfRevision": conf_state["mpvConfRevision"],
            "expectedManagedRevision": conf_state["managedRevision"],
        }, headers=auth_h)
        assert st == 422 and json.loads(raw)["dryRun"]["ok"] is False, f"expected 422 DryRun block, got {st} {raw}"

        # 7d. Commit valid options -> verify [default]+include takes effect inside REAL mpv despite trailing [custom-profile]!
        st, raw, _ = req2("POST", "/api/admin/mpvconf/commit", {
            "globalOptions": {"deband": "yes", "volume": "77"},
            "expectedMpvConfRevision": conf_state["mpvConfRevision"],
            "expectedManagedRevision": conf_state["managedRevision"],
            "reason": "e2e-m1b-test",
        }, headers=auth_h)
        assert st == 200, f"valid commit failed: {st} {raw}"
        commit_resp = json.loads(raw)
        snap_id = commit_resp["snapshot"]["id"]

        sock7 = os.path.join(td, f"mpv7_{os.getpid()}.sock")
        p7 = subprocess.Popen(
            [mpv_bin, f"--config-dir={m1b_cfg_dir}", "--load-scripts=no", "--vo=null", "--ao=null",
             "--pause=yes", "--keep-open=yes", f"--input-ipc-server={sock7}", plain],
            env=env_base, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        ipc7 = IpcClient(sock7)
        assert ipc7.get_prop("deband") is True, f"[default]+include failed to apply deband=yes inside real mpv! got {ipc7.get_prop('deband')!r}"
        assert abs(float(ipc7.get_prop("volume")) - 77.0) < 0.5, f"expected volume=77 from managed.mpv.conf, got {ipc7.get_prop('volume')!r}"

        # 7e. External PropertyGuard live preview applies brightness=15 and atomically rolls back to 0 without killing mpv!
        st, raw, _ = req2("POST", "/api/admin/preview/attach", {"mpvSocket": sock7}, headers=auth_h)
        assert st == 200, f"preview attach failed: {st} {raw}"
        st, raw, _ = req2("POST", "/api/admin/preview/apply", {"key": "brightness", "value": 15}, headers=auth_h)
        assert st == 200, f"preview apply failed: {st} {raw}"
        assert abs(float(ipc7.get_prop("brightness")) - 15.0) < 0.5
        st, raw, _ = req2("POST", "/api/admin/preview/stop", {"commit": False}, headers=auth_h)
        assert st == 200
        assert abs(float(ipc7.get_prop("brightness")) - 0.0) < 0.5, "PropertyGuard rollback did not restore brightness=0!"
        assert p7.poll() is None, "Stopping external preview must NEVER kill user's mpv process!"
        ipc7.cmd("quit")
        ipc7.close()
        p7.wait(timeout=5)
        p7 = None

        # 7f. Snapshot rollback restores original mpv.conf byte-for-byte and removes managed.mpv.conf
        st, raw, _ = req2("POST", "/api/admin/mpvconf/rollback", {"snapshotId": snap_id}, headers=auth_h)
        assert st == 200, f"rollback failed: {st} {raw}"
        assert open(orig_conf_path, encoding="utf-8").read() == orig_conf_text, "rollback did not restore original mpv.conf!"
        assert not os.path.exists(os.path.join(m1b_cfg_dir, ".mpvhub", "managed.mpv.conf"))

        p_studio2.terminate()
        p_studio2.wait(timeout=5)
        print("  PASS M1B Doctor + Introspection + [default]+include real mpv + DryRun + PropertyGuard + Snapshot rollback E2E")
    except Exception:
        if p7 is not None:
            p7.kill()
        p_studio2.kill()
        raise

    # 8) M2 Real Vanilla mpv Signed Marketplace E2E:
    #    mpvhub-regtool keygen + deterministic pack + Ed25519 sign/verify -> local HTTP signed registry ->
    #    Studio /api/admin/store/{index,plan,apply,script-opts} -> REAL mpv loads installed plugin & shader ->
    #    disable verified in real mpv -> uninstall preserves user-modified script-opts & restores input.conf cleanly!
    regtool_bin = env_base["MPVHUB_REGTOOL_BIN"]
    m2_root = os.path.join(td, f"m2_{os.path.basename(mpv_bin)}_{os.getpid()}")
    keys_dir = os.path.join(m2_root, "keys")
    reg_web = os.path.join(m2_root, "web")
    pkg1_src = os.path.join(m2_root, "src_hello")
    pkg2_src = os.path.join(m2_root, "src_shader")
    m2_cfg_dir = os.path.join(m2_root, "mpv_cfg")
    m2_rt_dir = os.path.join(m2_root, "rt")
    os.makedirs(os.path.join(pkg1_src, "scripts"), exist_ok=True)
    os.makedirs(os.path.join(pkg1_src, "script-opts"), exist_ok=True)
    os.makedirs(os.path.join(pkg2_src, "shaders"), exist_ok=True)
    os.makedirs(os.path.join(reg_web, "blobs"), exist_ok=True)
    os.makedirs(m2_cfg_dir, exist_ok=True)
    os.makedirs(m2_rt_dir, mode=0o700, exist_ok=True)

    # Seed user mpv.conf & input.conf (with uosc #menu: metadata that MUST survive install & uninstall!)
    orig_m2_mpvconf = "# M2 user mpv.conf\nkeep-open=yes\n"
    orig_m2_input = "SPACE cycle pause #! Playback > Pause\n#menu: User Custom Menu\n"
    with open(os.path.join(m2_cfg_dir, "mpv.conf"), "w", encoding="utf-8") as fh:
        fh.write(orig_m2_mpvconf)
    with open(os.path.join(m2_cfg_dir, "input.conf"), "w", encoding="utf-8") as fh:
        fh.write(orig_m2_input)

    # Author real Lua plugin & minimal valid GLSL shader
    with open(os.path.join(pkg1_src, "scripts", "hello_m2.lua"), "w", encoding="utf-8") as fh:
        fh.write(
            'local options = require("mp.options")\n'
            'local opts = {\n'
            '    -- Greeting message shown to IPC test\n'
            '    greeting = "hello",\n'
            '    accent_color = "#5FA8FF",\n'
            '    enabled = true,\n'
            '}\n'
            'options.read_options(opts, "hello_m2")\n'
            'mp.set_property("user-data/m2-plugin-greeting", opts.greeting)\n'
            'mp.set_property("user-data/m2-plugin-color", opts.accent_color)\n'
        )
    with open(os.path.join(pkg1_src, "script-opts", "hello_m2.conf"), "w", encoding="utf-8") as fh:
        fh.write("# User template comment\ngreeting=hello\naccent_color=#5FA8FF\nenabled=yes\n")
    with open(os.path.join(pkg2_src, "shaders", "m2_noop.glsl"), "w", encoding="utf-8") as fh:
        fh.write("//!HOOK MAIN\n//!BIND HOOKED\nvec4 hook() {\n    return HOOKED_tex(HOOKED_pos);\n}\n")

    # Keygen + deterministic reproducible pack (assert 2 packs have identical sha256!)
    subprocess.run([regtool_bin, "keygen", "--key-id", "e2e-k1", "--out-dir", keys_dir], check=True, stdout=subprocess.PIPE)
    pub_info = json.load(open(os.path.join(keys_dir, "e2e-k1.pub.json"), encoding="utf-8"))
    priv_path = os.path.join(keys_dir, "e2e-k1.key.hex")

    pkg1_tgz = os.path.join(reg_web, "blobs", "hello-m2.tar.gz")
    pkg1_tgz_dup = os.path.join(m2_root, "hello-m2-dup.tar.gz")
    pack1 = json.loads(subprocess.check_output([regtool_bin, "pack", "--src", pkg1_src, "--out", pkg1_tgz], text=True))
    pack1_dup = json.loads(subprocess.check_output([regtool_bin, "pack", "--src", pkg1_src, "--out", pkg1_tgz_dup], text=True))
    assert pack1["sha256"] == pack1_dup["sha256"], "mpvhub-regtool pack must be byte-for-byte reproducible!"

    pkg2_tgz = os.path.join(reg_web, "blobs", "test-shader.tar.gz")
    pack2 = json.loads(subprocess.check_output([regtool_bin, "pack", "--src", pkg2_src, "--out", pkg2_tgz], text=True))

    # Start local HTTP static server for signed registry
    class RegStaticHandler(BaseHTTPRequestHandler):
        def log_message(self, fmt, *args):
            pass

        def do_GET(self):
            rel = self.path.lstrip("/").split("?", 1)[0]
            fpath = os.path.abspath(os.path.join(reg_web, rel))
            if not fpath.startswith(os.path.abspath(reg_web) + os.sep) or not os.path.isfile(fpath):
                self.send_response(404)
                self.end_headers()
                return
            data = open(fpath, "rb").read()
            self.send_response(200)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    reg_srv = QuietHTTPServer(("127.0.0.1", 0), RegStaticHandler)
    reg_port = reg_srv.server_address[1]
    reg_thread = threading.Thread(target=reg_srv.serve_forever, daemon=True)
    reg_thread.start()

    raw_idx_path = os.path.join(m2_root, "raw-index.json")
    raw_idx = {
        "formatVersion": 1,
        "serial": 5,
        "packages": [
            {
                "schemaVersion": 1,
                "id": "demo/hello-m2",
                "name": "Hello M2",
                "summary": "Real mpv M2 E2E test plugin",
                "category": "script",
                "version": "1.0.0",
                "scriptOptsName": "hello_m2",
                "capabilities": pack1["riskReport"]["capabilities"],
                "mpvConfPatches": {"volume": "68"},
                "inputBindings": [{"key": "Alt+h", "command": "show-text hello-m2", "comment": "m2 demo"}],
                "artifacts": [{
                    "os": "any",
                    "arch": "any",
                    "url": f"http://127.0.0.1:{reg_port}/blobs/hello-m2.tar.gz",
                    "mirrorPath": "blobs/hello-m2.tar.gz",
                    "sha256": pack1["sha256"],
                    "size": pack1["size"],
                    "format": "tar.gz",
                }],
            },
            {
                "schemaVersion": 1,
                "id": "demo/test-shader",
                "name": "Noop Shader",
                "summary": "Minimal valid GLSL test shader",
                "category": "shader",
                "version": "1.0.0",
                "capabilities": pack2["riskReport"]["capabilities"],
                "shaders": [{"path": "~~/shaders/m2_noop.glsl", "stage": "luma-upscale", "order": 10}],
                "artifacts": [{
                    "os": "any",
                    "arch": "any",
                    "url": f"http://127.0.0.1:{reg_port}/blobs/test-shader.tar.gz",
                    "mirrorPath": "blobs/test-shader.tar.gz",
                    "sha256": pack2["sha256"],
                    "size": pack2["size"],
                    "format": "tar.gz",
                }],
            },
        ],
        "recipes": [
            {
                "id": "m2-e2e-recipe",
                "name": "M2 E2E Recipe",
                "description": "Installs demo plugin and shader atomically",
                "packages": ["demo/hello-m2", "demo/test-shader"],
                "options": {"deband": "yes"},
            },
        ],
    }
    with open(raw_idx_path, "w", encoding="utf-8") as fh:
        json.dump(raw_idx, fh)

    env_m2 = env_base.copy()
    env_m2["MPVHUB_REGISTRY_URL"] = f"http://127.0.0.1:{reg_port}"
    env_m2["MPVHUB_REGISTRY_PUBKEY"] = f"e2e-k1:{pub_info['publicKeyHex']}"
    env_m2["MPVHUB_REGISTRY_ALLOW_LOOPBACK"] = "1"

    subprocess.run(
        [regtool_bin, "build-index", "--input", raw_idx_path, "--out-dir", reg_web,
         "--serial", "5", "--ttl-days", "14", "--key", f"e2e-k1:{priv_path}"],
        env=env_m2, check=True, stdout=subprocess.PIPE,
    )
    subprocess.run(
        [regtool_bin, "verify", "--dir", reg_web, "--min-serial", "5",
         "--pubkey", os.path.join(keys_dir, "e2e-k1.pub.json")],
        env=env_m2, check=True, stdout=subprocess.PIPE,
    )

    p_studio3 = subprocess.Popen(
        [mpvhub_bin, "studio", "--no-browser", "--no-idle-exit",
         f"--mpv-config-dir={m2_cfg_dir}", f"--runtime-dir={m2_rt_dir}"],
        env=env_m2, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )
    p8 = None
    try:
        line3 = p_studio3.stdout.readline().strip()
        m3 = re.search(r"http://(127\.0\.0\.1:\d+)/#token=([0-9a-fA-F]+)", line3)
        assert m3, f"unexpected studio3 startup line: {line3!r}"
        h3, tok3 = m3.group(1), m3.group(2)

        def req3(method, path, body=None, headers=None):
            conn = http.client.HTTPConnection(h3, timeout=10)
            hdrs = dict(headers or {})
            payload = None
            if body is not None:
                payload = json.dumps(body).encode("utf-8")
                hdrs.setdefault("Content-Type", "application/json")
            conn.request(method, path, body=payload, headers=hdrs)
            resp = conn.getresponse()
            raw = resp.read()
            cookies = resp.headers.get_all("Set-Cookie") or []
            conn.close()
            return resp.status, raw, cookies

        st, raw, cks = req3("POST", "/api/auth/exchange", {"token": tok3})
        assert st == 200 and cks
        ck3 = cks[0].split(";", 1)[0]
        csrf3 = json.loads(raw)["csrfToken"]
        auth3 = {"Cookie": ck3, "X-CSRF-Token": csrf3}

        # 8a. Fetch & verify signed index via Studio API
        st, raw, _ = req3("GET", "/api/admin/store/index", headers=auth3)
        assert st == 200
        idx_resp = json.loads(raw)
        assert idx_resp["verifiedKeyId"] == "e2e-k1" and not idx_resp["previewOnly"] and not idx_resp["expired"], f"unexpected store index: {idx_resp}"

        # 8b. Plan & Apply recipe atomically (installs plugin + shader + managed.mpv.conf + input.conf + DryRun + shader exists check)
        st, raw, _ = req3("POST", "/api/admin/store/plan", {"recipeId": "m2-e2e-recipe"}, headers=auth3)
        assert st == 200
        plan_resp = json.loads(raw)
        assert len(plan_resp["plan"]["actions"]) == 2 and "glsl-shaders-append" in plan_resp["managedDiff"] and "Alt+h" in plan_resp.get("inputConfDiff", ""), f"unexpected plan diffs: {plan_resp}"

        st, raw, _ = req3("POST", "/api/admin/store/apply", {"recipeId": "m2-e2e-recipe"}, headers=auth3)
        assert st == 200, f"M2 recipe apply failed: {st} {raw}"
        assert os.path.isfile(os.path.join(m2_cfg_dir, "scripts", "hello_m2.lua"))
        assert os.path.isfile(os.path.join(m2_cfg_dir, "shaders", "m2_noop.glsl"))
        input_after_install = open(os.path.join(m2_cfg_dir, "input.conf"), encoding="utf-8").read()
        assert "#menu: User Custom Menu" in input_after_install and "Alt+h show-text hello-m2" in input_after_install

        # 8c. L1 script-opts discovery & line-preserving update (preserving #RRGGBB and comments!)
        st, raw, _ = req3("GET", "/api/admin/store/script-opts?packageId=demo/hello-m2", headers=auth3)
        assert st == 200
        opt_form = json.loads(raw)
        field_types = {f["key"]: f["type"] for f in opt_form["fields"]}
        assert field_types.get("accent_color") == "color" and field_types.get("enabled") == "bool", f"unexpected L1 fields: {opt_form}"

        st, raw, _ = req3("POST", "/api/admin/store/script-opts", {
            "packageId": "demo/hello-m2",
            "scriptOptsName": "hello_m2",
            "updates": {"greeting": "mpvhub-e2e-ok", "accent_color": "#FF3366"},
            "expectedRevision": opt_form["fileRevision"],
        }, headers=auth3)
        assert st == 200, f"script-opts save failed: {st} {raw}"
        opt_disk = open(os.path.join(m2_cfg_dir, "script-opts", "hello_m2.conf"), encoding="utf-8").read()
        assert "# User template comment" in opt_disk and "accent_color=#FF3366" in opt_disk

        # 8d. Launch REAL vanilla mpv with installed config dir -> verify plugin, updated script-opts & mpv.conf patch!
        sock8 = os.path.join(td, f"mpv8_{os.getpid()}.sock")
        p8 = subprocess.Popen(
            [mpv_bin, f"--config-dir={m2_cfg_dir}", "--vo=null", "--ao=null",
             "--pause=yes", "--keep-open=yes", f"--input-ipc-server={sock8}", plain],
            env=env_m2, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        ipc8 = IpcClient(sock8)
        deadline = time.time() + 5.0
        greet = None
        while time.time() < deadline:
            greet = ipc8.get_prop("user-data/m2-plugin-greeting")
            if greet == "mpvhub-e2e-ok":
                break
            time.sleep(0.1)
        assert greet == "mpvhub-e2e-ok", f"real mpv did not run installed M2 plugin with updated script-opts: got {greet!r}"
        assert ipc8.get_prop("user-data/m2-plugin-color") == "#FF3366"
        assert abs(float(ipc8.get_prop("volume")) - 68.0) < 0.5
        ipc8.cmd("quit")
        ipc8.close()
        p8.wait(timeout=5)
        p8 = None

        # 8e. Disable demo/hello-m2 via ChangePlan (/plan + /apply) -> real mpv no longer loads it!
        st, raw, _ = req3("POST", "/api/admin/store/plan", {"togglePackageId": "demo/hello-m2", "toggleEnabled": False}, headers=auth3)
        assert st == 200, f"toggle plan failed: {st} {raw}"
        st, raw, _ = req3("POST", "/api/admin/store/apply", {"togglePackageId": "demo/hello-m2", "toggleEnabled": False}, headers=auth3)
        assert st == 200, f"toggle apply disable failed: {st} {raw}"
        assert not os.path.exists(os.path.join(m2_cfg_dir, "scripts", "hello_m2.lua"))
        sock8b = os.path.join(td, f"mpv8b_{os.getpid()}.sock")
        p8 = subprocess.Popen(
            [mpv_bin, f"--config-dir={m2_cfg_dir}", "--vo=null", "--ao=null",
             "--pause=yes", "--keep-open=yes", f"--input-ipc-server={sock8b}", plain],
            env=env_m2, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        ipc8b = IpcClient(sock8b)
        time.sleep(0.3)
        assert ipc8b.get_prop("user-data/m2-plugin-greeting") is None, "disabled plugin should not be loaded by real mpv!"
        ipc8b.cmd("quit")
        ipc8b.close()
        p8.wait(timeout=5)
        p8 = None

        # 8f. Uninstall both packages -> user-modified script-opts preserved, scripts/shaders removed, input.conf clean!
        for rem_id in ("demo/hello-m2", "demo/test-shader"):
            st, raw, _ = req3("POST", "/api/admin/store/apply", {"removePackageId": rem_id}, headers=auth3)
            assert st == 200, f"remove {rem_id} failed: {st} {raw}"
        assert not os.path.exists(os.path.join(m2_cfg_dir, "scripts", "hello_m2.lua"))
        assert not os.path.exists(os.path.join(m2_cfg_dir, "shaders", "m2_noop.glsl"))
        assert os.path.isfile(os.path.join(m2_cfg_dir, "script-opts", "hello_m2.conf")), "user-modified script-opts must be preserved on uninstall!"
        assert open(os.path.join(m2_cfg_dir, "input.conf"), encoding="utf-8").read() == orig_m2_input, "input.conf must cleanly restore after uninstall!"

        cli_list = json.loads(subprocess.check_output([mpvhub_bin, "list", f"--mpv-config-dir={m2_cfg_dir}", "--json"], env=env_m2, text=True))
        assert len(cli_list["packages"]) == 0, f"expected 0 installed packages after uninstall, got {cli_list}"

        # 8g. CLI `mpvhub-regtool lint` + `mpvhub install --local` DX check
        local_manifest = os.path.join(m2_root, "hello-m2.manifest.json")
        src_pkg0 = {k: v for k, v in raw_idx["packages"][0].items() if k not in ("capabilities", "scanFindings")}
        with open(local_manifest, "w", encoding="utf-8") as fh:
            json.dump(src_pkg0, fh)
        subprocess.run([regtool_bin, "lint", "--draft", local_manifest], env=env_m2, check=True, stdout=subprocess.PIPE)
        subprocess.run([regtool_bin, "lint", "--draft", pkg1_src], env=env_m2, check=True, stdout=subprocess.PIPE)
        local_cfg = os.path.join(m2_root, "local_cfg")
        os.makedirs(local_cfg, exist_ok=True)
        subprocess.run(
            [mpvhub_bin, "install", "--local", f"--mpv-config-dir={local_cfg}", f"--mpv-bin={mpv_bin}", local_manifest, pkg1_tgz],
            env=env_m2, check=True, stdout=subprocess.PIPE,
        )
        assert os.path.isfile(os.path.join(local_cfg, "scripts", "hello_m2.lua")), "install --local did not install hello_m2.lua"

        p_studio3.terminate()
        p_studio3.wait(timeout=5)
        print("  PASS M2 regtool signed index + Store API + L1 script-opts + real mpv plugin/shader load + disable/uninstall E2E")
    except Exception:
        if p8 is not None:
            p8.kill()
        p_studio3.kill()
        raise
    finally:
        reg_srv.shutdown()


def resolve_mpv_bins(cli_bins):
    raw = []
    if cli_bins:
        for item in cli_bins:
            raw.extend(part.strip() for part in item.split(",") if part.strip())
    elif os.environ.get("UVU_MPV_BINS"):
        raw.extend(part.strip() for part in os.environ["UVU_MPV_BINS"].split(",") if part.strip())
    else:
        found = shutil.which("mpv")
        if not found:
            raise RuntimeError("No 'mpv' binary found in PATH; pass --mpv-bins or set UVU_MPV_BINS")
        raw.append(found)

    resolved = []
    for cand in raw:
        path = shutil.which(cand) if os.sep not in cand else cand
        if not path or not os.path.isfile(path):
            raise RuntimeError(f"Expected mpv binary not found: {cand}")
        if path not in resolved:
            resolved.append(path)
    return resolved


def main():
    parser = argparse.ArgumentParser(description="Portable vanilla mpv integration test suite")
    parser.add_argument(
        "--mpv-bins",
        action="append",
        help="Comma-separated or repeated mpv binary paths (default: UVU_MPV_BINS or shutil.which('mpv'))",
    )
    args = parser.parse_args()

    if not shutil.which("ffmpeg"):
        raise RuntimeError("ffmpeg not found in PATH; required to synthesize test streams")

    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    lua_script = os.path.join(root, "plugins", "uvu-anime", "uvu_plugin.lua")
    mpv_bins = resolve_mpv_bins(args.mpv_bins)

    srv = QuietHTTPServer(("127.0.0.1", 0), MockHandler)
    port = srv.server_address[1]
    t = threading.Thread(target=srv.serve_forever, daemon=True)
    t.start()

    try:
        with tempfile.TemporaryDirectory() as td:
            env_anime = os.environ.get("UVU_ANIME_BIN", "").strip()
            if env_anime:
                assert os.path.isfile(env_anime), f"UVU_ANIME_BIN does not exist: {env_anime}"
                anime_bin = env_anime
            else:
                anime_bin = os.path.join(td, "uvu-anime")
                subprocess.run(["go", "build", "-o", anime_bin, "./plugins/uvu-anime/cmd/uvu-anime"], cwd=root, check=True)

            env_hub = os.environ.get("MPVHUB_BIN", "").strip()
            if env_hub:
                assert os.path.isfile(env_hub), f"MPVHUB_BIN does not exist: {env_hub}"
                hub_bin = env_hub
            else:
                hub_bin = os.path.join(td, "mpvhub")
                subprocess.run(["go", "build", "-o", hub_bin, "./cmd/mpvhub"], cwd=root, check=True)

            regtool_bin = os.path.join(td, "mpvhub-regtool")
            subprocess.run(["go", "build", "-o", regtool_bin, "./cmd/mpvhub-regtool"], cwd=root, check=True)

            videos = synthesize_videos(td)
            runtime_dir = os.path.join(td, "xdg-runtime")
            cache_dir = os.path.join(td, "cache")
            os.makedirs(runtime_dir, mode=0o700, exist_ok=True)
            os.makedirs(cache_dir, exist_ok=True)

            env = os.environ.copy()
            env["XDG_RUNTIME_DIR"] = runtime_dir
            env["UVU_CACHE_DIR"] = cache_dir
            env["UVU_ANIME_BIN"] = anime_bin
            env["MPVHUB_BIN"] = hub_bin
            env["MPVHUB_REGTOOL_BIN"] = regtool_bin
            env["UVU_DANDANPLAY_BASE_URL"] = f"http://127.0.0.1:{port}"
            env["UVU_BANGUMI_BASE_URL"] = f"http://127.0.0.1:{port}"
            env["UVU_BANGUMI_NEXT_URL"] = f"http://127.0.0.1:{port}/p1"
            env["UVU_PROMPT_CMD"] = "echo 葬送的芙莉莲"

            for mpv_bin in mpv_bins:
                run_suite_for_mpv(mpv_bin, lua_script, env, videos, td)
        print(f"ALL VANILLA MPV INTEGRATION TESTS PASSED ON {len(mpv_bins)} BINARY/BINARIES!")
    finally:
        srv.shutdown()


if __name__ == "__main__":
    main()
