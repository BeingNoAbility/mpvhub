"""Real-mpv E2E coverage for the 6 core Lua L2 plugins.

Covers: smart-pause, stream-reload, auto-crop, hold-speed, night-audio, sleep-timer.
All synchronization uses IPC property / deadline polling (zero bare `time.sleep` waits).
"""

import json
import os
import re
import shutil
import subprocess
import threading
from http.server import BaseHTTPRequestHandler

from mpv_e2e_harness import (
    IpcClient,
    ThreadingQuietHTTPServer,
    assert_stays,
    read_text,
    stop_proc,
    wait_until,
)


def _parse_byte_range(rng_header, total: int) -> tuple[int, int, int]:
    start, end, status = 0, total - 1, 200
    if rng_header:
        m = re.match(r"bytes=(\d+)-(\d*)", rng_header)
        if m:
            start = int(m.group(1))
            if m.group(2):
                end = min(total - 1, int(m.group(2)))
            status = 206
    return start, end, status


def make_fault_range_handler(stream_bytes: bytes, state: dict):
    total = len(stream_bytes)

    class FaultRangeHandler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, *_):
            pass

        def _send_simple(self, code: int, body: bytes):
            self.send_response(code)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Connection", "close")
            self.end_headers()
            if body:
                self.wfile.write(body)

        def _serve_resume(self):
            rng = self.headers.get("Range")
            with state["lock"]:
                if not rng or rng.startswith("bytes=0-"):
                    state["resume_reqs"] += 1
                req_num = state["resume_reqs"]

            # Retry #1 fails with 503 BEFORE file-loaded to prove saved_resume_pos survives multi-retry.
            if req_num == 2:
                self._send_simple(503, b"temporary 503")
                return

            start, end, status = _parse_byte_range(rng, total)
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
                    cutoff = min(end + 1, int(total * 0.25))
                    if start < cutoff:
                        self.wfile.write(stream_bytes[start:cutoff])
                        self.wfile.flush()
                    return
                self.wfile.write(stream_bytes[start : end + 1])
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError):
                pass

        def do_GET(self):
            if self.path == "/always-fail.mp4":
                with state["lock"]:
                    state["fail_reqs"] += 1
                self._send_simple(503, b"service unavailable")
                return
            if self.path != "/resume.mp4":
                self._send_simple(404, b"")
                return
            self._serve_resume()

    return FaultRangeHandler


def _install_six_lua_plugins(mpv_bin, mpvhub_bin, regtool_bin, root, td) -> str:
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
            [
                mpvhub_bin,
                "install",
                "--local",
                f"--mpv-config-dir={lua6_cfg}",
                f"--mpv-bin={mpv_bin}",
                mpath,
                tgz,
            ],
            check=True,
            stdout=subprocess.PIPE,
        )

    lua6_inp = read_text(os.path.join(lua6_cfg, "input.conf"))
    for expected in (
        "Alt+m script-message mpvhub-smart-pause-toggle",
        "Alt+r script-message mpvhub-stream-reload-now",
        "Alt+c script-message mpvhub-auto-crop-toggle",
        "Alt+RIGHT script-binding hold_speed/hold",
        "Alt+a script-message mpvhub-night-audio-cycle",
        "Alt+t script-message mpvhub-sleep-timer-cycle",
        "Alt+x script-message mpvhub-sleep-timer-cancel",
    ):
        assert expected in lua6_inp, (
            f"Missing managed binding {expected!r} in lua6_cfg/input.conf:\n{lua6_inp}"
        )
    return lua6_cfg


