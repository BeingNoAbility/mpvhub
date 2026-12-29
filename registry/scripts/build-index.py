#!/usr/bin/env python3
"""
Thin YAML -> canonical RegistryIndex JSON + JSON Schema & semantic validator.
All deterministic .tar.gz packing, static capability scanning, and Ed25519 signing
live strictly inside the zero-dep Go binary `cmd/mpvhub-regtool` (single source of truth).
"""

import argparse
import glob
import json
import os
import re
import sys

try:
    import yaml
except ImportError:
    print("ERROR: PyYAML is required (install python3-yaml)", file=sys.stderr)
    sys.exit(2)

TARGET_OSES = ("linux", "darwin", "windows")
BANNED_SOURCE_KEYS = ("namespace", "slug", "riskBadges", "capabilities", "scanFindings")
RE_FORBIDDEN_SNAPSHOT = re.compile(r"^0\.0\.0\+")
RE_VALID_PRESET_ID = re.compile(r"^[a-z0-9][a-z0-9-]{0,31}$")

MPV_CMD_PREFIXES = {
    "no-osd",
    "osd-bar",
    "osd-msg",
    "osd-msg-bar",
    "osd-auto",
    "raw",
    "expand-properties",
    "repeatable",
    "async",
    "sync",
    "scalable",
    "nonscalable",
}
SECRET_KEY_HINTS = (
    "secret",
    "token",
    "password",
    "passwd",
    "apikey",
    "api_key",
    "cookie",
    "auth_key",
    "private_key",
)


def has_ctrl(s: str) -> bool:
    return any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in s)


def norm_key(k: str) -> str:
    raw = (k or "").strip()
    if not raw:
        return ""
    if raw == "+":
        return "+"
    if raw.endswith("++"):
        prefix = raw[:-2]
        mod_parts = [seg.strip() for seg in prefix.split("+") if seg.strip()] if prefix else []
        last = "+"
    else:
        parts = [seg.strip() for seg in raw.split("+")]
        last = parts[-1] if parts else ""
        if not last:
            return raw.lower()
        mod_parts = [seg for seg in parts[:-1] if seg]
    mod_set = {m.lower() for m in mod_parts if m}
    if len(last) == 1 and "A" <= last <= "Z":
        mod_set.add("shift")
        last = last.lower()
    else:
        last = last.lower()
    if not mod_set:
        return last
    return "+".join([*sorted(mod_set), last])


def norm_command(cmd: str) -> str:
    return " ".join((cmd or "").strip().split())


def validate_hold_binding(pkg_id: str, b: dict) -> None:
    if b.get("disabled") or b.get("mode") != "hold":
        return
    cmd = (b.get("command") or "").strip()
    key_disp = b.get("key") or ""
    if ";" in cmd:
        raise ValueError(f"{pkg_id}: hold inputBinding {key_disp!r} cannot chain multiple commands")
    tokens = cmd.split()
    i = 0
    while i < len(tokens) and tokens[i].lower() in MPV_CMD_PREFIXES:
        i += 1
    if i + 1 >= len(tokens) or tokens[i].lower() != "script-binding" or "/" not in tokens[i + 1]:
        raise ValueError(
            f"{pkg_id}: hold inputBinding {key_disp!r} must use 'script-binding <script>/<name>', got {cmd!r}"
        )


def validate_when_bounds(scope: str, when: dict | None) -> tuple[int, int]:
    """Validate 1D height guard (minHeight <= maxHeight, positive ints) and return (lo, hi)."""
    if when is None:
        return (1, 10**9)
    min_h = when.get("minHeight")
    max_h = when.get("maxHeight")
    if min_h is None and max_h is None:
        raise ValueError(f"{scope}: when must specify at least one of minHeight or maxHeight")
    if min_h is not None and min_h <= 0:
        raise ValueError(f"{scope}: when.minHeight must be > 0")
    if max_h is not None and max_h <= 0:
        raise ValueError(f"{scope}: when.maxHeight must be > 0")
    if min_h is not None and max_h is not None and min_h > max_h:
        raise ValueError(f"{scope}: when.minHeight ({min_h}) > maxHeight ({max_h})")
    return (min_h if min_h is not None else 1, max_h if max_h is not None else 10**9)


