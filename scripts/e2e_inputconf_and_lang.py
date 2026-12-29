#!/usr/bin/env python3
"""Cross-platform real-mpv E2E regression suite for v1.4.0 input.conf + slang/alang presets.

Runs standalone (`python scripts/e2e_inputconf_and_lang.py`) on Windows/Linux/macOS or via
`run_phase9_inputconf_and_lang(...)` imported by `scripts/test-mpv-integration.py`.
"""

import argparse
import contextlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time

_SCRIPTS_DIR = os.path.dirname(os.path.abspath(__file__))
if _SCRIPTS_DIR not in sys.path:
    sys.path.insert(0, _SCRIPTS_DIR)

from mpv_e2e_harness import (  # noqa: E402
    IpcClient,
    http_json,
    popen_mpv,
    read_text,
    start_studio_and_auth,
    stop_proc,
)

ANCHOR_BEGIN = "# >>> mpvhub-managed-begin (managed by mpvhub, do not edit inside) >>>"
ANCHOR_END = "# <<< mpvhub-managed-end <<<"
SEED_INPUT_CONF = "\n".join(
    [
        "# User custom shortcuts (preserved verbatim)",
        "SPACE cycle pause #! Playback > Toggle Pause",
        ANCHOR_BEGIN,
        "# --- Plugin: demo/test-plug ---",
        "d script-binding demo/toggle # Managed demo shortcut",
        ANCHOR_END,
        "",
    ]
)


def _find_mpv_bin(explicit: str = "") -> str:
    cands = [explicit, os.environ.get("MPV_BIN", "")]
    for name in ("mpv.exe", "mpv") if os.name == "nt" else ("mpv",):
        if found := shutil.which(name):
            cands.append(found)
    if os.name == "nt":
        pf, la = os.environ.get("PROGRAMFILES", r"C:\Program Files"), os.environ.get("LOCALAPPDATA", "")
        cands.extend(
            [
                os.path.join(pf, "MPV Player", "mpv.exe"),
                r"C:\Program Files\MPV Player\mpv.exe",
                os.path.join(la, "Programs", "MPV Player", "mpv.exe"),
                os.path.join(la, "Microsoft", "WinGet", "Links", "mpv.exe"),
            ]
        )
    for c in cands:
        if c and os.path.isfile(c):
            return os.path.abspath(c)
    raise RuntimeError("mpv binary not found; pass --mpv-bin or set MPV_BIN")


def _find_go_bin() -> str:
    if found := shutil.which("go"):
        return found
    win_go = r"C:\Program Files\Go\bin\go.exe"
    if os.name == "nt" and os.path.isfile(win_go):
        return win_go
    raise RuntimeError("go binary not found; install Go or pass --mpvhub-bin")


def _ipc_target(td: str, tag: str) -> str:
    if os.name == "nt":
        return rf"\\.\pipe\mpvhub-e2e-ic-{os.getpid()}-{tag}"
    return os.path.join(td, f"mpv_ic_{tag}_{os.getpid()}.sock")


def _register_mpv_window(rt_dir: str, cfg_dir: str, pid: int, ipc_target: str, title: str) -> str:
    inst_dir = os.path.join(rt_dir, "instances")
    os.makedirs(inst_dir, mode=0o700, exist_ok=True)
    win_id = f"mpv-{pid}"
    rec_path = os.path.join(inst_dir, f"{win_id}.json")
    rec = {
        "instanceId": win_id,
        "role": "mpv",
        "pid": pid,
        "mpvPid": pid,
        "mpvSocket": ipc_target,
        "mpvConfigDir": cfg_dir,
        "mediaTitle": title,
        "startedAt": int(time.time() * 1000),
    }
    with open(rec_path, "w", encoding="utf-8") as fh:
        json.dump(rec, fh)
    if os.name != "nt":
        os.chmod(rec_path, 0o600)
    return win_id


def _launch_mpv_window(mpv_bin, cfg_dir, ipc_target, env, extra_args, media_path):
    args = [
        mpv_bin,
        f"--config-dir={cfg_dir}",
        "--load-scripts=no",
        "--osc=no",
        "--vo=null",
        "--ao=null",
        "--force-window=no",
        f"--input-ipc-server={ipc_target}",
        *extra_args,
    ]
    args.extend(["--pause=yes", "--keep-open=yes", media_path] if media_path else ["--idle=yes"])
    proc = popen_mpv(args, env)
    ipc = IpcClient(ipc_target, timeout=10.0)
    assert ipc.get_prop("pid") == proc.pid, f"IPC pid mismatch for {ipc_target}"
    return proc, ipc


def _has_live_key(bindings: list[dict], key: str, cmd_substr: str = "") -> bool:
    return any(
        b.get("key") == key and (not cmd_substr or cmd_substr in str(b.get("cmd", ""))) for b in bindings
    )


