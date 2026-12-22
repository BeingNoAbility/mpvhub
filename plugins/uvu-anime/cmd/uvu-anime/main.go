package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/rpc"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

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

	if *socketPath == "" {
		fmt.Fprintln(os.Stderr, "uvu-anime: --socket is required")
		os.Exit(2)
	}

	cfg := config.Load(*configPath)
	if *cacheDir != "" {
		cfg.CacheDir = *cacheDir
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
		RuntimeDir:   *runtimeDir,
		ConfigPath:   *configPath,
		MpvConfigDir: *mpvConfigDir,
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
