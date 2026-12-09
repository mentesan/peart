// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/store"
	"gopkg.in/yaml.v3"
)

// TestRegisterAPIRoutesCoversAllRoutePatterns is task SERVE-WIRING's own guard against the bug it
// fixes: httpapi.AllRoutePatterns is the canonical list of every API route family the internal
// surface has, but nothing ever forced registerAPIRoutes -- the function runServe actually calls to
// build its production router -- to register the same set. Four route families (technique,
// methodology, execution-coverage, finding-from-technique) were present in AllRoutePatterns and in
// internal/httpapi's own test router, yet missing here, so `peart serve` 404ed on all four while
// every other test still passed. registerAPIRoutes is called with a zero-valued serveDeps below, safe
// for the same reason AllRoutePatterns itself is safe to call with nil/zero dependencies (that
// function's own doc comment): a Register* call only ever captures a value inside a handler closure,
// never dereferences one during registration itself.
func TestRegisterAPIRoutesCoversAllRoutePatterns(t *testing.T) {
	r := httpapi.NewRouter()
	registerAPIRoutes(r, serveDeps{})

	registered := make(map[string]bool, len(r.Patterns()))
	for _, p := range r.Patterns() {
		registered[p] = true
	}

	for _, want := range httpapi.AllRoutePatterns() {
		if !registered[want] {
			t.Errorf("registerAPIRoutes never registers %q, which httpapi.AllRoutePatterns lists", want)
		}
	}
}

func mustCreateTestDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return path
}

// fakeRenderSidecar answers /healthz with a WeasyPrint version that meets ADR 0005's floor, enough
// for Client.CheckVersion to succeed. Nothing in this test file exercises an actual render, so
// nothing else needs a handler.
func fakeRenderSidecar(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "weasyprint": "70.0"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func testConfig(t *testing.T, dbPath string) config.Config {
	t.Helper()
	// t.TempDir's numbered subdirectories are created 0777 through the umask, so 0755, and runServe
	// refuses an evidence root open to the group or to others. This is the mode a real install has.
	evidenceRoot := t.TempDir()
	if err := os.Chmod(evidenceRoot, 0o700); err != nil {
		t.Fatalf("setting the evidence root mode: %v", err)
	}
	return config.Config{
		DBPath: dbPath, MasterKeyPath: filepath.Join(t.TempDir(), "master.key"),
		EvidenceRoot: evidenceRoot, RenditionRoot: t.TempDir(), ReportRoot: t.TempDir(), LogoRoot: t.TempDir(),
		AvatarRoot: t.TempDir(), InstallationRoot: t.TempDir(),
		Internal: config.SurfaceConfig{ListenAddr: "127.0.0.1:0"}, Portal: config.SurfaceConfig{ListenAddr: "127.0.0.1:0"},
		TLS: false, AcceptInsecureHTTP: true,
		Render: config.RenderConfig{
			BaseURL: fakeRenderSidecar(t), Token: "test-token", WorkRoot: t.TempDir(), Timeout: "5s",
		},
	}
}

func mustListen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	return ln
}

// TestRunServeFailsOnUnopenableDatabase uses a directory, not a missing path: store.Open is
// read-write and creates an ordinary missing file without complaint (make migrate is the separate
// step that then has to run against it), so "the path does not exist yet" is not actually a
// failure this function needs to report. A path that exists but cannot possibly be a SQLite file
// is.
func TestRunServeFailsOnUnopenableDatabase(t *testing.T) {
	path := t.TempDir() // a directory can never open as a database file.

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out, errOut bytes.Buffer
	code := runServe(ctx, testConfig(t, path), mustListen(t), &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the open failure reported")
	}
}

