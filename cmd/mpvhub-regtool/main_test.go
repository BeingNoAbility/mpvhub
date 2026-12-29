package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

const regtoolHelperEnv = "MPVHUB_REGTOOL_TEST_HELPER"
const regtoolArgsEnv = "MPVHUB_REGTOOL_TEST_ARGS"

// TestRegtoolCLIHelper is re-executed in a child process to test os.Exit paths of main().
func TestRegtoolCLIHelper(t *testing.T) {
	if os.Getenv(regtoolHelperEnv) != "1" {
		return
	}
	var cliArgs []string
	if err := json.Unmarshal([]byte(os.Getenv(regtoolArgsEnv)), &cliArgs); err != nil {
		os.Exit(99)
	}
	os.Args = append([]string{"mpvhub-regtool"}, cliArgs...)
	main()
	os.Exit(0)
}

func runSubprocessCLI(t *testing.T, cliArgs ...string) (string, string, int) {
	t.Helper()
	rawArgs, err := json.Marshal(cliArgs)
	if err != nil {
		t.Fatalf("marshal helper args: %v", err)
	}
	//nolint:gosec // G702: re-execs current Go test binary with fixed -test.run filter
	cmd := exec.Command(os.Args[0], "-test.run=^TestRegtoolCLIHelper$")
	cmd.Env = append(os.Environ(),
		regtoolHelperEnv+"=1",
		regtoolArgsEnv+"="+string(rawArgs),
	)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	if runErr == nil {
		return outBuf.String(), errBuf.String(), 0
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return outBuf.String(), errBuf.String(), exitErr.ExitCode()
	}
	t.Fatalf("failed executing subprocess helper: %v", runErr)
	return "", "", -1
}

func captureStreams(t *testing.T, fn func()) (string, string) {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe stdout: %v", err)
	}
	errR, errW, perr := os.Pipe()
	if perr != nil {
		_ = outR.Close()
		_ = outW.Close()
		t.Fatalf("pipe stderr: %v", perr)
	}
	os.Stdout = outW
	os.Stderr = errW

	var outBuf, errBuf bytes.Buffer
	doneOut := make(chan struct{})
	doneErr := make(chan struct{})
	go func() {
		_, _ = io.Copy(&outBuf, outR)
		close(doneOut)
	}()
	go func() {
		_, _ = io.Copy(&errBuf, errR)
		close(doneErr)
	}()

	defer func() {
		os.Stdout = origOut
		os.Stderr = origErr
	}()
	fn()

	_ = outW.Close()
	_ = errW.Close()
	<-doneOut
	<-doneErr
	_ = outR.Close()
	_ = errR.Close()
	return outBuf.String(), errBuf.String()
}

func runMainInProcess(t *testing.T, cliArgs ...string) (string, string) {
	t.Helper()
	origArgs := os.Args
	defer func() { os.Args = origArgs }()
	os.Args = append([]string{"mpvhub-regtool"}, cliArgs...)
	return captureStreams(t, func() { main() })
}

