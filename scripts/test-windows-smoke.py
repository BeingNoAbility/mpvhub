#!/usr/bin/env python3
"""
Standalone Windows Real-mpv.exe Smoke Suite (pure Python 3 stdlib, zero external pip deps).

Verifies:
  1. Fresh %APPDATA%\\mpv discovery (never Program Files\\...\\portable_config or WinGet/Scoop shims);
  2. mpvhub.com (-tags "cui_shim embed_webui") `version` reports `embeddedWebUI=true`;
  3. Shorthand pipe `mpvsocket` normalization & multi-extension aggregation on real mpv.exe;
  4. `file-remote` drive root `C:\\` browse + UNC/Companion `/tune` rejection + real mpv.exe Named Pipe IPC;
  5. `smart-pause` auto-resume & `auto-crop` temp `hwdec=auto-copy` swap on real mpv.exe;
  6. Plain mpv.exe (no `--input-ipc-server`) auto-IPC pipe creation, registration, cleanup & `auto_ipc=no`.

Cleanly skips real-mpv.exe checks (3-6) with an explicit SKIP notice when mpv.exe is absent,
unless `--require-mpv` is passed.
"""

import argparse
import contextlib
import json
import os
import shutil
import struct
import subprocess
import sys
import tempfile
from urllib.parse import quote

_SCRIPTS_DIR = os.path.dirname(os.path.abspath(__file__))
if _SCRIPTS_DIR not in sys.path:
    sys.path.insert(0, _SCRIPTS_DIR)

from mpv_e2e_harness import (  # noqa: E402
    WinPipeIpcClient,
    assert_stays,
    http_req,
    is_win_pid_alive,
    normalize_win_pipe,
    pipe_exists,
    start_and_pair_companion,
    start_studio_and_auth,
    stop_proc,
    wait_until,
)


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
    prog_files = os.environ.get("PROGRAMFILES", r"C:\Program Files")
    prog_data = os.environ.get("PROGRAMDATA", r"C:\ProgramData")
    cands.extend(
        [
            os.path.join(local_app, "Microsoft", "WinGet", "Links", "mpv.exe"),
            os.path.join(local_app, "Programs", "MPV Player", "mpv.exe"),
            os.path.join(user_prof, "scoop", "shims", "mpv.exe"),
            os.path.join(prog_files, "MPV Player", "mpv.exe"),
            r"C:\Program Files\MPV Player\mpv.exe",
            r"C:\Program Files\mpv\mpv.exe",
            r"C:\mpv\mpv.exe",
            os.path.join(prog_data, "chocolatey", "lib", "mpvio.install", "tools", "mpv.exe"),
            os.path.join(prog_data, "chocolatey", "bin", "mpv.exe"),
        ]
    )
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
        usec_per_frame,
        frame_size * fps,
        0,
        0x10,
        frames,
        0,
        1,
        frame_size,
        width,
        height,
        0,
        0,
        0,
        0,
    )
    strh = struct.pack(
        "<4s4sIHHIIIIIIIIhhhh",
        b"vids",
        b"DIB ",
        0,
        0,
        0,
        0,
        1,
        fps,
        0,
        frames,
        frame_size,
        0,
        0,
        0,
        0,
        width,
        height,
    )
    strf = struct.pack("<IiiHHIIiiII", 40, width, height, 1, 24, 0, frame_size, 0, 0, 0, 0)

    def chunk(fourcc: bytes, payload: bytes) -> bytes:
        pad = b"\x00" if (len(payload) % 2 == 1) else b""
        return fourcc + struct.pack("<I", len(payload)) + payload + pad

    def list_chunk(list_type: bytes, payload: bytes) -> bytes:
        return chunk(b"LIST", list_type + payload)

    strl = list_chunk(b"strl", chunk(b"strh", strh) + chunk(b"strf", strf))
    hdrl = list_chunk(b"hdrl", chunk(b"avih", avih) + strl)
    movi = list_chunk(b"movi", b"".join(chunk(b"00db", frame_bytes) for _ in range(frames)))
    riff = b"RIFF" + struct.pack("<I", 4 + len(hdrl) + len(movi)) + b"AVI " + hdrl + movi
    with open(path, "wb") as fh:
        fh.write(riff)