// TestRunServeRefusesUnmigratedDatabase is task 14.1's own required proof: a database store.Open
// just created but Migrate was never run against must refuse to serve, not boot and fail silently
// later on whichever route first touches a column a pending migration would have added -- the
// real-world "Could not load users" this task exists to prevent (docs/implementation-plan.md's own
// Fase 14 rationale, and internal/store.TestCheckMigratedNamesEveryPendingMigration for the store
// layer's own half of this proof).
func TestRunServeRefusesUnmigratedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Unlike TestRunServeFailsOnUnopenableDatabase, this failure is meant to come from
	// store.CheckMigrated actually running a query, not from an already-cancelled context short
	// circuiting it before it gets the chance -- so this context stays live.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out, errOut bytes.Buffer
	code := runServe(ctx, testConfig(t, path), mustListen(t), &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "migration") {
		t.Errorf("stderr = %q, want it to mention the pending migration", errOut.String())
	}
}

// TestRunServeAnswersHealthzThenShutsDownCleanly is task 9.10's own required proof: start the
// process, make a real HTTP request against /healthz and against a protected route with no
// session, confirm the status codes, and confirm cancelling the context actually closes the
// listener instead of leaving it hanging. Mirrors cmd/peart-portal/serve_test.go's own identically
// named test.
func TestRunServeAnswersHealthzThenShutsDownCleanly(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	ln := mustListen(t)
	addr := ln.Addr().String()
	cfg := testConfig(t, dbPath)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	var out, errOut bytes.Buffer
	go func() {
		done <- runServe(ctx, cfg, ln, &out, &errOut)
	}()

	// DisableKeepAlives: a keep-alive connection left idle by this client is exactly what
	// server.Shutdown (serve.go) blocks on draining -- harmless in production, where idle
	// connections drain well inside shutdownTimeout's own 5s, but under `-count=50 -race`'s
	// saturated CPU that drain occasionally outruns it, failing this test on a test-client
	// artifact rather than a real shutdown bug. Each request opens and closes its own connection
	// instead, so cancel() below never leaves one for Shutdown to wait on. Timeout raised from 1s
	// to 10s for the same reason: slack for a slow request under -race, not a production concern.
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	url := "http://" + addr

	mustGetEventually(t, client, url+"/api/v1/healthz", http.StatusOK)

	// A protected route with no session cookie must answer 401, not hang or panic: proof the full
	// router, not just the health probe, is actually wired to this listener, and that SessionActor
	// plus requireRole (task 9.9) are doing their job for real over HTTP.
	resp, err := client.Get(url + "/api/v1/engagements")
	if err != nil {
		t.Fatalf("GET /api/v1/engagements: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/engagements status = %d, want 401", resp.StatusCode)
	}

	// POST /api/v1/auth/login is Public(): reachable with no session at all, but still behind CSRF
	// (task 5.3), which every state-changing request on this surface goes through regardless of its
	// own Authorization declaration -- a real browser's own GET for the login page is what issues
	// the cookie this echoes back as a header, the same double-submit dance
	// internal/webtest/finding_test.go's acquireLockOverHTTP already performs for a different route.
	primeResp, err := client.Get(url + "/index.html")
	if err != nil {
		t.Fatalf("GET /index.html (priming CSRF cookie): %v", err)
	}
	_ = primeResp.Body.Close()
	var csrfToken string
	for _, c := range primeResp.Cookies() {
		if c.Name == "peart_csrf" {
			csrfToken = c.Value
		}
	}
	if csrfToken == "" {
		t.Fatal("server did not set a peart_csrf cookie")
	}

	// A wrong password still reaches AuthService.Login and comes back 401 for a *different* reason
	// than a CSRF or session failure would -- proof the auth routes task 9.9 built are actually
	// mounted on this listener, not just declared.
	loginReq, err := http.NewRequest(http.MethodPost, url+"/api/v1/auth/login",
		strings.NewReader(`{"email":"nobody@example.com","password":"wrong"}`))
	if err != nil {
		t.Fatalf("build login request: %v", err)
	}
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("X-CSRF-Token", csrfToken)
	loginReq.AddCookie(&http.Cookie{Name: "peart_csrf", Value: csrfToken})
	loginResp, err := client.Do(loginReq)
	if err != nil {
		t.Fatalf("POST /api/v1/auth/login: %v", err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST /api/v1/auth/login status = %d, want 401 (invalid credentials, not missing session)",
			loginResp.StatusCode)
	}

	// The static shell is mounted at the bare root, not under /api/v1.
	shellResp, err := client.Get(url + "/index.html")
	if err != nil {
		t.Fatalf("GET /index.html: %v", err)
	}
	_ = shellResp.Body.Close()
	if shellResp.StatusCode != http.StatusOK {
		t.Errorf("GET /index.html status = %d, want 200", shellResp.StatusCode)
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("runServe returned %d after shutdown, want 0, stderr = %s", code, errOut.String())
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("runServe did not return after ctx was cancelled: the listener was left hanging")
	}

	if !strings.Contains(out.String(), "listening on") {
		t.Errorf("stdout = %q, want a readiness message naming the listen address", out.String())
	}

	if _, err := client.Get(url + "/api/v1/healthz"); err == nil {
		t.Error("GET /healthz succeeded after shutdown, want the connection refused")
	}
}

