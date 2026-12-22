package studio

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvconf"
)

// Type aliases delegating directly to neutral daemon/pkg/mpvconf (zero duplication).
type FileRevision = mpvconf.FileRevision
type CASConflictError = mpvconf.CASConflictError

func ReadFileWithRevision(path string) ([]byte, FileRevision, error) {
	return mpvconf.ReadFileWithRevision(path)
}

func AtomicWriteWithCAS(targetPath, snapshotRoot string, content []byte, expected *FileRevision) (FileRevision, *CASConflictError, error) {
	return mpvconf.AtomicWriteWithCAS(targetPath, snapshotRoot, "ext-config-save", content, expected)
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
