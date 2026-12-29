package mpvenv

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func isWindowsAppsPath(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	sl := strings.ToLower(filepath.ToSlash(filepath.Clean(p)))
	return strings.Contains(sl, "/microsoft/windowsapps/") || strings.HasSuffix(sl, "/microsoft/windowsapps")
}

func windowsPathExts() []string {
	raw := strings.TrimSpace(os.Getenv("PATHEXT"))
	if raw == "" {
		return []string{".com", ".exe", ".bat", ".cmd"}
	}
	var exts []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ";") {
		e := strings.ToLower(strings.TrimSpace(part))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		if !seen[e] {
			seen[e] = true
			exts = append(exts, e)
		}
	}
	if len(exts) == 0 {
		return []string{".com", ".exe", ".bat", ".cmd"}
	}
	return exts
}

func findExecutableInDirWindows(dir, name string) string {
	hasExt := filepath.Ext(name) != ""
	var tries []string
	if hasExt {
		tries = append(tries, filepath.Join(dir, name))
	}
	for _, ext := range windowsPathExts() {
		tries = append(tries, filepath.Join(dir, name+ext))
	}
	for _, cand := range tries {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() { //nolint:gosec // G703: cand is built from PATH directory entries to locate executable
			return cand
		}
	}
	return ""
}

func scanPathCandidatesWindows(name string, allowWindowsApps bool, add func(string)) {
	for _, rawDir := range filepath.SplitList(os.Getenv("PATH")) {
		dir := strings.Trim(strings.TrimSpace(rawDir), `"`)
		if dir == "" {
			continue
		}
		if !allowWindowsApps && isWindowsAppsPath(dir) {
			continue
		}
		if found := findExecutableInDirWindows(dir, name); found != "" {
			add(found)
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		add(p)
	}
}

func scanPathCandidatesUnix(name string, add func(string)) {
	for _, rawDir := range filepath.SplitList(os.Getenv("PATH")) {
		if rawDir == "" {
			continue
		}
		cand := filepath.Join(rawDir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 { //nolint:gosec // G703: cand is built from PATH directory entries to locate executable
			add(cand)
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		add(p)
	}
}

// resolveCandidatesSkippingWindowsApps returns all candidate binary paths for name across PATH.
// On Windows it skips Microsoft Store WindowsApps alias stubs unless allowWindowsApps is true,
// and on all platforms it inspects every directory in PATH so an earlier broken stub or Python 2
// binary never shadows a genuine interpreter/tool installed later in PATH.
func resolveCandidatesSkippingWindowsApps(name string, allowWindowsApps bool) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	add := func(p string) {
		p = filepath.Clean(strings.TrimSpace(p))
		if p == "" {
			return
		}
		if runtime.GOOS == "windows" && !allowWindowsApps && isWindowsAppsPath(p) {
			return
		}
		key := p
		if runtime.GOOS == "windows" {
			key = strings.ToLower(p)
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, p)
		}
	}

	if strings.ContainsAny(name, `/\`) {
		if p, err := exec.LookPath(name); err == nil {
			add(p)
		} else if st, serr := os.Stat(name); serr == nil && !st.IsDir() { //nolint:gosec // G703: checks existence of configured binary path
			add(name)
		}
		return out
	}

	if runtime.GOOS == "windows" {
		scanPathCandidatesWindows(name, allowWindowsApps, add)
	} else {
		scanPathCandidatesUnix(name, add)
	}
	return out
}

func probePython3(ctx context.Context, binPath string, prefixArgs []string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false
	}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	args := make([]string, 0, len(prefixArgs)+1)
	args = append(args, prefixArgs...)
	args = append(args, "--version")
	cmd := exec.CommandContext(pctx, binPath, args...) //nolint:gosec // G204: probes discovered Python candidate with --version
	applyHiddenWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "python 3.")
}

// DiscoverPython3 locates a working Python 3 interpreter, honoring MPVHUB_PYTHON_BIN,
// skipping Windows Microsoft Store App Execution Alias stubs under \Microsoft\WindowsApps\,
// and verifying candidate binaries via `--version` (with CREATE_NO_WINDOW on Windows).
func DiscoverPython3() (string, []string, bool) {
	return DiscoverPython3Context(context.Background())
}

// DiscoverPython3Context behaves identically to DiscoverPython3 while honoring ctx cancellation.
func DiscoverPython3Context(ctx context.Context) (string, []string, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return "", nil, false
	}

	if envBin := strings.TrimSpace(os.Getenv("MPVHUB_PYTHON_BIN")); envBin != "" {
		for _, p := range resolveCandidatesSkippingWindowsApps(envBin, true) {
			if probePython3(ctx, p, nil) {
				return p, nil, true
			}
		}
	}

	type cand struct {
		bin  string
		args []string
	}
	var cands []cand
	if runtime.GOOS == "windows" {
		cands = []cand{
			{bin: "py", args: []string{"-3"}},
			{bin: "python"},
			{bin: "python3"},
		}
	} else {
		cands = []cand{
			{bin: "python3"},
			{bin: "python"},
		}
	}

	for _, c := range cands {
		if ctx.Err() != nil {
			return "", nil, false
		}
		for _, p := range resolveCandidatesSkippingWindowsApps(c.bin, false) {
			if probePython3(ctx, p, c.args) {
				return p, append([]string(nil), c.args...), true
			}
		}
	}
	return "", nil, false
}

// CheckSystemDep checks whether an external CLI tool required by a plugin is genuinely available.
// "python3" and "python" delegate to DiscoverPython3 (probing --version and skipping broken
// WindowsApps Store stubs); other binaries use PATH lookup skipping WindowsApps stubs on Windows.
func CheckSystemDep(name string) bool {
	dep := strings.TrimSpace(name)
	if dep == "" {
		return false
	}
	low := strings.ToLower(strings.TrimSuffix(dep, ".exe"))
	if low == "python3" || low == "python" {
		_, _, ok := DiscoverPython3()
		return ok
	}
	return len(resolveCandidatesSkippingWindowsApps(dep, false)) > 0
}
