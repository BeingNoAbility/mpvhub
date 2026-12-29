package mpvconf

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

const (
	utf8BOM          = "\xEF\xBB\xBF"
	maxRetainedSnaps = 30
)

// FileFormat remembers UTF-8 BOM and CRLF/LF line endings so writes preserve exact original encoding.
type FileFormat struct {
	HasBOM  bool
	UseCRLF bool
}

// FileRevision uniquely identifies a file's state for CAS optimistic locking.
// MtimeUnixMilli uses 13-digit Unix milliseconds (strictly within JS Number.MAX_SAFE_INTEGER)
// and CAS equality compares exact file existence + SHA-256 content hash.
type FileRevision struct {
	Path           string `json:"path"`
	Exists         bool   `json:"exists"`
	MtimeUnixMilli int64  `json:"mtimeUnixMilli"`
	SHA256         string `json:"sha256"`
}

// Matches returns true iff actual has the same existence and byte-for-byte SHA-256 content as expected.
func (expected FileRevision) Matches(actual FileRevision) bool {
	if expected.Exists != actual.Exists {
		return false
	}
	if !actual.Exists {
		return true
	}
	return expected.SHA256 == actual.SHA256
}

// CASConflictError is returned with HTTP 409 when a file changed externally since last read.
type CASConflictError struct {
	ExpectedRevision     FileRevision `json:"expectedRevision"`
	ActualRevision       FileRevision `json:"actualRevision"`
	DiskDiffFromExpected string       `json:"diskDiffFromExpected,omitempty"`
	CurrentDiskText      string       `json:"currentDiskText,omitempty"`
	SecretsRedacted      bool         `json:"secretsRedacted,omitempty"`
}

func (e *CASConflictError) Error() string {
	return "file modified externally (CAS conflict)"
}

// SnapshotMeta describes a transactional backup under ~~/.mpvhub/snapshots/<id>/.
type SnapshotMeta struct {
	ID        string            `json:"id"`
	Reason    string            `json:"reason"`
	CreatedAt int64             `json:"createdAt"`
	Files     []SnapshotFileRef `json:"files"`
}

type SnapshotFileRef struct {
	RelPath  string      `json:"relPath"`
	Existed  bool        `json:"existed"`
	Mode     os.FileMode `json:"mode,omitempty"`
	SHA256   string      `json:"sha256,omitempty"`
	SnapFile string      `json:"snapFile,omitempty"`
}

// DetectFormat inspects UTF-8 BOM and CRLF usage and returns normalized LF content without BOM.
func DetectFormat(raw []byte) (string, FileFormat) {
	var f FileFormat
	if bytes.HasPrefix(raw, []byte(utf8BOM)) {
		f.HasBOM = true
		raw = raw[len(utf8BOM):]
	}
	if bytes.Contains(raw, []byte("\r\n")) {
		f.UseCRLF = true
	}
	norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
	return norm, f
}

// ApplyFormat reapplies remembered UTF-8 BOM and CRLF line endings to normalized LF text.
func ApplyFormat(norm string, f FileFormat) []byte {
	out := norm
	if f.UseCRLF {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if f.HasBOM {
		out = utf8BOM + out
	}
	return []byte(out)
}

// ResolveWriteTarget preserves dotfiles symlinks (GNU Stow / Nix / chezmoi) by locating the
// real target file so atomic rename replaces the target without destroying the symlink.
func ResolveWriteTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return path, nil
		}
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		realTarget, rerr := filepath.EvalSymlinks(path)
		if rerr != nil {
			return "", fmt.Errorf("cannot resolve symlink target for %s: %w", path, rerr)
		}
		return realTarget, nil
	}
	return path, nil
}

