package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

func mustCreateTestDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return path
}

// TestRunServeOpensReadOnlyAndStopsOnContextCancel passes an already-cancelled context, so
// runServe returns immediately after opening the connection instead of waiting on a real OS
// signal, and confirms it reports readiness and exits clean.
func TestRunServeOpensReadOnlyAndStopsOnContextCancel(t *testing.T) {
	path := mustCreateTestDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out, errOut bytes.Buffer
	code := runServe(ctx, path, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, want 0, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "connected, read only") {
		t.Errorf("stdout = %q, want a readiness message", out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errOut.String())
	}
}

func TestRunServeFailsOnMissingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.db")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out, errOut bytes.Buffer
	code := runServe(ctx, path, &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if errOut.Len() == 0 {
		t.Error("stderr is empty, want the open failure reported")
	}
}
