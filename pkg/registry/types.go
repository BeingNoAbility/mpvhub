package registry

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

// AppVersion can be overridden at release build time via -ldflags:
//
//	-X github.com/BeingNoAbility/mpvhub/pkg/registry.AppVersion=1.4.2
var AppVersion = "1.4.2"

const (
	IndexSignDomain           = "mpvhub-index-v1\n"
	MaxIndexUncompressedBytes = 16 * 1024 * 1024  // 16 MiB anti-gzip-bomb limit
	MaxArchiveUnpackedBytes   = 128 * 1024 * 1024 // 128 MiB unpacked safety limit
	MaxArchiveEntries         = 2048
	MaxIndexTTLDays           = 90 // upper bound on signature expiresAt - generatedAt
)

// SignatureEntry holds one Ed25519 signature bound to a keyId (supports dual-sign rotation).
type SignatureEntry struct {
	KeyID string `json:"keyId"`
	Sig   string `json:"sig"` // hex-encoded 64-byte Ed25519 signature
}

// SignatureEnvelope is the detached index.v1.sig.json metadata signed over canonical uncompressed index.v1.json.
type SignatureEnvelope struct {
	FormatVersion int              `json:"formatVersion"`
	IndexSHA256   string           `json:"indexSha256"`
	IndexSize     int64            `json:"indexSize"`
	Serial        int64            `json:"serial"`
	GeneratedAt   int64            `json:"generatedAt"` // unix seconds
	ExpiresAt     int64            `json:"expiresAt"`   // unix seconds (anti-freeze TTL 14-30d)
	Signatures    []SignatureEntry `json:"signatures"`
}

// CanonicalSignPayload builds the domain-separated deterministic byte string signed by Ed25519.
func (e SignatureEnvelope) CanonicalSignPayload() []byte {
	s := fmt.Sprintf(
		"%sv=%d\nsha256=%s\nsize=%d\nserial=%d\ngenerated=%d\nexpires=%d\n",
		IndexSignDomain,
		e.FormatVersion,
		e.IndexSHA256,
		e.IndexSize,
		e.Serial,
		e.GeneratedAt,
		e.ExpiresAt,
	)
	return []byte(s)
}

// TrustedKey describes an embedded or TOFU-pinned Ed25519 public key.
type TrustedKey struct {
	KeyID        string `json:"keyId"`
	PublicKeyHex string `json:"publicKeyHex"`
	NotAfter     int64  `json:"notAfter,omitempty"` // unix seconds; 0 means no fixed expiry
	Revoked      bool   `json:"revoked,omitempty"`
}

// TapConfig configures either the built-in official registry or a 3rd-party Tap source.
type TapConfig struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	IndexURL      string       `json:"indexUrl"` // base URL containing index.v1.json.gz & index.v1.sig.json
	Mirrors       []string     `json:"mirrors,omitempty"`
	PublicKeys    []TrustedKey `json:"publicKeys,omitempty"`
	AllowUnsigned bool         `json:"allowUnsigned,omitempty"`
	Official      bool         `json:"official,omitempty"`
}

// RegistryState is persisted at ~~/.mpvhub/registry-state.json for anti-rollback maxSerial & Tap configs.
type RegistryState struct {
	MaxSerialBySource map[string]int64 `json:"maxSerialBySource"`
	Taps              []TapConfig      `json:"taps,omitempty"`
}

// ArtifactSpec describes one OS/Arch downloadable content-addressed package archive.
type ArtifactSpec struct {
	OS          string   `json:"os"`   // any | linux | darwin | windows
	Arch        string   `json:"arch"` // any | amd64 | arm64
	URL         string   `json:"url"`
	MirrorPath  string   `json:"mirrorPath,omitempty"` // e.g. blobs/sha256/<hex>.tar.gz
	SHA256      string   `json:"sha256"`
	Size        int64    `json:"size,omitempty"`
	Format      string   `json:"format"` // tar.gz | tgz | zip
	Executables []string `json:"executables,omitempty"`
	NativeLibs  []string `json:"nativeLibs,omitempty"` // .so / .dylib / .dll (not chmod +x)
}

