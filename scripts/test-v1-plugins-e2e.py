#!/usr/bin/env python3
"""
Real Vanilla mpv End-to-End Proof Suite for ALL First-Party Plugins:
  1. mpvhub/sub-pause     (L1 · Pure MuJS .js, zero optionsSchema, Preexisting preservation)
  2. mpvhub/chapter-skip  (L2 · Pure Lua, full optionsSchema + offline 0600 secret + slot:sponsor-skip)
  3. mpvhub/sharpen-lite  (Shader · GLSL, 5-stage deterministic shader ordering)
  4. mpvhub/file-remote   (L3 · Python 3 stdlib, TCP loopback + non-JSON .conf + Unicode browser + security)
  5. mpvhub/bookmarks     (L3 · Zero-dep Go, Unix 0600 + write-only 0600 secret env-never-written + controls)
  6. 6 Core Lua L2 Plugins (via scripts/e2e_six_lua_plugins.py)
  + TRIPLE CONCURRENT L3 extensions (uvu-anime + file-remote + bookmarks) in ONE real mpv window!

Also validates live wire responses (including /ext/v1/health displayNameL10n & /ext/v1/admin/reload)
against docs/schemas/ext-v1.schema.json with jsonschema (Draft 2020-12).
"""

import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
import threading
from urllib.parse import quote

_SCRIPTS_DIR = os.path.dirname(os.path.abspath(__file__))
if _SCRIPTS_DIR not in sys.path:
    sys.path.insert(0, _SCRIPTS_DIR)

from e2e_integration_mock import MockAnimeHandler  # noqa: E402
from e2e_six_lua_plugins import (  # noqa: E402
    install_bookmarks_plugin,
    install_stub_upscale,
    prepare_v1_e2e_binaries,
    run_six_lua_plugins_e2e,
)
from mpv_e2e_harness import (  # noqa: E402
    IpcClient,
    QuietHTTPServer,
    assert_no_admin_metadata_leaked,
    ext_rpc_req,
    host_goarch,
    host_goos,
    http_json,
    http_req,
    is_pid_alive,
    popen_mpv,
    read_json,
    read_text,
    start_and_pair_companion,
    start_studio_and_auth,
    stop_proc,
    synthesize_media,
    validate_def,
    validate_def_rejects,
    wait_until,
)


def _phase1_install_showcase_plugins(mpv_bin, mpvhub_bin, regtool_bin, bookmarks_bin, root, td, goos, goarch):
    print(
        "[1/6] Linting, packing, and installing all 5 showcase plugins "
        "via mpvhub-regtool & mpvhub install --local..."
    )
    pkgs_out, cfg_dir, rt_dir, cache_dir = (
        os.path.join(td, "pkgs"),
        os.path.join(td, "mpv_cfg"),
        os.path.join(td, "rt"),
        os.path.join(td, "cache"),
    )
    os.makedirs(pkgs_out, exist_ok=True)
    os.makedirs(os.path.join(cfg_dir, "script-opts"), exist_ok=True)
    os.makedirs(rt_dir, mode=0o700, exist_ok=True)
    os.makedirs(cache_dir, exist_ok=True)

    preexist_conf = "# My custom pre-existing config\nauto-pause=yes\nmin-duration=0.10\n"
    with open(os.path.join(cfg_dir, "script-opts", "sub_pause.conf"), "w", encoding="utf-8") as fh:
        fh.write(preexist_conf)
    with open(os.path.join(cfg_dir, "mpv.conf"), "w", encoding="utf-8") as fh:
        fh.write("# User mpv.conf\nkeep-open=yes\n")
    with open(os.path.join(cfg_dir, "input.conf"), "w", encoding="utf-8") as fh:
        fh.write("#menu: Keep User Comment\nSPACE cycle pause\n")

    install_stub_upscale(mpv_bin, mpvhub_bin, regtool_bin, td, pkgs_out, cfg_dir)
    for slug in ("sub-pause", "chapter-skip", "sharpen-lite", "file-remote"):
        pdir = os.path.join(root, "plugins", slug)
        mpath = os.path.join(pdir, "manifest.yaml")
        subprocess.run([regtool_bin, "lint", "--draft", mpath], check=True, stdout=subprocess.PIPE)
        subprocess.run([regtool_bin, "lint", "--draft", pdir], check=True, stdout=subprocess.PIPE)
        tgz = os.path.join(pkgs_out, f"{slug}.tar.gz")
        p1 = json.loads(
            subprocess.check_output([regtool_bin, "pack", "--src", pdir, "--out", tgz], text=True)
        )
        if slug == "sub-pause":
            p2 = json.loads(
                subprocess.check_output(
                    [
                        regtool_bin,
                        "pack",
                        "--src",
                        pdir,
                        "--out",
                        os.path.join(pkgs_out, f"{slug}-dup.tar.gz"),
                    ],
                    text=True,
                )
            )
            assert p1["sha256"] == p2["sha256"], "Deterministic pack SHA-256 mismatch!"
        subprocess.run(
            [
                mpvhub_bin,
                "install",
                "--local",
                f"--mpv-config-dir={cfg_dir}",
                f"--mpv-bin={mpv_bin}",
                mpath,
                tgz,
            ],
            check=True,
            stdout=subprocess.PIPE,
        )

    install_bookmarks_plugin(
        mpv_bin, mpvhub_bin, regtool_bin, bookmarks_bin, root, td, pkgs_out, cfg_dir, goos, goarch
    )

    assert read_text(os.path.join(cfg_dir, "script-opts", "sub_pause.conf")) == preexist_conf
    assert os.path.isfile(
        os.path.join(cfg_dir, ".mpvhub", "templates", "mpvhub__sub-pause", "script-opts", "sub_pause.conf")
    )
    for slug in ("sub-pause", "chapter-skip", "sharpen-lite", "file-remote", "bookmarks"):
        doc_dir = os.path.join(cfg_dir, ".mpvhub", "docs", f"mpvhub__{slug}")
        assert os.path.isfile(os.path.join(doc_dir, "LICENSE")) and os.path.isfile(
            os.path.join(doc_dir, "README.md")
        )
    assert not os.path.exists(os.path.join(cfg_dir, "README.md"))
    managed = read_text(os.path.join(cfg_dir, ".mpvhub", "managed.mpv.conf"))
    assert -1 < managed.find("stub_upscale.glsl") < managed.find("mpvhub_sharpen_lite.glsl")
    inp_txt = read_text(os.path.join(cfg_dir, "input.conf"))
    for binding in (
        "Alt+k script-message mpvhub-chapter-skip-toggle",
        "Alt+Shift+k script-message mpvhub-chapter-skip-now",
        "Alt+n script-message mpvhub-sub-pause-toggle",
        "Alt+b script-message mpvhub-bookmarks-add #! Bookmarks > Add Bookmark",
    ):
        assert binding in inp_txt
    installed_bm_bin = os.path.join(cfg_dir, "scripts", "mpvhub_bookmarks", "mpvhub-bookmarks")
    assert os.path.isfile(installed_bm_bin) and (os.stat(installed_bm_bin).st_mode & stat.S_IXUSR)
    assert (
        len(
            json.loads(
                subprocess.check_output(
                    [mpvhub_bin, "list", f"--mpv-config-dir={cfg_dir}", "--json"], text=True
                )
            )["packages"]
        )
        == 6
    )
    print(
        "  PASS [1/6] All 5 showcase plugins linted, packed, and locally installed "
        "(Preexisting, docs archive, 5-stage shader order, 0755 executable)"
    )
    return cfg_dir, rt_dir, cache_dir


