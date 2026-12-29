#!/usr/bin/env python3
"""
Portable End-to-End Integration Test against real vanilla mpv binaries (>= 0.37).
Starts local Mock Dandanplay + Bangumi HTTP server, synthesizes 3 MP4/MKV streams via ffmpeg
(plain / embedded SRT / embedded ASS), builds uvu-anime on the fly into a temp dir if
UVU_MPV_DAEMON is unset, and exercises uvu_plugin.lua + uvu-anime over IPC (including keypresses).
"""

import argparse
import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import threading

_SCRIPTS_DIR = os.path.dirname(os.path.abspath(__file__))
if _SCRIPTS_DIR not in sys.path:
    sys.path.insert(0, _SCRIPTS_DIR)

from e2e_inputconf_and_lang import run_phase9_inputconf_and_lang  # noqa: E402
from e2e_integration_mock import (  # noqa: E402
    MockHandler,
    resolve_mpv_bins,
    run_phase8_m2_signed_marketplace,
    start_second_ext,
    synthesize_videos,
)
from mpv_e2e_harness import (  # noqa: E402
    IpcClient,
    QuietHTTPServer,
    assert_no_admin_metadata_leaked,
    assert_stays,
    http_json,
    http_req,
    http_req_full,
    is_pid_alive,
    popen_mpv,
    read_text,
    start_and_pair_companion,
    start_studio_and_auth,
    stop_proc,
    wait_until,
)


def _verify_p1_sub_modes(ipc, supports_secondary: bool, with_srt: str, with_two_subs: str, with_ass: str):
    expected_mode = "secondary-sub" if supports_secondary else "osd-pos"

    ipc.cmd("loadfile", with_srt, "replace")
    d2 = ipc.wait_debug(
        lambda d: (
            d.get("path") == with_srt and d.get("renderMode") == expected_mode and d.get("primarySid") == "1"
        ),
        f"with_srt {expected_mode}",
    )
    assert d2["osdWidth"] == 1920 and d2["osdHeight"] == 1080 and ipc.get_prop("sid") == 1
    if supports_secondary:
        assert d2["danmakuSid"] > 1 and ipc.get_prop("secondary-sid") == d2["danmakuSid"]
        assert ipc.get_prop("secondary-sub-ass-override") in (False, "no")
        ipc.cmd("set_property", "sub-visibility", False)
        ipc.wait_debug(
            lambda d: d.get("renderMode") == "osd-pos" and d.get("danmakuSid") == 0,
            "sub-visibility=false -> osd-pos",
        )
        assert ipc.get_prop("secondary-sub-ass-override") == "strip"
        ipc.cmd("set_property", "sub-visibility", True)
        ipc.wait_debug(
            lambda d: d.get("renderMode") == "secondary-sub" and d.get("danmakuSid", 0) > 1,
            "sub-visibility=true -> secondary-sub",
        )

    ipc.cmd("loadfile", with_two_subs, "replace")
    ipc.wait_debug(
        lambda d: (
            d.get("path") == with_two_subs
            and d.get("renderMode") == expected_mode
            and d.get("primarySid") == "1"
        ),
        f"with_two_subs {expected_mode}",
    )
    assert ipc.get_prop("sid") == 1
    if supports_secondary:
        ipc.cmd("set_property", "secondary-sid", 2)
        ipc.wait_debug(
            lambda d: (
                d.get("renderMode") == "osd-pos"
                and d.get("danmakuSid") == 0
                and d.get("visibleDanmakuCount", 0) >= 1
            ),
            "user secondary-sid preemption -> osd-pos",
        )
        assert (
            ipc.get_prop("sid") == 1
            and ipc.get_prop("secondary-sid") == 2
            and ipc.get_prop("secondary-sub-ass-override") == "strip"
        )
        ipc.cmd("set_property", "secondary-sid", "no")
        ipc.wait_debug(
            lambda d: d.get("renderMode") == "secondary-sub" and d.get("danmakuSid", 0) > 2,
            "clearing secondary-sid restores secondary-sub",
        )
    else:
        ipc.wait_debug(lambda d: d.get("visibleDanmakuCount", 0) >= 1, "mpv 0.37 osd-pos visible danmaku")

    ipc.cmd("loadfile", with_ass, "replace")
    d_ass = ipc.wait_debug(
        lambda d: (
            d.get("path") == with_ass and d.get("renderMode") == expected_mode and d.get("primarySid") == "1"
        ),
        f"with_ass {expected_mode}",
    )
    if supports_secondary:
        ipc.cmd("keypress", "Alt+j")
        assert_stays(
            lambda: (
                (dbg := ipc.get_debug())
                and dbg["renderMode"] == "secondary-sub"
                and dbg["danmakuSid"] == d_ass["danmakuSid"]
            ),
            0.3,
            "Alt+j preserves secondary-sub danmaku",
        )
    ipc.cmd("set_property", "sid", "no")
    ipc.wait_debug(
        lambda d: (
            d.get("renderMode") == "sub-add" and d.get("primarySid") == "no" and d.get("danmakuSid", 0) > 0
        ),
        "sid=no switches to sub-add",
    )
    if supports_secondary:
        assert ipc.get_prop("secondary-sub-ass-override") == "strip"
    ipc.cmd("set_property", "sid", 1)
    ipc.wait_debug(
        lambda d: d.get("renderMode") == expected_mode and d.get("primarySid") == "1",
        f"sid=1 restores {expected_mode}",
    )


