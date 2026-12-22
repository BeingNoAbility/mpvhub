#!/usr/bin/env python3
"""mpvhub/file-remote — Clean-room zero-dependency Python 3 ext-v1 L3 media browser extension.
Inspired by cogentredtester/file-browser (MIT).
Demonstrates: cross-language TCP loopback + 64-hex secret, non-JSON .conf renderedText save
preserving comments, ExtPanel tags/actions/fieldErrors, Companion single-mode browser with
initialLoad + N-level breadcrumbs + Unicode/space string IDs + neutral badges, and controls.
"""
import argparse, atexit, ctypes, hmac, json, os, secrets, signal, socket, subprocess, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PLUGIN_ID = "mpvhub/file-remote"
DISPLAY_NAME = "文件远程浏览 (File Remote)"
CONFIG_REL = "script-opts/mpvhub_file_remote.conf"
DEFAULT_EXTS = ["mkv", "mp4", "webm", "avi", "mov", "flac", "mp3", "m4a", "opus"]
MAX_BODY_BYTES = 1024 * 1024

INSTANCE_ID = secrets.token_hex(4)
STARTED_AT = int(time.time() * 1000)
RPC_SECRET = secrets.token_hex(32)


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
        "# Managed via mpvhub Studio (comments are preserved on save)",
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
    """Send a single JSON IPC command to mpv (Unix domain socket or Windows Named Pipe)."""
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