def _phase2_admin_l1_l2(admin_host, admin_ck, admin_h, mpvhub_bin, cfg_dir):
    print("[2/6] Verifying Studio Admin L1 MuJS scan & L2 offline 0600 secret handling...")
    ck_h = {"Cookie": admin_ck}
    init_res = http_json(admin_host, "POST", "/api/admin/init", {"bindKey": "Ctrl+,"}, headers=admin_h)
    assert init_res["bridge"]["installed"] is True and init_res["bridge"]["upToDate"] is True
    assert http_json(admin_host, "GET", "/api/admin/status", headers=ck_h)["bridge"]["upToDate"] is True

    sh_resp = http_json(admin_host, "GET", "/api/admin/store/share/export?name=E2ERig", headers=ck_h)
    assert (
        sh_resp["code"].startswith("mpvhub1:")
        and sh_resp["byteLen"] < 2048
        and "mpvhub/bookmarks" in sh_resp["bundle"]["packages"]
    )
    dec_cli = json.loads(subprocess.check_output([mpvhub_bin, "share", "decode", sh_resp["code"]], text=True))
    assert dec_cli["name"] == "E2ERig" and "mpvhub/sub-pause" in dec_cli["packages"]

    sp_fields = {
        f["key"]: f
        for f in http_json(
            admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/sub-pause", headers=ck_h
        )["fields"]
    }
    assert sp_fields["auto-pause"]["type"] == "bool" and sp_fields["auto-pause"]["value"] == "yes"
    assert sp_fields["min-duration"]["type"] == "number" and sp_fields["osd-color"]["type"] == "color"

    cs_form = http_json(
        admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers=ck_h
    )
    cs_types = {f["key"]: f["type"] for f in cs_form["fields"]}
    assert (
        "categories" not in cs_types and cs_types["enabled"] == "bool" and cs_types["skip_mode"] == "select"
    )
    assert (
        cs_types["max_duration_sec"] == "range"
        and cs_types["osd_color"] == "color"
        and cs_types["sync_api_token"] == "secret"  # noqa: S105
    )

    http_json(
        admin_host,
        "POST",
        "/api/admin/store/script-opts",
        {
            "packageId": "mpvhub/chapter-skip",
            "scriptOptsName": "chapter_skip",
            "updates": {
                "sync_api_token": "TOP_SECRET_CHAPTER_9876",
                "osd_color": "#FFB74D",
            },
            "expectedRevision": cs_form["fileRevision"],
        },
        headers=admin_h,
    )
    cs_conf_path = os.path.join(cfg_dir, "script-opts", "chapter_skip.conf")
    assert (os.stat(cs_conf_path).st_mode & 0o777) == 0o600

    st, raw, _ = http_req(
        admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers=ck_h
    )
    assert st == 200 and b"TOP_SECRET_CHAPTER_9876" not in raw, "L2 GET leaked plaintext secret!"
    cs_form2 = json.loads(raw)
    sec_field = next(f for f in cs_form2["fields"] if f["key"] == "sync_api_token")
    sec_st = sec_field.get("secretState") or {}
    assert (
        sec_field["value"] == ""
        and sec_st.get("configured") is True
        and sec_st.get("source") == "file"
        and "9876" in sec_st.get("maskedHint", "")
    )

    http_json(
        admin_host,
        "POST",
        "/api/admin/store/script-opts",
        {
            "packageId": "mpvhub/chapter-skip",
            "scriptOptsName": "chapter_skip",
            "updates": {"osd_color": "#4CAF50", "sync_api_token": ""},
            "expectedRevision": cs_form2["fileRevision"],
        },
        headers=admin_h,
    )
    assert "TOP_SECRET_CHAPTER_9876" in read_text(cs_conf_path)

    stale_rev = dict(cs_form2["fileRevision"], sha256="0" * 64)
    st, raw, _ = http_req(
        admin_host,
        "POST",
        "/api/admin/store/script-opts",
        {
            "packageId": "mpvhub/chapter-skip",
            "scriptOptsName": "chapter_skip",
            "updates": {"osd_color": "#000000"},
            "expectedRevision": stale_rev,
        },
        headers=admin_h,
    )
    assert (
        st == 409 and b"TOP_SECRET_CHAPTER_9876" not in raw and json.loads(raw).get("secretsRedacted") is True
    )

    rev3 = http_json(
        admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers=ck_h
    )["fileRevision"]
    http_json(
        admin_host,
        "POST",
        "/api/admin/store/script-opts",
        {
            "packageId": "mpvhub/chapter-skip",
            "scriptOptsName": "chapter_skip",
            "updates": {},
            "clearSecrets": ["sync_api_token"],
            "expectedRevision": rev3,
        },
        headers=admin_h,
    )
    sec_field3 = next(
        f
        for f in http_json(
            admin_host, "GET", "/api/admin/store/script-opts?packageId=mpvhub/chapter-skip", headers=ck_h
        )["fields"]
        if f["key"] == "sync_api_token"
    )
    assert (sec_field3.get("secretState") or {}).get("configured") is False
    print(
        "  PASS [2/6] L1 MuJS form scan & L2 offline 0600 write-only secret (mask/preserve/409-redact/clear)"
    )


