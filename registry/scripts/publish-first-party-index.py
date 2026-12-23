#!/usr/bin/env python3
"""Inject real release artifact metadata (.meta.json from mpvhub-regtool pack) for all 12
first-party plugins into a compiled raw-index.json ready for `mpvhub-regtool build-index`.

Usage:
  python3 registry/scripts/publish-first-party-index.py \
    --registry-dir registry \
    --archives-dir dist/archives \
    --tag v1.0.0 \
    --download-base https://github.com/BeingNoAbility/mpvhub/releases/download/v1.0.0 \
    --out dist/raw-index.json
"""
import argparse
import glob
import json
import os
import subprocess
import sys


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--registry-dir", default="registry")
    ap.add_argument("--archives-dir", required=True)
    ap.add_argument("--tag", required=True)
    ap.add_argument("--download-base", required=True)
    ap.add_argument("--serial", type=int, default=1)
    ap.add_argument("--out", required=True)
    args = ap.parse_args()

    build_script = os.path.join(args.registry_dir, "scripts", "build-index.py")
    subprocess.run(
        [sys.executable, build_script, "--registry-dir", args.registry_dir,
         "--validate-schema", "--draft", "--out", args.out],
        check=True,
    )
    idx = json.load(open(args.out, encoding="utf-8"))
    idx["serial"] = args.serial
    by_id = {p["id"]: p for p in idx["packages"]}

    base = args.download_base.rstrip("/")
    # Map archive filename prefixes -> package IDs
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

    injected = {pid: [] for pid in prefix_map.values()}
    for meta_path in sorted(glob.glob(os.path.join(args.archives_dir, "*.meta.json"))):
        fname = os.path.basename(meta_path)
        matched_pid = None
        for pref, pid in prefix_map.items():
            if fname.startswith(pref):
                matched_pid = pid
                break
        if not matched_pid:
            continue
        meta = json.load(open(meta_path, encoding="utf-8"))
        art = dict(meta["artifact"])
        archive_name = os.path.basename(meta["archive"])
        art["url"] = f"{base}/{archive_name}"
        art["mirrorPath"] = archive_name
        art["sha256"] = meta["sha256"]
        art["size"] = meta["size"]
        injected[matched_pid].append(art)

    for pid, arts in injected.items():
        if pid not in by_id:
            raise SystemExit(f"ERROR: package {pid} not found in registry/")
        if not arts:
            raise SystemExit(f"ERROR: no packed .meta.json artifacts found for {pid} in {args.archives_dir}")
        by_id[pid]["artifacts"] = arts
        print(f"  injected {len(arts)} artifact(s) for {pid}")

    with open(args.out, "w", encoding="utf-8") as fh:
        json.dump(idx, fh, ensure_ascii=False, indent=2)
    print(f"OK: wrote release raw index -> {args.out}")


if __name__ == "__main__":
    main()
