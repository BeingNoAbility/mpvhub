package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

const IndexCacheSoftTTL = 15 * time.Minute

type cachedIndexMeta struct {
	SourceID   string `json:"sourceId"`
	IndexURL   string `json:"indexUrl"`
	MirrorUsed string `json:"mirrorUsed,omitempty"`
	FetchedAt  int64  `json:"fetchedAt"`
}

// IndexCacheDir returns os.UserCacheDir()/mpvhub/registry (overridable via MPVHUB_CACHE_DIR).
func IndexCacheDir() string {
	if env := strings.TrimSpace(os.Getenv("MPVHUB_CACHE_DIR")); env != "" {
		return filepath.Clean(env)
	}
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "mpvhub", "registry")
}

func shouldUseDiskCache(source TapConfig) bool {
	if strings.TrimSpace(os.Getenv("MPVHUB_CACHE_DIR")) != "" {
		return true
	}
	if u, err := url.Parse(strings.TrimSpace(source.IndexURL)); err == nil && isLoopbackHostname(u.Hostname()) {
		// Avoid cross-test interference on ephemeral loopback servers unless MPVHUB_CACHE_DIR is explicitly set.
		return false
	}
	return true
}

func tapCacheDir(source TapConfig) string {
	sum := sha256.Sum256([]byte(source.ID + "\n" + strings.TrimRight(strings.TrimSpace(source.IndexURL), "/")))
	return filepath.Join(IndexCacheDir(), hex.EncodeToString(sum[:8]))
}

// ReadCachedSignedIndex loads raw cached index.v1.json.gz + index.v1.sig.json and ALWAYS
// re-runs full VerifyIndexBytes (Ed25519 + SHA-256 + anti-rollback + anti-freeze) before trusting it.
func ReadCachedSignedIndex(source TapConfig, lastMaxSerial int64, now time.Time) (vr VerifyResult, fetchedAt time.Time, fresh bool, ok bool) {
	if !shouldUseDiskCache(source) {
		return VerifyResult{}, time.Time{}, false, false
	}
	dir := tapCacheDir(source)
	sigRaw, serr := os.ReadFile(filepath.Join(dir, "index.v1.sig.json")) //nolint:gosec // G304: fixed filename inside hash-scoped local registry cache dir
	gzRaw, gerr := os.ReadFile(filepath.Join(dir, "index.v1.json.gz"))   //nolint:gosec // G304: fixed filename inside hash-scoped local registry cache dir
	metaRaw, merr := os.ReadFile(filepath.Join(dir, "meta.json"))        //nolint:gosec // G304: fixed filename inside hash-scoped local registry cache dir
	if serr != nil || gerr != nil || merr != nil {
		return VerifyResult{}, time.Time{}, false, false
	}
	var env SignatureEnvelope
	if json.Unmarshal(sigRaw, &env) != nil {
		return VerifyResult{}, time.Time{}, false, false
	}
	var meta cachedIndexMeta
	if json.Unmarshal(metaRaw, &meta) != nil || meta.FetchedAt <= 0 {
		return VerifyResult{}, time.Time{}, false, false
	}
	res, verr := VerifyIndexBytes(gzRaw, env, source.PublicKeys, lastMaxSerial, now, source.AllowUnsigned)
	if verr != nil {
		return VerifyResult{}, time.Time{}, false, false
	}
	ft := time.Unix(meta.FetchedAt, 0)
	res.MirrorUsed = meta.MirrorUsed
	res.FromCache = true
	res.CachedAt = meta.FetchedAt
	isFresh := !res.Expired && now.Sub(ft) >= 0 && now.Sub(ft) < IndexCacheSoftTTL
	return res, ft, isFresh, true
}

// WriteCachedSignedIndex atomically persists raw signed index bytes + fetch timestamp.
func WriteCachedSignedIndex(source TapConfig, gzRaw, sigRaw []byte, mirrorUsed string, fetchedAt time.Time) error {
	if !shouldUseDiskCache(source) {
		return nil
	}
	dir := tapCacheDir(source)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	writeAtom := func(name string, data []byte) error {
		dst := filepath.Join(dir, name)
		tmp := dst + ".tmp." + runtimehub.NewID(4)
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		if err := runtimehub.AtomicReplaceFile(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return nil
	}
	if err := writeAtom("index.v1.json.gz", gzRaw); err != nil {
		return err
	}
	if err := writeAtom("index.v1.sig.json", sigRaw); err != nil {
		return err
	}
	metaBytes, _ := json.MarshalIndent(cachedIndexMeta{
		SourceID:   source.ID,
		IndexURL:   strings.TrimRight(strings.TrimSpace(source.IndexURL), "/"),
		MirrorUsed: mirrorUsed,
		FetchedAt:  fetchedAt.Unix(),
	}, "", "  ")
	return writeAtom("meta.json", append(metaBytes, '\n'))
}

// ClearIndexCache removes all locally cached registry index snapshots.
func ClearIndexCache() error {
	dir := IndexCacheDir()
	if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// CacheSummary reports how many cached tap entries, total bytes, and newest fetch timestamp exist.
func CacheSummary() (entries int, totalBytes int64, newestFetchedAt int64) {
	root := IndexCacheDir()
	subs, err := os.ReadDir(root)
	if err != nil {
		return 0, 0, 0
	}
	for _, sub := range subs {
		if !sub.IsDir() {
			continue
		}
		d := filepath.Join(root, sub.Name())
		if raw, rerr := os.ReadFile(filepath.Join(d, "meta.json")); rerr == nil { //nolint:gosec // G304: fixed meta.json filename inside local registry cache dir
			var meta cachedIndexMeta
			if json.Unmarshal(raw, &meta) == nil && meta.FetchedAt > 0 {
				entries++
				if meta.FetchedAt > newestFetchedAt {
					newestFetchedAt = meta.FetchedAt
				}
			}
		}
		if files, ferr := os.ReadDir(d); ferr == nil {
			for _, f := range files {
				if info, ierr := f.Info(); ierr == nil && !info.IsDir() {
					totalBytes += info.Size()
				}
			}
		}
	}
	return entries, totalBytes, newestFetchedAt
}
