package web

// Fork-only (mjshuster1): OPENMESSAGES_CONTROL_AUTH switches between upstream
// #261's enforcement and the #144 accept-and-log stage, which stays the
// default on this fork.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/maxghenis/openmessage/internal/db"
	"github.com/rs/zerolog"
)

func unsetControlAuthEnv(t *testing.T) {
	t.Helper()
	t.Setenv(ControlAuthEnv, "") // restores the original value after the test
	if err := os.Unsetenv(ControlAuthEnv); err != nil {
		t.Fatal(err)
	}
}

func TestControlAuthModeFromEnv(t *testing.T) {
	for value, want := range map[string]string{
		"enforce":        AuthModeEnforce,
		"":               AuthModeAcceptAndLog,
		"ENFORCE":        AuthModeAcceptAndLog,
		" enforce":       AuthModeAcceptAndLog,
		"1":              AuthModeAcceptAndLog,
		"accept-and-log": AuthModeAcceptAndLog,
	} {
		t.Setenv(ControlAuthEnv, value)
		if got := ControlAuthModeFromEnv(); got != want {
			t.Errorf("%s=%q: mode = %q, want %q", ControlAuthEnv, value, got, want)
		}
	}
	unsetControlAuthEnv(t)
	if got := ControlAuthModeFromEnv(); got != AuthModeAcceptAndLog {
		t.Fatalf("unset: mode = %q, want %q", got, AuthModeAcceptAndLog)
	}
}

// newModeTestHandler builds the real API handler with the mode read from the
// environment, as serve does, and an MCP handler that answers 200.
func newModeTestHandler(t *testing.T) (http.Handler, *ControlAuth) {
	t.Helper()
	store, err := db.New(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	a, err := NewControlAuth(t.TempDir(), ControlAuthModeFromEnv(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	mcp := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return APIHandlerWithOptions(store, nil, zerolog.Nop(), mcp, APIOptions{Auth: a}), a
}

func serveModeRequest(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:7007"+path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func statusAuthMode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Auth map[string]any `json:"auth"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /api/status: %v\n%s", err, w.Body.String())
	}
	mode, _ := body.Auth["mode"].(string)
	return mode
}

func TestControlAuthDefaultDispatchesTokenlessRequests(t *testing.T) {
	unsetControlAuthEnv(t)
	h, _ := newModeTestHandler(t)

	status := serveModeRequest(h, http.MethodGet, "/api/status", "")
	if status.Code != http.StatusOK {
		t.Fatalf("tokenless /api/status = %d, want 200 (accept-and-log)", status.Code)
	}
	if mode := statusAuthMode(t, status); mode != AuthModeAcceptAndLog {
		t.Fatalf("/api/status auth.mode = %q, want %q", mode, AuthModeAcceptAndLog)
	}
	if w := serveModeRequest(h, http.MethodPost, "/mcp", ""); w.Code != http.StatusOK {
		t.Fatalf("tokenless /mcp = %d, want 200 (accept-and-log)", w.Code)
	}
	if w := serveModeRequest(h, http.MethodGet, "/healthz", ""); w.Code != http.StatusOK {
		t.Fatalf("tokenless /healthz = %d, want 200", w.Code)
	}
	// A bootstrap link hands out the token's cookie, so minting one needs the
	// token even when other requests are only logged.
	if w := serveModeRequest(h, http.MethodPost, BootstrapLinkPath, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("tokenless bootstrap-link mint = %d, want 401", w.Code)
	}
}

func TestControlAuthEnforceRefusesTokenlessRequests(t *testing.T) {
	t.Setenv(ControlAuthEnv, "enforce")
	h, a := newModeTestHandler(t)

	for _, req := range []struct{ method, path string }{
		{http.MethodGet, "/api/status"},
		{http.MethodPost, "/mcp"},
	} {
		if w := serveModeRequest(h, req.method, req.path, ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("tokenless %s %s = %d, want 401", req.method, req.path, w.Code)
		}
	}
	if w := serveModeRequest(h, http.MethodGet, "/healthz", ""); w.Code != http.StatusOK {
		t.Fatalf("tokenless /healthz = %d, want 200", w.Code)
	}
	status := serveModeRequest(h, http.MethodGet, "/api/status", a.token)
	if status.Code != http.StatusOK {
		t.Fatalf("authenticated /api/status = %d, want 200", status.Code)
	}
	if mode := statusAuthMode(t, status); mode != AuthModeEnforce {
		t.Fatalf("/api/status auth.mode = %q, want %q", mode, AuthModeEnforce)
	}
}
