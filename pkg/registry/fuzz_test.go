package registry

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

type tarSeedEntry struct {
	name     string
	body     string
	typeflag byte
	linkname string
}

func buildSeedTarGz(entries ...tarSeedEntry) []byte {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o644,
			Size:     int64(len(e.body)),
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if tf != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err == nil && tf == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	_ = gzw.Close()
	return buf.Bytes()
}

type zipSeedEntry struct {
	name string
	body string
	mode fs.FileMode
}

func buildSeedZip(entries ...zipSeedEntry) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		fh := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			fh.SetMode(e.mode)
		} else {
			fh.SetMode(0o644)
		}
		if w, err := zw.CreateHeader(fh); err == nil {
			_, _ = w.Write([]byte(e.body))
		}
	}
	_ = zw.Close()
	return buf.Bytes()
}

func assertExtractionInvariants(t *testing.T, parentDir, destDir, archiveBase string, files []ExtractedFile) {
	t.Helper()
	if len(files) > MaxArchiveEntries {
		t.Fatalf("extracted %d files > MaxArchiveEntries %d", len(files), MaxArchiveEntries)
	}
	var total int64
	seen := make(map[string]bool, len(files))
	for _, ef := range files {
		if ef.RelPath == "" || hasControlChar(ef.RelPath) || strings.Contains(ef.RelPath, "\\") || strings.Contains(ef.RelPath, ":") {
			t.Fatalf("unsafe RelPath returned: %q", ef.RelPath)
		}
		if strings.HasPrefix(ef.RelPath, "/") || ef.RelPath == ".." || strings.HasPrefix(ef.RelPath, "../") {
			t.Fatalf("traversal RelPath returned: %q", ef.RelPath)
		}
		low := strings.ToLower(ef.RelPath)
		if seen[low] {
			t.Fatalf("duplicate case-folded extracted file: %q", ef.RelPath)
		}
		seen[low] = true
		total += ef.Size

		dst := filepath.Join(destDir, filepath.FromSlash(ef.RelPath))
		rel, err := filepath.Rel(destDir, dst)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
			t.Fatalf("extracted path %q escapes destDir %q (rel=%q err=%v)", dst, destDir, rel, err)
		}
		gotHash, herr := HashFileSHA256(dst)
		if herr != nil || gotHash != ef.SHA256 {
			t.Fatalf("extracted file %q hash mismatch: got=%s want=%s err=%v", ef.RelPath, gotHash, ef.SHA256, herr)
		}
	}
	if total > MaxArchiveUnpackedBytes {
		t.Fatalf("extracted %d bytes > MaxArchiveUnpackedBytes", total)
	}

	// Verify nothing was created outside destDir inside parentDir.
	parentEntries, err := os.ReadDir(parentDir)
	if err != nil {
		t.Fatalf("readdir parent: %v", err)
	}
	for _, pe := range parentEntries {
		if pe.Name() != archiveBase && pe.Name() != filepath.Base(destDir) {
			t.Fatalf("unexpected write outside extract root: %q", pe.Name())
		}
	}

	// Verify no symlinks exist inside destDir.
	_ = filepath.WalkDir(destDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.Type()&os.ModeSymlink != 0 {
			t.Fatalf("symlink written inside destDir: %s", p)
		}
		return nil
	})
}

func FuzzExtractTarGz(f *testing.F) {
	f.Add(buildSeedTarGz(tarSeedEntry{name: "scripts/a.lua", body: "print(1)\n"}, tarSeedEntry{name: "LICENSE", body: "MIT"}))
	f.Add(buildSeedTarGz(tarSeedEntry{name: "../escape.lua", body: "evil"}))
	f.Add(buildSeedTarGz(tarSeedEntry{name: "/etc/passwd", body: "root"}))
	f.Add(buildSeedTarGz(tarSeedEntry{name: "scripts/link.lua", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}))
	f.Add(buildSeedTarGz(tarSeedEntry{name: "scripts/CON.lua", body: "x"}))
	f.Add(buildSeedTarGz(tarSeedEntry{name: "scripts/a.lua:ads", body: "x"}))
	f.Add(buildSeedTarGz(tarSeedEntry{name: "scripts/A.lua", body: "1"}, tarSeedEntry{name: "scripts/a.lua", body: "2"}))
	f.Add([]byte("not-a-gzip"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64*1024 {
			return
		}
		parent := t.TempDir()
		archPath := filepath.Join(parent, "in.tar.gz")
		destDir := filepath.Join(parent, "out")
		if err := os.WriteFile(archPath, data, 0o644); err != nil {
			return
		}
		if err := os.MkdirAll(destDir, 0o700); err != nil {
			return
		}
		files, err := extractTarGz(archPath, destDir, nil)
		if err == nil {
			assertExtractionInvariants(t, parent, destDir, "in.tar.gz", files)
		} else {
			// Even on error, nothing may be written outside destDir.
			parentEntries, rerr := os.ReadDir(parent)
			if rerr == nil {
				for _, pe := range parentEntries {
					if pe.Name() != "in.tar.gz" && pe.Name() != "out" {
						t.Fatalf("error path wrote outside extract root: %q", pe.Name())
					}
				}
			}
		}
	})
}

