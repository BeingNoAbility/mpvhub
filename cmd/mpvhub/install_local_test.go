package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

func TestMergeLocalArtifactMetadataPreservesExecutableWithPreexistingArtifacts(t *testing.T) {
	// 1. Fresh draft manifest with empty artifacts
	fresh := registry.PackageManifest{ID: "dev/demo", Version: "1.0.0"}
	mergeLocalArtifactMetadata(&fresh, "windows", "amd64", []string{"scripts/demo/bin.exe"}, []string{"scripts/demo/lib.dll"})
	art, err := registry.SelectArtifact(fresh, "windows", "amd64")
	if err != nil {
		t.Fatalf("fresh SelectArtifact: %v", err)
	}
	if !slices.Equal(art.Executables, []string{"scripts/demo/bin.exe"}) || !slices.Equal(art.NativeLibs, []string{"scripts/demo/lib.dll"}) {
		t.Fatalf("fresh artifact metadata mismatch: %+v", art)
	}

	// 2. Manifest with pre-existing any/any artifact lacking executables
	preAny := registry.PackageManifest{
		ID:      "dev/demo",
		Version: "1.0.0",
		Artifacts: []registry.ArtifactSpec{
			{OS: "any", Arch: "any", URL: "https://example.com/a.tar.gz", Format: "tar.gz"},
		},
	}
	mergeLocalArtifactMetadata(&preAny, "linux", "amd64", []string{"scripts/demo/helper"}, nil)
	artAny, err := registry.SelectArtifact(preAny, "linux", "amd64")
	if err != nil {
		t.Fatalf("preAny SelectArtifact: %v", err)
	}
	if !slices.Equal(artAny.Executables, []string{"scripts/demo/helper"}) {
		t.Fatalf("expected --executable preserved with pre-existing any/any artifact, got %+v", artAny)
	}

	// 3. Manifest with pre-existing exact OS/Arch artifact with existing executables & nativeLibs -> merge & deduplicate
	preExact := registry.PackageManifest{
		ID:      "dev/demo",
		Version: "1.0.0",
		Artifacts: []registry.ArtifactSpec{
			{
				OS:          "windows",
				Arch:        "amd64",
				URL:         "https://example.com/win.tar.gz",
				Format:      "tar.gz",
				Executables: []string{"scripts/demo/a.exe"},
				NativeLibs:  []string{"scripts/demo/x.dll"},
			},
		},
	}
	mergeLocalArtifactMetadata(&preExact, "windows", "amd64",
		[]string{"scripts/demo/a.exe", "scripts/demo/b.exe"},
		[]string{"scripts/demo/x.dll", "scripts/demo/y.dll"},
	)
	artExact, err := registry.SelectArtifact(preExact, "windows", "amd64")
	if err != nil {
		t.Fatalf("preExact SelectArtifact: %v", err)
	}
	if !slices.Equal(artExact.Executables, []string{"scripts/demo/a.exe", "scripts/demo/b.exe"}) {
		t.Fatalf("expected merged deduplicated executables, got %+v", artExact.Executables)
	}
	if !slices.Equal(artExact.NativeLibs, []string{"scripts/demo/x.dll", "scripts/demo/y.dll"}) {
		t.Fatalf("expected merged deduplicated nativeLibs, got %+v", artExact.NativeLibs)
	}
}

func TestInstallLocalPreservesExecutableWithPreexistingArtifactsEndToEnd(t *testing.T) {
	srcDir := t.TempDir()
	scriptDir := filepath.Join(srcDir, "scripts", "local_bin_demo")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptDir, "main.lua"), []byte("local mp = require 'mp'\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build a minimal compiled binary stub (PE on Windows, ELF elsewhere) that scanner.go flags as compiled-binary.
	binRel := "scripts/local_bin_demo/helper"
	binData := []byte("\x7fELF\x02\x01\x01\x00" + "0123456789abcdef")
	if runtime.GOOS == "windows" {
		binRel = "scripts/local_bin_demo/helper.exe"
		binData = make([]byte, 0x80)
		copy(binData[0:2], "MZ")
		binData[0x3c] = 0x40
		copy(binData[0x40:0x44], "PE\x00\x00")
	}
	if err := os.WriteFile(filepath.Join(srcDir, filepath.FromSlash(binRel)), binData, 0o755); err != nil {
		t.Fatal(err)
	}

	archivePath := filepath.Join(t.TempDir(), "local_bin_demo.tar.gz")
	if _, _, err := registry.PackDeterministicTarGz(srcDir, archivePath); err != nil {
		t.Fatalf("PackDeterministicTarGz: %v", err)
	}

	// Manifest already has a pre-existing artifacts entry with NO executables declared!
	pkg := registry.PackageManifest{
		SchemaVersion: 1,
		ID:            "dev/local-bin-demo",
		Name:          "Local Bin Demo",
		Summary:       "Tests --local --executable with pre-existing artifacts",
		Category:      "script",
		Version:       "1.0.0",
		Artifacts: []registry.ArtifactSpec{
			{
				OS:     "any",
				Arch:   "any",
				URL:    "https://example.com/old.tar.gz",
				Format: "tar.gz",
			},
		},
	}

	// Simulate CLI `mpvhub install --local --executable=<binRel> manifest.yaml archive.tar.gz`
	mergeLocalArtifactMetadata(&pkg, runtime.GOOS, runtime.GOARCH, []string{binRel}, nil)

	cfgDir := t.TempDir()
	lf, err := registry.InstallLocalPackage(context.Background(), registry.ApplyOptions{
		MpvConfigDir: cfgDir,
	}, pkg, archivePath)
	if err != nil {
		t.Fatalf("InstallLocalPackage failed despite --executable override: %v", err)
	}
	lp, ok := lf.Packages["dev/local-bin-demo"]
	if !ok {
		t.Fatalf("installed package missing from lockfile: %+v", lf.Packages)
	}
	foundExec := false
	for _, f := range lp.Files {
		if f.Path == binRel && f.Executable {
			foundExec = true
		}
	}
	if !foundExec {
		t.Fatalf("expected %s marked Executable=true in lockfile, got files=%+v", binRel, lp.Files)
	}
}
