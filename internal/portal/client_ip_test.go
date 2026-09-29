// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/config"
)

// surfaceUnderProxy is the configuration a real install writes once it puts a terminator in front:
// the connector's own address, and the header that connector sends.
var surfaceUnderProxy = config.SurfaceConfig{
	TrustedProxies:     []string{"127.0.0.1"},
	TrustedProxyHeader: "CF-Connecting-IP",
}

// TestAccessLogRecordsTheResolvedClient is criterion 8's log half, and it is the consequence the
// ticket calls the most serious: the trail is where an investigation starts, and behind a tunnel it
// started at the connector every time. Silent, and only discovered by whoever needed it.
func TestAccessLogRecordsTheResolvedClient(t *testing.T) {
	var buf bytes.Buffer
	restore := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(restore) })

	resolver := config.NewClientIPResolver(surfaceUnderProxy, nil)
	handler := Chain(resolver.Middleware, AccessLog)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	req := httptest.NewRequest(http.MethodGet, "/portal/api/v1/engagements", nil)
	req.RemoteAddr = "127.0.0.1:41234"
	req.Header.Set("CF-Connecting-IP", "203.0.113.7")
	handler.ServeHTTP(httptest.NewRecorder(), req)

	remoteIP := logFieldFromLines(t, buf.String(), "remote_ip")
	if remoteIP != "203.0.113.7" {
		t.Errorf("the access log recorded remote_ip %q, want the client's own %q: behind a tunnel every"+
			" line used to carry the connector's address, so an investigation had nowhere to start",
			remoteIP, "203.0.113.7")
	}
}

// TestAccessLogStillRecordsThePeerWithNothingConfigured is the compatibility half of the same
// assertion, and it is what keeps the test above from passing for a resolver that simply always
// reads the header.
func TestAccessLogStillRecordsThePeerWithNothingConfigured(t *testing.T) {
	var buf bytes.Buffer
	restore := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(restore) })

	resolver := config.NewClientIPResolver(config.SurfaceConfig{}, nil)
	handler := Chain(resolver.Middleware, AccessLog)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	req := httptest.NewRequest(http.MethodGet, "/portal/api/v1/engagements", nil)
	req.RemoteAddr = "127.0.0.1:41234"
	req.Header.Set("CF-Connecting-IP", "203.0.113.7")
	handler.ServeHTTP(httptest.NewRecorder(), req)

	if remoteIP := logFieldFromLines(t, buf.String(), "remote_ip"); remoteIP != "127.0.0.1" {
		t.Errorf("remote_ip = %q, want the peer %q with nothing configured", remoteIP, "127.0.0.1")
	}
}

// logFieldFromLines returns field from the first JSON log line that carries it.
func logFieldFromLines(t *testing.T, out, field string) string {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if v, ok := rec[field].(string); ok {
			return v
		}
	}
	t.Fatalf("no log line carried %q; output was:\n%s", field, out)
	return ""
}

// TestSessionRowRecordsTheResolvedClient is criterion 8's other half. The access log is read by
// whoever is watching; the session row is read by whoever is investigating afterwards, and it is
// the one that outlives the incident.
//
// It goes through the real login handler behind the real middleware, not through AuthService.Login
// directly, because what is under test is precisely that the handler hands the resolved address
// down rather than the peer -- calling the service with an address chosen by the test would assert
// nothing about the six call sites this task changed.
func TestSessionRowRecordsTheResolvedClient(t *testing.T) {
	ctx := context.Background()
	f := newRevocationFixture(t)

	router := NewRouter()
	RegisterAuthRoutes(router, f.svc, nil)
	mux, err := router.Build(AccessLog)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	resolver := config.NewClientIPResolver(surfaceUnderProxy, nil)
	handler := Chain(resolver.Middleware)(mux)

	body := strings.NewReader(`{"email":"portal@acme.example","password":"` + revocationPassword + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/auth/login", body)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:41234"
	req.Header.Set("CF-Connecting-IP", "203.0.113.7")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var ip string
	if err := f.rw.QueryRowContext(ctx,
		`SELECT ip FROM session WHERE user_id = ? ORDER BY created_at DESC LIMIT 1`, f.userID,
	).Scan(&ip); err != nil {
		t.Fatalf("read the session row: %v", err)
	}
	if ip != "203.0.113.7" {
		t.Errorf("the session row recorded ip %q, want the client's own %q: behind a tunnel every session"+
			" carried the connector's address, so the row an investigation reads named the wrong end",
			ip, "203.0.113.7")
	}
}