def _test_smart_pause(mpv_bin, lua6_cfg, td, media, env):
    sock_sp = os.path.join(td, "mpv_smart_pause.sock")
    p_sp = subprocess.Popen(
        [
            mpv_bin,
            f"--config-dir={lua6_cfg}",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            "--script-opts=smart_pause-resume_delay_ms=100",
            f"--input-ipc-server={sock_sp}",
            media["letterbox_mkv"],
        ],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    try:
        ipc = IpcClient(sock_sp)
        ipc.wait_prop("user-data/mpvhub-smart-pause-enabled", lambda v: v == "yes", "smart-pause enabled")
        ipc.wait_prop("pause", lambda v: v is False, "smart-pause initial playing")
        ipc.wait_prop(
            "time-pos", lambda v: v is not None and float(v) >= 0.15, "smart-pause playback started"
        )

        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop("pause", lambda v: v is True, "smart-pause paused on minimize")
        ipc.wait_prop(
            "user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "yes", "smart-pause auto_paused=yes"
        )
        ipc.cmd("set_property", "window-minimized", False)
        ipc.wait_prop("pause", lambda v: v is False, "smart-pause auto-resumed on restore")
        ipc.wait_prop(
            "user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "no", "smart-pause auto_paused cleared"
        )

        # Manual pause before minimize -> restore MUST NOT override user pause.
        ipc.cmd("set_property", "pause", True)
        ipc.wait_prop("pause", lambda v: v is True, "manual pause")
        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop("window-minimized", lambda v: v is True, "window minimized while manually paused")
        ipc.assert_prop_stays(
            "user-data/mpvhub-smart-pause-auto-paused",
            lambda v: v == "no",
            0.25,
            "manual pause not marked auto_paused",
        )
        ipc.cmd("set_property", "window-minimized", False)
        ipc.wait_prop("window-minimized", lambda v: v is False, "window restored after manual pause")
        ipc.assert_prop_stays(
            "pause", lambda v: v is True, 0.35, "smart-pause preserved manual pause on restore"
        )

        # Manual unpause while minimized invalidates auto_paused ownership.
        ipc.cmd("set_property", "pause", False)
        ipc.wait_prop("pause", lambda v: v is False, "resumed before minimize")
        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop("user-data/mpvhub-smart-pause-auto-paused", lambda v: v == "yes", "re-auto-paused")
        ipc.cmd("set_property", "pause", False)
        ipc.wait_prop(
            "user-data/mpvhub-smart-pause-auto-paused",
            lambda v: v == "no",
            "manual unpause cleared auto_paused",
        )
        ipc.cmd("set_property", "window-minimized", False)
        assert ipc.get_prop("pause") is False

        ipc.cmd("quit")
        ipc.close()
        p_sp.wait(timeout=6)
        p_sp = None
        print("  PASS [6a] smart-pause (minimize/restore auto-resume + manual pause/unpause override)")
    finally:
        stop_proc(p_sp)


def _wait_file_playing(ipc, label: str, width: int = 320):
    ipc.wait_prop("video-params/w", lambda v: v == width, f"{label} video params ready")
    ipc.wait_prop("core-idle", lambda v: v is False, f"{label} playback active")


def _wait_auto_crop_ready(ipc, label: str):
    _wait_file_playing(ipc, label)
    ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", f"{label} auto-crop idle")


def _verify_auto_crop_user_preservation(ipc, media, has_video_crop: bool, vf_by_label):
    if has_video_crop:
        # User crop preservation across start-file + restoring user prior crop.
        ipc.cmd("set_property", "video-crop", "200x100+10+10")
        ipc.wait_prop("video-crop", lambda v: v == "200x100+10+10", "user custom crop set")
        ipc.cmd("loadfile", media["base_clip"], "replace")
        ipc.wait_prop(
            "path", lambda v: isinstance(v, str) and "base_6s.mkv" in v, "switched file with user crop"
        )
        _wait_auto_crop_ready(ipc, "base_clip")
        ipc.assert_prop_stays(
            "video-crop", lambda v: v == "200x100+10+10", 0.25, "user video-crop preserved on start-file"
        )

        ipc.cmd("loadfile", media["letterbox_mkv"], "replace")
        ipc.wait_prop(
            "path", lambda v: isinstance(v, str) and "letterbox_15s_av.mkv" in v, "reloaded letterbox"
        )
        _wait_auto_crop_ready(ipc, "reloaded letterbox")
        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop(
            "user-data/mpvhub-auto-crop-state",
            lambda v: v == "cropped",
            "cropped over user crop",
            timeout=6.0,
        )
        assert ipc.get_prop("video-crop") == "320x120+0+30"
        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "restored user prior crop")
        assert ipc.get_prop("video-crop") == "200x100+10+10"
        return

    # mpv 0.37-0.39 fallback: verify user vf preservation and file-switch cleanup.
    ipc.cmd("vf", "add", "@user_noop:lavfi=[null]")
    _wait_auto_crop_ready(ipc, "letterbox with user vf")
    ipc.cmd("keypress", "Alt+c")
    ipc.wait_prop(
        "user-data/mpvhub-auto-crop-state",
        lambda v: v == "cropped",
        "re-cropped with user vf present",
        timeout=6.0,
    )
    lbls = vf_by_label()
    assert "mpvhub_auto_crop_apply" in lbls and "user_noop" in lbls
    ipc.cmd("loadfile", media["base_clip"], "replace")
    ipc.wait_prop("path", lambda v: isinstance(v, str) and "base_6s.mkv" in v, "switched file on lavfi crop")
    _wait_auto_crop_ready(ipc, "base_clip after lavfi crop")
    lbls = vf_by_label()
    assert "mpvhub_auto_crop_apply" not in lbls and "user_noop" in lbls
    ipc.cmd("vf", "remove", "@user_noop")