func writeFileMust(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readFileMust(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

func writeCustomSignedIndex(t *testing.T, dir string, serial int64, genAt, expAt time.Time, priv ed25519.PrivateKey) {
	t.Helper()
	idx := registry.RegistryIndex{FormatVersion: 1, Serial: serial, GeneratedAt: genAt.Unix()}
	canon, err := json.Marshal(idx)
	if err != nil {
		t.Fatalf("marshal index: %v", err)
	}
	env, serr := registry.SignIndex(canon, serial, genAt, expAt, []registry.SignerKey{{KeyID: "k1", PrivateKey: priv}})
	if serr != nil {
		t.Fatalf("sign index: %v", serr)
	}
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	if _, werr := gzw.Write(canon); werr != nil {
		t.Fatalf("gzip write: %v", werr)
	}
	if cerr := gzw.Close(); cerr != nil {
		t.Fatalf("gzip close: %v", cerr)
	}
	writeFileMust(t, filepath.Join(dir, "index.v1.json.gz"), gzBuf.Bytes())
	sigRaw, _ := json.MarshalIndent(env, "", "  ")
	writeFileMust(t, filepath.Join(dir, "index.v1.sig.json"), sigRaw)
}

func sampleValidManifestYAML(allowEmptyArtifacts bool) string {
	artifacts := `artifacts:
  - os: any
    arch: any
    url: https://example.com/demo-1.0.0.tar.gz
    sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
    format: tar.gz
`
	if allowEmptyArtifacts {
		artifacts = "artifacts: []\n"
	}
	return `schemaVersion: 1
id: demo/sample-plugin
name: Sample Plugin
summary: Sample mpv script for regtool tests
category: script
version: 1.0.0
` + artifacts + `optionsSchema:
  - key: enabled
    label: Enable Plugin
    type: bool
    default: "yes"
`
}

func listTarGzEntries(t *testing.T, archivePath string) []string {
	t.Helper()
	f, err := os.Open(archivePath)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = f.Close() }()
	gzr, gerr := gzip.NewReader(f)
	if gerr != nil {
		t.Fatalf("gzip reader: %v", gerr)
	}
	defer func() { _ = gzr.Close() }()
	tr := tar.NewReader(gzr)
	var names []string
	for {
		hdr, terr := tr.Next()
		if errors.Is(terr, io.EOF) {
			break
		}
		if terr != nil {
			t.Fatalf("tar next: %v", terr)
		}
		names = append(names, hdr.Name)
	}
	return names
}

func TestMultiFlagAndUsage(t *testing.T) {
	var mf multiFlag
	if err := mf.Set("*.tmp"); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := mf.Set("docs"); err != nil {
		t.Fatalf("Set second failed: %v", err)
	}
	if got := mf.String(); got != "*.tmp,docs" {
		t.Fatalf("multiFlag.String() = %q, want %q", got, "*.tmp,docs")
	}

	_, stderr := captureStreams(t, usage)
	if !strings.Contains(stderr, "Usage: mpvhub-regtool") {
		t.Fatalf("usage() stderr = %q", stderr)
	}
}

func TestRunKeygen(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "keys")
	stdout, _ := runMainInProcess(t, "keygen", "--key-id=ci-2026", "--out-dir="+outDir)
	if !strings.Contains(stdout, "Generated Ed25519 keypair:") {
		t.Fatalf("unexpected keygen output: %s", stdout)
	}

	pubPath := filepath.Join(outDir, "ci-2026.pub.json")
	privPath := filepath.Join(outDir, "ci-2026.key.hex")

	pubRaw, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatalf("read pubkey: %v", err)
	}
	var tk registry.TrustedKey
	if uerr := json.Unmarshal(pubRaw, &tk); uerr != nil {
		t.Fatalf("unmarshal pubkey: %v", uerr)
	}
	if tk.KeyID != "ci-2026" {
		t.Fatalf("KeyID = %q, want ci-2026", tk.KeyID)
	}
	pubBytes, derr := hex.DecodeString(tk.PublicKeyHex)
	if derr != nil || len(pubBytes) != ed25519.PublicKeySize {
		t.Fatalf("invalid public key hex: len=%d err=%v", len(pubBytes), derr)
	}

	privRaw, rerr := os.ReadFile(privPath)
	if rerr != nil {
		t.Fatalf("read privkey: %v", rerr)
	}
	privBytes, pderr := hex.DecodeString(strings.TrimSpace(string(privRaw)))
	if pderr != nil || len(privBytes) != ed25519.PrivateKeySize {
		t.Fatalf("invalid private key hex: len=%d err=%v", len(privBytes), pderr)
	}
	derivedPub := ed25519.PrivateKey(privBytes).Public().(ed25519.PublicKey)
	if !bytes.Equal(derivedPub, pubBytes) {
		t.Fatal("derived public key does not match written pub.json")
	}
}

