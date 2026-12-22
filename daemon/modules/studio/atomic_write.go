package studio

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/runtimehub"
)

// FileRevision uniquely identifies a file's state for CAS optimistic locking.
type FileRevision struct {
	Path          string `json:"path"`
	Exists        bool   `json:"exists"`
	MtimeUnixNano int64  `json:"mtimeUnixNano"`
	SHA256        string `json:"sha256"`
}

// CASConflictError is returned with HTTP 409 when a file changed externally since read.
type CASConflictError struct {
	ExpectedRevision FileRevision `json:"expectedRevision"`
	ActualRevision   FileRevision `json:"actualRevision"`
	CurrentDiskText  string       `json:"currentDiskText"`
}

func (e *CASConflictError) Error() string {
	return "file modified externally (CAS conflict)"
}

// resolveWriteTarget preserves dotfiles symlinks (GNU Stow / Nix / chezmoi) by locating the real file
// and replacing it in its own parent directory rather than clobbering the symlink.
func resolveWriteTarget(path string) (string, error) {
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

// ReadFileWithRevision reads a file and returns its CAS revision tuple (mtime, sha256).
func ReadFileWithRevision(path string) ([]byte, FileRevision, error) {
	realPath, err := resolveWriteTarget(path)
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
	raw, err := os.ReadFile(realPath)
	if err != nil {
		return nil, FileRevision{Path: path}, err
	}
	sum := sha256.Sum256(raw)
	return raw, FileRevision{
		Path:          path,
		Exists:        true,
		MtimeUnixNano: st.ModTime().UnixNano(),
		SHA256:        hex.EncodeToString(sum[:]),
	}, nil
}

// AtomicWriteWithCAS verifies CAS revision, creates a snapshot backup when snapshotRoot != "",
// writes to a temp file in the real target directory with fsync, and atomically replaces the target.
func AtomicWriteWithCAS(targetPath, snapshotRoot string, content []byte, expected *FileRevision) (FileRevision, *CASConflictError, error) {
	curBytes, curRev, err := ReadFileWithRevision(targetPath)
	if err != nil {
		return FileRevision{}, nil, err
	}
	if expected != nil {
		if expected.Exists != curRev.Exists ||
			(curRev.Exists && (expected.SHA256 != curRev.SHA256 || (expected.MtimeUnixNano != 0 && expected.MtimeUnixNano != curRev.MtimeUnixNano))) {
			return FileRevision{}, &CASConflictError{
				ExpectedRevision: *expected,
				ActualRevision:   curRev,
				CurrentDiskText:  string(curBytes),
			}, nil
		}
	}

	realTarget, err := resolveWriteTarget(targetPath)
	if err != nil {
		return FileRevision{}, nil, err
	}
	parentDir := filepath.Dir(realTarget)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return FileRevision{}, nil, err
	}

	// Create transactional snapshot of previous file state when overwriting.
	if snapshotRoot != "" && curRev.Exists {
		snapDir := filepath.Join(snapshotRoot, time.Now().Format("20060102-150405")+"-"+runtimehub.NewID(3))
		if serr := os.MkdirAll(snapDir, 0o700); serr == nil {
			_ = os.WriteFile(filepath.Join(snapDir, filepath.Base(targetPath)), curBytes, 0o600)
		}
	}

	tmpFile, err := os.CreateTemp(parentDir, ".mpvhub-tmp-*")
	if err != nil {
		if os.IsPermission(err) || strings.Contains(strings.ToLower(err.Error()), "read-only") {
			return FileRevision{}, nil, fmt.Errorf("target directory is read-only (%s); copy symlink target into a writable config file first: %w", parentDir, err)
		}
		return FileRevision{}, nil, err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmpFile.Write(content); err != nil {
		cleanupTmp()
		return FileRevision{}, nil, err
	}
	if err := tmpFile.Sync(); err != nil {
		cleanupTmp()
		return FileRevision{}, nil, err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return FileRevision{}, nil, err
	}
	if err := atomicReplaceFile(tmpPath, realTarget); err != nil {
		_ = os.Remove(tmpPath)
		return FileRevision{}, nil, err
	}

	_, nextRev, err := ReadFileWithRevision(targetPath)
	if err != nil {
		return FileRevision{}, nil, err
	}
	return nextRev, nil, nil
}

// ResolveSafeScriptOptsPath guarantees relConfig stays strictly inside <mpvConfigDir>/script-opts/.
func ResolveSafeScriptOptsPath(mpvConfigDir, relConfig string) (string, error) {
	base := strings.TrimSpace(mpvConfigDir)
	if base == "" {
		return "", errors.New("mpv config directory is unknown")
	}
	cleanRel := filepath.ToSlash(filepath.Clean(strings.TrimPrefix(strings.TrimSpace(relConfig), "~~/")))
	if !strings.HasPrefix(cleanRel, "script-opts/") || strings.Contains(cleanRel, "..") {
		return "", fmt.Errorf("extension configFile %q must be inside script-opts/", relConfig)
	}
	scriptOptsRoot := filepath.Clean(filepath.Join(base, "script-opts"))
	full := filepath.Clean(filepath.Join(base, filepath.FromSlash(cleanRel)))
	relCheck, err := filepath.Rel(scriptOptsRoot, full)
	if err != nil || strings.HasPrefix(relCheck, "..") || filepath.IsAbs(relCheck) {
		return "", fmt.Errorf("path traversal blocked for %q", relConfig)
	}
	return full, nil
}