func FuzzExtractZip(f *testing.F) {
	f.Add(buildSeedZip(zipSeedEntry{name: "scripts/a.lua", body: "print(1)\n"}, zipSeedEntry{name: "shaders/x.glsl", body: "//!HOOK MAIN\n"}))
	f.Add(buildSeedZip(zipSeedEntry{name: "../../evil.lua", body: "evil"}))
	f.Add(buildSeedZip(zipSeedEntry{name: `..\evil.lua`, body: "evil"}))
	f.Add(buildSeedZip(zipSeedEntry{name: "scripts/sym", body: "/etc/passwd", mode: os.ModeSymlink | 0o777}))
	f.Add(buildSeedZip(zipSeedEntry{name: "scripts/NUL.txt", body: "x"}))
	f.Add(buildSeedZip(zipSeedEntry{name: "scripts/foo.", body: "x"}))
	f.Add(buildSeedZip(zipSeedEntry{name: "scripts/foo:bar", body: "x"}))
	f.Add(buildSeedZip(zipSeedEntry{name: "scripts/Foo.lua", body: "1"}, zipSeedEntry{name: "scripts/foo.lua", body: "2"}))
	f.Add([]byte("PK\x03\x04corrupt"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64*1024 {
			return
		}
		parent := t.TempDir()
		archPath := filepath.Join(parent, "in.zip")
		destDir := filepath.Join(parent, "out")
		if err := os.WriteFile(archPath, data, 0o644); err != nil {
			return
		}
		if err := os.MkdirAll(destDir, 0o700); err != nil {
			return
		}
		files, err := extractZip(archPath, destDir, nil)
		if err == nil {
			assertExtractionInvariants(t, parent, destDir, "in.zip", files)
		} else {
			parentEntries, rerr := os.ReadDir(parent)
			if rerr == nil {
				for _, pe := range parentEntries {
					if pe.Name() != "in.zip" && pe.Name() != "out" {
						t.Fatalf("error path wrote outside extract root: %q", pe.Name())
					}
				}
			}
		}
	})
}

func FuzzParseSemVer(f *testing.F) {
	for _, seed := range []string{
		"1.2.3",
		"0.0.20260416+abcdef1",
		"0.0.0+deadbeef",
		"0.0.0+0",
		"1.0.0-alpha.1+build.42",
		"v1.2.3",
		"01.2.3",
		"1.2.3-01",
		"1.2.3-alpha..1",
		"999999999999999999999999.0.0",
		"0.0.0",
		"",
		"1.2",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		_, _ = ExtractLooseSemVer(raw)
		trimmed := strings.TrimSpace(raw)
		isZeroBuild := strings.HasPrefix(trimmed, "0.0.0+")

		if isZeroBuild && !IsDisallowedSnapshotVersion(raw) {
			t.Fatalf("IsDisallowedSnapshotVersion(%q) = false, want true", raw)
		}
		if isZeroBuild {
			pm := PackageManifest{
				SchemaVersion: 1,
				ID:            "demo/pkg",
				Name:          "Demo",
				Summary:       "Demo",
				Category:      "script",
				Version:       raw,
			}
			if err := ValidatePackageManifest(pm); err == nil {
				t.Fatalf("ValidatePackageManifest accepted disallowed snapshot version %q", raw)
			}
			if _, err := ParseDepConstraint("demo/pkg >="+trimmed, false); err == nil {
				t.Fatalf("ParseDepConstraint accepted disallowed 0.0.0+ version %q", raw)
			}
		}

		sv, err := ParseSemVer(raw)
		if err != nil {
			return
		}
		if sv.Major < 0 || sv.Minor < 0 || sv.Patch < 0 {
			t.Fatalf("negative SemVer component in %q: %+v", raw, sv)
		}
		if cmp := CompareSemVerStruct(sv, sv); cmp != 0 {
			t.Fatalf("non-reflexive CompareSemVerStruct(%q) = %d", raw, cmp)
		}
		alt := sv
		alt.Build = "different-build-metadata"
		if cmp := CompareSemVerStruct(sv, alt); cmp != 0 {
			t.Fatalf("build metadata altered precedence for %q: cmp=%d", raw, cmp)
		}
		if cmp, cerr := CompareSemVer(raw, raw); cerr != nil || cmp != 0 {
			t.Fatalf("CompareSemVer(%q, %q) = %d, %v", raw, raw, cmp, cerr)
		}
	})
}

