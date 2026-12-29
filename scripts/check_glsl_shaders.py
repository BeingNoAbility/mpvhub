#!/usr/bin/env python3
"""Lint mpv GLSL user shaders under plugins/**/*.glsl.

Enforces:
1. Required mpv user-shader metadata directives: //!HOOK, //!BIND, and //!DESC.
2. Forbids SDR-clipping `clamp(..., 0.0, 1.0)` on MAIN/OUTPUT passes unless
   explicitly annotated with `// hdr-sdr-intentional`.
"""

import re
import sys
from pathlib import Path

RE_HOOK = re.compile(r"^//!HOOK\s+(\S+)")
RE_BIND = re.compile(r"^//!BIND\s+(\S+)")
RE_DESC = re.compile(r"^//!DESC\s+\S")
RE_HDR_CLAMP = re.compile(
    r"\bclamp\s*\([^;\n]*,\s*"
    r"(?:vec[234]\s*\(\s*)?0(?:\.0*)?\s*\)?\s*,\s*"
    r"(?:vec[234]\s*\(\s*)?1(?:\.0*)?\s*\)?\s*\)"
)
HDR_SENSITIVE_HOOKS = frozenset({"MAIN", "OUTPUT"})
HDR_ALLOW_MARKER = "// hdr-sdr-intentional"


def check_shader(path: Path, root: Path) -> list[str]:
    rel = path.relative_to(root).as_posix()
    lines = path.read_text(encoding="utf-8", errors="replace").splitlines()
    errors: list[str] = []

    has_hook = False
    has_bind = False
    has_desc = False
    pass_hooks: set[str] = set()
    in_code = False

    for lineno, line in enumerate(lines, 1):
        stripped = line.strip()
        if m := RE_HOOK.match(stripped):
            has_hook = True
            if in_code:
                pass_hooks = set()
                in_code = False
            pass_hooks.add(m.group(1).upper())
            continue
        if RE_BIND.match(stripped):
            has_bind = True
            continue
        if RE_DESC.match(stripped):
            has_desc = True
            continue
        if not stripped or stripped.startswith("//"):
            continue

        in_code = True
        code_part = line.split("//", 1)[0]
        if (pass_hooks & HDR_SENSITIVE_HOOKS) and RE_HDR_CLAMP.search(code_part):
            prev_line = lines[lineno - 2] if lineno >= 2 else ""
            if HDR_ALLOW_MARKER not in line and HDR_ALLOW_MARKER not in prev_line:
                errors.append(
                    f"{rel}:{lineno}: clamp(..., 0.0, 1.0) on {sorted(pass_hooks & HDR_SENSITIVE_HOOKS)} "
                    f"hook clips HDR highlights (remove or annotate with `{HDR_ALLOW_MARKER}`)"
                )

    for ok, directive in ((has_hook, "//!HOOK"), (has_bind, "//!BIND"), (has_desc, "//!DESC")):
        if not ok:
            errors.append(f"{rel}: missing required mpv shader directive `{directive}`")
    return errors


def main() -> int:
    root = Path(__file__).resolve().parent.parent
    shaders = sorted(root.glob("plugins/**/*.glsl"))
    if not shaders:
        print("ERROR: no GLSL shaders found under plugins/**/*.glsl", file=sys.stderr)
        return 1

    all_errors: list[str] = []
    for shader in shaders:
        all_errors.extend(check_shader(shader, root))

    if all_errors:
        for err in all_errors:
            print(f"::error::{err}", file=sys.stderr)
        print(f"GLSL shader check FAILED: {len(all_errors)} violation(s) across {len(shaders)} shader(s).")
        return 1

    print(f"OK: {len(shaders)} GLSL shader(s) passed mpv header & HDR-preservation checks.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