func TestRunPackDeterministicExcludesAndRiskReport(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "src")
	out1 := filepath.Join(t.TempDir(), "out", "demo-1.tar.gz")
	out2 := filepath.Join(t.TempDir(), "out", "demo-2.tar.gz")

	writeFileMust(t, filepath.Join(srcDir, "demo.lua"), []byte(
		"local opts = { enabled = true }\n"+
			"mp.options.read_options(opts, 'demo')\n"+
			"mp.set_property('vf', 'lavfi=[null]')\n"+
			"os.execute('echo hi')\n",
	))
	writeFileMust(t, filepath.Join(srcDir, "bin_helper"), []byte("\x7fELF\x02\x01\x01\x00dummy-elf"))
	writeFileMust(t, filepath.Join(srcDir, "native_mod.dll"), []byte("not-a-pe-just-dll-ext"))
	writeFileMust(t, filepath.Join(srcDir, ".mpvhubignore"), []byte("# comment\nignored.txt\nscratch/\n"))
	writeFileMust(t, filepath.Join(srcDir, "ignored.txt"), []byte("should be ignored"))
	writeFileMust(t, filepath.Join(srcDir, "scratch", "junk.lua"), []byte("os.execute('ignored')"))
	writeFileMust(t, filepath.Join(srcDir, "temp_skip.tmp"), []byte("excluded by flag"))
	writeFileMust(t, filepath.Join(srcDir, "manifest.yaml"), []byte(sampleValidManifestYAML(true)))

	stdout1, _ := runMainInProcess(
		t,
		"pack",
		"--src="+srcDir,
		"--out="+out1,
		"--prefix=scripts",
		"--os=linux",
		"--arch=amd64",
		"--exclude=*.tmp",
	)
	stdout2, _ := captureStreams(t, func() {
		runPack([]string{
			"--src=" + srcDir,
			"--out=" + out2,
			"--prefix=scripts",
			"--os=linux",
			"--arch=amd64",
			"--exclude=*.tmp",
		})
	})

	raw1, err := os.ReadFile(out1)
	if err != nil {
		t.Fatalf("read out1: %v", err)
	}
	raw2, rerr := os.ReadFile(out2)
	if rerr != nil {
		t.Fatalf("read out2: %v", rerr)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("pack output .tar.gz is not byte-for-byte deterministic")
	}

	var rep1, rep2 struct {
		Archive    string                `json:"archive"`
		SHA256     string                `json:"sha256"`
		Size       int64                 `json:"size"`
		RiskReport registry.RiskReport   `json:"riskReport"`
		Artifact   registry.ArtifactSpec `json:"artifact"`
	}
	if uerr := json.Unmarshal([]byte(stdout1), &rep1); uerr != nil {
		t.Fatalf("unmarshal pack json 1: %v\n%s", uerr, stdout1)
	}
	if uerr := json.Unmarshal([]byte(stdout2), &rep2); uerr != nil {
		t.Fatalf("unmarshal pack json 2: %v\n%s", uerr, stdout2)
	}
	if rep1.SHA256 == "" || rep1.SHA256 != rep2.SHA256 || rep1.Size != int64(len(raw1)) {
		t.Fatalf("unexpected deterministic hash/size: rep1=%+v rep2=%+v", rep1, rep2)
	}
	if rep1.Artifact.OS != "linux" || rep1.Artifact.Arch != "amd64" || rep1.Artifact.Format != "tar.gz" {
		t.Fatalf("unexpected artifact metadata: %+v", rep1.Artifact)
	}
	if len(rep1.Artifact.Executables) != 1 || rep1.Artifact.Executables[0] != "scripts/bin_helper" {
		t.Fatalf("unexpected executables: %+v", rep1.Artifact.Executables)
	}
	if len(rep1.Artifact.NativeLibs) != 1 || rep1.Artifact.NativeLibs[0] != "scripts/native_mod.dll" {
		t.Fatalf("unexpected nativeLibs: %+v", rep1.Artifact.NativeLibs)
	}
	if len(rep1.RiskReport.Warnings) == 0 || !strings.HasPrefix(rep1.RiskReport.Warnings[0].File, "scripts/") {
		t.Fatalf("expected prefixed warning, got: %+v", rep1.RiskReport.Warnings)
	}

	entries := listTarGzEntries(t, out1)
	entrySet := make(map[string]bool, len(entries))
	for _, e := range entries {
		entrySet[e] = true
	}
	for _, want := range []string{"scripts/demo.lua", "scripts/bin_helper", "scripts/native_mod.dll"} {
		if !entrySet[want] {
			t.Fatalf("missing archive entry %q in %v", want, entries)
		}
	}
	for _, banned := range []string{"scripts/ignored.txt", "scripts/scratch/junk.lua", "scripts/temp_skip.tmp", "scripts/manifest.yaml", "scripts/.mpvhubignore"} {
		if entrySet[banned] {
			t.Fatalf("excluded entry %q leaked into archive %v", banned, entries)
		}
	}
}

