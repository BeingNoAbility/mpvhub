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

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvguard"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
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

	opMu        sync.Mutex // serializes AttachExternal, StartSandbox, and Stop to prevent orphan sandboxes
	mu          sync.Mutex
	sessionGen  uint64
	mode        string
	instanceID  string
	client      *mpvipc.Client
	guard       *mpvguard.PropertyGuard
	cmd         *exec.Cmd
	waitDone    chan struct{}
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

func resolveMpvMediaPath(pathVal, workDir string) string {
	p := strings.TrimSpace(pathVal)
	if p == "" {
		return ""
	}
	if strings.Contains(p, "://") || filepath.IsAbs(p) {
		return p
	}
	if wd := strings.TrimSpace(workDir); wd != "" {
		return filepath.Join(wd, p)
	}
	return p
}

// QueryInstanceMediaInfo opens a short-lived IPC connection to a running mpv socket to read
// its active media path (resolving relative paths via working-directory) and playback position.
func QueryInstanceMediaInfo(ctx context.Context, mpvSocket string) (string, float64) {
	if strings.TrimSpace(mpvSocket) == "" {
		return "", 0
	}
	qctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	client, err := mpvipc.Connect(qctx, mpvSocket)
	if err != nil {
		return "", 0
	}
	defer client.Close()
	pathVal, err := client.GetPropertyString(qctx, "path")
	if err != nil || strings.TrimSpace(pathVal) == "" {
		return "", 0
	}
	workDir, _ := client.GetPropertyString(qctx, "working-directory")
	posVal, _ := client.GetPropertyFloat(qctx, "time-pos")
	return resolveMpvMediaPath(pathVal, workDir), posVal
}

// ActiveMediaInfo queries the currently attached external mpv's active media path and time-pos
// so switching to sandbox preview can resume right at the user's current frame.
func (p *PreviewManager) ActiveMediaInfo(ctx context.Context) (string, float64) {
	p.mu.Lock()
	client := p.client
	mode := p.mode
	p.mu.Unlock()
	if client == nil || mode != "external" {
		return "", 0
	}
	qctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	pathVal, err := client.GetPropertyString(qctx, "path")
	if err != nil || strings.TrimSpace(pathVal) == "" {
		return "", 0
	}
	workDir, _ := client.GetPropertyString(qctx, "working-directory")
	posVal, _ := client.GetPropertyFloat(qctx, "time-pos")
	return resolveMpvMediaPath(pathVal, workDir), posVal
}

// AttachExternal connects to a running user mpv IPC socket for non-destructive live hot-tuning.
// External mpv processes are NEVER restarted or terminated by PreviewManager.
func (p *PreviewManager) AttachExternal(ctx context.Context, mpvSocket, instanceID string) (PreviewStatus, error) {
	if strings.TrimSpace(mpvSocket) == "" {
		return PreviewStatus{}, errors.New("external instance has no mpv IPC socket")
	}
	p.opMu.Lock()
	defer p.opMu.Unlock()
	_ = p.stopLocked(ctx, false)

	client, err := mpvipc.Connect(ctx, mpvSocket)
	if err != nil {
		return PreviewStatus{}, fmt.Errorf("connect external mpv IPC: %w", err)
	}
	loopCtx, cancel := context.WithCancel(context.Background())

	p.mu.Lock()
	p.sessionGen++
	gen := p.sessionGen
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
	if sampled, ok := p.sampleTelemetryOnce(ctx, client); ok {
		st = sampled
	}
	if p.onStatus != nil {
		p.onStatus(st)
	}
	go p.pollTelemetryLoop(loopCtx, client, gen)
	return st, nil
}

