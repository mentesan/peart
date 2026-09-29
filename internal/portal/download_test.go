// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

func newDownloadFixture(t *testing.T) (st *store.Store, db *sql.DB, rs *ReadService, renditionRoot, reportRoot string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	renditionRoot, reportRoot = t.TempDir(), t.TempDir()
	st = store.New(db)
	return st, db, NewReadService(db, st, renditionRoot, reportRoot), renditionRoot, reportRoot
}

// knownColor and blackFill mirror internal/evidence/rendition_test.go's own fixture constants
// (unexported there, so not importable across packages): a color that occurs nowhere else in the
// fixture, and the exact fully-opaque black every redaction becomes. Task 6.5's own instruction is
// to reuse task 3.6's pixel verification; this is that reuse, one layer up, proving the portal
// hands back the same bytes Render produced, not just that Render itself redacts correctly.
var (
	knownColor = color.RGBA{R: 250, G: 10, B: 200, A: 255}
	blackFill  = color.RGBA{R: 0, G: 0, B: 0, A: 255}
)

func solidFixturePNG(t *testing.T, width, height int, region image.Rectangle) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := color.RGBA{R: 255, G: 255, B: 255, A: 255}
			if (image.Point{X: x, Y: y}).In(region) {
				c = knownColor
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

func countColorInRegion(t *testing.T, data []byte, region image.Rectangle, target color.RGBA) int {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	count := 0
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			// G115 false positive: color.Color.RGBA()'s own documented contract bounds r/g/b/a to
			// [0, 0xffff]; >>8 narrows that to [0, 0xff], the same RGBA64-to-RGBA8 idiom
			// image/color's own standard-library source uses.
			got := color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)} //nolint:gosec
			if got == target {
				count++
			}
		}
	}
	return count
}

// insertRawRenditionFile writes data to root/<renditionID>-file and inserts the evidence and
// evidence_rendition rows pointing at it, attached to exactly one of findingID or retestID (never
// both, matching evidence's own CHECK constraint). No store method creates either row yet -- task
// 6.3's own note, still true -- so this reaches the tables directly, the same discipline every raw
// insert helper in this package's tests already follows.
func insertRawRenditionFile(
	t *testing.T, db *sql.DB, root, renditionID, engagementID string, findingID, retestID *string,
	data []byte, mime, encScheme string,
) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	evidenceID := renditionID + "-evidence"

	if _, err := db.ExecContext(ctx, `
		INSERT INTO evidence (
			id, engagement_id, finding_id, retest_id, kind, mime, original_filename,
			storage_path, size_bytes, sha256, caption, position, created_at
		) VALUES (?, ?, ?, ?, 'image', ?, 'evidence.png', ?, 1, 'x', '', 0, ?)`,
		evidenceID, engagementID, findingID, retestID, mime, evidenceID+"-original", now,
	); err != nil {
		t.Fatalf("insert evidence: %v", err)
	}

	storagePath := renditionID + "-file"
	if err := os.WriteFile(filepath.Join(root, storagePath), data, 0o600); err != nil {
		t.Fatalf("write rendition file: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO evidence_rendition (
			id, evidence_id, storage_path, size_bytes, sha256, enc_scheme, shapes_hash, created_at
		) VALUES (?, ?, ?, ?, 'x', ?, 'x', ?)`,
		renditionID, evidenceID, storagePath, len(data), encScheme, now,
	); err != nil {
		t.Fatalf("insert evidence_rendition: %v", err)
	}
}

func insertRawReportFile(
	t *testing.T, db *sql.DB, root, reportID, engagementID string, data []byte, released bool, encScheme string,
) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)

	storagePath := reportID + "-file"
	if err := os.WriteFile(filepath.Join(root, storagePath), data, 0o600); err != nil {
		t.Fatalf("write report file: %v", err)
	}

	var releasedAt, releasedBy any
	if released {
		releaserID := reportID + "-releaser"
		if _, err := db.ExecContext(ctx, `
			INSERT INTO user_account (
				id, kind, role, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
			) VALUES (?, 'internal', 'admin', ?, 'Releaser', 'x', 1, 1, ?, ?)`,
			releaserID, releaserID+"@example.com", now, now,
		); err != nil {
			t.Fatalf("insert releaser: %v", err)
		}
		releasedAt, releasedBy = now, releaserID
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO generated_report (
			id, engagement_id, profile_name, format, locale, status, storage_path, sha256, size_bytes,
			enc_scheme, generated_at, released_at, released_by
		) VALUES (?, ?, 'default', 'pdf', 'en', 'ready', ?, 'deadbeef', ?, ?, ?, ?, ?)`,
		reportID, engagementID, storagePath, len(data), encScheme, now, releasedAt, releasedBy,
	); err != nil {
		t.Fatalf("insert generated_report: %v", err)
	}
}

// ---------------------------------------------------------------------------------------------
// GetRenditionContent
// ---------------------------------------------------------------------------------------------

