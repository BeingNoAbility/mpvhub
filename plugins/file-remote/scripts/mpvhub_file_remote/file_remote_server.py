#!/usr/bin/env python3
"""mpvhub/file-remote — Clean-room zero-dependency Python 3 ext-v1 L3 media browser extension.
Hosted via `mpvhub ext-serve` (zero OS-specific watchdog/registration boilerplate).
Inspired by cogentredtester/file-browser (MIT).
"""

import argparse
import contextlib
import json
import os
import secrets
import signal
import sys
import threading
import time
from http.server import ThreadingHTTPServer

_SCRIPT_DIR = os.path.dirname(os.path.realpath(__file__))
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from file_remote_fs import (  # noqa: E402
    DEFAULT_EXTS,
    RE_MEDIA_EXT,
    _has_ctrl_newline_or_nul as _has_ctrl_newline_or_nul,
    _has_hidden_segment as _has_hidden_segment,
    _has_win_hidden_ancestor as _has_win_hidden_ancestor,
    _is_win_hidden_or_system_stat as _is_win_hidden_or_system_stat,
    _validate_media_exts as _validate_media_exts,
    apply_conf_kv,
    default_media_root,
    is_hidden_path,
    is_zh,
    parse_client_seq,
    parse_conf_kv,
    parse_speed_value,
    parse_tune_patch,
    render_conf_preserving_comments,
    root_display_label,
    safe_resolve_under_root,
    scan_dir_entries,
    validate_admin_values,
)
from file_remote_http import (  # noqa: E402
    CONFIG_REL as CONFIG_REL,
    DISPLAY_NAME_EN as DISPLAY_NAME_EN,
    DISPLAY_NAME_ZH as DISPLAY_NAME_ZH,
    MAX_BODY_BYTES as MAX_BODY_BYTES,
    PLUGIN_ID as PLUGIN_ID,
    make_handler as _make_http_handler,
)
from file_remote_ipc import (  # noqa: E402
    MAX_IPC_LINE_BYTES as MAX_IPC_LINE_BYTES,
    _parse_mpv_loop_file as _parse_mpv_loop_file,
    mpv_ipc_cmd,
    query_live_mpv_props,
    resolve_live_mpv_path,
)

COMPANION_TUNE_ALLOWED_KEYS = frozenset({"loopFile", "speed", "sortBy", "clientSeq"})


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


def make_handler(
    app: "FileRemoteApp",
    instance_id: str = INSTANCE_ID,
    started_at: int = STARTED_AT,
    rpc_secret: str = RPC_SECRET,
):
    return _make_http_handler(app, instance_id, started_at, rpc_secret)


