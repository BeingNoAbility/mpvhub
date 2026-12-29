#!/usr/bin/env python3
"""Zero-ratchet physical LOC policy enforcer (shared identically by mpvhub & mpvhub-registry).

Rules:
- Counts physical lines via `len(content.splitlines())` after canonical formatters run.
- Zero-ratchet: fails immediately if `.loc-policy.json` contains any `"ratchet"` key.
- Fails non-zero on ANY unclassified repository file or ANY file exceeding its category hard cap.
- Emits GitHub Actions `::warning::` annotations for files between soft and hard caps.
"""

import json
import os
import posixpath
import re
import subprocess
import sys
from pathlib import Path

SKIP_WALK_DIRS = frozenset({".git", ".ruff_cache", "__pycache__", "node_modules", "dist", ".venv"})


def glob_to_regex(pattern: str) -> re.Pattern[str]:
    """Compile a POSIX glob pattern with true `**` (zero-or-more dirs) globstar semantics."""
    pat = pattern.replace("\\", "/")
    out = ["^"]
    i = 0
    n = len(pat)
    while i < n:
        if pat.startswith("**/", i):
            out.append("(?:.*/)?")
            i += 3
        elif pat.startswith("/**", i):
            out.append("(?:/.*)?")
            i += 3
        elif pat.startswith("**", i):
            out.append(".*")
            i += 2
        elif pat[i] == "*":
            out.append("[^/]*")
            i += 1
        elif pat[i] == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(pat[i]))
            i += 1
    out.append("$")
    return re.compile("".join(out))


def compile_matcher(pattern: str) -> tuple[bool, re.Pattern[str]]:
    """Patterns without `/` match the file basename; patterns with `/` match the full POSIX path."""
    norm = pattern.replace("\\", "/")
    return ("/" not in norm, glob_to_regex(norm))


def matches_any(rel_posix: str, matchers: list[tuple[bool, re.Pattern[str]]]) -> bool:
    base = posixpath.basename(rel_posix)
    return any(rx.match(base if is_base else rel_posix) is not None for is_base, rx in matchers)


def list_repo_files(root: Path) -> list[str]:
    """Return sorted repo-relative POSIX paths for all tracked + untracked non-ignored files."""
    try:
        proc = subprocess.run(
            ["git", "-C", str(root), "ls-files", "--cached", "--others", "--exclude-standard", "-z"],
            capture_output=True,
            check=True,
        )
        seen: set[str] = set()
        files: list[str] = []
        for raw in proc.stdout.split(b"\x00"):
            if not raw:
                continue
            rel = raw.decode("utf-8", errors="surrogateescape").replace("\\", "/")
            if rel not in seen and (root / rel).is_file():
                seen.add(rel)
                files.append(rel)
        return sorted(files)
    except (OSError, subprocess.SubprocessError):
        out: list[str] = []
        for dirpath, dirnames, filenames in os.walk(root):
            dirnames[:] = sorted(d for d in dirnames if d not in SKIP_WALK_DIRS)
            for fn in sorted(filenames):
                full = Path(dirpath) / fn
                out.append(full.relative_to(root).as_posix())
        return sorted(out)


def load_policy(root: Path) -> tuple[re.Pattern[str] | None, list, list]:
    policy_path = root / ".loc-policy.json"
    if not policy_path.is_file():
        raise SystemExit(f"ERROR: missing LOC policy file: {policy_path}")
    with open(policy_path, encoding="utf-8") as fh:
        policy = json.load(fh)
    if "ratchet" in policy:
        raise SystemExit("ERROR: 'ratchet' allowlist is forbidden by Zero-Ratchet LOC policy")
    gen_raw = policy.get("generatedMarker")
    gen_rx = re.compile(gen_raw) if gen_raw else None
    exempt_matchers = [compile_matcher(p) for p in policy.get("exemptions", [])]
    categories = [
        (
            cat["name"],
            [compile_matcher(p) for p in cat["patterns"]],
            int(cat["soft"]),
            int(cat["hard"]),
        )
        for cat in policy.get("categories", [])
    ]
    return gen_rx, exempt_matchers, categories


def classify(rel: str, categories: list) -> tuple[str, int, int] | None:
    for name, matchers, soft, hard in categories:
        if matches_any(rel, matchers):
            return name, soft, hard
    return None


def main() -> int:
    root = Path(__file__).resolve().parent.parent
    gen_rx, exempt_matchers, categories = load_policy(root)
    files = list_repo_files(root)

    checked = 0
    exempt = 0
    warnings: list[str] = []
    hard_violations: list[str] = []
    unclassified: list[str] = []

    for rel in files:
        if matches_any(rel, exempt_matchers):
            exempt += 1
            continue
        text = (root / rel).read_text(encoding="utf-8", errors="replace")
        lines = text.splitlines()
        if gen_rx is not None and any(gen_rx.search(ln) for ln in lines[:5]):
            exempt += 1
            continue

        cat_info = classify(rel, categories)
        if cat_info is None:
            unclassified.append(rel)
            continue

        checked += 1
        cat_name, soft, hard = cat_info
        loc = len(lines)
        if loc > hard:
            hard_violations.append(
                f"::error file={rel},line={loc}::{rel} has {loc} LOC > hard cap {hard} ({cat_name})"
            )
        elif loc > soft:
            warnings.append(
                f"::warning file={rel},line={loc}::{rel} has {loc} LOC (soft={soft}, hard={hard}, {cat_name})"
            )

    for msg in warnings:
        print(msg)
    for rel in unclassified:
        print(
            f"::error file={rel}::{rel} is unclassified by .loc-policy.json "
            "(add a category pattern or explicit exemption)",
            file=sys.stderr,
        )
    for msg in hard_violations:
        print(msg, file=sys.stderr)

    print(
        f"LOC check summary ({root.name}): checked={checked} exempt={exempt} "
        f"soft_warnings={len(warnings)} hard_violations={len(hard_violations)} "
        f"unclassified={len(unclassified)}"
    )
    return 1 if (hard_violations or unclassified) else 0


if __name__ == "__main__":
    raise SystemExit(main())