def _test_auto_crop(mpv_bin, lua6_cfg, td, media, env):
    sock_ac = os.path.join(td, "mpv_auto_crop.sock")
    p_ac = subprocess.Popen(
        [
            mpv_bin,
            f"--config-dir={lua6_cfg}",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            "--script-opts=auto_crop-detect_seconds=0.6,auto_crop-auto_detect=no",
            f"--input-ipc-server={sock_ac}",
            media["letterbox_mkv"],
        ],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    try:
        ipc = IpcClient(sock_ac)
        _wait_auto_crop_ready(ipc, "letterbox")
        has_video_crop = ipc.get_prop("option-info/video-crop") is not None

        def vf_by_label():
            vf = ipc.get_prop("vf") or []
            return {f.get("label"): f for f in vf if isinstance(f, dict) and f.get("label")}

        # Paused guard: must NOT start scan while paused.
        ipc.cmd("set_property", "pause", True)
        ipc.wait_prop("pause", lambda v: v is True, "paused for auto-crop guard")
        ipc.cmd("keypress", "Alt+c")
        ipc.assert_prop_stays(
            "user-data/mpvhub-auto-crop-state",
            lambda v: v == "idle",
            0.35,
            "auto-crop stayed idle while paused",
        )
        if has_video_crop:
            assert ipc.get_prop("video-crop") in ("", None), (
                f"auto-crop modified crop while paused: {ipc.get_prop('video-crop')!r}"
            )
        else:
            assert "mpvhub_auto_crop_apply" not in vf_by_label()

        # Unpause -> 21:9 letterbox crop detects 320x120+0+30 and cleans up @mpvhub_auto_crop_detect.
        ipc.cmd("set_property", "pause", False)
        ipc.wait_prop("pause", lambda v: v is False, "unpaused for auto-crop scan")
        _wait_auto_crop_ready(ipc, "unpaused letterbox")
        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop(
            "user-data/mpvhub-auto-crop-state",
            lambda v: v == "cropped",
            "auto-crop applied 21:9 crop",
            timeout=6.0,
        )
        assert ipc.get_prop("user-data/mpvhub-auto-crop-geometry") == "320x120+0+30"
        lbls = vf_by_label()
        assert "mpvhub_auto_crop_detect" not in lbls, f"cropdetect filter leaked: {lbls}"
        if has_video_crop:
            assert ipc.get_prop("video-crop") == "320x120+0+30"
            assert "mpvhub_auto_crop_apply" not in lbls
        else:
            assert "mpvhub_auto_crop_apply" in lbls, f"missing lavfi crop fallback filter: {lbls}"
            assert "crop=320:120:0:30" in str(lbls["mpvhub_auto_crop_apply"])

        ipc.cmd("keypress", "Alt+c")
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "auto-crop restored")
        if has_video_crop:
            assert ipc.get_prop("video-crop") in ("", None)
        else:
            assert "mpvhub_auto_crop_apply" not in vf_by_label()

        _verify_auto_crop_user_preservation(ipc, media, has_video_crop, vf_by_label)

        ipc.cmd("quit")
        ipc.close()
        p_ac.wait(timeout=6)
        p_ac = None
        mode_desc = "video-crop" if has_video_crop else "lavfi crop fallback"
        print(f"  PASS [6b] auto-crop (21:9 letterbox {mode_desc} + paused guard + user state preservation)")
    finally:
        stop_proc(p_ac)


