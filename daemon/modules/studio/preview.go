package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvguard"
	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/daemon/pkg/runtimehub"
)

type PreviewStatus struct {
	Active         bool     `json:"active"`
	Mode           string   `json:"mode"` // none | external | sandbox
	InstanceID     string   `json:"instanceId,omitempty"`
	ExpectedHwdec  string   `json:"expectedHwdec,omitempty"`
	HwdecCurrent   string   `json:"hwdecCurrent,omitempty"`
	HwdecFallback  bool     `json:"hwdecFallback"`
	DeltaDrops3s   int64    `json:"deltaDrops3s"`
	EstimatedVfFps float64  `json:"estimatedVfFps"`
	VOConfigured   string   `json:"voConfigured,omitempty"`
	Paused         bool     `json:"paused"`
	TelemetryGray  bool     `json:"telemetryGray"`
	TimePos        float64  `json:"timePos"`
	ModifiedProps  []string `json:"modifiedProps,omitempty"`
	LastError      string   `json:"lastError,omitempty"`
}

type dropSample struct {
	at    time.Time
	count int64
}

// PreviewManager manages either a non-destructive PropertyGuard attachment to an external mpv
// OR a single-instance managed sandbox preview mpv (NEVER killing an external user mpv).
type PreviewManager struct {
	runtimeDir string
	onStatus   func(PreviewStatus)
	onActive   func(bool)

	mu          sync.Mutex
	mode        string
	instanceID  string
	client      *mpvipc.Client
	guard       *mpvguard.PropertyGuard
	cmd         *exec.Cmd
	sandboxDir  string
	sandboxSock string
	cancelLoop  context.CancelFunc
	status      PreviewStatus
	drops       []dropSample
	lastTimePos float64
	lastSeekAt  time.Time
}

func NewPreviewManager(runtimeDir string, onStatus func(PreviewStatus), onActive func(bool)) *PreviewManager {
	return &PreviewManager{
		runtimeDir: runtimeDir,
		onStatus:   onStatus,
		onActive:   onActive,
		mode:       "none",
		status:     PreviewStatus{Mode: "none"},
	}
}

func (p *PreviewManager) Status() PreviewStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.status
	if p.guard != nil {
		st.ModifiedProps = p.guard.ModifiedProps()
	}
	return st
}

// AttachExternal connects to a running user mpv IPC socket for non-destructive live hot-tuning.
// External mpv processes are NEVER restarted or terminated by PreviewManager.
func (p *PreviewManager) AttachExternal(ctx context.Context, mpvSocket, instanceID string) (PreviewStatus, error) {
	if strings.TrimSpace(mpvSocket) == "" {
		return PreviewStatus{}, errors.New("external instance has no mpv IPC socket")
	}
	_ = p.Stop(ctx, false)

	client, err := mpvipc.Connect(ctx, mpvSocket)
	if err != nil {
		return PreviewStatus{}, fmt.Errorf("connect external mpv IPC: %w", err)
	}
	loopCtx, cancel := context.WithCancel(context.Background())

	p.mu.Lock()
	p.mode = "external"
	p.instanceID = instanceID
	p.client = client
	p.guard = mpvguard.NewPropertyGuard()
	p.cancelLoop = cancel
	p.drops = nil
	p.status = PreviewStatus{
		Active:     true,
		Mode:       "external",
		InstanceID: instanceID,
	}
	st := p.status
	p.mu.Unlock()

	if p.onActive != nil {
		p.onActive(true)
	}
	go p.pollTelemetryLoop(loopCtx, client)
	return st, nil
}