def validate_shader_presets(pkg: dict) -> None:
    pid = pkg["id"]
    shaders = pkg.get("shaders") or []
    presets = pkg.get("shaderPresets") or []
    if shaders and presets:
        raise ValueError(f"{pid}: cannot declare both 'shaders' and 'shaderPresets'")
    for sh in shaders:
        validate_when_bounds(f"{pid} shader {sh.get('path', '')}", sh.get("when"))
    if not presets:
        return
    seen_ids = set()
    default_cnt = 0
    for pr in presets:
        pr_id = pr.get("id", "")
        if not RE_VALID_PRESET_ID.match(pr_id) or pr_id == "off":
            raise ValueError(
                f"{pid}: invalid shaderPreset id {pr_id!r} "
                "(must match ^[a-z0-9][a-z0-9-]{0,31}$ and not be 'off')"
            )
        if pr_id in seen_ids:
            raise ValueError(f"{pid}: duplicate shaderPreset id {pr_id!r}")
        seen_ids.add(pr_id)
        if pr.get("default"):
            default_cnt += 1
        p_lo, p_hi = validate_when_bounds(f"{pid} shaderPreset {pr_id!r}", pr.get("when"))
        for sh in pr.get("shaders") or []:
            s_lo, s_hi = validate_when_bounds(
                f"{pid} shaderPreset {pr_id!r} shader {sh.get('path', '')}", sh.get("when")
            )
            if max(p_lo, s_lo) > min(p_hi, s_hi):
                raise ValueError(
                    f"{pid}: shaderPreset {pr_id!r} shader {sh.get('path', '')!r} "
                    "has empty when intersection with preset"
                )
    if default_cnt != 1:
        raise ValueError(f"{pid}: shaderPresets must have exactly one default: true (got {default_cnt})")


def validate_option_groups(pkg: dict) -> None:
    pid = pkg["id"]
    groups = pkg.get("optionGroups") or []
    group_ids = set()
    for g in groups:
        gid = g["id"]
        if gid in group_ids:
            raise ValueError(f"{pid}: duplicate optionGroup id {gid!r}")
        group_ids.add(gid)
    for field in pkg.get("optionsSchema") or []:
        fg = field.get("group")
        if fg and fg not in group_ids:
            raise ValueError(
                f"{pid}: optionsSchema field {field['key']!r} references unknown optionGroup {fg!r}"
            )


def effective_keys_for_os(pkg: dict, target_os: str) -> list:
    """Return list of (raw_key, norm_key, source_desc) for both Track A (inputBindings merged with
    osOverrides[target_os].inputBindings by normalizedCommand, honoring disabled: true) AND
    Track B (optionsSchema type == 'keybinding' with non-empty default)."""
    # Track A: merge root inputBindings + osOverrides[target_os].inputBindings
    # identically to ResolveEffectiveOSManifest.
    merged = [dict(b) for b in (pkg.get("inputBindings") or [])]
    idx_by_cmd = {norm_command(b.get("command", "")): i for i, b in enumerate(merged)}
    overrides = (pkg.get("osOverrides") or {}).get(target_os) or {}
    for ov in overrides.get("inputBindings") or []:
        nc = norm_command(ov.get("command", ""))
        if not nc:
            continue
        if ov.get("disabled"):
            if nc in idx_by_cmd:
                merged[idx_by_cmd[nc]] = None
            continue
        if nc in idx_by_cmd and merged[idx_by_cmd[nc]] is not None:
            cur = dict(merged[idx_by_cmd[nc]])
            if (ov.get("key") or "").strip():
                cur["key"] = ov["key"].strip()
            if (ov.get("mode") or "").strip():
                cur["mode"] = ov["mode"].strip()
            merged[idx_by_cmd[nc]] = cur
        elif (ov.get("key") or "").strip():
            idx_by_cmd[nc] = len(merged)
            merged.append(dict(ov))

    out = []
    for b in merged:
        if not b or b.get("disabled"):
            continue
        raw = (b.get("key") or "").strip()
        nk = norm_key(raw)
        if nk:
            out.append((raw, nk, "inputBindings"))
    # Track B: optionsSchema type == "keybinding" with non-empty default
    for f in pkg.get("optionsSchema") or []:
        if f.get("type") == "keybinding":
            raw = str(f.get("default") or "").strip()
            nk = norm_key(raw)
            if nk:
                out.append((raw, nk, f"optionsSchema.{f['key']}"))
    return out


