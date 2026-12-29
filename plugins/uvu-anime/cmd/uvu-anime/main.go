package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
)

func resolveStartupConfigPath(configFlag, mpvConfigDir string) string {
	eff := strings.TrimSpace(configFlag)
	if eff == "" && strings.TrimSpace(mpvConfigDir) != "" {
		eff = filepath.Join(strings.TrimSpace(mpvConfigDir), "script-opts", "uvu_plugin.json")
	}
	return eff
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "print-runtime-dir" {
		dir, err := runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "uvu-anime: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(dir)
		return
	}

	socketPath := flag.String("socket", "", "mpv --input-ipc-server socket/pipe path")
	parentPID := flag.Int("parent-pid", 0, "mpv process PID for anti-zombie watchdog")
	configPath := flag.String("config", "", "optional JSON config path")
	mpvConfigDir := flag.String("mpv-config-dir", "", "mpv expanded ~~/ config directory")
	cacheDir := flag.String("cache-dir", "", "optional local cache directory")
	runtimeDir := flag.String("runtime-dir", "", "optional override runtime directory for instance registry")
	debugState := flag.Bool("debug-state", false, "push periodic debug state snapshots to user-data/uvu-osd-debug")
	dumpCanonical := flag.Bool("dump-canonical-settings", false, "print canonical settings JSON and exit")
	adminOnly := flag.Bool("admin-only", false, "run isolated ext-v1 offline settings RPC without connecting to mpv")
	flag.Parse()

	if *dumpCanonical {
		proj := config.DefaultConfig().CanonicalProjection()
		raw, err := json.MarshalIndent(proj, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "uvu-anime: marshal canonical settings failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(string(raw))
		return
	}

	isAdminOnly := *adminOnly || strings.EqualFold(strings.TrimSpace(os.Getenv("MPVHUB_EXT_MODE")), "admin-only")
	effMpvCfgDir := strings.TrimSpace(*mpvConfigDir)
	if effMpvCfgDir == "" {
		effMpvCfgDir = strings.TrimSpace(os.Getenv("MPVHUB_MPV_CONFIG_DIR"))
	}
	effRuntimeDir := strings.TrimSpace(*runtimeDir)
	if effRuntimeDir == "" {
		effRuntimeDir = strings.TrimSpace(os.Getenv("MPVHUB_RUNTIME_DIR"))
	}

	effCfgPath := resolveStartupConfigPath(*configPath, effMpvCfgDir)

	if isAdminOnly {
		cfg := config.Load(effCfgPath)
		if trimmedCache := strings.TrimSpace(*cacheDir); trimmedCache != "" {
			cfg.CacheDir = trimmedCache
			cfg.CacheDirOverride = trimmedCache
		}

		var startedAt int64
		if rawTS := strings.TrimSpace(os.Getenv("MPVHUB_STARTED_AT")); rawTS != "" {
			if parsed, perr := strconv.ParseInt(rawTS, 10, 64); perr == nil && parsed > 0 {
				startedAt = parsed
			}
		}

		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()

		engine := app.NewOfflineEngine(cfg)
		rpcSrv, rerr := rpc.StartRPCServer(rpc.ServerOptions{
			Engine:       engine,
			AdminOnly:    true,
			RuntimeDir:   effRuntimeDir,
			ConfigPath:   effCfgPath,
			MpvConfigDir: effMpvCfgDir,
			InstanceID:   os.Getenv("MPVHUB_INSTANCE_ID"),
			StartedAt:    startedAt,
			RPCSecret:    os.Getenv("MPVHUB_EXT_SECRET"),
			ReadyFile:    os.Getenv("MPVHUB_EXT_READY_FILE"),
		})
		if rerr != nil {
			fmt.Fprintf(os.Stderr, "uvu-anime: admin-only RPC start failed: %v\n", rerr)
			os.Exit(1)
		}
		defer rpcSrv.Close()

		// Exit cleanly when Studio closes our stdin pipe or terminates (zero orphan/zombie processes).
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			cancel()
		}()

		<-ctx.Done()
		return
	}

	if *socketPath == "" {
		fmt.Fprintln(os.Stderr, "uvu-anime: --socket is required")
		os.Exit(2)
	}

	cfg := config.Load(effCfgPath)
	if trimmedCache := strings.TrimSpace(*cacheDir); trimmedCache != "" {
		cfg.CacheDir = trimmedCache
		cfg.CacheDirOverride = trimmedCache
	}
	cfg.DebugState = *debugState

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	client, err := mpvipc.Connect(ctx, *socketPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "uvu-anime: failed to connect IPC %s: %v\n", *socketPath, err)
		os.Exit(1)
	}
	defer client.Close()

	go watchdog.Monitor(ctx, cancel, client.Done(), *parentPID, 250*time.Millisecond)

	engine := app.NewEngine(cfg, client)
	if rpcSrv, rerr := rpc.StartRPCServer(rpc.ServerOptions{
		Engine:       engine,
		RuntimeDir:   effRuntimeDir,
		ConfigPath:   effCfgPath,
		MpvConfigDir: effMpvCfgDir,
		MpvSocket:    *socketPath,
		MpvPID:       *parentPID,
	}); rerr == nil {
		defer rpcSrv.Close()
	} else {
		fmt.Fprintf(os.Stderr, "uvu-anime: local ext-v1 RPC disabled (%v)\n", rerr)
	}

	if err := engine.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "uvu-anime: %v\n", err)
		os.Exit(1)
	}
}
