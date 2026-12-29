package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

type multiStrFlag []string

func (m *multiStrFlag) String() string { return strings.Join(*m, ",") }
func (m *multiStrFlag) Set(v string) error {
	if s := strings.TrimSpace(v); s != "" {
		*m = append(*m, s)
	}
	return nil
}

func introspectMpvVersion(ctx context.Context, mpvBin string) string {
	if mpvBin == "" {
		return ""
	}
	if caps, err := mpvenv.Introspect(ctx, mpvBin); err == nil && caps != nil {
		return caps.Version
	}
	return ""
}

func cmdList(args []string) {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
	asJSON := fs.Bool("json", false, "output JSON lockfile")
	_ = fs.Parse(args)

	env := discoverWithSettings(*mpvConfigDir, "")
	lf := registry.LoadLockfile(env.ConfigDir)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(lf)
		return
	}
	fmt.Printf("mpvhub installed packages (configDir=%s): %d\n", env.ConfigDir, len(lf.Packages))
	ids := make([]string, 0, len(lf.Packages))
	for id := range lf.Packages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		lp := lf.Packages[id]
		extra := ""
		if len(lp.Provides) > 0 {
			extra += " provides=" + strings.Join(lp.Provides, ",")
		}
		if len(lp.RequiredBy) > 0 {
			extra += " requiredBy=" + strings.Join(lp.RequiredBy, ",")
		}
		fmt.Printf("  %-32s %-10s [%-8s] (%s)%s\n", lp.ID, lp.Version, lp.Status, lp.InstallReason, extra)
	}
}

func loadLocalArtifactMeta(artifactMetaPath string) ([]string, []string) {
	if strings.TrimSpace(artifactMetaPath) == "" {
		return nil, nil
	}
	//nolint:gosec // G304: explicit user CLI --artifact-meta path
	rawMeta, merr := os.ReadFile(artifactMetaPath)
	if merr != nil {
		fmt.Fprintf(os.Stderr, "mpvhub install --local: read --artifact-meta: %v\n", merr)
		os.Exit(1)
	}
	var parsed struct {
		Artifact *registry.ArtifactSpec `json:"artifact"`
		// Also accept a raw ArtifactSpec JSON directly
		Executables []string `json:"executables"`
		NativeLibs  []string `json:"nativeLibs"`
	}
	if jerr := json.Unmarshal(rawMeta, &parsed); jerr != nil {
		fmt.Fprintf(os.Stderr, "mpvhub install --local: parse --artifact-meta: %v\n", jerr)
		os.Exit(1)
	}
	if parsed.Artifact != nil {
		return parsed.Artifact.Executables, parsed.Artifact.NativeLibs
	}
	return parsed.Executables, parsed.NativeLibs
}

func runLocalInstall(ctx context.Context, env mpvenv.EnvInfo, fs *flag.FlagSet, artifactMetaPath string, localExecs []string, force bool) {
	if fs.NArg() != 2 {
		fmt.Fprintf(os.Stderr, "usage: mpvhub install --local [--mpv-config-dir=...] [--artifact-meta=pack.json] [--executable=...] <manifest.yaml|json> <archive.tar.gz|zip>\n")
		os.Exit(2)
	}
	pkg, perr := registry.LoadPackageManifestFile(fs.Arg(0))
	if perr != nil {
		fmt.Fprintf(os.Stderr, "mpvhub install --local: %v\n", perr)
		os.Exit(1)
	}
	metaExecs, metaLibs := loadLocalArtifactMeta(artifactMetaPath)
	metaExecs = append(metaExecs, localExecs...)
	mergeLocalArtifactMetadata(&pkg, runtime.GOOS, runtime.GOARCH, metaExecs, metaLibs)
	if _, err := registry.InstallLocalPackage(ctx, registry.ApplyOptions{
		MpvConfigDir:           env.ConfigDir,
		MpvBin:                 env.MpvBin,
		ForceOverwriteModified: force,
		OnProgress:             func(step, detail string) { fmt.Printf("[%s] %s\n", step, detail) },
	}, pkg, fs.Arg(1)); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub install --local failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("OK: locally installed %s@%s into %s\n", pkg.ID, pkg.Version, env.ConfigDir)
}

func resolveCLIInstallRecipe(idx registry.RegistryIndex, shareCode, recipeID string) *registry.RecipeSpec {
	if strings.TrimSpace(shareCode) != "" {
		bundle, serr := registry.DecodeShareCode(shareCode)
		if serr != nil {
			fmt.Fprintf(os.Stderr, "mpvhub install: invalid --share-code: %v\n", serr)
			os.Exit(1)
		}
		rSpec := bundle.ToRecipeSpec()
		return &rSpec
	}
	if recipeID == "" {
		return nil
	}
	for i := range idx.Recipes {
		if idx.Recipes[i].ID == recipeID {
			return &idx.Recipes[i]
		}
	}
	fmt.Fprintf(os.Stderr, "mpvhub install: recipe %q not found\n", recipeID)
	os.Exit(1)
	return nil
}