// ReadFileWithRevision reads raw bytes and CAS revision tuple (mtime, sha256), following symlinks cleanly.
func ReadFileWithRevision(path string) ([]byte, FileRevision, error) {
	realPath, err := ResolveWriteTarget(path)
	if err != nil {
		return nil, FileRevision{Path: path}, err
	}
	st, err := os.Stat(realPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, FileRevision{Path: path, Exists: false}, nil
		}
		return nil, FileRevision{Path: path}, err
	}
	raw, err := os.ReadFile(realPath) //nolint:gosec // G304: realPath is resolved from validated mpv config path
	if err != nil {
		return nil, FileRevision{Path: path}, err
	}
	sum := sha256.Sum256(raw)
	return raw, FileRevision{
		Path:           path,
		Exists:         true,
		MtimeUnixMilli: st.ModTime().UnixMilli(),
		SHA256:         hex.EncodeToString(sum[:]),
	}, nil
}

// AtomicWriteFile writes content to a temp file in the real target directory with fsync and atomically replaces it.
func AtomicWriteFile(targetPath string, content []byte) (FileRevision, error) {
	return AtomicWriteFileMode(targetPath, content, 0)
}

// AtomicWriteFileMode writes content atomically; when forceMode != 0 (e.g. 0o600 for secret configs),
// it strictly applies forceMode instead of inheriting prior world-readable permissions.
func AtomicWriteFileMode(targetPath string, content []byte, forceMode os.FileMode) (FileRevision, error) {
	realTarget, err := ResolveWriteTarget(targetPath)
	if err != nil {
		return FileRevision{}, err
	}
	parentDir := filepath.Dir(realTarget)
	if err = os.MkdirAll(parentDir, 0o750); err != nil {
		return FileRevision{}, err
	}

	var existingMode os.FileMode
	if st, serr := os.Stat(realTarget); serr == nil && !st.IsDir() {
		existingMode = st.Mode().Perm()
	}

	tmpFile, err := os.CreateTemp(parentDir, ".mpvhub-tmp-*")
	if err != nil {
		if os.IsPermission(err) || strings.Contains(strings.ToLower(err.Error()), "read-only") {
			return FileRevision{}, fmt.Errorf("target directory is read-only (%s); copy symlink target into a writable config file first: %w", parentDir, err)
		}
		return FileRevision{}, err
	}
	tmpPath := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}
	if forceMode != 0 {
		_ = tmpFile.Chmod(forceMode)
	} else if existingMode != 0 {
		_ = tmpFile.Chmod(existingMode)
	} else {
		_ = tmpFile.Chmod(0o644)
	}
	if _, err = tmpFile.Write(content); err != nil {
		cleanup()
		return FileRevision{}, err
	}
	if err = tmpFile.Sync(); err != nil {
		cleanup()
		return FileRevision{}, err
	}
	if err = tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return FileRevision{}, err
	}
	if err = atomicReplace(tmpPath, realTarget); err != nil {
		_ = os.Remove(tmpPath)
		return FileRevision{}, err
	}
	_, rev, err := ReadFileWithRevision(targetPath)
	return rev, err
}

// AtomicWriteWithCAS checks expected revision, creates a snapshot backup relative to mpvConfigDir
// (if snapshotRoot != ""), and atomically writes content while preserving symlinks & permissions.
func AtomicWriteWithCAS(mpvConfigDir, targetPath, snapshotRoot, reason string, content []byte, expected *FileRevision) (FileRevision, *CASConflictError, error) {
	return AtomicWriteWithCASMode(mpvConfigDir, targetPath, snapshotRoot, reason, content, expected, 0, false)
}