def _test_night_audio(mpv_bin, lua6_cfg, td, media, env):
    sock_na = os.path.join(td, "mpv_night_audio.sock")
    p_na = subprocess.Popen(
        [
            mpv_bin,
            f"--config-dir={lua6_cfg}",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            "--af=@user_vol:lavfi=[volume=1.0]",
            f"--input-ipc-server={sock_na}",
            media["letterbox_mkv"],
        ],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    try:
        ipc = IpcClient(sock_na)
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "off", "night-audio initial off")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == ""

        def af_labels():
            af = ipc.get_prop("af") or []
            return {f.get("label"): f for f in af if isinstance(f, dict) and f.get("label")}

        assert "user_vol" in af_labels() and "mpvhub_night_audio" not in af_labels()

        ipc.cmd("keypress", "Alt+a")
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "night", "night-audio mode=night")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == "@mpvhub_night_audio"
        lbls = af_labels()
        assert (
            "mpvhub_night_audio" in lbls
            and "user_vol" in lbls
            and "acompressor" in str(lbls["mpvhub_night_audio"])
        )

        ipc.cmd("keypress", "Alt+a")
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "voice", "night-audio mode=voice")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == "@mpvhub_night_audio"
        lbls = af_labels()
        assert (
            "mpvhub_night_audio" in lbls
            and "user_vol" in lbls
            and "equalizer" in str(lbls["mpvhub_night_audio"])
        )

        ipc.cmd("keypress", "Alt+Shift+a")
        ipc.wait_prop("user-data/mpvhub-night-audio-mode", lambda v: v == "off", "night-audio disabled")
        assert ipc.get_prop("user-data/mpvhub-night-audio-filter") == ""
        lbls = af_labels()
        assert "mpvhub_night_audio" not in lbls and "user_vol" in lbls

        ipc.cmd("quit")
        ipc.close()
        p_na.wait(timeout=6)
        p_na = None
        print("  PASS [6c] night-audio (night/voice @mpvhub_night_audio attach/remove + user af preserved)")
    finally:
        stop_proc(p_na)


def _test_hold_speed(mpv_bin, lua6_cfg, td, media, env):
    installed_hs = os.path.join(lua6_cfg, "scripts", "hold_speed.lua")
    assert os.path.isfile(installed_hs), f"Missing installed hold_speed.lua at {installed_hs}"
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
        [
            mpv_bin,
            "--no-config",
            f"--input-conf={os.path.join(lua6_cfg, 'input.conf')}",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            f"--script={hs_harness}",
            "--script-opts=hold_speed-hold_threshold_ms=100",
            f"--input-ipc-server={sock_hs}",
            media["letterbox_mkv"],
        ],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    try:
        ipc = IpcClient(sock_hs)
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed ready")
        obs_cnt = int(ipc.get_prop("user-data/test-hs-focused-observers") or "0")
        assert obs_cnt >= 1, f"hold_speed.lua did not register a 'focused' observer! count={obs_cnt}"

        ipc.cmd("keydown", "Alt+RIGHT")
        ipc.wait_prop("user-data/mpvhub-hold-speed-active", lambda v: v == "yes", "hold-speed boost active")
        ipc.wait_prop("speed", lambda v: v is not None and abs(float(v) - 2.0) < 0.05, "hold-speed speed=2.0")
        ipc.cmd("keyup", "Alt+RIGHT")
        ipc.wait_prop(
            "user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed released on keyup"
        )
        ipc.wait_prop(
            "speed",
            lambda v: v is not None and abs(float(v) - 1.0) < 0.05,
            "hold-speed speed restored to 1.0",
        )

        ipc.cmd("keydown", "Alt+RIGHT")
        ipc.wait_prop(
            "user-data/mpvhub-hold-speed-active", lambda v: v == "yes", "hold-speed re-activated for unfocus"
        )
        ipc.cmd("script-message", "test-simulate-unfocus")
        ipc.wait_prop(
            "user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed released on focused=false"
        )
        ipc.wait_prop(
            "speed", lambda v: v is not None and abs(float(v) - 1.0) < 0.05, "speed restored after unfocus"
        )
        ipc.cmd("keyup", "Alt+RIGHT")

        ipc.cmd("keydown", "Alt+RIGHT")
        ipc.wait_prop(
            "user-data/mpvhub-hold-speed-active", lambda v: v == "yes", "hold-speed re-activated for minimize"
        )
        ipc.cmd("set_property", "window-minimized", True)
        ipc.wait_prop(
            "user-data/mpvhub-hold-speed-active", lambda v: v == "no", "hold-speed released on minimize"
        )
        ipc.wait_prop(
            "speed", lambda v: v is not None and abs(float(v) - 1.0) < 0.05, "speed restored after minimize"
        )
        ipc.cmd("keyup", "Alt+RIGHT")

        ipc.cmd("quit")
        ipc.close()
        p_hs.wait(timeout=6)
        p_hs = None
        print("  PASS [6d] hold-speed (hold boost + keyup + focused=false & window-minimized release)")
    finally:
        stop_proc(p_hs)