// StartSandbox spawns an isolated single-instance sandbox preview mpv using staged config files,
// preserving startTimePos when switching from an existing video, or using a generated test pattern.
func (p *PreviewManager) StartSandbox(ctx context.Context, mpvBin, mpvConfText, managedConfText, mediaPath string, startTimePos float64) (PreviewStatus, error) {
	if strings.TrimSpace(mpvBin) == "" {
		return PreviewStatus{}, errors.New("mpv binary not found")
	}
	_ = p.Stop(ctx, false)

	sbDir, err := os.MkdirTemp("", "mpvhub-sandbox-*")
	if err != nil {
		return PreviewStatus{}, err
	}
	if err := os.MkdirAll(filepath.Join(sbDir, ".mpvhub"), 0o700); err != nil {
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, err
	}
	if err := os.WriteFile(filepath.Join(sbDir, "mpv.conf"), []byte(mpvConfText), 0o600); err != nil {
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, err
	}
	if err := os.WriteFile(filepath.Join(sbDir, ".mpvhub", "managed.mpv.conf"), []byte(managedConfText), 0o600); err != nil {
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, err
	}

	var sockPath string
	if runtime.GOOS == "windows" {
		sockPath = `\\.\pipe\mpvhub-sb-` + runtimehub.NewID(4)
	} else {
		sockPath, err = runtimehub.SocketPath(p.runtimeDir, "p-"+runtimehub.NewID(3)+".sock")
		if err != nil {
			_ = os.RemoveAll(sbDir)
			return PreviewStatus{}, err
		}
		_ = os.Remove(sockPath)
	}

	targetMedia := strings.TrimSpace(mediaPath)
	if targetMedia == "" {
		// Generate a deterministic 640x360 P6 PPM color-bar test image (zero external deps, works even without lavfi)
		ppmPath := filepath.Join(sbDir, "test-pattern.ppm")
		if err := writeColorBarsPPM(ppmPath, 640, 360); err == nil {
			targetMedia = ppmPath
		}
	}

	args := []string{
		"--config-dir=" + sbDir,
		"--load-scripts=no",
		"--idle=yes",
		"--force-window=yes",
		"--keep-open=yes",
		"--image-display-duration=inf",
		"--input-ipc-server=" + sockPath,
	}
	if startTimePos > 0 && targetMedia != "" {
		args = append(args, fmt.Sprintf("--start=%.2f", startTimePos))
	}
	if targetMedia != "" {
		args = append(args, targetMedia)
	}

	cmd := exec.Command(mpvBin, args...)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, fmt.Errorf("launch sandbox mpv: %w", err)
	}

	connCtx, connCancel := context.WithTimeout(ctx, 5*time.Second)
	defer connCancel()
	client, err := mpvipc.Connect(connCtx, sockPath)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, fmt.Errorf("connect sandbox mpv IPC: %w", err)
	}

	loopCtx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.mode = "sandbox"
	p.instanceID = ""
	p.client = client
	p.guard = mpvguard.NewPropertyGuard()
	p.cmd = cmd
	p.sandboxDir = sbDir
	p.sandboxSock = sockPath
	p.cancelLoop = cancel
	p.drops = nil
	p.status = PreviewStatus{
		Active: true,
		Mode:   "sandbox",
	}
	st := p.status
	p.mu.Unlock()

	if p.onActive != nil {
		p.onActive(true)
	}
	go func() {
		_ = cmd.Wait()
		_ = p.Stop(context.Background(), false)
	}()
	go p.pollTelemetryLoop(loopCtx, client)
	return st, nil
}

// ApplyProperty hot-applies a live-modifiable mpv property inside PropertyGuard.
func (p *PreviewManager) ApplyProperty(ctx context.Context, key string, val any) (PreviewStatus, error) {
	p.mu.Lock()
	client := p.client
	guard := p.guard
	p.mu.Unlock()
	if client == nil || guard == nil {
		return PreviewStatus{}, errors.New("no active preview session")
	}
	if strings.TrimSpace(key) == "" {
		return PreviewStatus{}, errors.New("empty property key")
	}
	if err := guard.CaptureAndSet(ctx, client, key, val, nil); err != nil {
		return p.Status(), err
	}
	st := p.Status()
	if p.onStatus != nil {
		p.onStatus(st)
	}
	return st, nil
}

// Stop tears down the active preview session.
// On external attachment with commit=false, atomically rolls back every guarded property without touching the user's mpv process.
// On sandbox mode, cleanly quits and cleans up ONLY the managed sandbox process.
func (p *PreviewManager) Stop(ctx context.Context, commit bool) error {
	p.mu.Lock()
	if p.mode == "none" && p.client == nil && p.cmd == nil {
		p.mu.Unlock()
		return nil
	}
	mode := p.mode
	client := p.client
	guard := p.guard
	cmd := p.cmd
	sbDir := p.sandboxDir
	sbSock := p.sandboxSock
	cancel := p.cancelLoop

	p.mode = "none"
	p.instanceID = ""
	p.client = nil
	p.guard = nil
	p.cmd = nil
	p.sandboxDir = ""
	p.sandboxSock = ""
	p.cancelLoop = nil
	p.drops = nil
	p.status = PreviewStatus{Active: false, Mode: "none"}
	st := p.status
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	rctx, rcancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer rcancel()
	if client != nil {
		if guard != nil {
			if commit {
				guard.Commit()
			} else if mode == "external" {
				_ = guard.Rollback(rctx, client)
			}
		}
		if mode == "sandbox" {
			_, _ = client.Command(rctx, []any{"quit"})
		}
		client.Close()
	}
	if mode == "sandbox" && cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if sbSock != "" && runtime.GOOS != "windows" {
		_ = os.Remove(sbSock)
	}
	if sbDir != "" {
		_ = os.RemoveAll(sbDir)
	}
	if p.onActive != nil {
		p.onActive(false)
	}
	if p.onStatus != nil {
		p.onStatus(st)
	}
	return nil
}

