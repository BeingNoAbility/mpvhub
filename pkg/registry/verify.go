package registry

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

var stateMu sync.Mutex

var (
	ErrIndexRollback        = errors.New("registry index serial rollback detected")
	ErrIndexSignature       = errors.New("registry index Ed25519 signature verification failed")
	ErrIndexGzipBomb        = errors.New("registry index exceeds 16 MiB uncompressed limit")
	ErrIndexDigestInvalid   = errors.New("registry index sha256 or size mismatch")
	ErrRegistryStateCorrupt = errors.New("registry-state.json is corrupted")
)

const (
	// MaxIndexClockSkewSeconds caps how far in the future env.GeneratedAt may be relative to local clock.
	MaxIndexClockSkewSeconds = 24 * 3600
	corruptStateSentinelKey  = "\x00corrupt-registry-state"
)

// SignerKey holds a private key for offline/CI index signing.
type SignerKey struct {
	KeyID      string
	PrivateKey ed25519.PrivateKey
}

// VerifyResult contains the verified RegistryIndex plus freeze/expiry and cache metadata.
type VerifyResult struct {
	Index         RegistryIndex     `json:"index"`
	Envelope      SignatureEnvelope `json:"envelope"`
	VerifiedKeyID string            `json:"verifiedKeyId,omitempty"`
	Unsigned      bool              `json:"unsigned,omitempty"`
	Expired       bool              `json:"expired"` // anti-freeze alert when now > expiresAt
	MirrorUsed    string            `json:"mirrorUsed,omitempty"`
	FreezeWarning string            `json:"freezeWarning,omitempty"`
	FromCache     bool              `json:"fromCache,omitempty"`
	StaleCache    bool              `json:"staleCache,omitempty"`
	CachedAt      int64             `json:"cachedAt,omitempty"`
}

// FetchOptions controls optional registry index fetch behavior (such as bypassing soft disk cache or staying offline).
type FetchOptions struct {
	ForceRefresh bool
	CacheOnly    bool
}

// SignIndex creates a detached SignatureEnvelope covering canonical uncompressed index.v1.json.
func SignIndex(canonicalJSON []byte, serial int64, generatedAt, expiresAt time.Time, signers []SignerKey) (SignatureEnvelope, error) {
	if len(signers) == 0 {
		return SignatureEnvelope{}, errors.New("at least one signer key is required")
	}
	sum := sha256.Sum256(canonicalJSON)
	env := SignatureEnvelope{
		FormatVersion: 1,
		IndexSHA256:   hex.EncodeToString(sum[:]),
		IndexSize:     int64(len(canonicalJSON)),
		Serial:        serial,
		GeneratedAt:   generatedAt.Unix(),
		ExpiresAt:     expiresAt.Unix(),
	}
	payload := env.CanonicalSignPayload()
	for _, s := range signers {
		if len(s.PrivateKey) != ed25519.PrivateKeySize {
			return SignatureEnvelope{}, fmt.Errorf("invalid ed25519 private key size for %s", s.KeyID)
		}
		sig := ed25519.Sign(s.PrivateKey, payload)
		env.Signatures = append(env.Signatures, SignatureEntry{
			KeyID: s.KeyID,
			Sig:   hex.EncodeToString(sig),
		})
	}
	return env, nil
}