def _test_sleep_timer(mpv_bin, lua6_cfg, td, media, env):
    sock_st = os.path.join(td, "mpv_sleep_timer.sock")
    p_st = subprocess.Popen(
        [
            mpv_bin,
            f"--config-dir={lua6_cfg}",
            "--vo=null",
            "--ao=null",
            "--keep-open=no",
            "--idle=yes",
            "--script-opts=sleep_timer-fade_seconds=0,sleep_timer-finish_action=pause",
            f"--input-ipc-server={sock_st}",
            media["letterbox_mkv"],
        ],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    try:
        ipc = IpcClient(sock_st)
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "off", "sleep-timer ready")

        ipc.cmd("keypress", "Alt+t")
        ipc.wait_prop(
            "user-data/mpvhub-sleep-timer-mode", lambda v: v == "countdown", "sleep-timer countdown armed"
        )
        ipc.cmd("keypress", "Alt+x")
        ipc.wait_prop(
            "user-data/mpvhub-sleep-timer-mode", lambda v: v == "off", "sleep-timer cancelled via Alt+x"
        )

        ipc.cmd("loadfile", media["short_av_mkv"], "replace")
        ipc.wait_prop(
            "path", lambda v: isinstance(v, str) and "short_2s_av.mkv" in v, "loaded short_2s_av.mkv"
        )
        _wait_file_playing(ipc, "short_2s_av.mkv")
        assert ipc.get_prop("keep-open") in (False, "no")
        ipc.cmd("keypress", "Alt+Shift+t")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "eof", "sleep-timer eof armed")
        ipc.wait_prop("keep-open", lambda v: v == "always", "sleep-timer set keep-open=always for eof")
        ipc.wait_prop(
            "user-data/mpvhub-sleep-timer-mode",
            lambda v: v == "off",
            "sleep-timer finished at EOF",
            timeout=8.0,
        )
        assert ipc.get_prop("pause") is True, "sleep-timer did not pause at EOF!"
        assert ipc.get_prop("keep-open") in (False, "no"), "sleep-timer leaked keep-open=always"

        ipc.cmd("set_property", "pause", False)
        ipc.cmd("loadfile", media["letterbox_mkv"], "replace")
        ipc.wait_prop(
            "path", lambda v: isinstance(v, str) and "letterbox_15s_av.mkv" in v, "loaded letterbox"
        )
        _wait_file_playing(ipc, "letterbox")
        ipc.cmd("keypress", "Alt+Shift+t")
        ipc.wait_prop("user-data/mpvhub-sleep-timer-mode", lambda v: v == "eof", "re-armed eof")
        ipc.cmd("loadfile", media["base_clip"], "replace")
        ipc.wait_prop(
            "path", lambda v: isinstance(v, str) and "base_6s.mkv" in v, "switched file while eof armed"
        )
        _wait_file_playing(ipc, "base_clip")
        ipc.cmd("keypress", "Alt+x")
        ipc.wait_prop(
            "user-data/mpvhub-sleep-timer-mode", lambda v: v == "off", "cancelled eof after file switch"
        )
        assert ipc.get_prop("keep-open") in (False, "no")

        ipc.cmd("quit")
        ipc.close()
        p_st.wait(timeout=6)
        p_st = None
        print("  PASS [6e] sleep-timer (Alt+x cancel + EOF fade_seconds=0 keep-open restore)")
    finally:
        stop_proc(p_st)