def create_sample_media(td: str, media_root: str) -> tuple[str, str]:
    """Create sample playable media for file-remote & auto-crop (ffmpeg or pure-Python fallback)."""
    ffmpeg = shutil.which("ffmpeg")
    if ffmpeg:
        sample_mkv = os.path.join(media_root, "sample_win.mkv")
        subprocess.run(
            [
                ffmpeg,
                "-y",
                "-f",
                "lavfi",
                "-i",
                "color=c=navy:s=320x180:d=8:r=24",
                "-c:v",
                "libx264",
                "-pix_fmt",
                "yuv420p",
                sample_mkv,
            ],
            check=True,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        lb_mkv = os.path.join(td, "letterbox_win.mkv")
        subprocess.run(
            [
                ffmpeg,
                "-y",
                "-f",
                "lavfi",
                "-i",
                "color=c=gold:s=640x240:d=10:r=24,pad=640:360:0:60:black",
                "-c:v",
                "libx264",
                "-pix_fmt",
                "yuv420p",
                lb_mkv,
            ],
            check=True,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        return sample_mkv, lb_mkv

    sample_avi = os.path.join(media_root, "sample_win.avi")
    write_minimal_avi(sample_avi)
    return sample_avi, "av://lavfi:color=c=gold:s=640x240:d=12:r=24,pad=640:360:0:60:black"


def verify_check_1_fresh_appdata_discovery(mpvhub_com: str, td: str):
    print(
        "[1/6] Verifying fresh %APPDATA%\\mpv discovery "
        "(never Program Files\\...\\portable_config or WinGet shims)..."
    )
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
            env=env,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            check=False,
        )
        assert proc.stdout.strip(), f"doctor --json produced empty output for {label}: stderr={proc.stderr!r}"
        got_cfg = os.path.normcase(os.path.normpath(json.loads(proc.stdout).get("configDir", "")))
        assert got_cfg == expected_cfg, (
            f"Fresh Windows discovery failed for {label}: expected {expected_cfg!r}, got {got_cfg!r}"
        )
        assert "portable_config" not in got_cfg, f"Discovery wrongly selected portable_config: {got_cfg!r}"
    print(f"  PASS [1/6] Fresh discovery resolved cleanly to {os.path.join(fake_appdata, 'mpv')}")


def verify_check_2_mpvhub_com_embedded_webui(mpvhub_com: str):
    print("[2/6] Verifying mpvhub.com (-tags 'cui_shim embed_webui') version reports embeddedWebUI=true...")
    out = subprocess.check_output(
        [mpvhub_com, "version"], text=True, encoding="utf-8", errors="replace"
    ).strip()
    assert "embeddedWebUI=true" in out, (
        f"Expected embeddedWebUI=true in mpvhub.com version output, got: {out!r}"
    )
    print(f"  PASS [2/6] mpvhub.com version -> {out}")


def _prepare_win_smoke_config(mpvhub_com: str, bookmarks_exe: str, root: str, cfg_dir: str, media_root: str):
    os.makedirs(os.path.join(cfg_dir, "scripts"), exist_ok=True)
    os.makedirs(os.path.join(cfg_dir, "script-opts"), exist_ok=True)
    subprocess.run(
        [mpvhub_com, "init", f"--mpv-config-dir={cfg_dir}"],
        check=True,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    shutil.copytree(
        os.path.join(root, "plugins", "file-remote", "scripts", "mpvhub_file_remote"),
        os.path.join(cfg_dir, "scripts", "mpvhub_file_remote"),
    )
    bm_dst = os.path.join(cfg_dir, "scripts", "mpvhub_bookmarks")
    shutil.copytree(os.path.join(root, "plugins", "bookmarks", "scripts", "mpvhub_bookmarks"), bm_dst)
    shutil.copy2(bookmarks_exe, os.path.join(bm_dst, "mpvhub-bookmarks.exe"))
    with open(os.path.join(cfg_dir, "script-opts", "mpvhub_file_remote.conf"), "w", encoding="utf-8") as fh:
        fh.write(
            f"root_dir={media_root}\n"
            "media_exts=mkv,mp4,webm,avi,mov,flac\n"
            "show_hidden=no\nsort_by=name\nloop_file=no\nspeed=1.00\n"
        )


def _verify_check_3_pipe_aggregation(
    admin_host, admin_ck, mpvhub_com, rt_dir, env, mpv_pid, short_pipe, full_pipe
):
    def find_aggregated_window():
        st_, raw_, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
        if st_ != 200:
            return None
        matching = [w for w in (json.loads(raw_).get("instances") or []) if w.get("mpvPid") == mpv_pid]
        if len(matching) != 1:
            return None
        if sorted(e["pluginId"] for e in matching[0].get("extensions", [])) == [
            "mpvhub/bookmarks",
            "mpvhub/file-remote",
        ]:
            return matching[0]
        return None

    win = wait_until(
        find_aggregated_window,
        "ONE aggregated window with normalized pipe + both L3 extensions",
        timeout=15.0,
    )
    assert "mpvSocket" not in win, f"PublicInstance unexpectedly exposed mpvSocket: {win!r}"

    chk = json.loads(
        subprocess.check_output(
            [mpvhub_com, "ext-check", f"--runtime-dir={rt_dir}", "--json"],
            env=env,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
    )
    assert len(chk) == 2 and all(r["ok"] for r in chk), (
        f"Windows ext-check failed: {json.dumps(chk, indent=2)}"
    )

    reg_dir = os.path.join(rt_dir, "instances")

    def read_window_records():
        mpv_cnt, ext_pids = 0, []
        for fn in os.listdir(reg_dir):
            if not fn.endswith(".json"):
                continue
            with open(os.path.join(reg_dir, fn), encoding="utf-8") as fh:
                rec = json.load(fh)
            if rec.get("mpvPid") != mpv_pid:
                continue
            assert str(rec.get("mpvSocket") or "").lower() == full_pipe.lower(), (
                f"Registration {fn} did not normalize mpvSocket: {rec.get('mpvSocket')!r}"
            )
            if rec.get("role") == "mpv":
                mpv_cnt += 1
            elif rec.get("role") == "extension":
                ext_pids.append(rec["pid"])
        return (mpv_cnt, ext_pids) if (mpv_cnt >= 1 and len(ext_pids) == 2) else None

    mpv_rec_count, daemon_pids = wait_until(
        read_window_records, f"normalized mpvSocket ({full_pipe}) in role=mpv + 2 extensions", timeout=10.0
    )
    st, raw, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
    assert st == 200
    win_matches = [w for w in (json.loads(raw).get("instances") or []) if w.get("mpvPid") == mpv_pid]
    assert len(win_matches) == 1, (
        f"Shorthand pipe split window into {len(win_matches)} instances: {win_matches}"
    )
    print(
        f"  PASS [3/6] Shorthand pipe {short_pipe!r} -> {full_pipe!r} normalized across "
        f"{mpv_rec_count} mpv + 2 extension records & aggregated into 1 window (ext-check 2/2)"
    )
    return win["instanceId"], daemon_pids


def _verify_check_4_file_remote_and_pipe_ipc(
    admin_host, admin_h, comp_host, comp_ck, comp_h, win_id, ipc, sample_media, media_root
):
    fr_comp = f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion"

    # 4a) Drive root C:\ browse MUST succeed (HTTP 200, proving os.path.commonpath trailing-backslash fix)
    st, raw, _ = http_req(
        admin_host,
        "POST",
        f"/api/admin/ext/{win_id}/mpvhub/file-remote/tune",
        {"rootDir": "C:\\", "clientSeq": 10},
        headers=admin_h,
    )
    assert st == 200, f"Admin tune rootDir=C:\\ failed: {st} {raw}"
    st, raw, _ = http_req(comp_host, "GET", f"{fr_comp}/browse", headers={"Cookie": comp_ck})
    assert st == 200, f"file-remote C:\\ root browse failed: HTTP {st} {raw}"
    br_c = json.loads(raw)
    assert br_c.get("status") in ("ready", "empty") and br_c.get("header")

    st, raw, _ = http_req(
        admin_host,
        "POST",
        f"/api/admin/ext/{win_id}/mpvhub/file-remote/tune",
        {"rootDir": media_root, "clientSeq": 11},
        headers=admin_h,
    )
    assert st == 200, f"Admin tune restore media_root failed: {st} {raw}"

    # 4b) UNC path & traversal & Companion /tune rejection (HTTP 400)
    for bad_parent in (r"\\127.0.0.1\c$", r"\\localhost\admin$", "..", "C:\\Windows"):
        st, raw, _ = http_req(
            comp_host,
            "GET",
            f"{fr_comp}/browse?parentId={quote(bad_parent, safe='')}",
            headers={"Cookie": comp_ck},
        )
        assert st == 400, f"Expected HTTP 400 for browse parentId={bad_parent!r}, got {st} {raw}"
    for bad_id in (r"\\127.0.0.1\c$\test.mkv", r"..\escape.mkv", r"C:\Windows\win.ini"):
        st, raw, _ = http_req(comp_host, "POST", f"{fr_comp}/select", {"id": bad_id}, headers=comp_h)
        assert st == 400, f"Expected HTTP 400 for select id={bad_id!r}, got {st} {raw}"
    for seq_i, bad_tune in enumerate(
        ({"rootDir": r"C:\Windows"}, {"showHidden": True}, {"mediaExts": ["exe", "bat"]}), start=50
    ):
        st, raw, _ = http_req(
            comp_host, "POST", f"{fr_comp}/tune", dict(bad_tune, clientSeq=seq_i), headers=comp_h
        )
        assert st == 400, f"Companion /tune accepted forbidden key {bad_tune}: HTTP {st} {raw}"

    # 4c) Real mpv.exe Named Pipe IPC via file-remote (browse -> select -> speed tune -> toggle_loop)
    st, raw, _ = http_req(comp_host, "GET", f"{fr_comp}/browse", headers={"Cookie": comp_ck})
    assert st == 200
    sample_base = os.path.basename(sample_media)
    node = next((it for it in json.loads(raw).get("items", []) if it["title"] == sample_base), None)
    assert node is not None, f"Expected {sample_base!r} in browse items"

    st, raw, _ = http_req(
        comp_host, "POST", f"{fr_comp}/select", {"id": node["id"], "title": node["title"]}, headers=comp_h
    )
    assert st == 200, f"file-remote select over Windows Named Pipe failed: {st} {raw}"
    ipc.wait_prop(
        "path",
        lambda v: isinstance(v, str) and sample_base.lower() in v.lower(),
        "mpv.exe switched path via Named Pipe IPC",
    )

    st, raw, _ = http_req(
        comp_host, "POST", f"{fr_comp}/tune", {"speed": 1.5, "clientSeq": 60}, headers=comp_h
    )
    assert st == 200, f"file-remote speed tune failed: {st} {raw}"
    ipc.wait_prop(
        "speed",
        lambda v: v is not None and abs(float(v) - 1.5) < 0.05,
        "mpv.exe speed=1.5 via Named Pipe IPC",
    )

    st, raw, _ = http_req(comp_host, "POST", f"{fr_comp}/action", {"actionId": "toggle_loop"}, headers=comp_h)
    assert st == 200, f"file-remote toggle_loop failed: {st} {raw}"
    ipc.wait_prop("loop-file", lambda v: v in ("inf", True), "mpv.exe loop-file=inf via Named Pipe IPC")


def verify_checks_3_and_4_pipe_and_file_remote(
    mpv_bin: str,
    mpvhub_exe: str,
    mpvhub_com: str,
    bookmarks_exe: str,
    root: str,
    td: str,
    sample_media: str,
    media_root: str,
):
    print(
        "[3/6 & 4/6] Verifying shorthand pipe normalization, multi-extension aggregation, "
        "C:\\ browse, UNC/Companion /tune rejection & real mpv.exe Named Pipe IPC..."
    )
    cfg_dir, rt_dir = os.path.join(td, "win_mpv_cfg"), os.path.join(td, "win_rt")
    os.makedirs(rt_dir, exist_ok=True)
    _prepare_win_smoke_config(mpvhub_com, bookmarks_exe, root, cfg_dir, media_root)

    short_pipe = "mpvsocket" if not pipe_exists("mpvsocket") else f"mpvsocket_win_{os.getpid()}"
    full_pipe = normalize_win_pipe(short_pipe)
    env = dict(os.environ, MPVHUB_RUNTIME_DIR=rt_dir, MPVHUB_BIN=mpvhub_exe, MPVHUB_PYTHON_BIN=sys.executable)

    p_studio, admin_host, admin_ck, _, admin_h = start_studio_and_auth(mpvhub_exe, cfg_dir, rt_dir, env)
    p_mpv = None
    try:
        p_mpv = subprocess.Popen(
            [
                mpv_bin,
                f"--config-dir={cfg_dir}",
                "--vo=null",
                "--ao=null",
                "--pause=yes",
                "--keep-open=yes",
                f"--input-ipc-server={short_pipe}",
                "av://lavfi:color=c=navy:s=320x180:d=15:r=24",
            ],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        ipc = WinPipeIpcClient(short_pipe, timeout=12.0)
        win_id, daemon_pids = _verify_check_3_pipe_aggregation(
            admin_host, admin_ck, mpvhub_com, rt_dir, env, p_mpv.pid, short_pipe, full_pipe
        )
        _, comp_host, comp_ck, _, comp_h = start_and_pair_companion(admin_host, admin_h)
        _verify_check_4_file_remote_and_pipe_ipc(
            admin_host, admin_h, comp_host, comp_ck, comp_h, win_id, ipc, sample_media, media_root
        )

        ipc.cmd("quit")
        p_mpv.wait(timeout=8)
        p_mpv = None
        wait_until(
            lambda: all(not is_win_pid_alive(dp) for dp in daemon_pids),
            f"extension daemons exit cleanly ({daemon_pids})",
            timeout=8.0,
        )
        print(
            "  PASS [4/6] file-remote C:\\ browse, UNC & Companion /tune rejection, "
            "real mpv.exe Named Pipe IPC & clean teardown"
        )
    finally:
        stop_proc(p_mpv)
        stop_proc(p_studio)


def _hwdec_matches(val, expected: str) -> bool:
    if isinstance(val, str):
        return val.strip().lower() == expected
    if isinstance(val, list):
        return any(str(x).strip().lower() == expected for x in val)
    return False


def _verify_smart_pause_windows(mpv_bin: str, root: str):
    sp_script = os.path.join(root, "plugins", "smart-pause", "scripts", "smart_pause.lua")
    sp_pipe = f"mpvhub-win-sp-{os.getpid()}"
    p_sp = subprocess.Popen(
        [
            mpv_bin,
            "--no-config",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            f"--input-ipc-server={normalize_win_pipe(sp_pipe)}",
            f"--script={sp_script}",
            "--script-opts=smart_pause-resume_delay_ms=100",
            "av://lavfi:color=c=navy:s=320x180:d=15:r=24",
        ],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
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
        ipc.wait_prop("window-minimized", lambda v: v is True, "minimized under manual pause")
        ipc.assert_prop_stays(
            "user-data/mpvhub-smart-pause-auto-paused",
            lambda v: v == "no",
            0.25,
            "manual pause not marked auto-paused",
        )
        ipc.cmd("set_property", "window-minimized", False)
        ipc.wait_prop("window-minimized", lambda v: v is False, "restored under manual pause")
        ipc.assert_prop_stays(
            "pause", lambda v: v is True, 0.35, "smart-pause preserved manual pause on Windows"
        )
        ipc.cmd("quit")
        p_sp.wait(timeout=6)
        p_sp = None
    finally:
        stop_proc(p_sp)


def _try_autocrop_real_gpu(mpv_bin: str, ac_script: str, letterbox_media: str) -> bool:
    if not os.path.isfile(letterbox_media):
        return False
    ac_gpu_pipe = f"mpvhub-win-ac-gpu-{os.getpid()}"
    p_ac_gpu = subprocess.Popen(
        [
            mpv_bin,
            "--no-config",
            "--ao=null",
            "--hwdec=auto-safe",
            "--keep-open=yes",
            "--window-minimized=yes",
            f"--input-ipc-server={normalize_win_pipe(ac_gpu_pipe)}",
            f"--script={ac_script}",
            "--script-opts=auto_crop-detect_seconds=0.8",
            letterbox_media,
        ],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    saw_real_gpu_swap = False
    try:
        ipc = WinPipeIpcClient(ac_gpu_pipe, timeout=10.0)
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "auto-crop gpu idle")
        ipc.wait_prop("video-params/w", lambda v: v == 640, "letterbox gpu video ready")
        hw_cur = str(ipc.get_prop("hwdec-current") or "").lower()
        if hw_cur and hw_cur != "no" and not hw_cur.endswith("-copy"):
            ipc.cmd("script-message", "mpvhub-auto-crop-toggle")
            swap_state = {"seen": False}

            def _poll_gpu_crop():
                if _hwdec_matches(ipc.get_prop("hwdec"), "auto-copy"):
                    swap_state["seen"] = True
                return ipc.get_prop("user-data/mpvhub-auto-crop-state") == "cropped"

            wait_until(_poll_gpu_crop, "auto-crop GPU crop completion", timeout=8.0, interval=0.08)
            saw_real_gpu_swap = swap_state["seen"]
            assert saw_real_gpu_swap, (
                f"Expected temporary hwdec=auto-copy swap under real GPU hwdec-current={hw_cur!r}"
            )
            assert ipc.get_prop("video-crop") == "640x240+0+60", (
                f"Unexpected GPU crop: {ipc.get_prop('video-crop')!r}"
            )
            assert _hwdec_matches(ipc.get_prop("hwdec"), "auto-safe"), (
                f"hwdec not restored to auto-safe: {ipc.get_prop('hwdec')!r}"
            )
            print(
                f"  PASS [5/6] smart-pause auto-resume + auto-crop real GPU "
                f"({hw_cur} -> auto-copy -> restored auto-safe, crop=640x240+0+60)"
            )
        ipc.cmd("quit")
        p_ac_gpu.wait(timeout=6)
        p_ac_gpu = None
        return saw_real_gpu_swap
    except Exception:
        stop_proc(p_ac_gpu)
        if saw_real_gpu_swap:
            raise
        return False
    finally:
        stop_proc(p_ac_gpu)


def _verify_autocrop_headless_harness(mpv_bin: str, ac_script: str, td: str, letterbox_media: str):
    ac_harness = os.path.join(td, "auto_crop_hwdec_harness.lua")
    with open(ac_harness, "w", encoding="utf-8") as fh:
        fh.write(
            "local mp = require 'mp'\n"
            "local orig_get = mp.get_property\n"
            "local orig_set = mp.set_property\n"
            "mp.get_property = function(name, def)\n"
            "  if name == 'hwdec-current' and orig_get('hwdec', '') == 'auto-safe' then\n"
            "    return 'd3d11va'\n"
            "  end\n"
            "  return orig_get(name, def)\n"
            "end\n"
            "mp.set_property = function(name, val)\n"
            "  if name == 'hwdec' and val == 'auto-copy' then\n"
            "    orig_set('user-data/test-ac-saw-autocopy', 'yes')\n"
            "  end\n"
            "  return orig_set(name, val)\n"
            "end\n"
            f"dofile({json.dumps(ac_script)})\n"
        )
    ac_pipe = f"mpvhub-win-ac-{os.getpid()}"
    p_ac = subprocess.Popen(
        [
            mpv_bin,
            "--no-config",
            "--vo=null",
            "--ao=null",
            "--hwdec=auto-safe",
            "--keep-open=yes",
            f"--input-ipc-server={normalize_win_pipe(ac_pipe)}",
            f"--script={ac_harness}",
            "--script-opts=auto_crop-detect_seconds=0.7",
            letterbox_media,
        ],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    try:
        ipc = WinPipeIpcClient(ac_pipe, timeout=10.0)
        ipc.wait_prop("user-data/mpvhub-auto-crop-state", lambda v: v == "idle", "auto-crop idle")
        ipc.wait_prop("video-params/w", lambda v: v == 640, "letterbox ready")
        ipc.cmd("script-message", "mpvhub-auto-crop-toggle")
        ipc.wait_prop(
            "user-data/mpvhub-auto-crop-state", lambda v: v == "cropped", "auto-crop cropped", timeout=8.0
        )
        assert ipc.get_prop("user-data/test-ac-saw-autocopy") == "yes", (
            "auto_crop.lua did not swap hwdec to auto-copy!"
        )
        assert _hwdec_matches(ipc.get_prop("hwdec"), "auto-safe"), (
            f"auto_crop.lua did not restore hwdec=auto-safe: {ipc.get_prop('hwdec')!r}"
        )
        assert ipc.get_prop("video-crop") == "640x240+0+60", (
            f"Unexpected crop: {ipc.get_prop('video-crop')!r}"
        )
        ipc.cmd("quit")
        p_ac.wait(timeout=6)
        p_ac = None
        print(
            "  PASS [5/6] smart-pause auto-resume + auto-crop temp hwdec=auto-copy swap/restore "
            "(headless VM mode, crop=640x240+0+60)"
        )
    finally:
        stop_proc(p_ac)


def verify_check_5_smart_pause_and_auto_crop(mpv_bin: str, root: str, td: str, letterbox_media: str):
    print("[5/6] Verifying smart-pause auto-resume & auto-crop temp hwdec=auto-copy swap on real mpv.exe...")
    _verify_smart_pause_windows(mpv_bin, root)
    ac_script = os.path.join(root, "plugins", "auto-crop", "scripts", "auto_crop.lua")
    if not _try_autocrop_real_gpu(mpv_bin, ac_script, letterbox_media):
        _verify_autocrop_headless_harness(mpv_bin, ac_script, td, letterbox_media)


def _find_mpv_instance_record(reg_dir: str, mpv_pid: int):
    if not os.path.isdir(reg_dir):
        return None
    for fn in os.listdir(reg_dir):
        if not fn.endswith(".json"):
            continue
        with (
            contextlib.suppress(OSError, json.JSONDecodeError),
            open(os.path.join(reg_dir, fn), encoding="utf-8") as fh,
        ):
            rec = json.load(fh)
            if rec.get("role") == "mpv" and rec.get("mpvPid") == mpv_pid:
                return rec
    return None


def verify_check_6_plain_mpv_auto_ipc(mpv_bin: str, mpvhub_exe: str, td: str):
    print(
        "[6/6] Verifying plain mpv.exe (no --input-ipc-server) auto-creates pipe, "
        "registers/unregisters cleanly, and respects auto_ipc=no..."
    )
    cfg_dir, rt_dir = os.path.join(td, "win_auto_ipc_cfg"), os.path.join(td, "win_auto_ipc_rt")
    reg_dir = os.path.join(rt_dir, "instances")
    os.makedirs(rt_dir, exist_ok=True)
    subprocess.run(
        [mpvhub_exe, "init", f"--mpv-config-dir={cfg_dir}"],
        check=True,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    env = os.environ.copy()
    env["MPVHUB_RUNTIME_DIR"] = rt_dir
    env.pop("MPVHUB_BIN", None)

    p_mpv = None
    try:
        p_mpv = subprocess.Popen(
            [
                mpv_bin,
                f"--config-dir={cfg_dir}",
                "--vo=null",
                "--ao=null",
                "--pause=yes",
                "--keep-open=yes",
                "av://lavfi:color=c=navy:s=320x180:d=15:r=24",
            ],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        mpv_pid = p_mpv.pid
        expected_pipe = f"\\\\.\\pipe\\mpvhub-{mpv_pid}"
        ipc = WinPipeIpcClient(expected_pipe, timeout=12.0)
        assert ipc.get_prop("pid") == mpv_pid
        assert str(ipc.get_prop("input-ipc-server") or "").lower() == expected_pipe.lower()

        rec = wait_until(
            lambda: _find_mpv_instance_record(reg_dir, mpv_pid),
            f"auto-registered role=mpv record for pid={mpv_pid}",
            timeout=10.0,
        )
        assert str(rec.get("mpvSocket") or "").lower() == expected_pipe.lower(), (
            f"Unexpected auto-IPC mpvSocket: {rec!r}"
        )

        ipc.cmd("quit")
        p_mpv.wait(timeout=8)
        p_mpv = None
        wait_until(
            lambda: _find_mpv_instance_record(reg_dir, mpv_pid) is None,
            f"auto-IPC instance record cleanup on quit (pid={mpv_pid})",
            timeout=8.0,
        )
    finally:
        stop_proc(p_mpv)

    p_optout = None
    try:
        p_optout = subprocess.Popen(
            [
                mpv_bin,
                f"--config-dir={cfg_dir}",
                "--script-opts=mpvhub-auto_ipc=no",
                "--vo=null",
                "--ao=null",
                "--pause=yes",
                "--keep-open=yes",
                "av://lavfi:color=c=navy:s=64x64:d=10:r=10",
            ],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        optout_pid = p_optout.pid
        optout_pipe = f"\\\\.\\pipe\\mpvhub-{optout_pid}"
        assert_stays(
            lambda: (
                (not pipe_exists(optout_pipe)) and (_find_mpv_instance_record(reg_dir, optout_pid) is None)
            ),
            0.6,
            "auto_ipc=no must not create pipe or register instance",
        )
    finally:
        stop_proc(p_optout)

    print(
        f"  PASS [6/6] Plain mpv.exe auto-created {expected_pipe!r}, registered/unregistered cleanly, "
        "and respected auto_ipc=no"
    )


def _resolve_or_build_win_bins(args, root: str, td: str) -> tuple[str, str]:
    webui_index = os.path.join(root, "webui", "dist", "index.html")
    if args.mpvhub_exe and os.path.isfile(args.mpvhub_exe):
        mpvhub_exe = os.path.abspath(args.mpvhub_exe)
    else:
        assert os.path.isfile(webui_index), (
            "webui/dist/index.html missing; run `npm --prefix webui run build` first"
        )
        mpvhub_exe = os.path.join(td, "mpvhub.exe")
        subprocess.run(
            ["go", "build", "-tags", "embed_webui", "-o", mpvhub_exe, "./cmd/mpvhub"], cwd=root, check=True
        )

    if args.mpvhub_com and os.path.isfile(args.mpvhub_com):
        mpvhub_com = os.path.abspath(args.mpvhub_com)
    else:
        assert os.path.isfile(webui_index), (
            "webui/dist/index.html missing; run `npm --prefix webui run build` first"
        )
        mpvhub_com = os.path.join(td, "mpvhub.com")
        subprocess.run(
            ["go", "build", "-tags", "cui_shim embed_webui", "-o", mpvhub_com, "./cmd/mpvhub"],
            cwd=root,
            check=True,
        )
    return mpvhub_exe, mpvhub_com


def main():
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            with contextlib.suppress(AttributeError, ValueError, OSError):
                stream.reconfigure(errors="replace")
    ap = argparse.ArgumentParser(description="Windows real-mpv.exe smoke test suite for mpvhub")
    ap.add_argument(
        "--require-mpv",
        action="store_true",
        help="Fail instead of skipping checks 3-6 if mpv.exe is not found",
    )
    ap.add_argument("--mpv-bin", default="", help="Explicit path to mpv.exe")
    ap.add_argument("--mpvhub-exe", default="", help="Optional prebuilt mpvhub.exe (-tags embed_webui)")
    ap.add_argument(
        "--mpvhub-com", default="", help="Optional prebuilt mpvhub.com (-tags 'cui_shim embed_webui')"
    )
    args = ap.parse_args()

    if os.name != "nt":
        print("SKIP: scripts/test-windows-smoke.py is Windows-only.")
        return

    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    mpv_bin = find_mpv_exe(args.mpv_bin)

    with tempfile.TemporaryDirectory(prefix="mpvhub-win-smoke-") as td:
        mpvhub_exe, mpvhub_com = _resolve_or_build_win_bins(args, root, td)
        print(f"=== mpvhub Windows Smoke Suite (mpv={mpv_bin or 'NOT FOUND'}) ===")
        verify_check_1_fresh_appdata_discovery(mpvhub_com, td)
        verify_check_2_mpvhub_com_embedded_webui(mpvhub_com)

        if not mpv_bin:
            msg = "SKIP [3/6..6/6]: mpv.exe not found in PATH or standard Windows install locations."
            if args.require_mpv:
                raise SystemExit("ERROR: --require-mpv set, but " + msg)
            print(msg)
            print(
                "WINDOWS SMOKE CHECKS [1/6..2/6] PASSED "
                "(real-mpv checks skipped; pass --require-mpv to enforce)."
            )
            return

        mpv_ver = subprocess.check_output(
            [mpv_bin, "--version"], text=True, encoding="utf-8", errors="replace"
        ).splitlines()[0]
        print(f"Using real mpv.exe: {mpv_bin} ({mpv_ver})")

        bookmarks_exe = os.path.join(td, "mpvhub-bookmarks.exe")
        subprocess.run(
            ["go", "build", "-o", bookmarks_exe, "./plugins/bookmarks/cmd/mpvhub-bookmarks"],
            cwd=root,
            check=True,
        )

        media_root = os.path.join(td, "win_media_root")
        os.makedirs(media_root, exist_ok=True)
        sample_media, letterbox_media = create_sample_media(td, media_root)

        verify_checks_3_and_4_pipe_and_file_remote(
            mpv_bin, mpvhub_exe, mpvhub_com, bookmarks_exe, root, td, sample_media, media_root
        )
        verify_check_5_smart_pause_and_auto_crop(mpv_bin, root, td, letterbox_media)
        verify_check_6_plain_mpv_auto_ipc(mpv_bin, mpvhub_exe, td)

    print("\nALL 6 WINDOWS SMOKE CHECKS PASSED ON REAL MPV.EXE!")


if __name__ == "__main__":
    main()