// PackageL10n provides optional localized display text keyed by BCP-47 tag (e.g. "zh-CN").
type PackageL10n struct {
	Name    string `json:"name,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// RecipeL10n provides optional localized recipe text keyed by BCP-47 tag.
type RecipeL10n struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// OptionGroupL10n provides optional localized display text for an option group.
type OptionGroupL10n struct {
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
}

// OptionGroup defines one collapsible or flat section grouping fields in L2 optionsSchema
// (isomorphic with L3 Admin Schema's groups[]).
type OptionGroup struct {
	ID          string                     `json:"id"`
	Label       string                     `json:"label"`
	Description string                     `json:"description,omitempty"`
	Collapsible bool                       `json:"collapsible,omitempty"`
	L10n        map[string]OptionGroupL10n `json:"l10n,omitempty"`
}

// OptionL10n provides optional localized option field text keyed by BCP-47 tag.
type OptionL10n struct {
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
}

// OptionChoiceL10n provides optional localized display text for one select choice.
type OptionChoiceL10n struct {
	Label string `json:"label,omitempty"`
}

// OptionChoice represents one select option, supporting compact string ("foo"),
// labeled object ({"value":"foo","label":"Foo"}), and localized object (with optional l10n) forms.
type OptionChoice struct {
	Value string                      `json:"value"`
	Label string                      `json:"label"`
	L10n  map[string]OptionChoiceL10n `json:"l10n,omitempty"`
}

func (c *OptionChoice) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		c.Value = s
		c.Label = s
		c.L10n = nil
		return nil
	}
	var obj struct {
		Value any                         `json:"value"`
		Label string                      `json:"label"`
		L10n  map[string]OptionChoiceL10n `json:"l10n,omitempty"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	c.Value = fmt.Sprintf("%v", obj.Value)
	c.Label = strings.TrimSpace(obj.Label)
	if c.Label == "" {
		c.Label = c.Value
	}
	c.L10n = obj.L10n
	return nil
}

// OptionSchemaField defines one unified flat UI field for L2 script-opts/<id>.conf,
// 100% isomorphic with L3 ExtPanel's FieldSpec.
type OptionSchemaField struct {
	Key         string                `json:"key"`
	Label       string                `json:"label"`
	Group       string                `json:"group,omitempty"`
	Description string                `json:"description,omitempty"`
	Placeholder string                `json:"placeholder,omitempty"`
	Type        string                `json:"type"` // bool | number | range | string | secret | color | select | tags | keybinding
	Default     string                `json:"default,omitempty"`
	Readonly    bool                  `json:"readonly,omitempty"`
	Options     []OptionChoice        `json:"options,omitempty"`
	Min         *float64              `json:"min,omitempty"`
	Max         *float64              `json:"max,omitempty"`
	Step        *float64              `json:"step,omitempty"`
	Unit        string                `json:"unit,omitempty"`
	L10n        map[string]OptionL10n `json:"l10n,omitempty"`
}

// OSOverrideBlock overrides platform-specific systemDeps, mpvConfPatches, or inputBindings
// for linux, darwin, or windows without duplicating package metadata.
type OSOverrideBlock struct {
	SystemDeps     *[]string              `json:"systemDeps,omitempty"` // nil = inherit; non-nil (even []) = full replace
	MpvConfPatches map[string]string      `json:"mpvConfPatches,omitempty"`
	InputBindings  []mpvconf.InputBinding `json:"inputBindings,omitempty"`
}

// AdminEntrySpec declares an optional, strictly constrained entrypoint allowing mpvhub Studio
// to launch an installed L3 ext-v1 extension on-demand in offline admin-only mode (without mpv).
// Intentionally carries no `args` field to eliminate manifest-controlled command injection.
type AdminEntrySpec struct {
	Kind string `json:"kind"` // "binary" | "python"
	Path string `json:"path"` // package-owned relative POSIX path under scripts/ (binary omits .exe)
}

// ExtensionSpec declares that a package ships a Studio/Companion L3 extension speaking ext-v1.
// Its pluginId is always strictly equal to the package's id (<ns>/<slug>).
type ExtensionSpec struct {
	Protocol   string          `json:"protocol"`             // "ext-v1"
	ConfigFile string          `json:"configFile,omitempty"` // e.g. "script-opts/my_plugin.json"
	ConfigMode string          `json:"configMode,omitempty"` // "0600" | "0644"
	AdminEntry *AdminEntrySpec `json:"adminEntry,omitempty"`
}