func TestRunLintValidFileAndPackageDir(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.yaml")
	writeFileMust(t, manifestPath, []byte(sampleValidManifestYAML(false)))

	stdout, _ := runMainInProcess(t, "lint", manifestPath)
	var fileRep map[string]any
	if err := json.Unmarshal([]byte(stdout), &fileRep); err != nil {
		t.Fatalf("unmarshal single-file lint output: %v\n%s", err, stdout)
	}
	if fileRep["ok"] != true || fileRep["packageId"] != "demo/sample-plugin" {
		t.Fatalf("unexpected single-file lint report: %+v", fileRep)
	}

	draftPath := filepath.Join(dir, "draft-manifest.yaml")
	writeFileMust(t, draftPath, []byte(sampleValidManifestYAML(true)))
	draftOut, _ := captureStreams(t, func() { runLint([]string{"--draft", draftPath}) })
	var draftRep map[string]any
	if err := json.Unmarshal([]byte(draftOut), &draftRep); err != nil {
		t.Fatalf("unmarshal draft lint output: %v", err)
	}
	if draftRep["ok"] != true {
		t.Fatalf("expected --draft lint ok=true, got %+v", draftRep)
	}

	pkgDir := filepath.Join(dir, "pkg")
	writeFileMust(t, filepath.Join(pkgDir, "manifest.yaml"), []byte(sampleValidManifestYAML(true)))
	writeFileMust(t, filepath.Join(pkgDir, "scripts", "myplug", "main.lua"), []byte(
		"local opts = {\n"+
			"  scale = 1.5,\n"+
			"  title = 'hello',\n"+
			"}\n"+
			"mp.options.read_options(opts, 'myplug')\n"+
			"mp.set_property('vf', 'vflip')\n",
	))
	writeFileMust(t, filepath.Join(pkgDir, "scripts", "helper.js"), []byte(
		"var cfg = {\n"+
			"  debug: false,\n"+
			"};\n"+
			"mp.options.read_options(cfg, 'helper');\n",
	))
	writeFileMust(t, filepath.Join(pkgDir, "LICENSE"), []byte("MIT"))
	writeFileMust(t, filepath.Join(pkgDir, ".mpvhubignore"), []byte("ignored_dir/\n"))
	writeFileMust(t, filepath.Join(pkgDir, "ignored_dir", "notes.txt"), []byte("ignored"))
	writeFileMust(t, filepath.Join(pkgDir, "skipme.bak"), []byte("excluded"))

	dirOut, _ := captureStreams(t, func() {
		runLint([]string{"--draft", "--exclude=*.bak", pkgDir})
	})
	var dirRep struct {
		OK                 bool                      `json:"ok"`
		Manifest           string                    `json:"manifest"`
		PackageID          string                    `json:"packageId"`
		DiscoveredL1Fields []registry.ScriptOptField `json:"discoveredL1Fields"`
		RiskReport         registry.RiskReport       `json:"riskReport"`
	}
	if err := json.Unmarshal([]byte(dirOut), &dirRep); err != nil {
		t.Fatalf("unmarshal dir lint output: %v\n%s", err, dirOut)
	}
	if !dirRep.OK || dirRep.Manifest != "manifest.yaml" || dirRep.PackageID != "demo/sample-plugin" {
		t.Fatalf("unexpected dir lint report: %+v", dirRep)
	}
	if len(dirRep.DiscoveredL1Fields) < 2 {
		t.Fatalf("expected L1 fields from Lua+JS scripts, got %+v", dirRep.DiscoveredL1Fields)
	}

	// Verify manifest.json loading path as well.
	jsonPkgDir := filepath.Join(dir, "pkg-json")
	jsonManifest := `{
  "schemaVersion": 1,
  "id": "demo/json-plugin",
  "name": "JSON Plugin",
  "summary": "Loaded from manifest.json",
  "category": "script",
  "version": "1.2.3",
  "artifacts": []
}`
	writeFileMust(t, filepath.Join(jsonPkgDir, "manifest.json"), []byte(jsonManifest))
	writeFileMust(t, filepath.Join(jsonPkgDir, "scripts", "a.lua"), []byte("print('ok')\n"))
	jOut, _ := captureStreams(t, func() { runLint([]string{"--draft", jsonPkgDir}) })
	if !strings.Contains(jOut, `"manifest": "manifest.json"`) || !strings.Contains(jOut, `"ok": true`) {
		t.Fatalf("expected manifest.json lint ok, got: %s", jOut)
	}
}

