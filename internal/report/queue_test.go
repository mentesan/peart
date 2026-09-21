package report

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// newQueueTestStore returns a fresh, migrated Store, plus the raw *sql.DB backing it: package
// report has no store-layer method yet to create a report_profile row (that CRUD is a different,
// not-yet-built task), so tests that need one insert it directly, the same way
// internal/store/profile_test.go's own insertRawReportProfile does from inside that package.
func newQueueTestStore(t *testing.T) (*store.Store, *sql.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "peart.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return store.New(db), db
}

func mustInsertReportProfile(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO report_profile (
			id, slug, name, is_builtin, chain_mode, coverage_detail, watermark_text, confidentiality_label,
			created_at, updated_at
		) VALUES (?, ?, ?, 0, 'summary', 'category', 'CONFIDENTIAL', 'Client Eyes Only', ?, ?)`,
		id, id, id, now, now,
	)
	if err != nil {
		t.Fatalf("insert report_profile: %v", err)
	}
}

func mustGenerateQueueMaster(t *testing.T) *crypto.MasterIdentity {
	t.Helper()
	m, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	return m
}

func mustIngestPNGResult(t *testing.T, width, height int) *evidence.Result {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	result, err := evidence.Ingest(bytes.NewReader(buf.Bytes()), int64(buf.Len()), evidence.DefaultLimits)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	return result
}

// queueTestFixture is one publishable finding, with one image evidence item already rendered
// (GenerateRenditions run, as internal/httpapi's real publish handler now also does), plus the
// report profile LoadInput will resolve against. It gives TestQueue's happy-path test everything
// LoadInput reads: a real published snapshot, a real rendition file on disk, a real profile row.
type queueTestFixture struct {
	engagementID, profileID string
	evidenceRoot            string
	renditionRoot           string
	master                  *crypto.MasterIdentity
}

func newQueueTestFixture(t *testing.T, st *store.Store, db *sql.DB) queueTestFixture {
	t.Helper()
	ctx := context.Background()

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	master := mustGenerateQueueMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()

	if _, err := st.CreateEvidence(
		ctx, e.ID, f.ID, mustIngestPNGResult(t, 12, 9), "screenshot.png", "", nil, master, evidenceRoot,
	); err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	pub, err := st.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := st.GenerateRenditions(ctx, e.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	return queueTestFixture{
		engagementID: e.ID, profileID: profileID,
		evidenceRoot: evidenceRoot, renditionRoot: renditionRoot, master: master,
	}
}

// fakeSidecar starts an httptest server answering /healthz and /render the way peart-render does,
// producing minimalPDF() as the rendered output. It returns a *Client already past CheckVersion, so
// tests can call Render (or, transitively, Queue.Submit) immediately.
func fakeSidecar(t *testing.T) *Client {
	t.Helper()
	workRoot := t.TempDir()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthResponder("68.0"))
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		var req renderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode render request: %v", err)
		}
		jobDir := filepath.Join(workRoot, req.JobID)
		if err := os.MkdirAll(jobDir, 0o700); err != nil {
			t.Fatalf("create fake job dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(jobDir, "out.pdf"), minimalPDF(), 0o600); err != nil {
			t.Fatalf("write fake rendered pdf: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"job_id": req.JobID, "size_bytes": len(minimalPDF())})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "test-token", workRoot, 2*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("CheckVersion: %v", err)
	}
	return c
}

func TestQueueSubmitUnknownProfile(t *testing.T) {
	st, _ := newQueueTestStore(t)
	q := NewQueue(st, fakeSidecar(t), t.TempDir(), t.TempDir(), t.TempDir(), 1, 1)
	defer q.Close()

	e, err := st.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: mustQueueClient(t, st).ID, Title: "x",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}

	_, err = q.Submit(
		context.Background(), e.ID, "no-such-profile", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Submit with an unknown profile = %v, want it to wrap store.ErrNotFound", err)
	}
}

func mustQueueClient(t *testing.T, st *store.Store) store.Client {
	t.Helper()
	c, err := st.CreateClient(context.Background(), store.ClientInput{LegalName: "x", DisplayName: "x", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	return c
}

func TestQueueSubmitAndRunGeneratesReadyReport(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	reportRoot := t.TempDir()
	q := NewQueue(st, fakeSidecar(t), fx.renditionRoot, reportRoot, t.TempDir(), 2, 4)

	report, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID,
		domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if report.Status != domain.ReportStatusPending {
		t.Errorf("Status right after Submit = %q, want %q", report.Status, domain.ReportStatusPending)
	}

	q.Close() // waits for the worker to finish the one job just submitted

	got, err := st.GetGeneratedReport(context.Background(), fx.engagementID, report.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if got.Status != domain.ReportStatusReady {
		t.Fatalf("Status after Close = %q (error %q), want %q", got.Status, got.Error, domain.ReportStatusReady)
	}
	if got.SizeBytes == nil || *got.SizeBytes <= 0 {
		t.Errorf("SizeBytes = %v, want > 0", got.SizeBytes)
	}
	if got.SHA256 == nil || len(*got.SHA256) != 64 {
		t.Errorf("SHA256 = %v, want a 64-character hex digest", got.SHA256)
	}
	if got.StoragePath == nil {
		t.Fatal("StoragePath = nil, want it set")
	}

	onDisk, err := os.ReadFile(filepath.Join(reportRoot, *got.StoragePath))
	if err != nil {
		t.Fatalf("read report file: %v", err)
	}
	if len(onDisk) == 0 {
		t.Error("report file on disk is empty")
	}
}

// TestQueueSubmitLocaleOverridesProfileAndEngagement is job.Locale's own required proof: reported
// directly, a report generated with an explicitly chosen locale rendered in the engagement's own
// default language instead, because the request-level locale reached generated_report.locale but
// never reached the render job (queue.go's own job had no field for it, before this fix). The
// fixture's own profile has no locale of its own and its engagement defaults to "en"
// (newQueueTestFixture, mustInsertReportProfile) -- an explicit "pt-BR" here has to win over both,
// visible in the generated Markdown's own section heading ("Achados", not "Findings").
func TestQueueSubmitLocaleOverridesProfileAndEngagement(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	reportRoot := t.TempDir()
	q := NewQueue(st, fakeSidecar(t), fx.renditionRoot, reportRoot, t.TempDir(), 2, 4)

	report, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID,
		domain.ReportFormatMarkdown, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	q.Close() // waits for the worker to finish the one job just submitted

	got, err := st.GetGeneratedReport(context.Background(), fx.engagementID, report.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if got.Status != domain.ReportStatusReady {
		t.Fatalf("Status after Close = %q (error %q), want %q", got.Status, got.Error, domain.ReportStatusReady)
	}

	onDisk, err := os.ReadFile(filepath.Join(reportRoot, *got.StoragePath))
	if err != nil {
		t.Fatalf("read report file: %v", err)
	}
	if !strings.Contains(string(onDisk), "Achados") {
		t.Errorf("generated markdown does not contain the pt-BR heading \"Achados\", want the explicit\n"+
			"request locale to win over the profile/engagement default (\"en\"): %s", onDisk)
	}
	if strings.Contains(string(onDisk), "## Findings") {
		t.Errorf("generated markdown still carries the English heading, request locale was ignored: %s", onDisk)
	}
}

func TestQueueRunGeneratesEachFormat(t *testing.T) {
	for _, format := range []domain.ReportFormat{
		domain.ReportFormatPDF, domain.ReportFormatXLSX, domain.ReportFormatMarkdown, domain.ReportFormatKit,
	} {
		t.Run(string(format), func(t *testing.T) {
			st, db := newQueueTestStore(t)
			fx := newQueueTestFixture(t, st, db)
			q := NewQueue(st, fakeSidecar(t), fx.renditionRoot, t.TempDir(), t.TempDir(), 1, 1)

			report, err := q.Submit(
				context.Background(), fx.engagementID, fx.profileID, format, domain.ReportDocumentKindFull, "en", nil)
			if err != nil {
				t.Fatalf("Submit: %v", err)
			}
			q.Close()

			got, err := st.GetGeneratedReport(context.Background(), fx.engagementID, report.ID)
			if err != nil {
				t.Fatalf("GetGeneratedReport: %v", err)
			}
			if got.Status != domain.ReportStatusReady {
				t.Fatalf("Status = %q (error %q), want %q", got.Status, got.Error, domain.ReportStatusReady)
			}
			if got.SizeBytes == nil || *got.SizeBytes <= 0 {
				t.Errorf("SizeBytes = %v, want > 0", got.SizeBytes)
			}
		})
	}
}

func TestQueueSubmitRejectsUnknownFormat(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	q := NewQueue(st, fakeSidecar(t), fx.renditionRoot, t.TempDir(), t.TempDir(), 1, 1)

	// Not one of the four values domain.ParseReportFormat accepts. Submit itself does not validate
	// format -- that is the HTTP layer's job, submitReportHandler parsing the request body -- but
	// generated_report.format's own CHECK constraint refuses the insert regardless, a second,
	// independent layer that run's own defensive default case in its format switch backs up but
	// never actually has to reach.
	_, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID,
		domain.ReportFormat("bogus"), domain.ReportDocumentKindFull, "en", nil)
	if err == nil {
		t.Fatal("Submit with an unknown format = nil error, want the CHECK constraint to refuse it")
	}
}

func TestQueueSubmitFailsClosedWhenBacklogIsFull(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)

	// Zero workers: nothing ever drains the channel, so the very first Submit already finds it full
	// (queueDepth 0 means an unbuffered channel, whose non-blocking send always fails with no
	// receiver ready).
	q := NewQueue(st, fakeSidecar(t), fx.renditionRoot, t.TempDir(), t.TempDir(), 0, 0)

	report, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID, domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if report.Status != domain.ReportStatusFailed {
		t.Errorf("Status = %q, want %q: a full backlog must fail closed, not leave a pending row nothing will ever run", report.Status, domain.ReportStatusFailed)
	}
	if report.Error == "" {
		t.Error("Error = empty, want a reason the caller can show")
	}

	got, err := st.GetGeneratedReport(context.Background(), fx.engagementID, report.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if got.Status != domain.ReportStatusFailed {
		t.Errorf("persisted Status = %q, want %q", got.Status, domain.ReportStatusFailed)
	}
}

// TestSummaryReferencePrintsWhatWasStored is criterion 6's invariant at the one place the printed
// value is produced: what the document shows is read off the summary's own row, never resolved a
// second time.
//
// Two full reports are released, so a resolver that decided again here would have another id
// available to return, and returning the stored one would not be luck.
func TestSummaryReferencePrintsWhatWasStored(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	q := NewQueue(st, fakeSidecar(t), fx.renditionRoot, t.TempDir(), t.TempDir(), 1, 4)
	t.Cleanup(q.Close)

	releaser := "releaser-1"
	insertRawUserForQueue(t, db, releaser)

	release := func(format domain.ReportFormat) string {
		r, err := st.CreateGeneratedReport(
			ctx, fx.engagementID, nil, "Perfil", format, domain.ReportDocumentKindFull, "pt-BR", nil)
		if err != nil {
			t.Fatalf("CreateGeneratedReport: %v", err)
		}
		if _, err := st.FinalizeGeneratedReport(
			ctx, fx.engagementID, r.ID, []byte("documento"), nil, t.TempDir()); err != nil {
			t.Fatalf("FinalizeGeneratedReport: %v", err)
		}
		if _, err := st.ReleaseGeneratedReport(ctx, fx.engagementID, r.ID, &releaser, ""); err != nil {
			t.Fatalf("ReleaseGeneratedReport: %v", err)
		}
		return r.ID
	}
	other := release(domain.ReportFormatMarkdown)
	stored := release(domain.ReportFormatPDF)

	ref, err := q.summaryReference(ctx, job{EngagementID: fx.engagementID, SummaryOfReportID: &stored})
	if err != nil {
		t.Fatalf("summaryReference: %v", err)
	}
	if ref == nil {
		t.Fatal("no reference was produced for a summary whose row carries one")
	}
	if ref.ID != stored {
		t.Errorf("the document would print %q while the row stores %q: the reference was decided twice, "+
			"and the two can now disagree", ref.ID, stored)
	}
	if ref.ID == other {
		t.Error("the document prints a report other than the one stored")
	}
	if ref.SHA256 == "" || ref.Format != string(domain.ReportFormatPDF) {
		t.Errorf("the reference carries format %q and hash %q, want the stored report's own",
			ref.Format, ref.SHA256)
	}

	// And with no reference on the row, none is produced: the document then says so in writing.
	none, err := q.summaryReference(ctx, job{EngagementID: fx.engagementID})
	if err != nil {
		t.Fatalf("summaryReference (no reference): %v", err)
	}
	if none != nil {
		t.Errorf("a summary whose row cites nothing produced %+v", none)
	}
}

// insertRawUserForQueue writes the bare user_account row ReleaseGeneratedReport's own foreign key
// needs, without the account machinery this test has no other use for.
func insertRawUserForQueue(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	const now = "2026-01-01T00:00:00Z"
	if _, err := db.Exec(`
		INSERT INTO user_account (id, kind, role, email, display_name, password_hash, totp_enabled,
			is_active, created_at, updated_at)
		VALUES (?, 'internal', 'admin', ?, 'Releaser', 'x', 0, 0, ?, ?)`,
		id, id+"@example.invalid", now, now,
	); err != nil {
		t.Fatalf("insert user_account: %v", err)
	}
}
