#!/usr/bin/env python3
"""
Real Vanilla mpv End-to-End Proof Suite for ALL 5 v1 Showcase Plugins:
  1. mpvhub/sub-pause    (L1 · Pure MuJS .js, zero optionsSchema, Preexisting preservation)
  2. mpvhub/chapter-skip (L2 · Pure Lua, full optionsSchema + offline 0600 secret + slot:sponsor-skip)
  3. mpvhub/sharpen-lite (Shader · GLSL, 5-stage deterministic shader ordering)
  4. mpvhub/file-remote  (L3 · Pure Python 3 stdlib, TCP loopback + non-JSON .conf save + N-level Unicode browser)
  5. mpvhub/bookmarks    (L3 · Zero-dep Go, Unix 0600 + write-only 0600 secret env-never-written + controls)
  + TRIPLE CONCURRENT L3 extensions (uvu/uvu-anime + mpvhub/file-remote + mpvhub/bookmarks) in ONE real mpv window!

Also validates live wire responses against docs/schemas/ext-v1.schema.json with jsonschema (Draft 2020-12).
"""
import http.client
import json
import os
import re
import shutil
import socket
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


class QuietHTTPServer(HTTPServer):
    def handle_error(self, request, client_address):
        _, exc, _ = sys.exc_info()
        if isinstance(exc, (BrokenPipeError, ConnectionResetError)):
            return
        super().handle_error(request, client_address)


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
    conn.request(method, path, body=payload, headers=hdrs)
    resp = conn.getresponse()
    raw = resp.read()
    cookies = resp.headers.get_all("Set-Cookie") or []
    conn.close()
    return resp.status, raw, cookies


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


def validate_def(schema_doc, def_name, instance, label):
    wrapped = {
        "$schema": schema_doc["$schema"],
        "$defs": schema_doc["$defs"],
        "$ref": f"#/$defs/{def_name}",
    }
    try:
        Draft202012Validator(wrapped).validate(instance)
    except jsonschema.ValidationError as exc:
        raise AssertionError(f"JSON Schema validation failed for {label} (#/$defs/{def_name}): {exc.message}\nPayload: {json.dumps(instance, ensure_ascii=False, indent=2)}") from exc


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

    # 3) Nested media library with Unicode/spaces/brackets for L3 mpvhub/file-remote
    media_root = os.path.join(td, "media_root")
    sub_dir = os.path.join(media_root, "测试目录")
    os.makedirs(sub_dir, exist_ok=True)
    shutil.copy2(base_clip, os.path.join(media_root, "00_intro.mkv"))
    unicode_mkv = os.path.join(sub_dir, "番剧 第01话 [1080p].mkv")
    shutil.copy2(base_clip, unicode_mkv)
    with open(os.path.join(sub_dir, "ignore.txt"), "w", encoding="utf-8") as fh:
        fh.write("non-media text file")

    return base_clip, sub_mkv, chap_mkv, media_root, unicode_mkv


