// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/store"
)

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

func testServeConfig(t *testing.T, dbPath string) serveConfig {
	t.Helper()
	return serveConfig{
		dbPath: dbPath, renditionRoot: t.TempDir(), reportRoot: t.TempDir(), secureTransport: false,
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

func TestRunServeFailsOnMissingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.db")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out, errOut bytes.Buffer
	code := runServe(ctx, testServeConfig(t, path), mustListen(t), &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the open failure reported")
	}
}

// TestRunServeRefusesUnmigratedDatabase is task 14.1's own required proof for the portal binary,
// mirroring cmd/peart/serve_test.go's own copy of this test: a database store.Open just created but
// Migrate was never run against must refuse to serve. The portal only ever opens its database
// read-only (portal.OpenDB -> store.OpenReadOnly), so this also proves store.CheckMigrated works
// against that connection mode, not only a read-write one.
func TestRunServeRefusesUnmigratedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Unlike TestRunServeFailsOnMissingDatabase, this failure is meant to come from
	// store.CheckMigrated actually running a query, not from an already-cancelled context short
	// circuiting it before it gets the chance -- so this context stays live.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out, errOut bytes.Buffer
	code := runServe(ctx, testServeConfig(t, path), mustListen(t), &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "migration") {
		t.Errorf("stderr = %q, want it to mention the pending migration", errOut.String())
	}
}

// TestRunServeAnswersHealthzThenShutsDownCleanly is task 8.13's own acceptance criterion, made
// concrete: subir o processo, fazer uma requisição HTTP real a /healthz e a uma rota protegida sem
// sessão, conferir os códigos de resposta, e confirmar que o cancelamento do contexto encerra o
// listener em vez de deixá-lo pendurado.
func TestRunServeAnswersHealthzThenShutsDownCleanly(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	ln := mustListen(t)
	addr := ln.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	var out, errOut bytes.Buffer
	go func() {
		done <- runServe(ctx, testServeConfig(t, dbPath), ln, &out, &errOut)
	}()

	// DisableKeepAlives: a keep-alive connection left idle by this client is exactly what
	// server.Shutdown (serve.go) blocks on draining -- harmless in production, where idle
	// connections drain well inside shutdownTimeout's own 5s, but under a saturated CPU (-race,
	// or several packages' own test binaries contending for cores) that drain can occasionally
	// outrun it, failing this test on a test-client artifact rather than a real shutdown bug.
	// cmd/peart/serve_test.go's own identically named test hit the same flake first (commit
	// 9799a5e, reproduced there with -count=50: 2/50 failed with "serve: shutdown: context
	// deadline exceeded") -- this is that same fix, applied to this copy, which the original
	// commit missed. Each request opens and closes its own connection instead, so cancel() below
	// never leaves one for Shutdown to wait on. Timeout raised from 1s to 10s for the same reason:
	// slack for a slow request under contention, not a production concern.
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	url := "http://" + addr

	mustGetEventually(t, client, url+apiPrefix+"/healthz", http.StatusOK)

	// A protected route with no session cookie must answer 401, not hang or panic: proof the full
	// router, not just the health probe, is actually wired to this listener.
	resp, err := client.Get(url + apiPrefix + "/engagements")
	if err != nil {
		t.Fatalf("GET %s/engagements: %v", apiPrefix, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET %s/engagements status = %d, want 401", apiPrefix, resp.StatusCode)
	}

	// The static shell is mounted at the bare root, not under apiPrefix: the same listener answers
	// both, task 8.14's own combination of tasks 8.11-8.13's API with the portal's own pages.
	shellResp, err := client.Get(url + "/login.html")
	if err != nil {
		t.Fatalf("GET /login.html: %v", err)
	}
	_ = shellResp.Body.Close()
	if shellResp.StatusCode != http.StatusOK {
		t.Errorf("GET /login.html status = %d, want 200", shellResp.StatusCode)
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

	// The listener must actually be closed now, not merely stopped accepting new logical routes.
	if _, err := client.Get(url + apiPrefix + "/healthz"); err == nil {
		t.Error("GET /healthz succeeded after shutdown, want the connection refused")
	}
}

// mustGetEventually retries url with a short backoff until it answers wantStatus or the deadline
// passes: the spawned goroutine's Serve has not necessarily reached its accept loop the instant
// runServe's own goroutine is scheduled, and this is the ordinary, non-flaky way to wait for a
// real listener to come up in a test, rather than a fixed sleep.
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
	// Missing every required field; Load succeeds (it is well-formed YAML), Validate must not.
	if err := os.WriteFile(path, []byte("db_path: /tmp/peart.db\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if code := cmdServe([]string{"-config", path}); code != 2 {
		t.Fatalf("cmdServe: exit code %d, want 2", code)
	}
}
