"""HTTP ext-v1 RPC handler for mpvhub/file-remote."""

import hmac
import json
import os
from http.server import BaseHTTPRequestHandler
from urllib.parse import parse_qs, urlparse

from file_remote_fs import _has_ctrl_newline_or_nul, is_zh

PLUGIN_ID = "mpvhub/file-remote"
DISPLAY_NAME_EN = "Remote Media Browser"
DISPLAY_NAME_ZH = "手机远程选片"
CONFIG_REL = "script-opts/mpvhub_file_remote.conf"
MAX_BODY_BYTES = 1024 * 1024


def _build_health_payload(admin_only: bool, instance_id: str, started_at: int) -> dict:
    caps = {
        "adminSchema": True,
        "adminTune": not admin_only,
        "adminSave": True,
        "adminAction": True,
        "companionManifest": not admin_only,
        "companionState": not admin_only,
        "companionTune": not admin_only,
        "companionAction": not admin_only,
    }
    ext_decl = {
        "protocolVersion": "ext-v1",
        "pluginId": PLUGIN_ID,
        "displayName": DISPLAY_NAME_EN,
        "displayNameL10n": {
            "en": DISPLAY_NAME_EN,
            "zh-CN": DISPLAY_NAME_ZH,
        },
        "configFile": CONFIG_REL,
        "configMode": "0644",
        "capabilities": caps,
    }
    if not admin_only:
        ext_decl["allowedCompanionRoutes"] = [
            "GET /ext/v1/companion/browse",
            "POST /ext/v1/companion/select",
        ]
    return {
        "ok": True,
        "protocolVersion": "ext-v1",
        "instanceId": instance_id,
        "startedAt": started_at,
        "extensions": [ext_decl],
    }


def _build_admin_schema_payload(app, zh: bool) -> dict:
    tr = (lambda z, e: z) if zh else (lambda z, e: e)
    with app.lock:
        vals = dict(app.cfg)
    raw_root = str(vals.get("rootDir") or "").strip()
    if not raw_root:
        root_status = tr("未配置", "Not configured")
    elif os.path.isdir(raw_root) and os.access(raw_root, os.R_OK):
        root_status = tr(f"{raw_root}（有效）", f"{raw_root} (Valid)")
    else:
        root_status = tr(
            f"{raw_root}（目录不存在或不可读）",
            f"{raw_root} (Not found or unreadable)",
        )
    live_flag = not app.admin_only
    return {
        "protocolVersion": "ext-v1",
        "schemaVersion": 1,
        "pluginId": PLUGIN_ID,
        "displayName": tr(DISPLAY_NAME_ZH, DISPLAY_NAME_EN),
        "configFile": CONFIG_REL,
        "configMode": "0644",
        "statusItems": [
            {"label": tr("浏览根目录", "Root Folder"), "value": root_status},
            {
                "label": tr("已支持扩展名", "Extensions"),
                "value": f"{len(vals['mediaExts'])}{tr(' 种', ' types')}",
            },
        ],
        "actions": [
            {
                "id": "validate_root",
                "label": tr("检测根目录", "Check Root Folder"),
                "passDraftValues": True,
            }
        ],
        "values": vals,
        "groups": [
            {
                "id": "browser",
                "label": tr("远程文件浏览设置", "Remote Media Browser Settings"),
            }
        ],
        "fields": [
            {
                "key": "rootDir",
                "group": "browser",
                "label": tr("媒体浏览根目录", "Media Root Folder"),
                "type": "string",
                "placeholder": "/path/to/videos",
            },
            {
                "key": "mediaExts",
                "group": "browser",
                "label": tr("显示媒体扩展名", "Media Extensions"),
                "description": tr(
                    "逗号或换行分隔（如 mkv, mp4, flac）",
                    "Comma or newline separated (e.g. mkv, mp4, flac)",
                ),
                "type": "tags",
                "live": live_flag,
            },
            {
                "key": "sortBy",
                "group": "browser",
                "label": tr("默认排序", "Default Sort"),
                "type": "select",
                "live": live_flag,
                "options": [
                    {"value": "name", "label": tr("按文件名排序", "Sort by Name")},
                    {"value": "mtime", "label": tr("按修改时间倒序", "Newest Modified First")},
                ],
            },
            {
                "key": "showHidden",
                "group": "browser",
                "label": tr("显示隐藏文件/目录", "Show Hidden Entries"),
                "type": "bool",
                "live": live_flag,
            },
            {
                "key": "loopFile",
                "group": "browser",
                "label": tr("单文件循环", "Loop Current File"),
                "type": "bool",
                "live": live_flag,
            },
            {
                "key": "speed",
                "group": "browser",
                "label": tr("播放倍速", "Playback Speed"),
                "type": "range",
                "min": 0.5,
                "max": 2.0,
                "step": 0.25,
                "unit": "x",
                "live": live_flag,
            },
        ],
    }