def _phase3_real_mpv_l1_l2_shader(mpv_bin, cfg_dir, rt_dir, td, media, env, admin_host, admin_ck):
    print("[3/6] Running real vanilla mpv for L1 sub-pause, L2 chapter-skip, and GLSL sharpen-lite...")
    fr_conf_path = os.path.join(cfg_dir, "script-opts", "mpvhub_file_remote.conf")
    with open(fr_conf_path, "w", encoding="utf-8") as fh:
        fh.write(
            "# User comment preserved across ext-v1 saves\n"
            f"root_dir={media['media_root']}\n"
            "media_exts=mkv,mp4,webm,flac\nshow_hidden=no\nsort_by=name\nloop_file=no\nspeed=1.00\n"
        )
    sock1 = os.path.join(td, "mpv_l1l2.sock")
    log1 = os.path.join(td, "mpv_l1l2.log")
    p_mpv1 = popen_mpv(
        [
            mpv_bin,
            f"--config-dir={cfg_dir}",
            "--vo=null",
            "--ao=null",
            "--keep-open=yes",
            f"--input-ipc-server={sock1}",
            f"--log-file={log1}",
            media["sub_mkv"],
        ],
        env,
    )
    try:
        ipc1 = IpcClient(sock1)
        ipc1.wait_prop("user-data/mpvhub-sub-pause-enabled", lambda v: v == "yes", "sub-pause enabled")
        ipc1.wait_prop("pause", lambda v: v is True, "sub-pause automatic pause at subtitle end", timeout=6.0)
        assert ipc1.get_prop("user-data/mpvhub-sub-pause-last-trigger") == "Hello mpvhub sub-pause"
        ipc1.cmd("keypress", "Alt+n")
        ipc1.wait_prop(
            "user-data/mpvhub-sub-pause-enabled", lambda v: v == "no", "sub-pause toggle off via Alt+n"
        )

        shaders = ipc1.get_prop("glsl-shaders") or []
        sh_str = " ".join(shaders) if isinstance(shaders, list) else str(shaders)
        assert -1 < sh_str.find("stub_upscale.glsl") < sh_str.find("mpvhub_sharpen_lite.glsl")

        ipc1.cmd("loadfile", media["chap_mkv"], "replace")
        ipc1.cmd("set_property", "pause", False)
        ipc1.wait_prop(
            "user-data/mpvhub-chapter-skip-last",
            lambda v: v == "Opening",
            "chapter-skip auto-skip Opening",
            timeout=6.0,
        )
        assert float(ipc1.get_prop("time-pos") or 0.0) >= 1.8

        ipc1.cmd("quit")
        ipc1.close()
        p_mpv1.wait(timeout=6)
        p_mpv1 = None
    finally:
        stop_proc(p_mpv1)

    with open(log1, encoding="utf-8", errors="replace") as fh:
        mpv1_log = fh.read()
    bad_cs_logs = [
        ln
        for ln in mpv1_log.splitlines()
        if "[e][chapter_skip]" in ln or "Command 'escape-ass' not found" in ln
    ]
    assert not bad_cs_logs, f"chapter_skip emitted error log lines: {bad_cs_logs}"

    def instances_empty():
        http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
        rem = os.listdir(os.path.join(rt_dir, "instances"))
        if rem:
            raise RuntimeError(f"remaining files: {rem}")
        return True

    wait_until(instances_empty, "p_mpv1 instance cleanup", timeout=6.0)
    print(
        "  PASS [3/6] Real mpv executed L1 MuJS sub-pause (auto-paused on SRT!), "
        "L2 chapter-skip (auto-skipped Opening!), and GLSL 5-stage sharpen-lite"
    )
    return fr_conf_path