def _verify_safe_commit_and_live_guard(api, input_path: str, win_std: str, win_custom: str):
    state = api("GET", "/api/admin/inputconf")
    for k in ("fileRevision", "catalog", "pluginTargets", "conflicts", "snapshots"):
        assert k in state, f"GET /api/admin/inputconf missing {k!r}"
    assert state["env"]["mpvFound"] is True and len(state["catalog"]) >= 10
    target_cmds = {t.get("command") for t in state["pluginTargets"]}
    assert len(state["pluginTargets"]) >= 4 and len(state["conflicts"]) >= 1
    assert {"script-message mpvhub-open", "script-binding stats/display-stats"} <= target_cmds

    # Exercise BOTH an empty-comment keybind (F7 -> 2-arg IPC) and a commented keybind
    # (F12 -> 3-arg IPC on mpv >= 0.40, falling back to 2-arg IPC on mpv 0.37-0.39).
    edits = [
        {"op": "upsert", "lineNo": 0, "section": "", "key": "F7", "command": 'show-text "e2e-plain"'},
        {
            "op": "upsert",
            "lineNo": 0,
            "section": "",
            "key": "F12",
            "command": 'show-text "e2e-ok"',
            "comment": "e2e-live-note",
        },
    ]
    staged = api("POST", "/api/admin/inputconf/stage", {"edits": edits})
    assert staged["ok"] is True and staged["dryRun"]["ok"] is True
    assert not any(i.get("severity") == "error" for i in (staged["dryRun"].get("issues") or []))
    assert staged["liveApplicableCount"] == 2 and staged["restartRequired"] is False

    committed = api(
        "POST",
        "/api/admin/inputconf/commit",
        {"edits": edits, "expectedRevision": state["fileRevision"], "reason": "e2e-safe-f7-f12"},
    )
    snap_before_f12 = committed["snapshot"]["id"]
    applied, skipped = committed["liveAppliedWindows"], committed["skippedCustomInputConfWindows"]
    assert win_std in applied and win_custom in skipped and win_custom not in applied

    disk = read_text(input_path)
    assert "# User custom shortcuts (preserved verbatim)" in disk and "#! Playback > Toggle Pause" in disk
    assert ANCHOR_BEGIN in disk and ANCHOR_END in disk
    assert disk.index('F7 show-text "e2e-plain"') > disk.index(ANCHOR_END)
    assert disk.index('F12 show-text "e2e-ok" # e2e-live-note') > disk.index(ANCHOR_END)

    live_std = api("GET", f"/api/admin/inputconf/live?windowId={win_std}")
    assert live_std["customInputConf"] is False
    assert _has_live_key(live_std["bindings"], "F7", "e2e-plain")
    assert _has_live_key(live_std["bindings"], "F12", "e2e-ok")

    live_custom = api("GET", f"/api/admin/inputconf/live?windowId={win_custom}")
    assert live_custom["customInputConf"] is True
    assert not _has_live_key(live_custom["bindings"], "F7")
    assert not _has_live_key(live_custom["bindings"], "F12")
    return committed, snap_before_f12


def _verify_anchor_and_dryrun_rules(api, input_path: str, cur_state: dict) -> dict:
    # 3. Managed anchor protection (line 5 is `d script-binding demo/toggle` inside anchor)
    for op_edit in (
        {"op": "upsert", "lineNo": 5, "key": "d", "command": "show-text hijacked"},
        {"op": "delete", "lineNo": 5},
    ):
        err_s = api("POST", "/api/admin/inputconf/stage", {"edits": [op_edit]}, expect=400)
        err_c = api(
            "POST",
            "/api/admin/inputconf/commit",
            {"edits": [op_edit], "expectedRevision": cur_state["fileRevision"]},
            expect=400,
        )
        assert err_s["error"] == "managed_anchor_protected" and err_c["error"] == "managed_anchor_protected"

    # 4a. Newly introduced invalid mpv command blocked with 422 dry_run_failed
    bad_edit = [{"op": "upsert", "lineNo": 0, "key": "F10", "command": "bogus-e2e-cmd-xyz 123"}]
    assert api("POST", "/api/admin/inputconf/stage", {"edits": bad_edit})["dryRun"]["ok"] is False
    bad_commit = api(
        "POST",
        "/api/admin/inputconf/commit",
        {"edits": bad_edit, "expectedRevision": cur_state["fileRevision"]},
        expect=422,
    )
    assert bad_commit["error"] == "dry_run_failed" and bad_commit["dryRun"]["ok"] is False

    # 4b. Pre-existing invalid line on disk downgraded to [pre-existing] warning on unrelated valid save
    with open(input_path, "a", encoding="utf-8") as fh:
        fh.write("F9 bogus-preexisting-cmd-xyz 456\n")
    refreshed = api("GET", "/api/admin/inputconf")
    ok_edit = [{"op": "upsert", "lineNo": 0, "key": "F8", "command": 'show-text "valid-despite-pre"'}]
    pre_stage = api("POST", "/api/admin/inputconf/stage", {"edits": ok_edit})
    assert pre_stage["dryRun"]["ok"] is True
    issues = pre_stage["dryRun"].get("issues") or []
    assert any(
        i.get("severity") == "warning" and str(i.get("message", "")).startswith("[pre-existing]")
        for i in issues
    ), f"expected [pre-existing] warning downgrade, got {issues}"
    return api(
        "POST",
        "/api/admin/inputconf/commit",
        {"edits": ok_edit, "expectedRevision": refreshed["fileRevision"]},
    )