func TestLintHelpersInvalidManifestDisallowedPathsAndAdminEntry(t *testing.T) {
	dir := t.TempDir()

	// Invalid single manifest (empty artifacts without draft).
	draftPath := filepath.Join(dir, "invalid.yaml")
	writeFileMust(t, draftPath, []byte(sampleValidManifestYAML(true)))
	rep := map[string]any{}
	errs := lintSingleManifestFile(draftPath, false, rep)
	if len(errs) == 0 {
		t.Fatal("expected validation error for empty artifacts when draft=false")
	}

	// loadDirLintManifest: malformed YAML, invalid manifest, and missing manifest.
	badYAMLDir := filepath.Join(dir, "bad-yaml")
	writeFileMust(t, filepath.Join(badYAMLDir, "manifest.yaml"), []byte("not: [valid: yaml\n  bad"))
	if pkg, lerrs := loadDirLintManifest(badYAMLDir, true, map[string]any{}); pkg != nil || len(lerrs) == 0 {
		t.Fatalf("expected malformed YAML error, got pkg=%v errs=%v", pkg, lerrs)
	}
	invalidDir := filepath.Join(dir, "invalid-dir")
	writeFileMust(t, filepath.Join(invalidDir, "manifest.yaml"), []byte(sampleValidManifestYAML(true)))
	if pkg, lerrs := loadDirLintManifest(invalidDir, false, map[string]any{}); pkg != nil || len(lerrs) == 0 {
		t.Fatalf("expected non-draft validation error, got pkg=%v errs=%v", pkg, lerrs)
	}
	emptyDir := filepath.Join(dir, "empty-dir")
	if err := os.MkdirAll(emptyDir, 0o750); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	if pkg, lerrs := loadDirLintManifest(emptyDir, true, map[string]any{}); pkg != nil || len(lerrs) != 0 {
		t.Fatalf("expected nil/nil for no-manifest dir, got pkg=%v errs=%v", pkg, lerrs)
	}

	// scanScriptL1Fields missing file returns nil.
	if got := scanScriptL1Fields(filepath.Join(dir, "missing.lua"), "scripts/missing.lua", ".lua"); got != nil {
		t.Fatalf("expected nil for missing file, got %+v", got)
	}

	// lintPackageDir with disallowed path + prefix handling.
	badLayoutDir := filepath.Join(dir, "bad-layout")
	writeFileMust(t, filepath.Join(badLayoutDir, "mpv.conf"), []byte("vo=gpu\n"))
	writeFileMust(t, filepath.Join(badLayoutDir, "scripts", "a.lua"), []byte("os.execute('x')\nmp.set_property('vf', 'vflip')\n"))
	layoutRep := map[string]any{}
	layoutErrs := lintPackageDir(badLayoutDir, true, "", nil, layoutRep)
	if len(layoutErrs) == 0 || !strings.Contains(layoutErrs[0], "disallowed package path") {
		t.Fatalf("expected disallowed package path error, got %v", layoutErrs)
	}

	prefixedDir := filepath.Join(dir, "prefixed")
	writeFileMust(t, filepath.Join(prefixedDir, "a.lua"), []byte("os.execute('x')\nmp.set_property('vf', 'vflip')\n"))
	prefRep := map[string]any{}
	if prefErrs := lintPackageDir(prefixedDir, true, "scripts", nil, prefRep); len(prefErrs) != 0 {
		t.Fatalf("expected prefixed lint to succeed, got %v", prefErrs)
	}
	rr, ok := prefRep["riskReport"].(registry.RiskReport)
	if !ok || len(rr.Findings) == 0 || !strings.HasPrefix(rr.Findings[0].File, "scripts/") {
		t.Fatalf("expected prefixed findings, got %+v", prefRep["riskReport"])
	}
	if len(rr.Warnings) == 0 || !strings.HasPrefix(rr.Warnings[0].File, "scripts/") {
		t.Fatalf("expected prefixed warnings, got %+v", rr.Warnings)
	}

	// validateLintAdminEntry: nil, python, and binary branches.
	if got := validateLintAdminEntry(nil, false, nil, registry.RiskReport{}); got != nil {
		t.Fatalf("expected nil for nil manifest, got %v", got)
	}

	pyPkg := &registry.PackageManifest{
		Extension: &registry.ExtensionSpec{
			Protocol:   "ext-v1",
			AdminEntry: &registry.AdminEntrySpec{Kind: "python", Path: "scripts/admin.py"},
		},
	}
	if pyErrs := validateLintAdminEntry(pyPkg, false, map[string]bool{}, registry.RiskReport{}); len(pyErrs) != 2 {
		t.Fatalf("expected 2 python adminEntry errors (missing file + missing subprocess), got %v", pyErrs)
	}
	if pyErrs := validateLintAdminEntry(pyPkg, false, map[string]bool{"scripts/admin.py": true}, registry.RiskReport{HasSubprocess: true}); len(pyErrs) != 0 {
		t.Fatalf("expected valid python adminEntry, got %v", pyErrs)
	}

	binPkg := &registry.PackageManifest{
		Extension: &registry.ExtensionSpec{
			Protocol:   "ext-v1",
			AdminEntry: &registry.AdminEntrySpec{Kind: "binary", Path: "scripts/ext-bin"},
		},
	}
	if binErrs := validateLintAdminEntry(binPkg, true, map[string]bool{}, registry.RiskReport{}); len(binErrs) != 0 {
		t.Fatalf("expected draft=true to skip binary adminEntry checks, got %v", binErrs)
	}
	if binErrs := validateLintAdminEntry(binPkg, false, map[string]bool{}, registry.RiskReport{}); len(binErrs) != 2 {
		t.Fatalf("expected 2 binary adminEntry errors (missing file + no compiled-binary finding), got %v", binErrs)
	}
	okBinRep := registry.RiskReport{
		Findings: []registry.RiskFinding{{File: "scripts/ext-bin.exe", Rule: "compiled-binary"}},
	}
	if binErrs := validateLintAdminEntry(binPkg, false, map[string]bool{"scripts/ext-bin.exe": true}, okBinRep); len(binErrs) != 0 {
		t.Fatalf("expected valid .exe binary adminEntry, got %v", binErrs)
	}
}