// TestGetRenditionContentRedactionNotRecoverable is task 6.5's own instruction: reuse task 3.6's
// pixel verification to prove the rendition the portal actually serves does not contain the
// content under the redaction, and that what replaces it is solid opaque black, not a blend that
// would leave the original value mathematically recoverable.
func TestGetRenditionContentRedactionNotRecoverable(t *testing.T) {
	st, db, rs, renditionRoot, _ := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	const w, h = 100, 80
	region := image.Rect(20, 20, 60, 50)
	original := solidFixturePNG(t, w, h, region)

	rendered, err := evidence.Render(original, "image/png", evidence.Shapes{{
		Type: evidence.ShapeRedaction,
		X:    float64(region.Min.X), Y: float64(region.Min.Y),
		Width: float64(region.Dx()), Height: float64(region.Dy()),
	}})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	findingID := f.ID
	insertRawRenditionFile(t, db, renditionRoot, "rend-1", e.ID, &findingID, nil, rendered.Data, rendered.MIME, "none")

	content, err := rs.GetRenditionContent(context.Background(), testActor(client.ID), "rend-1")
	if err != nil {
		t.Fatalf("GetRenditionContent: %v", err)
	}

	if n := countColorInRegion(t, content.Data, region, knownColor); n != 0 {
		t.Fatalf("known color occurs in %d pixels of the region the portal served: redaction did not survive service", n)
	}
	want := region.Dx() * region.Dy()
	if n := countColorInRegion(t, content.Data, region, blackFill); n != want {
		t.Fatalf("only %d of %d served pixels are solid opaque black, want all of them", n, want)
	}
	if content.MIME != "image/png" {
		t.Errorf("MIME = %q, want image/png", content.MIME)
	}
}

func TestGetRenditionContentScopedToClient(t *testing.T) {
	st, db, rs, renditionRoot, _ := newDownloadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	findingID := f.ID
	insertRawRenditionFile(t, db, renditionRoot, "rend-1", e.ID, &findingID, nil, []byte("x"), "image/png", "none")

	_, err := rs.GetRenditionContent(context.Background(), testActor(clientB.ID), "rend-1")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

func TestGetRenditionContentRefusesEncryptedArtifact(t *testing.T) {
	st, db, rs, renditionRoot, _ := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	findingID := f.ID
	insertRawRenditionFile(t, db, renditionRoot, "rend-1", e.ID, &findingID, nil, []byte("x"), "image/png", "age")

	_, err := rs.GetRenditionContent(context.Background(), testActor(client.ID), "rend-1")
	if !errors.Is(err, ErrArtifactEncrypted) {
		t.Fatalf("err = %v, want ErrArtifactEncrypted", err)
	}
}

// TestGetRenditionContentRequiresPublishedFindingForFindingEvidence: a rendition attached to a
// still-draft finding's evidence must not be reachable, even by its own correct identifier, the
// same "publication, not existence, is what makes it visible" property task 6.4 already proved
// for the finding itself.
func TestGetRenditionContentRequiresPublishedFindingForFindingEvidence(t *testing.T) {
	st, db, rs, renditionRoot, _ := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	draft, err := st.CreateFinding(context.Background(), e.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Draft", Class: "vulnerability", Severity: "info",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	draftID := draft.ID
	insertRawRenditionFile(t, db, renditionRoot, "rend-1", e.ID, &draftID, nil, []byte("x"), "image/png", "none")

	_, err = rs.GetRenditionContent(context.Background(), testActor(client.ID), "rend-1")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

// TestGetRenditionContentRetestEvidenceHasNoPublicationGate: retest evidence is visible
// immediately, per ADR 0006, whether or not the finding it retests has a published revision.
func TestGetRenditionContentRetestEvidenceHasNoPublicationGate(t *testing.T) {
	st, db, rs, renditionRoot, _ := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)
	rt, err := st.CreateRetest(context.Background(), e.ID, f.ID, store.RetestInput{
		PerformedOn: "2026-02-01", Result: "effective",
	})
	if err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}

	retestID := rt.ID
	insertRawRenditionFile(t, db, renditionRoot, "rend-1", e.ID, nil, &retestID, []byte("proof"), "image/png", "none")

	content, err := rs.GetRenditionContent(context.Background(), testActor(client.ID), "rend-1")
	if err != nil {
		t.Fatalf("GetRenditionContent: %v", err)
	}
	if string(content.Data) != "proof" {
		t.Errorf("Data = %q, want %q", content.Data, "proof")
	}
}

// ---------------------------------------------------------------------------------------------
// GetReportContent
// ---------------------------------------------------------------------------------------------

func TestGetReportContentOnlyReleased(t *testing.T) {
	st, db, rs, _, reportRoot := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawReportFile(t, db, reportRoot, "report-1", e.ID, []byte("%PDF-1.4 released"), true, "none")
	insertRawReportFile(t, db, reportRoot, "report-2", e.ID, []byte("%PDF-1.4 not released"), false, "none")

	content, err := rs.GetReportContent(context.Background(), testActor(client.ID), "report-1")
	if err != nil {
		t.Fatalf("GetReportContent(released): %v", err)
	}
	if string(content.Data) != "%PDF-1.4 released" {
		t.Errorf("Data = %q", content.Data)
	}

	_, err = rs.GetReportContent(context.Background(), testActor(client.ID), "report-2")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetReportContent(not released): err = %v, want store.ErrNotFound", err)
	}
}