def _verify_triple_l3_discovery_and_schemas(
    admin_host, admin_ck, mpvhub_bin, cfg_dir, rt_dir, env, mpv_pid, schema_doc
):
    def find_triple_window():
        st_, raw_, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
        if st_ != 200:
            return None
        for w in json.loads(raw_)["instances"]:
            if w.get("mpvPid") == mpv_pid and sorted(e["pluginId"] for e in w.get("extensions", [])) == [
                "mpvhub/bookmarks",
                "mpvhub/file-remote",
                "uvu/uvu-anime",
            ]:
                return w
        return None

    win = wait_until(find_triple_window, "ONE mpv window mounting all 3 L3 extensions", timeout=12.0)
    win_id = win["instanceId"]

    reg_dir = os.path.join(rt_dir, "instances")
    daemon_pids, ext_recs_by_pid = [], {}
    for fn in os.listdir(reg_dir):
        if not fn.endswith(".json"):
            continue
        rec = read_json(os.path.join(reg_dir, fn))
        validate_def(schema_doc, "instanceRecord", rec, f"instanceRecord/{fn}")
        if rec.get("role") == "extension" and rec.get("mpvPid") == mpv_pid:
            daemon_pids.append(rec["pid"])
            hst, hraw = ext_rpc_req(rec, "GET", "/ext/v1/health")
            assert hst == 200
            hobj = json.loads(hraw)
            validate_def(schema_doc, "healthResponse", hobj, f"healthResponse/{fn}")
            for decl in hobj["extensions"]:
                validate_def(schema_doc, "extensionDecl", decl, f"extensionDecl/{decl['pluginId']}")
                ext_recs_by_pid[decl["pluginId"]] = (rec, decl)
    assert len(daemon_pids) == 3 and sorted(ext_recs_by_pid.keys()) == [
        "mpvhub/bookmarks",
        "mpvhub/file-remote",
        "uvu/uvu-anime",
    ]

    fr_decl = ext_recs_by_pid["mpvhub/file-remote"][1]
    assert isinstance(fr_decl.get("displayNameL10n"), dict) and fr_decl["displayNameL10n"].get("zh-CN")
    for bad_label, bad_l10n in (
        ("invalid locale chars", {"zh!!bad": "Bad"}),
        ("leading whitespace locale", {" zh-CN": "Bad"}),
        ("empty displayNameL10n value", {"zh-CN": ""}),
    ):
        validate_def_rejects(
            schema_doc,
            "extensionDecl",
            dict(fr_decl, displayNameL10n=bad_l10n),
            f"displayNameL10n/{bad_label}",
        )

    chk = json.loads(
        subprocess.check_output(
            [mpvhub_bin, "ext-check", f"--runtime-dir={rt_dir}", "--json"], env=env, text=True
        )
    )
    assert len(chk) == 3 and all(r["ok"] for r in chk)

    schemas = {}
    for pid in ("uvu/uvu-anime", "mpvhub/file-remote", "mpvhub/bookmarks"):
        sc = http_json(
            admin_host, "GET", f"/api/admin/ext/{win_id}/{pid}/schema", headers={"Cookie": admin_ck}
        )
        schemas[pid] = sc
        validate_def(
            schema_doc,
            "adminSchemaResponse",
            {k: v for k, v in sc.items() if k not in ("fileRevision", "resolvedConfigPath")},
            f"adminSchema/{pid}",
        )
        rec, decl = ext_recs_by_pid[pid]
        reload_req = {"configPath": sc.get("resolvedConfigPath") or os.path.join(cfg_dir, decl["configFile"])}
        validate_def(schema_doc, "adminReloadRequest", reload_req, f"adminReloadRequest/{pid}")
        rst, rraw = ext_rpc_req(rec, "POST", "/ext/v1/admin/reload", reload_req)
        assert rst == 200 and b"ENV_ONLY_BOOKMARK_SECRET_42" not in rraw
        robj = json.loads(rraw)
        validate_def(schema_doc, "adminReloadResponse", robj, f"adminReloadResponse/{pid}")
        assert robj.get("ok") is True

    validate_def_rejects(
        schema_doc,
        "adminReloadResponse",
        {"ok": True, "unexpectedSecretField": "nope"},
        "adminReloadResponse/additionalProperties",
    )
    return win_id, daemon_pids, schemas


