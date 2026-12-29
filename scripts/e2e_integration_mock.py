"""Mock servers, video fixture synthesis, and mpv binary discovery for E2E suites."""

import json
import os
import shutil
import subprocess
import threading
import time
from http.server import BaseHTTPRequestHandler

from mpv_e2e_harness import (
    IpcClient,
    QuietHTTPServer,
    http_json,
    popen_mpv,
    read_text,
    start_studio_and_auth,
    stop_proc,
)


class MockAnimeHandler(BaseHTTPRequestHandler):
    """Lightweight Mock Dandanplay/Bangumi server for test-v1-plugins-e2e.py."""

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
            self._send(
                200,
                {
                    "isMatched": True,
                    "matches": [
                        {
                            "episodeId": 9001,
                            "animeId": 100,
                            "animeTitle": "葬送的芙莉莲",
                            "episodeTitle": "第1话",
                        }
                    ],
                },
            )
        else:
            self._send(200, {"data": []})

    def do_GET(self):
        if self.path.startswith("/api/v2/comment/9001"):
            self._send(
                200,
                {
                    "count": 2,
                    "comments": [
                        {"cid": 1, "p": "0.5,1,16777215", "m": "triple L3 test 1"},
                        {"cid": 2, "p": "1.5,1,16777215", "m": "triple L3 test 2"},
                    ],
                },
            )
        else:
            self._send(200, {"data": [], "total": 0})


class MockHandler(BaseHTTPRequestHandler):
    """Local Mock Dandanplay + Bangumi HTTP server."""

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
            self._send_json(
                200,
                {
                    "isMatched": True,
                    "matches": [
                        {
                            "episodeId": 9005,
                            "animeId": 100,
                            "animeTitle": "葬送的芙莉莲",
                            "episodeTitle": "第5话",
                        }
                    ],
                },
            )
        elif self.path.startswith("/v0/search/subjects"):
            self._send_json(
                200,
                {
                    "data": [
                        {
                            "id": 400602,
                            "type": 2,
                            "name": "Sousou no Frieren",
                            "name_cn": "葬送的芙莉莲",
                            "date": "2023-09-29",
                            "total_episodes": 28,
                        }
                    ]
                },
            )
        else:
            self._send_json(404, {})

    def do_GET(self):
        if self.path.startswith("/api/v2/comment/9005"):
            comments = [
                {"cid": int(t * 10), "p": f"{t},1,16777215", "m": f"测试弹幕 t={t}"}
                for t in (0.5, 1.0, 1.5, 2.0, 2.5, 3.0, 3.5, 4.0)
            ]
            self._send_json(200, {"count": len(comments), "comments": comments})
        elif self.path.startswith("/api/v2/search/anime"):
            animes = [
                {"animeId": 100, "animeTitle": "葬送的芙莉莲", "type": "tvseries"},
                {"animeId": 101, "animeTitle": "葬送的芙莉莲 第二季", "type": "tvseries"},
                *[
                    {"animeId": 100 + i, "animeTitle": f"分页测试番剧 {i}", "type": "tvseries"}
                    for i in range(3, 13)
                ],
            ]
            self._send_json(200, {"animes": animes})
        elif self.path.startswith("/api/v2/bangumi/100"):
            self._send_json(
                200,
                {
                    "bangumi": {
                        "animeId": 100,
                        "animeTitle": "葬送的芙莉莲",
                        "episodes": [{"episodeId": 9005, "episodeNumber": "5", "episodeTitle": "第5话"}],
                    }
                },
            )
        elif self.path.startswith("/v0/episodes"):
            self._send_json(
                200,
                {
                    "data": [
                        {
                            "id": 1670640,
                            "subject_id": 400602,
                            "type": 0,
                            "ep": 5,
                            "sort": 5,
                            "name": "Dead",
                            "name_cn": "死者的幻影",
                            "comment": 42,
                        }
                    ],
                    "total": 1,
                },
            )
        elif self.path == "/p1/episodes/1670640/comments":
            self._send_json(
                200,
                [
                    {
                        "id": 1,
                        "mainID": 1670640,
                        "createdAt": 1700000000,
                        "content": "第5话太强了 [mask]剧透测试文本[/mask]",
                        "user": {"id": 10, "nickname": "TesterA"},
                        "replies": [
                            {
                                "id": 2,
                                "mainID": 1670640,
                                "createdAt": 1700000010,
                                "content": "赞同",
                                "user": {"id": 11, "nickname": "TesterB"},
                            }
                        ],
                    },
                    {
                        "id": 3,
                        "mainID": 1670640,
                        "createdAt": 1700000020,
                        "content": "第二条评论",
                        "user": {"id": 12, "nickname": "TesterC"},
                        "replies": [],
                    },
                ],
            )
        elif self.path.startswith("/p1/subjects/400602/reviews"):
            self._send_json(
                200,
                {
                    "data": [
                        {
                            "id": 77,
                            "user": {"id": 9, "nickname": "Reviewer"},
                            "entry": {
                                "id": 888,
                                "uid": 9,
                                "title": "长评标题",
                                "summary": "长评摘要",
                                "replies": 1,
                            },
                        }
                    ],
                    "total": 1,
                },
            )
        else:
            self._send_json(404, {})