func TestRunScanDirectoryAndArchive(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "scan-src")
	writeFileMust(t, filepath.Join(srcDir, "net.lua"), []byte(
		"local http = require('socket.http')\n"+
			"os.execute('echo hi')\n"+
			"mp.set_property('vf', 'scale=640:480')\n",
	))
	writeFileMust(t, filepath.Join(srcDir, "ignored.lua"), []byte("loadstring('return 1')()\n"))

	dirOut, _ := runMainInProcess(t, "scan", "--prefix=scripts", "--exclude=ignored.lua", srcDir)
	var dirRep registry.RiskReport
	if err := json.Unmarshal([]byte(dirOut), &dirRep); err != nil {
		t.Fatalf("unmarshal dir scan: %v\n%s", err, dirOut)
	}
	if !dirRep.HasSubprocess || len(dirRep.Findings) < 2 || len(dirRep.Warnings) == 0 {
		t.Fatalf("unexpected dir scan report: %+v", dirRep)
	}
	if !strings.HasPrefix(dirRep.Findings[0].File, "scripts/") || !strings.HasPrefix(dirRep.Warnings[0].File, "scripts/") {
		t.Fatalf("expected scripts/ prefix on findings & warnings: %+v", dirRep)
	}
	for _, capName := range dirRep.Capabilities {
		if capName == "dynamic-code" {
			t.Fatalf("excluded ignored.lua should not contribute dynamic-code: %+v", dirRep)
		}
	}

	// Pack into a .tar.gz and scan the archive file directly.
	archivePath := filepath.Join(t.TempDir(), "pkg.tar.gz")
	if _, _, err := registry.PackDeterministicTarGzWithOptions(srcDir, archivePath, registry.PackOptions{
		Prefix:   "scripts",
		Excludes: []string{"ignored.lua"},
	}); err != nil {
		t.Fatalf("pack archive for scan: %v", err)
	}
	archOut, _ := captureStreams(t, func() { runScan([]string{archivePath}) })
	var archRep registry.RiskReport
	if err := json.Unmarshal([]byte(archOut), &archRep); err != nil {
		t.Fatalf("unmarshal archive scan: %v\n%s", err, archOut)
	}
	if !archRep.HasSubprocess || len(archRep.Findings) < 2 {
		t.Fatalf("unexpected archive scan report: %+v", archRep)
	}
}

