#!/usr/bin/env python3
"""mpvhub/file-remote — Clean-room zero-dependency Python 3 ext-v1 L3 media browser extension.
Hosted via `mpvhub ext-serve` (zero OS-specific watchdog/registration boilerplate).
Inspired by cogentredtester/file-browser (MIT).
"""
import argparse, hmac, json, os, secrets, signal, socket, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PLUGIN_ID = "mpvhub/file-remote"
CONFIG_REL = "script-opts/mpvhub_file_remote.conf"
DEFAULT_EXTS = ["mkv", "mp4", "webm", "avi", "mov", "flac", "mp3", "m4a", "opus"]
MAX_BODY_BYTES = 1024 * 1024


def _parse_started_at(raw: str) -> int:
    try:
        val = int((raw or "").strip())
        if val > 0:
            return val
    except ValueError:
        pass
    return int(time.time() * 1000)


INSTANCE_ID = os.environ.get("MPVHUB_INSTANCE_ID") or secrets.token_hex(4)
STARTED_AT = _parse_started_at(os.environ.get("MPVHUB_STARTED_AT", ""))
RPC_SECRET = os.environ.get("MPVHUB_EXT_SECRET", "")


def is_zh(locale: str) -> bool:
    return (locale or "").strip().lower().startswith("zh")


def parse_conf_kv(text: str) -> dict:
    out = {}
    for line in text.replace("\r\n", "\n").split("\n"):
        s = line.strip()
        if not s or s.startswith("#") or "=" not in s:
            continue
        k, v = s.split("=", 1)
        out[k.strip()] = v.strip()
    return out


def render_conf_preserving_comments(orig_text: str, updates: dict) -> str:
    """Line-preserving .conf serializer for non-JSON ext-v1 renderedText saves."""
    lines = orig_text.replace("\r\n", "\n").split("\n") if orig_text.strip() else [
        "# mpvhub/file-remote configuration",
        "# Managed via mpvhub Studio (comments and unknown keys are preserved on save)",
    ]
    seen = set()
    out = []
    for line in lines:
        s = line.strip()
        if s and not s.startswith("#") and "=" in s:
            k = s.split("=", 1)[0].strip()
            if k in updates:
                out.append(f"{k}={updates[k]}")
                seen.add(k)
                continue
        out.append(line)
    for k, v in updates.items():
        if k not in seen:
            out.append(f"{k}={v}")
    return "\n".join(out).rstrip("\n") + "\n"


def _mpv_ipc_cmd_windows(pipe_path: str, cmd: list) -> dict:
    payload = (json.dumps({"command": cmd, "request_id": 1}) + "\n").encode("utf-8")
    deadline = time.time() + 2.0
    while True:
        try:
            with open(pipe_path, "r+b", buffering=0) as fh:
                fh.write(payload)
                for _ in range(10):
                    line = fh.readline()
                    if not line:
                        break
                    obj = json.loads(line.decode("utf-8", errors="replace"))
                    if obj.get("request_id") == 1:
                        return obj
            raise RuntimeError("mpv named pipe returned EOF before response")
        except OSError as exc:
            if getattr(exc, "winerror", None) == 231 and time.time() < deadline:
                time.sleep(0.05)
                continue
            raise


def mpv_ipc_cmd(sock_path: str, cmd: list) -> dict:
    if not sock_path:
        raise RuntimeError("mpv IPC socket not configured")
    if os.name == "nt":
        return _mpv_ipc_cmd_windows(sock_path, cmd)
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(2.0)
    try:
        s.connect(sock_path)
        payload = json.dumps({"command": cmd, "request_id": 1}) + "\n"
        s.sendall(payload.encode("utf-8"))
        f = s.makefile("r", encoding="utf-8", errors="replace")
        for _ in range(10):
            line = f.readline()
            if not line:
                break
            obj = json.loads(line)
            if obj.get("request_id") == 1:
                return obj
    finally:
        s.close()
    raise RuntimeError("mpv IPC returned EOF before response")


def default_media_root() -> str:
    """Prefer dedicated OS video library (~/Videos or ~/Movies) instead of exposing all of ~."""
    home = os.path.expanduser("~")
    for name in ("Videos", "Movies"):
        cand = os.path.join(home, name)
        if os.path.isdir(cand):
            return cand
    return ""