def make_second_ext_handler(second_inst_id: str, second_started: int, second_sec: str):
    """Minimal second concurrent L3 ext-v1 HTTP handler for multi-extension window E2E."""

    class SecondExtHandler(BaseHTTPRequestHandler):
        def log_message(self, fmt, *args):
            pass

        def _auth_ok(self) -> bool:
            return self.headers.get("Authorization") == f"Bearer {second_sec}"

        def _json(self, code: int, obj: dict):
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
                self._json(
                    200,
                    {
                        "ok": True,
                        "protocolVersion": "ext-v1",
                        "instanceId": second_inst_id,
                        "startedAt": second_started,
                        "extensions": [
                            {
                                "protocolVersion": "ext-v1",
                                "pluginId": "demo/second-ext",
                                "displayName": "Second Ext",
                                "capabilities": {
                                    "adminSchema": True,
                                    "companionManifest": True,
                                    "companionState": True,
                                },
                            }
                        ],
                    },
                )
            elif self.path == "/ext/v1/admin/schema":
                self._json(
                    200,
                    {
                        "protocolVersion": "ext-v1",
                        "schemaVersion": 1,
                        "pluginId": "demo/second-ext",
                        "displayName": "Second Ext",
                        "values": {"flag": True},
                        "groups": [{"id": "g", "label": "General"}],
                        "fields": [{"key": "flag", "group": "g", "label": "Flag", "type": "bool"}],
                    },
                )
            elif self.path == "/ext/v1/companion/manifest":
                self._json(
                    200,
                    {
                        "protocolVersion": "ext-v1",
                        "schemaVersion": 1,
                        "pluginId": "demo/second-ext",
                        "displayName": "Second Ext",
                        "tabs": [
                            {
                                "id": "ctrl",
                                "label": "Controls",
                                "primitive": "controls",
                                "toggles": [{"key": "flag", "onLabel": "On", "offLabel": "Off"}],
                            }
                        ],
                    },
                )
            elif self.path == "/ext/v1/companion/state":
                self._json(200, {"revision": 1, "state": {"flag": True}})
            else:
                self._json(404, {"error": "not_found"})

    return SecondExtHandler


def make_reg_static_handler(reg_web: str):
    """Static HTTP handler serving a locally signed mpvhub registry directory."""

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
            with open(fpath, "rb") as fh:
                data = fh.read()
            self.send_response(200)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    return RegStaticHandler


