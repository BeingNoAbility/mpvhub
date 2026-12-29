#!/usr/bin/env python3
"""Enforce Go module and package statement coverage thresholds using `-coverpkg`.

Runs `go test -count=1 -tags embed_webui -coverpkg=github.com/BeingNoAbility/mpvhub/...`
into a temporary coverprofile, merges overlapping statement blocks across test binaries
identically to `go tool cover`, prints a summary table, and enforces coverage floors.
"""

from __future__ import annotations

import argparse
import subprocess
import sys
import tempfile
from pathlib import Path

MODULE_PREFIX = "github.com/BeingNoAbility/mpvhub/"
OVERALL_MIN_PCT = 65.0

SECURITY_CRITICAL_PACKAGES: dict[str, float] = {
    "pkg/websec": 70.0,
    "pkg/registry": 70.0,
    "pkg/mpvconf": 70.0,
    "pkg/inputconf": 70.0,
    "pkg/settings": 70.0,
    "pkg/ssehub": 70.0,
    "pkg/mpvguard": 70.0,
    "pkg/mpvipc": 70.0,
}

EXTRA_REQUIRED_PACKAGES: dict[str, float] = {
    "cmd/mpvhub-regtool": 65.0,
    "plugins/uvu-anime/internal/rpc": 65.0,
}


def parse_coverprofile(profile_path: Path) -> tuple[dict[str, tuple[int, int]], int, int]:
    """Parse a Go coverprofile and deduplicate blocks across `-coverpkg` test runs.

    Returns (per_pkg_counts, overall_covered, overall_total) where per_pkg_counts maps
    repo-relative package paths to (covered_stmts, total_stmts).
    """
    block_stmts: dict[tuple[str, str], int] = {}
    block_hits: dict[tuple[str, str], int] = {}

    with profile_path.open("r", encoding="utf-8") as fh:
        for raw_line in fh:
            line = raw_line.strip()
            if not line or line.startswith("mode:"):
                continue
            parts = line.split()
            if len(parts) != 3:
                continue
            loc, stmts_s, count_s = parts
            colon = loc.rfind(":")
            if colon <= 0:
                continue
            file_path, span = loc[:colon], loc[colon + 1 :]
            if not file_path.startswith(MODULE_PREFIX):
                continue
            key = (file_path, span)
            stmts = int(stmts_s)
            count = int(count_s)
            if key not in block_stmts or stmts > block_stmts[key]:
                block_stmts[key] = stmts
            block_hits[key] = block_hits.get(key, 0) + count

    per_pkg: dict[str, list[int]] = {}
    overall_cov = 0
    overall_tot = 0
    for (file_path, span), stmts in block_stmts.items():
        rel_file = file_path[len(MODULE_PREFIX) :]
        pkg = rel_file.rsplit("/", 1)[0] if "/" in rel_file else "."
        cov = stmts if block_hits[(file_path, span)] > 0 else 0
        overall_cov += cov
        overall_tot += stmts
        bucket = per_pkg.setdefault(pkg, [0, 0])
        bucket[0] += cov
        bucket[1] += stmts

    return ({pkg: (vals[0], vals[1]) for pkg, vals in per_pkg.items()}, overall_cov, overall_tot)


def pct(covered: int, total: int) -> float:
    return (100.0 * covered / total) if total > 0 else 0.0


def build_thresholds(rpc_min: float) -> dict[str, float]:
    thresholds = dict(SECURITY_CRITICAL_PACKAGES)
    thresholds.update(EXTRA_REQUIRED_PACKAGES)
    thresholds["plugins/uvu-anime/internal/rpc"] = rpc_min
    return thresholds


def print_summary(
    per_pkg: dict[str, tuple[int, int]],
    overall_cov: int,
    overall_tot: int,
    thresholds: dict[str, float],
) -> list[str]:
    failures: list[str] = []
    all_pkgs = sorted(set(per_pkg) | set(thresholds))
    print(f"{'Package':<48} {'Covered':>9} {'Total':>8} {'Pct':>8} {'Floor':>8}  Status")
    print("-" * 92)
    for pkg in all_pkgs:
        cov, tot = per_pkg.get(pkg, (0, 0))
        p = pct(cov, tot)
        floor = thresholds.get(pkg)
        if floor is None:
            floor_s = "-"
            status = "info"
        elif tot == 0 or p < floor:
            floor_s = f">={floor:.1f}%"
            status = "FAIL"
            failures.append(f"{pkg}: {p:.2f}% ({cov}/{tot}) < required {floor:.1f}%")
        else:
            floor_s = f">={floor:.1f}%"
            status = "PASS"
        print(f"{pkg:<48} {cov:>9d} {tot:>8d} {p:>7.2f}% {floor_s:>8}  {status}")

    overall_pct = pct(overall_cov, overall_tot)
    overall_ok = overall_tot > 0 and overall_pct >= OVERALL_MIN_PCT
    print("-" * 92)
    print(
        f"{'OVERALL MODULE':<48} {overall_cov:>9d} {overall_tot:>8d} "
        f"{overall_pct:>7.2f}% {f'>={OVERALL_MIN_PCT:.1f}%':>8}  "
        f"{'PASS' if overall_ok else 'FAIL'}"
    )
    if not overall_ok:
        failures.append(
            f"OVERALL MODULE: {overall_pct:.2f}% ({overall_cov}/{overall_tot}) "
            f"< required {OVERALL_MIN_PCT:.1f}%"
        )
    return failures


def run_go_test_with_coverage(root: Path, profile_path: Path) -> int:
    cmd = [
        "go",
        "test",
        "-count=1",
        "-tags",
        "embed_webui",
        f"-coverpkg={MODULE_PREFIX}...",
        f"-coverprofile={profile_path}",
        "./...",
    ]
    proc = subprocess.run(cmd, cwd=root, check=False)
    return proc.returncode


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Check Go statement coverage floors with -coverpkg.")
    parser.add_argument(
        "--profile",
        type=Path,
        default=None,
        help="Optional pre-generated Go coverprofile path (skips running go test).",
    )
    parser.add_argument(
        "--require-rpc-min",
        type=float,
        default=EXTRA_REQUIRED_PACKAGES["plugins/uvu-anime/internal/rpc"],
        help="Minimum statement coverage percentage for plugins/uvu-anime/internal/rpc (default: 65.0).",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    root = Path(__file__).resolve().parent.parent
    thresholds = build_thresholds(args.require_rpc_min)

    if args.profile is not None:
        if not args.profile.is_file():
            print(f"::error::coverprofile not found: {args.profile}", file=sys.stderr)
            return 1
        per_pkg, overall_cov, overall_tot = parse_coverprofile(args.profile)
    else:
        with tempfile.TemporaryDirectory(prefix="mpvhub-cover-") as tmp_dir:
            profile_path = Path(tmp_dir) / "coverage.out"
            rc = run_go_test_with_coverage(root, profile_path)
            if rc != 0:
                print(f"::error::go test failed with exit code {rc}", file=sys.stderr)
                return rc
            if not profile_path.is_file():
                print("::error::go test did not produce a coverprofile", file=sys.stderr)
                return 1
            per_pkg, overall_cov, overall_tot = parse_coverprofile(profile_path)

    failures = print_summary(per_pkg, overall_cov, overall_tot, thresholds)
    if failures:
        for msg in failures:
            print(f"::error::Go coverage threshold failed: {msg}", file=sys.stderr)
        return 1
    print("OK: all Go coverage thresholds passed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