class FileRemoteApp:
    def __init__(self, mpv_socket: str, config_path: str, cli_root: str, admin_only: bool = False):
        self.lock = threading.Lock()
        self.admin_only = bool(admin_only)
        self.mpv_socket = "" if self.admin_only else mpv_socket
        self.config_path = config_path
        self.revision = 1
        self.last_seq = 0
        self.cfg = {
            "rootDir": cli_root or default_media_root(),
            "mediaExts": list(DEFAULT_EXTS),
            "showHidden": False,
            "sortBy": "name",
            "loopFile": False,
            "speed": 1.0,
        }
        self.current_file = ""
        self.reload_from_disk(config_path)
        if cli_root:
            self.cfg["rootDir"] = cli_root

    def reload_from_disk(self, path: str):
        if path and not self.config_path:
            self.config_path = path
        if not path or not os.path.isfile(path):
            return
        try:
            with open(path, encoding="utf-8") as fh:
                kv = parse_conf_kv(fh.read())
        except OSError:
            return
        with self.lock:
            if kv.get("root_dir"):
                self.cfg["rootDir"] = os.path.expanduser(kv["root_dir"])
            if kv.get("media_exts"):
                exts = [e.strip().lower().lstrip(".") for e in kv["media_exts"].split(",") if e.strip()]
                if exts:
                    self.cfg["mediaExts"] = exts
            if "show_hidden" in kv:
                self.cfg["showHidden"] = kv["show_hidden"].lower() in ("yes", "true", "1")
            if kv.get("sort_by") in ("name", "mtime"):
                self.cfg["sortBy"] = kv["sort_by"]
            if "loop_file" in kv:
                self.cfg["loopFile"] = kv["loop_file"].lower() in ("yes", "true", "1")
            if kv.get("speed"):
                try:
                    self.cfg["speed"] = max(0.25, min(4.0, float(kv["speed"])))
                except ValueError:
                    pass
            self.revision += 1

    def _safe_dir(self, rel_parent: str) -> tuple[str, str]:
        raw_root = str(self.cfg.get("rootDir") or "").strip()
        if not raw_root:
            raise ValueError("root directory is not configured")
        root = os.path.realpath(os.path.expanduser(raw_root))
        if not os.path.isdir(root):
            raise ValueError(f"root directory does not exist: {root}")
        target = os.path.realpath(os.path.join(root, rel_parent)) if rel_parent else root
        if target != root and not target.startswith(root + os.sep):
            raise ValueError("path escapes configured root_dir")
        return root, target

    def browse(self, parent_id: str, query: str, locale: str) -> dict:
        zh = is_zh(locale)
        with self.lock:
            raw_root = str(self.cfg.get("rootDir") or "").strip()
            if not raw_root:
                return {
                    "status": "empty",
                    "header": "未配置目录" if zh else "Folder Not Configured",
                    "items": [],
                    "emptyState": {
                        "kind": "empty",
                        "message": "尚未设置影视目录：请在电脑端 mpvhub 控制中心 → 手机远程选片设置中指定媒体文件夹。" if zh else "Media folder not configured: set Root Folder in mpvhub Studio -> Remote Media Browser settings.",
                    },
                }
            exts = set(e.lower() for e in self.cfg["mediaExts"])
            show_hidden = bool(self.cfg["showHidden"])
            sort_by = self.cfg["sortBy"]
            cur_file = self.current_file
            root, target = self._safe_dir(parent_id)
        if not os.path.isdir(target):
            raise ValueError("directory not found")
        q = query.strip().lower()
        dirs, files = [], []
        for entry in os.scandir(target):
            if not show_hidden and entry.name.startswith("."):
                continue
            if q and q not in entry.name.lower():
                continue
            rel = os.path.relpath(entry.path, root).replace("\\", "/")
            st = entry.stat(follow_symlinks=False)
            if entry.is_dir(follow_symlinks=False):
                dirs.append((entry.name.lower(), -st.st_mtime, {
                    "id": rel, "title": entry.name, "badge": "DIR", "expandable": True,
                }))
            elif entry.is_file(follow_symlinks=False):
                ext = os.path.splitext(entry.name)[1].lower().lstrip(".")
                if exts and ext not in exts:
                    continue
                size_mb = st.st_size / (1024 * 1024)
                files.append((entry.name.lower(), -st.st_mtime, {
                    "id": rel, "title": entry.name,
                    "subtitle": f"{size_mb:.1f} MiB" if size_mb >= 0.1 else f"{st.st_size} B",
                    "badge": ext.upper() if ext else "FILE",
                    "expandable": False,
                    "active": rel == cur_file,
                    "actions": [{"actionId": "enqueue_file", "label": "+队列" if zh else "+Queue"}],
                }))
        key_idx = 1 if sort_by == "mtime" else 0
        dirs.sort(key=lambda x: x[key_idx])
        files.sort(key=lambda x: x[key_idx])
        items = [x[2] for x in dirs] + [x[2] for x in files]
        resp = {
            "status": "ready" if items else "empty",
            "header": os.path.basename(target) if parent_id else os.path.basename(root),
            "items": items,
        }
        if not items:
            resp["emptyState"] = {
                "kind": "empty",
                "message": "当前目录没有匹配的媒体文件" if zh else "No matching media files in this folder",
            }
        return resp

    def select_file(self, rel_id: str, title: str, locale: str) -> dict:
        with self.lock:
            _, abs_path = self._safe_dir(rel_id)
            if not os.path.isfile(abs_path):
                raise ValueError("file not found")
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "replace"])
        with self.lock:
            self.current_file = rel_id
            self.revision += 1
        rev, st = self.state_envelope()
        name = title or os.path.basename(abs_path)
        return {
            "ok": True,
            "message": f"已切播：{name}" if is_zh(locale) else f"Playing: {name}",
            "refreshView": True,
            "revision": rev,
            "state": st,
        }

    def enqueue_file(self, rel_id: str, locale: str) -> dict:
        with self.lock:
            _, abs_path = self._safe_dir(rel_id)
            if not os.path.isfile(abs_path):
                raise ValueError("file not found")
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "append-play"])
        rev, st = self.state_envelope()
        name = os.path.basename(abs_path)
        return {
            "ok": True,
            "message": f"已加入播放队列：{name}" if is_zh(locale) else f"Queued: {name}",
            "revision": rev,
            "state": st,
        }

    def _root_label(self) -> str:
        raw = str(self.cfg.get("rootDir") or "").strip()
        if not raw:
            return "-"
        return os.path.basename(os.path.normpath(raw)) or raw

    def state_envelope(self) -> tuple[int, dict]:
        with self.lock:
            return self.revision, {
                "rootLabel": self._root_label(),
                "currentFile": os.path.basename(self.current_file) if self.current_file else "-",
                "loopFile": self.cfg["loopFile"],
                "speed": self.cfg["speed"],
                "sortBy": self.cfg["sortBy"],
            }

    def tune(self, patch: dict) -> dict:
        seq = int(patch.get("clientSeq") or 0)
        ipc_ops = []
        with self.lock:
            if seq > 0 and seq <= self.last_seq:
                rev, st = self.revision, {
                    "rootLabel": self._root_label(),
                    "currentFile": os.path.basename(self.current_file) if self.current_file else "-",
                    "loopFile": self.cfg["loopFile"],
                    "speed": self.cfg["speed"],
                    "sortBy": self.cfg["sortBy"],
                }
                return {"ok": True, "stale": True, "clientSeq": self.last_seq, "revision": rev, "state": st}
            if seq > self.last_seq:
                self.last_seq = seq
            if "rootDir" in patch and isinstance(patch["rootDir"], str):
                self.cfg["rootDir"] = os.path.expanduser(patch["rootDir"].strip())
            if "mediaExts" in patch and isinstance(patch["mediaExts"], list):
                self.cfg["mediaExts"] = [str(x).strip().lower().lstrip(".") for x in patch["mediaExts"] if str(x).strip()]
            if "showHidden" in patch:
                self.cfg["showHidden"] = bool(patch["showHidden"])
            if patch.get("sortBy") in ("name", "mtime"):
                self.cfg["sortBy"] = patch["sortBy"]
            if "loopFile" in patch:
                self.cfg["loopFile"] = bool(patch["loopFile"])
                ipc_ops.append(["set_property", "loop-file", "inf" if self.cfg["loopFile"] else "no"])
            if "speed" in patch and patch["speed"] is not None:
                try:
                    v = max(0.25, min(4.0, float(patch["speed"])))
                except (TypeError, ValueError) as exc:
                    raise ValueError("speed must be a valid number") from exc
                self.cfg["speed"] = v
                ipc_ops.append(["set_property", "speed", v])
            self.revision += 1
        for op in ipc_ops:
            mpv_ipc_cmd(self.mpv_socket, op)
        rev, st = self.state_envelope()
        return {"ok": True, "stale": False, "clientSeq": self.last_seq, "revision": rev, "state": st}

    def validate_and_render(self, req: dict, locale: str) -> tuple[int, dict]:
        zh = is_zh(locale)
        vals = req.get("values") or {}
        field_errors = {}
        with self.lock:
            cur_cfg = dict(self.cfg)
        root_dir = os.path.expanduser(str(vals.get("rootDir", cur_cfg["rootDir"])).strip())
        if not root_dir or not os.path.isdir(root_dir) or not os.access(root_dir, os.R_OK):
            field_errors["rootDir"] = "根目录不存在或不可访问" if zh else "Root directory does not exist or is unreadable"
        exts = vals.get("mediaExts", cur_cfg["mediaExts"])
        if not isinstance(exts, list) or not [e for e in exts if str(e).strip()]:
            field_errors["mediaExts"] = "至少保留一个媒体扩展名（如 mkv, mp4）" if zh else "Specify at least one media extension (e.g. mkv, mp4)"
        sort_by = str(vals.get("sortBy", cur_cfg["sortBy"]))
        if sort_by not in ("name", "mtime"):
            field_errors["sortBy"] = "排序方式仅支持 name 或 mtime" if zh else "sortBy must be name or mtime"
        speed = vals.get("speed", cur_cfg["speed"])
        try:
            speed_f = float(speed)
            if not (0.25 <= speed_f <= 4.0):
                field_errors["speed"] = "默认倍速必须在 0.25 到 4.0 之间" if zh else "speed must be between 0.25 and 4.0"
        except (TypeError, ValueError):
            field_errors["speed"] = "默认倍速必须为数字" if zh else "speed must be a number"
            speed_f = 1.0
        if field_errors:
            return 400, {
                "valid": False, "code": "validation_failed",
                "error": "; ".join(field_errors.values()),
                "fieldErrors": field_errors, "errors": list(field_errors.values()),
            }
        clean_exts = ",".join(str(x).strip().lower().lstrip(".") for x in exts if str(x).strip())
        rendered = render_conf_preserving_comments(str(req.get("currentDiskText", "")), {
            "root_dir": root_dir,
            "media_exts": clean_exts,
            "show_hidden": "yes" if vals.get("showHidden") else "no",
            "sort_by": sort_by,
            "loop_file": "yes" if vals.get("loopFile") else "no",
            "speed": f"{speed_f:.2f}",
        })
        return 200, {"valid": True, "renderedText": rendered}


