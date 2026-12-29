"""Filesystem, config serialization, and hidden-entry helpers for mpvhub/file-remote."""

import math
import ntpath
import os
import posixpath
import re
import stat

DEFAULT_EXTS = ["mkv", "mp4", "webm", "avi", "mov", "flac", "mp3", "m4a", "opus"]
RE_MEDIA_EXT = re.compile(r"^[a-z0-9]+$")
_WIN_HIDDEN_SYSTEM_MASK = getattr(stat, "FILE_ATTRIBUTE_HIDDEN", 0x2) | getattr(
    stat, "FILE_ATTRIBUTE_SYSTEM", 0x4
)


def is_zh(locale: str) -> bool:
    return (locale or "").strip().lower().startswith("zh")


def _has_ctrl_newline_or_nul(s: str) -> bool:
    return "\r" in s or "\n" in s or "\x00" in s


def parse_conf_kv(text: str) -> dict:
    out = {}
    for line in text.replace("\r\n", "\n").split("\n"):
        s = line.strip()
        if not s or s.startswith("#") or "=" not in s:
            continue
        k, v = s.split("=", 1)
        out[k.strip()] = v.strip()
    return out


def _validate_media_exts(raw_exts) -> list[str]:
    if not isinstance(raw_exts, list):
        raise ValueError("mediaExts must be a list")
    cleaned = []
    seen = set()
    for item in raw_exts:
        if not isinstance(item, str):
            raise ValueError("mediaExts entries must be strings")
        if _has_ctrl_newline_or_nul(item):
            raise ValueError("mediaExts entries must not contain CR, LF, or NUL")
        s = item.strip(" \t").lower()
        if s.startswith("."):
            s = s[1:]
        if not s:
            continue
        if not RE_MEDIA_EXT.match(s):
            raise ValueError(f"invalid media extension: {s!r}")
        if s not in seen:
            seen.add(s)
            cleaned.append(s)
    if not cleaned:
        raise ValueError("mediaExts must contain at least one valid extension")
    return cleaned


def parse_conf_media_exts(raw_csv: str) -> list[str]:
    exts = []
    seen = set()
    for raw_e in raw_csv.split(","):
        e = raw_e.strip(" \t").lower()
        if e.startswith("."):
            e = e[1:]
        if e and RE_MEDIA_EXT.match(e) and e not in seen:
            seen.add(e)
            exts.append(e)
    return exts


def _is_win_hidden_or_system_stat(st) -> bool:
    if os.name != "nt":
        return False
    return bool(getattr(st, "st_file_attributes", 0) & _WIN_HIDDEN_SYSTEM_MASK)


def _has_win_hidden_ancestor(root: str, abs_path: str) -> bool:
    """Return True if any path segment strictly below root carries Windows HIDDEN or SYSTEM attributes.

    Never inspect ``root`` itself because Windows drive roots (e.g. ``C:\\``)
    carry ``FILE_ATTRIBUTE_HIDDEN | FILE_ATTRIBUTE_SYSTEM`` (0x16).
    """
    if os.name != "nt":
        return False
    try:
        rel = os.path.relpath(abs_path, root)
    except ValueError:
        return True
    if not rel or rel == ".":
        return False
    cur = root
    for seg in re.split(r"[/\\]", rel):
        if not seg or seg == ".":
            continue
        if seg == "..":
            return True
        cur = os.path.join(cur, seg)
        try:
            st = os.lstat(cur)
        except PermissionError:
            return True
        except OSError:
            return False
        if _is_win_hidden_or_system_stat(st):
            return True
    return False


def _has_hidden_segment(rel_path: str) -> bool:
    if not rel_path:
        return False
    return any(seg and seg != "." and seg.startswith(".") for seg in re.split(r"[/\\]", rel_path))


def is_hidden_path(root: str, rel_path: str, resolved_path: str) -> bool:
    rel_resolved = os.path.relpath(resolved_path, root)
    raw_target = os.path.normpath(os.path.join(root, rel_path)) if rel_path else root
    return (
        _has_hidden_segment(rel_path)
        or _has_hidden_segment(rel_resolved)
        or _has_win_hidden_ancestor(root, resolved_path)
        or _has_win_hidden_ancestor(root, raw_target)
    )


def render_conf_preserving_comments(orig_text: str, updates: dict) -> str:
    """Line-preserving .conf serializer for non-JSON ext-v1 renderedText saves."""
    safe_updates = {}
    for k, v in updates.items():
        ks = str(k)
        vs = str(v)
        if not ks or "=" in ks or _has_ctrl_newline_or_nul(ks):
            raise ValueError("invalid config key")
        if _has_ctrl_newline_or_nul(vs):
            raise ValueError(f"invalid control character in config value for {ks}")
        safe_updates[ks] = vs

    if orig_text.strip():
        lines = orig_text.replace("\r\n", "\n").split("\n")
    else:
        lines = [
            "# mpvhub/file-remote configuration",
            "# Managed via mpvhub Studio (comments and unknown keys are preserved on save)",
        ]
    seen = set()
    out = []
    for line in lines:
        s = line.strip()
        if s and not s.startswith("#") and "=" in s:
            k = s.split("=", 1)[0].strip()
            if k in safe_updates:
                out.append(f"{k}={safe_updates[k]}")
                seen.add(k)
                continue
        out.append(line)
    for k, v in safe_updates.items():
        if k not in seen:
            out.append(f"{k}={v}")
    return "\n".join(out).rstrip("\n") + "\n"