func cmdInstall(args []string) {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
	mpvBin := fs.String("mpv-bin", "", "optional explicit mpv executable path")
	tapID := fs.String("tap", "official", "registry tap id")
	recipeID := fs.String("recipe", "", "optional starter recipe id")
	shareCode := fs.String("share-code", "", "optional mpvhub1:... portable recipe share code")
	local := fs.Bool("local", false, "install a local developer package: mpvhub install --local <manifest.yaml|json> <archive.tar.gz|zip>")
	artifactMeta := fs.String("artifact-meta", "", "optional JSON file emitted by 'mpvhub-regtool pack' supplying executables/nativeLibs for draft manifests")
	var localExecs multiStrFlag
	fs.Var(&localExecs, "executable", "explicit relative executable path inside local archive (repeatable; --local only)")
	force := fs.Bool("force-overwrite-modified", false, "allow overwriting user-modified non-script-opts files on upgrade")
	_ = fs.Parse(args)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	env := discoverWithSettings(*mpvConfigDir, *mpvBin)
	if *local {
		runLocalInstall(ctx, env, fs, *artifactMeta, localExecs, *force)
		return
	}
	eff := registry.FetchEffectiveIndex(ctx, env.ConfigDir, *tapID)
	if eff.SecurityError != "" {
		fmt.Fprintf(os.Stderr, "mpvhub install security block: %s\n", eff.SecurityError)
		os.Exit(1)
	}
	if eff.PreviewOnly {
		fmt.Fprintf(os.Stderr, "mpvhub install failed: registry unreachable (%s)\n", eff.FetchError)
		os.Exit(1)
	}
	recipe := resolveCLIInstallRecipe(eff.Index, *shareCode, *recipeID)
	lf := registry.LoadLockfile(env.ConfigDir)
	inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
	plan, err := registry.PlanInstall(eff.Index, lf, fs.Args(), recipe, runtime.GOOS, runtime.GOARCH, registry.PlanContext{
		SourceID:      eff.Tap.ID,
		MpvVersion:    introspectMpvVersion(ctx, env.MpvBin),
		MpvhubVersion: registry.AppVersion,
		UserInputKeys: mpvconf.ParseUserInputKeys(inputRaw),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub install plan error: %v\n", err)
		os.Exit(1)
	}
	for _, w := range plan.Warnings {
		fmt.Printf("WARN: %s\n", w)
	}
	if len(plan.Recommendations) > 0 {
		fmt.Printf("INFO: recommended optional packages: %s\n", strings.Join(plan.Recommendations, ", "))
	}
	_, err = registry.ApplyChangePlan(ctx, registry.ApplyOptions{
		MpvConfigDir:           env.ConfigDir,
		MpvBin:                 env.MpvBin,
		IndexExpired:           eff.Expired,
		ForceOverwriteModified: *force,
		OnProgress:             func(step, detail string) { fmt.Printf("[%s] %s\n", step, detail) },
	}, eff.Index, eff.Tap, plan)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub install failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("OK: applied %d action(s) to %s\n", len(plan.Actions), env.ConfigDir)
}

func cmdUpgrade(args []string) {
	fs := flag.NewFlagSet("upgrade", flag.ExitOnError)
	mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
	mpvBin := fs.String("mpv-bin", "", "optional explicit mpv executable path")
	tapID := fs.String("tap", "official", "registry tap id")
	force := fs.Bool("force-overwrite-modified", false, "allow overwriting user-modified non-script-opts files on upgrade")
	_ = fs.Parse(args)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	env := discoverWithSettings(*mpvConfigDir, *mpvBin)
	eff := registry.FetchEffectiveIndex(ctx, env.ConfigDir, *tapID)
	if eff.SecurityError != "" {
		fmt.Fprintf(os.Stderr, "mpvhub upgrade security block: %s\n", eff.SecurityError)
		os.Exit(1)
	}
	if eff.PreviewOnly {
		fmt.Fprintf(os.Stderr, "mpvhub upgrade failed: registry unreachable (%s)\n", eff.FetchError)
		os.Exit(1)
	}
	lf := registry.LoadLockfile(env.ConfigDir)
	inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
	plan, ids, err := registry.PlanUpgradeAll(eff.Index, lf, runtime.GOOS, runtime.GOARCH, registry.PlanContext{
		SourceID:      eff.Tap.ID,
		MpvVersion:    introspectMpvVersion(ctx, env.MpvBin),
		MpvhubVersion: registry.AppVersion,
		UserInputKeys: mpvconf.ParseUserInputKeys(inputRaw),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub upgrade plan error: %v\n", err)
		os.Exit(1)
	}
	if len(ids) == 0 {
		fmt.Println("All installed packages are already up to date.")
		return
	}
	if _, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{
		MpvConfigDir:           env.ConfigDir,
		MpvBin:                 env.MpvBin,
		IndexExpired:           eff.Expired,
		ForceOverwriteModified: *force,
		OnProgress:             func(step, detail string) { fmt.Printf("[%s] %s\n", step, detail) },
	}, eff.Index, eff.Tap, plan); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub upgrade failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("OK: upgraded %d package(s): %s\n", len(ids), strings.Join(ids, ", "))
}

func cmdRemove(args []string) {
	fs := flag.NewFlagSet("remove", flag.ExitOnError)
	mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
	mpvBin := fs.String("mpv-bin", "", "optional explicit mpv executable path")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: mpvhub remove [--mpv-config-dir=...] <namespace/slug>\n")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	env := discoverWithSettings(*mpvConfigDir, *mpvBin)
	lf := registry.LoadLockfile(env.ConfigDir)
	plan, err := registry.PlanRemove(lf, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub remove: %v\n", err)
		os.Exit(1)
	}
	if _, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{
		MpvConfigDir: env.ConfigDir,
		MpvBin:       env.MpvBin,
		OnProgress:   func(step, detail string) { fmt.Printf("[%s] %s\n", step, detail) },
	}, registry.RegistryIndex{}, registry.TapConfig{}, plan); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub remove failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("OK: removed %s\n", fs.Arg(0))
}