func FuzzParseDepConstraint(f *testing.F) {
	f.Add("slot:osc", true)
	f.Add("slot:osc", false)
	f.Add("slot:osc >=1.0.0", true)
	f.Add("slot:custom.foo", true)
	f.Add("mpvhub/uosc >=5.0.0 <6.0.0", true)
	f.Add("mpvhub/uosc>=1.2.3", false)
	f.Add("mpvhub/uosc ^1.2.3", false)
	f.Add("mpvhub/uosc ~0.1.2", true)
	f.Add("mpvhub/uosc >=0.0.0+deadbeef", false)
	f.Add("mpvhub/uosc >=1.0.0,<=2.0.0", false)
	f.Add("INVALID/PKG >=1.0.0", true)
	f.Add("", true)

	f.Fuzz(func(t *testing.T, raw string, allowSlot bool) {
		c, err := ParseDepConstraint(raw, allowSlot)
		trimmed := strings.TrimSpace(raw)
		if !allowSlot && strings.HasPrefix(trimmed, "slot:") && err == nil {
			t.Fatalf("ParseDepConstraint(%q, false) accepted virtual slot", raw)
		}
		if err != nil {
			return
		}
		if c.IsSlot {
			if !allowSlot || len(c.Comparators) != 0 {
				t.Fatalf("invalid slot constraint parsed: %+v", c)
			}
			if verr := ValidateSlot(c.Slot); verr != nil {
				t.Fatalf("parsed slot %q failed ValidateSlot: %v", c.Slot, verr)
			}
		} else {
			if !reValidPkgID.MatchString(c.PackageID) {
				t.Fatalf("parsed invalid PackageID %q from %q", c.PackageID, raw)
			}
			for _, comp := range c.Comparators {
				verPart := strings.TrimLeft(comp.Raw, "><=^~")
				if IsDisallowedSnapshotVersion(verPart) {
					t.Fatalf("ParseDepConstraint accepted 0.0.0+build comparator %q in %q", comp.Raw, raw)
				}
			}
		}
		_ = c.RangeString()
		_, _ = c.MatchesVersion("1.2.3")
	})
}

func FuzzValidateOptionMap(f *testing.F) {
	seeds := [][2]string{
		{"vo", "gpu-next"},
		{"script", "evil.lua"},
		{"scripts-append", "evil.lua"},
		{"vf", "vapoursynth=evil.vpy"},
		{"vf-append", "VapourSynth=file.vpy"},
		{"vf-add", "lavfi=[scale=1280:720]"},
		{"ytdl-raw-options-append", "exec=calc"},
		{"ytdl-path", "/tmp/evil"},
		{"input-ipc-server", "/tmp/p"},
		{"glsl-shaders-append", "a.glsl"},
		{"include", "/etc/passwd"},
		{"profile-cond", "os.execute('id')"},
		{"no-load-scripts", "yes"},
		{"volume", "80\nscript=evil.lua"},
		{"stream-lavf-o-set", "foo=bar"},
		{"audio-file-auto", "fuzzy"},
	}
	for _, s := range seeds {
		f.Add(s[0], s[1])
	}

	mustBlock := map[string]bool{
		"script": true, "scripts": true, "scripts-append": true, "include": true,
		"profile-cond": true, "ytdl-raw-options": true, "ytdl-path": true,
		"input-ipc-server": true, "glsl-shaders-append": true, "load-scripts": true,
	}

	f.Fuzz(func(t *testing.T, k, v string) {
		err := validateOptionMap("fuzz", map[string]string{k: v})
		if err != nil {
			return
		}
		if hasControlChar(k) || hasControlChar(v) {
			t.Fatalf("validateOptionMap accepted control chars in key=%q val=%q", k, v)
		}
		if !reValidPatchKey.MatchString(k) || IsDisallowedPatchKey(k) || mustBlock[strings.ToLower(k)] {
			t.Fatalf("validateOptionMap accepted disallowed key %q", k)
		}
		kNorm := stripMpvListOptionSuffix(strings.TrimPrefix(strings.TrimPrefix(strings.ReplaceAll(strings.ToLower(k), "_", "-"), "--"), "no-"))
		if kNorm == "vf" && strings.Contains(strings.ToLower(v), "vapoursynth") {
			t.Fatalf("vapoursynth bypass in validateOptionMap: key=%q val=%q", k, v)
		}
	})
}