class FileRemoteApp:
    def __init__(self, mpv_socket: str, config_path: str, cli_root: str):
        self.lock = threading.Lock()
        self.mpv_socket = mpv_socket
        self.config_path = config_path
        self.cfg = {
            "rootDir": cli_root or os.path.expanduser("~"),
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
        if not path or not os.path.isfile(path):
            return
        try:
            kv = parse_conf_kv(open(path, encoding="utf-8").read())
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

    def _safe_dir(self, rel_parent: str) -> str:
        root = os.path.realpath(os.path.expanduser(self.cfg["rootDir"]))
        if not os.path.isdir(root):
            raise ValueError(f"root directory does not exist: {root}")
        target = os.path.realpath(os.path.join(root, rel_parent)) if rel_parent else root
        if target != root and not target.startswith(root + os.sep):
            raise ValueError("path escapes configured root_dir")
        return root, target

    def browse(self, parent_id: str, query: str) -> dict:
        with self.lock:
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
                    "actions": [{"actionId": "enqueue_file", "label": "+队列"}],
                }))
        key_idx = 1 if sort_by == "mtime" else 0
        dirs.sort(key=lambda x: x[key_idx])
        files.sort(key=lambda x: x[key_idx])
        return {
            "parentTitle": os.path.basename(target) if parent_id else os.path.basename(root),
            "items": [x[2] for x in dirs] + [x[2] for x in files],
        }

    def select_file(self, rel_id: str, title: str) -> dict:
        with self.lock:
            root, abs_path = self._safe_dir(rel_id)
            if not os.path.isfile(abs_path):
                raise ValueError("file not found")
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "replace"])
        with self.lock:
            self.current_file = rel_id
        return {
            "ok": True,
            "message": f"已切播：{title or os.path.basename(abs_path)}",
            "refreshView": True,
            "state": self.ext_state(),
        }

    def enqueue_file(self, rel_id: str) -> dict:
        with self.lock:
            root, abs_path = self._safe_dir(rel_id)
            if not os.path.isfile(abs_path):
                raise ValueError("file not found")
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "append-play"])
        return {"ok": True, "message": f"已加入播放队列：{os.path.basename(abs_path)}", "state": self.ext_state()}

    def ext_state(self) -> dict:
        with self.lock:
            return {
                "rootLabel": os.path.basename(os.path.normpath(self.cfg["rootDir"])) or self.cfg["rootDir"],
                "currentFile": os.path.basename(self.current_file) if self.current_file else "未选择",
                "loopFile": self.cfg["loopFile"],
                "speed": self.cfg["speed"],
                "sortBy": self.cfg["sortBy"],
            }

    def tune(self, patch: dict) -> dict:
        ipc_ops = []
        with self.lock:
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
        for op in ipc_ops:
            mpv_ipc_cmd(self.mpv_socket, op)
        return self.ext_state()

    def validate_and_render(self, req: dict) -> tuple[int, dict]:
        vals = req.get("values") or {}
        field_errors = {}
        with self.lock:
            cur_cfg = dict(self.cfg)
        root_dir = os.path.expanduser(str(vals.get("rootDir", cur_cfg["rootDir"])).strip())
        if not root_dir or not os.path.isdir(root_dir):
            field_errors["rootDir"] = "根目录不存在或不可访问，请填写有效的本地文件夹路径"
        exts = vals.get("mediaExts", cur_cfg["mediaExts"])
        if not isinstance(exts, list) or not [e for e in exts if str(e).strip()]:
            field_errors["mediaExts"] = "至少保留一个媒体扩展名（如 mkv, mp4）"
        sort_by = str(vals.get("sortBy", cur_cfg["sortBy"]))
        if sort_by not in ("name", "mtime"):
            field_errors["sortBy"] = "排序方式仅支持 name 或 mtime"
        speed = vals.get("speed", cur_cfg["speed"])
        try:
            speed_f = float(speed)
            if not (0.25 <= speed_f <= 4.0):
                field_errors["speed"] = "默认倍速必须在 0.25 到 4.0 之间"
        except (TypeError, ValueError):
            field_errors["speed"] = "默认倍速必须为数字"
            speed_f = 1.0
        if field_errors:
            return 400, {
                "valid": False, "code": "validation_failed",
                "error": "；".join(field_errors.values()),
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


def make_handler(app: FileRemoteApp):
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
            if hmac.compare_digest(self.headers.get("Authorization", ""), f"Bearer {RPC_SECRET}"):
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
            if u.path == "/ext/v1/ping":
                self._send(200, {"protocolVersion": "ext-v1", "instanceId": INSTANCE_ID, "startedAt": STARTED_AT, "pluginId": PLUGIN_ID})
            elif u.path == "/ext/v1/admin/schema":
                with app.lock:
                    vals = dict(app.cfg)
                self._send(200, {
                    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID, "displayName": DISPLAY_NAME,
                    "configFile": CONFIG_REL, "configMode": "0644",
                    "statusItems": [
                        {"label": "浏览根目录", "value": vals["rootDir"]},
                        {"label": "已支持扩展名", "value": f"{len(vals['mediaExts'])} 种"},
                    ],
                    "actions": [{"id": "validate_root", "label": "检测根目录并统计媒体数", "passDraftValues": True}],
                    "values": vals,
                    "groups": [{
                        "id": "browser", "title": "远程文件浏览配置（.conf 保注释落盘）",
                        "fields": [
                            {"key": "rootDir", "label": "媒体浏览根目录", "type": "string", "placeholder": "/path/to/videos"},
                            {"key": "mediaExts", "label": "显示媒体扩展名", "description": "逗号或换行分隔（如 mkv, mp4, flac）", "type": "tags", "live": True},
                            {"key": "sortBy", "label": "默认排序", "type": "select", "live": True, "options": [
                                {"value": "name", "label": "按文件名排序"},
                                {"value": "mtime", "label": "按修改时间倒序"},
                            ]},
                            {"key": "showHidden", "label": "显示隐藏文件/目录", "type": "bool", "live": True},
                            {"key": "loopFile", "label": "单曲/单集循环", "type": "bool", "live": True},
                            {"key": "speed", "label": "播放倍速", "type": "range", "min": 0.5, "max": 2.0, "step": 0.25, "unit": "x", "live": True},
                        ],
                    }],
                })
            elif u.path == "/ext/v1/companion/manifest":
                self._send(200, {
                    "protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": PLUGIN_ID, "displayName": DISPLAY_NAME,
                    "statusMetric": {"label": "目录", "stateKey": "rootLabel"},
                    "quickActions": [{"actionId": "toggle_loop", "stateKey": "loopFile", "onLabel": "循环:开", "offLabel": "循环:关"}],
                    "tabs": [
                        {
                            "id": "files", "label": "选片浏览", "primitive": "browser",
                            "searchable": True, "initialLoad": True, "placeholder": "筛选当前目录文件名...",
                            "browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select",
                        },
                        {
                            "id": "ctrl", "label": "播放控制", "primitive": "controls",
                            "title": "快速切播与倍速控制",
                            "metrics": [{"label": "当前文件", "stateKey": "currentFile"}],
                            "toggles": [{"key": "loopFile", "onLabel": "单文件循环：开", "offLabel": "单文件循环：关"}],
                            "selects": [{"key": "speed", "label": "倍速", "options": [
                                {"value": 0.75, "label": "0.75x"}, {"value": 1.0, "label": "1.0x"},
                                {"value": 1.25, "label": "1.25x"}, {"value": 1.5, "label": "1.5x"}, {"value": 2.0, "label": "2.0x"},
                            ]}],
                            "actions": [
                                {"actionId": "playlist_prev", "label": "上一项"},
                                {"actionId": "playlist_next", "label": "下一项", "variant": "primary"},
                            ],
                        },
                    ],
                })
            elif u.path == "/ext/v1/companion/state":
                self._send(200, app.ext_state())
            elif u.path == "/ext/v1/companion/browse":
                qs = parse_qs(u.query)
                try:
                    self._send(200, app.browse((qs.get("parentId") or [""])[0], (qs.get("q") or [""])[0]))
                except Exception as exc:
                    self._send(400, {"code": "browse_failed", "error": str(exc)})
            else:
                self._send(404, {"code": "not_found", "error": "not_found"})

        def do_POST(self):
            if not self._auth():
                return
            p = urlparse(self.path).path
            try:
                body = self._body()
            except OverflowError:
                self._send(413, {"code": "body_too_large", "error": "request body exceeds 1 MiB limit"})
                return
            except (ValueError, UnicodeDecodeError, json.JSONDecodeError) as exc:
                self._send(400, {"code": "invalid_json", "error": str(exc)})
                return
            if p in ("/ext/v1/admin/tune", "/ext/v1/companion/tune"):
                try:
                    st = app.tune(body)
                except ValueError as exc:
                    self._send(400, {"code": "invalid_param", "error": str(exc)})
                    return
                except (OSError, RuntimeError) as exc:
                    self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})
                    return
                self._send(200, {"ok": True, "clientSeq": body.get("clientSeq", 0), "state": st})
            elif p == "/ext/v1/admin/validate":
                code, res = app.validate_and_render(body)
                self._send(code, res)
            elif p == "/ext/v1/admin/reload":
                app.reload_from_disk(body.get("configPath") or app.config_path)
                self._send(200, {"ok": True, "state": app.ext_state()})
            elif p == "/ext/v1/admin/action":
                if body.get("actionId") == "validate_root":
                    draft = body.get("draftValues") or {}
                    with app.lock:
                        fallback_root = app.cfg["rootDir"]
                    rd = os.path.expanduser(str(draft.get("rootDir", fallback_root)).strip())
                    if not rd or not os.path.isdir(rd):
                        self._send(200, {"ok": False, "message": "根目录无效", "fieldErrors": {"rootDir": "目录不存在或无权限访问"}})
                    else:
                        cnt = len(os.listdir(rd))
                        self._send(200, {"ok": True, "message": f"根目录有效：{rd}（顶层 {cnt} 项）"})
                else:
                    self._send(400, {"code": "unknown_action", "error": "unknown_action"})
            elif p == "/ext/v1/companion/select":
                try:
                    self._send(200, app.select_file(str(body.get("id", "")), str(body.get("title", ""))))
                except ValueError as exc:
                    self._send(400, {"code": "select_failed", "error": str(exc)})
                except (OSError, RuntimeError) as exc:
                    self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})
            elif p == "/ext/v1/companion/action":
                aid = body.get("actionId")
                try:
                    if aid == "toggle_loop":
                        with app.lock:
                            next_loop = not app.cfg["loopFile"]
                        st = app.tune({"loopFile": next_loop})
                        self._send(200, {"ok": True, "message": "已切换单文件循环", "state": st})
                    elif aid == "playlist_next":
                        mpv_ipc_cmd(app.mpv_socket, ["playlist-next", "weak"])
                        self._send(200, {"ok": True, "message": "已请求下一项", "state": app.ext_state()})
                    elif aid == "playlist_prev":
                        mpv_ipc_cmd(app.mpv_socket, ["playlist-prev", "weak"])
                        self._send(200, {"ok": True, "message": "已请求上一项", "state": app.ext_state()})
                    elif aid == "enqueue_file":
                        try:
                            self._send(200, app.enqueue_file(str(body.get("itemId", ""))))
                        except ValueError as exc:
                            self._send(400, {"code": "enqueue_failed", "error": str(exc)})
                    else:
                        self._send(400, {"code": "unknown_action", "error": "unknown_action"})
                except (OSError, RuntimeError) as exc:
                    self._send(502, {"code": "mpv_ipc_failed", "error": str(exc)})
            else:
                self._send(404, {"code": "not_found", "error": "not_found"})

    return Handler


