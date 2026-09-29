// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/store"
)

// TestRunServeFailsReportsInterruptedByAPreviousRun is the wiring: the reconciliation has to be
// called at start-up, before the queue exists, or the function is correct and nobody runs it.
//
// The engagement and the report row are written straight into the database, which is what a process
// that died mid-generation leaves behind: a pending row whose job went with the process.
func TestRunServeFailsReportsInterruptedByAPreviousRun(t *testing.T) {
	dbPath := mustCreateTestDB(t)
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	seedInterruptedReport(t, db)
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// A live context, because the reconciliation runs after the database checks and a cancelled one
	// would end the boot before reaching it.
	//
	// The wait is for the effect, never for a clock. The first version of this test slept 300ms and
	// then cancelled, which passed alone and failed inside the full suite: under contention the boot
	// had not reached the reconciliation yet, the cancelled context made it a logged warning, and the
	// row stayed pending. healthz answering is a positive signal that the boot finished, and the
	// reconciliation runs before the router this listener serves even exists.
	ctx, cancel := context.WithCancel(context.Background())
	ln := mustListen(t)
	addr := ln.Addr().String()

	done := make(chan int, 1)
	var out, errOut bytes.Buffer
	go func() { done <- runServe(ctx, testConfig(t, dbPath), ln, &out, &errOut) }()

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	mustGetEventually(t, client, "http://"+addr+"/api/v1/healthz", http.StatusOK)
	cancel()
	<-done

	db, err = store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = db.Close() }()

	var status, reason string
	if err := db.QueryRow(
		`SELECT status, COALESCE(error, '') FROM generated_report WHERE id = 'interrupted-1'`,
	).Scan(&status, &reason); err != nil {
		t.Fatalf("read the report back: %v", err)
	}
	if status != "failed" {
		t.Errorf("status after boot = %q, want %q (stderr: %s)", status, "failed", errOut.String())
	}
	if reason == "" {
		t.Error("the report was failed with no reason, and the schema should not have allowed that")
	}
}

// seedInterruptedReport writes the minimum rows a pending generated_report needs to exist.
func seedInterruptedReport(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO client (id, legal_name, display_name, is_active, created_at, updated_at)
		 VALUES ('c1', 'Cliente', 'Cliente', 1, '2026-09-24T12:00:00Z', '2026-09-24T12:00:00Z')`); err != nil {
		t.Fatalf("insert client: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO engagement (id, client_id, code, title, status, report_locale, created_at, updated_at)
		 VALUES ('e1', 'c1', '2026-001', 'Teste', 'in_progress', 'pt-BR', '2026-09-24T12:00:00Z',
		 '2026-09-24T12:00:00Z')`); err != nil {
		t.Fatalf("insert engagement: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO generated_report (id, engagement_id, profile_name, format, document_kind, locale,
		 status, error, storage_path, size_bytes, sha256, enc_scheme, generated_at)
		 VALUES ('interrupted-1', 'e1', 'perfil', 'pdf', 'full', 'pt-BR', 'pending', '',
		 'r/x.pdf', 1, '0000000000000000000000000000000000000000000000000000000000000000',
		 'none', '2026-09-24T12:00:00Z')`); err != nil {
		t.Fatalf("insert generated_report: %v", err)
	}
}
