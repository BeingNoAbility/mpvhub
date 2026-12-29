package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/internal/studio"
	"github.com/BeingNoAbility/mpvhub/lua"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
	"github.com/BeingNoAbility/mpvhub/webui"
)

func discoverWithSettings(cfgDirFlag, mpvBinFlag string) mpvenv.EnvInfo {
	st := settings.Load()
	cfgDir := strings.TrimSpace(cfgDirFlag)
	fromSettings := false
	if cfgDir == "" && strings.TrimSpace(st.MpvConfigDir) != "" {
		cfgDir = strings.TrimSpace(st.MpvConfigDir)
		fromSettings = true
	}
	mpvBin := strings.TrimSpace(mpvBinFlag)
	if mpvBin == "" {
		mpvBin = strings.TrimSpace(st.MpvBin)
	}
	env := mpvenv.Discover(cfgDir, mpvBin)
	if fromSettings && env.ConfigSource == "online" {
		env.ConfigSource = "settings"
	}
	return env
}

type multiStrFlag []string

func (m *multiStrFlag) String() string { return strings.Join(*m, ",") }
func (m *multiStrFlag) Set(v string) error {
	if s := strings.TrimSpace(v); s != "" {
		*m = append(*m, s)
	}
	return nil
}

func main() {
	// Sync machine-level proxy/mirror preferences for all CLI & Studio commands.
	loadedSettings := settings.Load()
	registry.SetNetworkConfig(registry.NetworkConfig{
		ProxyMode:    loadedSettings.ProxyMode,
		ProxyURL:     loadedSettings.ProxyURL,
		GithubMirror: loadedSettings.GithubMirror,
	})

	sub := "studio"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" {
		if isHelpToken(args[0]) {
			if args[0] == "help" && len(args) > 1 && args[1] != "" && !isHelpToken(args[1]) {
				sub = args[1]
				args = []string{"--help"}
			} else {
				printTopLevelUsage(os.Stdout)
				return
			}
		} else if args[0][0] != '-' {
			sub = args[0]
			args = args[1:]
		}
	}

	switch sub {
	case "print-runtime-dir":
		if len(args) > 0 && isHelpToken(args[0]) {
			fmt.Fprintln(os.Stdout, "usage: mpvhub print-runtime-dir")
			return
		}
		dir, err := runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(dir)
		return

	case "version":
		if len(args) > 0 && isHelpToken(args[0]) {
			fmt.Fprintln(os.Stdout, "usage: mpvhub version")
			return
		}
		fmt.Printf("mpvhub %s (embeddedWebUI=%v)\n", registry.AppVersion, webui.IsEmbedded())
		return

	case "init":
		fs := flag.NewFlagSet("init", flag.ExitOnError)
		mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
		bindKey := fs.String("bind-key", "Ctrl+,", "optional hotkey in script-opts/mpvhub.conf (empty disables keybinding)")
		noKey := fs.Bool("no-key", false, "install mpvhub.lua without binding any hotkey")
		_ = fs.Parse(args)

		env := discoverWithSettings(*mpvConfigDir, "")
		key := strings.TrimSpace(*bindKey)
		if *noKey {
			key = ""
		}
		exe := resolveBridgeBinaryPath()
		st, err := mpvconf.InitBridge(env.ConfigDir, exe, key, luabridge.MpvhubLua)
		if err != nil {
			recordFatalError("", "init", err)
			fmt.Fprintf(os.Stderr, "mpvhub init failed: %v\n", err)
			os.Exit(1)
		}
		if loc := strings.TrimSpace(loadedSettings.Locale); loc != "" {
			_ = mpvconf.SetBridgeLocale(env.ConfigDir, loc)
		} else if st.Locale == "" {
			if osLoc := settings.DetectSystemLocale(); osLoc != "" {
				_ = mpvconf.SetBridgeLocale(env.ConfigDir, osLoc)
			}
		}
		st = mpvconf.InspectBridge(env.ConfigDir, luabridge.MpvhubLua)
		fmt.Printf("OK: installed mpvhub.lua -> %s\n", st.ScriptPath)
		fmt.Printf("    configured %s (mpvhub_bin=%s, open_key=%q, locale=%q)\n", st.ConfPath, st.MpvhubBin, st.OpenKey, st.Locale)
		return

	case "upgrade":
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
		mpvVer := ""
		if env.MpvBin != "" {
			if caps, cerr := mpvenv.Introspect(ctx, env.MpvBin); cerr == nil && caps != nil {
				mpvVer = caps.Version
			}
		}
		plan, ids, err := registry.PlanUpgradeAll(eff.Index, lf, runtime.GOOS, runtime.GOARCH, registry.PlanContext{
			SourceID:      eff.Tap.ID,
			MpvVersion:    mpvVer,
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
		return

	case "share":
		if len(args) == 0 {
			printShareUsage(os.Stderr)
			os.Exit(2)
		}
		if isHelpToken(args[0]) {
			printShareUsage(os.Stdout)
			return
		}
		switch args[0] {
		case "export":
			fs := flag.NewFlagSet("share export", flag.ExitOnError)
			mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
			name := fs.String("name", "", "optional recipe label")
			_ = fs.Parse(args[1:])
			env := discoverWithSettings(*mpvConfigDir, "")
			code, _, err := registry.ExportShareCode(env.ConfigDir, *name)
			if err != nil {
				fmt.Fprintf(os.Stderr, "mpvhub share export failed: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(code)
			return
		case "decode":
			if len(args) >= 2 && isHelpToken(args[1]) {
				fmt.Fprintln(os.Stdout, "usage: mpvhub share decode <mpvhub1:...>")
				return
			}
			if len(args) < 2 {
				fmt.Fprintf(os.Stderr, "usage: mpvhub share decode <mpvhub1:...>\n")
				os.Exit(2)
			}
			bundle, err := registry.DecodeShareCode(args[1])
			if err != nil {
				fmt.Fprintf(os.Stderr, "mpvhub share decode failed: %v\n", err)
				os.Exit(1)
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(bundle)
			return
		default:
			fmt.Fprintf(os.Stderr, "unknown share subcommand %q (expected export or decode)\n", args[0])
			os.Exit(2)
		}

	case "doctor":
		fs := flag.NewFlagSet("doctor", flag.ExitOnError)
		mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
		mpvBin := fs.String("mpv-bin", "", "optional explicit mpv executable path")
		asJSON := fs.Bool("json", false, "output JSON report")
		redact := fs.Bool("redact", false, "redact home directory and username from output for safe sharing")
		_ = fs.Parse(args)

		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		env := discoverWithSettings(*mpvConfigDir, *mpvBin)
		var caps *mpvenv.Capabilities
		if env.MpvFound {
			caps, _ = mpvenv.Introspect(ctx, env.MpvBin)
		}
		effLoc := settings.EffectiveLocale(loadedSettings.Locale)
		rep := mpvconf.RunDoctorWithOptions(ctx, env, caps, mpvconf.DoctorOptions{
			Locale: effLoc,
		})
		if *redact {
			rep = mpvconf.RedactDoctorReport(rep)
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
			return
		}
		formatDoctorReportText(os.Stdout, rep, effLoc)
		if rep.ErrorCount > 0 {
			os.Exit(1)
		}
		return

	case "list":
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
		return

	case "install":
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
			if fs.NArg() != 2 {
				fmt.Fprintf(os.Stderr, "usage: mpvhub install --local [--mpv-config-dir=...] [--artifact-meta=pack.json] [--executable=...] <manifest.yaml|json> <archive.tar.gz|zip>\n")
				os.Exit(2)
			}
			pkg, perr := registry.LoadPackageManifestFile(fs.Arg(0))
			if perr != nil {
				fmt.Fprintf(os.Stderr, "mpvhub install --local: %v\n", perr)
				os.Exit(1)
			}
			var metaExecs, metaLibs []string
			if strings.TrimSpace(*artifactMeta) != "" {
				rawMeta, merr := os.ReadFile(*artifactMeta)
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
					metaExecs = append(metaExecs, parsed.Artifact.Executables...)
					metaLibs = append(metaLibs, parsed.Artifact.NativeLibs...)
				} else {
					metaExecs = append(metaExecs, parsed.Executables...)
					metaLibs = append(metaLibs, parsed.NativeLibs...)
				}
			}
			metaExecs = append(metaExecs, localExecs...)
			mergeLocalArtifactMetadata(&pkg, runtime.GOOS, runtime.GOARCH, metaExecs, metaLibs)
			if _, err := registry.InstallLocalPackage(ctx, registry.ApplyOptions{
				MpvConfigDir:           env.ConfigDir,
				MpvBin:                 env.MpvBin,
				ForceOverwriteModified: *force,
				OnProgress:             func(step, detail string) { fmt.Printf("[%s] %s\n", step, detail) },
			}, pkg, fs.Arg(1)); err != nil {
				fmt.Fprintf(os.Stderr, "mpvhub install --local failed: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("OK: locally installed %s@%s into %s\n", pkg.ID, pkg.Version, env.ConfigDir)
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
		var recipe *registry.RecipeSpec
		if strings.TrimSpace(*shareCode) != "" {
			bundle, serr := registry.DecodeShareCode(*shareCode)
			if serr != nil {
				fmt.Fprintf(os.Stderr, "mpvhub install: invalid --share-code: %v\n", serr)
				os.Exit(1)
			}
			rSpec := bundle.ToRecipeSpec()
			recipe = &rSpec
		} else if *recipeID != "" {
			for i := range eff.Index.Recipes {
				if eff.Index.Recipes[i].ID == *recipeID {
					recipe = &eff.Index.Recipes[i]
					break
				}
			}
			if recipe == nil {
				fmt.Fprintf(os.Stderr, "mpvhub install: recipe %q not found\n", *recipeID)
				os.Exit(1)
			}
		}
		lf := registry.LoadLockfile(env.ConfigDir)
		inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
		mpvVer := ""
		if env.MpvBin != "" {
			if caps, cerr := mpvenv.Introspect(ctx, env.MpvBin); cerr == nil && caps != nil {
				mpvVer = caps.Version
			}
		}
		plan, err := registry.PlanInstall(eff.Index, lf, fs.Args(), recipe, runtime.GOOS, runtime.GOARCH, registry.PlanContext{
			SourceID:      eff.Tap.ID,
			MpvVersion:    mpvVer,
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
			OnProgress: func(step, detail string) {
				fmt.Printf("[%s] %s\n", step, detail)
			},
		}, eff.Index, eff.Tap, plan)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub install failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("OK: applied %d action(s) to %s\n", len(plan.Actions), env.ConfigDir)
		return

	case "remove":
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
		return

	case "enable", "disable":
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
		return

	case "register-mpv":
		fs := flag.NewFlagSet("register-mpv", flag.ExitOnError)
		runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
		mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
		mpvSocket := fs.String("mpv-socket", "", "mpv IPC socket or pipe path")
		mpvPID := fs.Int("mpv-pid", 0, "mpv process PID")
		title := fs.String("title", "", "optional current media title")
		_ = fs.Parse(args)
		rtDir := *runtimeDir
		if rtDir == "" {
			var err error
			rtDir, err = runtimehub.EnsureRuntimeDir()
			if err != nil {
				fmt.Fprintf(os.Stderr, "mpvhub register-mpv: %v\n", err)
				os.Exit(1)
			}
		}
		if err := studio.RegisterPlainMpvInstance(rtDir, *mpvPID, *mpvSocket, *mpvConfigDir, *title); err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub register-mpv: %v\n", err)
			os.Exit(1)
		}
		return

	case "unregister-mpv":
		fs := flag.NewFlagSet("unregister-mpv", flag.ExitOnError)
		runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
		mpvPID := fs.Int("mpv-pid", 0, "mpv process PID")
		_ = fs.Parse(args)
		rtDir := *runtimeDir
		if rtDir == "" {
			rtDir, _ = runtimehub.EnsureRuntimeDir()
		}
		studio.UnregisterPlainMpvInstance(rtDir, *mpvPID)
		return

	case "ext-serve":
		runExtServe(args)
		return

	case "ext-check":
		runExtCheck(args)
		return

	case "stop":
		fs := flag.NewFlagSet("stop", flag.ExitOnError)
		runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
		_ = fs.Parse(args)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		pid, err := studio.StopRunning(ctx, *runtimeDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub stop failed: %v\n", err)
			os.Exit(1)
		}
		if pid == 0 {
			fmt.Println("mpvhub studio is not running.")
			return
		}
		fmt.Printf("OK: stopped mpvhub studio (pid=%d)\n", pid)
		return

	case "studio":
		studioOpts, _ := parseStudioFlags(args, flag.ExitOnError, os.Stderr)
		if handled, derr := maybeDelegateStudioToGUI(args, studioOpts.NoBrowser); handled {
			if derr != nil {
				recordFatalError("", "studio", derr)
				fmt.Fprintf(os.Stderr, "mpvhub studio: %v\n", derr)
				os.Exit(1)
			}
			return
		}

		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()

		if err := studio.Run(ctx, studioOpts); err != nil {
			recordFatalError(studioOpts.RuntimeDir, "studio", err)
			fmt.Fprintf(os.Stderr, "mpvhub studio: %v\n", err)
			os.Exit(1)
		}
		return

	case "companion":
		fs := flag.NewFlagSet("companion", flag.ExitOnError)
		lan := fs.Bool("lan", true, "listen on LAN interfaces (0.0.0.0)")
		addr := fs.String("addr", "", "explicit listen address (e.g. 0.0.0.0:18765)")
		runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
		mpvConfigDir := fs.String("mpv-config-dir", "", "optional mpv config root")
		_ = fs.Parse(args)

		bindAddr := *addr
		if bindAddr == "" {
			if *lan {
				bindAddr = "0.0.0.0:0"
			} else {
				bindAddr = "127.0.0.1:0"
			}
		}

		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()

		if err := studio.RunCompanionStandalone(ctx, studio.Options{
			RuntimeDir:    *runtimeDir,
			MpvConfigDir:  *mpvConfigDir,
			CompanionAddr: bindAddr,
		}); err != nil {
			recordFatalError(*runtimeDir, "companion", err)
			fmt.Fprintf(os.Stderr, "mpvhub companion: %v\n", err)
			os.Exit(1)
		}
		return

	default:
		fmt.Fprintf(os.Stderr, "mpvhub: unknown subcommand %q (usage: mpvhub [studio|stop|companion|init|doctor|list|install|upgrade|remove|enable|disable|share|ext-serve|ext-check|print-runtime-dir|version|help])\n", sub)
		os.Exit(2)
	}
}

func isHelpToken(s string) bool {
	switch strings.TrimSpace(s) {
	case "-h", "--help", "-help", "help":
		return true
	default:
		return false
	}
}

func printTopLevelUsage(w io.Writer) {
	fmt.Fprintf(w, `mpvhub %s — companion Studio, config doctor, and plugin manager for mpv

Usage:
  mpvhub [command] [flags]

Commands:
  studio            Start mpvhub Studio WebUI (default when no command is given)
  stop              Stop a running mpvhub Studio instance
  companion         Run standalone LAN Phone Companion server
  init              Install or update the scripts/mpvhub.lua mpv bridge
  doctor            Run read-only mpv configuration health diagnostics
  list              List installed mpvhub packages
  install           Install packages, recipes, share codes, or local archives
  upgrade           Upgrade all installed packages to latest versions
  remove            Remove an installed package
  enable            Re-enable a disabled package
  disable           Disable an installed package without deleting its files
  share             Export or decode portable mpvhub1:... configuration share codes
  ext-serve         Supervise an ext-v1 extension process for a running mpv window
  ext-check         Verify live ext-v1 extensions against the protocol contract
  print-runtime-dir Print the active mpvhub runtime directory
  version           Print version and build info
  help              Show this help message

Run "mpvhub <command> --help" for command-specific flags.
`, registry.AppVersion)
}

func printShareUsage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  mpvhub share <export|decode> [flags]

Subcommands:
  export [--mpv-config-dir=...] [--name=...]   Export installed packages and config as an mpvhub1:... share code
  decode <mpvhub1:...>                         Decode and print an mpvhub1:... share code as JSON
`)
}

func parseStudioFlags(args []string, errHandling flag.ErrorHandling, out io.Writer) (studio.Options, error) {
	fs := flag.NewFlagSet("studio", errHandling)
	if out != nil {
		fs.SetOutput(out)
	}
	mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
	mpvBin := fs.String("mpv-bin", "", "optional explicit mpv executable path")
	runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
	attachSocket := fs.String("attach-socket", "", "optional mpv IPC socket to register as kind=mpv")
	attachPID := fs.Int("attach-pid", 0, "optional mpv PID for --attach-socket")
	attachTitle := fs.String("attach-title", "", "optional media title for --attach-socket")
	noBrowser := fs.Bool("no-browser", false, "do not launch OS default browser automatically")
	noIdleExit := fs.Bool("no-idle-exit", false, "disable automatic idle shutdown")
	if err := fs.Parse(args); err != nil {
		return studio.Options{}, err
	}
	return studio.Options{
		RuntimeDir:   *runtimeDir,
		MpvConfigDir: *mpvConfigDir,
		MpvBin:       *mpvBin,
		AttachSocket: *attachSocket,
		AttachMpvPID: *attachPID,
		AttachTitle:  *attachTitle,
		NoBrowser:    *noBrowser,
		NoIdleExit:   *noIdleExit,
	}, nil
}

func formatDoctorReportText(w io.Writer, rep mpvconf.DoctorReport, effLocale string) {
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(effLocale)), "zh")
	if isZh {
		fmt.Fprintf(w, "mpvhub 配置体检 (mpv=%s, configDir=%s)\n", rep.MpvVersion, rep.ConfigDir)
		fmt.Fprintf(w, "汇总：%d 个错误，%d 个警告，%d 条提示\n", rep.ErrorCount, rep.WarningCount, rep.InfoCount)
	} else {
		fmt.Fprintf(w, "mpvhub Config Doctor (mpv=%s, configDir=%s)\n", rep.MpvVersion, rep.ConfigDir)
		fmt.Fprintf(w, "Summary: %d error(s), %d warning(s), %d info\n", rep.ErrorCount, rep.WarningCount, rep.InfoCount)
	}
	for _, f := range rep.Findings {
		tag := f.Severity
		if f.Ignored {
			tag += "/ignored"
		}
		loc := ""
		if f.Source != "" {
			loc = " [" + f.Source + "]"
		}
		title, detail := f.Title, f.Detail
		if !isZh {
			if t := strings.TrimSpace(f.TitleEN); t != "" {
				title = t
			}
			if d := strings.TrimSpace(f.DetailEN); d != "" {
				detail = d
			}
		} else {
			if strings.TrimSpace(title) == "" {
				title = f.TitleEN
			}
			if strings.TrimSpace(detail) == "" {
				detail = f.DetailEN
			}
		}
		fmt.Fprintf(w, "  [%s]%s %s — %s\n", tag, loc, title, detail)
	}
}

func mergeLocalArtifactMetadata(pkg *registry.PackageManifest, goos, goarch string, metaExecs, metaLibs []string) {
	if pkg == nil || (len(metaExecs) == 0 && len(metaLibs) == 0) {
		return
	}
	dedupMerge := func(existing, extra []string) []string {
		seen := make(map[string]bool, len(existing)+len(extra))
		out := make([]string, 0, len(existing)+len(extra))
		for _, item := range existing {
			s := strings.TrimSpace(item)
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
		for _, item := range extra {
			s := strings.TrimSpace(item)
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
		return out
	}
	if art, aerr := registry.SelectArtifact(*pkg, goos, goarch); aerr == nil && art != nil {
		artCopy := *art
		artCopy.OS = goos
		artCopy.Arch = goarch
		artCopy.Executables = dedupMerge(art.Executables, metaExecs)
		artCopy.NativeLibs = dedupMerge(art.NativeLibs, metaLibs)
		pkg.Artifacts = []registry.ArtifactSpec{artCopy}
		return
	}
	pkg.Artifacts = append(pkg.Artifacts, registry.ArtifactSpec{
		OS:          goos,
		Arch:        goarch,
		Executables: dedupMerge(nil, metaExecs),
		NativeLibs:  dedupMerge(nil, metaLibs),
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

var validUnifiedFieldTypes = map[string]bool{
	"bool": true, "number": true, "range": true, "string": true,
	"secret": true, "color": true, "select": true, "tags": true, "keybinding": true,
}

var validCompanionPrimitives = map[string]bool{
	"controls": true, "browser": true, "feed": true,
}

var reExtCheckLocaleKey = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`)

func validateExtCheckDisplayNameL10n(l10n map[string]string) error {
	for loc, label := range l10n {
		if !reExtCheckLocaleKey.MatchString(loc) {
			return fmt.Errorf("invalid displayNameL10n locale key %q", loc)
		}
		if strings.TrimSpace(label) == "" {
			return fmt.Errorf("empty displayNameL10n label for locale %q", loc)
		}
	}
	return nil
}

func validateAdminReloadResponse(obj map[string]any) error {
	if obj == nil {
		return fmt.Errorf("POST /ext/v1/admin/reload did not return a JSON object")
	}
	okVal, hasOK := obj["ok"]
	if !hasOK {
		return fmt.Errorf("POST /ext/v1/admin/reload missing required boolean field \"ok\"")
	}
	if _, isBool := okVal.(bool); !isBool {
		return fmt.Errorf("POST /ext/v1/admin/reload field \"ok\" must be a boolean")
	}
	for k, v := range obj {
		switch k {
		case "ok":
		case "message":
			if _, isStr := v.(string); !isStr {
				return fmt.Errorf("POST /ext/v1/admin/reload field \"message\" must be a string")
			}
		case "revision":
			rev, isNum := v.(float64)
			if !isNum || rev < 0 || math.IsNaN(rev) || math.IsInf(rev, 0) || math.Trunc(rev) != rev {
				return fmt.Errorf("POST /ext/v1/admin/reload field \"revision\" must be an integer >= 0")
			}
		case "state":
			if _, isObj := v.(map[string]any); !isObj {
				return fmt.Errorf("POST /ext/v1/admin/reload field \"state\" must be a JSON object")
			}
		default:
			return fmt.Errorf("POST /ext/v1/admin/reload returned unexpected field %q", k)
		}
	}
	return nil
}

// runExtCheck verifies live L3 extensions against the endgame ext-v1 contract.
func runExtCheck(args []string) {
	fs := flag.NewFlagSet("ext-check", flag.ExitOnError)
	runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
	asJSON := fs.Bool("json", false, "output machine-readable JSON report")
	_ = fs.Parse(args)
	target := ""
	if fs.NArg() > 0 {
		target = strings.TrimSpace(fs.Arg(0))
	}
	rtDir := *runtimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub ext-check: %v\n", err)
			os.Exit(1)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Strictly read-only scan of <runtimeDir>/instances/*.json (NEVER deletes records)
	rawRecs, err := runtimehub.ListRawRecords(rtDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub ext-check: %v\n", err)
		os.Exit(1)
	}
	type extCheckReport struct {
		WindowID  string   `json:"windowId"`
		ServiceID string   `json:"serviceId"`
		PluginID  string   `json:"pluginId"`
		Transport string   `json:"transport"`
		OK        bool     `json:"ok"`
		Checks    []string `json:"checks"`
		Errors    []string `json:"errors,omitempty"`
	}
	var reports []extCheckReport
	checked := 0
	failures := 0

	callExt := func(svc runtimehub.InstanceRecord, pluginID, locale, method, path string, body []byte, sendAuth bool) (int, http.Header, []byte, map[string]any, error) {
		cl := runtimehub.NewRPCClient(svc, 3*time.Second)
		defer cl.CloseIdleConnections()
		var br io.Reader
		if body != nil {
			br = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, runtimehub.RPCBaseURL(svc)+path, br)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if sendAuth && svc.RPCSecret != "" {
			req.Header.Set("Authorization", "Bearer "+svc.RPCSecret)
		}
		if pluginID != "" {
			req.Header.Set("X-Mpvhub-Plugin-Id", pluginID)
		}
		if locale != "" {
			req.Header.Set("X-Mpvhub-Locale", locale)
		}
		resp, err := cl.Do(req)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
		var obj map[string]any
		_ = json.Unmarshal(raw, &obj)
		return resp.StatusCode, resp.Header, raw, obj, nil
	}

	for _, svc := range rawRecs {
		if svc.Role != "extension" {
			continue
		}
		if svc.PID <= 0 || !watchdog.IsParentAlive(svc.PID) {
			continue
		}
		winID := svc.InstanceID
		if svc.MpvPID > 0 {
			winID = fmt.Sprintf("mpv-%d", svc.MpvPID)
		}

		// Inspect raw registration file for transport-only purity & 0600 permissions
		regFile := filepath.Join(rtDir, "instances", svc.InstanceID+".json")
		regRaw, _ := os.ReadFile(regFile)
		var regRawMap map[string]any
		_ = json.Unmarshal(regRaw, &regRawMap)
		_, regHasLegacyExts := regRawMap["extensions"]
		regModeBad := false
		if runtime.GOOS != "windows" {
			if st, serr := os.Stat(regFile); serr == nil && st.Mode().Perm() != 0o600 {
				regModeBad = true
			}
		}

		transportErr := runtimehub.ValidateRPCTransport(rtDir, svc.RPCNetwork, svc.RPCAddr, svc.RPCSecret)
		var health runtimehub.HealthResponse
		var healthErr error
		var unauthStatus int
		if transportErr == nil {
			if svc.RPCSecret != "" {
				unauthStatus, _, _, _, _ = callExt(svc, "", "", http.MethodGet, "/ext/v1/health", nil, false)
			}
			health, healthErr = runtimehub.ProbeHealth(ctx, nil, rtDir, svc)
		}

		decls := health.Extensions
		if len(decls) == 0 {
			decls = []runtimehub.ExtensionDecl{{PluginID: "(health-unavailable)"}}
		}
		for _, decl := range decls {
			if target != "" && target != winID && target != decl.PluginID && target != svc.InstanceID {
				continue
			}
			checked++
			rep := extCheckReport{
				WindowID:  winID,
				ServiceID: svc.InstanceID,
				PluginID:  decl.PluginID,
				Transport: svc.RPCNetwork,
				OK:        true,
			}
			if !*asJSON {
				fmt.Printf("Checking %s (window=%s service=%s transport=%s)\n", decl.PluginID, winID, svc.InstanceID, svc.RPCNetwork)
			}
			fail := func(msg string) {
				failures++
				rep.OK = false
				rep.Errors = append(rep.Errors, msg)
				if !*asJSON {
					fmt.Printf("  [FAIL] %s\n", msg)
				}
			}
			pass := func(msg string) {
				rep.Checks = append(rep.Checks, msg)
				if !*asJSON {
					fmt.Printf("  [PASS] %s\n", msg)
				}
			}

			if regHasLegacyExts {
				fail("instances/<id>.json MUST be transport-only (remove extensions[] from registration file; serve via GET /ext/v1/health)")
			} else if regModeBad {
				fail("instances/<id>.json permissions MUST be 0600")
			} else {
				pass("instances/<id>.json transport-only & 0600 verified")
			}

			if transportErr != nil {
				fail("RPCTransport: " + transportErr.Error())
				reports = append(reports, rep)
				continue
			}
			pass("RPCTransport security verified")

			if svc.RPCSecret != "" {
				if unauthStatus != http.StatusUnauthorized {
					fail(fmt.Sprintf("Unauthenticated GET /ext/v1/health returned HTTP %d (expected 401)", unauthStatus))
				} else {
					pass("Unauthenticated GET /ext/v1/health -> 401")
				}
			}

			if healthErr != nil {
				fail("GET /ext/v1/health: " + healthErr.Error())
				reports = append(reports, rep)
				continue
			}
			pass("GET /ext/v1/health -> 200 protocolVersion=ext-v1 instanceId/startedAt/extensions[] verified")
			if len(decl.DisplayNameL10n) > 0 {
				if lerr := validateExtCheckDisplayNameL10n(decl.DisplayNameL10n); lerr != nil {
					fail("GET /ext/v1/health " + lerr.Error())
				} else {
					pass(fmt.Sprintf("GET /ext/v1/health displayNameL10n (%d locale(s)) verified", len(decl.DisplayNameL10n)))
				}
			}

			var schemaValues any
			if decl.Capabilities.AdminSchema {
				st, _, _, obj, err := callExt(svc, decl.PluginID, "en", http.MethodGet, "/ext/v1/admin/schema", nil, true)
				if err != nil || st != http.StatusOK {
					fail(fmt.Sprintf("GET /ext/v1/admin/schema failed (status=%d err=%v)", st, err))
				} else if obj["protocolVersion"] != "ext-v1" || obj["schemaVersion"] != float64(1) {
					fail("GET /ext/v1/admin/schema missing protocolVersion=ext-v1 or schemaVersion=1")
				} else {
					schemaValues = obj["values"]
					// Verify flat fields[] + optional non-dangling groups[] (NO legacy nested groups[].fields)
					groupIDs := make(map[string]bool)
					legacyNested := false
					if rawGroups, ok := obj["groups"].([]any); ok {
						for _, g := range rawGroups {
							if gm, ok := g.(map[string]any); ok {
								if id, _ := gm["id"].(string); id != "" {
									groupIDs[id] = true
								}
								if _, hasNested := gm["fields"]; hasNested {
									legacyNested = true
								}
							}
						}
					}
					rawFields, hasFields := obj["fields"].([]any)
					if legacyNested {
						fail("GET /ext/v1/admin/schema uses legacy nested groups[].fields[] (must use flat fields[] + groups[])")
					} else if !hasFields {
						fail("GET /ext/v1/admin/schema missing flat fields[] array")
					} else {
						fieldErr := ""
						for _, rf := range rawFields {
							fm, ok := rf.(map[string]any)
							if !ok {
								fieldErr = "non-object entry in fields[]"
								break
							}
							ft, _ := fm["type"].(string)
							if !validUnifiedFieldTypes[ft] {
								fieldErr = fmt.Sprintf("invalid field type %q", ft)
								break
							}
							if grp, _ := fm["group"].(string); grp != "" && !groupIDs[grp] {
								fieldErr = fmt.Sprintf("dangling group reference %q", grp)
								break
							}
						}
						if fieldErr != "" {
							fail("GET /ext/v1/admin/schema " + fieldErr)
						} else {
							// Also probe X-Mpvhub-Locale: zh-CN to ensure localized requests succeed cleanly
							stZh, _, _, _, errZh := callExt(svc, decl.PluginID, "zh-CN", http.MethodGet, "/ext/v1/admin/schema", nil, true)
							if errZh != nil || stZh != http.StatusOK {
								fail(fmt.Sprintf("GET /ext/v1/admin/schema (X-Mpvhub-Locale: zh-CN) failed (status=%d err=%v)", stZh, errZh))
							} else {
								pass(fmt.Sprintf("GET /ext/v1/admin/schema -> 200 flat fields[%d], valid groups[], and locale header verified", len(rawFields)))
							}
						}
					}
				}
			}

			if decl.Capabilities.AdminTune {
				// Empty tune with clientSeq=1 twice: second call MUST return 200 { ok:true, stale:true } without mutating settings!
				payload := []byte(`{"clientSeq":1}`)
				st1, _, _, _, err1 := callExt(svc, decl.PluginID, "en", http.MethodPost, "/ext/v1/admin/tune", payload, true)
				st2, _, _, obj2, err2 := callExt(svc, decl.PluginID, "en", http.MethodPost, "/ext/v1/admin/tune", payload, true)
				if err1 != nil || st1 != http.StatusOK || err2 != nil || st2 != http.StatusOK {
					fail(fmt.Sprintf("POST /ext/v1/admin/tune failed (st1=%d err1=%v st2=%d err2=%v)", st1, err1, st2, err2))
				} else if stale, _ := obj2["stale"].(bool); !stale {
					fail("POST /ext/v1/admin/tune did not return stale:true on duplicate/out-of-order clientSeq")
				} else {
					pass("POST /ext/v1/admin/tune -> 200 monotonic clientSeq stale:true verified")
				}
			}

			if decl.Capabilities.AdminSave && decl.ConfigFile != "" {
				sentinel := "__mpvhub_ext_check_sentinel__"
				diskText := "# comment\n" + sentinel + "=1\n"
				if strings.HasSuffix(strings.ToLower(decl.ConfigFile), ".json") {
					diskText = `{"` + sentinel + `": "keep"}`
				}
				vals := schemaValues
				if vals == nil {
					vals = map[string]any{}
				}
				vBody, _ := json.Marshal(map[string]any{
					"values":          vals,
					"currentDiskText": diskText,
				})
				st, _, _, obj, verr := callExt(svc, decl.PluginID, "en", http.MethodPost, "/ext/v1/admin/validate", vBody, true)
				if verr != nil || st != http.StatusOK {
					fail(fmt.Sprintf("POST /ext/v1/admin/validate failed (status=%d err=%v)", st, verr))
				} else if valid, _ := obj["valid"].(bool); !valid {
					fail(fmt.Sprintf("POST /ext/v1/admin/validate rejected schema values: %v", obj["error"]))
				} else if rendered, _ := obj["renderedText"].(string); !strings.Contains(rendered, sentinel) {
					fail("POST /ext/v1/admin/validate dropped unknown key from currentDiskText")
				} else {
					pass("POST /ext/v1/admin/validate -> 200 preserves currentDiskText unknown keys")
				}

				reloadCfgPath := ""
				if strings.TrimSpace(svc.MpvConfigDir) != "" {
					reloadCfgPath = filepath.Join(strings.TrimSpace(svc.MpvConfigDir), filepath.FromSlash(decl.ConfigFile))
				}
				rBody, _ := json.Marshal(map[string]any{"configPath": reloadCfgPath})
				rst, _, _, robj, rerr := callExt(svc, decl.PluginID, "en", http.MethodPost, "/ext/v1/admin/reload", rBody, true)
				if rerr != nil || rst != http.StatusOK {
					fail(fmt.Sprintf("POST /ext/v1/admin/reload failed (status=%d err=%v)", rst, rerr))
				} else if aerr := validateAdminReloadResponse(robj); aerr != nil {
					fail(aerr.Error())
				} else if okVal, _ := robj["ok"].(bool); !okVal {
					fail("POST /ext/v1/admin/reload returned ok=false")
				} else {
					pass("POST /ext/v1/admin/reload -> 200 schema compliance verified")
				}
			}

			if decl.Capabilities.CompanionManifest {
				st, _, raw, obj, err := callExt(svc, decl.PluginID, "en", http.MethodGet, "/ext/v1/companion/manifest", nil, true)
				if err != nil || st != http.StatusOK {
					fail(fmt.Sprintf("GET /ext/v1/companion/manifest failed (status=%d err=%v)", st, err))
				} else if obj["protocolVersion"] != "ext-v1" || obj["schemaVersion"] != float64(1) {
					fail("GET /ext/v1/companion/manifest missing protocolVersion=ext-v1 or schemaVersion=1")
				} else {
					rawStr := string(raw)
					legacyFound := ""
					for _, forbidden := range []string{`"stateKey"`, `"spoilerToggle"`, `"hasSpoiler"`, `"thread-list"`, `"article-list"`} {
						if strings.Contains(rawStr, forbidden) {
							legacyFound = forbidden
							break
						}
					}
					primErr := ""
					if tabs, ok := obj["tabs"].([]any); ok {
						for _, t := range tabs {
							if tm, ok := t.(map[string]any); ok {
								if p, _ := tm["primitive"].(string); !validCompanionPrimitives[p] {
									primErr = fmt.Sprintf("unknown primitive %q (expected controls|browser|feed)", p)
									break
								}
							}
						}
					}
					if legacyFound != "" {
						fail("GET /ext/v1/companion/manifest contains forbidden legacy field/primitive " + legacyFound)
					} else if primErr != "" {
						fail("GET /ext/v1/companion/manifest " + primErr)
					} else {
						pass("GET /ext/v1/companion/manifest -> 200 neutral 3-primitive contract verified")
					}
				}
			}

			if decl.Capabilities.CompanionState {
				st, _, _, obj, err := callExt(svc, decl.PluginID, "en", http.MethodGet, "/ext/v1/companion/state", nil, true)
				if err != nil || st != http.StatusOK {
					fail(fmt.Sprintf("GET /ext/v1/companion/state failed (status=%d err=%v)", st, err))
				} else {
					_, hasRev := obj["revision"].(float64)
					_, hasState := obj["state"].(map[string]any)
					if !hasRev || !hasState {
						fail("GET /ext/v1/companion/state MUST return { revision: int, state: object }")
					} else {
						pass("GET /ext/v1/companion/state -> 200 {revision, state} envelope verified")
					}
				}
			}

			if decl.Capabilities.Events {
				ectx, ecancel := context.WithTimeout(ctx, 2*time.Second)
				cl := runtimehub.NewRPCClient(svc, 2*time.Second)
				req, _ := http.NewRequestWithContext(ectx, http.MethodGet, runtimehub.RPCBaseURL(svc)+"/ext/v1/events", nil)
				req.Header.Set("Accept", "text/event-stream")
				req.Header.Set("X-Mpvhub-Plugin-Id", decl.PluginID)
				req.Header.Set("X-Mpvhub-Locale", "en")
				if svc.RPCSecret != "" {
					req.Header.Set("Authorization", "Bearer "+svc.RPCSecret)
				}
				resp, eerr := cl.Do(req)
				if eerr != nil || resp == nil || resp.StatusCode != http.StatusOK || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
					stCode := 0
					ct := ""
					if resp != nil {
						stCode = resp.StatusCode
						ct = resp.Header.Get("Content-Type")
						resp.Body.Close()
					}
					fail(fmt.Sprintf("GET /ext/v1/events failed (status=%d contentType=%q err=%v)", stCode, ct, eerr))
				} else {
					resp.Body.Close()
					pass("GET /ext/v1/events -> 200 text/event-stream verified")
				}
				ecancel()
				cl.CloseIdleConnections()
			}

			reports = append(reports, rep)
		}
	}
	if *asJSON {
		if reports == nil {
			reports = []extCheckReport{}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(reports)
		if checked == 0 || failures > 0 {
			os.Exit(1)
		}
		return
	}
	if checked == 0 {
		fmt.Println("No matching live ext-v1 extensions found.")
		os.Exit(1)
	}
	if failures > 0 {
		fmt.Fprintf(os.Stderr, "ext-check FAILED (%d issue(s) across %d extension(s))\n", failures, checked)
		os.Exit(1)
	}
	fmt.Printf("ext-check OK: %d extension(s) passed all ext-v1 contract checks.\n", checked)
}