// TestRunServeBootsEvenWhenTheRenderSidecarIsUnreachable is CheckVersion's own "best effort, not
// fatal" contract, exercised for real: report generation is one feature among many this surface
// serves, and a render sidecar that has not come up yet must not take the rest of the server down
// with it.
func TestRunServeBootsEvenWhenTheRenderSidecarIsUnreachable(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	ln := mustListen(t)
	addr := ln.Addr().String()
	cfg := testConfig(t, dbPath)
	cfg.Render.BaseURL = "http://127.0.0.1:1" // refuses every connection

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	var out, errOut bytes.Buffer
	go func() {
		done <- runServe(ctx, cfg, ln, &out, &errOut)
	}()

	client := &http.Client{Timeout: time.Second}
	mustGetEventually(t, client, "http://"+addr+"/api/v1/healthz", http.StatusOK)

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("runServe returned %d, want 0 even with the render sidecar unreachable, stderr = %s", code, errOut.String())
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("runServe did not return after ctx was cancelled")
	}
}

// mustGetEventually retries url with a short backoff until it answers wantStatus or the deadline
// passes: the spawned goroutine's Serve has not necessarily reached its accept loop the instant
// runServe's own goroutine is scheduled.
func mustGetEventually(t *testing.T, client *http.Client, url string, wantStatus int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != wantStatus {
				t.Fatalf("GET %s status = %d, want %d", url, resp.StatusCode, wantStatus)
			}
			return
		}
		lastErr = err
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("GET %s never succeeded before the deadline: %v", url, lastErr)
}

func TestCmdServeFailsOnMissingConfigFile(t *testing.T) {
	if code := cmdServe([]string{"-config", filepath.Join(t.TempDir(), "does-not-exist.yaml")}); code != 2 {
		t.Fatalf("cmdServe: exit code %d, want 2", code)
	}
}

// TestCmdServeFailsOnInvalidConfig confirms cmdServe actually calls Validate, not just Load: a
// config file that parses fine but leaves a required field empty must still be refused before this
// process ever tries to bind a socket.
func TestCmdServeFailsOnInvalidConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("db_path: /tmp/peart.db\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if code := cmdServe([]string{"-config", path}); code != 2 {
		t.Fatalf("cmdServe: exit code %d, want 2", code)
	}
}

// TestLoadServeConfigPEARTRenderTokenEnvVarOverridesConfigFile is compose.yaml's own required
// behavior: the render token shared with the peart-render sidecar comes from one .env entry,
// injected as PEART_RENDER_TOKEN into both containers, and this process must prefer it over
// whatever render.token the mounted config.yaml happens to say.
func TestLoadServeConfigPEARTRenderTokenEnvVarOverridesConfigFile(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, configPath, testConfig(t, dbPath))

	t.Setenv("PEART_RENDER_TOKEN", "token-from-the-environment")

	cfg, err := loadServeConfig(configPath)
	if err != nil {
		t.Fatalf("loadServeConfig: %v", err)
	}
	if cfg.Render.Token != "token-from-the-environment" {
		t.Errorf("Render.Token = %q, want the environment variable's value", cfg.Render.Token)
	}
}