// AtomicWriteWithCASMode extends AtomicWriteWithCAS with explicit file permission enforcement
// (e.g. 0o600) and optional 409 conflict redaction so secret-bearing files never leak plaintext on conflict.
func AtomicWriteWithCASMode(mpvConfigDir, targetPath, snapshotRoot, reason string, content []byte, expected *FileRevision, forceMode os.FileMode, redactSecretsOnConflict bool) (FileRevision, *CASConflictError, error) {
	curBytes, curRev, err := ReadFileWithRevision(targetPath)
	if err != nil {
		return FileRevision{}, nil, err
	}
	if expected != nil && !expected.Matches(curRev) {
		conflict := &CASConflictError{
			ExpectedRevision: *expected,
			ActualRevision:   curRev,
		}
		if redactSecretsOnConflict {
			conflict.SecretsRedacted = true
		} else {
			conflict.DiskDiffFromExpected = ComputeUnifiedDiff(string(curBytes), string(content), filepath.Base(targetPath))
			conflict.CurrentDiskText = string(curBytes)
		}
		return FileRevision{}, conflict, nil
	}

	if snapshotRoot != "" {
		baseDir := strings.TrimSpace(mpvConfigDir)
		relPath := filepath.Base(targetPath)
		if baseDir != "" {
			if r, rerr := filepath.Rel(baseDir, targetPath); rerr == nil && !strings.HasPrefix(r, "..") && !filepath.IsAbs(r) {
				relPath = filepath.ToSlash(r)
			} else {
				baseDir = filepath.Dir(targetPath)
			}
		} else {
			baseDir = filepath.Dir(targetPath)
		}
		if _, serr := CreateSnapshot(baseDir, snapshotRoot, reason, []string{relPath}); serr != nil {
			return FileRevision{}, nil, fmt.Errorf("create snapshot: %w", serr)
		}
	}
	rev, werr := AtomicWriteFileMode(targetPath, content, forceMode)
	return rev, nil, werr
}

// SnapshotsDir returns ~~/.mpvhub/snapshots for an mpv config directory.
func SnapshotsDir(mpvConfigDir string) string {
	return filepath.Join(mpvConfigDir, ".mpvhub", "snapshots")
}

// CreateSnapshot records the exact pre-change state of relPaths under mpvConfigDir into snapshotRoot.
func CreateSnapshot(mpvConfigDir, snapshotRoot, reason string, relPaths []string) (SnapshotMeta, error) {
	return createSnapshot(mpvConfigDir, snapshotRoot, reason, relPaths, "")
}

func createSnapshot(mpvConfigDir, snapshotRoot, reason string, relPaths []string, protectSnapshotID string) (SnapshotMeta, error) {
	if snapshotRoot == "" {
		snapshotRoot = SnapshotsDir(mpvConfigDir)
	}
	id := time.Now().Format("20060102-150405") + "-" + runtimehub.NewID(3)
	snapDir := filepath.Join(snapshotRoot, id)
	if err := os.MkdirAll(snapDir, 0o700); err != nil {
		return SnapshotMeta{}, err
	}
	meta := SnapshotMeta{
		ID:        id,
		Reason:    reason,
		CreatedAt: time.Now().UnixMilli(),
	}
	for i, rel := range relPaths {
		cleanRel := filepath.ToSlash(filepath.Clean(rel))
		full := filepath.Join(mpvConfigDir, filepath.FromSlash(cleanRel))
		raw, rev, err := ReadFileWithRevision(full)
		if err != nil {
			_ = os.RemoveAll(snapDir)
			return SnapshotMeta{}, fmt.Errorf("read file for snapshot %s: %w", cleanRel, err)
		}
		ref := SnapshotFileRef{
			RelPath: cleanRel,
			Existed: rev.Exists,
			SHA256:  rev.SHA256,
		}
		if rev.Exists {
			if realPath, rerr := ResolveWriteTarget(full); rerr == nil {
				if st, serr := os.Stat(realPath); serr == nil && !st.IsDir() {
					ref.Mode = st.Mode().Perm()
				}
			}
			sf := fmt.Sprintf("f%02d_%s", i, filepath.Base(cleanRel))
			if werr := os.WriteFile(filepath.Join(snapDir, sf), raw, 0o600); werr != nil {
				_ = os.RemoveAll(snapDir)
				return SnapshotMeta{}, fmt.Errorf("write snapshot payload %s: %w", cleanRel, werr)
			}
			ref.SnapFile = sf
		}
		meta.Files = append(meta.Files, ref)
	}
	rawMeta, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		_ = os.RemoveAll(snapDir)
		return SnapshotMeta{}, err
	}
	if err := os.WriteFile(filepath.Join(snapDir, "meta.json"), rawMeta, 0o600); err != nil {
		_ = os.RemoveAll(snapDir)
		return SnapshotMeta{}, err
	}
	pruneOldSnapshots(snapshotRoot, protectSnapshotID, id)
	return meta, nil
}