def _verify_high_risk_and_rollback(api, input_path: str, cur_state: dict, win_std: str, snap_before_f12: str):
    # 5. High-risk OS-exec gate (422 -> acknowledgeHighRisk=True -> disk only, NEVER live-pushed!)
    hr_edit = [{"op": "upsert", "lineNo": 0, "key": "F11", "command": 'run "echo" "nope"'}]
    hr_stage = api("POST", "/api/admin/inputconf/stage", {"edits": hr_edit})
    assert len(hr_stage["highRiskChanges"]) == 1 and hr_stage["liveApplicableCount"] == 0
    assert hr_stage["restartRequired"] is True

    hr_blocked = api(
        "POST",
        "/api/admin/inputconf/commit",
        {"edits": hr_edit, "expectedRevision": cur_state["fileRevision"]},
        expect=422,
    )
    assert hr_blocked["error"] == "high_risk_confirmation_required"
    assert len(hr_blocked["highRiskChanges"]) == 1

    hr_ok = api(
        "POST",
        "/api/admin/inputconf/commit",
        {"edits": hr_edit, "expectedRevision": cur_state["fileRevision"], "acknowledgeHighRisk": True},
    )
    assert hr_ok["liveAppliedWindows"] == [] and 'F11 run "echo" "nope"' in read_text(input_path)
    live_after_hr = api("GET", f"/api/admin/inputconf/live?windowId={win_std}")
    assert not _has_live_key(live_after_hr["bindings"], "F11"), "F11 high-risk keybind leaked to live IPC!"

    # 6. Rollback input.conf cleanly to snap_before_f12
    rb = api("POST", "/api/admin/inputconf/rollback", {"snapshotId": snap_before_f12})
    assert read_text(input_path) == SEED_INPUT_CONF
    assert not any(b.get("key") == "F11" for b in rb["userBindings"])


def _verify_track2_lang_presets(api, cfg_dir: str) -> None:
    conf_state = api("GET", "/api/admin/mpvconf")
    presets = conf_state.get("languagePresets") or []
    assert len(presets) == 6
    anime_zh = next(p for p in presets if p["id"] == "anime-zh-hans")
    opts = {"alang": anime_zh["alang"], "slang": anime_zh["slang"]}

    assert api("POST", "/api/admin/mpvconf/stage", {"globalOptions": opts})["dryRun"]["ok"] is True
    c_ok = api(
        "POST",
        "/api/admin/mpvconf/commit",
        {
            "globalOptions": opts,
            "expectedMpvConfRevision": conf_state["mpvConfRevision"],
            "expectedManagedRevision": conf_state["managedRevision"],
            "reason": "e2e-lang-preset",
        },
    )
    managed_text = read_text(os.path.join(cfg_dir, ".mpvhub", "managed.mpv.conf"))
    assert f"alang={anime_zh['alang']}" in managed_text and f"slang={anime_zh['slang']}" in managed_text

    # Unrelated non-input.conf snapshot MUST be rejected by /api/admin/inputconf/rollback with HTTP 400
    rej = api("POST", "/api/admin/inputconf/rollback", {"snapshotId": c_ok["snapshot"]["id"]}, expect=400)
    assert rej["error"] == "snapshot_missing_input_conf"

    # Clearing both slang & alang ("") resets cleanly
    conf_state2 = api("GET", "/api/admin/mpvconf")
    c_clr = api(
        "POST",
        "/api/admin/mpvconf/commit",
        {
            "globalOptions": {"alang": "", "slang": ""},
            "expectedMpvConfRevision": conf_state2["mpvConfRevision"],
            "expectedManagedRevision": conf_state2["managedRevision"],
        },
    )
    gopts = c_clr["managedState"].get("globalOptions") or {}
    assert "alang" not in gopts and "slang" not in gopts

    # Invalid newline / semicolon slang rejected with HTTP 400
    for bad_slang in ("zh\nrun=evil", "zh;en", "en,bad tag"):
        for ep in ("/api/admin/mpvconf/stage", "/api/admin/mpvconf/commit"):
            api("POST", ep, {"globalOptions": {"slang": bad_slang}}, expect=400)