func buildSignedIndexFixture(t *testing.T) (keyDir, outDir, pub1Path, pub2Hex string, priv1 ed25519.PrivateKey) {
	t.Helper()
	baseDir := t.TempDir()
	keyDir = filepath.Join(baseDir, "keys")
	outDir = filepath.Join(baseDir, "index-out")

	captureStreams(t, func() { runKeygen([]string{"--key-id=k1", "--out-dir=" + keyDir}) })
	captureStreams(t, func() { runKeygen([]string{"--key-id=k2", "--out-dir=" + keyDir}) })

	pub1Path = filepath.Join(keyDir, "k1.pub.json")
	priv1Path := filepath.Join(keyDir, "k1.key.hex")
	pub2Path := filepath.Join(keyDir, "k2.pub.json")
	priv2Path := filepath.Join(keyDir, "k2.key.hex")

	priv1Bytes, derr := hex.DecodeString(strings.TrimSpace(string(readFileMust(t, priv1Path))))
	if derr != nil {
		t.Fatalf("decode priv1: %v", derr)
	}
	priv1 = ed25519.PrivateKey(priv1Bytes)

	priv2Raw := readFileMust(t, priv2Path)
	var tk2 registry.TrustedKey
	if uerr := json.Unmarshal(readFileMust(t, pub2Path), &tk2); uerr != nil {
		t.Fatalf("unmarshal pub2: %v", uerr)
	}
	pub2Hex = tk2.PublicKeyHex

	rawIdx := registry.RegistryIndex{
		FormatVersion: 1,
		Packages: []registry.PackageManifest{
			{
				SchemaVersion: 1,
				ID:            "demo/sample",
				Name:          "Sample",
				Summary:       "Sample pkg",
				Category:      "script",
				Version:       "1.0.0",
				Artifacts: []registry.ArtifactSpec{
					{
						OS:     "any",
						Arch:   "any",
						URL:    "https://example.com/sample.tar.gz",
						SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
						Format: "tar.gz",
					},
				},
			},
		},
		Recipes: []registry.RecipeSpec{
			{
				SchemaVersion: 1,
				ID:            "starter",
				Name:          "Starter",
				Description:   "Starter recipe",
				Packages:      []string{"demo/sample"},
			},
		},
	}
	inPath := filepath.Join(baseDir, "raw-index.json")
	rawBytes, merr := json.Marshal(rawIdx)
	if merr != nil {
		t.Fatalf("marshal raw index: %v", merr)
	}
	writeFileMust(t, inPath, rawBytes)

	buildOut, _ := runMainInProcess(
		t,
		"build-index",
		"--input="+inPath,
		"--out-dir="+outDir,
		"--serial=5",
		"--ttl-days=21",
		"--key=k1:"+priv1Path,
		"--key=k2:"+strings.TrimSpace(string(priv2Raw)),
	)
	if !strings.Contains(buildOut, "Signed index built:") || !strings.Contains(buildOut, "2 signatures") {
		t.Fatalf("unexpected build-index output: %s", buildOut)
	}
	return keyDir, outDir, pub1Path, pub2Hex, priv1
}

func TestRunBuildIndexAndVerifySuccessAndExpired(t *testing.T) {
	_, outDir, pub1Path, pub2Hex, priv1 := buildSignedIndexFixture(t)

	// Verify via pub.json file path.
	vOut1, _ := runMainInProcess(t, "verify", "--dir="+outDir, "--min-serial=5", "--pubkey="+pub1Path)
	if !strings.Contains(vOut1, "OK: verified serial=5 keyId=k1 packages=1 recipes=1 expired=false") {
		t.Fatalf("unexpected verify output with pub.json: %s", vOut1)
	}

	// Verify via inline keyId:hex format.
	vOut2, _ := captureStreams(t, func() {
		runVerify([]string{"--dir=" + outDir, "--min-serial=1", "--pubkey=k2:" + pub2Hex})
	})
	if !strings.Contains(vOut2, "OK: verified serial=5 keyId=k2 packages=1 recipes=1 expired=false") {
		t.Fatalf("unexpected verify output with keyId:hex: %s", vOut2)
	}

	// Build a genuinely past-expired signed index (generated 48h ago, expired 1h ago) and verify expired=true.
	expDir := filepath.Join(t.TempDir(), "expired-index")
	now := time.Now().UTC()
	writeCustomSignedIndex(t, expDir, 7, now.Add(-48*time.Hour), now.Add(-1*time.Hour), priv1)

	vOutExp, _ := captureStreams(t, func() {
		runVerify([]string{"--dir=" + expDir, "--min-serial=7", "--pubkey=" + pub1Path})
	})
	if !strings.Contains(vOutExp, "expired=true") {
		t.Fatalf("expected expired=true in verify output, got: %s", vOutExp)
	}
}