def _load_schema_validators(registry_dir: str, draft: bool):
    from jsonschema import Draft202012Validator

    pkg_schema_path = os.path.join(registry_dir, "schema", "mpv-pkg.schema.json")
    with open(pkg_schema_path, encoding="utf-8") as fh:
        pkg_schema = json.load(fh)
    if draft:
        pkg_schema.get("properties", {}).get("artifacts", {}).pop("minItems", None)
    Draft202012Validator.check_schema(pkg_schema)
    pkg_validator = Draft202012Validator(pkg_schema)

    rec_schema_path = os.path.join(registry_dir, "schema", "recipe.schema.json")
    with open(rec_schema_path, encoding="utf-8") as fh:
        rec_schema = json.load(fh)
    Draft202012Validator.check_schema(rec_schema)
    recipe_validator = Draft202012Validator(rec_schema)
    return pkg_validator, recipe_validator


def _load_and_validate_packages(registry_dir: str, pkg_validator) -> list[dict]:
    packages: list[dict] = []
    seen_pkg_ids: set[str] = set()
    pkgs_root = os.path.join(registry_dir, "packages")
    for path in sorted(glob.glob(os.path.join(pkgs_root, "*", "*", "manifest.yaml"))):
        with open(path, encoding="utf-8") as fh:
            obj = yaml.safe_load(fh)
        if not isinstance(obj, dict):
            raise ValueError(f"{path}: manifest must be a YAML mapping")
        for banned in BANNED_SOURCE_KEYS:
            if banned in obj:
                raise ValueError(f"{path}: forbidden source manifest key {banned!r}")
        ver = str(obj.get("version") or "")
        if RE_FORBIDDEN_SNAPSHOT.match(ver):
            raise ValueError(f"{path}: version {ver!r} uses forbidden 0.0.0+... pattern (use 0.0.YYYYMMDD)")
        if pkg_validator is not None:
            pkg_validator.validate(obj)

        rel_parts = os.path.relpath(path, pkgs_root).replace("\\", "/").split("/")
        if len(rel_parts) != 3 or rel_parts[2] != "manifest.yaml":
            raise ValueError(f"{path}: unexpected manifest path layout")
        expected_id = f"{rel_parts[0]}/{rel_parts[1]}"
        if obj["id"] != expected_id:
            raise ValueError(f"{path}: id {obj['id']!r} != directory {expected_id!r}")
        if obj["id"] in seen_pkg_ids:
            raise ValueError(f"Duplicate package id: {obj['id']}")
        seen_pkg_ids.add(obj["id"])

        for b in obj.get("inputBindings", []) or []:
            validate_hold_binding(obj["id"], b)
        for os_name, ov in (obj.get("osOverrides") or {}).items():
            if os_name not in TARGET_OSES:
                raise ValueError(f"{path}: invalid osOverrides target {os_name!r}")
            for b in (ov or {}).get("inputBindings", []) or []:
                validate_hold_binding(f"{obj['id']}[{os_name}]", b)
        validate_shader_presets(obj)
        validate_option_groups(obj)
        packages.append(obj)
    return packages


