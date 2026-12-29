package main

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	switch sub {
	case "keygen":
		runKeygen(args)
	case "pack":
		runPack(args)
	case "lint":
		runLint(args)
	case "scan":
		runScan(args)
	case "build-index":
		runBuildIndex(args)
	case "verify":
		runVerify(args)
	default:
		fmt.Fprintf(os.Stderr, "mpvhub-regtool: unknown subcommand %q\n", sub)
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: mpvhub-regtool <keygen|pack|lint|scan|build-index|verify> [flags]")
}

func runKeygen(args []string) {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	keyID := fs.String("key-id", "mpvhub-2026-main", "key identifier")
	outDir := fs.String("out-dir", ".", "directory to write key files")
	_ = fs.Parse(args)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		fatal(err)
	}
	pubObj := registry.TrustedKey{
		KeyID:        *keyID,
		PublicKeyHex: hex.EncodeToString(pub),
	}
	pubRaw, _ := json.MarshalIndent(pubObj, "", "  ")
	pubPath := filepath.Join(*outDir, *keyID+".pub.json")
	privPath := filepath.Join(*outDir, *keyID+".key.hex")
	//nolint:gosec // G306: public Ed25519 key file is intentionally world-readable
	if err := os.WriteFile(pubPath, append(pubRaw, '\n'), 0o644); err != nil {
		fatal(err)
	}
	if err := os.WriteFile(privPath, []byte(hex.EncodeToString(priv)+"\n"), 0o600); err != nil {
		fatal(err)
	}
	fmt.Printf("Generated Ed25519 keypair:\n  public:  %s (%s)\n  private: %s (0600)\n", pubPath, pubObj.PublicKeyHex, privPath)
}

func runPack(args []string) {
	fs := flag.NewFlagSet("pack", flag.ExitOnError)
	srcDir := fs.String("src", "", "source package directory")
	outPath := fs.String("out", "", "output .tar.gz path")
	prefix := fs.String("prefix", "", "optional path prefix inside archive (e.g. scripts)")
	osTag := fs.String("os", "any", "target OS for emitted artifact snippet (any|linux|darwin|windows)")
	archTag := fs.String("arch", "any", "target Arch for emitted artifact snippet (any|amd64|arm64)")
	var excludes multiFlag
	fs.Var(&excludes, "exclude", "glob pattern to exclude from archive (repeatable)")
	_ = fs.Parse(args)
	if *srcDir == "" || *outPath == "" {
		fatal(fmt.Errorf("--src and --out are required"))
	}

	defaultExcludes := []string{".git", ".gitignore", ".DS_Store", ".mpvhubignore", "manifest.yaml", "manifest.json", "__pycache__", "*.pyc", "*.pyo"}
	effectiveExcludes := append(append(defaultExcludes, registry.LoadIgnoreFile(*srcDir)...), excludes...)

	sha, size, err := registry.PackDeterministicTarGzWithOptions(*srcDir, *outPath, registry.PackOptions{
		Prefix:         *prefix,
		Excludes:       effectiveExcludes,
		ValidateLayout: true,
	})
	if err != nil {
		fatal(err)
	}
	riskRep, err := registry.ScanDirectoryWithExcludes(*srcDir, effectiveExcludes)
	if err != nil {
		fatal(err)
	}
	cleanPrefix := strings.Trim(filepath.ToSlash(strings.TrimSpace(*prefix)), "/")
	var executables, nativeLibs []string
	for i := range riskRep.Findings {
		if cleanPrefix != "" {
			riskRep.Findings[i].File = cleanPrefix + "/" + strings.TrimLeft(riskRep.Findings[i].File, "/")
		}
		switch riskRep.Findings[i].Rule {
		case "compiled-binary":
			executables = append(executables, riskRep.Findings[i].File)
		case "native-lib":
			nativeLibs = append(nativeLibs, riskRep.Findings[i].File)
		}
	}
	if cleanPrefix != "" {
		for i := range riskRep.Warnings {
			riskRep.Warnings[i].File = cleanPrefix + "/" + strings.TrimLeft(riskRep.Warnings[i].File, "/")
		}
	}
	sort.Strings(executables)
	sort.Strings(nativeLibs)

	artifactSnippet := registry.ArtifactSpec{
		OS:          *osTag,
		Arch:        *archTag,
		URL:         "https://YOUR-HOST/blobs/" + filepath.Base(*outPath),
		SHA256:      sha,
		Size:        size,
		Format:      "tar.gz",
		Executables: executables,
		NativeLibs:  nativeLibs,
	}

	out, _ := json.MarshalIndent(map[string]any{
		"archive":    *outPath,
		"sha256":     sha,
		"size":       size,
		"riskReport": riskRep,
		"artifact":   artifactSnippet,
	}, "", "  ")
	fmt.Println(string(out))
}

