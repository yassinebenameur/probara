package monitors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	ctxpkg "github.com/yassinebenameur/probara/shared/context"
	"github.com/yassinebenameur/probara/shared/logger"
)

// A UDP test sends a datagram of the caller's choosing to a host of the
// caller's choosing, so POST /monitors/test needs write access for it, like
// a domain lookup. An NTP test (a fixed query) stays open to readers.
func TestUDPTestCheckRequiresWrite(t *testing.T) {
	for _, tc := range []struct {
		name, monitorType, role, scope string
		config                         map[string]any
		want                           int
	}{
		{"udp viewer", "udp", "viewer", "", udpTestConfig, http.StatusForbidden},
		{"udp read key", "udp", "", "read", udpTestConfig, http.StatusForbidden},
		{"udp editor", "udp", "editor", "", udpTestConfig, http.StatusOK},
		{"udp write key", "udp", "", "write", udpTestConfig, http.StatusOK},
		{"ntp viewer", "ntp", "viewer", "", map[string]any{"host": "time.example.com"}, http.StatusOK},
		{"ntp read key", "ntp", "", "read", map[string]any{"host": "time.example.com"}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHandlers(NewMockMonitorService(), nil, nil, logger.New("test", "error"), t.TempDir())
			queue := &testCheckRequester{}
			h.jobRequester = queue
			ctx := ctxpkg.WithTenantID(context.Background(), uuid.NewString())
			if tc.role != "" {
				ctx = ctxpkg.WithRole(ctx, tc.role)
			}
			if tc.scope != "" {
				ctx = ctxpkg.WithAuthScope(ctx, tc.scope)
			}
			body, _ := json.Marshal(map[string]any{"type": tc.monitorType, "config": tc.config})
			w := httptest.NewRecorder()
			h.TestMonitorConfig(w, httptest.NewRequest(http.MethodPost, "/api/v1/monitors/test", strings.NewReader(string(body))).WithContext(ctx))
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusForbidden && queue.calls != 0 {
				t.Fatal("forbidden UDP test reached a worker")
			}
		})
	}
}

var udpTestConfig = map[string]any{"host": "game.example.com", "port": 27015, "send": "x", "expect": "y"}