class FileRemoteApp:
    _parse_client_seq = staticmethod(parse_client_seq)
    _parse_speed = staticmethod(parse_speed_value)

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
        self.current_file_display = ""
        self.reload_from_disk(config_path)
        if cli_root:
            self.cfg["rootDir"] = cli_root

    def sync_live_mpv_state(self, timeout: float = 0.35) -> None:
        """Best-effort on-demand sync of live mpv path, speed, and loop-file in online mode."""
        if self.admin_only or not self.mpv_socket:
            return
        props = query_live_mpv_props(self.mpv_socket, timeout)
        if props is None:
            return
        speed_known, new_speed, loop_known, new_loop, path_known, live_path = props
        new_rel, new_display = "", ""
        if path_known and live_path:
            with self.lock:
                raw_root = str(self.cfg.get("rootDir") or "").strip()
            new_rel, new_display = resolve_live_mpv_path(self.mpv_socket, live_path, raw_root, timeout)
        with self.lock:
            changed = False
            if path_known and (self.current_file != new_rel or self.current_file_display != new_display):
                self.current_file = new_rel
                self.current_file_display = new_display
                changed = True
            if speed_known and new_speed is not None and abs(float(self.cfg["speed"]) - new_speed) > 1e-4:
                self.cfg["speed"] = new_speed
                changed = True
            if loop_known and new_loop is not None and bool(self.cfg["loopFile"]) != new_loop:
                self.cfg["loopFile"] = new_loop
                changed = True
            if changed:
                self.revision += 1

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
            apply_conf_kv(self.cfg, kv)
            self.revision += 1

    def _safe_dir(self, rel_parent: str) -> tuple[str, str]:
        return safe_resolve_under_root(self.cfg.get("rootDir", ""), rel_parent)

    def _resolve_allowed_file(self, rel_id: str) -> str:
        if not isinstance(rel_id, str) or not rel_id.strip():
            raise ValueError("file not found")
        with self.lock:
            exts = {e.lower() for e in self.cfg["mediaExts"] if RE_MEDIA_EXT.match(str(e).lower())}
            show_hidden = bool(self.cfg["showHidden"])
            root, abs_path = self._safe_dir(rel_id)
        if not show_hidden and is_hidden_path(root, rel_id, abs_path):
            raise ValueError("file is not allowed")
        if not os.path.isfile(abs_path):
            raise ValueError("file not found")
        ext_abs = os.path.splitext(abs_path)[1].lower().lstrip(".")
        ext_rel = os.path.splitext(rel_id)[1].lower().lstrip(".")
        if not exts or not ext_abs or ext_abs not in exts or ext_rel not in exts:
            raise ValueError("file type is not allowed")
        return abs_path

    def _valid_exts_locked(self) -> set[str]:
        return {e.lower() for e in self.cfg["mediaExts"] if RE_MEDIA_EXT.match(str(e).lower())}

    def browse(self, parent_id: str, query: str, locale: str) -> dict:
        zh = is_zh(locale)
        tr = (lambda z, e: z) if zh else (lambda z, e: e)
        self.sync_live_mpv_state()
        with self.lock:
            raw_root = str(self.cfg.get("rootDir") or "").strip()
            if not raw_root:
                return {
                    "status": "empty",
                    "header": tr("未配置目录", "Folder Not Configured"),
                    "items": [],
                    "emptyState": {
                        "kind": "empty",
                        "message": tr(
                            "尚未设置影视目录：请在电脑端 mpvhub 控制中心 → "
                            "手机远程选片设置中指定媒体文件夹。",
                            "Media folder not configured: set Root Folder in "
                            "mpvhub Studio -> Remote Media Browser settings.",
                        ),
                    },
                }
            exts = self._valid_exts_locked()
            show_hidden = bool(self.cfg["showHidden"])
            sort_by = self.cfg["sortBy"]
            cur_file = self.current_file
            root, target = self._safe_dir(parent_id)
        if not show_hidden and is_hidden_path(root, parent_id, target):
            raise ValueError("directory is not accessible")
        if not os.path.isdir(target):
            raise ValueError("directory not found")
        try:
            dirs, files = scan_dir_entries(root, target, exts, show_hidden, query, cur_file, zh)
        except OSError as exc:
            raise ValueError("directory is not readable") from exc
        key_idx = 1 if sort_by == "mtime" else 0
        dirs.sort(key=lambda x: x[key_idx])
        files.sort(key=lambda x: x[key_idx])
        items = [x[2] for x in dirs] + [x[2] for x in files]
        root_hdr = os.path.basename(os.path.normpath(root)) or os.path.splitdrive(root)[0] or "/"
        resp = {
            "status": "ready" if items else "empty",
            "header": (os.path.basename(target) or root_hdr) if parent_id else root_hdr,
            "items": items,
        }
        if not items:
            resp["emptyState"] = {
                "kind": "empty",
                "message": tr("当前目录没有匹配的媒体文件", "No matching media files in this folder"),
            }
        return resp

    def select_file(self, rel_id: str, title: str, locale: str) -> dict:
        abs_path = self._resolve_allowed_file(rel_id)
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "replace"])
        with self.lock:
            self.current_file = rel_id
            self.current_file_display = os.path.basename(abs_path)
            self.revision += 1
        rev, st = self.state_envelope(sync=False)
        name = title or os.path.basename(abs_path)
        return {
            "ok": True,
            "message": f"已切播：{name}" if is_zh(locale) else f"Playing: {name}",
            "refreshView": True,
            "revision": rev,
            "state": st,
        }

    def enqueue_file(self, rel_id: str, locale: str) -> dict:
        abs_path = self._resolve_allowed_file(rel_id)
        mpv_ipc_cmd(self.mpv_socket, ["loadfile", abs_path, "append-play"])
        rev, st = self.state_envelope()
        name = os.path.basename(abs_path)
        return {
            "ok": True,
            "message": f"已加入播放队列：{name}" if is_zh(locale) else f"Queued: {name}",
            "revision": rev,
            "state": st,
        }

    def toggle_loop(self, locale: str) -> dict:
        self.sync_live_mpv_state()
        with self.lock:
            next_loop = not self.cfg["loopFile"]
        res = self.tune_companion({"loopFile": next_loop})
        return {
            "ok": True,
            "message": "已切换单文件循环" if is_zh(locale) else "Toggled file loop",
            "revision": res["revision"],
            "state": res["state"],
        }

    def playlist_step(self, cmd_name: str, locale: str) -> dict:
        mpv_ipc_cmd(self.mpv_socket, [cmd_name, "weak"])
        rev, st = self.state_envelope()
        zh = is_zh(locale)
        msg = (
            ("已请求下一项" if zh else "Next playlist item")
            if cmd_name == "playlist-next"
            else ("已请求上一项" if zh else "Previous playlist item")
        )
        return {"ok": True, "message": msg, "revision": rev, "state": st}

    def _state_dict_locked(self) -> dict:
        cur_name = (
            os.path.basename(self.current_file) if self.current_file else (self.current_file_display or "-")
        )
        return {
            "rootLabel": root_display_label(self.cfg.get("rootDir", "")),
            "currentFile": cur_name,
            "loopFile": self.cfg["loopFile"],
            "speed": self.cfg["speed"],
            "sortBy": self.cfg["sortBy"],
        }

    def state_envelope(self, sync: bool = True) -> tuple[int, dict]:
        if sync:
            self.sync_live_mpv_state()
        with self.lock:
            return self.revision, self._state_dict_locked()

    def _apply_tune(self, seq: int, updates: dict) -> dict:
        ipc_ops = []
        with self.lock:
            if seq > 0 and seq <= self.last_seq:
                return {
                    "ok": True,
                    "stale": True,
                    "clientSeq": self.last_seq,
                    "revision": self.revision,
                    "state": self._state_dict_locked(),
                }
            if seq > self.last_seq:
                self.last_seq = seq
            self.cfg.update(updates)
            if "loopFile" in updates:
                ipc_ops.append(["set_property", "loop-file", "inf" if updates["loopFile"] else "no"])
            if "speed" in updates:
                ipc_ops.append(["set_property", "speed", updates["speed"]])
            self.revision += 1
        for op in ipc_ops:
            mpv_ipc_cmd(self.mpv_socket, op)
        rev, st = self.state_envelope(sync=False)
        return {"ok": True, "stale": False, "clientSeq": self.last_seq, "revision": rev, "state": st}

    def tune_companion(self, patch: dict) -> dict:
        disallowed = sorted(k for k in patch if k not in COMPANION_TUNE_ALLOWED_KEYS)
        if disallowed:
            raise ValueError(f"unsupported companion tune keys: {', '.join(disallowed)}")
        seq, updates = parse_tune_patch(patch, allow_admin=False)
        return self._apply_tune(seq, updates)

    def tune(self, patch: dict) -> dict:
        seq, updates = parse_tune_patch(patch, allow_admin=True)
        return self._apply_tune(seq, updates)

    def validate_and_render(self, req: dict, locale: str) -> tuple[int, dict]:
        vals = req.get("values") or {}
        with self.lock:
            cur_cfg = dict(self.cfg)
        root_dir, clean_exts, sort_by, speed_f, field_errors = validate_admin_values(
            vals, cur_cfg, is_zh(locale)
        )
        if field_errors:
            return 400, {
                "valid": False,
                "code": "validation_failed",
                "error": "; ".join(field_errors.values()),
                "fieldErrors": field_errors,
                "errors": list(field_errors.values()),
            }
        try:
            rendered = render_conf_preserving_comments(
                str(req.get("currentDiskText", "")),
                {
                    "root_dir": root_dir,
                    "media_exts": ",".join(clean_exts),
                    "show_hidden": "yes" if vals.get("showHidden") else "no",
                    "sort_by": sort_by,
                    "loop_file": "yes" if vals.get("loopFile") else "no",
                    "speed": f"{speed_f:.2f}",
                },
            )
        except ValueError as exc:
            return 400, {
                "valid": False,
                "code": "validation_failed",
                "error": str(exc),
                "fieldErrors": {},
                "errors": [str(exc)],
            }
        return 200, {"valid": True, "renderedText": rendered}