func validateEnvelopeMetadata(env SignatureEnvelope, lastMaxSerial int64, now time.Time) error {
	if env.FormatVersion != 1 {
		return fmt.Errorf("unsupported signature envelope version %d", env.FormatVersion)
	}
	if env.Serial < 1 {
		return fmt.Errorf("invalid registry index serial %d (must be >= 1)", env.Serial)
	}
	if env.ExpiresAt <= 0 || env.GeneratedAt <= 0 || env.ExpiresAt <= env.GeneratedAt {
		return fmt.Errorf("invalid signature envelope timestamps (generatedAt=%d expiresAt=%d)", env.GeneratedAt, env.ExpiresAt)
	}
	if env.GeneratedAt > now.Unix()+MaxIndexClockSkewSeconds {
		return fmt.Errorf("%w: signature envelope generatedAt %d exceeds max 24h future clock skew (now=%d)", ErrIndexValidation, env.GeneratedAt, now.Unix())
	}
	if env.ExpiresAt-env.GeneratedAt > MaxIndexTTLDays*24*3600 {
		return fmt.Errorf("signature envelope TTL exceeds %d days", MaxIndexTTLDays)
	}
	if env.Serial < lastMaxSerial {
		return fmt.Errorf("%w: got serial %d < max seen %d", ErrIndexRollback, env.Serial, lastMaxSerial)
	}
	return nil
}

func verifyEnvelopeSignature(env SignatureEnvelope, trustedKeys []TrustedKey, now time.Time) (string, error) {
	keyByID := make(map[string]TrustedKey, len(trustedKeys))
	for _, k := range trustedKeys {
		keyByID[k.KeyID] = k
	}
	payload := env.CanonicalSignPayload()
	for _, se := range env.Signatures {
		tk, ok := keyByID[se.KeyID]
		if !ok || tk.Revoked {
			continue
		}
		if tk.NotAfter > 0 && now.Unix() > tk.NotAfter {
			continue
		}
		pubBytes, perr := hex.DecodeString(strings.TrimSpace(tk.PublicKeyHex))
		sigBytes, serr := hex.DecodeString(strings.TrimSpace(se.Sig))
		if perr != nil || serr != nil || len(pubBytes) != ed25519.PublicKeySize || len(sigBytes) != ed25519.SignatureSize {
			continue
		}
		if ed25519.Verify(ed25519.PublicKey(pubBytes), payload, sigBytes) {
			return tk.KeyID, nil
		}
	}
	return "", ErrIndexSignature
}

func decompressAndVerifyDigest(indexGzBytes []byte, env SignatureEnvelope) ([]byte, error) {
	// Stream-decompress with hard 16 MiB cap to defeat gzip bombs.
	gzr, err := gzip.NewReader(bytes.NewReader(indexGzBytes))
	if err != nil {
		return nil, fmt.Errorf("open gzip index: %w", err)
	}
	defer func() { _ = gzr.Close() }()
	rawJSON, err := io.ReadAll(io.LimitReader(gzr, MaxIndexUncompressedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("decompress index: %w", err)
	}
	if int64(len(rawJSON)) > MaxIndexUncompressedBytes {
		return nil, ErrIndexGzipBomb
	}
	sum := sha256.Sum256(rawJSON)
	gotHex := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotHex, strings.TrimSpace(env.IndexSHA256)) || int64(len(rawJSON)) != env.IndexSize {
		return nil, fmt.Errorf("%w: sha256=%s size=%d", ErrIndexDigestInvalid, gotHex, len(rawJSON))
	}
	return rawJSON, nil
}

