package registry

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

// EffectiveIndexResult bundles the resolved tap, verified (or offline preview) index, and status metadata.
type EffectiveIndexResult struct {
	Tap           TapConfig         `json:"tap"`
	Taps          []TapConfig       `json:"taps"`
	Index         RegistryIndex     `json:"index"`
	Envelope      SignatureEnvelope `json:"envelope"`
	VerifiedKeyID string            `json:"verifiedKeyId,omitempty"`
	Unsigned      bool              `json:"unsigned,omitempty"`
	Expired       bool              `json:"expired"`
	FreezeWarning string            `json:"freezeWarning,omitempty"`
	MirrorUsed    string            `json:"mirrorUsed,omitempty"`
	PreviewOnly   bool              `json:"previewOnly"`
	FromCache     bool              `json:"fromCache,omitempty"`
	StaleCache    bool              `json:"staleCache,omitempty"`
	CachedAt      int64             `json:"cachedAt,omitempty"`
	SecurityError string            `json:"securityError,omitempty"`
	FetchError    string            `json:"fetchError,omitempty"`
	StateWarning  string            `json:"stateWarning,omitempty"`
}

// ResolveTaps returns the official tap (honoring optional MPVHUB_REGISTRY_* env overrides)
// followed by any user-configured 3rd-party Taps from ~~/.mpvhub/registry-state.json.
func ResolveTaps(state RegistryState) []TapConfig {
	official := DefaultOfficialTap()
	if envURL := strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_URL")); envURL != "" {
		official.IndexURL = envURL
		official.Mirrors = nil
	}
	if envKeys := strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_PUBKEY")); envKeys != "" {
		var keys []TrustedKey
		for _, item := range strings.Split(envKeys, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			parts := strings.SplitN(item, ":", 2)
			if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
				keys = append(keys, TrustedKey{
					KeyID:        strings.TrimSpace(parts[0]),
					PublicKeyHex: strings.TrimSpace(parts[1]),
				})
			}
		}
		if len(keys) > 0 {
			official.PublicKeys = keys
		}
	}
	if strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_ALLOW_UNSIGNED")) == "1" {
		official.AllowUnsigned = true
	}

	out := []TapConfig{official}
	for _, t := range state.Taps {
		if t.ID != "" && t.ID != "official" {
			t.Official = false
			out = append(out, t)
		}
	}
	return out
}

// IsSecurityError reports whether an error is a hard cryptographic, validation, or anti-rollback failure.
func IsSecurityError(err error) bool {
	return errors.Is(err, ErrIndexRollback) ||
		errors.Is(err, ErrIndexSignature) ||
		errors.Is(err, ErrIndexGzipBomb) ||
		errors.Is(err, ErrIndexDigestInvalid) ||
		errors.Is(err, ErrIndexValidation)
}

// FetchEffectiveIndex fetches and verifies the selected tap's signed index, persisting anti-rollback
// maxSerial state on success. On transient network errors for the official tap, falls back to the
// built-in read-only preview catalog so users can browse offline while still blocking unverified installs.
func FetchEffectiveIndex(ctx context.Context, mpvConfigDir, tapID string) EffectiveIndexResult {
	return FetchEffectiveIndexWithOptions(ctx, mpvConfigDir, tapID, FetchOptions{})
}

// FetchEffectiveIndexWithOptions fetches and verifies the selected tap's signed index with cache control.
func FetchEffectiveIndexWithOptions(ctx context.Context, mpvConfigDir, tapID string, opts FetchOptions) EffectiveIndexResult {
	state := LoadRegistryState(mpvConfigDir)
	taps := ResolveTaps(state)

	selected := taps[0]
	if tapID != "" {
		for _, t := range taps {
			if t.ID == tapID {
				selected = t
				break
			}
		}
	}

	res := EffectiveIndexResult{
		Tap:  selected,
		Taps: taps,
	}

	vr, err := FetchSignedIndexWithOptions(ctx, selected, &state, time.Now(), opts)
	if err == nil {
		if serr := BumpMaxSerial(mpvConfigDir, selected.ID, vr.Envelope.Serial); serr != nil {
			res.StateWarning = "Failed to persist anti-rollback maxSerial state: " + serr.Error()
		}
		res.Index = vr.Index
		res.Envelope = vr.Envelope
		res.VerifiedKeyID = vr.VerifiedKeyID
		res.Unsigned = vr.Unsigned
		res.Expired = vr.Expired
		res.FreezeWarning = vr.FreezeWarning
		res.MirrorUsed = vr.MirrorUsed
		res.FromCache = vr.FromCache
		res.StaleCache = vr.StaleCache
		res.CachedAt = vr.CachedAt
		res.PreviewOnly = false
		return res
	}

	if IsSecurityError(err) {
		res.SecurityError = err.Error()
		res.FetchError = err.Error()
		res.PreviewOnly = true
		if selected.Official {
			res.Index = BuiltinPreviewIndex()
		}
		return res
	}

	res.FetchError = err.Error()
	res.PreviewOnly = true
	if selected.Official {
		res.Index = BuiltinPreviewIndex()
	}
	return res
}