def _verify_file_remote_admin(
    admin_host, admin_ck, admin_h, win_id, fr_schema, fr_conf_path, media_root, schema_doc
):
    act_bad = http_json(
        admin_host,
        "POST",
        f"/api/admin/ext/{win_id}/mpvhub/file-remote/action",
        {"actionId": "validate_root", "draftValues": {"rootDir": "/nonexistent/mpvhub/path/xyz"}},
        headers=admin_h,
    )
    validate_def(schema_doc, "adminActionResponse", act_bad, "file-remote/action(bad)")
    assert act_bad["ok"] is False and "rootDir" in act_bad.get("fieldErrors", {})

    fr_vals = dict(fr_schema["values"], mediaExts=["mkv", "mp4", "webm", "flac", "ts"])
    save_res = http_json(
        admin_host,
        "POST",
        f"/api/admin/ext/{win_id}/mpvhub/file-remote/save",
        {"values": fr_vals, "expectedRevision": fr_schema.get("fileRevision")},
        headers=admin_h,
    )
    assert save_res.get("reloadedCount", 0) >= 1
    fr_disk = read_text(fr_conf_path)
    assert (
        "# User comment preserved across ext-v1 saves" in fr_disk
        and "media_exts=mkv,mp4,webm,flac,ts" in fr_disk
    )

    fr_fresh = http_json(
        admin_host, "GET", f"/api/admin/ext/{win_id}/mpvhub/file-remote/schema", headers={"Cookie": admin_ck}
    )
    for inj_label, inj_patch in (
        ("rootDir newline injection", {"rootDir": f"{media_root}\nshow_hidden=yes"}),
        ("rootDir CR injection", {"rootDir": f"{media_root}\rshow_hidden=yes"}),
        ("mediaExts newline injection", {"mediaExts": ["mkv\nroot_dir=/etc"]}),
        ("mediaExts path chars", {"mediaExts": ["../mkv"]}),
    ):
        ist, iraw, _ = http_req(
            admin_host,
            "POST",
            f"/api/admin/ext/{win_id}/mpvhub/file-remote/save",
            {
                "values": dict(fr_fresh["values"], **inj_patch),
                "expectedRevision": fr_fresh.get("fileRevision"),
            },
            headers=admin_h,
        )
        assert ist == 400, f"file-remote failed to reject {inj_label}: HTTP {ist} {iraw}"
    fr_after = read_text(fr_conf_path)
    assert "show_hidden=no" in fr_after and "root_dir=/etc" not in fr_after

    fr_opt_form = http_json(
        admin_host,
        "GET",
        "/api/admin/store/script-opts?packageId=mpvhub/file-remote",
        headers={"Cookie": admin_ck},
    )
    http_json(
        admin_host,
        "POST",
        "/api/admin/store/script-opts",
        {
            "packageId": "mpvhub/file-remote",
            "scriptOptsName": "mpvhub_file_remote",
            "updates": {"sort_by": "mtime"},
            "expectedRevision": fr_opt_form["fileRevision"],
        },
        headers=admin_h,
    )
    assert (
        http_json(
            admin_host,
            "GET",
            f"/api/admin/ext/{win_id}/mpvhub/file-remote/schema",
            headers={"Cookie": admin_ck},
        )["values"]["sortBy"]
        == "mtime"
    )


def _verify_bookmarks_admin(admin_host, admin_h, win_id, bm_sc, cfg_dir, schema_doc):
    assert bm_sc["values"].get("syncToken") == ""
    assert (
        bm_sc["secretState"]["syncToken"]["source"] == "env"
        and "T_42" in bm_sc["secretState"]["syncToken"]["maskedHint"]
    )
    bm_act = http_json(
        admin_host,
        "POST",
        f"/api/admin/ext/{win_id}/mpvhub/bookmarks/action",
        {"actionId": "validate_sync", "draftValues": {"syncEndpoint": "http://insecure.example"}},
        headers=admin_h,
    )
    validate_def(schema_doc, "adminActionResponse", bm_act, "bookmarks/action(bad)")
    assert bm_act["ok"] is False and "syncEndpoint" in bm_act.get("fieldErrors", {})

    bm_vals = dict(bm_sc["values"], leadInSec=0.5, syncEndpoint="https://dav.example.com/bookmarks")
    save_res = http_json(
        admin_host,
        "POST",
        f"/api/admin/ext/{win_id}/mpvhub/bookmarks/save",
        {"values": bm_vals, "expectedRevision": bm_sc.get("fileRevision")},
        headers=admin_h,
    )
    assert save_res.get("reloadedCount", 0) >= 1
    bm_json_path = os.path.join(cfg_dir, "script-opts", "mpvhub_bookmarks.json")
    assert (os.stat(bm_json_path).st_mode & 0o777) == 0o600
    assert "ENV_ONLY_BOOKMARK_SECRET_42" not in read_text(bm_json_path), (
        "CRITICAL: env-injected secret written to disk!"
    )

    stale_bm_rev = dict(bm_sc.get("fileRevision") or {}, exists=True, sha256="0" * 64)
    conflict = http_json(
        admin_host,
        "POST",
        f"/api/admin/ext/{win_id}/mpvhub/bookmarks/save",
        {"values": bm_vals, "expectedRevision": stale_bm_rev},
        headers=admin_h,
        expect=409,
    )
    assert conflict.get("secretsRedacted") is True


