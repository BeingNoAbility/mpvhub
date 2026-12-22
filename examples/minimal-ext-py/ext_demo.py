#!/usr/bin/env python3
"""Minimal (~100 LOC) zero-dependency Python ext-v1 extension (Admin + Companion + non-JSON .conf save)."""
import atexit, hmac, json, os, secrets, signal, socket, subprocess, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PLUGIN_ID, DISPLAY_NAME, CONFIG_FILE = "example/lyrics-demo", "Lyrics Demo (Python)", "script-opts/lyrics_demo.conf"
INSTANCE_ID, STARTED_AT, SECRET = secrets.token_hex(4), int(time.time() * 1000), secrets.token_hex(32)
STATE = {"enabled": True, "offsetSec": 0.0, "fontSize": 32, "activeLine": "line-1"}
LINES = [{"id": "line-1", "title": "Opening verse", "badge": "00:12"}, {"id": "line-2", "title": "Chorus", "badge": "00:45"}]
ADMIN_SCHEMA = {
    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID, "displayName": DISPLAY_NAME,
    "configFile": CONFIG_FILE, "configMode": "0644", "actions": [{"id": "reset_offset", "label": "Reset Offset"}],
    "groups": [{"id": "main", "title": "Lyrics Appearance", "fields": [
        {"key": "enabled", "label": "Enable Lyrics", "type": "bool", "live": True},
        {"key": "fontSize", "label": "Font Size", "type": "range", "min": 16, "max": 64, "step": 2, "unit": "px", "live": True},
        {"key": "offsetSec", "label": "Sync Offset", "type": "number", "min": -30, "max": 30, "step": 0.5, "unit": "s", "live": True},
    ]}],
}
COMPANION_MANIFEST = {
    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID, "displayName": DISPLAY_NAME,
    "quickActions": [{"actionId": "toggle", "stateKey": "enabled", "onLabel": "Hide", "offLabel": "Show"}],
    "tabs": [
        {"id": "lines", "label": "Lyrics", "primitive": "browser", "searchable": True, "initialLoad": True,
         "browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select"},
        {"id": "ctrl", "label": "Tune", "primitive": "controls",
         "toggles": [{"key": "enabled", "onLabel": "On", "offLabel": "Off"}],
         "sliders": [{"key": "fontSize", "label": "Size", "min": 16, "max": 64, "step": 2, "unit": "px"}],
         "steppers": [{"label": "Offset", "stateKey": "offsetSec", "actionId": "offset_delta", "step": 0.5, "unit": "s"}]},
    ],
}
class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_): pass
    def _send(self, code: int, obj: dict):
        raw = json.dumps(obj).encode()
        self.send_response(code); self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw))); self.end_headers(); self.wfile.write(raw)
    def _ok(self) -> bool:
        if hmac.compare_digest(self.headers.get("Authorization", ""), f"Bearer {SECRET}"): return True
        self._send(401, {"code": "unauthorized", "error": "unauthorized"}); return False
    def do_GET(self):
        if not self._ok(): return
        u = urlparse(self.path)
        if u.path == "/ext/v1/ping":
            self._send(200, {"protocolVersion": "ext-v1", "instanceId": INSTANCE_ID, "startedAt": STARTED_AT, "pluginId": PLUGIN_ID})
        elif u.path == "/ext/v1/admin/schema":
            self._send(200, {**ADMIN_SCHEMA, "statusItems": [{"label": "Active", "value": STATE["activeLine"]}], "values": {k: STATE[k] for k in ("enabled", "fontSize", "offsetSec")}})
        elif u.path == "/ext/v1/companion/manifest": self._send(200, COMPANION_MANIFEST)
        elif u.path == "/ext/v1/companion/state": self._send(200, STATE)
        elif u.path == "/ext/v1/companion/browse":
            q = (parse_qs(u.query).get("q") or [""])[0].lower()
            self._send(200, {"items": [{**ln, "active": ln["id"] == STATE["activeLine"]} for ln in LINES if q in ln["title"].lower()]})
        else: self._send(404, {"code": "not_found", "error": "not_found"})
    def do_POST(self):
        if not self._ok(): return
        n = int(self.headers.get("Content-Length", "0"))
        if n > 1024 * 1024: self._send(413, {"code": "body_too_large", "error": "body_too_large"}); return
        try: p, body = urlparse(self.path).path, json.loads(self.rfile.read(n).decode()) if n else {}
        except Exception: self._send(400, {"code": "invalid_json", "error": "invalid_json"}); return
        if p in ("/ext/v1/admin/tune", "/ext/v1/companion/tune"):
            for k in ("enabled", "fontSize", "offsetSec"):
                if k in body and body[k] is not None: STATE[k] = body[k]
            self._send(200, {"ok": True, "clientSeq": body.get("clientSeq", 0), "state": STATE})
        elif p == "/ext/v1/admin/action" and body.get("actionId") == "reset_offset":
            STATE["offsetSec"] = 0.0; self._send(200, {"ok": True, "message": "Offset reset to 0s", "refreshSchema": True})
        elif p == "/ext/v1/admin/validate":
            vals = body.get("values") or {}; fs = vals.get("fontSize", 32)
            if not isinstance(fs, (int, float)) or not (16 <= fs <= 64):
                self._send(400, {"valid": False, "code": "validation_failed", "error": "fontSize out of range", "fieldErrors": {"fontSize": "Must be 16..64"}}); return
            self._send(200, {"valid": True, "renderedText": f"# {PLUGIN_ID}\nenabled={'yes' if vals.get('enabled', True) else 'no'}\nfont_size={int(fs)}\noffset_sec={vals.get('offsetSec', 0.0)}\n"})
        elif p == "/ext/v1/admin/reload": self._send(200, {"ok": True, "state": STATE})
        elif p == "/ext/v1/companion/action":
            if body.get("actionId") == "toggle": STATE["enabled"] = not STATE["enabled"]
            elif body.get("actionId") == "offset_delta": STATE["offsetSec"] = round(float(STATE["offsetSec"]) + float(body.get("value", 0)), 2)
            self._send(200, {"ok": True, "message": f"Applied {body.get('actionId')}", "state": STATE})
        elif p == "/ext/v1/companion/select":
            STATE["activeLine"] = str(body.get("id", "")); self._send(200, {"ok": True, "message": f"Jumped to {body.get('title', STATE['activeLine'])}", "refreshView": True, "state": STATE})
        else: self._send(404, {"code": "not_found", "error": "not_found"})
