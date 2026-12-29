#!/usr/bin/env python3
"""Minimal zero-dependency Python ext-v1 extension hosted via `mpvhub ext-serve`.
Zero OS-specific watchdog/registration boilerplate: ext-serve handles 0600 registration,
Windows Named Pipe / Unix IPC EOF monitoring, and process-tree teardown automatically.
"""

import contextlib
import hmac
import json
import math
import os
import secrets
import signal
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PLUGIN_ID = "example/lyrics-demo"
CONFIG_FILE = "script-opts/lyrics_demo.conf"
DISPLAY_NAME_EN = "Lyrics Demo"
DISPLAY_NAME_ZH = "歌词伴侣极简示例 (Python)"
REPLACE_RETRY_COUNT = 8
REPLACE_RETRY_BASE_SEC = 0.015


def _parse_started_at(raw: str) -> int:
    try:
        val = int((raw or "").strip())
        if val > 0:
            return val
    except ValueError:
        pass
    return int(time.time() * 1000)


INSTANCE_ID = os.environ.get("MPVHUB_INSTANCE_ID", "").strip() or secrets.token_hex(4)
STARTED_AT = _parse_started_at(os.environ.get("MPVHUB_STARTED_AT", ""))
SECRET = os.environ.get("MPVHUB_EXT_SECRET", "").strip()
DEFAULT_CONFIG_PATH = (
    os.path.join(os.environ.get("MPVHUB_MPV_CONFIG_DIR", "").strip(), *CONFIG_FILE.split("/"))
    if os.environ.get("MPVHUB_MPV_CONFIG_DIR", "").strip()
    else ""
)

LOCK = threading.Lock()
STATE = {"enabled": True, "offsetSec": 0.0, "fontSize": 32, "activeLine": "line-1"}
META = {"rev": 1, "last_seq": 0, "config_path": DEFAULT_CONFIG_PATH}
LINES = [
    {"id": "line-1", "title": "Opening verse", "badge": "00:12"},
    {"id": "line-2", "title": "Chorus", "badge": "00:45"},
]


def is_zh(locale: str) -> bool:
    return (locale or "").strip().lower().startswith("zh")


def display_name(locale: str) -> str:
    return DISPLAY_NAME_ZH if is_zh(locale) else DISPLAY_NAME_EN


def parse_conf(text: str) -> dict:
    out = {}
    for line in text.replace("\r\n", "\n").split("\n"):
        s = line.strip()
        if not s or s.startswith("#") or "=" not in s:
            continue
        k, v = s.split("=", 1)
        out[k.strip()] = v.strip()
    return out


def merge_conf(disk_text: str, updates: dict) -> str:
    safe_updates = {}
    for k, v in updates.items():
        ks, vs = str(k), str(v)
        if not ks or "=" in ks or any(ch in ks for ch in ("\r", "\n", "\x00")):
            raise ValueError(f"invalid config key: {ks!r}")
        if any(ch in vs for ch in ("\r", "\n", "\x00")):
            raise ValueError(f"invalid control character for {ks}")
        safe_updates[ks] = vs

    lines = disk_text.replace("\r\n", "\n").split("\n") if disk_text.strip() else [f"# {PLUGIN_ID}"]
    seen, out = set(), []
    for ln in lines:
        s = ln.strip()
        if s and not s.startswith("#") and "=" in s:
            k = s.split("=", 1)[0].strip()
            if k in safe_updates:
                out.append(f"{k}={safe_updates[k]}")
                seen.add(k)
                continue
        out.append(ln)
    for k, v in safe_updates.items():
        if k not in seen:
            out.append(f"{k}={v}")
    return "\n".join(out).rstrip("\n") + "\n"


def reload_config_from_disk(config_path: str) -> bool:
    path = (config_path or "").strip()
    with LOCK:
        if path:
            META["config_path"] = path
        else:
            path = META["config_path"]
    if not path or not os.path.isfile(path):
        return False
    try:
        with open(path, encoding="utf-8") as fh:
            kv = parse_conf(fh.read())
    except OSError:
        return False
    with LOCK:
        if "enabled" in kv:
            STATE["enabled"] = kv["enabled"].lower() in ("yes", "true", "1")
        if "font_size" in kv:
            try:
                fs = int(float(kv["font_size"]))
                if 16 <= fs <= 64:
                    STATE["fontSize"] = fs
            except ValueError:
                pass
        if "offset_sec" in kv:
            try:
                off = float(kv["offset_sec"])
                if math.isfinite(off) and -30.0 <= off <= 30.0:
                    STATE["offsetSec"] = round(off, 2)
            except ValueError:
                pass
        META["rev"] += 1
    return True