def synthesize_videos(td: str) -> tuple[str, str, str, str]:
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
            "[V4+ Styles]\n"
            "Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, "
            "OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, "
            "ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, "
            "MarginL, MarginR, MarginV, Encoding\n"
            "Style: Default,Sans,36,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,"
            "0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1\n\n"
            "[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n"
            "Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,Primary ASS line\n"
        )
    cmds = [
        [
            "-f",
            "lavfi",
            "-i",
            "color=c=black:s=640x360:d=6:r=24",
            "-c:v",
            "libx264",
            "-pix_fmt",
            "yuv420p",
            plain,
        ],
        ["-i", plain, "-i", srt_sub, "-c:v", "copy", "-c:s", "srt", "-disposition:s:0", "default", with_srt],
        ["-i", plain, "-i", ass_sub, "-c:v", "copy", "-c:s", "ass", "-disposition:s:0", "default", with_ass],
        [
            "-i",
            plain,
            "-i",
            ass_sub,
            "-i",
            srt_sub,
            "-map",
            "0:v",
            "-map",
            "1:s",
            "-map",
            "2:s",
            "-c:v",
            "copy",
            "-c:s:0",
            "ass",
            "-c:s:1",
            "srt",
            "-disposition:s:0",
            "default",
            with_two_subs,
        ],
    ]
    for args in cmds:
        subprocess.run(
            ["ffmpeg", "-y", *args], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
        )
    return plain, with_srt, with_ass, with_two_subs


def resolve_mpv_bins(cli_bins) -> list[str]:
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


def start_second_ext(m1a_rt_dir: str, m1a_cfg_dir: str, mpv_pid: int, mpv_sock: str):
    """Start & register a second concurrent L3 ext-v1 service on the same mpv window."""
    second_sec = "a" * 64
    second_started = int(time.time() * 1000)
    second_inst_id = "pyext01"
    srv = QuietHTTPServer(
        ("127.0.0.1", 0), make_second_ext_handler(second_inst_id, second_started, second_sec)
    )
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    reg_path = os.path.join(m1a_rt_dir, "instances", f"{second_inst_id}.json")
    with open(reg_path, "w", encoding="utf-8") as fh:
        json.dump(
            {
                "instanceId": second_inst_id,
                "role": "extension",
                "pid": os.getpid(),
                "mpvPid": mpv_pid,
                "mpvSocket": mpv_sock,
                "mpvConfigDir": m1a_cfg_dir,
                "rpcNetwork": "tcp",
                "rpcAddr": f"127.0.0.1:{srv.server_address[1]}",
                "rpcSecret": second_sec,
                "startedAt": second_started,
            },
            fh,
        )
    os.chmod(reg_path, 0o600)
    return srv, reg_path