def _validate_recipe_shaders(rec: dict, rec_pkgs: set[str], pkg_by_id: dict[str, dict]) -> None:
    """Validate recipe.shaderPresets (shaderPresets[] packages OR single-chain shaders[])."""
    for pid, preset_id in (rec.get("shaderPresets") or {}).items():
        if pid not in rec_pkgs:
            raise ValueError(
                f"Recipe {rec['id']!r} shaderPresets targets {pid!r} which is not in recipe.packages"
            )
        pkg = pkg_by_id[pid]
        presets = pkg.get("shaderPresets") or []
        shaders = pkg.get("shaders") or []
        if presets:
            valid_preset_ids = {pr["id"] for pr in presets}
            if preset_id != "off" and preset_id not in valid_preset_ids:
                raise ValueError(
                    f"Recipe {rec['id']!r} shaderPresets.{pid} references unknown preset {preset_id!r}"
                )
        elif shaders:
            if preset_id not in ("default", "off"):
                raise ValueError(
                    f"Recipe {rec['id']!r} shaderPresets.{pid} for single-chain shader "
                    f"must be 'default' or 'off', got {preset_id!r}"
                )
        else:
            raise ValueError(
                f"Recipe {rec['id']!r} shaderPresets targets {pid!r} "
                "which declares neither shaders nor shaderPresets"
            )


def _validate_recipe_script_opts(rec: dict, rec_pkgs: set[str], pkg_by_id: dict[str, dict]) -> None:
    for pid, kv in (rec.get("scriptOptsDefaults") or {}).items():
        if pid not in rec_pkgs:
            raise ValueError(
                f"Recipe {rec['id']!r} scriptOptsDefaults targets {pid!r} which is not in recipe.packages"
            )
        pkg = pkg_by_id[pid]
        if not pkg.get("scriptOptsName"):
            raise ValueError(
                f"Recipe {rec['id']!r} scriptOptsDefaults targets {pid!r} which has no scriptOptsName"
            )
        schema_by_key = {f["key"]: f for f in (pkg.get("optionsSchema") or [])}
        for opt_k, opt_v in (kv or {}).items():
            if not isinstance(opt_v, str) or has_ctrl(opt_k) or has_ctrl(opt_v):
                raise ValueError(f"Recipe {rec['id']!r} scriptOptsDefaults.{pid}.{opt_k} has invalid value")
            low_k = opt_k.lower()
            if any(h in low_k for h in SECRET_KEY_HINTS):
                raise ValueError(
                    f"Recipe {rec['id']!r} scriptOptsDefaults refuses secret-like key {pid}.{opt_k}"
                )
            if schema_by_key:
                if opt_k not in schema_by_key:
                    raise ValueError(
                        f"Recipe {rec['id']!r} scriptOptsDefaults.{pid} unknown key "
                        f"{opt_k!r} (not in optionsSchema)"
                    )
                if schema_by_key[opt_k].get("type") == "secret":
                    raise ValueError(
                        f"Recipe {rec['id']!r} scriptOptsDefaults refuses secret field {pid}.{opt_k}"
                    )


def _load_and_validate_recipes(registry_dir: str, pkg_by_id: dict[str, dict], recipe_validator) -> list[dict]:
    recipes: list[dict] = []
    seen_recipe_ids: set[str] = set()
    for path in sorted(glob.glob(os.path.join(registry_dir, "recipes", "*.yaml"))):
        with open(path, encoding="utf-8") as fh:
            obj = yaml.safe_load(fh)
        if recipe_validator is not None:
            recipe_validator.validate(obj)
        if obj["id"] in seen_recipe_ids:
            raise ValueError(f"Duplicate recipe id: {obj['id']}")
        seen_recipe_ids.add(obj["id"])
        rec_pkgs = set(obj.get("packages", []))
        for dep in obj.get("packages", []):
            if dep not in pkg_by_id:
                raise ValueError(f"{path}: recipe references unknown package {dep!r}")
        _validate_recipe_shaders(obj, rec_pkgs, pkg_by_id)
        _validate_recipe_script_opts(obj, rec_pkgs, pkg_by_id)
        recipes.append(obj)
    return recipes