def atomic_write_json(target_path: str, payload: dict) -> None:
    """Atomically write JSON with 0600 mode and bounded Windows PermissionError (WinError 5/32) retry."""
    parent = os.path.dirname(os.path.abspath(target_path))
    if parent:
        os.makedirs(parent, exist_ok=True)
    tmp = f"{target_path}.{secrets.token_hex(4)}.tmp"
    try:
        fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            json.dump(payload, fh, ensure_ascii=False)
        if os.name != "nt":
            os.chmod(tmp, 0o600)
        for attempt in range(REPLACE_RETRY_COUNT):
            try:
                os.replace(tmp, target_path)
                return
            except PermissionError as exc:
                winerr = getattr(exc, "winerror", None)
                retryable = (os.name == "nt") and (winerr in (5, 32, None))
                if not retryable or attempt == REPLACE_RETRY_COUNT - 1:
                    raise
                time.sleep(REPLACE_RETRY_BASE_SEC * (attempt + 1))
    except Exception:
        try:
            if os.path.exists(tmp):
                os.remove(tmp)
        except OSError:
            pass
        raise


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def _send(self, code: int, obj: dict):
        raw = json.dumps(obj, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def _ok(self) -> bool:
        if SECRET and hmac.compare_digest(self.headers.get("Authorization", ""), f"Bearer {SECRET}"):
            return True
        self._send(401, {"code": "unauthorized", "error": "unauthorized"})
        return False

    def do_GET(self):
        if not self._ok():
            return
        u = urlparse(self.path)
        loc = self.headers.get("X-Mpvhub-Locale", "en")
        zh = is_zh(loc)
        with LOCK:
            st, rev = dict(STATE), META["rev"]
        if u.path == "/ext/v1/health":
            self._send(
                200,
                {
                    "ok": True,
                    "protocolVersion": "ext-v1",
                    "instanceId": INSTANCE_ID,
                    "startedAt": STARTED_AT,
                    "extensions": [
                        {
                            "protocolVersion": "ext-v1",
                            "pluginId": PLUGIN_ID,
                            "displayName": DISPLAY_NAME_EN,
                            "displayNameL10n": {
                                "en": DISPLAY_NAME_EN,
                                "zh-CN": DISPLAY_NAME_ZH,
                            },
                            "configFile": CONFIG_FILE,
                            "configMode": "0644",
                            "capabilities": {
                                "adminSchema": True,
                                "adminTune": True,
                                "adminSave": True,
                                "adminAction": True,
                                "companionManifest": True,
                                "companionState": True,
                                "companionTune": True,
                                "companionAction": True,
                            },
                            "allowedCompanionRoutes": [
                                "GET /ext/v1/companion/browse",
                                "POST /ext/v1/companion/select",
                            ],
                        }
                    ],
                },
            )
        elif u.path == "/ext/v1/admin/schema":
            self._send(
                200,
                {
                    "protocolVersion": "ext-v1",
                    "schemaVersion": 1,
                    "pluginId": PLUGIN_ID,
                    "displayName": display_name(loc),
                    "configFile": CONFIG_FILE,
                    "configMode": "0644",
                    "statusItems": [{"label": "当前行" if zh else "Active", "value": st["activeLine"]}],
                    "actions": [{"id": "reset_offset", "label": "重置偏移" if zh else "Reset Offset"}],
                    "values": {k: st[k] for k in ("enabled", "fontSize", "offsetSec")},
                    "groups": [
                        {"id": "main", "label": "歌词外观与同步" if zh else "Lyrics Appearance & Sync"}
                    ],
                    "fields": [
                        {
                            "key": "enabled",
                            "group": "main",
                            "label": "启用歌词显示" if zh else "Enable Lyrics",
                            "type": "bool",
                            "default": True,
                            "live": True,
                        },
                        {
                            "key": "fontSize",
                            "group": "main",
                            "label": "歌词字号" if zh else "Font Size",
                            "type": "range",
                            "default": 32,
                            "min": 16,
                            "max": 64,
                            "step": 2,
                            "unit": "px",
                            "live": True,
                        },
                        {
                            "key": "offsetSec",
                            "group": "main",
                            "label": "时间同步偏移" if zh else "Sync Offset",
                            "type": "number",
                            "default": 0.0,
                            "min": -30,
                            "max": 30,
                            "step": 0.5,
                            "unit": "s",
                            "live": True,
                        },
                    ],
                },
            )
        elif u.path == "/ext/v1/companion/manifest":
            self._send(
                200,
                {
                    "protocolVersion": "ext-v1",
                    "schemaVersion": 1,
                    "pluginId": PLUGIN_ID,
                    "displayName": display_name(loc),
                    "quickActions": [
                        {
                            "actionId": "toggle",
                            "key": "enabled",
                            "onLabel": "隐藏" if zh else "Hide",
                            "offLabel": "显示" if zh else "Show",
                        }
                    ],
                    "tabs": [
                        {
                            "id": "lines",
                            "label": "歌词行" if zh else "Lyrics",
                            "primitive": "browser",
                            "searchable": True,
                            "initialLoad": True,
                            "browseEndpoint": "/ext/v1/companion/browse",
                            "selectEndpoint": "/ext/v1/companion/select",
                        },
                        {
                            "id": "ctrl",
                            "label": "微调" if zh else "Tune",
                            "primitive": "controls",
                            "toggles": [
                                {
                                    "key": "enabled",
                                    "onLabel": "开启" if zh else "On",
                                    "offLabel": "关闭" if zh else "Off",
                                }
                            ],
                            "sliders": [
                                {
                                    "key": "fontSize",
                                    "label": "字号" if zh else "Size",
                                    "min": 16,
                                    "max": 64,
                                    "step": 2,
                                    "unit": "px",
                                }
                            ],
                            "steppers": [
                                {
                                    "key": "offsetSec",
                                    "label": "偏移" if zh else "Offset",
                                    "actionId": "offset_delta",
                                    "step": 0.5,
                                    "unit": "s",
                                }
                            ],
                        },
                    ],
                },
            )
        elif u.path == "/ext/v1/companion/state":
            self._send(200, {"revision": rev, "state": st})
        elif u.path == "/ext/v1/companion/browse":
            q = (parse_qs(u.query).get("q") or [""])[0].lower()
            items = [
                {**ln, "active": ln["id"] == st["activeLine"]} for ln in LINES if q in ln["title"].lower()
            ]
            self._send(200, {"status": "ready" if items else "empty", "items": items})
        else:
            self._send(404, {"code": "not_found", "error": "not_found"})

    def _read_json_body(self) -> dict | None:
        try:
            n = int(self.headers.get("Content-Length", "0"))
            if n < 0 or n > 1024 * 1024:
                raise OverflowError()
            body = json.loads(self.rfile.read(n).decode("utf-8")) if n else {}
            if not isinstance(body, dict):
                raise ValueError()
            return body
        except OverflowError:
            self._send(413, {"code": "body_too_large", "error": "body_too_large"})
            return None
        except Exception:
            self._send(400, {"code": "invalid_json", "error": "invalid_json"})
            return None

    def _post_tune(self, body: dict) -> None:
        seq = int(body.get("clientSeq") or 0)
        with LOCK:
            if seq > 0 and seq <= META["last_seq"]:
                self._send(
                    200,
                    {
                        "ok": True,
                        "stale": True,
                        "clientSeq": META["last_seq"],
                        "revision": META["rev"],
                        "state": dict(STATE),
                    },
                )
                return
            if seq > META["last_seq"]:
                META["last_seq"] = seq
            if "enabled" in body and body["enabled"] is not None:
                STATE["enabled"] = bool(body["enabled"])
            font_val = body.get("fontSize")
            if font_val is not None and not isinstance(font_val, bool):
                STATE["fontSize"] = max(16, min(64, int(float(font_val))))
            off_val = body.get("offsetSec")
            if off_val is not None and not isinstance(off_val, bool):
                off = float(off_val)
                if math.isfinite(off):
                    STATE["offsetSec"] = round(max(-30.0, min(30.0, off)), 2)
            META["rev"] += 1
            self._send(
                200,
                {
                    "ok": True,
                    "stale": False,
                    "clientSeq": META["last_seq"],
                    "revision": META["rev"],
                    "state": dict(STATE),
                },
            )

    def _post_admin_validate(self, body: dict, zh: bool) -> None:
        vals = body.get("values") or {}
        field_errors = {}
        fs = vals.get("fontSize", 32)
        if (
            isinstance(fs, bool)
            or not isinstance(fs, (int, float))
            or not math.isfinite(float(fs))
            or not (16 <= fs <= 64)
        ):
            field_errors["fontSize"] = "字号必须在 16 到 64 之间" if zh else "Must be 16..64"
        off = vals.get("offsetSec", 0.0)
        if (
            isinstance(off, bool)
            or not isinstance(off, (int, float))
            or not math.isfinite(float(off))
            or not (-30 <= off <= 30)
        ):
            field_errors["offsetSec"] = "时间偏移必须在 -30 到 30 秒之间" if zh else "Must be -30..30"
        if field_errors:
            self._send(
                400,
                {
                    "valid": False,
                    "code": "validation_failed",
                    "error": "; ".join(field_errors.values()),
                    "fieldErrors": field_errors,
                },
            )
            return
        rendered = merge_conf(
            str(body.get("currentDiskText", "")),
            {
                "enabled": "yes" if vals.get("enabled", True) else "no",
                "font_size": int(fs),
                "offset_sec": round(float(off), 2),
            },
        )
        self._send(200, {"valid": True, "renderedText": rendered})

    def _post_companion_action(self, body: dict) -> None:
        with LOCK:
            if body.get("actionId") == "toggle":
                STATE["enabled"] = not STATE["enabled"]
            elif body.get("actionId") == "offset_delta":
                next_off = float(STATE["offsetSec"]) + float(body.get("value", 0))
                STATE["offsetSec"] = round(max(-30.0, min(30.0, next_off)), 2)
            META["rev"] += 1
            self._send(
                200,
                {
                    "ok": True,
                    "message": f"Applied {body.get('actionId')}",
                    "revision": META["rev"],
                    "state": dict(STATE),
                },
            )

    def do_POST(self):
        if not self._ok():
            return
        body = self._read_json_body()
        if body is None:
            return
        p = urlparse(self.path).path
        zh = is_zh(self.headers.get("X-Mpvhub-Locale", "en"))

        if p in ("/ext/v1/admin/tune", "/ext/v1/companion/tune"):
            self._post_tune(body)
        elif p == "/ext/v1/admin/action" and body.get("actionId") == "reset_offset":
            with LOCK:
                STATE["offsetSec"] = 0.0
                META["rev"] += 1
            msg = "已重置时间偏移为 0s" if zh else "Offset reset to 0s"
            self._send(200, {"ok": True, "message": msg, "refreshSchema": True})
        elif p == "/ext/v1/admin/validate":
            self._post_admin_validate(body, zh)
        elif p == "/ext/v1/admin/reload":
            reload_config_from_disk(str(body.get("configPath") or ""))
            with LOCK:
                self._send(200, {"ok": True, "revision": META["rev"], "state": dict(STATE)})
        elif p == "/ext/v1/companion/action":
            self._post_companion_action(body)
        elif p == "/ext/v1/companion/select":
            with LOCK:
                STATE["activeLine"] = str(body.get("id", ""))
                META["rev"] += 1
                self._send(
                    200,
                    {
                        "ok": True,
                        "message": f"Jumped to {body.get('title', STATE['activeLine'])}",
                        "refreshView": True,
                        "revision": META["rev"],
                        "state": dict(STATE),
                    },
                )
        else:
            self._send(404, {"code": "not_found", "error": "not_found"})


def main():
    ready_file = os.environ.get("MPVHUB_EXT_READY_FILE", "").strip()
    if not ready_file:
        sys.stderr.write(
            "lyrics-demo: MPVHUB_EXT_READY_FILE not set; running standalone/headless mode (exit).\n"
        )
        return
    if not SECRET:
        sys.stderr.write("lyrics-demo: MPVHUB_EXT_SECRET must be set when running under mpvhub ext-serve.\n")
        sys.exit(1)

    if DEFAULT_CONFIG_PATH:
        reload_config_from_disk(DEFAULT_CONFIG_PATH)

    srv = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    shutdown_once = threading.Event()

    def trigger_shutdown(*_args):
        if not shutdown_once.is_set():
            shutdown_once.set()
            threading.Thread(target=srv.shutdown, daemon=True).start()

    for sig in (signal.SIGINT, signal.SIGTERM):
        with contextlib.suppress(ValueError, OSError):
            signal.signal(sig, trigger_shutdown)

    atomic_write_json(
        ready_file,
        {
            "rpcNetwork": "tcp",
            "rpcAddr": f"127.0.0.1:{srv.server_address[1]}",
            "startedAt": STARTED_AT,
        },
    )

    try:
        srv.serve_forever()
    finally:
        srv.server_close()


if __name__ == "__main__":
    main()