def _verify_p1_hud_and_pause_seek(ipc):
    ipc.cmd("set_property", "pause", True)
    ipc.cmd("seek", 2.0, "absolute")
    d_paused = ipc.wait_debug(
        lambda d: d.get("paused") is True and abs(d.get("timePos", 0) - 2.0) < 0.3, "paused seek 2.0s"
    )
    t_frozen = d_paused["timePos"]
    assert_stays(
        lambda: abs((ipc.get_debug() or {}).get("timePos", -1) - t_frozen) < 0.05,
        0.5,
        "clock frozen while paused",
    )

    ipc.cmd("keypress", "C")
    dc = ipc.wait_debug(
        lambda d: (
            d.get("hudMode") == "comments" and d.get("hudTotalItems") == 2 and not d.get("hudSpoilerRevealed")
        ),
        "comments drawer",
    )
    assert any("剧透已隐藏" in ln for ln in dc.get("hudVisibleLines", []))

    ipc.cmd("keypress", "p")
    d_sp = ipc.wait_debug(
        lambda d: (
            d.get("hudSpoilerRevealed") is True
            and any("剧透测试文本" in ln for ln in d.get("hudVisibleLines", []))
        ),
        "spoiler revealed",
    )
    assert d_sp["hudTab"] == "episode"

    ipc.cmd("keypress", "ENTER")
    ipc.wait_debug(lambda d: d.get("hudThreadDetail") is True, "ENTER opens full thread detail")
    ipc.cmd("keypress", "BS")
    ipc.wait_debug(lambda d: not d.get("hudThreadDetail"), "BS exits full thread detail")

    ipc.cmd("keypress", "s")
    ipc.wait_debug(lambda d: d.get("hudSortMode") == "hot", "keypress s switches comments sort to hot")
    ipc.cmd("keypress", "RIGHT")
    ipc.wait_debug(lambda d: d.get("hudTab") == "reviews" and d.get("hudTotalItems") == 1, "reviews tab")

    ipc.cmd("keypress", "M")
    dm = ipc.wait_debug(
        lambda d: (
            d.get("hudMode") == "manual_match"
            and d.get("hudTotalItems") == 12
            and d.get("candidateCount") == 8
            and d.get("hudPage") == 0
        ),
        "manual match page 1/2",
    )
    assert dm["candidateCount"] == 8
    ipc.cmd("keypress", "PGDWN")
    ipc.wait_debug(
        lambda d: (
            d.get("hudMode") == "manual_match" and d.get("hudPage") == 1 and d.get("candidateCount") == 4
        ),
        "PGDWN page 2/2",
    )
    ipc.cmd("keypress", "PGUP")
    ipc.wait_debug(
        lambda d: (
            d.get("hudMode") == "manual_match" and d.get("hudPage") == 0 and d.get("candidateCount") == 8
        ),
        "PGUP page 1/2",
    )
    ipc.cmd("keypress", "k")
    ipc.wait_debug(
        lambda d: (
            d.get("hudMode") == "manual_match"
            and not d.get("customPromptActive")
            and d.get("candidateCount", 0) >= 1
        ),
        "custom prompt K refreshed",
    )


