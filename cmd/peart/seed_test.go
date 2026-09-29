// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// newSeedTestDB migrates a fresh temporary SQLite database and returns its path, the same setup
// internal/store's own newTestStoreWithSchema uses -- runSeed opens its own store.Store from a
// path, so this test drives it exactly the way `make seed` does, not through an in-process Store.
func newSeedTestDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return path
}

func TestRunSeedProducesACompleteEngagement(t *testing.T) {
	dbPath := newSeedTestDB(t)
	dir := t.TempDir()
	cfg := seedConfig{
		dbPath: dbPath, keyPath: filepath.Join(dir, "master.key"), evidenceRoot: filepath.Join(dir, "evidence"),
		catalogPath: "../../catalogs/peart-web-baseline-1.0-en.yaml",
	}

	var out bytes.Buffer
	if err := runSeed(context.Background(), cfg, &out); err != nil {
		t.Fatalf("runSeed: %v", err)
	}
	if out.Len() == 0 {
		t.Error("runSeed printed no summary")
	}

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer func() { _ = db.Close() }()
	st := store.New(db)
	ctx := context.Background()

	clients, err := st.ListClients(ctx, "", "", 10)
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	if len(clients) != 1 {
		t.Fatalf("len(clients) = %d, want 1", len(clients))
	}

	engagements, err := st.ListEngagements(ctx, store.EngagementFilter{}, "", 10)
	if err != nil {
		t.Fatalf("ListEngagements: %v", err)
	}
	if len(engagements) != 1 {
		t.Fatalf("len(engagements) = %d, want 1", len(engagements))
	}
	engagementID := engagements[0].ID

	assets, err := st.ListAssets(ctx, engagementID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) != 2 {
		t.Fatalf("len(assets) = %d, want 2", len(assets))
	}

	frameworks, err := st.ListEngagementFrameworks(ctx, engagementID)
	if err != nil {
		t.Fatalf("ListEngagementFrameworks: %v", err)
	}
	if len(frameworks) != 1 {
		t.Fatalf("len(frameworks) = %d, want 1 (the seed catalogue adopted)", len(frameworks))
	}
	if !frameworks[0].IsSeed {
		t.Error("adopted framework is not marked IsSeed")
	}

	coverage, err := st.ListCoverage(ctx, engagementID, store.CoverageFilter{AssetID: assets[0].ID}, "", 200)
	if err != nil {
		t.Fatalf("ListCoverage: %v", err)
	}
	if len(coverage) == 0 {
		t.Error("no coverage rows written, want partial coverage")
	}

	findings, err := st.ListFindings(ctx, engagementID, store.FindingFilter{}, "", "", 100)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 12 {
		t.Fatalf("len(findings) = %d, want 12", len(findings))
	}

	severities := map[domain.Severity]int{}
	published, draft := 0, 0
	var payloadFinding, csrfFinding *store.Finding
	for i := range findings {
		f := &findings[i]
		severities[f.Severity]++
		if f.PublishedRevisionID != nil {
			published++
		} else {
			draft++
		}
		if strings.Contains(f.Title, "<script>alert(1)</script>") {
			payloadFinding = f
		}
		if strings.Contains(f.Title, "Cross-Site Request Forgery") {
			csrfFinding = f
		}
	}
	if len(severities) != 5 {
		t.Errorf("findings cover %d distinct severities, want all 5: %v", len(severities), severities)
	}
	if published == 0 || draft == 0 {
		t.Errorf("published = %d, draft = %d, want both represented", published, draft)
	}

	if payloadFinding == nil {
		t.Fatal("no finding title carries the corpus payload verbatim")
	}
	if payloadFinding.Title != "Reflected XSS via search parameter: <script>alert(1)</script>" {
		t.Errorf("payload finding title = %q, payload not stored verbatim", payloadFinding.Title)
	}

	if csrfFinding == nil {
		t.Fatal("no CSRF finding found")
	}
	if !csrfFinding.HasPendingChanges {
		t.Error("CSRF finding does not have pending changes, want an edit after publish")
	}

	var retestFindingID string
	for i := range findings {
		if strings.Contains(findings[i].Title, "Broken authentication") {
			retestFindingID = findings[i].ID
		}
	}
	if retestFindingID == "" {
		t.Fatal("no broken-authentication finding found")
	}
	retests, err := st.ListRetests(ctx, engagementID, retestFindingID)
	if err != nil {
		t.Fatalf("ListRetests: %v", err)
	}
	if len(retests) != 2 {
		t.Fatalf("len(retests) = %d, want 2", len(retests))
	}

	var withEvidence int
	for i := range findings {
		items, err := st.ListEvidence(ctx, engagementID, findings[i].ID)
		if err != nil {
			t.Fatalf("ListEvidence(%s): %v", findings[i].ID, err)
		}
		for _, e := range items {
			if e.HasAnnotation {
				withEvidence++
			}
		}
	}
	if withEvidence < 2 {
		t.Errorf("annotated evidence items = %d, want at least 2", withEvidence)
	}

	chains, err := st.ListAttackChains(ctx, engagementID)
	if err != nil {
		t.Fatalf("ListAttackChains: %v", err)
	}
	if len(chains) != 1 {
		t.Fatalf("len(chains) = %d, want 1", len(chains))
	}
	steps, err := st.ListAttackChainSteps(ctx, engagementID, chains[0].ID)
	if err != nil {
		t.Fatalf("ListAttackChainSteps: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("len(steps) = %d, want 2", len(steps))
	}
}

func TestRunSeedMissingCatalogueFileFailsClosed(t *testing.T) {
	dbPath := newSeedTestDB(t)
	dir := t.TempDir()
	cfg := seedConfig{
		dbPath: dbPath, keyPath: filepath.Join(dir, "master.key"), evidenceRoot: filepath.Join(dir, "evidence"),
		catalogPath: filepath.Join(dir, "does-not-exist.yaml"),
	}
	if err := runSeed(context.Background(), cfg, &bytes.Buffer{}); err == nil {
		t.Fatal("runSeed: want an error for a missing catalogue file, got nil")
	}
}

func TestCmdSeedRequiresDB(t *testing.T) {
	if code := cmdSeed(nil); code != 2 {
		t.Fatalf("cmdSeed(nil): exit code %d, want 2", code)
	}
}

// TestCmdSeedReadsPathsFromConfig proves seed can read db_path, master_key_path and evidence_root
// from the same config.yaml `peart serve` reads, the same drift `migrate_test.go`'s own
// TestCmdMigrateReadsDBPathFromConfig guards against for migrate.
func TestCmdSeedReadsPathsFromConfig(t *testing.T) {
	dbPath := newSeedTestDB(t)
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "master.key")
	evidenceRoot := filepath.Join(dir, "evidence")

	configPath := filepath.Join(dir, "config.yaml")
	content := "db_path: " + dbPath + "\nmaster_key_path: " + keyPath + "\nevidence_root: " + evidenceRoot + "\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if code := cmdSeed([]string{
		"-config", configPath,
		"-catalog", "../../catalogs/peart-web-baseline-1.0-en.yaml",
	}); code != 0 {
		t.Fatalf("cmdSeed: exit code %d", code)
	}

	if _, err := os.Stat(keyPath); err != nil {
		t.Errorf("master identity not written at master_key_path from config: %v", err)
	}
	if _, err := os.Stat(evidenceRoot); err != nil {
		t.Errorf("evidence root not created at evidence_root from config: %v", err)
	}

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer func() { _ = db.Close() }()
	st := store.New(db)
	clients, err := st.ListClients(context.Background(), "", "", 10)
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	if len(clients) != 1 {
		t.Errorf("len(clients) = %d, want 1 (seed ran against db_path from config)", len(clients))
	}
}
