package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"github.com/BeingNoAbility/mpvhub/internal/studio"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/webui"
)

func main() {
	sub := "studio"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		sub = args[0]
		args = args[1:]
	}

	switch sub {
	case "print-runtime-dir":
		dir, err := runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(dir)
		return

	case "version":
		fmt.Printf("mpvhub 0.2.0-m2 (embeddedWebUI=%v)\n", webui.IsEmbedded())
		return

	case "doctor":
		fs := flag.NewFlagSet("doctor", flag.ExitOnError)
		mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
		mpvBin := fs.String("mpv-bin", "", "optional explicit mpv executable path")
		asJSON := fs.Bool("json", false, "output JSON report")
		_ = fs.Parse(args)

		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		env := mpvenv.Discover(*mpvConfigDir, *mpvBin)
		var caps *mpvenv.Capabilities
		if env.MpvFound {
			caps, _ = mpvenv.Introspect(ctx, env.MpvBin)
		}
		rep := mpvconf.RunDoctor(ctx, env, caps)
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
			return
		}
		fmt.Printf("mpvhub Config Doctor (mpv=%s, configDir=%s)\n", rep.MpvVersion, rep.ConfigDir)
		fmt.Printf("Summary: %d error(s), %d warning(s), %d info\n", rep.ErrorCount, rep.WarningCount, rep.InfoCount)
		for _, f := range rep.Findings {
			tag := f.Severity
			if f.Ignored {
				tag += "/ignored"
			}
			loc := ""
			if f.Source != "" {
				loc = " [" + f.Source + "]"
			}
			fmt.Printf("  [%s]%s %s — %s\n", tag, loc, f.Title, f.Detail)
		}
		if rep.ErrorCount > 0 {
			os.Exit(1)
		}
		return

	case "list":
		fs := flag.NewFlagSet("list", flag.ExitOnError)
		mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
		asJSON := fs.Bool("json", false, "output JSON lockfile")
		_ = fs.Parse(args)

		env := mpvenv.Discover(*mpvConfigDir, "")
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
		force := fs.Bool("force-overwrite-modified", false, "allow overwriting user-modified non-script-opts files on upgrade")
		_ = fs.Parse(args)

		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		env := mpvenv.Discover(*mpvConfigDir, *mpvBin)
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
		if *recipeID != "" {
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
		plan, err := registry.PlanInstall(eff.Index, lf, fs.Args(), recipe, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub install plan error: %v\n", err)
			os.Exit(1)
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
		env := mpvenv.Discover(*mpvConfigDir, *mpvBin)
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
		env := mpvenv.Discover(*mpvConfigDir, *mpvBin)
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

	case "studio":
		fs := flag.NewFlagSet("studio", flag.ExitOnError)
		mpvConfigDir := fs.String("mpv-config-dir", "", "mpv config root (expanded ~~/)")
		runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
		attachSocket := fs.String("attach-socket", "", "optional mpv IPC socket to register as kind=mpv")
		attachPID := fs.Int("attach-pid", 0, "optional mpv PID for --attach-socket")
		attachTitle := fs.String("attach-title", "", "optional media title for --attach-socket")
		noBrowser := fs.Bool("no-browser", false, "do not launch OS default browser automatically")
		noIdleExit := fs.Bool("no-idle-exit", false, "disable automatic idle shutdown")
		_ = fs.Parse(args)

		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()

		if err := studio.Run(ctx, studio.Options{
			RuntimeDir:   *runtimeDir,
			MpvConfigDir: *mpvConfigDir,
			AttachSocket: *attachSocket,
			AttachMpvPID: *attachPID,
			AttachTitle:  *attachTitle,
			NoBrowser:    *noBrowser,
			NoIdleExit:   *noIdleExit,
		}); err != nil {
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
			fmt.Fprintf(os.Stderr, "mpvhub companion: %v\n", err)
			os.Exit(1)
		}
		return

	default:
		fmt.Fprintf(os.Stderr, "mpvhub: unknown subcommand %q (usage: mpvhub [studio|companion|doctor|list|install|remove|enable|disable|print-runtime-dir|version])\n", sub)
		os.Exit(2)
	}
}
