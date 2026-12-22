package registry

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvconf"
)

var (
	ErrIndexRollback      = errors.New("registry index serial rollback detected")
	ErrIndexSignature     = errors.New("registry index Ed25519 signature verification failed")
	ErrIndexGzipBomb      = errors.New("registry index exceeds 16 MiB uncompressed limit")
	ErrIndexDigestInvalid = errors.New("registry index sha256 or size mismatch")
)

// SignerKey holds a private key for offline/CI index signing.
type SignerKey struct {
	KeyID      string
	PrivateKey ed25519.PrivateKey
}

// VerifyResult contains the verified RegistryIndex plus freeze/expiry metadata.
type VerifyResult struct {
	Index          RegistryIndex     `json:"index"`
	Envelope       SignatureEnvelope `json:"envelope"`
	VerifiedKeyID  string            `json:"verifiedKeyId,omitempty"`
	Unsigned       bool              `json:"unsigned,omitempty"`
	Expired        bool              `json:"expired"` // anti-freeze alert when now > expiresAt
	MirrorUsed     string            `json:"mirrorUsed,omitempty"`
	FreezeWarning  string            `json:"freezeWarning,omitempty"`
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
	if env.FormatVersion != 1 {
		return VerifyResult{}, fmt.Errorf("unsupported signature envelope version %d", env.FormatVersion)
	}
	if env.Serial < lastMaxSerial {
		return VerifyResult{}, fmt.Errorf("%w: got serial %d < max seen %d", ErrIndexRollback, env.Serial, lastMaxSerial)
	}

	verifiedKeyID := ""
	if !allowUnsigned {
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
				verifiedKeyID = tk.KeyID
				break
			}
		}
		if verifiedKeyID == "" {
			return VerifyResult{}, ErrIndexSignature
		}
	}

	// Stream-decompress with hard 16 MiB cap to defeat gzip bombs.
	gzr, err := gzip.NewReader(bytes.NewReader(indexGzBytes))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("open gzip index: %w", err)
	}
	defer gzr.Close()
	rawJSON, err := io.ReadAll(io.LimitReader(gzr, MaxIndexUncompressedBytes+1))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("decompress index: %w", err)
	}
	if int64(len(rawJSON)) > MaxIndexUncompressedBytes {
		return VerifyResult{}, ErrIndexGzipBomb
	}

	sum := sha256.Sum256(rawJSON)
	gotHex := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotHex, strings.TrimSpace(env.IndexSHA256)) || int64(len(rawJSON)) != env.IndexSize {
		return VerifyResult{}, fmt.Errorf("%w: sha256=%s size=%d", ErrIndexDigestInvalid, gotHex, len(rawJSON))
	}

	var idx RegistryIndex
	if err := json.Unmarshal(rawJSON, &idx); err != nil {
		return VerifyResult{}, fmt.Errorf("decode index.v1.json: %w", err)
	}
	if idx.Serial != env.Serial {
		return VerifyResult{}, fmt.Errorf("index serial %d mismatches envelope serial %d", idx.Serial, env.Serial)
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

func LoadRegistryState(mpvConfigDir string) RegistryState {
	st := RegistryState{MaxSerialBySource: make(map[string]int64)}
	if mpvConfigDir == "" {
		return st
	}
	raw, err := os.ReadFile(RegistryStatePath(mpvConfigDir))
	if err != nil {
		return st
	}
	_ = json.Unmarshal(raw, &st)
	if st.MaxSerialBySource == nil {
		st.MaxSerialBySource = make(map[string]int64)
	}
	return st
}

func SaveRegistryState(mpvConfigDir string, st RegistryState) error {
	if mpvConfigDir == "" {
		return errors.New("empty mpvConfigDir")
	}
	if st.MaxSerialBySource == nil {
		st.MaxSerialBySource = make(map[string]int64)
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	_, err = mpvconf.AtomicWriteFile(RegistryStatePath(mpvConfigDir), append(raw, '\n'))
	return err
}

func fetchRawResource(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if u.Scheme == "file" {
		localPath := u.Path
		if u.Host != "" {
			localPath = "//" + u.Host + localPath
		}
		raw, rerr := os.ReadFile(localPath)
		if rerr != nil {
			return nil, rerr
		}
		if int64(len(raw)) > maxBytes {
			return nil, fmt.Errorf("resource exceeds %d bytes", maxBytes)
		}
		return raw, nil
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")) {
		return nil, fmt.Errorf("refusing insecure non-HTTPS registry URL: %s", rawURL)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBytes)
	}
	return data, nil
}

// FetchSignedIndex fetches index.v1.sig.json + index.v1.json.gz with mirror fallback,
// verifies Ed25519 signature & anti-rollback serial, and advances state.MaxSerialBySource.
func FetchSignedIndex(ctx context.Context, source TapConfig, state *RegistryState, now time.Time) (VerifyResult, error) {
	var bases []string
	if strings.TrimSpace(source.IndexURL) != "" {
		bases = append(bases, strings.TrimRight(strings.TrimSpace(source.IndexURL), "/"))
	}
	for _, m := range source.Mirrors {
		if t := strings.TrimRight(strings.TrimSpace(m), "/"); t != "" {
			bases = append(bases, t)
		}
	}
	if len(bases) == 0 {
		return VerifyResult{}, errors.New("registry source has no URLs")
	}

	var lastMax int64
	if state != nil && state.MaxSerialBySource != nil {
		lastMax = state.MaxSerialBySource[source.ID]
	}

	var lastErr error
	for _, base := range bases {
		sigRaw, serr := fetchRawResource(ctx, base+"/index.v1.sig.json", 256*1024)
		if serr != nil {
			lastErr = serr
			continue
		}
		var env SignatureEnvelope
		if jerr := json.Unmarshal(sigRaw, &env); jerr != nil {
			lastErr = fmt.Errorf("invalid index.v1.sig.json: %w", jerr)
			continue
		}
		gzRaw, gerr := fetchRawResource(ctx, base+"/index.v1.json.gz", MaxIndexUncompressedBytes)
		if gerr != nil {
			lastErr = gerr
			continue
		}
		vr, verr := VerifyIndexBytes(gzRaw, env, source.PublicKeys, lastMax, now, source.AllowUnsigned)
		if verr != nil {
			// Rollback or signature errors are hard security failures — try next mirror only on transport errors,
			// unless another mirror is newer; record security error clearly.
			lastErr = verr
			continue
		}
		vr.MirrorUsed = base
		if state != nil {
			if state.MaxSerialBySource == nil {
				state.MaxSerialBySource = make(map[string]int64)
			}
			if env.Serial > state.MaxSerialBySource[source.ID] {
				state.MaxSerialBySource[source.ID] = env.Serial
			}
		}
		return vr, nil
	}
	if lastErr == nil {
		lastErr = errors.New("failed to fetch signed registry index")
	}
	return VerifyResult{}, lastErr
}