func runLint(args []string) {
	flagSet := flag.NewFlagSet("lint", flag.ExitOnError)
	draft := flagSet.Bool("draft", false, "allow empty artifacts: [] during local authoring")
	prefix := flagSet.String("prefix", "", "optional archive prefix when linting a source directory")
	var excludes multiFlag
	flagSet.Var(&excludes, "exclude", "glob pattern to exclude when linting a directory (repeatable)")
	_ = flagSet.Parse(args)
	if flagSet.NArg() != 1 {
		fatal(fmt.Errorf("usage: mpvhub-regtool lint [--draft] [--prefix=scripts] [--exclude=...] <manifest.yaml|manifest.json|pkg-dir>"))
	}
	target := flagSet.Arg(0)
	st, err := os.Stat(target)
	if err != nil {
		fatal(err)
	}

	report := map[string]any{"target": target}
	var errs []string
	if !st.IsDir() {
		errs = lintSingleManifestFile(target, *draft, report)
	} else {
		errs = lintPackageDir(target, *draft, *prefix, excludes, report)
	}

	report["ok"] = len(errs) == 0
	if len(errs) > 0 {
		report["errors"] = errs
	}
	out, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(out))
	if len(errs) > 0 {
		os.Exit(1)
	}
}

func lintSingleManifestFile(target string, draft bool, report map[string]any) []string {
	pkg, perr := registry.LoadPackageManifestFile(target)
	if perr != nil {
		fatal(perr)
	}
	var errs []string
	if verr := registry.ValidateManifestStrict(pkg, draft); verr != nil {
		errs = append(errs, verr.Error())
	}
	report["packageId"] = pkg.ID
	report["version"] = pkg.Version
	report["category"] = pkg.Category
	report["optionsSchemaCount"] = len(pkg.OptionsSchema)
	return errs
}

func loadDirLintManifest(target string, draft bool, report map[string]any) (*registry.PackageManifest, []string) {
	var errs []string
	for _, cand := range []string{"manifest.yaml", "manifest.json"} {
		mp := filepath.Join(target, cand)
		if _, serr := os.Stat(mp); serr != nil {
			continue
		}
		pkg, perr := registry.LoadPackageManifestFile(mp)
		if perr != nil {
			errs = append(errs, perr.Error())
		} else if verr := registry.ValidateManifestStrict(pkg, draft); verr != nil {
			errs = append(errs, verr.Error())
		} else {
			report["manifest"] = cand
			report["packageId"] = pkg.ID
			cp := pkg
			return &cp, errs
		}
		break
	}
	return nil, errs
}

func scanScriptL1Fields(filePath, slashRel, ext string) []registry.ScriptOptField {
	//nolint:gosec // G304: filePath is a discovered file inside the audited package directory
	raw, rerr := os.ReadFile(filePath)
	if rerr != nil {
		return nil
	}
	base := strings.TrimSuffix(filepath.Base(slashRel), ext)
	if base == "main" {
		parent := filepath.Base(filepath.Dir(slashRel))
		if parent != "." && parent != "/" && parent != "scripts" {
			base = parent
		}
	}
	if ext == ".lua" {
		_, fields := registry.ScanLuaReadOptions(string(raw), base)
		return fields
	}
	_, fields := registry.ScanJSReadOptions(string(raw), base)
	return fields
}