def _test_stream_reload(mpv_bin, lua6_cfg, td, media, env):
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
            [
                mpv_bin,
                f"--config-dir={lua6_cfg}",
                "--vo=null",
                "--ao=null",
                "--idle=yes",
                "--keep-open=yes",
                "--demuxer-max-bytes=128KiB",
                "--demuxer-readahead-secs=1",
                "--script-opts=stream_reload-retry_delay_sec=1,stream_reload-max_retries=2",
                f"--input-ipc-server={sock_sr}",
                f"http://127.0.0.1:{sr_port}/resume.mp4",
            ],
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        ipc = IpcClient(sock_sr)
        ipc.wait_prop("user-data/mpvhub-stream-reload-enabled", lambda v: v == "yes", "stream-reload enabled")

        progress = {"saw_r1": False, "saw_r2": False, "resumed_pos": None}

        def _poll_multi_retry():
            r = ipc.get_prop("user-data/mpvhub-stream-reload-retries")
            st = ipc.get_prop("user-data/mpvhub-stream-reload-status")
            pos = ipc.get_prop("time-pos")
            if r == "1":
                progress["saw_r1"] = True
            if r == "2":
                progress["saw_r2"] = True
            if progress["saw_r2"] and st == "idle" and pos is not None:
                fpos = float(pos)
                if progress["resumed_pos"] is None and fpos >= 2.5:
                    progress["resumed_pos"] = fpos
                if r == "0" and progress["resumed_pos"] is not None and fpos >= progress["resumed_pos"] + 2.0:
                    return progress["resumed_pos"]
            return None

        resumed_pos = wait_until(
            _poll_multi_retry, f"stream-reload multi-retry resume ({progress})", timeout=25.0, interval=0.2
        )
        assert progress["saw_r1"] and progress["saw_r2"] and resumed_pos >= 2.5

        ipc.cmd("loadfile", f"http://127.0.0.1:{sr_port}/always-fail.mp4", "replace")
        ipc.wait_prop(
            "user-data/mpvhub-stream-reload-status",
            lambda v: v == "exhausted",
            "stream-reload exhausted",
            timeout=12.0,
        )
        assert ipc.get_prop("user-data/mpvhub-stream-reload-retries") == "2"
        reqs_at_exhausted = sr_state["fail_reqs"]
        assert_stays(
            lambda: sr_state["fail_reqs"] == reqs_at_exhausted,
            2.0,
            "stream-reload stopped retrying after exhausted",
            interval=0.15,
        )

        ipc.cmd("quit")
        ipc.close()
        p_sr.wait(timeout=6)
        p_sr = None
        print(
            f"  PASS [6f] stream-reload (multi-retry resume @{resumed_pos:.1f}s "
            "across 503 + max_retries=2 exhausted stop)"
        )
    finally:
        stop_proc(p_sr)
        sr_srv.shutdown()


def _resolve_or_build_bin(env_key: str, default_path: str, pkg_target: str, root: str, extra_args=()):
    override = os.environ.get(env_key, "").strip()
    if override and os.path.isfile(override):
        return override
    subprocess.run(["go", "build", *extra_args, "-o", default_path, pkg_target], cwd=root, check=True)
    return default_path


def prepare_v1_e2e_binaries(root: str, td: str) -> tuple[str, str, str, str]:
    print("[0/6] Preparing mpvhub (embed_webui), mpvhub-regtool, mpvhub-bookmarks, uvu-anime...")
    hub_tags = (
        ["-tags", "embed_webui"] if os.path.isfile(os.path.join(root, "webui", "dist", "index.html")) else []
    )
    mpvhub_bin = _resolve_or_build_bin(
        "MPVHUB_BIN", os.path.join(td, "mpvhub"), "./cmd/mpvhub", root, hub_tags
    )
    regtool_bin = _resolve_or_build_bin(
        "MPVHUB_REGTOOL_BIN", os.path.join(td, "mpvhub-regtool"), "./cmd/mpvhub-regtool", root
    )
    bookmarks_bin = _resolve_or_build_bin(
        "MPVHUB_BOOKMARKS_BIN",
        os.path.join(td, "mpvhub-bookmarks"),
        "./plugins/bookmarks/cmd/mpvhub-bookmarks",
        root,
    )
    uvu_bin = _resolve_or_build_bin(
        "UVU_ANIME_BIN", os.path.join(td, "uvu-anime"), "./plugins/uvu-anime/cmd/uvu-anime", root
    )
    return mpvhub_bin, regtool_bin, bookmarks_bin, uvu_bin


