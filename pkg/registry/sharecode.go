package registry

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

const (
	ShareCodePrefix      = "mpvhub1:"
	MaxShareCodeChars    = 4096
	MaxShareDecodedBytes = 16 * 1024
	MaxSharePackages     = 64
	MaxShareOptions      = 128
)

// ShareBundle is the strictly sanitized, secret-free 2KB portable recipe share format.
// It carries ONLY validated package IDs (<ns>/<slug>) and safe global managed mpv.conf options.
// It NEVER includes script-opts, credentials, secrets, raw shader paths, or inputBindings.
type ShareBundle struct {
	V        int               `json:"v"`                  // schema version: 1
	Name     string            `json:"name,omitempty"`     // optional short label (<= 64 runes)
	Packages []string          `json:"packages,omitempty"` // sorted <ns>/<slug> package IDs
	Options  map[string]string `json:"options,omitempty"`  // validated safe mpv.conf GlobalOptions
}

// safeShareOptionKeys is the strict allowlist of non-path playback/rendering options permitted
// inside untrusted 2KB share codes, derived directly from mpvconf.CuratedCatalog().
var safeShareOptionKeys = func() map[string]bool {
	m := make(map[string]bool, 80)
	for _, opt := range mpvconf.CuratedCatalog() {
		k := strings.ToLower(strings.TrimSpace(opt.Key))
		if k != "" && !IsDisallowedPatchKey(k) {
			m[k] = true
		}
	}
	return m
}()

// IsSafeShareOption validates that an option key/value pair is safe to carry in an untrusted share code.
func IsSafeShareOption(rawKey, rawVal string) error {
	k := strings.ToLower(strings.TrimSpace(rawKey))
	v := strings.TrimSpace(rawVal)
	if !reValidPatchKey.MatchString(k) || !safeShareOptionKeys[k] || IsDisallowedPatchKey(k) {
		return fmt.Errorf("share bundle option %q is not in the safe playback allowlist", rawKey)
	}
	if v == "" || hasControlChar(v) {
		return fmt.Errorf("share bundle option %q has empty or control-char value", rawKey)
	}
	if k == "vo" {
		lv := strings.ToLower(v)
		if strings.ContainsAny(lv, ":/\\") {
			return fmt.Errorf("share bundle option vo=%q must not include driver parameters or paths", v)
		}
		for _, part := range strings.Split(lv, ",") {
			p := strings.TrimSpace(part)
			if p == "image" || p == "lavc" || p == "pcm" || strings.HasPrefix(p, "image") {
				return fmt.Errorf("share bundle option vo=%q is disallowed for security", v)
			}
		}
	}
	return nil
}

// ValidateShareBundle enforces a strict security allowlist on untrusted share codes.
func ValidateShareBundle(b ShareBundle) error {
	if b.V != 1 {
		return fmt.Errorf("unsupported share code version %d (expected 1)", b.V)
	}
	if hasControlChar(b.Name) || len([]rune(b.Name)) > 64 {
		return fmt.Errorf("invalid share bundle name (must be <= 64 chars without control chars)")
	}
	if len(b.Packages) > MaxSharePackages {
		return fmt.Errorf("share bundle exceeds maximum of %d packages", MaxSharePackages)
	}
	if len(b.Options) > MaxShareOptions {
		return fmt.Errorf("share bundle exceeds maximum of %d options", MaxShareOptions)
	}
	if len(b.Packages) == 0 && len(b.Options) == 0 {
		return fmt.Errorf("share bundle is empty (no packages or managed options)")
	}
	for _, pid := range b.Packages {
		if !reValidPkgID.MatchString(pid) || hasControlChar(pid) {
			return fmt.Errorf("invalid package id %q in share bundle", pid)
		}
	}
	if err := validateOptionMap("share bundle", b.Options); err != nil {
		return err
	}
	for k, v := range b.Options {
		if err := IsSafeShareOption(k, v); err != nil {
			return err
		}
	}
	return nil
}