def make_handler(app: FileRemoteApp, instance_id: str = INSTANCE_ID, started_at: int = STARTED_AT, rpc_secret: str = RPC_SECRET):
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

        def _auth(self) -> bool:
            if rpc_secret and hmac.compare_digest(self.headers.get("Authorization", ""), f"Bearer {rpc_secret}"):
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

        def do_GET(self):
            if not self._auth():
                return
            u = urlparse(self.path)
            loc = self.headers.get("X-Mpvhub-Locale", "en")
            zh = is_zh(loc)

            if u.path == "/ext/v1/health":
                caps = {
                    "adminSchema": True,
                    "adminTune": not app.admin_only,
                    "adminSave": True,
                    "adminAction": True,
                    "companionManifest": not app.admin_only,
                    "companionState": not app.admin_only,
                    "companionTune": not app.admin_only,
                    "companionAction": not app.admin_only,
                }
                ext_decl = {
                    "protocolVersion": "ext-v1",
                    "pluginId": PLUGIN_ID,
                    "displayName": "File Remote",
                    "displayNameL10n": {
                        "zh-CN": "手机远程选片",
                        "en": "File Remote",
                    },
                    "configFile": CONFIG_REL,
                    "configMode": "0644",
                    "capabilities": caps,
                }
                if not app.admin_only:
                    ext_decl["allowedCompanionRoutes"] = [
                        "GET /ext/v1/companion/browse",
                        "POST /ext/v1/companion/select",
                    ]
                self._send(200, {
                    "ok": True,
                    "protocolVersion": "ext-v1",
                    "instanceId": instance_id,
                    "startedAt": started_at,
                    "extensions": [ext_decl],
                })
            elif u.path == "/ext/v1/admin/schema":
                with app.lock:
                    vals = dict(app.cfg)
                raw_root = str(vals.get("rootDir") or "").strip()
                if not raw_root:
                    root_status = "未配置" if zh else "Not configured"
                elif os.path.isdir(raw_root) and os.access(raw_root, os.R_OK):
                    root_status = f"{raw_root}（有效）" if zh else f"{raw_root} (Valid)"
                else:
                    root_status = f"{raw_root}（目录不存在或不可读）" if zh else f"{raw_root} (Not found or unreadable)"
                live_flag = not app.admin_only
                self._send(200, {
                    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID,
                    "displayName": "手机远程选片" if zh else "Phone File Remote",
                    "configFile": CONFIG_REL, "configMode": "0644",
                    "statusItems": [
                        {"label": "浏览根目录" if zh else "Root Folder", "value": root_status},
                        {"label": "已支持扩展名" if zh else "Extensions", "value": f"{len(vals['mediaExts'])}" + (" 种" if zh else " types")},
                    ],
                    "actions": [{"id": "validate_root", "label": "检测根目录" if zh else "Check Root Folder", "passDraftValues": True}],
                    "values": vals,
                    "groups": [{"id": "browser", "label": "远程文件浏览设置" if zh else "Remote Media Browser Settings"}],
                    "fields": [
                        {"key": "rootDir", "group": "browser", "label": "媒体浏览根目录" if zh else "Media Root Folder", "type": "string", "placeholder": "/path/to/videos"},
                        {"key": "mediaExts", "group": "browser", "label": "显示媒体扩展名" if zh else "Media Extensions", "description": "逗号或换行分隔（如 mkv, mp4, flac）" if zh else "Comma or newline separated (e.g. mkv, mp4, flac)", "type": "tags", "live": live_flag},
                        {"key": "sortBy", "group": "browser", "label": "默认排序" if zh else "Default Sort", "type": "select", "live": live_flag, "options": [
                            {"value": "name", "label": "按文件名排序" if zh else "Sort by Name"},
                            {"value": "mtime", "label": "按修改时间倒序" if zh else "Newest Modified First"},
                        ]},
                        {"key": "showHidden", "group": "browser", "label": "显示隐藏文件/目录" if zh else "Show Hidden Entries", "type": "bool", "live": live_flag},
                        {"key": "loopFile", "group": "browser", "label": "单文件循环" if zh else "Loop Current File", "type": "bool", "live": live_flag},
                        {"key": "speed", "group": "browser", "label": "播放倍速" if zh else "Playback Speed", "type": "range", "min": 0.5, "max": 2.0, "step": 0.25, "unit": "x", "live": live_flag},
                    ],
                })
            elif not app.admin_only and u.path == "/ext/v1/companion/manifest":
                self._send(200, {
                    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID,
                    "displayName": "手机远程选片" if zh else "File Remote",
                    "statusMetric": {"key": "rootLabel", "label": "目录" if zh else "Folder"},
                    "quickActions": [{"actionId": "toggle_loop", "key": "loopFile", "onLabel": "循环:开" if zh else "Loop:On", "offLabel": "循环:关" if zh else "Loop:Off"}],
                    "tabs": [
                        {
                            "id": "files", "label": "选片浏览" if zh else "Browse", "primitive": "browser",
                            "searchable": True, "initialLoad": True,
                            "placeholder": "筛选当前目录文件名..." if zh else "Filter files in folder...",
                            "browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select",
                        },
                        {
                            "id": "ctrl", "label": "播放控制" if zh else "Controls", "primitive": "controls",
                            "title": "快速切播与倍速控制" if zh else "Quick Playback & Speed",
                            "metrics": [{"key": "currentFile", "label": "当前文件" if zh else "Current File"}],
                            "toggles": [{"key": "loopFile", "onLabel": "单文件循环：开" if zh else "Loop File: On", "offLabel": "单文件循环：关" if zh else "Loop File: Off"}],
                            "selects": [{"key": "speed", "label": "倍速" if zh else "Speed", "options": [
                                {"value": 0.75, "label": "0.75x"}, {"value": 1.0, "label": "1.0x"},
                                {"value": 1.25, "label": "1.25x"}, {"value": 1.5, "label": "1.5x"}, {"value": 2.0, "label": "2.0x"},
                            ]}],
                            "actions": [
                                {"actionId": "playlist_prev", "label": "上一项" if zh else "Prev"},
                                {"actionId": "playlist_next", "label": "下一项" if zh else "Next", "variant": "primary"},
                            ],
                        },
                    ],
                })
            elif not app.admin_only and u.path == "/ext/v1/companion/state":
                rev, st = app.state_envelope()
                self._send(200, {"revision": rev, "state": st})
            elif not app.admin_only and u.path == "/ext/v1/companion/browse":
                qs = parse_qs(u.query)
                try:
                    self._send(200, app.browse((qs.get("parentId") or [""])[0], (qs.get("q") or [""])[0], loc))
                except Exception as exc:
                    self._send(400, {"code": "browse_failed", "error": str(exc)})
            else:
                self._send(404, {"code": "not_found", "error": "not_found"})

        def do_POST(self):
            if not self._auth():
                return
            p = urlparse(self.path).path
            loc = self.headers.get("X-Mpvhub-Locale", "en")
            zh = is_zh(loc)
            try:
                body = self._body()
            except OverflowError:
                self._send(413, {"code": "body_too_large", "error": "request body exceeds 1 MiB limit"})
                return
            except (ValueError, UnicodeDecodeError, json.JSONDecodeError) as exc:
                self._send(400, {"code": "invalid_json", "error": str(exc)})
                return

            if p in ("/ext/v1/admin/tune", "/ext/v1/companion/tune"):
                if app.admin_only:
                    if p == "/ext/v1/admin/tune":
                        self._send(400, {"code": "offline_tune_unsupported", "error": "live tuning is disabled in offline admin-only mode"})
                    else:
                        self._send(404, {"code": "not_found", "error": "not_found"})
                    return
                try:
                    res = app.tune(body)
                except ValueError as exc:
                    self._send(400, {"code": "invalid_param", "error": str(exc)})
                    return
                except (OSError, RuntimeError) as exc:
                    self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})
                    return
                self._send(200, res)
            elif p == "/ext/v1/admin/validate":
                code, res = app.validate_and_render(body, loc)
                self._send(code, res)
            elif p == "/ext/v1/admin/reload":
                app.reload_from_disk(body.get("configPath") or app.config_path)
                rev, st = app.state_envelope()
                self._send(200, {"ok": True, "revision": rev, "state": st})
            elif p == "/ext/v1/admin/action":
                if body.get("actionId") == "validate_root":
                    draft = body.get("draftValues") or {}
                    with app.lock:
                        fallback_root = app.cfg["rootDir"]
                    rd = os.path.expanduser(str(draft.get("rootDir", fallback_root)).strip())
                    if not rd or not os.path.isdir(rd):
                        self._send(200, {
                            "ok": False,
                            "message": "根目录无效" if zh else "Invalid root directory",
                            "fieldErrors": {"rootDir": "目录不存在或无权限访问" if zh else "Directory does not exist or cannot be read"},
                        })
                    else:
                        try:
                            cnt = len(os.listdir(rd))
                        except OSError:
                            self._send(200, {
                                "ok": False,
                                "message": "根目录无法读取" if zh else "Root directory is unreadable",
                                "fieldErrors": {"rootDir": "目录无权限访问" if zh else "Directory cannot be read"},
                            })
                        else:
                            self._send(200, {"ok": True, "message": f"根目录有效：{rd}（顶层 {cnt} 项）" if zh else f"Valid root: {rd} ({cnt} entries)"})
                else:
                    self._send(400, {"code": "unknown_action", "error": "unknown_action"})
            elif not app.admin_only and p == "/ext/v1/companion/select":
                try:
                    self._send(200, app.select_file(str(body.get("id", "")), str(body.get("title", "")), loc))
                except ValueError as exc:
                    self._send(400, {"code": "select_failed", "error": str(exc)})
                except (OSError, RuntimeError) as exc:
                    self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})
            elif not app.admin_only and p == "/ext/v1/companion/action":
                aid = body.get("actionId")
                try:
                    if aid == "toggle_loop":
                        with app.lock:
                            next_loop = not app.cfg["loopFile"]
                        res = app.tune({"loopFile": next_loop})
                        self._send(200, {"ok": True, "message": "已切换单文件循环" if zh else "Toggled file loop", "revision": res["revision"], "state": res["state"]})
                    elif aid == "playlist_next":
                        mpv_ipc_cmd(app.mpv_socket, ["playlist-next", "weak"])
                        rev, st = app.state_envelope()
                        self._send(200, {"ok": True, "message": "已请求下一项" if zh else "Next playlist item", "revision": rev, "state": st})
                    elif aid == "playlist_prev":
                        mpv_ipc_cmd(app.mpv_socket, ["playlist-prev", "weak"])
                        rev, st = app.state_envelope()
                        self._send(200, {"ok": True, "message": "已请求上一项" if zh else "Previous playlist item", "revision": rev, "state": st})
                    elif aid == "enqueue_file":
                        try:
                            self._send(200, app.enqueue_file(str(body.get("itemId", "")), loc))
                        except ValueError as exc:
                            self._send(400, {"code": "enqueue_failed", "error": str(exc)})
                    else:
                        self._send(400, {"code": "unknown_action", "error": "unknown_action"})
                except (OSError, RuntimeError) as exc:
                    self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})
            else:
                self._send(404, {"code": "not_found", "error": "not_found"})

    return Handler


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--mpv-socket", default=os.environ.get("MPVHUB_MPV_SOCKET", ""))
    ap.add_argument("--config", default="")
    ap.add_argument("--root-dir", default="")
    ap.add_argument("--admin-only", action="store_true", help="run offline admin-only settings RPC server without connecting to mpv")
    args = ap.parse_args()

    admin_only = bool(args.admin_only or os.environ.get("MPVHUB_EXT_MODE", "").strip().lower() == "admin-only")
    ready_file = os.environ.get("MPVHUB_EXT_READY_FILE", "").strip()
    rpc_secret = os.environ.get("MPVHUB_EXT_SECRET", "").strip()
    instance_id = os.environ.get("MPVHUB_INSTANCE_ID", "").strip() or (
        f"offline-{secrets.token_hex(6)}" if admin_only else secrets.token_hex(4)
    )
    started_at = _parse_started_at(os.environ.get("MPVHUB_STARTED_AT", ""))

    if not ready_file:
        sys.stderr.write("mpvhub_file_remote: MPVHUB_EXT_READY_FILE must be set.\n")
        if admin_only:
            sys.exit(1)
        return
    if not rpc_secret:
        sys.stderr.write("mpvhub_file_remote: MPVHUB_EXT_SECRET must be set.\n")
        sys.exit(1)

    cfg_path = args.config.strip()
    if not cfg_path:
        mpv_cfg_dir = os.environ.get("MPVHUB_MPV_CONFIG_DIR", "").strip()
        if mpv_cfg_dir:
            cfg_path = os.path.join(mpv_cfg_dir, "script-opts", "mpvhub_file_remote.conf")

    app = FileRemoteApp(
        "" if admin_only else args.mpv_socket,
        cfg_path,
        args.root_dir,
        admin_only=admin_only,
    )
    srv = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(app, instance_id, started_at, rpc_secret))

    shutdown_once = threading.Event()

    def trigger_shutdown():
        if not shutdown_once.is_set():
            shutdown_once.set()
            threading.Thread(target=srv.shutdown, daemon=True).start()

    for sig in (signal.SIGINT, signal.SIGTERM):
        try:
            signal.signal(sig, lambda *_args: trigger_shutdown())
        except (ValueError, OSError):
            pass

    if admin_only:
        def watch_stdin():
            try:
                sys.stdin.read()
            except Exception:
                pass
            trigger_shutdown()

        threading.Thread(target=watch_stdin, daemon=True).start()

    tmp = f"{ready_file}.{secrets.token_hex(4)}.tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as fh:
        json.dump({
            "rpcNetwork": "tcp",
            "rpcAddr": f"127.0.0.1:{srv.server_address[1]}",
            "startedAt": started_at,
        }, fh)
    if os.name != "nt":
        os.chmod(tmp, 0o600)
    for attempt in range(6):
        try:
            os.replace(tmp, ready_file)
            break
        except PermissionError:
            if attempt == 5:
                raise
            time.sleep(0.015)

    try:
        srv.serve_forever()
    finally:
        srv.server_close()


if __name__ == "__main__":
    main()
