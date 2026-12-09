package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"myclash/internal/core"
	"myclash/internal/settings"
)

// modeHost records the mode the app asks the core to apply.
type modeHost struct{ modes chan string }

func (h *modeHost) Start(context.Context, []byte) error  { return nil }
func (h *modeHost) Reload(context.Context, []byte) error { return nil }
func (h *modeHost) Stop(context.Context) error           { return nil }
func (h *modeHost) Endpoint() core.Endpoint              { return core.Endpoint{} }
func (h *modeHost) Kind() core.Kind                      { return core.KindEmbedded }
func (h *modeHost) SetMode(_ context.Context, mode string) error {
	h.modes <- mode
	return nil
}

// Switching mode must drop live sessions. Existing connections keep the proxy
// they were opened with; without this a browser keeps reusing them and the
// switch looks like it did nothing.
func TestApplyModeClosesConnectionsAndPersists(t *testing.T) {
	var closed atomic.Int32
	var sawDelete atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/connections":
			sawDelete.Store(true)
			closed.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/configs":
			_ = json.NewEncoder(w).Encode(map[string]any{"mode": "direct"})
		case r.Method == http.MethodGet && r.URL.Path == "/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{"proxies": map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a := newTestApp(t)
	a.host = &modeHost{modes: make(chan string, 4)}
	a.client = core.NewClient(core.Endpoint{Addr: srv.Listener.Addr().String(), Secret: "test"})
	a.coreGen = 1
	_ = a.settings.Update(func(s *settings.Settings) { s.Core.Mode = "rule" })

	a.applyMode(2)

	select {
	case mode := <-a.host.(*modeHost).modes:
		if mode != "direct" {
			t.Fatalf("SetMode(%q), want direct", mode)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetMode was not called")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if sawDelete.Load() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !sawDelete.Load() {
		t.Fatal("existing connections were not closed after the mode switch")
	}
	if got := a.settings.Get().Core.Mode; got != "direct" {
		t.Fatalf("settings mode = %q, want direct", got)
	}
	if a.modeIdx != 2 {
		t.Fatalf("modeIdx = %d, want 2", a.modeIdx)
	}
}

// A switch while the core is stopped only persists the choice; the next start
// reads it from settings.
func TestApplyModeWithoutCorePersists(t *testing.T) {
	a := newTestApp(t)
	a.applyMode(1)
	if got := a.settings.Get().Core.Mode; got != "global" {
		t.Fatalf("settings mode = %q, want global", got)
	}
	if a.modeIdx != 1 {
		t.Fatalf("modeIdx = %d, want 1", a.modeIdx)
	}
}
