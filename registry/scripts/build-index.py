#!/usr/bin/env python3
"""
Thin YAML -> canonical RegistryIndex JSON + JSON Schema validator.
All deterministic .tar.gz packing, static Lua risk scanning, and Ed25519 signing
live strictly inside the zero-dep Go binary `cmd/mpvhub-regtool` (single source of truth).
"""
import argparse
import glob
import json
import os
import sys

try:
    import yaml
except ImportError:
    print("ERROR: PyYAML is required (install python3-yaml)", file=sys.stderr)
    sys.exit(2)


def main():
    p = argparse.ArgumentParser(description="Compile sharded registry YAML manifests into raw index JSON")
    p.add_argument("--registry-dir", default="registry", help="Root registry directory")
    p.add_argument("--out", required=True, help="Output canonical raw JSON path for mpvhub-regtool build-index")
    p.add_argument("--validate-schema", action="store_true", help="Validate manifests & recipes against JSON Schemas")
    p.add_argument("--draft", action="store_true", help="Allow empty artifacts: [] during pre-release catalog authoring")
    args = p.parse_args()

    pkg_validator = None
    recipe_validator = None
    if args.validate_schema:
        from jsonschema import Draft202012Validator
        pkg_schema = json.load(open(os.path.join(args.registry_dir, "schema", "mpv-pkg.schema.json"), encoding="utf-8"))
        if args.draft:
            pkg_schema.get("properties", {}).get("artifacts", {}).pop("minItems", None)
        Draft202012Validator.check_schema(pkg_schema)
        pkg_validator = Draft202012Validator(pkg_schema)

        rec_schema = json.load(open(os.path.join(args.registry_dir, "schema", "recipe.schema.json"), encoding="utf-8"))
        Draft202012Validator.check_schema(rec_schema)
        recipe_validator = Draft202012Validator(rec_schema)

    packages = []
    seen_pkg_ids = set()
    for path in sorted(glob.glob(os.path.join(args.registry_dir, "packages", "*", "*", "manifest.yaml"))):
        obj = yaml.safe_load(open(path, encoding="utf-8"))
        if pkg_validator is not None:
            pkg_validator.validate(obj)
        expected_id = f"{obj['namespace']}/{obj['slug']}"
        if obj["id"] != expected_id:
            raise ValueError(f"{path}: id {obj['id']!r} != {expected_id!r}")
        if obj["id"] in seen_pkg_ids:
            raise ValueError(f"Duplicate package id: {obj['id']}")
        seen_pkg_ids.add(obj["id"])
        packages.append(obj)

    recipes = []
    seen_recipe_ids = set()
    for path in sorted(glob.glob(os.path.join(args.registry_dir, "recipes", "*.yaml"))):
        obj = yaml.safe_load(open(path, encoding="utf-8"))
        if recipe_validator is not None:
            recipe_validator.validate(obj)
        if obj["id"] in seen_recipe_ids:
            raise ValueError(f"Duplicate recipe id: {obj['id']}")
        seen_recipe_ids.add(obj["id"])
        for dep in obj.get("packages", []):
            if dep not in seen_pkg_ids:
                raise ValueError(f"{path}: recipe references unknown package {dep!r}")
        recipes.append(obj)

    # v1.1 manifest & recipe semantic gates:
    # 1) InputBinding mode == "hold" must invoke `script-binding <script>/<name>` (script-message has no key-up).
    # 2) recipe.scriptOptsDefaults must target packages inside recipe.packages with scriptOptsName,
    #    never contain secret keys or control chars, and match optionsSchema keys when declared.
    mpv_cmd_prefixes = {
        "no-osd", "osd-bar", "osd-msg", "osd-msg-bar", "osd-auto",
        "raw", "expand-properties", "repeatable", "async", "sync",
        "scalable", "nonscalable",
    }
    secret_key_hints = ("secret", "token", "password", "passwd", "apikey", "api_key", "cookie", "auth_key", "private_key")

    def has_ctrl(s: str) -> bool:
        return any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in s)

    pkg_by_id = {pkg["id"]: pkg for pkg in packages}
    for pkg in packages:
        for b in pkg.get("inputBindings", []) or []:
            if b.get("mode") == "hold":
                cmd = b.get("command", "").strip()
                if ";" in cmd:
                    raise ValueError(f"{pkg['id']}: hold inputBinding {b['key']!r} cannot chain multiple commands")
                tokens = cmd.split()
                i = 0
                while i < len(tokens) and tokens[i].lower() in mpv_cmd_prefixes:
                    i += 1
                if i + 1 >= len(tokens) or tokens[i].lower() != "script-binding" or "/" not in tokens[i + 1]:
                    raise ValueError(
                        f"{pkg['id']}: hold inputBinding {b['key']!r} must use 'script-binding <script>/<name>', got {cmd!r}"
                    )

    for rec in recipes:
        rec_pkgs = set(rec.get("packages", []))
        for pid, kv in (rec.get("scriptOptsDefaults") or {}).items():
            if pid not in rec_pkgs:
                raise ValueError(f"Recipe {rec['id']!r} scriptOptsDefaults targets {pid!r} which is not in recipe.packages")
            pkg = pkg_by_id.get(pid) or {}
            if not pkg.get("scriptOptsName"):
                raise ValueError(f"Recipe {rec['id']!r} scriptOptsDefaults targets {pid!r} which has no scriptOptsName")
            schema_by_key = {f["key"]: f for f in (pkg.get("optionsSchema") or [])}
            for opt_k, opt_v in (kv or {}).items():
                if not isinstance(opt_v, str) or has_ctrl(opt_k) or has_ctrl(opt_v):
                    raise ValueError(f"Recipe {rec['id']!r} scriptOptsDefaults.{pid}.{opt_k} has invalid value")
                low_k = opt_k.lower()
                if any(h in low_k for h in secret_key_hints):
                    raise ValueError(f"Recipe {rec['id']!r} scriptOptsDefaults refuses secret-like key {pid}.{opt_k}")
                if schema_by_key:
                    if opt_k not in schema_by_key:
                        raise ValueError(f"Recipe {rec['id']!r} scriptOptsDefaults.{pid} unknown key {opt_k!r} (not in optionsSchema)")
                    if schema_by_key[opt_k].get("type") == "secret":
                        raise ValueError(f"Recipe {rec['id']!r} scriptOptsDefaults refuses secret field {pid}.{opt_k}")

    # Cross-package default inputBindings conflict gate:
    # 1) All first-party `mpvhub/*` packages must never collide with each other.
    # 2) Every package inside the same Starter Recipe must never collide with each other.
    def norm_key(k: str) -> str:
        parts = [seg.strip().lower() for seg in k.split("+") if seg.strip()]
        if len(parts) <= 1:
            return k.strip().lower()
        return "+".join(sorted(parts[:-1]) + [parts[-1]])

    fp_keys = {}
    for pkg in packages:
        if pkg.get("namespace") != "mpvhub":
            continue
        for b in pkg.get("inputBindings", []) or []:
            nk = norm_key(b["key"])
            if nk in fp_keys and fp_keys[nk] != pkg["id"]:
                raise ValueError(f"Default inputBindings key conflict between first-party packages: {b['key']!r} used by {fp_keys[nk]} and {pkg['id']}")
            fp_keys[nk] = pkg["id"]

    for rec in recipes:
        rec_keys = {}
        for dep in rec.get("packages", []):
            pkg = pkg_by_id.get(dep) or {}
            for b in pkg.get("inputBindings", []) or []:
                nk = norm_key(b["key"])
                if nk in rec_keys and rec_keys[nk] != dep:
                    raise ValueError(f"Recipe {rec['id']!r} key conflict: {b['key']!r} used by {rec_keys[nk]} and {dep}")
                rec_keys[nk] = dep

    out_obj = {
        "formatVersion": 1,
        "serial": 1,
        "packages": packages,
        "recipes": recipes,
    }
    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as fh:
        json.dump(out_obj, fh, ensure_ascii=False, indent=2)
    print(f"OK: compiled {len(packages)} packages and {len(recipes)} recipes -> {args.out}")


if __name__ == "__main__":
    main()