def prepare_m2_signed_registry(regtool_bin: str, env_base: dict, m2_root: str):
    """Build, reproducibly pack, Ed25519-sign, verify, and serve a local M2 test registry."""
    keys_dir, reg_web = os.path.join(m2_root, "keys"), os.path.join(m2_root, "web")
    pkg1_src, pkg2_src = os.path.join(m2_root, "src_hello"), os.path.join(m2_root, "src_shader")
    os.makedirs(os.path.join(pkg1_src, "scripts"), exist_ok=True)
    os.makedirs(os.path.join(pkg1_src, "script-opts"), exist_ok=True)
    os.makedirs(os.path.join(pkg2_src, "shaders"), exist_ok=True)
    os.makedirs(os.path.join(reg_web, "blobs"), exist_ok=True)

    with open(os.path.join(pkg1_src, "scripts", "hello_m2.lua"), "w", encoding="utf-8") as fh:
        fh.write(
            'local options = require("mp.options")\n'
            "local opts = {\n    -- Greeting message shown to IPC test\n"
            '    greeting = "hello",\n    accent_color = "#5FA8FF",\n    enabled = true,\n}\n'
            'options.read_options(opts, "hello_m2")\n'
            'mp.set_property("user-data/m2-plugin-greeting", opts.greeting)\n'
            'mp.set_property("user-data/m2-plugin-color", opts.accent_color)\n'
        )
    with open(os.path.join(pkg1_src, "script-opts", "hello_m2.conf"), "w", encoding="utf-8") as fh:
        fh.write("# User template comment\ngreeting=hello\naccent_color=#5FA8FF\nenabled=yes\n")
    with open(os.path.join(pkg2_src, "shaders", "m2_noop.glsl"), "w", encoding="utf-8") as fh:
        fh.write("//!HOOK MAIN\n//!BIND HOOKED\nvec4 hook() {\n    return HOOKED_tex(HOOKED_pos);\n}\n")

    subprocess.run(
        [regtool_bin, "keygen", "--key-id", "e2e-k1", "--out-dir", keys_dir],
        check=True,
        stdout=subprocess.PIPE,
    )
    with open(os.path.join(keys_dir, "e2e-k1.pub.json"), encoding="utf-8") as fh:
        pub_info = json.load(fh)
    priv_path = os.path.join(keys_dir, "e2e-k1.key.hex")

    pkg1_tgz = os.path.join(reg_web, "blobs", "hello-m2.tar.gz")
    pack1 = json.loads(
        subprocess.check_output([regtool_bin, "pack", "--src", pkg1_src, "--out", pkg1_tgz], text=True)
    )
    pack1_dup = json.loads(
        subprocess.check_output(
            [regtool_bin, "pack", "--src", pkg1_src, "--out", os.path.join(m2_root, "hello-m2-dup.tar.gz")],
            text=True,
        )
    )
    assert pack1["sha256"] == pack1_dup["sha256"], "mpvhub-regtool pack must be reproducible!"
    pkg2_tgz = os.path.join(reg_web, "blobs", "test-shader.tar.gz")
    pack2 = json.loads(
        subprocess.check_output([regtool_bin, "pack", "--src", pkg2_src, "--out", pkg2_tgz], text=True)
    )

    reg_srv = QuietHTTPServer(("127.0.0.1", 0), make_reg_static_handler(reg_web))
    reg_port = reg_srv.server_address[1]
    threading.Thread(target=reg_srv.serve_forever, daemon=True).start()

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
                "artifacts": [
                    {
                        "os": "any",
                        "arch": "any",
                        "url": f"http://127.0.0.1:{reg_port}/blobs/hello-m2.tar.gz",
                        "mirrorPath": "blobs/hello-m2.tar.gz",
                        "sha256": pack1["sha256"],
                        "size": pack1["size"],
                        "format": "tar.gz",
                    }
                ],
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
                "artifacts": [
                    {
                        "os": "any",
                        "arch": "any",
                        "url": f"http://127.0.0.1:{reg_port}/blobs/test-shader.tar.gz",
                        "mirrorPath": "blobs/test-shader.tar.gz",
                        "sha256": pack2["sha256"],
                        "size": pack2["size"],
                        "format": "tar.gz",
                    }
                ],
            },
        ],
        "recipes": [
            {
                "id": "m2-e2e-recipe",
                "name": "M2 E2E Recipe",
                "description": "Installs demo plugin and shader atomically",
                "packages": ["demo/hello-m2", "demo/test-shader"],
                "options": {"deband": "yes"},
            }
        ],
    }
    raw_idx_path = os.path.join(m2_root, "raw-index.json")
    with open(raw_idx_path, "w", encoding="utf-8") as fh:
        json.dump(raw_idx, fh)

    env_m2 = dict(
        env_base,
        MPVHUB_REGISTRY_URL=f"http://127.0.0.1:{reg_port}",
        MPVHUB_REGISTRY_PUBKEY=f"e2e-k1:{pub_info['publicKeyHex']}",
        MPVHUB_REGISTRY_ALLOW_LOOPBACK="1",
    )
    subprocess.run(
        [
            regtool_bin,
            "build-index",
            "--input",
            raw_idx_path,
            "--out-dir",
            reg_web,
            "--serial",
            "5",
            "--ttl-days",
            "14",
            "--key",
            f"e2e-k1:{priv_path}",
        ],
        env=env_m2,
        check=True,
        stdout=subprocess.PIPE,
    )
    subprocess.run(
        [
            regtool_bin,
            "verify",
            "--dir",
            reg_web,
            "--min-serial",
            "5",
            "--pubkey",
            os.path.join(keys_dir, "e2e-k1.pub.json"),
        ],
        env=env_m2,
        check=True,
        stdout=subprocess.PIPE,
    )
    return reg_srv, env_m2, raw_idx, pkg1_src, pkg1_tgz