// VerifyIndexBytes verifies gzip size limits, canonical JSON sha256, anti-rollback serial,
// Ed25519 signatures (with key rotation & revocation), and anti-freeze expiresAt.
func VerifyIndexBytes(
	indexGzBytes []byte,
	env SignatureEnvelope,
	trustedKeys []TrustedKey,
	lastMaxSerial int64,
	now time.Time,
	allowUnsigned bool,
) (VerifyResult, error) {
	if err := validateEnvelopeMetadata(env, lastMaxSerial, now); err != nil {
		return VerifyResult{}, err
	}

	verifiedKeyID := ""
	if !allowUnsigned {
		var err error
		verifiedKeyID, err = verifyEnvelopeSignature(env, trustedKeys, now)
		if err != nil {
			return VerifyResult{}, err
		}
	}

	rawJSON, err := decompressAndVerifyDigest(indexGzBytes, env)
	if err != nil {
		return VerifyResult{}, err
	}

	var idx RegistryIndex
	if err := json.Unmarshal(rawJSON, &idx); err != nil {
		return VerifyResult{}, fmt.Errorf("decode index.v1.json: %w", err)
	}
	if idx.FormatVersion != 1 {
		return VerifyResult{}, fmt.Errorf("unsupported registry index formatVersion %d (please upgrade mpvhub)", idx.FormatVersion)
	}
	if idx.Serial != env.Serial {
		return VerifyResult{}, fmt.Errorf("index serial %d mismatches envelope serial %d", idx.Serial, env.Serial)
	}
	if idx.GeneratedAt != env.GeneratedAt {
		return VerifyResult{}, fmt.Errorf("%w: index generatedAt %d mismatches envelope generatedAt %d", ErrIndexValidation, idx.GeneratedAt, env.GeneratedAt)
	}
	if err := ValidateIndex(idx); err != nil {
		return VerifyResult{}, err
	}

	res := VerifyResult{
		Index:         idx,
		Envelope:      env,
		VerifiedKeyID: verifiedKeyID,
		Unsigned:      allowUnsigned && verifiedKeyID == "",
	}
	if env.ExpiresAt > 0 && now.Unix() > env.ExpiresAt {
		res.Expired = true
		res.FreezeWarning = fmt.Sprintf("索引签名已于 %s 过期（防冻结保护已禁止自动安装/升级，请切换镜像源或刷新）。", time.Unix(env.ExpiresAt, 0).Format(time.RFC3339))
	}
	return res, nil
}

// RegistryStatePath returns ~~/.mpvhub/registry-state.json.
func RegistryStatePath(mpvConfigDir string) string {
	return filepath.Join(mpvConfigDir, ".mpvhub", "registry-state.json")
}

// globalRegistryStatePath returns the machine-level anti-rollback state file next to settings.json
// so switching between portable and standard mpv config directories never resets maxSerial.
func globalRegistryStatePath() string {
	if override := strings.TrimSpace(os.Getenv("MPVHUB_SETTINGS_PATH")); override != "" {
		return filepath.Join(filepath.Dir(filepath.Clean(override)), "registry-state.json")
	}
	if strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK")) == "1" {
		// Isolate loopback test runs from the host's real UserConfigDir unless MPVHUB_SETTINGS_PATH is set.
		return ""
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "mpvhub", "registry-state.json")
}

func loadStateFromFileUnlocked(p string) (RegistryState, error) {
	st := RegistryState{MaxSerialBySource: make(map[string]int64)}
	if p == "" {
		return st, nil
	}
	raw, err := os.ReadFile(p) //nolint:gosec // G304: reads fixed registry-state.json under config directory
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, fmt.Errorf("read registry state %s: %w", p, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return RegistryState{}, fmt.Errorf("%w (%s): %w", ErrRegistryStateCorrupt, p, err)
	}
	if st.MaxSerialBySource == nil {
		st.MaxSerialBySource = make(map[string]int64)
	}
	return st, nil
}