func (p *PreviewManager) pollTelemetryLoop(ctx context.Context, client *mpvipc.Client) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-client.Done():
			_ = p.Stop(context.Background(), true)
			return
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
			expectedHw, _ := client.GetPropertyString(pctx, "hwdec")
			hwCur, _ := client.GetPropertyString(pctx, "hwdec-current")
			voCfg, _ := client.GetPropertyString(pctx, "vo-configured")
			paused, _ := client.GetPropertyBool(pctx, "pause")
			timePos, _ := client.GetPropertyFloat(pctx, "time-pos")
			fps, _ := client.GetPropertyFloat(pctx, "estimated-vf-fps")
			var drops int64
			if raw, err := client.GetPropertyRaw(pctx, "frame-drop-count"); err == nil {
				_ = json.Unmarshal(raw, &drops)
			}
			cancel()

			now := time.Now()
			p.mu.Lock()
			if p.client != client {
				p.mu.Unlock()
				return
			}
			// Detect seek jump (>1.5s discontinuity) -> gray telemetry for 1.5s to prevent false alarms
			if math.Abs(timePos-p.lastTimePos) > 1.5 && p.lastTimePos > 0 {
				p.lastSeekAt = now
			}
			p.lastTimePos = timePos

			// Sliding 3-second drop delta window
			p.drops = append(p.drops, dropSample{at: now, count: drops})
			cutoff := now.Add(-3 * time.Second)
			idx := 0
			for idx < len(p.drops)-1 && p.drops[idx].at.Before(cutoff) {
				idx++
			}
			if idx > 0 {
				p.drops = p.drops[idx:]
			}
			var deltaDrops int64
			if len(p.drops) >= 2 {
				d := p.drops[len(p.drops)-1].count - p.drops[0].count
				if d > 0 {
					deltaDrops = d
				}
			}

			hwWantOn := expectedHw != "" && expectedHw != "no"
			hwActuallyOff := hwCur == "" || hwCur == "no"
			gray := paused || (!p.lastSeekAt.IsZero() && now.Sub(p.lastSeekAt) < 1500*time.Millisecond)

			p.status = PreviewStatus{
				Active:         true,
				Mode:           p.mode,
				InstanceID:     p.instanceID,
				ExpectedHwdec:  expectedHw,
				HwdecCurrent:   hwCur,
				HwdecFallback:  hwWantOn && hwActuallyOff,
				DeltaDrops3s:   deltaDrops,
				EstimatedVfFps: math.Round(fps*10) / 10,
				VOConfigured:   voCfg,
				Paused:         paused,
				TelemetryGray:  gray,
				TimePos:        math.Round(timePos*10) / 10,
			}
			if p.guard != nil {
				p.status.ModifiedProps = p.guard.ModifiedProps()
			}
			st := p.status
			p.mu.Unlock()

			if p.onStatus != nil {
				p.onStatus(st)
			}
		}
	}
}

func writeColorBarsPPM(path string, w, h int) error {
	header := fmt.Sprintf("P6\n%d %d\n255\n", w, h)
	buf := make([]byte, 0, len(header)+w*h*3)
	buf = append(buf, header...)
	bars := [][3]byte{
		{235, 235, 235}, {235, 235, 16}, {16, 235, 235}, {16, 235, 16},
		{235, 16, 235}, {235, 16, 16}, {16, 16, 235}, {24, 24, 28},
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if y > h*3/4 {
				// Bottom smooth gradient bar to visibly test debanding
				g := byte((x * 255) / w)
				buf = append(buf, g/3, g/2, g)
				continue
			}
			c := bars[(x*len(bars))/w]
			buf = append(buf, c[0], c[1], c[2])
		}
	}
	return os.WriteFile(path, buf, 0o600)
}