func walkLintPackageDir(target, cleanPrefix string, effectiveExcludes []string) ([]string, []registry.ScriptOptField, map[string]bool) {
	var layoutViolations []string
	var l1Fields []registry.ScriptOptField
	seenRelFiles := make(map[string]bool)
	_ = filepath.WalkDir(target, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == target {
			return nil
		}
		rel, rerr := filepath.Rel(target, p)
		if rerr != nil {
			return rerr
		}
		slashRel := filepath.ToSlash(rel)
		if registry.MatchesExcludePattern(slashRel, effectiveExcludes) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || slashRel == "manifest.yaml" || slashRel == "manifest.json" {
			return nil
		}
		checkPath := slashRel
		if cleanPrefix != "" {
			checkPath = cleanPrefix + "/" + slashRel
		}
		seenRelFiles[checkPath] = true
		if !registry.IsAllowedPackageInstallPath(checkPath) {
			layoutViolations = append(layoutViolations, checkPath)
		}
		ext := strings.ToLower(filepath.Ext(slashRel))
		if ext == ".lua" || ext == ".js" || ext == ".mjs" {
			l1Fields = append(l1Fields, scanScriptL1Fields(p, slashRel, ext)...)
		}
		return nil
	})
	return layoutViolations, l1Fields, seenRelFiles
}

func validateLintAdminEntry(lintPkg *registry.PackageManifest, draft bool, seenRelFiles map[string]bool, riskRep registry.RiskReport) []string {
	if lintPkg == nil || lintPkg.Extension == nil || lintPkg.Extension.AdminEntry == nil {
		return nil
	}
	var errs []string
	ae := lintPkg.Extension.AdminEntry
	if ae.Kind == "python" {
		if !seenRelFiles[ae.Path] {
			errs = append(errs, fmt.Sprintf("extension.adminEntry.path %q not found in package directory", ae.Path))
		}
		if !riskRep.HasSubprocess {
			errs = append(errs, fmt.Sprintf("extension.adminEntry.kind=python requires subprocess capability in scanned package files (for %q)", ae.Path))
		}
		return errs
	}
	if draft {
		return nil
	}
	// Strict packaged-directory lint requires the compiled binary (POSIX or .exe) and a matching compiled-binary finding.
	if !seenRelFiles[ae.Path] && !seenRelFiles[ae.Path+".exe"] {
		errs = append(errs, fmt.Sprintf("extension.adminEntry.path %q (or .exe) not found in packaged directory", ae.Path))
	}
	hasCompiled := false
	for _, rf := range riskRep.Findings {
		norm := filepath.ToSlash(filepath.Clean(rf.File))
		if rf.Rule == "compiled-binary" && (norm == ae.Path || norm == ae.Path+".exe") {
			hasCompiled = true
			break
		}
	}
	if !hasCompiled {
		errs = append(errs, fmt.Sprintf("extension.adminEntry.kind=binary requires a scanned compiled-binary executable at %q", ae.Path))
	}
	return errs
}

func lintPackageDir(target string, draft bool, prefix string, excludes []string, report map[string]any) []string {
	lintPkg, errs := loadDirLintManifest(target, draft, report)
	// Validate directory layout allowlist & preview L1 Lua/JS options discovery (always skip .git/.mpvhubignore/__pycache__/manifest + --exclude globs)
	baseExcludes := []string{".git", ".gitignore", ".DS_Store", ".mpvhubignore", "__pycache__", "*.pyc", "*.pyo"}
	effectiveExcludes := append(append(baseExcludes, registry.LoadIgnoreFile(target)...), excludes...)
	cleanPrefix := strings.Trim(filepath.ToSlash(strings.TrimSpace(prefix)), "/")

	layoutViolations, l1Fields, seenRelFiles := walkLintPackageDir(target, cleanPrefix, effectiveExcludes)
	for _, v := range layoutViolations {
		errs = append(errs, fmt.Sprintf("disallowed package path %q (allowed: scripts/, script-opts/, script-modules/, shaders/, fonts/, or top-level LICENSE/README)", v))
	}
	riskRep, rerr := registry.ScanDirectoryWithExcludes(target, effectiveExcludes)
	if rerr != nil {
		errs = append(errs, rerr.Error())
	}
	if cleanPrefix != "" {
		for i := range riskRep.Findings {
			riskRep.Findings[i].File = cleanPrefix + "/" + strings.TrimLeft(riskRep.Findings[i].File, "/")
		}
		for i := range riskRep.Warnings {
			riskRep.Warnings[i].File = cleanPrefix + "/" + strings.TrimLeft(riskRep.Warnings[i].File, "/")
		}
	}
	errs = append(errs, validateLintAdminEntry(lintPkg, draft, seenRelFiles, riskRep)...)
	report["riskReport"] = riskRep
	report["discoveredL1Fields"] = l1Fields
	return errs
}