def _verify_companion_file_remote(comp_host, comp_ck, comp_h, win_id, ipc2, schema_doc):
    fr_base = f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion"
    br_root = http_json(comp_host, "GET", f"{fr_base}/browse", headers={"Cookie": comp_ck})
    validate_def(schema_doc, "browseResponse", br_root, "file-remote/browse(root)")
    root_titles = {it["title"] for it in br_root["items"]}
    assert (
        "playlist.m3u" not in root_titles
        and ".hidden_secret.mkv" not in root_titles
        and ".hidden_dir" not in root_titles
    )
    dir_node = next((it for it in br_root["items"] if it["title"] == "测试目录"), None)
    assert dir_node and dir_node["badge"] == "DIR" and dir_node["expandable"] is True

    br_sub = http_json(
        comp_host,
        "GET",
        f"{fr_base}/browse?parentId={quote(dir_node['id'], safe='')}",
        headers={"Cookie": comp_ck},
    )
    validate_def(schema_doc, "browseResponse", br_sub, "file-remote/browse(sub)")
    assert all(it["title"] != "ignore.txt" for it in br_sub["items"])
    vid_node = next((it for it in br_sub["items"] if it["title"] == "番剧 第01话 [1080p].mkv"), None)
    assert (
        vid_node
        and vid_node["badge"] == "MKV"
        and vid_node["expandable"] is False
        and vid_node.get("actions")[0]["actionId"] == "enqueue_file"
    )

    fr_sel = http_json(
        comp_host,
        "POST",
        f"{fr_base}/select",
        {"id": vid_node["id"], "title": vid_node["title"]},
        headers=comp_h,
    )
    validate_def(schema_doc, "companionMutationResponse", fr_sel, "file-remote/select")
    assert fr_sel.get("refreshView") is True
    ipc2.wait_prop(
        "path", lambda v: isinstance(v, str) and "番剧 第01话 [1080p].mkv" in v, "mpv switched to Unicode MKV"
    )

    enq_res = http_json(
        comp_host,
        "POST",
        f"{fr_base}/action",
        {"actionId": "enqueue_file", "itemId": vid_node["id"]},
        headers=comp_h,
    )
    validate_def(schema_doc, "companionMutationResponse", enq_res, "file-remote/enqueue_file")
    ipc2.wait_prop("playlist-count", lambda v: v is not None and int(v) >= 2, "mpv playlist-count >= 2")

    http_json(comp_host, "POST", f"{fr_base}/tune", {"speed": 1.5, "clientSeq": 100}, headers=comp_h)
    ipc2.wait_prop("speed", lambda v: v is not None and abs(float(v) - 1.5) < 0.05, "mpv speed=1.5")
    http_json(comp_host, "POST", f"{fr_base}/action", {"actionId": "toggle_loop"}, headers=comp_h)
    ipc2.wait_prop("loop-file", lambda v: v in ("inf", True), "mpv loop-file=inf")


def _verify_companion_file_remote_security(
    admin_host, admin_ck, comp_host, comp_ck, comp_h, win_id, media_root, td
):
    fr_base = f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion"
    for seq_i, bad_tune in enumerate(
        ({"rootDir": "/etc"}, {"showHidden": True}, {"mediaExts": ["txt", "m3u"]}), start=200
    ):
        st, raw, _ = http_req(
            comp_host, "POST", f"{fr_base}/tune", dict(bad_tune, clientSeq=seq_i), headers=comp_h
        )
        assert st == 400, f"Companion /tune accepted forbidden admin key {bad_tune}: HTTP {st} {raw}"

    fr_after = http_json(
        admin_host, "GET", f"/api/admin/ext/{win_id}/mpvhub/file-remote/schema", headers={"Cookie": admin_ck}
    )["values"]
    assert (
        fr_after["rootDir"] == media_root
        and fr_after["showHidden"] is False
        and "txt" not in fr_after["mediaExts"]
    )

    for bad_parent in ("..", "测试目录/../../..", "/etc", "escape_dir", ".hidden_dir"):
        st, raw, _ = http_req(
            comp_host,
            "GET",
            f"{fr_base}/browse?parentId={quote(bad_parent, safe='')}",
            headers={"Cookie": comp_ck},
        )
        assert st == 400 and media_root.encode("utf-8") not in raw and td.encode("utf-8") not in raw

    for bad_file in (
        "../outside_secret.mkv",
        "escape_link.mkv",
        "escape_dir/outside_secret.mkv",
        "测试目录/ignore.txt",
        "playlist.m3u",
        ".hidden_secret.mkv",
        ".hidden_dir/inside.mkv",
    ):
        st, raw, _ = http_req(comp_host, "POST", f"{fr_base}/select", {"id": bad_file}, headers=comp_h)
        assert st == 400 and media_root.encode("utf-8") not in raw and td.encode("utf-8") not in raw
        st, _, _ = http_req(
            comp_host,
            "POST",
            f"{fr_base}/action",
            {"actionId": "enqueue_file", "itemId": bad_file},
            headers=comp_h,
        )
        assert st == 400