func TestRegtoolCLIFailurePaths(t *testing.T) {
	keyDir, outDir, pub1Path, _, priv1 := buildSignedIndexFixture(t)

	// 1. Missing args and unknown subcommand -> exit 2.
	_, stderr, code := runSubprocessCLI(t)
	if code != 2 || !strings.Contains(stderr, "Usage: mpvhub-regtool") {
		t.Fatalf("no-args: code=%d stderr=%q", code, stderr)
	}
	_, stderr, code = runSubprocessCLI(t, "unknown-cmd")
	if code != 2 || !strings.Contains(stderr, "unknown subcommand") {
		t.Fatalf("unknown subcommand: code=%d stderr=%q", code, stderr)
	}

	// 2. lint invalid manifest -> exit 1 with JSON ok:false.
	badManifest := filepath.Join(t.TempDir(), "bad.yaml")
	writeFileMust(t, badManifest, []byte(sampleValidManifestYAML(true)))
	stdout, _, code := runSubprocessCLI(t, "lint", badManifest)
	if code != 1 || !strings.Contains(stdout, `"ok": false`) {
		t.Fatalf("lint invalid manifest: code=%d stdout=%q", code, stdout)
	}

	// 3. verify min-serial rollback rejection -> exit 1.
	_, stderr, code = runSubprocessCLI(t, "verify", "--dir="+outDir, "--min-serial=6", "--pubkey="+pub1Path)
	if code != 1 || !strings.Contains(strings.ToLower(stderr), "rollback") {
		t.Fatalf("verify rollback: code=%d stderr=%q", code, stderr)
	}

	// 4. verify tampered archive -> exit 1.
	tamperArchDir := filepath.Join(t.TempDir(), "tamper-arch")
	gzOrig := readFileMust(t, filepath.Join(outDir, "index.v1.json.gz"))
	sigOrig := readFileMust(t, filepath.Join(outDir, "index.v1.sig.json"))
	tampered := append([]byte(nil), gzOrig...)
	tampered[len(tampered)-1] ^= 0xff
	writeFileMust(t, filepath.Join(tamperArchDir, "index.v1.json.gz"), tampered)
	writeFileMust(t, filepath.Join(tamperArchDir, "index.v1.sig.json"), sigOrig)
	_, stderr, code = runSubprocessCLI(t, "verify", "--dir="+tamperArchDir, "--pubkey="+pub1Path)
	if code != 1 {
		t.Fatalf("tampered archive should fail: code=%d stderr=%q", code, stderr)
	}

	// 5. verify tampered signature -> exit 1.
	tamperSigDir := filepath.Join(t.TempDir(), "tamper-sig")
	writeFileMust(t, filepath.Join(tamperSigDir, "index.v1.json.gz"), gzOrig)
	var env registry.SignatureEnvelope
	if uerr := json.Unmarshal(sigOrig, &env); uerr != nil {
		t.Fatalf("unmarshal sig: %v", uerr)
	}
	env.Signatures[0].Sig = strings.Repeat("00", ed25519.SignatureSize)
	env.Signatures = env.Signatures[:1]
	badSigRaw, _ := json.MarshalIndent(env, "", "  ")
	writeFileMust(t, filepath.Join(tamperSigDir, "index.v1.sig.json"), badSigRaw)
	_, stderr, code = runSubprocessCLI(t, "verify", "--dir="+tamperSigDir, "--pubkey="+pub1Path)
	if code != 1 || !strings.Contains(strings.ToLower(stderr), "signature") {
		t.Fatalf("tampered sig: code=%d stderr=%q", code, stderr)
	}

	// 6. verify expired trusted key (NotAfter in past) & invalid TTL (expiresAt <= generatedAt) -> exit 1.
	var expiredTK registry.TrustedKey
	if uerr := json.Unmarshal(readFileMust(t, pub1Path), &expiredTK); uerr != nil {
		t.Fatalf("unmarshal pub1: %v", uerr)
	}
	expiredTK.NotAfter = time.Now().UTC().Add(-24 * time.Hour).Unix()
	expiredPubPath := filepath.Join(keyDir, "k1-expired.pub.json")
	expiredPubRaw, _ := json.MarshalIndent(expiredTK, "", "  ")
	writeFileMust(t, expiredPubPath, expiredPubRaw)
	_, stderr, code = runSubprocessCLI(t, "verify", "--dir="+outDir, "--pubkey="+expiredPubPath)
	if code != 1 || !strings.Contains(strings.ToLower(stderr), "signature") {
		t.Fatalf("expired key should fail verification: code=%d stderr=%q", code, stderr)
	}

	zeroTTLDir := filepath.Join(t.TempDir(), "zero-ttl")
	now := time.Now().UTC()
	writeCustomSignedIndex(t, zeroTTLDir, 9, now, now, priv1)
	_, stderr, code = runSubprocessCLI(t, "verify", "--dir="+zeroTTLDir, "--pubkey="+pub1Path)
	if code != 1 || !strings.Contains(strings.ToLower(stderr), "timestamp") {
		t.Fatalf("zero-TTL expired index should fail: code=%d stderr=%q", code, stderr)
	}

	// 7. pack missing required flags & build-index missing flags -> exit 1.
	_, stderr, code = runSubprocessCLI(t, "pack")
	if code != 1 || !strings.Contains(stderr, "--src and --out are required") {
		t.Fatalf("pack missing flags: code=%d stderr=%q", code, stderr)
	}
	_, stderr, code = runSubprocessCLI(t, "build-index")
	if code != 1 || !strings.Contains(stderr, "--input and at least one --key are required") {
		t.Fatalf("build-index missing flags: code=%d stderr=%q", code, stderr)
	}
}