def _validate_rel_parent(rel_parent) -> str:
    if rel_parent is None:
        return ""
    if not isinstance(rel_parent, str):
        raise ValueError("invalid path")
    if not rel_parent:
        return ""
    if (
        _has_ctrl_newline_or_nul(rel_parent)
        or rel_parent.startswith(("/", "\\"))
        or os.path.isabs(rel_parent)
        or ntpath.isabs(rel_parent)
        or posixpath.isabs(rel_parent)
        or os.path.splitdrive(rel_parent)[0]
        or ntpath.splitdrive(rel_parent)[0]
        or ".." in re.split(r"[/\\]", rel_parent)
    ):
        raise ValueError("path escapes configured root_dir")
    return rel_parent


def safe_resolve_under_root(raw_root: str, rel_parent) -> tuple[str, str]:
    clean_rel = _validate_rel_parent(rel_parent)
    stripped_root = str(raw_root or "").strip()
    if not stripped_root:
        raise ValueError("root directory is not configured")
    if _has_ctrl_newline_or_nul(stripped_root):
        raise ValueError("root directory is not available")
    root = os.path.realpath(os.path.expanduser(stripped_root))
    if not os.path.isdir(root):
        raise ValueError("root directory is not available")
    target = os.path.realpath(os.path.join(root, clean_rel)) if clean_rel else root
    try:
        common = os.path.commonpath([os.path.normcase(root), os.path.normcase(target)])
    except ValueError as exc:
        raise ValueError("path escapes configured root_dir") from exc
    if common != os.path.normcase(root):
        raise ValueError("path escapes configured root_dir")
    return root, target


def default_media_root() -> str:
    """Prefer dedicated OS video library (~/Videos or ~/Movies) instead of exposing all of ~."""
    home = os.path.expanduser("~")
    for name in ("Videos", "Movies"):
        cand = os.path.join(home, name)
        if os.path.isdir(cand):
            return cand
    return ""


def root_display_label(raw_root: str) -> str:
    raw = str(raw_root or "").strip()
    if not raw:
        return "-"
    return os.path.basename(os.path.normpath(raw)) or os.path.splitdrive(raw)[0] or raw


def scan_dir_entries(
    root: str,
    target: str,
    exts: set[str],
    show_hidden: bool,
    query: str,
    cur_file: str,
    zh: bool,
) -> tuple[list, list]:
    q = query.strip().lower()
    dirs, files = [], []
    with os.scandir(target) as entries:
        for entry in entries:
            if not show_hidden and entry.name.startswith("."):
                continue
            if q and q not in entry.name.lower():
                continue
            try:
                st = entry.stat(follow_symlinks=False)
                if not show_hidden and _is_win_hidden_or_system_stat(st):
                    continue
                is_dir = entry.is_dir(follow_symlinks=False)
                is_file = entry.is_file(follow_symlinks=False)
            except OSError:
                continue
            rel = os.path.relpath(entry.path, root).replace("\\", "/")
            if is_dir:
                dirs.append(
                    (
                        entry.name.lower(),
                        -st.st_mtime,
                        {"id": rel, "title": entry.name, "badge": "DIR", "expandable": True},
                    )
                )
            elif is_file:
                ext = os.path.splitext(entry.name)[1].lower().lstrip(".")
                if not exts or not ext or ext not in exts:
                    continue
                size_mb = st.st_size / (1024 * 1024)
                subtitle = f"{size_mb:.1f} MiB" if size_mb >= 0.1 else f"{st.st_size} B"
                active = bool(cur_file) and os.path.normcase(rel) == os.path.normcase(cur_file)
                files.append(
                    (
                        entry.name.lower(),
                        -st.st_mtime,
                        {
                            "id": rel,
                            "title": entry.name,
                            "subtitle": subtitle,
                            "badge": ext.upper() if ext else "FILE",
                            "expandable": False,
                            "active": active,
                            "actions": [{"actionId": "enqueue_file", "label": "+队列" if zh else "+Queue"}],
                        },
                    )
                )
    return dirs, files