// ProvenanceSpec carries CI-generated supply-chain traceability metadata (zero author overhead).
type ProvenanceSpec struct {
	SourceRepo     string `json:"sourceRepo"`
	SourceCommit   string `json:"sourceCommit"`
	SourceTag      string `json:"sourceTag,omitempty"`
	BuiltBy        string `json:"builtBy"` // github-actions | upstream-release | local
	AttestationURL string `json:"attestationUrl,omitempty"`
}

// RiskFinding captures one concrete finding from static script/binary capability scanning.
type RiskFinding struct {
	File       string `json:"file"`
	Line       int    `json:"line,omitempty"`
	Rule       string `json:"rule"`
	Capability string `json:"capability"` // native-binary | subprocess | network | fs-write | dynamic-code | warning
	Snippet    string `json:"snippet,omitempty"`
}

// RiskReport aggregates deterministic static capability scan output shared identically
// between CI mpvhub-regtool scan and client install-time verification.
type RiskReport struct {
	Capabilities    []string      `json:"capabilities"`
	HasNativeBinary bool          `json:"hasNativeBinary"`
	HasSubprocess   bool          `json:"hasSubprocess"`
	Findings        []RiskFinding `json:"findings,omitempty"`
	Warnings        []RiskFinding `json:"warnings,omitempty"`
}

// PackageManifest describes one curated mpv plugin, shader, font pack, or L3 extension.
// Author source manifests declare only ID (no redundant namespace/slug) and MUST NOT declare capabilities.
// Compiled index.v1.json entries carry machine-audited Capabilities & Provenance.
type PackageManifest struct {
	SchemaVersion    int                        `json:"schemaVersion,omitempty"` // 1
	ID               string                     `json:"id"`                      // "<namespace>/<slug>"
	Name             string                     `json:"name"`
	Summary          string                     `json:"summary"`
	L10n             map[string]PackageL10n     `json:"l10n,omitempty"`
	Category         string                     `json:"category"` // ui | script | shader | font | extension
	Version          string                     `json:"version"`  // SemVer 2.0.0 (snapshots: 0.0.YYYYMMDD[+<sha>])
	MinMpvVersion    string                     `json:"minMpvVersion,omitempty"`
	MinMpvhubVersion string                     `json:"minMpvhubVersion,omitempty"`
	Homepage         string                     `json:"homepage,omitempty"`
	License          string                     `json:"license,omitempty"`
	Provides         []string                   `json:"provides,omitempty"`   // e.g. ["slot:osc"]
	Requires         []string                   `json:"requires,omitempty"`   // "<ns>/<slug> [<semver-range>]" or "slot:<name>"
	Conflicts        []string                   `json:"conflicts,omitempty"`  // "<ns>/<slug> [<semver-range>]"
	Recommends       []string                   `json:"recommends,omitempty"` // soft optional recommendations
	SystemDeps       []string                   `json:"systemDeps,omitempty"` // optional external CLI tools checked via PATH
	Artifacts        []ArtifactSpec             `json:"artifacts"`
	MpvConfPatches   map[string]string          `json:"mpvConfPatches,omitempty"`
	Shaders          []mpvconf.ShaderEntry      `json:"shaders,omitempty"`
	ShaderPresets    []mpvconf.ShaderPreset     `json:"shaderPresets,omitempty"`
	InputBindings    []mpvconf.InputBinding     `json:"inputBindings,omitempty"`
	OSOverrides      map[string]OSOverrideBlock `json:"osOverrides,omitempty"`
	ScriptOptsName   string                     `json:"scriptOptsName,omitempty"`
	OptionGroups     []OptionGroup              `json:"optionGroups,omitempty"`
	OptionsSchema    []OptionSchemaField        `json:"optionsSchema,omitempty"`
	Extension        *ExtensionSpec             `json:"extension,omitempty"`
	Provenance       *ProvenanceSpec            `json:"provenance,omitempty"`
	// Compiled index fields (populated exclusively by mpvhub-regtool scan / build-index.py; forbidden in source manifest.yaml):
	Capabilities []string      `json:"capabilities,omitempty"`
	ScanFindings []RiskFinding `json:"scanFindings,omitempty"`
}

