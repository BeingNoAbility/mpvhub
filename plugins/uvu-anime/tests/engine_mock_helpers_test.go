package main_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/app"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/config"
)

// mockMpvServer emulates vanilla mpv JSON IPC for end-to-end Engine verification.
type mockMpvServer struct {
	mu               sync.Mutex
	conn             io.ReadWriteCloser
	props            map[string]any
	commands         []string
	setPropHistory   []string
	overlays         map[int]string
	subAdded         []string
	subRemoved       []int64
	failSecondarySid bool
	debugEvents      chan string
}

func newMockMpvServer(t *testing.T, sockPath, videoPath string) *mockMpvServer {
	t.Helper()
	ln := listenMockMpvIPC(t, sockPath)

	m := &mockMpvServer{
		props: map[string]any{
			"path":           videoPath,
			"pause":          false,
			"time-pos":       1.2,
			"speed":          1.0,
			"sid":            false,
			"sub-visibility": true,
			"osd-dimensions": map[string]int{"w": 0, "h": 0}, // test --vo=null fallback
			"track-list":     []any{},
		},
		overlays:    make(map[int]string),
		debugEvents: make(chan string, 64),
	}
	t.Cleanup(func() {
		_ = ln.Close()
		m.mu.Lock()
		c := m.conn
		m.conn = nil
		m.mu.Unlock()
		if c != nil {
			_ = c.Close()
		}
	})

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		m.mu.Lock()
		m.conn = conn
		m.mu.Unlock()

		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var req struct {
				Command   json.RawMessage `json:"command"`
				RequestID int64           `json:"request_id"`
			}
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				continue
			}
			m.handleCmd(req.Command, req.RequestID)
		}
	}()
	return m
}

func (m *mockMpvServer) writeJSON(v any) {
	m.mu.Lock()
	c := m.conn
	m.mu.Unlock()
	if c == nil {
		return
	}
	b, _ := json.Marshal(v)
	_, _ = c.Write(append(b, '\n'))
}

func (m *mockMpvServer) emitPropChange(name string, val any) {
	m.mu.Lock()
	m.props[name] = val
	m.mu.Unlock()
	m.writeJSON(map[string]any{
		"event": "property-change",
		"name":  name,
		"data":  val,
	})
}

func (m *mockMpvServer) handleSetPropertyCmd(arr []any, reqID int64) {
	key, _ := arr[1].(string)
	m.mu.Lock()
	failSec := key == "secondary-sid" && m.failSecondarySid
	if !failSec {
		m.props[key] = arr[2]
		m.setPropHistory = append(m.setPropHistory, fmt.Sprintf("%s=%v", key, arr[2]))
	}
	m.mu.Unlock()
	if failSec {
		m.writeJSON(map[string]any{"request_id": reqID, "error": "property error"})
		return
	}
	if key == "user-data/uvu-osd-debug" {
		if s, ok := arr[2].(string); ok {
			select {
			case m.debugEvents <- s:
			default:
			}
		}
	}
	m.writeJSON(map[string]any{"request_id": reqID, "error": "success"})
}

func (m *mockMpvServer) handleSubAddCmd(arr []any, reqID int64) {
	path, _ := arr[1].(string)
	flags := "select"
	if len(arr) >= 3 {
		if f, ok := arr[2].(string); ok && f != "" {
			flags = f
		}
	}
	m.mu.Lock()
	m.subAdded = append(m.subAdded, path)
	newTrack := map[string]any{
		"id": 2, "type": "sub", "selected": flags == "select", "external": true,
		"external-filename": path, "title": "UvU Danmaku",
	}
	if flags == "auto" {
		existing, _ := m.props["track-list"].([]map[string]any)
		updated := append([]map[string]any(nil), existing...)
		updated = append(updated, newTrack)
		m.props["track-list"] = updated
	} else {
		m.props["sid"] = 2
		m.props["track-list"] = []map[string]any{newTrack}
	}
	m.mu.Unlock()
	m.writeJSON(map[string]any{"request_id": reqID, "error": "success"})
}

func (m *mockMpvServer) handleSubRemoveCmd(arr []any, reqID int64) {
	sid := int64(arr[1].(float64))
	m.mu.Lock()
	m.subRemoved = append(m.subRemoved, sid)
	if existing, ok := m.props["track-list"].([]map[string]any); ok {
		filtered := make([]map[string]any, 0, len(existing))
		for _, item := range existing {
			if idNum, ok := item["id"].(int); ok && int64(idNum) == sid {
				continue
			}
			filtered = append(filtered, item)
		}
		m.props["track-list"] = filtered
	}
	m.mu.Unlock()
	m.writeJSON(map[string]any{"request_id": reqID, "error": "success"})
}

func (m *mockMpvServer) handleCmd(raw json.RawMessage, reqID int64) {
	var arr []any
	if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
		cmdName, _ := arr[0].(string)
		m.mu.Lock()
		m.commands = append(m.commands, cmdName)
		m.mu.Unlock()

		switch cmdName {
		case "observe_property":
			m.writeJSON(map[string]any{"request_id": reqID, "error": "success"})
		case "get_property":
			key, _ := arr[1].(string)
			m.mu.Lock()
			val := m.props[key]
			m.mu.Unlock()
			m.writeJSON(map[string]any{"request_id": reqID, "error": "success", "data": val})
		case "set_property":
			m.handleSetPropertyCmd(arr, reqID)
		case "sub-add":
			m.handleSubAddCmd(arr, reqID)
		case "sub-remove":
			m.handleSubRemoveCmd(arr, reqID)
		default:
			m.writeJSON(map[string]any{"request_id": reqID, "error": "success"})
		}
		return
	}

	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil && obj["name"] == "osd-overlay" {
		id := int(obj["id"].(float64))
		fmtName, _ := obj["format"].(string)
		data, _ := obj["data"].(string)
		m.mu.Lock()
		if fmtName == "none" {
			delete(m.overlays, id)
		} else {
			m.overlays[id] = data
		}
		m.mu.Unlock()
		m.writeJSON(map[string]any{"request_id": reqID, "error": "success", "data": map[string]any{}})
	}
}

func waitDebugCondition(t *testing.T, ch <-chan string, cond func(app.DebugSnapshot) bool) app.DebugSnapshot {
	t.Helper()
	deadline := time.After(4 * time.Second)
	for {
		select {
		case raw := <-ch:
			var snap app.DebugSnapshot
			if json.Unmarshal([]byte(raw), &snap) == nil && cond(snap) {
				return snap
			}
		case <-deadline:
			t.Fatal("timed out waiting for debug snapshot condition")
		}
	}
}

func startTestEngine(t *testing.T, sockPath string, cfg config.Config) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	client, err := mpvipc.Connect(ctx, sockPath)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		client.Close()
	})
	eng := app.NewEngine(cfg, client)
	doneErr := make(chan error, 1)
	go func() {
		doneErr <- eng.Run(ctx)
	}()
	return cancel, doneErr
}