func FuzzValidateInputBindingCommand(f *testing.F) {
	for _, seed := range []string{
		"script-binding uosc/menu",
		"no-osd cycle pause",
		"run /bin/sh -c id",
		"no-osd async run calc.exe",
		"show-text hi; subprocess foo",
		"set vf vapoursynth=evil.vpy",
		"change-list vf append vapoursynth=evil.vpy",
		"vf-append VapourSynth=evil.vpy",
		"cycle-values !reverse vf vapoursynth=a.vpy",
		"set options/script evil.lua",
		"set file-local-options/ytdl-path /tmp/x",
		"load-script /tmp/a.lua",
		"load-config-file /tmp/a.conf",
		"keybind a run id",
		"define-section s 'a run id'",
		"screenshot-to-file /tmp/x.png",
		"dump-cache 0 1 /tmp/x",
		`"run" calc`,
		`set "vf" "vapoursynth=a.vpy"`,
		"",
	} {
		f.Add(seed)
	}

	forbiddenVerbs := map[string]bool{
		"run": true, "subprocess": true, "load-script": true,
		"load-config-file": true, "load-input-conf": true, "keybind": true,
		"define-section": true, "dump-cache": true, "ab-loop-dump-cache": true,
		"screenshot-to-file": true,
	}

	f.Fuzz(func(t *testing.T, cmd string) {
		_ = validateInputBinding("fuzz", mpvconf.InputBinding{Key: "a", Command: cmd}, false)
		err := validateInputBindingCommand("fuzz", cmd)
		if err != nil {
			return
		}
		for _, sub := range strings.Split(cmd, ";") {
			tokens := strings.Fields(strings.TrimSpace(sub))
			i := 0
			for i < len(tokens) && mpvCommandPrefixes[strings.ToLower(tokens[i])] {
				i++
			}
			if i >= len(tokens) {
				continue
			}
			verb := strings.ReplaceAll(strings.ToLower(strings.Trim(tokens[i], `"'`)), "_", "-")
			if forbiddenVerbs[verb] {
				t.Fatalf("validateInputBindingCommand accepted forbidden verb %q in %q", verb, cmd)
			}
			switch verb {
			case "vf", "vf-append", "vf-add", "vf-pre", "vf-set", "vf-toggle":
				if strings.Contains(strings.ToLower(strings.Join(tokens[i+1:], " ")), "vapoursynth") {
					t.Fatalf("vapoursynth bypass in validateInputBindingCommand: %q", cmd)
				}
			}
		}
	})
}