def _build_companion_manifest_payload(zh: bool) -> dict:
    tr = (lambda z, e: z) if zh else (lambda z, e: e)
    return {
        "protocolVersion": "ext-v1",
        "schemaVersion": 1,
        "pluginId": PLUGIN_ID,
        "displayName": tr(DISPLAY_NAME_ZH, DISPLAY_NAME_EN),
        "statusMetric": {"key": "rootLabel", "label": tr("目录", "Folder")},
        "quickActions": [
            {
                "actionId": "toggle_loop",
                "key": "loopFile",
                "onLabel": tr("循环:开", "Loop:On"),
                "offLabel": tr("循环:关", "Loop:Off"),
            }
        ],
        "tabs": [
            {
                "id": "files",
                "label": tr("选片浏览", "Browse"),
                "primitive": "browser",
                "searchable": True,
                "initialLoad": True,
                "placeholder": tr("筛选当前目录文件名...", "Filter files in folder..."),
                "browseEndpoint": "/ext/v1/companion/browse",
                "selectEndpoint": "/ext/v1/companion/select",
            },
            {
                "id": "ctrl",
                "label": tr("播放控制", "Controls"),
                "primitive": "controls",
                "title": tr("快速切播与倍速控制", "Quick Playback & Speed"),
                "metrics": [{"key": "currentFile", "label": tr("当前文件", "Current File")}],
                "toggles": [
                    {
                        "key": "loopFile",
                        "onLabel": tr("单文件循环：开", "Loop File: On"),
                        "offLabel": tr("单文件循环：关", "Loop File: Off"),
                    }
                ],
                "selects": [
                    {
                        "key": "speed",
                        "label": tr("倍速", "Speed"),
                        "options": [
                            {"value": 0.75, "label": "0.75x"},
                            {"value": 1.0, "label": "1.0x"},
                            {"value": 1.25, "label": "1.25x"},
                            {"value": 1.5, "label": "1.5x"},
                            {"value": 2.0, "label": "2.0x"},
                        ],
                    }
                ],
                "actions": [
                    {"actionId": "playlist_prev", "label": tr("上一项", "Prev")},
                    {"actionId": "playlist_next", "label": tr("下一项", "Next"), "variant": "primary"},
                ],
            },
        ],
    }


def _handle_admin_action(app, body: dict, zh: bool) -> tuple[int, dict]:
    if body.get("actionId") != "validate_root":
        return 400, {"code": "unknown_action", "error": "unknown_action"}
    draft = body.get("draftValues") or {}
    with app.lock:
        fallback_root = app.cfg["rootDir"]
    raw_rd = draft.get("rootDir", fallback_root)
    if not isinstance(raw_rd, str) or _has_ctrl_newline_or_nul(raw_rd):
        return 200, {
            "ok": False,
            "message": "根目录无效" if zh else "Invalid root directory",
            "fieldErrors": {
                "rootDir": (
                    "根目录不能包含换行或空字符" if zh else "Root directory must not contain CR, LF, or NUL"
                )
            },
        }
    rd = os.path.expanduser(raw_rd.strip())
    if not rd or not os.path.isdir(rd):
        return 200, {
            "ok": False,
            "message": "根目录无效" if zh else "Invalid root directory",
            "fieldErrors": {
                "rootDir": ("目录不存在或无权限访问" if zh else "Directory does not exist or cannot be read")
            },
        }
    try:
        cnt = len(os.listdir(rd))
    except OSError:
        return 200, {
            "ok": False,
            "message": "根目录无法读取" if zh else "Root directory is unreadable",
            "fieldErrors": {"rootDir": "目录无权限访问" if zh else "Directory cannot be read"},
        }
    msg = f"根目录有效：{rd}（顶层 {cnt} 项）" if zh else f"Valid root: {rd} ({cnt} entries)"
    return 200, {"ok": True, "message": msg}


def _handle_companion_action(app, body: dict, loc: str) -> tuple[int, dict]:
    aid = body.get("actionId")
    try:
        if aid == "toggle_loop":
            return 200, app.toggle_loop(loc)
        if aid == "playlist_next":
            return 200, app.playlist_step("playlist-next", loc)
        if aid == "playlist_prev":
            return 200, app.playlist_step("playlist-prev", loc)
        if aid == "enqueue_file":
            try:
                return 200, app.enqueue_file(str(body.get("itemId", "")), loc)
            except ValueError as exc:
                return 400, {"code": "enqueue_failed", "error": str(exc)}
        return 400, {"code": "unknown_action", "error": "unknown_action"}
    except (OSError, RuntimeError):
        return 502, {"code": "mpv_ipc_failed", "error": "mpv IPC command failed"}