func TestLoadServeConfigWithoutEnvVarKeepsConfigFileToken(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := testConfig(t, dbPath)
	writeConfigFile(t, configPath, cfg)

	got, err := loadServeConfig(configPath)
	if err != nil {
		t.Fatalf("loadServeConfig: %v", err)
	}
	if got.Render.Token != cfg.Render.Token {
		t.Errorf("Render.Token = %q, want %q (unchanged from the file)", got.Render.Token, cfg.Render.Token)
	}
}

// TestLoadServeConfigPEARTWebhookSecretEnvVarSuppliesTheMissingSecret is the webhook's half of what
// the render token already had, and it exists because config.yaml is now group-readable by the
// portal: a secret written there is a secret the internet-facing surface can read. A config naming
// a webhook URL with no secret beside it is refused by validation, so this passing at all is what
// proves the environment value arrives before Validate runs and not after.
func TestLoadServeConfigPEARTWebhookSecretEnvVarSuppliesTheMissingSecret(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := testConfig(t, dbPath)
	cfg.Webhook = config.WebhookConfig{URL: "https://hooks.example.com/services/T0/B0/XXX"}
	writeConfigFile(t, configPath, cfg)

	t.Setenv("PEART_WEBHOOK_SECRET", "secret-from-the-environment")

	got, err := loadServeConfig(configPath)
	if err != nil {
		t.Fatalf("loadServeConfig: %v", err)
	}
	if got.Webhook.Secret != "secret-from-the-environment" {
		t.Errorf("Webhook.Secret = %q, want the environment variable's value", got.Webhook.Secret)
	}
}

// TestLoadServeConfigWithoutWebhookSecretEnvVarIsRefused is the other side of the same behaviour:
// nothing became optional. A webhook URL with no secret anywhere is still a refusal, and it names
// the field, so an operator who moved the URL and forgot the secret is told which one is missing.
func TestLoadServeConfigWithoutWebhookSecretEnvVarIsRefused(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := testConfig(t, dbPath)
	cfg.Webhook = config.WebhookConfig{URL: "https://hooks.example.com/services/T0/B0/XXX"}
	writeConfigFile(t, configPath, cfg)

	_, err := loadServeConfig(configPath)
	if err == nil {
		t.Fatal("want a refusal for a webhook url with no secret, got none")
	}
	if !strings.Contains(err.Error(), "webhook.secret") {
		t.Errorf("the refusal does not name webhook.secret: %v", err)
	}
}

// TestLoadServeConfigWithoutEnvVarKeepsConfigFileWebhookSecret is the path of an installation that
// keeps everything in the file. It must be untouched by this: an empty environment overrides
// nothing.
func TestLoadServeConfigWithoutEnvVarKeepsConfigFileWebhookSecret(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := testConfig(t, dbPath)
	cfg.Webhook = config.WebhookConfig{
		URL:    "https://hooks.example.com/services/T0/B0/XXX",
		Secret: "secret-from-the-file",
	}
	writeConfigFile(t, configPath, cfg)

	got, err := loadServeConfig(configPath)
	if err != nil {
		t.Fatalf("loadServeConfig: %v", err)
	}
	if got.Webhook.Secret != "secret-from-the-file" {
		t.Errorf("Webhook.Secret = %q, want %q (unchanged from the file)", got.Webhook.Secret, "secret-from-the-file")
	}
}

// writeConfigFile marshals cfg as YAML and writes it to path, the same shape a real config.yaml
// has on disk -- loadServeConfig only ever reads a config through config.Load, never a Config
// value directly, so a test exercising it needs a real file.
func writeConfigFile(t *testing.T, path string, cfg config.Config) {
	t.Helper()
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}