func runScan(args []string) {
	flagSet := flag.NewFlagSet("scan", flag.ExitOnError)
	prefix := flagSet.String("prefix", "", "optional archive prefix when scanning a source directory")
	var excludes multiFlag
	flagSet.Var(&excludes, "exclude", "glob pattern to exclude when scanning a directory (repeatable)")
	_ = flagSet.Parse(args)
	if flagSet.NArg() != 1 {
		fatal(fmt.Errorf("usage: mpvhub-regtool scan [--prefix=scripts] [--exclude=...] <pkg-dir|archive.tar.gz|archive.zip>"))
	}
	target := flagSet.Arg(0)
	st, err := os.Stat(target)
	if err != nil {
		fatal(err)
	}
	var rep registry.RiskReport
	if st.IsDir() {
		effectiveExcludes := append(append([]string{".git", ".gitignore", ".DS_Store", ".mpvhubignore", "manifest.yaml", "manifest.json", "__pycache__", "*.pyc", "*.pyo"}, registry.LoadIgnoreFile(target)...), excludes...)
		rep, err = registry.ScanDirectoryWithExcludes(target, effectiveExcludes)
		if err != nil {
			fatal(err)
		}
		cleanPrefix := strings.Trim(filepath.ToSlash(strings.TrimSpace(*prefix)), "/")
		if cleanPrefix != "" {
			for i := range rep.Findings {
				rep.Findings[i].File = cleanPrefix + "/" + strings.TrimLeft(rep.Findings[i].File, "/")
			}
			for i := range rep.Warnings {
				rep.Warnings[i].File = cleanPrefix + "/" + strings.TrimLeft(rep.Warnings[i].File, "/")
			}
		}
	} else {
		rep, err = registry.ScanArchive(target)
		if err != nil {
			fatal(err)
		}
	}
	out, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(out))
}