func FuzzStripBlockCommentsAndScan(f *testing.F) {
	f.Add(".lua", "--[[ comment ]]\nos.execute('id')")
	f.Add(".lua", "local s = '--[['\nos.execute('id')")
	f.Add(".lua", "--[=[ unclosed comment\nos.execute('id')")
	f.Add(".lua", "local x = [=[ --[[ not a comment ]=] .. io.popen('ls')")
	f.Add(".js", "/* block */\nvar r = /\\/\\*/; mp.command('run ls');")
	f.Add(".js", "const s = `hello ${ /* c */ eval('1') }`;")
	f.Add(".py", "\"\"\"triple # not comment\"\"\"\nimport subprocess\n# eval('no')")
	f.Add(".sh", "echo '# not comment'\ncurl https://example.com")
	f.Add(".ps1", "<# block #>\nInvoke-WebRequest https://example.com")
	f.Add(".txt", "plain text")

	exts := []string{".lua", ".js", ".mjs", ".py", ".sh", ".ps1", ".txt"}

	f.Fuzz(func(t *testing.T, ext, src string) {
		if len(src) > 32*1024 {
			return
		}
		if ext == "" {
			ext = exts[len(src)%len(exts)]
		}
		norm := strings.ReplaceAll(src, "\r\n", "\n")
		cleaned := stripBlockComments(norm, ext)
		if strings.Count(cleaned, "\n") != strings.Count(norm, "\n") {
			t.Fatalf("newline count drifted for ext=%q: in=%d out=%d", ext, strings.Count(norm, "\n"), strings.Count(cleaned, "\n"))
		}
		if !isScannableScriptExt(ext) {
			return
		}
		lineStarts := computeLineStarts(cleaned)
		maxLine := len(lineStarts)
		rep := RiskReport{}
		capSet := make(map[string]bool)
		scanScriptCapabilities("scripts/fuzz"+ext, cleaned, ext, lineStarts, &rep, capSet)
		if ext == ".lua" || ext == ".js" || ext == ".mjs" {
			scanScriptWarnings("scripts/fuzz"+ext, cleaned, lineStarts, &rep)
		}
		for _, fd := range rep.Findings {
			if fd.Line < 1 || fd.Line > maxLine {
				t.Fatalf("finding line %d out of bounds [1,%d]", fd.Line, maxLine)
			}
			if !ObjectiveCapabilities[fd.Capability] {
				t.Fatalf("unexpected capability %q", fd.Capability)
			}
		}
		for _, wn := range rep.Warnings {
			if wn.Line < 1 || wn.Line > maxLine {
				t.Fatalf("warning line %d out of bounds [1,%d]", wn.Line, maxLine)
			}
		}
	})
}

func makeRawShareCode(payload []byte) string {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	_, _ = gzw.Write(payload)
	_ = gzw.Close()
	return ShareCodePrefix + base64.RawURLEncoding.EncodeToString(buf.Bytes())
}

func FuzzDecodeShareCode(f *testing.F) {
	if valid, err := EncodeShareCode(ShareBundle{
		V:        1,
		Name:     "Anime",
		Packages: []string{"mpvhub/uosc"},
		Options:  map[string]string{"vo": "gpu-next"},
	}); err == nil {
		f.Add(valid)
	}
	f.Add(ShareCodePrefix + "!!!not-base64!!!")
	f.Add(ShareCodePrefix + base64.RawURLEncoding.EncodeToString([]byte("not-gzip")))
	f.Add(makeRawShareCode([]byte("{not-json")))
	f.Add(makeRawShareCode([]byte(`{"v":1,"options":{"script":"evil.lua"}}`)))
	f.Add(makeRawShareCode([]byte(`{"v":1,"options":{"vo":"image:outdir=/tmp"}}`)))
	f.Add(makeRawShareCode([]byte(`{"v":1,"packages":["../evil"]}`)))
	f.Add(makeRawShareCode([]byte(`{"v":1,"unknownField":123,"packages":["a/b"]}`)))
	f.Add(makeRawShareCode(bytes.Repeat([]byte("A"), MaxShareDecodedBytes+64)))
	f.Add("not-a-prefix")
	f.Add(strings.Repeat("a", MaxShareCodeChars+10))

	f.Fuzz(func(t *testing.T, code string) {
		bundle, err := DecodeShareCode(code)
		if err != nil {
			return
		}
		if bundle.V != 1 {
			t.Fatalf("DecodeShareCode returned version %d != 1", bundle.V)
		}
		if len(bundle.Packages) > MaxSharePackages || len(bundle.Options) > MaxShareOptions {
			t.Fatalf("DecodeShareCode exceeded limits: pkgs=%d opts=%d", len(bundle.Packages), len(bundle.Options))
		}
		if len(bundle.Packages) == 0 && len(bundle.Options) == 0 {
			t.Fatal("DecodeShareCode accepted empty bundle")
		}
		if verr := ValidateShareBundle(bundle); verr != nil {
			t.Fatalf("decoded bundle failed ValidateShareBundle: %v", verr)
		}
		for _, pid := range bundle.Packages {
			if !reValidPkgID.MatchString(pid) {
				t.Fatalf("decoded invalid package id %q", pid)
			}
		}
		for k, v := range bundle.Options {
			if IsDisallowedPatchKey(k) || IsSafeShareOption(k, v) != nil {
				t.Fatalf("decoded unsafe share option %q=%q", k, v)
			}
		}
		_ = bundle.ToRecipeSpec()
		if reEncoded, rerr := EncodeShareCode(bundle); rerr == nil {
			if _, derr := DecodeShareCode(reEncoded); derr != nil {
				t.Fatalf("re-encoded share code failed DecodeShareCode: %v", derr)
			}
		}
	})
}