// StartSandbox spawns an isolated single-instance sandbox preview mpv using staged config files,
// mapping realConfigDir's sibling includes/shaders read-only and preserving startTimePos.
func (p *PreviewManager) StartSandbox(ctx context.Context, mpvBin, realConfigDir, mpvConfText, managedConfText, mediaPath string, startTimePos float64) (PreviewStatus, error) {
	if strings.TrimSpace(mpvBin) == "" {
		return PreviewStatus{}, errors.New("mpv binary not found")
	}
	p.opMu.Lock()
	defer p.opMu.Unlock()
	_ = p.stopLocked(ctx, false)

	sbDir, err := os.MkdirTemp("", "mpvhub-sandbox-*")
	if err != nil {
		return PreviewStatus{}, err
	}
	if stageErr := mpvenv.StageIsolatedConfigDir(realConfigDir, sbDir, mpvConfText, managedConfText); stageErr != nil {
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, stageErr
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
		if ppmErr := writeColorBarsPPM(ppmPath, 640, 360); ppmErr == nil {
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
	if startTimePos > 0 && !math.IsNaN(startTimePos) && !math.IsInf(startTimePos, 0) && targetMedia != "" {
		args = append(args, fmt.Sprintf("--start=%.2f", startTimePos))
	}
	if targetMedia != "" {
		args = append(args, "--", targetMedia)
	}

	extraRoots := []string{sbDir, realConfigDir}
	if runtime.GOOS != "windows" && sockPath != "" {
		extraRoots = append(extraRoots, filepath.Dir(sockPath))
	}
	if targetMedia != "" && !strings.Contains(targetMedia, "://") {
		extraRoots = append(extraRoots, filepath.Dir(targetMedia))
	}
	cmd := mpvenv.BuildMpvCommand(context.Background(), mpvBin, extraRoots, args...)
	if exe, eerr := os.Executable(); eerr == nil && exe != "" {
		cmd.Env = append(os.Environ(), "MPVHUB_BIN="+exe)
	}
	if startErr := cmd.Start(); startErr != nil {
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, fmt.Errorf("launch sandbox mpv: %w", startErr)
	}

	connCtx, connCancel := context.WithTimeout(ctx, 5*time.Second)
	defer connCancel()
	client, err := mpvipc.Connect(connCtx, sockPath)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if runtime.GOOS != "windows" {
			_ = os.Remove(sockPath)
		}
		_ = os.RemoveAll(sbDir)
		return PreviewStatus{}, fmt.Errorf("connect sandbox mpv IPC: %w", err)
	}

	loopCtx, cancel := context.WithCancel(context.Background())
	waitDone := make(chan struct{})
	p.mu.Lock()
	p.sessionGen++
	gen := p.sessionGen
	p.mode = "sandbox"
	p.instanceID = ""
	p.client = client
	p.guard = mpvguard.NewPropertyGuard()
	p.cmd = cmd
	p.waitDone = waitDone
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
	if sampled, ok := p.sampleTelemetryOnce(ctx, client); ok {
		st = sampled
	}
	if p.onStatus != nil {
		p.onStatus(st)
	}
	go func() {
		_ = cmd.Wait()
		close(waitDone)
		p.stopIfGen(gen, false)
	}()
	go p.pollTelemetryLoop(loopCtx, client, gen)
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
// On sandbox mode, cleanly quits and waits for process exit before cleaning up sbDir.
func (p *PreviewManager) Stop(ctx context.Context, commit bool) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	return p.stopLocked(ctx, commit)
}

func (p *PreviewManager) stopIfGen(gen uint64, commit bool) {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	p.mu.Lock()
	cur := p.sessionGen
	p.mu.Unlock()
	if cur != gen {
		return
	}
	_ = p.stopLocked(context.Background(), commit)
}

func (p *PreviewManager) stopLocked(ctx context.Context, commit bool) error {
	p.mu.Lock()
	if p.mode == "none" && p.client == nil && p.cmd == nil {
		p.mu.Unlock()
		return nil
	}
	mode := p.mode
	client := p.client
	guard := p.guard
	cmd := p.cmd
	waitDone := p.waitDone
	sbDir := p.sandboxDir
	sbSock := p.sandboxSock
	cancel := p.cancelLoop

	p.sessionGen++
	p.mode = "none"
	p.instanceID = ""
	p.client = nil
	p.guard = nil
	p.cmd = nil
	p.waitDone = nil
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
		if waitDone != nil {
			select {
			case <-waitDone:
			case <-time.After(400 * time.Millisecond):
				_ = cmd.Process.Kill()
				select {
				case <-waitDone:
				case <-time.After(800 * time.Millisecond):
				}
			}
		} else {
			_ = cmd.Process.Kill()
		}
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

func (p *PreviewManager) sampleTelemetryOnce(ctx context.Context, client *mpvipc.Client) (PreviewStatus, bool) {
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
		return PreviewStatus{}, false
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
	return st, true
}

func (p *PreviewManager) pollTelemetryLoop(ctx context.Context, client *mpvipc.Client, gen uint64) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-client.Done():
			p.stopIfGen(gen, true)
			return
		case <-ticker.C:
			st, ok := p.sampleTelemetryOnce(ctx, client)
			if !ok {
				return
			}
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
				g := byte(((x * 255) / w) & 0xff)
				buf = append(buf, g/3, g/2, g)
				continue
			}
			c := bars[(x*len(bars))/w]
			buf = append(buf, c[0], c[1], c[2])
		}
	}
	return os.WriteFile(path, buf, 0o600)
}