def _verify_m2_live_mpv(mpv_bin, m2_cfg_dir, env_m2, plain, td, expect_loaded: bool):
    sock = os.path.join(td, f"mpv{'8' if expect_loaded else '8b'}_{os.getpid()}.sock")
    proc = popen_mpv(
        [
            mpv_bin,
            f"--config-dir={m2_cfg_dir}",
            "--vo=null",
            "--ao=null",
            "--pause=yes",
            "--keep-open=yes",
            f"--input-ipc-server={sock}",
            plain,
        ],
        env_m2,
    )
    try:
        ipc = IpcClient(sock)
        if expect_loaded:
            ipc.wait_prop(
                "user-data/m2-plugin-greeting",
                lambda v: v == "mpvhub-e2e-ok",
                "M2 plugin updated script-opts",
                timeout=5.0,
            )
            assert (
                ipc.get_prop("user-data/m2-plugin-color") == "#FF3366"
                and abs(float(ipc.get_prop("volume")) - 68.0) < 0.5
            )
        else:
            ipc.assert_prop_stays(
                "user-data/m2-plugin-greeting", lambda v: v is None, 0.3, "disabled M2 plugin not loaded"
            )
        ipc.cmd("quit")
        ipc.close()
        proc.wait(timeout=5)
        proc = None
    finally:
        stop_proc(proc)