def _check_keybinding_conflicts_for_os(
    target_os: str, packages: list[dict], recipes: list[dict], pkg_by_id: dict[str, dict]
) -> None:
    """Enforce zero default hotkey collisions (Track A + Track B) for one target OS."""
    for pkg in packages:
        pkg_keys: dict[str, tuple[str, str]] = {}
        for raw_k, nk, src in effective_keys_for_os(pkg, target_os):
            if nk in pkg_keys:
                prev_raw, prev_src = pkg_keys[nk]
                raise ValueError(
                    f"[{target_os}] Intra-package default key conflict in {pkg['id']}: "
                    f"{prev_raw!r} ({prev_src}) and {raw_k!r} ({src})"
                )
            pkg_keys[nk] = (raw_k, src)

    fp_keys: dict[str, tuple[str, str]] = {}
    for pkg in packages:
        if not (pkg["id"].startswith("mpvhub/") or pkg["id"] == "uvu/uvu-anime"):
            continue
        for raw_k, nk, src in effective_keys_for_os(pkg, target_os):
            if nk in fp_keys and fp_keys[nk][0] != pkg["id"]:
                prev_pkg, prev_src = fp_keys[nk]
                raise ValueError(
                    f"[{target_os}] First-party default key conflict: {raw_k!r} "
                    f"used by {prev_pkg} ({prev_src}) and {pkg['id']} ({src})"
                )
            fp_keys[nk] = (pkg["id"], src)

    for rec in recipes:
        rec_keys: dict[str, tuple[str, str]] = {}
        for dep in rec.get("packages", []):
            pkg = pkg_by_id[dep]
            for raw_k, nk, src in effective_keys_for_os(pkg, target_os):
                if nk in rec_keys and rec_keys[nk][0] != dep:
                    prev_pkg, prev_src = rec_keys[nk]
                    raise ValueError(
                        f"[{target_os}] Recipe {rec['id']!r} key conflict: {raw_k!r} "
                        f"used by {prev_pkg} ({prev_src}) and {dep} ({src})"
                    )
                rec_keys[nk] = (dep, src)


def main():
    p = argparse.ArgumentParser(description="Compile sharded registry YAML manifests into raw index JSON")
    p.add_argument("--registry-dir", default="registry", help="Root registry directory")
    p.add_argument(
        "--out",
        required=True,
        help="Output canonical raw JSON path for mpvhub-regtool build-index",
    )
    p.add_argument(
        "--validate-schema",
        action="store_true",
        help="Validate manifests & recipes against JSON Schemas",
    )
    p.add_argument(
        "--draft",
        action="store_true",
        help="Allow empty artifacts: [] during pre-release catalog authoring",
    )
    args = p.parse_args()

    pkg_validator, recipe_validator = (
        _load_schema_validators(args.registry_dir, args.draft) if args.validate_schema else (None, None)
    )
    packages = _load_and_validate_packages(args.registry_dir, pkg_validator)
    pkg_by_id = {pkg["id"]: pkg for pkg in packages}
    recipes = _load_and_validate_recipes(args.registry_dir, pkg_by_id, recipe_validator)

    for target_os in TARGET_OSES:
        _check_keybinding_conflicts_for_os(target_os, packages, recipes, pkg_by_id)

    out_obj = {
        "formatVersion": 1,
        "serial": 1,
        "packages": packages,
        "recipes": recipes,
    }
    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as fh:
        json.dump(out_obj, fh, ensure_ascii=False, indent=2)
    print(
        f"OK: compiled {len(packages)} packages and {len(recipes)} recipes "
        f"(3-OS dual-track keybinding gate passed) -> {args.out}"
    )


if __name__ == "__main__":
    main()