class _FileRemoteHandler(BaseHTTPRequestHandler):
    app = None
    instance_id: str = ""
    started_at: int = 0
    rpc_secret: str = ""

    def log_message(self, *_):
        pass

    def _send(self, code: int, obj: dict):
        raw = json.dumps(obj, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def _auth(self) -> bool:
        header = self.headers.get("Authorization", "")
        if self.rpc_secret and hmac.compare_digest(header, f"Bearer {self.rpc_secret}"):
            return True
        self._send(401, {"code": "unauthorized", "error": "unauthorized"})
        return False

    def _body(self) -> dict:
        try:
            n = int(self.headers.get("Content-Length", "0"))
        except ValueError as exc:
            raise ValueError("invalid Content-Length") from exc
        if n < 0 or n > MAX_BODY_BYTES:
            raise OverflowError("request body too large")
        if n == 0:
            return {}
        raw = self.rfile.read(n).decode("utf-8", errors="strict")
        obj = json.loads(raw)
        if not isinstance(obj, dict):
            raise ValueError("JSON body must be an object")
        return obj

    def _get_browse(self, u, loc: str):
        qs = parse_qs(u.query)
        parent_id = (qs.get("parentId") or [""])[0]
        query = (qs.get("q") or [""])[0]
        try:
            self._send(200, self.app.browse(parent_id, query, loc))
        except ValueError as exc:
            self._send(400, {"code": "browse_failed", "error": str(exc)})
        except Exception:
            self._send(400, {"code": "browse_failed", "error": "failed to browse directory"})

    def do_GET(self):
        if not self._auth():
            return
        u = urlparse(self.path)
        loc = self.headers.get("X-Mpvhub-Locale", "en")
        zh = is_zh(loc)

        if u.path == "/ext/v1/health":
            self._send(
                200,
                _build_health_payload(self.app.admin_only, self.instance_id, self.started_at),
            )
        elif u.path == "/ext/v1/admin/schema":
            self._send(200, _build_admin_schema_payload(self.app, zh))
        elif not self.app.admin_only and u.path == "/ext/v1/companion/manifest":
            self._send(200, _build_companion_manifest_payload(zh))
        elif not self.app.admin_only and u.path == "/ext/v1/companion/state":
            rev, st = self.app.state_envelope()
            self._send(200, {"revision": rev, "state": st})
        elif not self.app.admin_only and u.path == "/ext/v1/companion/browse":
            self._get_browse(u, loc)
        else:
            self._send(404, {"code": "not_found", "error": "not_found"})

    def _post_admin_tune(self, body: dict):
        if self.app.admin_only:
            self._send(
                400,
                {
                    "code": "offline_tune_unsupported",
                    "error": "live tuning is disabled in offline admin-only mode",
                },
            )
            return
        try:
            self._send(200, self.app.tune(body))
        except ValueError as exc:
            self._send(400, {"code": "invalid_param", "error": str(exc)})
        except (OSError, RuntimeError) as exc:
            self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})

    def _post_companion_tune(self, body: dict):
        if self.app.admin_only:
            self._send(404, {"code": "not_found", "error": "not_found"})
            return
        try:
            self._send(200, self.app.tune_companion(body))
        except ValueError as exc:
            self._send(400, {"code": "invalid_param", "error": str(exc)})
        except (OSError, RuntimeError):
            self._send(502, {"code": "mpv_ipc_failed", "error": "mpv IPC command failed"})

    def _post_companion_select(self, body: dict, loc: str):
        try:
            res = self.app.select_file(str(body.get("id", "")), str(body.get("title", "")), loc)
            self._send(200, res)
        except ValueError as exc:
            self._send(400, {"code": "select_failed", "error": str(exc)})
        except (OSError, RuntimeError):
            self._send(502, {"code": "mpv_ipc_failed", "error": "mpv IPC command failed"})

    def do_POST(self):
        if not self._auth():
            return
        p = urlparse(self.path).path
        loc = self.headers.get("X-Mpvhub-Locale", "en")
        zh = is_zh(loc)
        try:
            body = self._body()
        except OverflowError:
            self._send(
                413,
                {"code": "body_too_large", "error": "request body exceeds 1 MiB limit"},
            )
            return
        except (ValueError, UnicodeDecodeError, json.JSONDecodeError) as exc:
            self._send(400, {"code": "invalid_json", "error": str(exc)})
            return

        if p == "/ext/v1/admin/tune":
            self._post_admin_tune(body)
        elif p == "/ext/v1/companion/tune":
            self._post_companion_tune(body)
        elif p == "/ext/v1/admin/validate":
            code, res = self.app.validate_and_render(body, loc)
            self._send(code, res)
        elif p == "/ext/v1/admin/reload":
            self.app.reload_from_disk(body.get("configPath") or self.app.config_path)
            rev, st = self.app.state_envelope(sync=False)
            self._send(200, {"ok": True, "revision": rev, "state": st})
        elif p == "/ext/v1/admin/action":
            code, res = _handle_admin_action(self.app, body, zh)
            self._send(code, res)
        elif not self.app.admin_only and p == "/ext/v1/companion/select":
            self._post_companion_select(body, loc)
        elif not self.app.admin_only and p == "/ext/v1/companion/action":
            code, res = _handle_companion_action(self.app, body, loc)
            self._send(code, res)
        else:
            self._send(404, {"code": "not_found", "error": "not_found"})


def make_handler(app, instance_id: str, started_at: int, rpc_secret: str):
    class Handler(_FileRemoteHandler):
        pass

    Handler.app = app
    Handler.instance_id = instance_id
    Handler.started_at = started_at
    Handler.rpc_secret = rpc_secret
    return Handler
