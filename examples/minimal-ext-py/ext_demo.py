#!/usr/bin/env python3
"""Minimal zero-dependency Python ext-v1 extension hosted via `mpvhub ext-serve`.
Zero OS-specific watchdog/registration boilerplate: ext-serve handles 0600 registration,
Windows Named Pipe / Unix IPC EOF monitoring, and process-tree teardown automatically.
"""
import hmac, json, os, secrets, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PLUGIN_ID, CONFIG_FILE = "example/lyrics-demo", "script-opts/lyrics_demo.conf"
INSTANCE_ID = os.environ.get("MPVHUB_INSTANCE_ID") or secrets.token_hex(4)
STARTED_AT = int(os.environ.get("MPVHUB_STARTED_AT") or int(time.time() * 1000))
SECRET = os.environ.get("MPVHUB_EXT_SECRET", "")
LOCK = threading.Lock()
STATE = {"enabled": True, "offsetSec": 0.0, "fontSize": 32, "activeLine": "line-1"}
META = {"rev": 1, "last_seq": 0}
LINES = [
    {"id": "line-1", "title": "Opening verse", "badge": "00:12"},
    {"id": "line-2", "title": "Chorus", "badge": "00:45"},
]

def merge_conf(disk_text: str, updates: dict) -> str:
    lines = disk_text.replace("\r\n", "\n").split("\n") if disk_text.strip() else [f"# {PLUGIN_ID}"]
    seen, out = set(), []
    for ln in lines:
        s = ln.strip()
        if s and not s.startswith("#") and "=" in s:
            k = s.split("=", 1)[0].strip()
            if k in updates:
                out.append(f"{k}={updates[k]}"); seen.add(k); continue
        out.append(ln)
    for k, v in updates.items():
        if k not in seen:
            out.append(f"{k}={v}")
    return "\n".join(out).rstrip("\n") + "\n"

def display_name(locale: str) -> str:
    return "歌词伴侣示例 (Python)" if locale.lower().startswith("zh") else "Lyrics Demo (Python)"