def _verify_companion_bookmarks_and_playback(comp_host, comp_ck, comp_h, win_id, ipc2, schema_doc):
    bm_base = f"/api/companion/instances/{win_id}/ext/mpvhub/bookmarks/ext/v1/companion"
    ipc2.cmd("seek", 3.0, "absolute")
    ipc2.wait_prop("time-pos", lambda v: v is not None and float(v) >= 2.8, "seek mpv to 3.0s")
    bm_add = http_json(comp_host, "POST", f"{bm_base}/action", {"actionId": "add_bookmark"}, headers=comp_h)
    validate_def(schema_doc, "companionMutationResponse", bm_add, "bookmarks/add_bookmark")
    assert bm_add["state"]["bookmarkCount"] == 1 and bm_add.get("refreshView") is True

    bm_br = http_json(comp_host, "GET", f"{bm_base}/browse", headers={"Cookie": comp_ck})
    validate_def(schema_doc, "browseResponse", bm_br, "bookmarks/browse")
    assert (
        len(bm_br["items"]) == 1
        and ":" in bm_br["items"][0]["badge"]
        and bm_br["items"][0]["actions"][0]["actionId"] == "delete_bookmark"
    )
    bm_id = bm_br["items"][0]["id"]

    ipc2.cmd("seek", 0.2, "absolute")
    ipc2.wait_prop("time-pos", lambda v: v is not None and float(v) <= 0.6, "seek mpv to 0.2s")
    http_json(comp_host, "POST", f"{bm_base}/select", {"id": bm_id}, headers=comp_h)
    ipc2.wait_prop(
        "time-pos", lambda v: v is not None and 2.1 <= float(v) <= 3.2, "mpv jumped to bookmark (~2.5s)"
    )

    bm_del = http_json(
        comp_host,
        "POST",
        f"{bm_base}/action",
        {"actionId": "delete_bookmark", "itemId": bm_id},
        headers=comp_h,
    )
    validate_def(schema_doc, "companionMutationResponse", bm_del, "bookmarks/delete_bookmark")
    assert bm_del.get("refreshView") is True and bm_del["state"]["bookmarkCount"] == 0
    assert len(http_json(comp_host, "GET", f"{bm_base}/browse", headers={"Cookie": comp_ck})["items"]) == 0

    assert (
        http_json(comp_host, "POST", f"{bm_base}/action", {"actionId": "toggle_ab_loop"}, headers=comp_h)[
            "state"
        ]["abStatus"]
        == "a-set"
    )
    assert (
        http_json(comp_host, "POST", f"{bm_base}/action", {"actionId": "toggle_ab_loop"}, headers=comp_h)[
            "state"
        ]["abStatus"]
        == "active"
    )
    http_json(
        comp_host,
        "POST",
        f"/api/companion/instances/{win_id}/playback",
        {"action": "toggle_pause"},
        headers=comp_h,
    )


def _phase4_and_5_triple_l3(
    mpv_bin,
    mpvhub_bin,
    root,
    td,
    cfg_dir,
    rt_dir,
    media,
    env,
    admin_host,
    admin_ck,
    admin_h,
    fr_conf_path,
    schema_doc,
):
    print(
        "[4/6] Launching ONE real mpv window with TRIPLE concurrent L3 extensions "
        "(uvu-anime + file-remote + bookmarks)..."
    )
    sock2 = os.path.join(td, "mpv_triple_l3.sock")
    uvu_lua = os.path.join(root, "plugins", "uvu-anime", "uvu_plugin.lua")
    p_mpv2 = popen_mpv(
        [
            mpv_bin,
            f"--config-dir={cfg_dir}",
            "--vo=null",
            "--ao=null",
            "--pause=yes",
            "--keep-open=yes",
            f"--input-ipc-server={sock2}",
            f"--script={uvu_lua}",
            os.path.join(media["media_root"], "00_intro.mkv"),
        ],
        env,
    )
    try:
        ipc2 = IpcClient(sock2)
        win_id, daemon_pids, schemas = _verify_triple_l3_discovery_and_schemas(
            admin_host, admin_ck, mpvhub_bin, cfg_dir, rt_dir, env, p_mpv2.pid, schema_doc
        )
        _verify_file_remote_admin(
            admin_host,
            admin_ck,
            admin_h,
            win_id,
            schemas["mpvhub/file-remote"],
            fr_conf_path,
            media["media_root"],
            schema_doc,
        )
        _verify_bookmarks_admin(admin_host, admin_h, win_id, schemas["mpvhub/bookmarks"], cfg_dir, schema_doc)

        print(
            "[5/6] Testing Companion LAN Plane across all 3 concurrent L3 extensions "
            "& file-remote negative security..."
        )
        _, comp_host, comp_ck, _, comp_h = start_and_pair_companion(admin_host, admin_h)
        st, raw, _ = http_req(comp_host, "GET", "/api/companion/instances", headers={"Cookie": comp_ck})
        assert st == 200
        comp_insts = assert_no_admin_metadata_leaked(raw)
        c_win = next(w for w in comp_insts["instances"] if w["instanceId"] == win_id)
        assert sorted(e["pluginId"] for e in c_win["extensions"]) == [
            "mpvhub/bookmarks",
            "mpvhub/file-remote",
            "uvu/uvu-anime",
        ]

        for pid in ("uvu/uvu-anime", "mpvhub/file-remote", "mpvhub/bookmarks"):
            man = http_json(
                comp_host,
                "GET",
                f"/api/companion/instances/{win_id}/ext/{pid}/ext/v1/companion/manifest",
                headers={"Cookie": comp_ck},
            )
            validate_def(schema_doc, "companionManifestResponse", man, f"companionManifest/{pid}")

        _verify_companion_file_remote(comp_host, comp_ck, comp_h, win_id, ipc2, schema_doc)
        _verify_companion_file_remote_security(
            admin_host, admin_ck, comp_host, comp_ck, comp_h, win_id, media["media_root"], td
        )
        _verify_companion_bookmarks_and_playback(comp_host, comp_ck, comp_h, win_id, ipc2, schema_doc)

        ipc2.cmd("quit")
        ipc2.close()
        p_mpv2.wait(timeout=6)
        p_mpv2 = None

        wait_until(
            lambda: all(not is_pid_alive(dp) for dp in daemon_pids),
            f"all 3 L3 daemons exit cleanly ({daemon_pids})",
            timeout=6.0,
        )
        reg_dir = os.path.join(rt_dir, "instances")

        def final_clean():
            st_, raw_, _ = http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
            if st_ != 200 or json.loads(raw_).get("instances"):
                raise RuntimeError(f"live instances still present: {raw_}")
            rem = os.listdir(reg_dir)
            if rem:
                raise RuntimeError(f"remaining files after ListLive GC: {rem}")
            return True

        wait_until(final_clean, "runtimehub instances dir empty after quit + ListLive GC", timeout=6.0)
        print(
            "  PASS [4/6 & 5/6] TRIPLE concurrent L3 extensions, /admin/reload & "
            "displayNameL10n schema, file-remote negative security, "
            "Companion LAN isolation & zero-zombie teardown!"
        )
    finally:
        stop_proc(p_mpv2)


