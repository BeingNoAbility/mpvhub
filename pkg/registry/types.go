package registry

import (
	"fmt"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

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
	Format      string   `json:"format,omitempty"` // tar.gz | zip
	Executables []string `json:"executables,omitempty"`
}

// OptionSchemaField defines one L2 curated UI field for a plugin's script-opts/<id>.conf.
type OptionSchemaField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	LabelZH     string   `json:"labelZh,omitempty"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type"` // bool | number | string | color | select
	Default     string   `json:"default,omitempty"`
	Choices     []string `json:"choices,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
}

// RiskFinding captures one concrete finding from static Lua/JS/binary scanning.
type RiskFinding struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Rule    string `json:"rule"`
	Badge   string `json:"badge"` // pure-script | subprocess-network | native-binary
	Snippet string `json:"snippet,omitempty"`
}

// RiskReport aggregates static scan output shared identically between CI regtool and client.
type RiskReport struct {
	Badges          []string      `json:"badges"`
	HasNativeBinary bool          `json:"hasNativeBinary"`
	HasSubprocess   bool          `json:"hasSubprocess"`
	Findings        []RiskFinding `json:"findings,omitempty"`
}

// PackageManifest describes one curated mpv plugin, shader, font pack, or flagship companion.
type PackageManifest struct {
	ID              string                 `json:"id"` // "<namespace>/<slug>"
	Namespace       string                 `json:"namespace"`
	Slug            string                 `json:"slug"`
	Name            string                 `json:"name"`
	DisplayNameZH   string                 `json:"displayNameZh,omitempty"`
	Summary         string                 `json:"summary"`
	SummaryZH       string                 `json:"summaryZh,omitempty"`
	Category        string                 `json:"category"` // ui | script | shader | flagship
	Version         string                 `json:"version"`
	Homepage        string                 `json:"homepage,omitempty"`
	License         string                 `json:"license,omitempty"`
	Provides        []string               `json:"provides,omitempty"` // e.g. ["slot:osc"]
	Requires        []string               `json:"requires,omitempty"` // package IDs
	Artifacts       []ArtifactSpec         `json:"artifacts"`
	MpvConfPatches  map[string]string      `json:"mpvConfPatches,omitempty"`
	ShaderFiles     []string               `json:"shaderFiles,omitempty"` // ordered ~~/-relative GLSL shaders -> glsl-shaders-append
	InputBindings   []mpvconf.InputBinding `json:"inputBindings,omitempty"`
	ScriptOptsName  string                 `json:"scriptOptsName,omitempty"`
	OptionsSchema   []OptionSchemaField    `json:"optionsSchema,omitempty"`
	RiskBadges      []string               `json:"riskBadges,omitempty"`
	RiskFindings    []RiskFinding          `json:"riskFindings,omitempty"`
	StudioExtension bool                   `json:"studioExtension,omitempty"`
}

// RecipeSpec describes an OS/capability-aware curated starter bundle.
type RecipeSpec struct {
	ID            string                       `json:"id"`
	Name          string                       `json:"name"`
	NameZH        string                       `json:"nameZh,omitempty"`
	Description   string                       `json:"description"`
	DescriptionZH string                       `json:"descriptionZh,omitempty"`
	Packages      []string                     `json:"packages"`
	Options       map[string]string            `json:"options,omitempty"`
	OSOptions     map[string]map[string]string `json:"osOptions,omitempty"`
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
	Path       string `json:"path"` // slash-normalized relative to mpvConfigDir
	SHA256     string `json:"sha256"`
	Kind       string `json:"kind"` // script | script-opts | shader | font | binary | other
	Executable bool   `json:"executable,omitempty"`
}

// LockedPackage captures full package governance state in ~~/.mpvhub/lockfile.json.
type LockedPackage struct {
	ID             string                 `json:"id"`
	Version        string                 `json:"version"`
	SourceID       string                 `json:"sourceId,omitempty"`
	Status         string                 `json:"status"`        // enabled | disabled
	InstallReason  string                 `json:"installReason"` // explicit | dependency | recipe
	RequiredBy     []string               `json:"requiredBy,omitempty"`
	Provides       []string               `json:"provides,omitempty"`
	Files          []OwnedFile            `json:"files"`
	MpvConfPatches map[string]string      `json:"mpvConfPatches,omitempty"`
	ShaderFiles    []string               `json:"shaderFiles,omitempty"`
	InputBindings  []mpvconf.InputBinding `json:"inputBindings,omitempty"`
	ScriptOptsName string                 `json:"scriptOptsName,omitempty"`
	DisabledDir    string                 `json:"disabledDir,omitempty"`
	InstalledAt    int64                  `json:"installedAt"`
}

// Lockfile is persisted atomically at ~~/.mpvhub/lockfile.json.
type Lockfile struct {
	Version  int                      `json:"version"`
	Packages map[string]LockedPackage `json:"packages"`
}