class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_): pass
    def _send(self, code: int, obj: dict):
        raw = json.dumps(obj, ensure_ascii=False).encode("utf-8")
        self.send_response(code); self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw))); self.end_headers(); self.wfile.write(raw)
    def _ok(self) -> bool:
        if SECRET and hmac.compare_digest(self.headers.get("Authorization", ""), f"Bearer {SECRET}"):
            return True
        self._send(401, {"code": "unauthorized", "error": "unauthorized"}); return False
    def do_GET(self):
        if not self._ok(): return
        u, loc = urlparse(self.path), self.headers.get("X-Mpvhub-Locale", "en")
        with LOCK:
            st, rev = dict(STATE), META["rev"]
        if u.path == "/ext/v1/health":
            self._send(200, {
                "ok": True, "protocolVersion": "ext-v1", "instanceId": INSTANCE_ID, "startedAt": STARTED_AT,
                "extensions": [{
                    "protocolVersion": "ext-v1", "pluginId": PLUGIN_ID, "displayName": display_name("en"),
                    "configFile": CONFIG_FILE, "configMode": "0644",
                    "capabilities": {"adminSchema": True, "adminTune": True, "adminSave": True, "adminAction": True,
                                     "companionManifest": True, "companionState": True, "companionTune": True, "companionAction": True},
                    "allowedCompanionRoutes": ["GET /ext/v1/companion/browse", "POST /ext/v1/companion/select"],
                }],
            })
        elif u.path == "/ext/v1/admin/schema":
            self._send(200, {
                "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID, "displayName": display_name(loc),
                "configFile": CONFIG_FILE, "configMode": "0644",
                "statusItems": [{"label": "Active", "value": st["activeLine"]}],
                "actions": [{"id": "reset_offset", "label": "Reset Offset"}],
                "values": {k: st[k] for k in ("enabled", "fontSize", "offsetSec")},
                "groups": [{"id": "main", "label": "Lyrics Appearance"}],
                "fields": [
                    {"key": "enabled", "group": "main", "label": "Enable Lyrics", "type": "bool", "live": True},
                    {"key": "fontSize", "group": "main", "label": "Font Size", "type": "range", "min": 16, "max": 64, "step": 2, "unit": "px", "live": True},
                    {"key": "offsetSec", "group": "main", "label": "Sync Offset", "type": "number", "min": -30, "max": 30, "step": 0.5, "unit": "s", "live": True},
                ],
            })
        elif u.path == "/ext/v1/companion/manifest":
            self._send(200, {
                "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID, "displayName": display_name(loc),
                "quickActions": [{"actionId": "toggle", "key": "enabled", "onLabel": "Hide", "offLabel": "Show"}],
                "tabs": [
                    {"id": "lines", "label": "Lyrics", "primitive": "browser", "searchable": True, "initialLoad": True,
                     "browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select"},
                    {"id": "ctrl", "label": "Tune", "primitive": "controls",
                     "toggles": [{"key": "enabled", "onLabel": "On", "offLabel": "Off"}],
                     "sliders": [{"key": "fontSize", "label": "Size", "min": 16, "max": 64, "step": 2, "unit": "px"}],
                     "steppers": [{"key": "offsetSec", "label": "Offset", "actionId": "offset_delta", "step": 0.5, "unit": "s"}]},
                ],
            })
        elif u.path == "/ext/v1/companion/state":
            self._send(200, {"revision": rev, "state": st})
        elif u.path == "/ext/v1/companion/browse":
            q = (parse_qs(u.query).get("q") or [""])[0].lower()
            items = [{**ln, "active": ln["id"] == st["activeLine"]} for ln in LINES if q in ln["title"].lower()]
            self._send(200, {"status": "ready" if items else "empty", "items": items})
        else:
            self._send(404, {"code": "not_found", "error": "not_found"})
    def do_POST(self):
        if not self._ok(): return
        try:
            n = int(self.headers.get("Content-Length", "0"))
            if n < 0 or n > 1024 * 1024: raise OverflowError()
            body = json.loads(self.rfile.read(n).decode("utf-8")) if n else {}
            if not isinstance(body, dict): raise ValueError()
        except OverflowError: self._send(413, {"code": "body_too_large", "error": "body_too_large"}); return
        except Exception: self._send(400, {"code": "invalid_json", "error": "invalid_json"}); return
        p = urlparse(self.path).path
        if p in ("/ext/v1/admin/tune", "/ext/v1/companion/tune"):
            seq = int(body.get("clientSeq") or 0)
            with LOCK:
                if seq > 0 and seq <= META["last_seq"]:
                    self._send(200, {"ok": True, "stale": True, "clientSeq": META["last_seq"], "revision": META["rev"], "state": dict(STATE)}); return
                if seq > META["last_seq"]: META["last_seq"] = seq
                for k in ("enabled", "fontSize", "offsetSec"):
                    if k in body and body[k] is not None: STATE[k] = body[k]
                META["rev"] += 1
                self._send(200, {"ok": True, "stale": False, "clientSeq": META["last_seq"], "revision": META["rev"], "state": dict(STATE)})
        elif p == "/ext/v1/admin/action" and body.get("actionId") == "reset_offset":
            with LOCK: STATE["offsetSec"] = 0.0; META["rev"] += 1
            self._send(200, {"ok": True, "message": "Offset reset to 0s", "refreshSchema": True})
        elif p == "/ext/v1/admin/validate":
            vals = body.get("values") or {}; fs = vals.get("fontSize", 32)
            if not isinstance(fs, (int, float)) or not (16 <= fs <= 64):
                self._send(400, {"valid": False, "code": "validation_failed", "error": "fontSize out of range", "fieldErrors": {"fontSize": "Must be 16..64"}}); return
            rendered = merge_conf(str(body.get("currentDiskText", "")), {
                "enabled": "yes" if vals.get("enabled", True) else "no",
                "font_size": int(fs),
                "offset_sec": vals.get("offsetSec", 0.0),
            })
            self._send(200, {"valid": True, "renderedText": rendered})
        elif p == "/ext/v1/admin/reload":
            with LOCK: self._send(200, {"ok": True, "revision": META["rev"], "state": dict(STATE)})
        elif p == "/ext/v1/companion/action":
            with LOCK:
                if body.get("actionId") == "toggle": STATE["enabled"] = not STATE["enabled"]
                elif body.get("actionId") == "offset_delta": STATE["offsetSec"] = round(float(STATE["offsetSec"]) + float(body.get("value", 0)), 2)
                META["rev"] += 1
                self._send(200, {"ok": True, "message": f"Applied {body.get('actionId')}", "revision": META["rev"], "state": dict(STATE)})
        elif p == "/ext/v1/companion/select":
            with LOCK:
                STATE["activeLine"] = str(body.get("id", "")); META["rev"] += 1
                self._send(200, {"ok": True, "message": f"Jumped to {body.get('title', STATE['activeLine'])}", "refreshView": True, "revision": META["rev"], "state": dict(STATE)})
        else:
            self._send(404, {"code": "not_found", "error": "not_found"})

def main():
    ready_file = os.environ.get("MPVHUB_EXT_READY_FILE", "")
    if not ready_file:
        sys.stderr.write("lyrics-demo: MPVHUB_EXT_READY_FILE not set; running standalone/headless mode (exit).\n")
        return
    if not SECRET:
        sys.stderr.write("lyrics-demo: MPVHUB_EXT_SECRET must be set when running under mpvhub ext-serve.\n")
        sys.exit(1)
    srv = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    tmp = f"{ready_file}.tmp"
    with os.fdopen(os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w", encoding="utf-8") as fh:
        json.dump({"rpcNetwork": "tcp", "rpcAddr": f"127.0.0.1:{srv.server_address[1]}"}, fh)
    os.replace(tmp, ready_file)
    srv.serve_forever()

if __name__ == "__main__":
    main()
