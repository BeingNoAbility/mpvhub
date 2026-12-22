package singleinst

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/runtimehub"
	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/watchdog"
)

// StudioDescriptor is written atomically to <runtimeDir>/studio.json (0600) by the lock owner.
type StudioDescriptor struct {
	PID            int    `json:"pid"`
	AdminAddr      string `json:"adminAddr"`
	ControlNetwork string `json:"controlNetwork"` // "unix" or "tcp"
	ControlAddr    string `json:"controlAddr"`
	ControlSecret  string `json:"controlSecret,omitempty"`
	StartedAt      int64  `json:"startedAt"`
}

func descriptorPath(runtimeDir string) string {
	return filepath.Join(runtimeDir, "studio.json")
}

// WriteDescriptor atomically publishes studio.json so secondary processes never see partial writes.
func (l *Lock) WriteDescriptor(desc StudioDescriptor) error {
	if l == nil || l.runtimeDir == "" {
		return errors.New("singleinst: lock not initialized")
	}
	data, err := json.MarshalIndent(desc, "", "  ")
	if err != nil {
		return err
	}
	dst := descriptorPath(l.runtimeDir)
	tmp := dst + ".tmp." + runtimehub.NewID(4)
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	l.mu.Lock()
	l.controlSock = ""
	if desc.ControlNetwork == "unix" {
		l.controlSock = desc.ControlAddr
	}
	l.mu.Unlock()
	return nil
}

// ReadDescriptor reads the current studio.json if present.
func ReadDescriptor(runtimeDir string) (StudioDescriptor, error) {
	raw, err := os.ReadFile(descriptorPath(runtimeDir))
	if err != nil {
		return StudioDescriptor{}, err
	}
	var desc StudioDescriptor
	if err := json.Unmarshal(raw, &desc); err != nil {
		return StudioDescriptor{}, err
	}
	if desc.PID <= 0 || desc.AdminAddr == "" || desc.ControlAddr == "" {
		return StudioDescriptor{}, errors.New("singleinst: incomplete descriptor")
	}
	return desc, nil
}

// WaitAndReadDescriptor polls studio.json with 50ms backoff up to timeout (default 2s)
// to eliminate the TOCTOU window between lock acquisition and descriptor publication.
func WaitAndReadDescriptor(ctx context.Context, runtimeDir string, timeout time.Duration) (StudioDescriptor, error) {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		desc, err := ReadDescriptor(runtimeDir)
		if err == nil && watchdog.IsParentAlive(desc.PID) {
			return desc, nil
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = fmt.Errorf("singleinst: owner pid %d not alive", desc.PID)
		}
		if time.Now().After(deadline) {
			return StudioDescriptor{}, lastErr
		}
		select {
		case <-ctx.Done():
			return StudioDescriptor{}, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