def main():
    mpv_bin = shutil.which("mpv")
    assert mpv_bin, "mpv binary not found in PATH"
    assert shutil.which("ffmpeg"), "ffmpeg binary not found in PATH"
    mpv_ver = subprocess.check_output([mpv_bin, "--version"], text=True).splitlines()[0]
    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    schema_doc = json.load(open(os.path.join(root, "docs", "schemas", "ext-v1.schema.json"), encoding="utf-8"))

    print(f"=== mpvhub v1 5-Plugin Real-mpv Proof Suite ({mpv_ver}) ===")

    mock_srv = QuietHTTPServer(("127.0.0.1", 0), MockAnimeHandler)
    mock_port = mock_srv.server_address[1]
    threading.Thread(target=mock_srv.serve_forever, daemon=True).start()

    try:
        with tempfile.TemporaryDirectory() as td:
            # 0) Build binaries
            print("[0/5] Building mpvhub (embed_webui), mpvhub-regtool, mpvhub-bookmarks, uvu-anime...")
            mpvhub_bin = os.path.join(td, "mpvhub")
            regtool_bin = os.path.join(td, "mpvhub-regtool")
            bookmarks_bin = os.path.join(td, "mpvhub-bookmarks")
            uvu_bin = os.path.join(td, "uvu-anime")

            build_tags = ["-tags", "embed_webui"] if os.path.isfile(os.path.join(root, "webui", "dist", "index.html")) else []
            subprocess.run(["go", "build", *build_tags, "-o", mpvhub_bin, "./cmd/mpvhub"], cwd=root, check=True)
            subprocess.run(["go", "build", "-o", regtool_bin, "./cmd/mpvhub-regtool"], cwd=root, check=True)
            subprocess.run(["go", "build", "-o", bookmarks_bin, "./plugins/bookmarks/cmd/mpvhub-bookmarks"], cwd=root, check=True)
            subprocess.run(["go", "build", "-o", uvu_bin, "./plugins/uvu-anime/cmd/uvu-anime"], cwd=root, check=True)

            base_clip, sub_mkv, chap_mkv, media_root, unicode_mkv = synthesize_media(td)

            # 1) Lint, pack deterministically, and install ALL 5 plugins via `mpvhub install --local`
            print("[1/5] Linting, packing, and installing all 5 plugins via mpvhub-regtool & mpvhub install --local...")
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
                    "schemaVersion": 1, "id": "demo/stub-upscale", "namespace": "demo", "slug": "stub-upscale",
                    "name": "Stub Luma Upscale", "summary": "Test luma-upscale stage ordering",
                    "category": "shader", "version": "1.0.0",
                    "shaders": [{"path": "~~/shaders/stub_upscale.glsl", "stage": "luma-upscale", "order": 10}],
                    "artifacts": [], "riskBadges": ["pure-script"],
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

            # Stage & pack mpvhub/bookmarks WITH compiled native binary, then install DIRECTLY using
            # draft plugins/bookmarks/manifest.yaml + `--artifact-meta` (and verify `.mpvhubignore` needs ZERO --exclude!)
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
                [regtool_bin, "pack", "--src", bm_stage, "--out", bm_tgz, "--os", "linux", "--arch", "amd64"], text=True,
            )
            bm_pack = json.loads(bm_pack_raw)
            assert "scripts/mpvhub_bookmarks/mpvhub-bookmarks" in bm_pack["artifact"].get("executables", []), f"pack did not detect executable: {bm_pack}"
            assert "native-binary" in bm_pack["riskReport"]["badges"], f"pack did not detect native-binary: {bm_pack}"
            bm_pack_meta = os.path.join(pkgs_out, "bookmarks.pack.json")
            with open(bm_pack_meta, "w", encoding="utf-8") as fh:
                fh.write(bm_pack_raw)
            subprocess.run(
                [mpvhub_bin, "install", "--local", f"--mpv-config-dir={cfg_dir}", f"--mpv-bin={mpv_bin}",
                 f"--artifact-meta={bm_pack_meta}", os.path.join(bm_src_orig, "manifest.yaml"), bm_tgz],
                check=True, stdout=subprocess.PIPE,
            )

            # Verify installation invariants
            assert open(os.path.join(cfg_dir, "script-opts", "sub_pause.conf"), encoding="utf-8").read() == preexist_conf, "Preexisting sub_pause.conf was overwritten!"
            assert os.path.isfile(os.path.join(cfg_dir, ".mpvhub", "templates", "mpvhub__sub-pause", "script-opts", "sub_pause.conf")), "Template was not archived!"
            for slug in ("sub-pause", "chapter-skip", "sharpen-lite", "file-remote", "bookmarks"):
                doc_dir = os.path.join(cfg_dir, ".mpvhub", "docs", f"mpvhub__{slug}")
                assert os.path.isfile(os.path.join(doc_dir, "LICENSE")) and os.path.isfile(os.path.join(doc_dir, "README.md")), f"Docs not archived for {slug}"
            assert not os.path.exists(os.path.join(cfg_dir, "README.md")), "Top-level README leaked into mpv config dir!"
            managed = open(os.path.join(cfg_dir, ".mpvhub", "managed.mpv.conf"), encoding="utf-8").read()
            pos_up = managed.find("stub_upscale.glsl")
            pos_sh = managed.find("mpvhub_sharpen_lite.glsl")
            assert pos_up != -1 and pos_sh != -1 and pos_up < pos_sh, f"5-stage shader ordering failed!\n{managed}"
            inp_txt = open(os.path.join(cfg_dir, "input.conf"), encoding="utf-8").read()
            assert "Alt+k script-message mpvhub-chapter-skip-toggle" in inp_txt and "Alt+Shift+k script-message mpvhub-chapter-skip-now" in inp_txt
            assert "Alt+n script-message mpvhub-sub-pause-toggle" in inp_txt
            assert "Alt+b script-message mpvhub-bookmarks-add #! Bookmarks > Add Bookmark" in inp_txt, f"uosc #! passthrough failed!\n{inp_txt}"
            installed_bm_bin = os.path.join(cfg_dir, "scripts", "mpvhub_bookmarks", "mpvhub-bookmarks")
            assert os.path.isfile(installed_bm_bin) and (os.stat(installed_bm_bin).st_mode & stat.S_IXUSR), "Installed mpvhub-bookmarks binary missing or not executable!"
            cli_list = json.loads(subprocess.check_output([mpvhub_bin, "list", f"--mpv-config-dir={cfg_dir}", "--json"], text=True))
            assert len(cli_list["packages"]) == 6, f"Expected 6 installed packages, got {list(cli_list['packages'].keys())}"
            print("  PASS [1/5] All 5 plugins linted, packed, and locally installed (Preexisting, docs archive, 5-stage shader order, 0755 executable)")

            # 2) Offline / --local Studio Admin L1 (MuJS) + L2 (full schema + 0600 secret) verification
            print("[2/5] Verifying Studio Admin L1 MuJS scan & L2 offline 0600 secret handling...")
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
                assert st == 200 and "TOP_SECRET_CHAPTER_9876" in open(cs_conf_path, encoding="utf-8").read(), "Empty update clobbered secret!"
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
                print("  PASS [2/5] L1 MuJS form scan & L2 offline 0600 write-only secret (mask/preserve/409-redact/clear)")

                # 3) Real vanilla mpv execution of L1 sub-pause + L2 chapter-skip + GLSL sharpen-lite
                print("[3/5] Running real vanilla mpv for L1 sub-pause, L2 chapter-skip, and GLSL sharpen-lite...")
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
                # Trigger Studio instance listing once to reap any SIGKILL-orphaned stale files, then assert empty!
                def instances_empty():
                    http_req(admin_host, "GET", "/api/admin/instances", headers={"Cookie": admin_ck})
                    rem = os.listdir(os.path.join(rt_dir, "instances"))
                    if rem:
                        raise RuntimeError(f"remaining files: {rem}")
                    return True
                wait_until(instances_empty, "p_mpv1 instance cleanup", timeout=6.0)
                print("  PASS [3/5] Real mpv executed L1 MuJS sub-pause (auto-paused on SRT!), L2 chapter-skip (auto-skipped Opening!), and GLSL 5-stage sharpen-lite")

                # 4) TRIPLE Concurrent L3 ext-v1 Extensions in ONE Real Vanilla mpv Window!
                print("[4/5] Launching ONE real mpv window with TRIPLE concurrent L3 extensions (uvu-anime + file-remote + bookmarks)...")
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

                # Record daemon PIDs from runtimehub registration files to verify clean zero-zombie teardown later!
                reg_dir = os.path.join(rt_dir, "instances")
                daemon_pids = []
                for fn in os.listdir(reg_dir):
                    if fn.endswith(".json"):
                        rec = json.load(open(os.path.join(reg_dir, fn), encoding="utf-8"))
                        validate_def(schema_doc, "instanceRecord", rec, f"instanceRecord/{fn}")
                        if rec.get("role") == "extension" and rec.get("mpvPid") == p_mpv2.pid:
                            daemon_pids.append(rec["pid"])
                assert len(daemon_pids) == 3, f"Expected 3 extension daemon PIDs, got {daemon_pids}"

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
                fr_disk = open(fr_conf_path, encoding="utf-8").read()
                assert "# User comment preserved across ext-v1 saves" in fr_disk and "media_exts=mkv,mp4,webm,flac,ts" in fr_disk, f"Non-JSON .conf save lost comments or data:\n{fr_disk}"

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
                bm_disk_txt = open(bm_json_path, encoding="utf-8").read()
                assert "ENV_ONLY_BOOKMARK_SECRET_42" not in bm_disk_txt, "CRITICAL: env-injected secret was written to disk!"

                # Stale CAS 409 must redact secrets!
                stale_bm_rev = dict(bm_sc.get("fileRevision") or {})
                stale_bm_rev["exists"] = True
                stale_bm_rev["sha256"] = "0" * 64
                st, raw, _ = http_req(admin_host, "POST", f"/api/admin/ext/{win_id}/mpvhub/bookmarks/save", {
                    "values": bm_vals, "expectedRevision": stale_bm_rev,
                }, headers=admin_h)
                assert st == 409 and json.loads(raw).get("secretsRedacted") is True, f"bookmarks 409 missing secretsRedacted: {st} {raw}"

                # 5) Companion LAN Plane across ALL 3 Concurrent L3 Extensions!
                print("[5/5] Testing Companion LAN Plane across all 3 concurrent L3 extensions & real mpv playback control...")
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

                # Tune speed & toggle_loop via file-remote Companion
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/tune", {"speed": 1.5, "clientSeq": 1}, headers=comp_h)
                assert st == 200
                ipc2.wait_prop("speed", lambda v: v is not None and abs(float(v) - 1.5) < 0.05, "mpv speed=1.5")
                st, raw, _ = http_req(comp_host, "POST", f"/api/companion/instances/{win_id}/ext/mpvhub/file-remote/ext/v1/companion/action", {"actionId": "toggle_loop"}, headers=comp_h)
                assert st == 200
                ipc2.wait_prop("loop-file", lambda v: v in ("inf", True), "mpv loop-file=inf")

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
                print("  PASS [4/5 & 5/5] TRIPLE concurrent L3 extensions (uvu-anime + Python file-remote + Go bookmarks), ext-check 3/3, JSON Schema Draft 2020-12, Companion LAN isolation & zero-zombie teardown!")
            finally:
                for proc in (p_mpv1, p_mpv2, p_studio):
                    if proc is not None and proc.poll() is None:
                        proc.terminate()
                        try:
                            proc.wait(timeout=4)
                        except subprocess.TimeoutExpired:
                            proc.kill()
    finally:
        mock_srv.shutdown()

    print("\nALL 5 V1 SHOWCASE PLUGINS + TRIPLE CONCURRENT L3 REAL-MPV E2E PROOF PASSED!")


if __name__ == "__main__":
    main()