def main():
    mpv_bin = shutil.which("mpv")
    assert mpv_bin, "mpv binary not found in PATH"
    assert shutil.which("ffmpeg"), "ffmpeg binary not found in PATH"
    mpv_ver = subprocess.check_output(
        [mpv_bin, "--version"], text=True, encoding="utf-8", errors="replace"
    ).splitlines()[0]
    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    schema_doc = read_json(os.path.join(root, "docs", "schemas", "ext-v1.schema.json"))
    goos, goarch = host_goos(), host_goarch()

    print(f"=== mpvhub Full First-Party Real-mpv E2E Suite ({mpv_ver}, {goos}/{goarch}) ===")
    mock_srv = QuietHTTPServer(("127.0.0.1", 0), MockAnimeHandler)
    mock_port = mock_srv.server_address[1]
    threading.Thread(target=mock_srv.serve_forever, daemon=True).start()

    try:
        with tempfile.TemporaryDirectory() as td:
            mpvhub_bin, regtool_bin, bookmarks_bin, uvu_bin = prepare_v1_e2e_binaries(root, td)
            media = synthesize_media(td)
            cfg_dir, rt_dir, cache_dir = _phase1_install_showcase_plugins(
                mpv_bin, mpvhub_bin, regtool_bin, bookmarks_bin, root, td, goos, goarch
            )
            env = dict(
                os.environ,
                MPVHUB_RUNTIME_DIR=rt_dir,
                MPVHUB_BIN=mpvhub_bin,
                UVU_ANIME_BIN=uvu_bin,
                UVU_CACHE_DIR=cache_dir,
                UVU_DANDANPLAY_BASE_URL=f"http://127.0.0.1:{mock_port}",
                UVU_BANGUMI_BASE_URL=f"http://127.0.0.1:{mock_port}",
                UVU_BANGUMI_NEXT_URL=f"http://127.0.0.1:{mock_port}/p1",
                MPVHUB_BOOKMARKS_SYNC_TOKEN="ENV_ONLY_BOOKMARK_SECRET_42",  # noqa: S106
            )
            p_studio, admin_host, admin_ck, _, admin_h = start_studio_and_auth(
                mpvhub_bin, cfg_dir, rt_dir, env
            )
            try:
                _phase2_admin_l1_l2(admin_host, admin_ck, admin_h, mpvhub_bin, cfg_dir)
                fr_conf_path = _phase3_real_mpv_l1_l2_shader(
                    mpv_bin, cfg_dir, rt_dir, td, media, env, admin_host, admin_ck
                )
                _phase4_and_5_triple_l3(
                    mpv_bin,
                    mpvhub_bin,
                    root,
                    td,
                    cfg_dir,
                    rt_dir,
                    media,
                    env,
                    admin_host,
                    admin_ck,
                    admin_h,
                    fr_conf_path,
                    schema_doc,
                )
            finally:
                stop_proc(p_studio)

            run_six_lua_plugins_e2e(mpv_bin, mpvhub_bin, regtool_bin, root, td, media, env)
    finally:
        mock_srv.shutdown()

    print(
        "\nALL 11 FIRST-PARTY PLUGINS + TRIPLE CONCURRENT L3 + NEGATIVE SECURITY REAL-MPV E2E SUITE PASSED!"
    )


if __name__ == "__main__":
    main()