func cmdToggle(sub string, args []string) {
	fs := flag.NewFlagSet(sub, flag.ExitOnError)
	mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
	mpvBin := fs.String("mpv-bin", "", "optional explicit mpv executable path")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: mpvhub %s [--mpv-config-dir=...] <namespace/slug>\n", sub)
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	env := discoverWithSettings(*mpvConfigDir, *mpvBin)
	if _, err := registry.SetPackageEnabled(ctx, env.ConfigDir, env.MpvBin, fs.Arg(0), sub == "enable"); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub %s failed: %v\n", sub, err)
		os.Exit(1)
	}
	fmt.Printf("OK: %sd %s\n", sub, fs.Arg(0))
}

func dedupMergeStrings(existing, extra []string) []string {
	seen := make(map[string]bool, len(existing)+len(extra))
	out := make([]string, 0, len(existing)+len(extra))
	for _, list := range [][]string{existing, extra} {
		for _, item := range list {
			s := strings.TrimSpace(item)
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func mergeLocalArtifactMetadata(pkg *registry.PackageManifest, goos, goarch string, metaExecs, metaLibs []string) {
	if pkg == nil || (len(metaExecs) == 0 && len(metaLibs) == 0) {
		return
	}
	if art, aerr := registry.SelectArtifact(*pkg, goos, goarch); aerr == nil && art != nil {
		artCopy := *art
		artCopy.OS = goos
		artCopy.Arch = goarch
		artCopy.Executables = dedupMergeStrings(art.Executables, metaExecs)
		artCopy.NativeLibs = dedupMergeStrings(art.NativeLibs, metaLibs)
		pkg.Artifacts = []registry.ArtifactSpec{artCopy}
		return
	}
	pkg.Artifacts = append(pkg.Artifacts, registry.ArtifactSpec{
		OS:          goos,
		Arch:        goarch,
		Executables: dedupMergeStrings(nil, metaExecs),
		NativeLibs:  dedupMergeStrings(nil, metaLibs),
	})
}

func recordFatalError(runtimeDir, subcmd string, err error) string {
	if err == nil {
		return ""
	}
	dir := strings.TrimSpace(runtimeDir)
	filename := "studio-last-error.log"
	if dir == "" {
		if ens, rerr := runtimehub.EnsureRuntimeDir(); rerr == nil && ens != "" {
			dir = ens
		}
	}
	if dir == "" {
		dir = os.TempDir()
		filename = "mpvhub-last-error.log"
	}
	if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
		dir = os.TempDir()
		filename = "mpvhub-last-error.log"
	}
	target := filepath.Join(dir, filename)
	payload := fmt.Sprintf("timestamp=%s\nversion=%s\nos=%s/%s\nsubcmd=%s\nerror=%s\n",
		time.Now().UTC().Format(time.RFC3339),
		registry.AppVersion,
		runtime.GOOS,
		runtime.GOARCH,
		subcmd,
		err.Error(),
	)
	tmp, terr := os.CreateTemp(dir, ".studio-last-error-*.tmp")
	if terr != nil {
		_ = os.WriteFile(target, []byte(payload), 0o600)
		return target
	}
	tmpName := tmp.Name()
	_ = tmp.Chmod(0o600)
	_, werr := tmp.WriteString(payload)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmpName)
		return ""
	}
	if rerr := os.Rename(tmpName, target); rerr != nil {
		_ = os.Remove(tmpName)
		_ = os.WriteFile(target, []byte(payload), 0o600)
	}
	return target
}
