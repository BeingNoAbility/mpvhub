package registry

import "testing"

func TestValidatePackageAdminEntry(t *testing.T) {
	mkPkg := func(ae *AdminEntrySpec) PackageManifest {
		return PackageManifest{
			SchemaVersion: 1,
			ID:            "demo/ext",
			Name:          "Demo Ext",
			Summary:       "Demo",
			Category:      "extension",
			Version:       "1.0.0",
			License:       "MIT",
			Extension: &ExtensionSpec{
				Protocol:   "ext-v1",
				ConfigFile: "script-opts/demo.json",
				ConfigMode: "0600",
				AdminEntry: ae,
			},
		}
	}

	// Valid binary & python entries
	if err := ValidatePackageManifest(mkPkg(&AdminEntrySpec{Kind: "binary", Path: "scripts/demo/demo-ext"})); err != nil {
		t.Fatalf("expected valid binary adminEntry, got: %v", err)
	}
	if err := ValidatePackageManifest(mkPkg(&AdminEntrySpec{Kind: "python", Path: "scripts/demo/server.py"})); err != nil {
		t.Fatalf("expected valid python adminEntry, got: %v", err)
	}

	// Invalid entries rejected
	bad := []*AdminEntrySpec{
		{Kind: "shell", Path: "scripts/demo/run.sh"},
		{Kind: "binary", Path: ""},
		{Kind: "binary", Path: "bin/demo"},
		{Kind: "binary", Path: "scripts/../evil"},
		{Kind: "binary", Path: "scripts/demo/run.sh"},
		{Kind: "binary", Path: "scripts/demo/run.bat"},
		{Kind: "binary", Path: "scripts/demo/demo.exe"},
		{Kind: "binary", Path: "scripts/demo/demo --arg"},
		{Kind: "python", Path: "scripts/demo/server.lua"},
		{Kind: "python", Path: "script-opts/server.py"},
	}
	for _, ae := range bad {
		if err := ValidatePackageManifest(mkPkg(ae)); err == nil {
			t.Errorf("expected invalid adminEntry %+v to fail validation", ae)
		}
	}

	// Install-time file & capability verification
	binExt := &ExtensionSpec{Protocol: "ext-v1", AdminEntry: &AdminEntrySpec{Kind: "binary", Path: "scripts/demo/demo-ext"}}
	winFindings := []RiskFinding{{File: "scripts/demo/demo-ext.exe", Rule: "compiled-binary", Capability: "native-binary"}}
	linFindings := []RiskFinding{{File: "scripts/demo/demo-ext", Rule: "compiled-binary", Capability: "native-binary"}}
	if err := ValidateInstalledAdminEntry("demo/ext", binExt, []OwnedFile{{Path: "scripts/demo/demo-ext.exe", Executable: true}}, []string{"native-binary"}, winFindings, "windows"); err != nil {
		t.Fatalf("expected windows .exe binary match to pass: %v", err)
	}
	if err := ValidateInstalledAdminEntry("demo/ext", binExt, []OwnedFile{{Path: "scripts/demo/demo-ext", Executable: false}}, []string{"native-binary"}, linFindings, "linux"); err == nil {
		t.Fatal("expected non-executable binary file to fail")
	}
	if err := ValidateInstalledAdminEntry("demo/ext", binExt, []OwnedFile{{Path: "scripts/demo/demo-ext", Executable: true}}, []string{"subprocess"}, linFindings, "linux"); err == nil {
		t.Fatal("expected binary without native-binary capability to fail")
	}
	// Forged Tap claiming executable + native-binary on a non-compiled script (no compiled-binary finding for matched.Path)
	if err := ValidateInstalledAdminEntry("demo/ext", binExt, []OwnedFile{{Path: "scripts/demo/demo-ext", Executable: true}}, []string{"native-binary"}, nil, "linux"); err == nil {
		t.Fatal("expected binary without matching compiled-binary finding to fail")
	}

	pyExt := &ExtensionSpec{Protocol: "ext-v1", AdminEntry: &AdminEntrySpec{Kind: "python", Path: "scripts/demo/server.py"}}
	if err := ValidateInstalledAdminEntry("demo/ext", pyExt, []OwnedFile{{Path: "scripts/demo/server.py"}}, []string{"subprocess"}, nil, "linux"); err != nil {
		t.Fatalf("expected valid python adminEntry to pass: %v", err)
	}
	if err := ValidateInstalledAdminEntry("demo/ext", pyExt, []OwnedFile{{Path: "scripts/demo/server.py"}}, nil, nil, "linux"); err == nil {
		t.Fatal("expected python adminEntry without subprocess capability to fail")
	}
}