def _phase1_danmaku_hud_clean_quit(mpv_bin, lua_script, env_base, videos, td):
    plain, with_srt, with_ass, with_two_subs = videos
    sock1 = os.path.join(td, f"mpv1_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    p1 = popen_mpv(
        [
            mpv_bin,
            "--no-config",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            f"--input-ipc-server={sock1}",
            f"--script={lua_script}",
            "--script-opts=uvu_plugin-debug_state=yes",
            plain,
        ],
        env_base,
    )
    try:
        ipc = IpcClient(sock1)
        d1 = ipc.wait_debug(
            lambda d: d.get("renderMode") == "sub-add" and d.get("danmakuCount") == 8, "sub-add danmaku"
        )
        assert d1.get("bangumiSubjectId", 0) == 0 and d1["primarySid"] == "no" and d1["danmakuSid"] > 0
        daemon_pid1 = d1["pid"]

        ipc.cmd("keypress", "j")
        assert_stays(
            lambda: (dbg := ipc.get_debug()) and dbg["renderMode"] == "sub-add" and dbg["danmakuSid"] > 0,
            0.3,
            "pressing j with sub_count==0 preserves danmaku",
        )

        ipc.cmd("keypress", "D")
        ipc.wait_debug(
            lambda d: d.get("danmakuEnabled") is False and d.get("renderMode") == "disabled",
            "keypress D disable danmaku",
        )
        ipc.cmd("keypress", "D")
        ipc.wait_debug(
            lambda d: d.get("danmakuEnabled") is True and d.get("renderMode") == "sub-add",
            "keypress D re-enable danmaku",
        )

        ipc.cmd("keypress", "C")
        ipc.wait_debug(
            lambda d: (
                d.get("hudMode") == "comments"
                and d.get("bangumiSubjectId") == 400602
                and d.get("hudTotalItems") == 2
            ),
            "keypress C lazy bangumi + comments HUD",
        )
        ipc.cmd("keypress", "ESC")
        ipc.wait_debug(lambda d: d.get("hudMode") == "none", "ESC close comments HUD")

        ipc.cmd("keypress", "M")
        ipc.wait_debug(
            lambda d: d.get("hudMode") == "manual_match" and d.get("candidateCount", 0) >= 1,
            "keypress M open manual HUD",
        )
        ipc.cmd("keypress", "ESC")
        ipc.wait_debug(lambda d: d.get("hudMode") == "none", "ESC close manual HUD")

        ipc.cmd("keypress", "Alt+]")
        ipc.wait_debug(lambda d: abs(d.get("offsetSec", 0.0) - 0.5) < 1e-6, "offset_plus +0.5s")
        ipc.cmd("keypress", "Alt+[")
        ipc.wait_debug(lambda d: abs(d.get("offsetSec", 0.0)) < 1e-6, "offset_minus restore 0.0s")

        _verify_p1_sub_modes(ipc, bool(d1.get("secondarySubSupported")), with_srt, with_two_subs, with_ass)
        _verify_p1_hud_and_pause_seek(ipc)

        ipc.cmd("quit")
        ipc.close()
        p1.wait(timeout=5)
        wait_until(
            lambda: not is_pid_alive(daemon_pid1),
            f"daemon pid {daemon_pid1} exits after clean quit",
            timeout=2.5,
            interval=0.05,
        )
        print(
            f"  PASS clean quit + keypress C/M/D/ESC + dual-mode + HUD checks "
            f"(daemon {daemon_pid1} exited cleanly)"
        )
    except Exception:
        p1.kill()
        out, _ = p1.communicate()
        print("mpv stdout/stderr:\n", out)
        raise


def _phase2_auto_ipc_sigkill(mpv_bin, lua_script, env_base, plain):
    p2 = popen_mpv(
        [
            mpv_bin,
            "--no-config",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            f"--script={lua_script}",
            "--script-opts=uvu_plugin-debug_state=yes",
            plain,
        ],
        env_base,
    )
    try:
        cand = os.path.join(env_base["XDG_RUNTIME_DIR"], "mh", f"m-{p2.pid}.sock")
        wait_until(
            lambda: os.path.exists(cand),
            f"uvu_plugin.lua auto-create IPC socket for pid {p2.pid}",
            timeout=4.0,
            interval=0.05,
        )
        assert (os.stat(os.path.dirname(cand)).st_mode & 0o077) == 0, "auto-created runtime dir must be 0700"
        ipc2 = IpcClient(cand)
        daemon_pid2 = ipc2.wait_debug(lambda d: d.get("renderMode") == "sub-add", "auto-ipc sub-add")["pid"]
        ipc2.close()

        os.kill(p2.pid, signal.SIGKILL)
        p2.wait(timeout=5)
        p2 = None
        wait_until(
            lambda: not is_pid_alive(daemon_pid2),
            f"daemon pid {daemon_pid2} reaped after mpv SIGKILL",
            timeout=2.5,
            interval=0.05,
        )
        print(
            f"  PASS auto-IPC socket creation + zero-zombie after mpv SIGKILL (daemon {daemon_pid2} reaped)"
        )
    finally:
        stop_proc(p2)