def run_phase9_inputconf_and_lang(mpv_bin: str, env_base: dict, media_path: str | None, td: str) -> None:
    """Run all 7 real-mpv v1.4.0 input.conf + slang/alang regression checks."""
    mpvhub_bin = env_base["MPVHUB_BIN"]
    tag = os.path.splitext(os.path.basename(mpv_bin))[0]
    work_dir = os.path.join(td, f"p9_ic_{tag}_{os.getpid()}")
    cfg_dir, rt_dir = os.path.join(work_dir, "mpv_cfg"), os.path.join(work_dir, "rt")
    os.makedirs(cfg_dir, exist_ok=True)
    os.makedirs(rt_dir, mode=0o700, exist_ok=True)

    input_path = os.path.join(cfg_dir, "input.conf")
    with open(input_path, "w", encoding="utf-8", newline="\n") as fh:
        fh.write(SEED_INPUT_CONF)
    custom_conf = os.path.join(work_dir, "other_custom.conf")
    with open(custom_conf, "w", encoding="utf-8", newline="\n") as fh:
        fh.write("# custom per-window input.conf\n")

    env = dict(
        env_base,
        MPV_BIN=mpv_bin,
        MPVHUB_SETTINGS_PATH=os.path.join(work_dir, "settings.json"),
        MPVHUB_CACHE_DIR=os.path.join(work_dir, "cache"),
    )
    sock_std, sock_custom = _ipc_target(work_dir, "std"), _ipc_target(work_dir, "custom")
    p_std = p_custom = p_studio = ipc_std = ipc_custom = None
    try:
        p_std, ipc_std = _launch_mpv_window(mpv_bin, cfg_dir, sock_std, env, [], media_path)
        p_custom, ipc_custom = _launch_mpv_window(
            mpv_bin, cfg_dir, sock_custom, env, [f"--input-conf={custom_conf}"], media_path
        )
        win_std = _register_mpv_window(rt_dir, cfg_dir, p_std.pid, sock_std, "Standard mpv Window")
        win_custom = _register_mpv_window(rt_dir, cfg_dir, p_custom.pid, sock_custom, "Custom Conf Window")

        p_studio, host, _, _, auth_h = start_studio_and_auth(mpvhub_bin, cfg_dir, rt_dir, env)

        def api(method, path, body=None, expect=200):
            return http_json(host, method, path, body, headers=auth_h, expect=expect)

        st1, snap_before_f12 = _verify_safe_commit_and_live_guard(api, input_path, win_std, win_custom)
        st2 = _verify_anchor_and_dryrun_rules(api, input_path, st1)
        _verify_high_risk_and_rollback(api, input_path, st2, win_std, snap_before_f12)
        _verify_track2_lang_presets(api, cfg_dir)
        print("  PASS v1.4.0 input.conf + slang/alang real-mpv E2E (7/7 checks)")
    finally:
        for ipc in (ipc_std, ipc_custom):
            if ipc is not None:
                with contextlib.suppress(Exception):
                    ipc.cmd("quit")
                ipc.close()
        for proc in (p_std, p_custom, p_studio):
            stop_proc(proc)


def main() -> None:
    parser = argparse.ArgumentParser(description="Real-mpv E2E regression suite for v1.4.0 input.conf + lang")
    parser.add_argument("--mpv-bin", default="", help="Path to mpv executable")
    parser.add_argument("--mpvhub-bin", default="", help="Path to prebuilt mpvhub executable")
    args = parser.parse_args()

    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    mpv_bin = _find_mpv_bin(args.mpv_bin)
    ver = subprocess.check_output([mpv_bin, "--version"], text=True, encoding="utf-8", errors="replace")
    print(f"Running v1.4.0 input.conf & lang presets E2E against {mpv_bin} ({ver.splitlines()[0]})...")

    with tempfile.TemporaryDirectory(prefix="mpvhub-v14-e2e-") as td:
        hub_bin = args.mpvhub_bin.strip() or os.environ.get("MPVHUB_BIN", "").strip()
        if not hub_bin:
            hub_bin = os.path.join(td, "mpvhub.exe" if os.name == "nt" else "mpvhub")
            subprocess.run(
                [_find_go_bin(), "build", "-tags", "embed_webui", "-o", hub_bin, "./cmd/mpvhub"],
                cwd=root,
                env=dict(os.environ, CGO_ENABLED="0"),
                check=True,
            )
        assert os.path.isfile(hub_bin), f"mpvhub binary not found: {hub_bin}"
        run_phase9_inputconf_and_lang(mpv_bin, dict(os.environ, MPVHUB_BIN=hub_bin), None, td)
    print("ALL v1.4.0 REAL-MPV E2E CHECKS PASSED!")


if __name__ == "__main__":
    main()