def _setup_shutdown(srv: ThreadingHTTPServer, admin_only: bool) -> None:
    shutdown_once = threading.Event()

    def trigger_shutdown():
        if not shutdown_once.is_set():
            shutdown_once.set()
            threading.Thread(target=srv.shutdown, daemon=True).start()

    for sig in (signal.SIGINT, signal.SIGTERM):
        with contextlib.suppress(ValueError, OSError):
            signal.signal(sig, lambda *_args: trigger_shutdown())
    if admin_only:

        def watch_stdin():
            if sys.stdin is not None:
                with contextlib.suppress(OSError, ValueError):
                    sys.stdin.read()
            trigger_shutdown()

        threading.Thread(target=watch_stdin, daemon=True).start()


def _write_ready_file(ready_file: str, port: int, started_at: int) -> None:
    tmp = f"{ready_file}.{secrets.token_hex(4)}.tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as fh:
        json.dump({"rpcNetwork": "tcp", "rpcAddr": f"127.0.0.1:{port}", "startedAt": started_at}, fh)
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


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--mpv-socket", default=os.environ.get("MPVHUB_MPV_SOCKET", ""))
    ap.add_argument("--config", default="")
    ap.add_argument("--root-dir", default="")
    ap.add_argument(
        "--admin-only",
        action="store_true",
        help="run offline admin-only settings RPC server without connecting to mpv",
    )
    args = ap.parse_args()

    admin_only = bool(
        args.admin_only or os.environ.get("MPVHUB_EXT_MODE", "").strip().lower() == "admin-only"
    )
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

    app = FileRemoteApp("" if admin_only else args.mpv_socket, cfg_path, args.root_dir, admin_only=admin_only)
    srv = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(app, instance_id, started_at, rpc_secret))
    _setup_shutdown(srv, admin_only)
    _write_ready_file(ready_file, srv.server_address[1], started_at)
    try:
        srv.serve_forever()
    finally:
        srv.server_close()


if __name__ == "__main__":
    main()