def _phase3_prod_default_no_debug(mpv_bin, lua_script, env_base, plain, td):
    sock3 = os.path.join(td, f"mpv3_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    p3 = popen_mpv(
        [
            mpv_bin,
            "--no-config",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            f"--input-ipc-server={sock3}",
            f"--script={lua_script}",
            plain,
        ],
        env_base,
    )
    try:
        ipc3 = IpcClient(sock3)
        ipc3.wait_prop(
            "user-data/uvu-danmaku-sid",
            lambda v: isinstance(v, (int, float)) and v > 0,
            "prod UvU Danmaku track",
            timeout=10.0,
        )
        ipc3.assert_prop_stays(
            "user-data/uvu-osd-debug", lambda v: v is None, 0.35, "zero user-data/uvu-osd-debug in prod mode"
        )
        ipc3.cmd("quit")
        ipc3.close()
        p3.wait(timeout=5)
        print("  PASS default production mode emits zero user-data/uvu-osd-debug IPC")
    except Exception:
        p3.kill()
        out, _ = p3.communicate()
        print("mpv3 stdout/stderr:\n", out)
        raise


def _phase4_missing_daemon_no_hijack(mpv_bin, lua_script, env_base, plain, td):
    sock4 = os.path.join(td, f"mpv4_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    env_no_daemon = {k: v for k, v in env_base.items() if k != "UVU_ANIME_BIN"}
    p4 = popen_mpv(
        [
            mpv_bin,
            "--no-config",
            "--vo=null",
            "--ao=null",
            "--pause=yes",
            "--keep-open=yes",
            f"--input-ipc-server={sock4}",
            f"--script={lua_script}",
            "--script-opts=uvu_plugin-daemon_path=/nonexistent/uvu-anime",
            plain,
        ],
        env_no_daemon,
    )
    try:
        ipc4 = IpcClient(sock4)
        ipc4.wait_prop("time-pos", lambda v: v is not None, "mpv4 loaded")
        ipc4.cmd("keypress", "M")
        t_before = float(ipc4.get_prop("time-pos") or 0.0)
        ipc4.cmd("keypress", "RIGHT")
        ipc4.wait_prop(
            "time-pos",
            lambda v: v is not None and float(v) > t_before + 1.0,
            "RIGHT arrow key not hijacked",
            timeout=3.0,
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


def _phase5_single_file_autodiscovery(mpv_bin, lua_script, env_base, plain, td):
    single_dir = os.path.join(td, f"single_{os.path.basename(mpv_bin)}")
    os.makedirs(single_dir, exist_ok=True)
    single_lua = os.path.join(single_dir, "uvu_plugin.lua")
    shutil.copy2(lua_script, single_lua)
    shutil.copy2(env_base["UVU_ANIME_BIN"], os.path.join(single_dir, "uvu-anime"))
    sock5 = os.path.join(td, f"mpv5_{os.path.basename(mpv_bin)}_{os.getpid()}.sock")
    env_auto = {k: v for k, v in env_base.items() if k != "UVU_ANIME_BIN"}
    p5 = popen_mpv(
        [
            mpv_bin,
            "--no-config",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            "--sub-ass-override=force",
            f"--input-ipc-server={sock5}",
            f"--script={single_lua}",
            "--script-opts=uvu_plugin-debug_state=yes",
            plain,
        ],
        env_auto,
    )
    try:
        ipc5 = IpcClient(sock5)
        ipc5.wait_debug(
            lambda d: d.get("renderMode") == "sub-add" and d.get("danmakuCount") == 8,
            "single-file auto-discover sub-add",
        )
        assert ipc5.get_prop("sub-ass-override") in (False, "no")
        ipc5.cmd("keypress", "D")
        ipc5.wait_debug(
            lambda d: d.get("renderMode") == "disabled", "Mode A disable restores sub-ass-override"
        )
        assert ipc5.get_prop("sub-ass-override") == "force"
        ipc5.cmd("quit")
        ipc5.close()
        p5.wait(timeout=5)
        print("  PASS single-file --script auto-discovery + Mode A sub-ass-override=force save/restore")
    except Exception:
        p5.kill()
        out, _ = p5.communicate()
        print("mpv5 stdout/stderr:\n", out)
        raise


def _verify_m1a_admin_and_companion(
    admin_host, admin_ck, admin_csrf, admin_h, mpvhub_bin, m1a_cfg_dir, m1a_rt_dir, env_m1a, p6a_pid
):
    port_only = admin_host.split(":")[1]
    st, _, _, hdrs = http_req_full(
        admin_host, "GET", "/api/auth/session", headers={"Host": f"localhost:{port_only}"}
    )
    assert (
        st == 403
        and hdrs.get("Access-Control-Allow-Origin", "") == ""
        and "frame-ancestors 'none'" in hdrs.get("Content-Security-Policy", "")
    )
    assert (
        http_json(
            admin_host,
            "GET",
            "/api/auth/session",
            headers={"Cookie": admin_ck, "Sec-Fetch-Site": "same-origin"},
        )["csrfToken"]
        == admin_csrf
    )

    insts = http_json(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})["instances"]
    assert len(insts) == 2
    win_a = next(i for i in insts if i["mpvPid"] == p6a_pid)
    assert sorted(e["pluginId"] for e in win_a.get("extensions", [])) == ["demo/second-ext", "uvu/uvu-anime"]
    inst_a = win_a["instanceId"]

    chk_res = json.loads(
        subprocess.check_output(
            [mpvhub_bin, "ext-check", f"--runtime-dir={m1a_rt_dir}", "--json"], env=env_m1a, text=True
        )
    )
    assert len(chk_res) >= 2 and all(r["ok"] for r in chk_res)

    http_json(
        admin_host,
        "POST",
        f"/api/admin/ext/{inst_a}/uvu/uvu-anime/tune",
        {"danmakuOffsetSec": 2.5, "danmakuOpacity": 0.55},
        headers=admin_h,
    )
    cfg_file = os.path.join(m1a_cfg_dir, "script-opts", "uvu_plugin.json")
    assert not os.path.exists(cfg_file)

    schema_obj = http_json(
        admin_host, "GET", f"/api/admin/ext/{inst_a}/uvu/uvu-anime/schema", headers={"Cookie": admin_ck}
    )
    assert schema_obj.get("protocolVersion") == "ext-v1" and schema_obj.get("schemaVersion") == 1
    assert "secretState" in schema_obj and "actions" in schema_obj and "statusItems" in schema_obj
    vals = dict(schema_obj["values"], danmakuOpacity=0.62)
    save_resp = http_json(
        admin_host,
        "POST",
        f"/api/admin/ext/{inst_a}/uvu/uvu-anime/save",
        {"values": vals, "expectedRevision": schema_obj.get("fileRevision")},
        headers=admin_h,
    )
    assert (
        os.path.isfile(cfg_file)
        and save_resp.get("reloadedCount", 0) >= 1
        and (os.stat(cfg_file).st_mode & 0o777) == 0o600
    )
    with open(cfg_file, encoding="utf-8") as fh:
        assert abs(json.load(fh)["danmakuOpacity"] - 0.62) < 1e-6
    assert (
        http_json(
            admin_host,
            "POST",
            f"/api/admin/ext/{inst_a}/uvu/uvu-anime/action",
            {"actionId": "clear_cache"},
            headers=admin_h,
        ).get("ok")
        is True
    )

    comp_info, comp_host, comp_ck, _, comp_h = start_and_pair_companion(admin_host, admin_h)
    assert "<svg " in comp_info["pairing"]["qrSvg"]
    st, _, _ = http_req(comp_host, "GET", "/api/admin/status")
    assert st == 404

    st, raw, _ = http_req(comp_host, "GET", "/api/companion/instances", headers={"Cookie": comp_ck})
    assert st == 200 and len(assert_no_admin_metadata_leaked(raw)["instances"]) == 2

    c_manifest = http_json(
        comp_host,
        "GET",
        f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/companion/manifest",
        headers={"Cookie": comp_ck},
    )
    assert c_manifest.get("protocolVersion") == "ext-v1" and c_manifest.get("schemaVersion") == 1
    assert {t["primitive"] for t in c_manifest.get("tabs", [])} == {"feed", "browser", "controls"}

    def poll_comments():
        obj = http_json(
            comp_host,
            "GET",
            f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/companion/comments",
            headers={"Cookie": comp_ck},
        )
        return obj if obj.get("status") == "ready" else None

    comments_ready = wait_until(poll_comments, "lazy Bangumi comments ready", timeout=5.0, interval=0.15)
    assert comments_ready["total"] == 2 and isinstance(comments_ready["items"][0]["id"], str)
    assert any(
        n.get("kind") == "styled" and n.get("style") == "masked"
        for n in comments_ready["items"][0]["body"]["nodes"]
    )

    st, _, _ = http_req(
        comp_host,
        "POST",
        f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/admin/reload",
        {},
        headers=comp_h,
    )
    assert st == 403
    assert (
        http_json(
            comp_host,
            "POST",
            f"/api/companion/instances/{inst_a}/playback",
            {"action": "toggle_pause"},
            headers=comp_h,
        )["paused"]
        is False
    )
    assert (
        http_json(
            comp_host,
            "POST",
            f"/api/companion/instances/{inst_a}/ext/uvu/uvu-anime/ext/v1/companion/action",
            {"actionId": "offset_delta", "value": 0.5},
            headers=comp_h,
        ).get("ok")
        is True
    )


def _phase6_m1a_dual_plane(mpv_bin, lua_script, env_base, plain, with_srt, td):
    mpvhub_bin = env_base["MPVHUB_BIN"]
    m1a_cfg_dir = os.path.join(td, f"mpv_cfg_{os.path.basename(mpv_bin)}")
    os.makedirs(os.path.join(m1a_cfg_dir, "script-opts"), exist_ok=True)
    m1a_rt_dir = os.path.join(td, f"m1a_rt_{os.getpid()}")
    os.makedirs(m1a_rt_dir, mode=0o700, exist_ok=True)

    env_m1a = {k: v for k, v in env_base.items() if k != "XDG_RUNTIME_DIR"}
    env_m1a["MPVHUB_RUNTIME_DIR"] = m1a_rt_dir
    rt_out = subprocess.check_output(
        [env_base["UVU_ANIME_BIN"], "print-runtime-dir"], env=env_m1a, text=True
    ).strip()
    assert rt_out == m1a_rt_dir and (os.stat(rt_out).st_mode & 0o077) == 0

    sock6a, sock6b = (
        os.path.join(td, f"mpv6a_{os.getpid()}.sock"),
        os.path.join(td, f"mpv6b_{os.getpid()}.sock"),
    )
    p6a = popen_mpv(
        [
            mpv_bin,
            f"--config-dir={m1a_cfg_dir}",
            "--vo=null",
            "--ao=null",
            "--pause=yes",
            "--keep-open=yes",
            f"--input-ipc-server={sock6a}",
            f"--script={lua_script}",
            "--script-opts=uvu_plugin-debug_state=yes",
            plain,
        ],
        env_m1a,
    )
    p6b = popen_mpv(
        [
            mpv_bin,
            f"--config-dir={m1a_cfg_dir}",
            "--vo=null",
            "--ao=null",
            "--pause=yes",
            "--keep-open=yes",
            f"--input-ipc-server={sock6b}",
            f"--script={lua_script}",
            "--script-opts=uvu_plugin-debug_state=yes",
            with_srt,
        ],
        env_m1a,
    )
    p_studio, second_srv, second_reg_path = None, None, None
    try:
        p_studio, admin_host, admin_ck, admin_csrf, admin_h = start_studio_and_auth(
            mpvhub_bin, m1a_cfg_dir, m1a_rt_dir, env_m1a
        )
        ipc6a, ipc6b = IpcClient(sock6a), IpcClient(sock6b)
        ipc6a.wait_debug(lambda d: d.get("danmakuCount") == 8, "multi-window mpv6a danmaku loaded")
        ipc6b.wait_debug(lambda d: d.get("danmakuCount") == 8, "multi-window mpv6b danmaku loaded")

        second_srv, second_reg_path = start_second_ext(m1a_rt_dir, m1a_cfg_dir, p6a.pid, sock6a)
        _verify_m1a_admin_and_companion(
            admin_host, admin_ck, admin_csrf, admin_h, mpvhub_bin, m1a_cfg_dir, m1a_rt_dir, env_m1a, p6a.pid
        )

        ipc6a.cmd("quit")
        ipc6b.cmd("quit")
        ipc6a.close()
        ipc6b.close()
        p6a.wait(timeout=5)
        p6b.wait(timeout=5)
        print("  PASS M1A multi-window real mpv + Studio ext-v1 + Companion QR/lazy Bangumi/isolation E2E")
    finally:
        if second_srv is not None:
            second_srv.shutdown()
        if second_reg_path and os.path.exists(second_reg_path):
            os.remove(second_reg_path)
        for proc in (p6a, p6b, p_studio):
            stop_proc(proc)


def _phase7_m1b_config_and_preview(mpv_bin, env_base, plain, td):
    mpvhub_bin = env_base["MPVHUB_BIN"]
    m1b_cfg_dir = os.path.join(td, f"m1b_cfg_{os.path.basename(mpv_bin)}")
    m1b_rt_dir = os.path.join(td, f"m1b_rt_{os.getpid()}")
    os.makedirs(m1b_cfg_dir, exist_ok=True)
    os.makedirs(m1b_rt_dir, mode=0o700, exist_ok=True)
    with open(os.path.join(m1b_cfg_dir, "extra_user.conf"), "w", encoding="utf-8") as fh:
        fh.write("keep-open=yes\n")
    orig_conf_text = (
        '# User original mpv.conf\ninclude="~~/extra_user.conf"\n'
        "profile=gpu-hq\n\n[custom-profile]\ndeband=no\n"
    )
    orig_conf_path = os.path.join(m1b_cfg_dir, "mpv.conf")
    with open(orig_conf_path, "w", encoding="utf-8") as fh:
        fh.write(orig_conf_text)

    doc_json = json.loads(
        subprocess.check_output(
            [mpvhub_bin, "doctor", f"--mpv-config-dir={m1b_cfg_dir}", f"--mpv-bin={mpv_bin}", "--json"],
            env=env_base,
            text=True,
        )
    )
    assert (
        any(f["id"] == "deprecated-gpu-hq" for f in doc_json["findings"])
        and read_text(orig_conf_path) == orig_conf_text
    )

    p_studio2, h2, _, _, auth_h = start_studio_and_auth(mpvhub_bin, m1b_cfg_dir, m1b_rt_dir, env_base)
    p7 = None
    try:
        env_obj = http_json(h2, "GET", "/api/admin/env?q=deband", headers=auth_h)
        assert env_obj["capabilities"]["optionCount"] > 200 and any(
            o["name"] == "deband" for o in env_obj["options"]
        )

        conf_state = http_json(h2, "GET", "/api/admin/mpvconf", headers=auth_h)
        bad_commit = http_json(
            h2,
            "POST",
            "/api/admin/mpvconf/commit",
            {
                "globalOptions": {"not-a-real-mpvhub-opt": "999"},
                "expectedMpvConfRevision": conf_state["mpvConfRevision"],
                "expectedManagedRevision": conf_state["managedRevision"],
            },
            headers=auth_h,
            expect=422,
        )
        assert bad_commit["dryRun"]["ok"] is False

        snap_id = http_json(
            h2,
            "POST",
            "/api/admin/mpvconf/commit",
            {
                "globalOptions": {"deband": "yes", "volume": "77"},
                "expectedMpvConfRevision": conf_state["mpvConfRevision"],
                "expectedManagedRevision": conf_state["managedRevision"],
                "reason": "e2e-m1b-test",
            },
            headers=auth_h,
        )["snapshot"]["id"]

        sock7 = os.path.join(td, f"mpv7_{os.getpid()}.sock")
        p7 = popen_mpv(
            [
                mpv_bin,
                f"--config-dir={m1b_cfg_dir}",
                "--load-scripts=no",
                "--vo=null",
                "--ao=null",
                "--pause=yes",
                "--keep-open=yes",
                f"--input-ipc-server={sock7}",
                plain,
            ],
            env_base,
        )
        ipc7 = IpcClient(sock7)
        assert ipc7.get_prop("deband") is True and abs(float(ipc7.get_prop("volume")) - 77.0) < 0.5

        http_json(h2, "POST", "/api/admin/preview/attach", {"mpvSocket": sock7}, headers=auth_h)
        http_json(h2, "POST", "/api/admin/preview/apply", {"key": "brightness", "value": 15}, headers=auth_h)
        assert abs(float(ipc7.get_prop("brightness")) - 15.0) < 0.5
        http_json(h2, "POST", "/api/admin/preview/stop", {"commit": False}, headers=auth_h)
        assert abs(float(ipc7.get_prop("brightness")) - 0.0) < 0.5 and p7.poll() is None
        ipc7.cmd("quit")
        ipc7.close()
        p7.wait(timeout=5)
        p7 = None

        http_json(h2, "POST", "/api/admin/mpvconf/rollback", {"snapshotId": snap_id}, headers=auth_h)
        assert read_text(orig_conf_path) == orig_conf_text and not os.path.exists(
            os.path.join(m1b_cfg_dir, ".mpvhub", "managed.mpv.conf")
        )
        print(
            "  PASS M1B Doctor + Introspection + [default]+include real mpv + "
            "DryRun + PropertyGuard + Snapshot rollback E2E"
        )
    finally:
        stop_proc(p7)
        stop_proc(p_studio2)


def run_suite_for_mpv(mpv_bin, lua_script, env_base, videos, td):
    plain, with_srt, _, _ = videos
    ver_out = subprocess.check_output(
        [mpv_bin, "--version"], text=True, encoding="utf-8", errors="replace"
    ).splitlines()[0]
    print(f"Running integration suite on {mpv_bin} ({ver_out})...")
    _phase1_danmaku_hud_clean_quit(mpv_bin, lua_script, env_base, videos, td)
    _phase2_auto_ipc_sigkill(mpv_bin, lua_script, env_base, plain)
    _phase3_prod_default_no_debug(mpv_bin, lua_script, env_base, plain, td)
    _phase4_missing_daemon_no_hijack(mpv_bin, lua_script, env_base, plain, td)
    _phase5_single_file_autodiscovery(mpv_bin, lua_script, env_base, plain, td)
    _phase6_m1a_dual_plane(mpv_bin, lua_script, env_base, plain, with_srt, td)
    _phase7_m1b_config_and_preview(mpv_bin, env_base, plain, td)
    run_phase8_m2_signed_marketplace(mpv_bin, env_base, plain, td)
    run_phase9_inputconf_and_lang(mpv_bin, env_base, plain, td)


def main():
    parser = argparse.ArgumentParser(description="Portable vanilla mpv integration test suite")
    parser.add_argument("--mpv-bins", action="append", help="Comma-separated or repeated mpv binary paths")
    args = parser.parse_args()
    if not shutil.which("ffmpeg"):
        raise RuntimeError("ffmpeg not found in PATH; required to synthesize test streams")

    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    lua_script = os.path.join(root, "plugins", "uvu-anime", "uvu_plugin.lua")
    mpv_bins = resolve_mpv_bins(args.mpv_bins)

    srv = QuietHTTPServer(("127.0.0.1", 0), MockHandler)
    port = srv.server_address[1]
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    try:
        with tempfile.TemporaryDirectory() as td:
            env_anime = os.environ.get("UVU_ANIME_BIN", "").strip()
            if env_anime:
                assert os.path.isfile(env_anime), f"UVU_ANIME_BIN does not exist: {env_anime}"
                anime_bin = env_anime
            else:
                anime_bin = os.path.join(td, "uvu-anime")
                subprocess.run(
                    ["go", "build", "-o", anime_bin, "./plugins/uvu-anime/cmd/uvu-anime"],
                    cwd=root,
                    check=True,
                )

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
            runtime_dir, cache_dir = os.path.join(td, "xdg-runtime"), os.path.join(td, "cache")
            os.makedirs(runtime_dir, mode=0o700, exist_ok=True)
            os.makedirs(cache_dir, exist_ok=True)
            env = dict(
                os.environ,
                XDG_RUNTIME_DIR=runtime_dir,
                UVU_CACHE_DIR=cache_dir,
                UVU_ANIME_BIN=anime_bin,
                MPVHUB_BIN=hub_bin,
                MPVHUB_REGTOOL_BIN=regtool_bin,
                UVU_DANDANPLAY_BASE_URL=f"http://127.0.0.1:{port}",
                UVU_BANGUMI_BASE_URL=f"http://127.0.0.1:{port}",
                UVU_BANGUMI_NEXT_URL=f"http://127.0.0.1:{port}/p1",
                UVU_PROMPT_CMD="echo 葬送的芙莉莲",
            )
            for mpv_bin in mpv_bins:
                run_suite_for_mpv(mpv_bin, lua_script, env, videos, td)
        print(f"ALL VANILLA MPV INTEGRATION TESTS PASSED ON {len(mpv_bins)} BINARY/BINARIES!")
    finally:
        srv.shutdown()


if __name__ == "__main__":
    main()