// EncodeShareCode deterministically encodes a validated ShareBundle into a compact `mpvhub1:...` string.
func EncodeShareCode(b ShareBundle) (string, error) {
	b.V = 1
	b.Name = strings.TrimSpace(b.Name)
	seen := make(map[string]bool, len(b.Packages))
	cleanPkgs := make([]string, 0, len(b.Packages))
	for _, p := range b.Packages {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			cleanPkgs = append(cleanPkgs, p)
		}
	}
	sort.Strings(cleanPkgs)
	b.Packages = cleanPkgs

	if len(b.Options) > 0 {
		cleanOpts := make(map[string]string, len(b.Options))
		for k, v := range b.Options {
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				cleanOpts[k] = v
			}
		}
		b.Options = cleanOpts
	}
	if err := ValidateShareBundle(b); err != nil {
		return "", err
	}
	rawJSON, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	var gzBuf bytes.Buffer
	gzw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		return "", err
	}
	gzw.ModTime = time.Time{}
	gzw.OS = 255
	if _, err := gzw.Write(rawJSON); err != nil {
		_ = gzw.Close()
		return "", err
	}
	if err := gzw.Close(); err != nil {
		return "", err
	}
	code := ShareCodePrefix + base64.RawURLEncoding.EncodeToString(gzBuf.Bytes())
	if len(code) > MaxShareCodeChars {
		return "", fmt.Errorf("encoded share code (%d bytes) exceeds maximum %d bytes", len(code), MaxShareCodeChars)
	}
	return code, nil
}

// DecodeShareCode strictly decodes, anti-gzip-bomb checks, and validates a `mpvhub1:...` share code.
func DecodeShareCode(code string) (ShareBundle, error) {
	s := strings.TrimSpace(code)
	if !strings.HasPrefix(s, ShareCodePrefix) {
		return ShareBundle{}, fmt.Errorf("invalid share code: must start with %q", ShareCodePrefix)
	}
	if len(s) > MaxShareCodeChars {
		return ShareBundle{}, fmt.Errorf("share code exceeds maximum length (%d chars)", MaxShareCodeChars)
	}
	rawCompressed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, ShareCodePrefix))
	if err != nil {
		return ShareBundle{}, fmt.Errorf("invalid base64url in share code: %w", err)
	}
	gzr, err := gzip.NewReader(bytes.NewReader(rawCompressed))
	if err != nil {
		return ShareBundle{}, fmt.Errorf("invalid gzip payload in share code: %w", err)
	}
	defer func() { _ = gzr.Close() }()
	limited, err := io.ReadAll(io.LimitReader(gzr, MaxShareDecodedBytes+1))
	if err != nil {
		return ShareBundle{}, fmt.Errorf("decompress share code: %w", err)
	}
	if len(limited) > MaxShareDecodedBytes {
		return ShareBundle{}, fmt.Errorf("share code decompressed payload exceeds safety cap (%d bytes)", MaxShareDecodedBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(limited))
	dec.DisallowUnknownFields()
	var bundle ShareBundle
	if err := dec.Decode(&bundle); err != nil {
		return ShareBundle{}, fmt.Errorf("parse share code JSON: %w", err)
	}
	if err := ValidateShareBundle(bundle); err != nil {
		return ShareBundle{}, err
	}
	return bundle, nil
}

// ExportShareCode builds a secret-free portable share code from the user's currently enabled
// packages in lockfile.json and managed GlobalOptions in ~~/.mpvhub/managed.mpv.conf.
func ExportShareCode(configDir, name string) (string, ShareBundle, error) {
	lf := LoadLockfile(configDir)
	pkgs := make([]string, 0, len(lf.Packages))
	for id, lp := range lf.Packages {
		if lp.Status == "enabled" {
			pkgs = append(pkgs, id)
		}
	}
	sort.Strings(pkgs)

	managedPath := filepath.Join(configDir, filepath.FromSlash(mpvconf.ManagedRelPath))
	rawManaged, _, _ := mpvconf.ReadFileWithRevision(managedPath)
	parsed := mpvconf.ParseManagedMpvConf(rawManaged)
	safeOpts := make(map[string]string, len(parsed.GlobalOptions))
	for k, v := range parsed.GlobalOptions {
		if IsSafeShareOption(k, v) == nil {
			safeOpts[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}

	bundle := ShareBundle{
		V:        1,
		Name:     strings.TrimSpace(name),
		Packages: pkgs,
		Options:  safeOpts,
	}
	code, err := EncodeShareCode(bundle)
	return code, bundle, err
}

// ToRecipeSpec turns a validated ShareBundle into an ephemeral RecipeSpec that flows through
// the exact same PlanInstall + Diff + ApplyChangePlan + mpv Dry-run safety pipeline.
func (b ShareBundle) ToRecipeSpec() RecipeSpec {
	name := strings.TrimSpace(b.Name)
	if name == "" {
		name = "Imported Share Bundle"
	}
	return RecipeSpec{
		SchemaVersion: 1,
		ID:            "shared-bundle",
		Name:          name,
		Description:   "Imported from mpvhub1 share code",
		Packages:      append([]string(nil), b.Packages...),
		Options:       b.Options,
	}
}