def _is_pid_alive(pid: int) -> bool:
    if pid <= 0:
        return True
    if os.name == "nt":
        k32 = ctypes.windll.kernel32
        h = k32.OpenProcess(0x1000, False, pid)  # PROCESS_QUERY_LIMITED_INFORMATION
        if not h:
            return False
        try:
            code = ctypes.c_ulong(0)
            return bool(k32.GetExitCodeProcess(h, ctypes.byref(code))) and code.value == 259
        finally:
            k32.CloseHandle(h)
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True


def start_parent_watchdog(parent_pid: int, mpv_socket: str, shutdown_fn):
    if mpv_socket:
        def _ipc_eof_loop():
            # Retry cold-start mpv IPC listener for up to 5s before entering EOF wait;
            # never suicide on transient startup race!
            deadline = time.time() + 5.0
            if os.name == "nt":
                fh = None
                while time.time() < deadline:
                    try:
                        fh = open(mpv_socket, "rb", buffering=0)
                        break
                    except OSError:
                        time.sleep(0.1)
                if fh is None:
                    return  # fall back to parent_pid watchdog
                try:
                    while fh.readline():
                        pass
                except OSError:
                    pass
                finally:
                    try:
                        fh.close()
                    except OSError:
                        pass
                    shutdown_fn()
                    os._exit(0)
            else:
                s = None
                while time.time() < deadline:
                    cand = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                    try:
                        cand.connect(mpv_socket)
                        s = cand
                        break
                    except OSError:
                        cand.close()
                        time.sleep(0.1)
                if s is None:
                    return  # fall back to parent_pid watchdog
                try:
                    while s.recv(4096):
                        pass
                except OSError:
                    pass
                finally:
                    try:
                        s.close()
                    except OSError:
                        pass
                    shutdown_fn()
                    os._exit(0)
        threading.Thread(target=_ipc_eof_loop, daemon=True).start()
    if parent_pid <= 0 or parent_pid == os.getpid():
        return
    def _loop():
        while True:
            time.sleep(0.25)
            if not _is_pid_alive(parent_pid):
                shutdown_fn()
                os._exit(0)
    threading.Thread(target=_loop, daemon=True).start()