func TestGetReportContentScopedToClient(t *testing.T) {
	st, db, rs, _, reportRoot := newDownloadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)
	insertRawReportFile(t, db, reportRoot, "report-1", e.ID, []byte("data"), true, "none")

	_, err := rs.GetReportContent(context.Background(), testActor(clientB.ID), "report-1")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

func TestGetReportContentRefusesEncryptedArtifact(t *testing.T) {
	st, db, rs, _, reportRoot := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawReportFile(t, db, reportRoot, "report-1", e.ID, []byte("data"), true, "age")

	_, err := rs.GetReportContent(context.Background(), testActor(client.ID), "report-1")
	if !errors.Is(err, ErrArtifactEncrypted) {
		t.Fatalf("err = %v, want ErrArtifactEncrypted", err)
	}
}

func TestGetReportContentRecordsAuditOnSuccessAndDenial(t *testing.T) {
	st, db, rs, _, reportRoot := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawReportFile(t, db, reportRoot, "report-1", e.ID, []byte("data"), true, "none")
	actor := testActor(client.ID)

	if _, err := rs.GetReportContent(context.Background(), actor, "report-1"); err != nil {
		t.Fatalf("GetReportContent: %v", err)
	}
	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	found := findAuditEvent(events, "portal.report.download", "report-1")
	if found == nil || found.Result != store.AuditResultSuccess {
		t.Fatalf("audit event = %+v, want a success entry for report-1", found)
	}

	if _, err := rs.GetReportContent(context.Background(), actor, "does-not-exist"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
	events, err = st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	found = findAuditEvent(events, "portal.report.download", "does-not-exist")
	if found == nil || found.Result != store.AuditResultDenied {
		t.Fatalf("audit event = %+v, want a denied entry for does-not-exist", found)
	}
}

// insertRawReportSignatureFile writes a generated_report_signature row for reportID, the same raw-
// SQL-fixture shape insertRawReportFile already uses for its own table -- this package tests
// ReadService against fixtures it builds directly, never through internal/store's own writers.
func insertRawReportSignatureFile(t *testing.T, db *sql.DB, root, reportID string, data []byte) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)

	storagePath := reportID + "-signed-file"
	if err := os.WriteFile(filepath.Join(root, storagePath), data, 0o600); err != nil {
		t.Fatalf("write signature file: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO generated_report_signature (
			id, generated_report_id, storage_path, size_bytes, sha256, enc_scheme,
			provider, signed_at, reference, imported_at
		) VALUES (?, ?, ?, ?, 'signedhash', 'none', 'ICP-Brasil', ?, '', ?)`,
		reportID+"-sig", reportID, storagePath, len(data), now, now,
	); err != nil {
		t.Fatalf("insert generated_report_signature: %v", err)
	}
}

// TestGetReportContentServesSignedArtifactWhenPresent is task REPORT-SIGNED-IMPORT item 4's own
// required proof: a milestone with an imported signature serves that artefact's own bytes, not the
// PEART-generated ones -- the two are deliberately different content in this fixture, so serving the
// wrong one would be caught by a plain string comparison, not just a byte count.
func TestGetReportContentServesSignedArtifactWhenPresent(t *testing.T) {
	st, db, rs, _, reportRoot := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawReportFile(t, db, reportRoot, "report-1", e.ID, []byte("%PDF-1.4 generated by peart"), true, "none")
	insertRawReportSignatureFile(t, db, reportRoot, "report-1", []byte("%PDF-1.4 signed externally"))

	content, err := rs.GetReportContent(context.Background(), testActor(client.ID), "report-1")
	if err != nil {
		t.Fatalf("GetReportContent: %v", err)
	}
	if string(content.Data) != "%PDF-1.4 signed externally" {
		t.Errorf("Data = %q, want the signed artefact's own bytes", content.Data)
	}
}

// TestGetReportContentServesGeneratedArtifactWhenNoSignature proves the ordinary path is unchanged:
// a milestone with no signature imported still serves exactly what it always has.
func TestGetReportContentServesGeneratedArtifactWhenNoSignature(t *testing.T) {
	st, db, rs, _, reportRoot := newDownloadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawReportFile(t, db, reportRoot, "report-1", e.ID, []byte("%PDF-1.4 generated by peart"), true, "none")

	content, err := rs.GetReportContent(context.Background(), testActor(client.ID), "report-1")
	if err != nil {
		t.Fatalf("GetReportContent: %v", err)
	}
	if string(content.Data) != "%PDF-1.4 generated by peart" {
		t.Errorf("Data = %q, want the generated artefact's own bytes", content.Data)
	}
}