def validate_admin_values(vals: dict, cur_cfg: dict, zh: bool):
    field_errors = {}
    raw_root_val = vals.get("rootDir", cur_cfg["rootDir"])
    if not isinstance(raw_root_val, str) or _has_ctrl_newline_or_nul(raw_root_val):
        root_dir = ""
        field_errors["rootDir"] = (
            "根目录不能包含换行或空字符"
            if zh
            else "Root directory must not contain CR, LF, or NUL characters"
        )
    else:
        root_dir = os.path.expanduser(raw_root_val.strip())
        if not root_dir or not os.path.isdir(root_dir) or not os.access(root_dir, os.R_OK):
            field_errors["rootDir"] = (
                "根目录不存在或不可访问" if zh else "Root directory does not exist or is unreadable"
            )

    clean_exts_list = []
    try:
        clean_exts_list = _validate_media_exts(vals.get("mediaExts", cur_cfg["mediaExts"]))
    except ValueError:
        field_errors["mediaExts"] = (
            "媒体扩展名仅支持字母和数字且至少保留一项（如 mkv, mp4）"
            if zh
            else "Media extensions must be non-empty alphanumeric values (e.g. mkv, mp4)"
        )

    sort_by = str(vals.get("sortBy", cur_cfg["sortBy"]))
    if sort_by not in ("name", "mtime"):
        field_errors["sortBy"] = "排序方式仅支持 name 或 mtime" if zh else "sortBy must be name or mtime"

    speed = vals.get("speed", cur_cfg["speed"])
    speed_f = 1.0
    try:
        if isinstance(speed, bool):
            raise ValueError("bool speed")
        speed_f = float(speed)
        if not math.isfinite(speed_f) or not (0.25 <= speed_f <= 4.0):
            field_errors["speed"] = (
                "默认倍速必须在 0.25 到 4.0 之间" if zh else "speed must be between 0.25 and 4.0"
            )
    except (TypeError, ValueError):
        field_errors["speed"] = "默认倍速必须为数字" if zh else "speed must be a number"

    return root_dir, clean_exts_list, sort_by, speed_f, field_errors


def apply_conf_kv(cfg: dict, kv: dict) -> None:
    if kv.get("root_dir") and not _has_ctrl_newline_or_nul(kv["root_dir"]):
        cfg["rootDir"] = os.path.expanduser(kv["root_dir"])
    if kv.get("media_exts"):
        exts = parse_conf_media_exts(kv["media_exts"])
        if exts:
            cfg["mediaExts"] = exts
    if "show_hidden" in kv:
        cfg["showHidden"] = kv["show_hidden"].lower() in ("yes", "true", "1")
    if kv.get("sort_by") in ("name", "mtime"):
        cfg["sortBy"] = kv["sort_by"]
    if "loop_file" in kv:
        cfg["loopFile"] = kv["loop_file"].lower() in ("yes", "true", "1")
    if kv.get("speed"):
        try:
            sp = float(kv["speed"])
            if math.isfinite(sp):
                cfg["speed"] = max(0.25, min(4.0, sp))
        except ValueError:
            pass


def parse_client_seq(patch: dict) -> int:
    raw_seq = patch.get("clientSeq")
    if raw_seq is None:
        return 0
    if isinstance(raw_seq, bool):
        raise ValueError("clientSeq must be an integer")
    try:
        seq = int(raw_seq)
    except (TypeError, ValueError) as exc:
        raise ValueError("clientSeq must be an integer") from exc
    if seq < 0:
        raise ValueError("clientSeq must be non-negative")
    return seq


def parse_speed_value(raw_speed) -> float:
    if isinstance(raw_speed, bool):
        raise ValueError("speed must be a valid number")
    try:
        v = float(raw_speed)
    except (TypeError, ValueError) as exc:
        raise ValueError("speed must be a valid number") from exc
    if not math.isfinite(v):
        raise ValueError("speed must be a finite number")
    return max(0.25, min(4.0, v))


def parse_tune_patch(patch: dict, allow_admin: bool) -> tuple[int, dict]:
    seq = parse_client_seq(patch)
    updates = {}
    if allow_admin and "rootDir" in patch:
        if not isinstance(patch["rootDir"], str):
            raise ValueError("rootDir must be a string")
        if _has_ctrl_newline_or_nul(patch["rootDir"]):
            raise ValueError("rootDir must not contain CR, LF, or NUL")
        updates["rootDir"] = os.path.expanduser(patch["rootDir"].strip())
    if allow_admin and "mediaExts" in patch:
        updates["mediaExts"] = _validate_media_exts(patch["mediaExts"])
    if allow_admin and "showHidden" in patch:
        updates["showHidden"] = bool(patch["showHidden"])
    if "sortBy" in patch:
        if patch["sortBy"] not in ("name", "mtime"):
            raise ValueError("sortBy must be name or mtime")
        updates["sortBy"] = patch["sortBy"]
    if "loopFile" in patch:
        updates["loopFile"] = bool(patch["loopFile"])
    if "speed" in patch and patch["speed"] is not None:
        updates["speed"] = parse_speed_value(patch["speed"])
    return seq, updates