def resolve_runtime_dir() -> str:
    if os.environ.get("MPVHUB_RUNTIME_DIR"):
        return os.environ["MPVHUB_RUNTIME_DIR"]
    return subprocess.check_output([os.environ.get("MPVHUB_BIN", "mpvhub"), "print-runtime-dir"], text=True).strip()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--mpv-pid", type=int, default=os.getpid())
    ap.add_argument("--mpv-socket", default="")
    ap.add_argument("--mpv-config-dir", default="")
    ap.add_argument("--config", default="")
    ap.add_argument("--root-dir", default="")
    args = ap.parse_args()

    rt_dir = resolve_runtime_dir()
    os.makedirs(os.path.join(rt_dir, "instances"), mode=0o700, exist_ok=True)
    app = FileRemoteApp(args.mpv_socket, args.config, args.root_dir)
    srv = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(app))
    reg_path = os.path.join(rt_dir, "instances", f"{INSTANCE_ID}.json")

    rec = {
        "instanceId": INSTANCE_ID,
        "role": "extension",
        "pid": os.getpid(),
        "mpvPid": args.mpv_pid,
        "mpvSocket": args.mpv_socket,
        "mpvConfigDir": args.mpv_config_dir,
        "rpcNetwork": "tcp",
        "rpcAddr": f"127.0.0.1:{srv.server_address[1]}",
        "rpcSecret": RPC_SECRET,
        "startedAt": STARTED_AT,
        "extensions": [{
            "protocolVersion": "ext-v1",
            "pluginId": PLUGIN_ID,
            "displayName": DISPLAY_NAME,
            "configFile": CONFIG_REL,
            "configMode": "0644",
            "capabilities": {
                "adminSchema": True, "adminTune": True, "adminSave": True, "adminAction": True,
                "companionManifest": True, "companionState": True, "companionTune": True, "companionAction": True,
            },
            "allowedCompanionRoutes": [
                "GET /ext/v1/companion/browse",
                "POST /ext/v1/companion/select",
            ],
        }],
    }
    # Atomic 0600 creation (zero world-readable TOCTOU window for rpcSecret!)
    tmp = f"{reg_path}.{secrets.token_hex(4)}.tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as fh:
        json.dump(rec, fh)
    if os.name != "nt":
        os.chmod(tmp, 0o600)
    os.replace(tmp, reg_path)

    def cleanup():
        try:
            os.remove(reg_path)
        except OSError:
            pass

    atexit.register(cleanup)
    signal.signal(signal.SIGTERM, lambda *_: (cleanup(), os._exit(0)))
    start_parent_watchdog(args.mpv_pid, args.mpv_socket, cleanup)
    srv.serve_forever()


if __name__ == "__main__":
    main()