def run_phase8_m2_signed_marketplace(mpv_bin, env_base, plain, td):
    mpvhub_bin, regtool_bin = env_base["MPVHUB_BIN"], env_base["MPVHUB_REGTOOL_BIN"]
    m2_root = os.path.join(td, f"m2_{os.path.basename(mpv_bin)}_{os.getpid()}")
    m2_cfg_dir, m2_rt_dir = os.path.join(m2_root, "mpv_cfg"), os.path.join(m2_root, "rt")
    os.makedirs(m2_cfg_dir, exist_ok=True)
    os.makedirs(m2_rt_dir, mode=0o700, exist_ok=True)

    orig_m2_input = "SPACE cycle pause #! Playback > Pause\n#menu: User Custom Menu\n"
    with open(os.path.join(m2_cfg_dir, "mpv.conf"), "w", encoding="utf-8") as fh:
        fh.write("# M2 user mpv.conf\nkeep-open=yes\n")
    with open(os.path.join(m2_cfg_dir, "input.conf"), "w", encoding="utf-8") as fh:
        fh.write(orig_m2_input)

    reg_srv, env_m2, raw_idx, pkg1_src, pkg1_tgz = prepare_m2_signed_registry(regtool_bin, env_base, m2_root)
    p_studio3 = None
    try:
        p_studio3, h3, _, _, auth3 = start_studio_and_auth(mpvhub_bin, m2_cfg_dir, m2_rt_dir, env_m2)
        idx_resp = http_json(h3, "GET", "/api/admin/store/index", headers=auth3)
        assert (
            idx_resp["verifiedKeyId"] == "e2e-k1" and not idx_resp["previewOnly"] and not idx_resp["expired"]
        )

        plan_resp = http_json(
            h3, "POST", "/api/admin/store/plan", {"recipeId": "m2-e2e-recipe"}, headers=auth3
        )
        assert (
            len(plan_resp["plan"]["actions"]) == 2
            and "glsl-shaders-append" in plan_resp["managedDiff"]
            and "Alt+h" in plan_resp.get("inputConfDiff", "")
        )
        http_json(h3, "POST", "/api/admin/store/apply", {"recipeId": "m2-e2e-recipe"}, headers=auth3)
        assert os.path.isfile(os.path.join(m2_cfg_dir, "scripts", "hello_m2.lua")) and os.path.isfile(
            os.path.join(m2_cfg_dir, "shaders", "m2_noop.glsl")
        )
        input_after = read_text(os.path.join(m2_cfg_dir, "input.conf"))
        assert "#menu: User Custom Menu" in input_after and "Alt+h show-text hello-m2" in input_after

        opt_form = http_json(h3, "GET", "/api/admin/store/script-opts?packageId=demo/hello-m2", headers=auth3)
        field_types = {f["key"]: f["type"] for f in opt_form["fields"]}
        assert field_types.get("accent_color") == "color" and field_types.get("enabled") == "bool"
        http_json(
            h3,
            "POST",
            "/api/admin/store/script-opts",
            {
                "packageId": "demo/hello-m2",
                "scriptOptsName": "hello_m2",
                "updates": {"greeting": "mpvhub-e2e-ok", "accent_color": "#FF3366"},
                "expectedRevision": opt_form["fileRevision"],
            },
            headers=auth3,
        )
        opt_disk = read_text(os.path.join(m2_cfg_dir, "script-opts", "hello_m2.conf"))
        assert "# User template comment" in opt_disk and "accent_color=#FF3366" in opt_disk

        _verify_m2_live_mpv(mpv_bin, m2_cfg_dir, env_m2, plain, td, expect_loaded=True)

        http_json(
            h3,
            "POST",
            "/api/admin/store/plan",
            {"togglePackageId": "demo/hello-m2", "toggleEnabled": False},
            headers=auth3,
        )
        http_json(
            h3,
            "POST",
            "/api/admin/store/apply",
            {"togglePackageId": "demo/hello-m2", "toggleEnabled": False},
            headers=auth3,
        )
        assert not os.path.exists(os.path.join(m2_cfg_dir, "scripts", "hello_m2.lua"))
        _verify_m2_live_mpv(mpv_bin, m2_cfg_dir, env_m2, plain, td, expect_loaded=False)

        for rem_id in ("demo/hello-m2", "demo/test-shader"):
            http_json(h3, "POST", "/api/admin/store/apply", {"removePackageId": rem_id}, headers=auth3)
        assert not os.path.exists(os.path.join(m2_cfg_dir, "scripts", "hello_m2.lua")) and not os.path.exists(
            os.path.join(m2_cfg_dir, "shaders", "m2_noop.glsl")
        )
        assert (
            os.path.isfile(os.path.join(m2_cfg_dir, "script-opts", "hello_m2.conf"))
            and read_text(os.path.join(m2_cfg_dir, "input.conf")) == orig_m2_input
        )
        assert (
            len(
                json.loads(
                    subprocess.check_output(
                        [mpvhub_bin, "list", f"--mpv-config-dir={m2_cfg_dir}", "--json"],
                        env=env_m2,
                        text=True,
                    )
                )["packages"]
            )
            == 0
        )

        local_manifest = os.path.join(m2_root, "hello-m2.manifest.json")
        with open(local_manifest, "w", encoding="utf-8") as fh:
            json.dump(
                {
                    k: v
                    for k, v in raw_idx["packages"][0].items()
                    if k not in ("capabilities", "scanFindings")
                },
                fh,
            )
        subprocess.run(
            [regtool_bin, "lint", "--draft", local_manifest], env=env_m2, check=True, stdout=subprocess.PIPE
        )
        subprocess.run(
            [regtool_bin, "lint", "--draft", pkg1_src], env=env_m2, check=True, stdout=subprocess.PIPE
        )
        local_cfg = os.path.join(m2_root, "local_cfg")
        os.makedirs(local_cfg, exist_ok=True)
        subprocess.run(
            [
                mpvhub_bin,
                "install",
                "--local",
                f"--mpv-config-dir={local_cfg}",
                f"--mpv-bin={mpv_bin}",
                local_manifest,
                pkg1_tgz,
            ],
            env=env_m2,
            check=True,
            stdout=subprocess.PIPE,
        )
        assert os.path.isfile(os.path.join(local_cfg, "scripts", "hello_m2.lua"))
        print(
            "  PASS M2 regtool signed index + Store API + L1 script-opts + "
            "real mpv plugin/shader load + disable/uninstall E2E"
        )
    finally:
        stop_proc(p_studio3)
        reg_srv.shutdown()
