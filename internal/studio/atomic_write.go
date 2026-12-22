package studio

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

// Type aliases delegating directly to neutral pkg/mpvconf (zero duplication).
type FileRevision = mpvconf.FileRevision
type CASConflictError = mpvconf.CASConflictError

func ReadFileWithRevision(path string) ([]byte, FileRevision, error) {
	return mpvconf.ReadFileWithRevision(path)
}

func AtomicWriteWithCAS(mpvConfigDir, targetPath, snapshotRoot string, content []byte, expected *FileRevision) (FileRevision, *CASConflictError, error) {
	return mpvconf.AtomicWriteWithCAS(mpvConfigDir, targetPath, snapshotRoot, "ext-config-save", content, expected)
}

func resolveExistingBase(p string) (string, error) {
	cur := filepath.Clean(p)
	var tail []string
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return filepath.Clean(real), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p), nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// ResolveSafeScriptOptsPath guarantees relConfig stays strictly inside <mpvConfigDir>/script-opts/,
// including secondary EvalSymlinks boundary checks so symlinks cannot escape script-opts/.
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

	realRoot, err := resolveExistingBase(scriptOptsRoot)
	if err != nil {
		return "", fmt.Errorf("resolve script-opts root: %w", err)
	}
	realFull, err := resolveExistingBase(full)
	if err != nil {
		return "", fmt.Errorf("resolve config target: %w", err)
	}
	realRel, err := filepath.Rel(realRoot, realFull)
	if err != nil || strings.HasPrefix(realRel, "..") || filepath.IsAbs(realRel) {
		return "", fmt.Errorf("symlink escape outside script-opts blocked for %q", relConfig)
	}
	return full, nil
}
