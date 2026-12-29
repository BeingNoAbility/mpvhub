#!/usr/bin/env python3
"""Inject real release artifact metadata (.meta.json from mpvhub-regtool pack) for all 12
first-party plugins into a compiled raw-index.json ready for `mpvhub-regtool build-index`,
including machine-audited capabilities, scanFindings, and CI provenance.

Usage:
  python3 registry/scripts/publish-first-party-index.py \
    --registry-dir registry \
    --archives-dir dist/meta \
    --tag v1.0.0 \
    --commit <40-hex-sha> \
    --download-base https://github.com/BeingNoAbility/mpvhub/releases/download/v1.0.0 \
    --out dist/raw-index.json
"""

import argparse
import glob
import json
import os
import re
import subprocess
import sys

RE_COMMIT = re.compile(r"^[0-9a-f]{40}$")


def _collect_meta_artifacts(
    archives_dir: str, prefix_map: dict[str, str], base: str
) -> tuple[dict[str, list], dict[str, set], dict[str, list]]:
    injected: dict[str, list] = {pid: [] for pid in prefix_map.values()}
    caps_by_pid: dict[str, set] = {pid: set() for pid in prefix_map.values()}
    findings_by_pid: dict[str, list] = {pid: [] for pid in prefix_map.values()}
    seen_finding_keys: dict[str, set] = {pid: set() for pid in prefix_map.values()}

    for meta_path in sorted(glob.glob(os.path.join(archives_dir, "*.meta.json"))):
        fname = os.path.basename(meta_path)
        matched_pid = next((pid for pref, pid in prefix_map.items() if fname.startswith(pref)), None)
        if not matched_pid:
            continue
        with open(meta_path, encoding="utf-8") as fh:
            meta = json.load(fh)
        art = dict(meta["artifact"])
        archive_name = os.path.basename(meta["archive"])
        art["url"] = f"{base}/{archive_name}"
        art["mirrorPath"] = archive_name
        art["sha256"] = meta["sha256"]
        art["size"] = meta["size"]
        injected[matched_pid].append(art)

        rr = meta.get("riskReport") or {}
        for c in rr.get("capabilities") or []:
            caps_by_pid[matched_pid].add(c)
        for f in rr.get("findings") or []:
            fk = (f.get("file", ""), f.get("line", 0), f.get("rule", ""), f.get("capability", ""))
            if fk not in seen_finding_keys[matched_pid]:
                seen_finding_keys[matched_pid].add(fk)
                findings_by_pid[matched_pid].append(f)
    return injected, caps_by_pid, findings_by_pid


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--registry-dir", default="registry")
    ap.add_argument("--archives-dir", required=True)
    ap.add_argument("--tag", required=True)
    ap.add_argument(
        "--commit", default="", help="40-hex Git commit SHA for provenance (defaults to GITHUB_SHA)"
    )
    ap.add_argument("--source-repo", default="https://github.com/BeingNoAbility/mpvhub")
    ap.add_argument("--download-base", required=True)
    ap.add_argument("--serial", type=int, default=1)
    ap.add_argument("--out", required=True)
    args = ap.parse_args()

    build_script = os.path.join(args.registry_dir, "scripts", "build-index.py")
    subprocess.run(
        [
            sys.executable,
            build_script,
            "--registry-dir",
            args.registry_dir,
            "--validate-schema",
            "--draft",
            "--out",
            args.out,
        ],
        check=True,
    )
    with open(args.out, encoding="utf-8") as fh:
        idx = json.load(fh)
    idx["serial"] = args.serial
    by_id = {p["id"]: p for p in idx["packages"]}

    base = args.download_base.rstrip("/")
    commit_sha = (args.commit or os.environ.get("GITHUB_SHA") or "").strip().lower()
    built_by = "github-actions" if os.environ.get("GITHUB_ACTIONS") == "true" else "local"

    prefix_map = {
        f"uvu-anime-registry-{args.tag}-": "uvu/uvu-anime",
        f"mpvhub-bookmarks-registry-{args.tag}-": "mpvhub/bookmarks",
        f"mpvhub-sub-pause-registry-{args.tag}-": "mpvhub/sub-pause",
        f"mpvhub-chapter-skip-registry-{args.tag}-": "mpvhub/chapter-skip",
        f"mpvhub-sharpen-lite-registry-{args.tag}-": "mpvhub/sharpen-lite",
        f"mpvhub-file-remote-registry-{args.tag}-": "mpvhub/file-remote",
        f"mpvhub-hold-speed-registry-{args.tag}-": "mpvhub/hold-speed",
        f"mpvhub-smart-pause-registry-{args.tag}-": "mpvhub/smart-pause",
        f"mpvhub-stream-reload-registry-{args.tag}-": "mpvhub/stream-reload",
        f"mpvhub-auto-crop-registry-{args.tag}-": "mpvhub/auto-crop",
        f"mpvhub-night-audio-registry-{args.tag}-": "mpvhub/night-audio",
        f"mpvhub-sleep-timer-registry-{args.tag}-": "mpvhub/sleep-timer",
    }

    injected, caps_by_pid, findings_by_pid = _collect_meta_artifacts(args.archives_dir, prefix_map, base)

    for pid, arts in injected.items():
        if pid not in by_id:
            raise SystemExit(f"ERROR: package {pid} not found in registry/")
        if not arts:
            raise SystemExit(f"ERROR: no packed .meta.json artifacts found for {pid} in {args.archives_dir}")
        by_id[pid]["artifacts"] = arts
        caps = sorted(caps_by_pid[pid])
        if caps:
            by_id[pid]["capabilities"] = caps
        if findings_by_pid[pid]:
            by_id[pid]["scanFindings"] = findings_by_pid[pid]
        if RE_COMMIT.match(commit_sha):
            by_id[pid]["provenance"] = {
                "sourceRepo": args.source_repo.rstrip("/"),
                "sourceCommit": commit_sha,
                "sourceTag": args.tag,
                "builtBy": built_by,
            }
        print(f"  injected {len(arts)} artifact(s) for {pid} (capabilities={caps})")

    with open(args.out, "w", encoding="utf-8") as fh:
        json.dump(idx, fh, ensure_ascii=False, indent=2)
    print(f"OK: wrote release raw index -> {args.out}")


if __name__ == "__main__":
    main()