// Namespace derives the package namespace directly from ID (<namespace>/<slug>).
func (p PackageManifest) Namespace() string {
	if idx := strings.IndexByte(p.ID, '/'); idx > 0 {
		return p.ID[:idx]
	}
	return ""
}

// Slug derives the package slug directly from ID (<namespace>/<slug>).
func (p PackageManifest) Slug() string {
	if idx := strings.IndexByte(p.ID, '/'); idx >= 0 && idx+1 < len(p.ID) {
		return p.ID[idx+1:]
	}
	return ""
}

// RecipeSpec describes an OS/capability-aware curated starter bundle.
type RecipeSpec struct {
	SchemaVersion      int                          `json:"schemaVersion,omitempty"` // 1
	ID                 string                       `json:"id"`
	Name               string                       `json:"name"`
	Description        string                       `json:"description"`
	L10n               map[string]RecipeL10n        `json:"l10n,omitempty"`
	Packages           []string                     `json:"packages"`
	Options            map[string]string            `json:"options,omitempty"`
	OSOptions          map[string]map[string]string `json:"osOptions,omitempty"`
	ShaderPresets      map[string]string            `json:"shaderPresets,omitempty"`
	ScriptOptsDefaults map[string]map[string]string `json:"scriptOptsDefaults,omitempty"`
}

// RegistryIndex is the compiled canonical index.v1.json payload.
type RegistryIndex struct {
	FormatVersion int               `json:"formatVersion"`
	Serial        int64             `json:"serial"`
	GeneratedAt   int64             `json:"generatedAt"`
	Packages      []PackageManifest `json:"packages"`
	Recipes       []RecipeSpec      `json:"recipes"`
}

// OwnedFile tracks one installed file under mpvConfigDir with its expected content hash.
type OwnedFile struct {
	Path        string `json:"path"` // slash-normalized relative to mpvConfigDir
	SHA256      string `json:"sha256"`
	Kind        string `json:"kind"` // script | script-opts | script-module | shader | font | doc | other
	Executable  bool   `json:"executable,omitempty"`
	Preexisting bool   `json:"preexisting,omitempty"` // true when user already had this script-opts file before first install
}

// LockedPackage captures full package governance state in ~~/.mpvhub/lockfile.json.
type LockedPackage struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name,omitempty"`
	L10n           map[string]PackageL10n `json:"l10n,omitempty"`
	Version        string                 `json:"version"`
	SourceID       string                 `json:"sourceId,omitempty"`
	Status         string                 `json:"status"`        // enabled | disabled
	InstallReason  string                 `json:"installReason"` // explicit | dependency | recipe
	RequiredBy     []string               `json:"requiredBy,omitempty"`
	Provides       []string               `json:"provides,omitempty"`
	Requires       []string               `json:"requires,omitempty"`
	Conflicts      []string               `json:"conflicts,omitempty"`
	SystemDeps     []string               `json:"systemDeps,omitempty"`
	Capabilities   []string               `json:"capabilities,omitempty"`
	Files          []OwnedFile            `json:"files"`
	MpvConfPatches map[string]string      `json:"mpvConfPatches,omitempty"`
	Shaders        []mpvconf.ShaderEntry  `json:"shaders,omitempty"`
	ShaderPresets  []mpvconf.ShaderPreset `json:"shaderPresets,omitempty"`
	InputBindings  []mpvconf.InputBinding `json:"inputBindings,omitempty"`
	ScriptOptsName string                 `json:"scriptOptsName,omitempty"`
	OptionGroups   []OptionGroup          `json:"optionGroups,omitempty"`
	OptionsSchema  []OptionSchemaField    `json:"optionsSchema,omitempty"`
	Extension      *ExtensionSpec         `json:"extension,omitempty"`
	DisabledDir    string                 `json:"disabledDir,omitempty"`
	TemplateDir    string                 `json:"templateDir,omitempty"`
	DocsDir        string                 `json:"docsDir,omitempty"`
	InstalledAt    int64                  `json:"installedAt"`
}

// Lockfile is persisted atomically at ~~/.mpvhub/lockfile.json.
type Lockfile struct {
	Version  int                      `json:"version"`
	Packages map[string]LockedPackage `json:"packages"`
}