func saveStateToFileUnlocked(p string, st RegistryState) error {
	if p == "" {
		return nil
	}
	if st.MaxSerialBySource != nil && st.MaxSerialBySource[corruptStateSentinelKey] != 0 {
		return ErrRegistryStateCorrupt
	}
	if st.MaxSerialBySource == nil {
		st.MaxSerialBySource = make(map[string]int64)
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	_, err = mpvconf.AtomicWriteFile(p, append(raw, '\n'))
	return err
}

func loadRegistryStateUnlocked(mpvConfigDir string) (RegistryState, error) {
	globalSt, gerr := loadStateFromFileUnlocked(globalRegistryStatePath())
	if gerr != nil {
		return RegistryState{}, gerr
	}
	localSt := RegistryState{MaxSerialBySource: make(map[string]int64)}
	if mpvConfigDir != "" {
		var lerr error
		localSt, lerr = loadStateFromFileUnlocked(RegistryStatePath(mpvConfigDir))
		if lerr != nil {
			return RegistryState{}, lerr
		}
	}
	merged := RegistryState{
		MaxSerialBySource: make(map[string]int64),
		Taps:              append([]TapConfig(nil), localSt.Taps...),
	}
	for k, v := range globalSt.MaxSerialBySource {
		merged.MaxSerialBySource[k] = v
	}
	for k, v := range localSt.MaxSerialBySource {
		if v > merged.MaxSerialBySource[k] {
			merged.MaxSerialBySource[k] = v
		}
	}
	if len(merged.Taps) == 0 && len(globalSt.Taps) > 0 {
		merged.Taps = append([]TapConfig(nil), globalSt.Taps...)
	}
	return merged, nil
}

func saveRegistryStateUnlocked(mpvConfigDir string, st RegistryState) error {
	if st.MaxSerialBySource != nil && st.MaxSerialBySource[corruptStateSentinelKey] != 0 {
		return ErrRegistryStateCorrupt
	}
	var firstErr error
	if mpvConfigDir != "" {
		if err := saveStateToFileUnlocked(RegistryStatePath(mpvConfigDir), st); err != nil {
			firstErr = err
		}
	}
	if gp := globalRegistryStatePath(); gp != "" {
		if err := saveStateToFileUnlocked(gp, st); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if mpvConfigDir == "" && globalRegistryStatePath() == "" {
		return errors.New("empty mpvConfigDir")
	}
	return firstErr
}

// LoadRegistryStateStrict loads and merges anti-rollback state, failing closed with
// ErrRegistryStateCorrupt when a non-empty registry-state.json cannot be parsed.
func LoadRegistryStateStrict(mpvConfigDir string) (RegistryState, error) {
	stateMu.Lock()
	defer stateMu.Unlock()
	return loadRegistryStateUnlocked(mpvConfigDir)
}

// LoadRegistryState loads merged anti-rollback state. If a non-empty registry-state.json is
// corrupted, it fails closed (never silently resetting MaxSerialBySource to 0) by returning a
// poisoned sentinel state that blocks FetchSignedIndexWithOptions and SaveRegistryState.
func LoadRegistryState(mpvConfigDir string) RegistryState {
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := loadRegistryStateUnlocked(mpvConfigDir)
	if err != nil {
		return RegistryState{
			MaxSerialBySource: map[string]int64{
				corruptStateSentinelKey: math.MaxInt64,
				"official":              math.MaxInt64,
			},
		}
	}
	return st
}

func SaveRegistryState(mpvConfigDir string, st RegistryState) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	return saveRegistryStateUnlocked(mpvConfigDir, st)
}

// BumpMaxSerial atomically advances MaxSerialBySource[sourceID] under stateMu across both
// the active mpvConfigDir and global UserConfigDir so switching config dirs never allows rollback.
func BumpMaxSerial(mpvConfigDir, sourceID string, serial int64) error {
	if sourceID == "" || serial <= 0 {
		return nil
	}
	if mpvConfigDir == "" && globalRegistryStatePath() == "" {
		return nil
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := loadRegistryStateUnlocked(mpvConfigDir)
	if err != nil {
		return err
	}
	if serial <= st.MaxSerialBySource[sourceID] {
		return nil
	}
	st.MaxSerialBySource[sourceID] = serial
	return saveRegistryStateUnlocked(mpvConfigDir, st)
}

// MutateRegistryState performs an atomic read-modify-write on registry-state.json under stateMu.
func MutateRegistryState(mpvConfigDir string, fn func(*RegistryState) error) (RegistryState, error) {
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := loadRegistryStateUnlocked(mpvConfigDir)
	if err != nil {
		return st, err
	}
	if err := fn(&st); err != nil {
		return st, err
	}
	if err := saveRegistryStateUnlocked(mpvConfigDir, st); err != nil {
		return st, err
	}
	return st, nil
}