func pruneOldSnapshots(snapshotRoot string, protectIDs ...string) {
	entries, err := os.ReadDir(snapshotRoot)
	if err != nil || len(entries) <= maxRetainedSnaps {
		return
	}
	protected := make(map[string]bool, len(protectIDs))
	for _, pid := range protectIDs {
		if pid != "" {
			protected[pid] = true
		}
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	toRemove := len(dirs) - maxRetainedSnaps
	for _, d := range dirs {
		if toRemove <= 0 {
			break
		}
		if protected[d] {
			continue
		}
		_ = os.RemoveAll(filepath.Join(snapshotRoot, d))
		toRemove--
	}
}

// ListSnapshots lists snapshots newest-first.
func ListSnapshots(mpvConfigDir string) ([]SnapshotMeta, error) {
	root := SnapshotsDir(mpvConfigDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []SnapshotMeta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(root, e.Name(), "meta.json")) //nolint:gosec // G304: e.Name() is a snapshot dir from os.ReadDir(SnapshotsDir)
		if rerr != nil {
			continue
		}
		var m SnapshotMeta
		if json.Unmarshal(raw, &m) == nil && m.ID != "" {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// RollbackSnapshot atomically restores all files captured in snapshotID (preserving symlinks).
func RollbackSnapshot(mpvConfigDir, snapshotID string) (SnapshotMeta, error) {
	if snapshotID == "" || strings.ContainsAny(snapshotID, `/\.`) {
		return SnapshotMeta{}, errors.New("invalid snapshot id")
	}
	snapDir := filepath.Join(SnapshotsDir(mpvConfigDir), snapshotID)
	rawMeta, err := os.ReadFile(filepath.Join(snapDir, "meta.json")) //nolint:gosec // G304: snapshotID is validated against path separators and dots
	if err != nil {
		return SnapshotMeta{}, err
	}
	var meta SnapshotMeta
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return SnapshotMeta{}, err
	}

	// Read and validate ALL target snapshot files into memory BEFORE creating the pre-rollback
	// snapshot so rolling back the oldest of maxRetainedSnaps snapshots NEVER deletes its own
	// files during pruning, and corrupt/traversal snapshot entries fail before mutating disk.
	type pendingRestore struct {
		dst     string
		existed bool
		mode    os.FileMode
		data    []byte
	}
	var pending []pendingRestore
	var rels []string
	for _, f := range meta.Files {
		cleanRel := filepath.ToSlash(filepath.Clean(f.RelPath))
		if f.RelPath == "" || strings.Contains(f.RelPath, "..") || strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(f.RelPath) {
			continue
		}
		item := pendingRestore{
			dst:     filepath.Join(mpvConfigDir, filepath.FromSlash(cleanRel)),
			existed: f.Existed,
			mode:    f.Mode,
		}
		if f.Existed {
			if f.SnapFile == "" || strings.ContainsAny(f.SnapFile, `/\`) || f.SnapFile == "." || f.SnapFile == ".." || filepath.Base(f.SnapFile) != f.SnapFile {
				return SnapshotMeta{}, fmt.Errorf("invalid snapshot file reference %q", f.SnapFile)
			}
			data, rerr := os.ReadFile(filepath.Join(snapDir, f.SnapFile)) //nolint:gosec // G304: f.SnapFile is validated as a bare filename inside snapDir
			if rerr != nil {
				return SnapshotMeta{}, rerr
			}
			item.data = data
		}
		pending = append(pending, item)
		rels = append(rels, cleanRel)
	}

	// Backup current state before rolling back so rollback itself is undoable,
	// protecting snapshotID from retention pruning during pre-rollback backup.
	if _, serr := createSnapshot(mpvConfigDir, SnapshotsDir(mpvConfigDir), "pre-rollback:"+snapshotID, rels, snapshotID); serr != nil {
		return SnapshotMeta{}, fmt.Errorf("create pre-rollback snapshot: %w", serr)
	}

	for _, item := range pending {
		if !item.existed {
			_ = os.Remove(item.dst)
			continue
		}
		if _, werr := AtomicWriteFileMode(item.dst, item.data, item.mode); werr != nil {
			return SnapshotMeta{}, werr
		}
	}
	return meta, nil
}