func runBuildIndex(args []string) {
	fs := flag.NewFlagSet("build-index", flag.ExitOnError)
	inputPath := fs.String("input", "", "raw JSON RegistryIndex path")
	outDir := fs.String("out-dir", ".", "directory to write index.v1.json.gz and index.v1.sig.json")
	serial := fs.Int64("serial", 1, "strictly monotonic index serial")
	ttlDays := fs.Int("ttl-days", 21, "signature expiry TTL in days (anti-freeze)")
	var keys multiFlag
	fs.Var(&keys, "key", "signing key as keyId:privKeyHexOrFile (repeatable for dual-sign rotation)")
	_ = fs.Parse(args)

	if *inputPath == "" || len(keys) == 0 {
		fatal(fmt.Errorf("--input and at least one --key are required"))
	}
	rawIn, err := os.ReadFile(*inputPath)
	if err != nil {
		fatal(err)
	}
	var idx registry.RegistryIndex
	if uerr := json.Unmarshal(rawIn, &idx); uerr != nil {
		fatal(fmt.Errorf("parse input index JSON: %w", uerr))
	}
	if verr := registry.ValidateIndex(idx); verr != nil {
		fatal(fmt.Errorf("validate input index: %w", verr))
	}
	now := time.Now().UTC()
	idx.FormatVersion = 1
	idx.Serial = *serial
	idx.GeneratedAt = now.Unix()

	canonicalJSON, err := json.Marshal(idx)
	if err != nil {
		fatal(err)
	}

	var signers []registry.SignerKey
	for _, spec := range keys {
		parts := strings.SplitN(spec, ":", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			fatal(fmt.Errorf("invalid --key format %q (expected keyId:hexOrPath)", spec))
		}
		rawHex := strings.TrimSpace(parts[1])
		//nolint:gosec // G304: explicit user CLI --key file path
		if data, rerr := os.ReadFile(rawHex); rerr == nil {
			rawHex = strings.TrimSpace(string(data))
		}
		privBytes, derr := hex.DecodeString(rawHex)
		if derr != nil || len(privBytes) != ed25519.PrivateKeySize {
			fatal(fmt.Errorf("invalid Ed25519 private key for %s", parts[0]))
		}
		signers = append(signers, registry.SignerKey{
			KeyID:      parts[0],
			PrivateKey: ed25519.PrivateKey(privBytes),
		})
	}

	exp := now.Add(time.Duration(*ttlDays) * 24 * time.Hour)
	env, err := registry.SignIndex(canonicalJSON, *serial, now, exp, signers)
	if err != nil {
		fatal(err)
	}

	var gzBuf bytes.Buffer
	gzw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		fatal(err)
	}
	gzw.ModTime = time.Unix(0, 0).UTC()
	gzw.OS = 255
	if _, err = gzw.Write(canonicalJSON); err != nil {
		fatal(err)
	}
	if err = gzw.Close(); err != nil {
		fatal(err)
	}

	if err = os.MkdirAll(*outDir, 0o750); err != nil {
		fatal(err)
	}
	gzPath := filepath.Join(*outDir, "index.v1.json.gz")
	sigPath := filepath.Join(*outDir, "index.v1.sig.json")
	//nolint:gosec // G306: published registry index archive is intentionally world-readable
	if err = os.WriteFile(gzPath, gzBuf.Bytes(), 0o644); err != nil {
		fatal(err)
	}
	sigRaw, _ := json.MarshalIndent(env, "", "  ")
	//nolint:gosec // G306: published registry signature envelope is intentionally world-readable
	if err = os.WriteFile(sigPath, append(sigRaw, '\n'), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("Signed index built:\n  index: %s (%d bytes gz, %d bytes raw, serial=%d)\n  sig:   %s (%d signatures)\n",
		gzPath, gzBuf.Len(), len(canonicalJSON), *serial, sigPath, len(env.Signatures))
}

func runVerify(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	dir := fs.String("dir", ".", "directory containing index.v1.json.gz and index.v1.sig.json")
	minSerial := fs.Int64("min-serial", 0, "minimum accepted serial")
	var pubkeys multiFlag
	fs.Var(&pubkeys, "pubkey", "trusted key as keyId:pubHexOrFile (repeatable)")
	_ = fs.Parse(args)

	gzRaw, err := os.ReadFile(filepath.Join(*dir, "index.v1.json.gz"))
	if err != nil {
		fatal(err)
	}
	sigRaw, err := os.ReadFile(filepath.Join(*dir, "index.v1.sig.json"))
	if err != nil {
		fatal(err)
	}
	var env registry.SignatureEnvelope
	if uerr := json.Unmarshal(sigRaw, &env); uerr != nil {
		fatal(uerr)
	}
	var trusted []registry.TrustedKey
	for _, spec := range pubkeys {
		//nolint:gosec // G304: explicit user CLI --pubkey file path
		if data, rerr := os.ReadFile(spec); rerr == nil {
			var tk registry.TrustedKey
			if json.Unmarshal(data, &tk) == nil && tk.KeyID != "" {
				trusted = append(trusted, tk)
				continue
			}
		}
		parts := strings.SplitN(spec, ":", 2)
		if len(parts) == 2 {
			trusted = append(trusted, registry.TrustedKey{KeyID: parts[0], PublicKeyHex: strings.TrimSpace(parts[1])})
		}
	}
	res, err := registry.VerifyIndexBytes(gzRaw, env, trusted, *minSerial, time.Now().UTC(), false)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("OK: verified serial=%d keyId=%s packages=%d recipes=%d expired=%v\n",
		res.Index.Serial, res.VerifiedKeyID, len(res.Index.Packages), len(res.Index.Recipes), res.Expired)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "mpvhub-regtool: %v\n", err)
	os.Exit(1)
}