def install_stub_upscale(mpv_bin, mpvhub_bin, regtool_bin, td, pkgs_out, cfg_dir):
    stub_src = os.path.join(td, "stub_upscale_src")
    os.makedirs(os.path.join(stub_src, "shaders"), exist_ok=True)
    with open(os.path.join(stub_src, "shaders", "stub_upscale.glsl"), "w", encoding="utf-8") as fh:
        fh.write("//!HOOK LUMA\n//!BIND HOOKED\nvec4 hook() { return HOOKED_tex(HOOKED_pos); }\n")
    stub_tgz = os.path.join(pkgs_out, "stub-upscale.tar.gz")
    subprocess.run(
        [regtool_bin, "pack", "--src", stub_src, "--out", stub_tgz], check=True, stdout=subprocess.PIPE
    )
    stub_manifest = os.path.join(pkgs_out, "stub-upscale.manifest.json")
    with open(stub_manifest, "w", encoding="utf-8") as fh:
        json.dump(
            {
                "schemaVersion": 1,
                "id": "demo/stub-upscale",
                "name": "Stub Luma Upscale",
                "summary": "Test luma-upscale stage ordering",
                "category": "shader",
                "version": "1.0.0",
                "shaders": [{"path": "~~/shaders/stub_upscale.glsl", "stage": "luma-upscale", "order": 10}],
                "artifacts": [],
            },
            fh,
        )
    subprocess.run(
        [
            mpvhub_bin,
            "install",
            "--local",
            f"--mpv-config-dir={cfg_dir}",
            f"--mpv-bin={mpv_bin}",
            stub_manifest,
            stub_tgz,
        ],
        check=True,
        stdout=subprocess.PIPE,
    )


def install_bookmarks_plugin(
    mpv_bin, mpvhub_bin, regtool_bin, bookmarks_bin, root, td, pkgs_out, cfg_dir, goos, goarch
):
    bm_src_orig = os.path.join(root, "plugins", "bookmarks")
    subprocess.run(
        [regtool_bin, "lint", "--draft", os.path.join(bm_src_orig, "manifest.yaml")],
        check=True,
        stdout=subprocess.PIPE,
    )
    subprocess.run([regtool_bin, "lint", "--draft", bm_src_orig], check=True, stdout=subprocess.PIPE)
    bm_stage = os.path.join(td, "bm_stage")
    shutil.copytree(os.path.join(bm_src_orig, "scripts"), os.path.join(bm_stage, "scripts"))
    shutil.copy2(os.path.join(bm_src_orig, "LICENSE"), os.path.join(bm_stage, "LICENSE"))
    shutil.copy2(os.path.join(bm_src_orig, "README.md"), os.path.join(bm_stage, "README.md"))
    bm_dst = os.path.join(bm_stage, "scripts", "mpvhub_bookmarks", "mpvhub-bookmarks")
    shutil.copy2(bookmarks_bin, bm_dst)
    os.chmod(bm_dst, 0o755)  # noqa: S103
    bm_tgz = os.path.join(pkgs_out, "bookmarks.tar.gz")
    bm_pack_raw = subprocess.check_output(
        [regtool_bin, "pack", "--src", bm_stage, "--out", bm_tgz, "--os", goos, "--arch", goarch], text=True
    )
    bm_pack = json.loads(bm_pack_raw)
    assert "scripts/mpvhub_bookmarks/mpvhub-bookmarks" in bm_pack["artifact"].get("executables", [])
    assert "native-binary" in bm_pack["riskReport"]["capabilities"]
    bm_pack_meta = os.path.join(pkgs_out, "bookmarks.pack.json")
    with open(bm_pack_meta, "w", encoding="utf-8") as fh:
        fh.write(bm_pack_raw)
    subprocess.run(
        [
            mpvhub_bin,
            "install",
            "--local",
            f"--mpv-config-dir={cfg_dir}",
            f"--mpv-bin={mpv_bin}",
            f"--artifact-meta={bm_pack_meta}",
            os.path.join(bm_src_orig, "manifest.yaml"),
            bm_tgz,
        ],
        check=True,
        stdout=subprocess.PIPE,
    )


def run_six_lua_plugins_e2e(mpv_bin, mpvhub_bin, regtool_bin, root, td, media, env):
    print(
        "[6/6] Running real-mpv E2E coverage for the 6 core Lua plugins "
        "(smart-pause, stream-reload, auto-crop, hold-speed, night-audio, sleep-timer)..."
    )
    lua6_cfg = _install_six_lua_plugins(mpv_bin, mpvhub_bin, regtool_bin, root, td)
    _test_smart_pause(mpv_bin, lua6_cfg, td, media, env)
    _test_auto_crop(mpv_bin, lua6_cfg, td, media, env)
    _test_night_audio(mpv_bin, lua6_cfg, td, media, env)
    _test_hold_speed(mpv_bin, lua6_cfg, td, media, env)
    _test_sleep_timer(mpv_bin, lua6_cfg, td, media, env)
    _test_stream_reload(mpv_bin, lua6_cfg, td, media, env)