def watch_lifecycle(mpv_pid: int, mpv_sock: str, cleanup):
    if mpv_sock and os.name != "nt":
        def _ipc():
            s, dl = None, time.time() + 5.0
            while time.time() < dl:
                c = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                try: c.connect(mpv_sock); s = c; break
                except OSError: c.close(); time.sleep(0.1)
            if not s: return
            try:
                while s.recv(4096): pass
            except OSError: pass
            cleanup(); os._exit(0)
        threading.Thread(target=_ipc, daemon=True).start()
    if mpv_pid > 0 and mpv_pid != os.getpid() and os.name != "nt":
        def _pid():
            while True:
                time.sleep(0.25)
                try: os.kill(mpv_pid, 0)
                except OSError: cleanup(); os._exit(0)
        threading.Thread(target=_pid, daemon=True).start()
def main():
    mpv_pid = int(sys.argv[1]) if len(sys.argv) > 1 else os.getpid()
    mpv_sock = sys.argv[2] if len(sys.argv) > 2 else ""
    rt = os.environ.get("MPVHUB_RUNTIME_DIR") or subprocess.check_output([os.environ.get("MPVHUB_BIN", "mpvhub"), "print-runtime-dir"], text=True).strip()
    os.makedirs(os.path.join(rt, "instances"), mode=0o700, exist_ok=True)
    srv = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    reg = os.path.join(rt, "instances", f"{INSTANCE_ID}.json")
    rec = {"instanceId": INSTANCE_ID, "role": "extension", "pid": os.getpid(), "mpvPid": mpv_pid, "mpvSocket": mpv_sock,
        "rpcNetwork": "tcp", "rpcAddr": f"127.0.0.1:{srv.server_address[1]}", "rpcSecret": SECRET, "startedAt": STARTED_AT,
        "extensions": [{"protocolVersion": "ext-v1", "pluginId": PLUGIN_ID, "displayName": DISPLAY_NAME, "configFile": CONFIG_FILE, "configMode": "0644",
            "capabilities": {"adminSchema": True, "adminTune": True, "adminSave": True, "adminAction": True, "companionManifest": True, "companionState": True, "companionTune": True, "companionAction": True},
            "allowedCompanionRoutes": ["GET /ext/v1/companion/browse", "POST /ext/v1/companion/select"]}]}
    tmp = f"{reg}.{secrets.token_hex(4)}.tmp"
    with os.fdopen(os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w", encoding="utf-8") as f: json.dump(rec, f)
    os.replace(tmp, reg)
    def cleanup():
        try: os.remove(reg)
        except OSError: pass
    atexit.register(cleanup); signal.signal(signal.SIGTERM, lambda *_: (cleanup(), os._exit(0)))
    watch_lifecycle(mpv_pid, mpv_sock, cleanup); srv.serve_forever()
if __name__ == "__main__": main()
