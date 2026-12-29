package studio

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

const maxExtSSEEventBytes = 16 * 1024

type extStreamKey struct {
	windowID  string
	serviceID string
	startedAt int64
	pluginID  string
}

type activeExtStream struct {
	cancel context.CancelFunc
}

// extEventMux maintains at most ONE upstream GET /ext/v1/events SSE connection per live L3 extension
// (declaring capabilities.events: true), ONLY while at least one Admin or Companion frontend SSE
// subscriber is connected. Upstream events are validated, capped at 16 KiB, and multiplexed onto
// Studio's existing /api/events and /api/companion/events hubs.
type extEventMux struct {
	server *Server

	mu      sync.Mutex
	closed  bool
	streams map[extStreamKey]*activeExtStream
}

func newExtEventMux(s *Server) *extEventMux {
	return &extEventMux{
		server:  s,
		streams: make(map[extStreamKey]*activeExtStream),
	}
}

func (m *extEventMux) Close() {
	m.mu.Lock()
	m.closed = true
	for k, st := range m.streams {
		st.cancel()
		delete(m.streams, k)
	}
	m.mu.Unlock()
}

func extHasCompanionPlane(decl runtimehub.ExtensionDecl) bool {
	c := decl.Capabilities
	return c.CompanionManifest || c.CompanionState || c.CompanionTune || c.CompanionAction || len(decl.AllowedCompanionRoutes) > 0
}

// Reconcile aligns active upstream SSE streams with the current live WindowGroups and subscriber demand.
// When both adminActive and compActive are false, all upstream connections are immediately torn down.
// Admin-only extensions (no Companion capabilities) are NEVER subscribed for Companion-only demand and NEVER
// broadcast to Companion LAN SSE clients.
func (m *extEventMux) Reconcile(wins []runtimehub.WindowGroup, adminActive, compActive bool) {
	desired := make(map[extStreamKey]struct {
		win          runtimehub.WindowGroup
		bound        runtimehub.BoundExtension
		hasCompanion bool
	})
	if adminActive || compActive {
		for _, w := range wins {
			for _, b := range w.Extensions {
				if !b.Decl.Capabilities.Events {
					continue
				}
				hasComp := extHasCompanionPlane(b.Decl)
				if !adminActive && !hasComp {
					continue
				}
				key := extStreamKey{
					windowID:  w.WindowID,
					serviceID: b.Service.InstanceID,
					startedAt: b.Service.StartedAt,
					pluginID:  b.Decl.PluginID,
				}
				desired[key] = struct {
					win          runtimehub.WindowGroup
					bound        runtimehub.BoundExtension
					hasCompanion bool
				}{win: w, bound: b, hasCompanion: hasComp}
			}
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	// Cancel streams no longer desired
	for k, st := range m.streams {
		if _, keep := desired[k]; !keep {
			st.cancel()
			delete(m.streams, k)
		}
	}
	// Start newly desired streams
	for k, item := range desired {
		if _, exists := m.streams[k]; exists {
			continue
		}
		parentCtx := m.server.runCtx
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		ctx, cancel := context.WithCancel(parentCtx)
		m.streams[k] = &activeExtStream{cancel: cancel}
		go m.runStream(ctx, k, item.bound, item.hasCompanion)
	}
}

func (m *extEventMux) newStreamingClient(rec runtimehub.InstanceRecord) *http.Client {
	tr := &http.Transport{
		DisableKeepAlives: true,
	}
	if rec.RPCNetwork == "unix" {
		sockPath := rec.RPCAddr
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			d.Timeout = 5 * time.Second
			return d.DialContext(ctx, "unix", sockPath)
		}
	} else {
		tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	}
	return &http.Client{
		Timeout:   0, // long-lived SSE stream; lifecycle governed by ctx cancellation
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (m *extEventMux) runStream(ctx context.Context, key extStreamKey, bound runtimehub.BoundExtension, hasCompanion bool) {
	backoff := 500 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		connected := m.consumeOnce(ctx, key, bound, hasCompanion)
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = 500 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 5*time.Second {
			backoff *= 2
			if backoff > 5*time.Second {
				backoff = 5 * time.Second
			}
		}
	}
}

func (m *extEventMux) consumeOnce(ctx context.Context, key extStreamKey, bound runtimehub.BoundExtension, hasCompanion bool) bool {
	svc := bound.Service
	if err := runtimehub.ValidateRPCTransport(m.server.runtimeDir, svc.RPCNetwork, svc.RPCAddr, svc.RPCSecret); err != nil {
		return false
	}
	client := m.newStreamingClient(svc)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, runtimehub.RPCBaseURL(svc)+"/ext/v1/events", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("X-Mpvhub-Plugin-Id", key.pluginID)
	req.Header.Set("X-Mpvhub-Locale", m.server.effectiveLocale())
	if svc.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+svc.RPCSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), maxExtSSEEventBytes+4096)

	var eventName string
	var dataBuf strings.Builder
	oversized := false

	dispatch := func() {
		defer func() {
			eventName = ""
			dataBuf.Reset()
			oversized = false
		}()
		if oversized || dataBuf.Len() == 0 {
			return
		}
		m.dispatchUpstreamEvent(key, eventName, dataBuf.String(), hasCompanion)
	}

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			dispatch()
			continue
		}
		if strings.HasPrefix(line, ":") {
			// Heartbeat/comment frame
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			chunk := strings.TrimPrefix(line, "data:")
			chunk = strings.TrimPrefix(chunk, " ")
			if dataBuf.Len()+len(chunk)+1 > maxExtSSEEventBytes {
				oversized = true
				continue
			}
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(chunk)
		}
	}
	dispatch()
	return scanner.Err() == nil
}

func (m *extEventMux) dispatchUpstreamEvent(key extStreamKey, eventName, rawJSON string, hasCompanion bool) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &payload); err != nil || payload == nil {
		return
	}
	// Always stamp authoritative windowId & pluginId so an extension cannot spoof another plugin!
	payload["windowId"] = key.windowID
	payload["pluginId"] = key.pluginID

	switch eventName {
	case "state.changed":
		if m.server.adminSSE != nil {
			m.server.adminSSE.Publish("ext.state", payload)
		}
		if hasCompanion && m.server.companionSSE != nil {
			m.server.companionSSE.Publish("ext.state", payload)
		}
	case "view.invalidated":
		if m.server.adminSSE != nil {
			m.server.adminSSE.Publish("ext.invalidate", payload)
		}
		if hasCompanion && m.server.companionSSE != nil {
			m.server.companionSSE.Publish("ext.invalidate", payload)
		}
	case "schema.invalidated":
		// Schema metadata belongs strictly to the Admin control plane (never Companion LAN).
		if m.server.adminSSE != nil {
			m.server.adminSSE.Publish("ext.schema", payload)
		}
	}
}
