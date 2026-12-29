package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/internal/studio"
	luabridge "github.com/BeingNoAbility/mpvhub/lua"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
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

func resolveTopLevelCommand(rawArgs []string) (sub string, args []string, showUsage bool) {
	sub = "studio"
	args = rawArgs
	if len(args) == 0 || args[0] == "" {
		return sub, args, false
	}
	if isHelpToken(args[0]) {
		if args[0] == "help" && len(args) > 1 && args[1] != "" && !isHelpToken(args[1]) {
			return args[1], []string{"--help"}, false
		}
		return "", nil, true
	}
	if args[0][0] != '-' {
		return args[0], args[1:], false
	}
	return sub, args, false
}

func main() {
	// Sync machine-level proxy/mirror preferences for all CLI & Studio commands.
	loadedSettings := settings.Load()
	registry.SetNetworkConfig(registry.NetworkConfig{
		ProxyMode:    loadedSettings.ProxyMode,
		ProxyURL:     loadedSettings.ProxyURL,
		GithubMirror: loadedSettings.GithubMirror,
	})

	sub, args, showUsage := resolveTopLevelCommand(os.Args[1:])
	if showUsage {
		printTopLevelUsage(os.Stdout)
		return
	}

	switch sub {
	case "print-runtime-dir":
		cmdPrintRuntimeDir(args)
	case "version":
		cmdVersion(args)
	case "init":
		cmdInit(args, loadedSettings)
	case "upgrade":
		cmdUpgrade(args)
	case "share":
		cmdShare(args)
	case "doctor":
		cmdDoctor(args, loadedSettings)
	case "list":
		cmdList(args)
	case "install":
		cmdInstall(args)
	case "remove":
		cmdRemove(args)
	case "enable", "disable":
		cmdToggle(sub, args)
	case "register-mpv":
		cmdRegisterMpv(args)
	case "unregister-mpv":
		cmdUnregisterMpv(args)
	case "ext-serve":
		runExtServe(args)
	case "ext-check":
		runExtCheck(args)
	case "stop":
		cmdStop(args)
	case "studio":
		cmdStudio(args)
	case "companion":
		cmdCompanion(args)
	default:
		fmt.Fprintf(os.Stderr, "mpvhub: unknown subcommand %q (usage: mpvhub [studio|stop|companion|init|doctor|list|install|upgrade|remove|enable|disable|share|ext-serve|ext-check|print-runtime-dir|version|help])\n", sub)
		os.Exit(2)
	}
}

func cmdPrintRuntimeDir(args []string) {
	if len(args) > 0 && isHelpToken(args[0]) {
		_, _ = fmt.Fprintln(os.Stdout, "usage: mpvhub print-runtime-dir")
		return
	}
	dir, err := runtimehub.EnsureRuntimeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(dir)
}

func cmdVersion(args []string) {
	if len(args) > 0 && isHelpToken(args[0]) {
		_, _ = fmt.Fprintln(os.Stdout, "usage: mpvhub version")
		return
	}
	fmt.Printf("mpvhub %s (embeddedWebUI=%v)\n", registry.AppVersion, webui.IsEmbedded())
}

func cmdInit(args []string, loadedSettings settings.Settings) {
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
}

func cmdShare(args []string) {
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
	case "decode":
		if len(args) >= 2 && isHelpToken(args[1]) {
			_, _ = fmt.Fprintln(os.Stdout, "usage: mpvhub share decode <mpvhub1:...>")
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
	default:
		fmt.Fprintf(os.Stderr, "unknown share subcommand %q (expected export or decode)\n", args[0])
		os.Exit(2)
	}
}

func cmdDoctor(args []string, loadedSettings settings.Settings) {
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
}

func cmdRegisterMpv(args []string) {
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
}

func cmdUnregisterMpv(args []string) {
	fs := flag.NewFlagSet("unregister-mpv", flag.ExitOnError)
	runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
	mpvPID := fs.Int("mpv-pid", 0, "mpv process PID")
	_ = fs.Parse(args)
	rtDir := *runtimeDir
	if rtDir == "" {
		rtDir, _ = runtimehub.EnsureRuntimeDir()
	}
	studio.UnregisterPlainMpvInstance(rtDir, *mpvPID)
}

func cmdStop(args []string) {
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
}

func cmdStudio(args []string) {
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
}

func cmdCompanion(args []string) {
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
	_, _ = fmt.Fprintf(w, `mpvhub %s — companion Studio, config doctor, and plugin manager for mpv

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
	_, _ = fmt.Fprint(w, `Usage:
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
	mpvLabel := rep.MpvVersion
	if mpvLabel == "" && rep.MpvFound {
		mpvLabel = "detected"
	}
	if isZh {
		_, _ = fmt.Fprintf(w, "mpvhub 配置体检 (mpv=%s, configDir=%s)\n", mpvLabel, rep.ConfigDir)
		_, _ = fmt.Fprintf(w, "汇总：%d 个错误，%d 个警告，%d 条提示\n", rep.ErrorCount, rep.WarningCount, rep.InfoCount)
	} else {
		_, _ = fmt.Fprintf(w, "mpvhub Config Doctor (mpv=%s, configDir=%s)\n", mpvLabel, rep.ConfigDir)
		_, _ = fmt.Fprintf(w, "Summary: %d error(s), %d warning(s), %d info\n", rep.ErrorCount, rep.WarningCount, rep.InfoCount)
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
		_, _ = fmt.Fprintf(w, "  [%s]%s %s — %s\n", tag, loc, title, detail)
	}
}
