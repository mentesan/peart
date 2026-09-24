package report

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// mustInsertReportRow puts a generated_report row straight into the database in the state a test
// needs, which is the only way to have a pending row with no job behind it -- exactly what a process
// that died mid-generation leaves.
//
// The artefact columns are filled for every row, pending ones included: the schema requires them only
// for 'ready' (migration 0004's own CHECK), and filling them always keeps this helper to one shape.
func mustInsertReportRow(t *testing.T, db *sql.DB, id, engagementID, profileID, status, errText string) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO generated_report (id, engagement_id, profile_id, profile_name, format, document_kind,
		 locale, status, error, storage_path, size_bytes, sha256, enc_scheme, generated_at)
		 VALUES (?, ?, ?, 'perfil de teste', 'pdf', 'full', 'pt-BR', ?, ?,
		 'r/x.pdf', 1, '0000000000000000000000000000000000000000000000000000000000000000',
		 'none', '2026-09-24T12:00:00Z')`,
		id, engagementID, profileID, status, errText)
	if err != nil {
		t.Fatalf("insert generated_report %s: %v", id, err)
	}
}

func mustReadReportStatus(t *testing.T, db *sql.DB, id string) (string, string) {
	t.Helper()
	var status, errText string
	if err := db.QueryRow(
		`SELECT status, COALESCE(error, '') FROM generated_report WHERE id = ?`, id,
	).Scan(&status, &errText); err != nil {
		t.Fatalf("read generated_report %s: %v", id, err)
	}
	return status, errText
}

// blockingSidecar is fakeSidecar with the render held open until release is closed, so a submitted
// report can be observed while it is genuinely still pending rather than in a race with a fast fake.
func blockingSidecar(t *testing.T, release <-chan struct{}) *Client {
	t.Helper()
	workRoot := t.TempDir()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthResponder("68.0"))
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		<-release
		var req renderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode render request: %v", err)
			return
		}
		jobDir := filepath.Join(workRoot, req.JobID)
		if err := os.MkdirAll(jobDir, 0o700); err != nil {
			t.Errorf("create fake job dir: %v", err)
			return
		}
		if err := os.WriteFile(filepath.Join(jobDir, "out.pdf"), minimalPDF(), 0o600); err != nil {
			t.Errorf("write fake rendered pdf: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"job_id": req.JobID, "size_bytes": len(minimalPDF())})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "test-token", workRoot, 30*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("CheckVersion: %v", err)
	}
	return c
}

// TestFailInterruptedReportsReconcilesTheOrphan is the defect: a report left pending by a process that
// died stays pending forever, and the interface shows that as generating. There is no job behind it,
// because the queue that owned it went with the process.
func TestFailInterruptedReportsReconcilesTheOrphan(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	mustInsertReportRow(t, db, "orphan-1", fx.engagementID, fx.profileID, string(domain.ReportStatusPending), "")

	moved, err := FailInterruptedReports(context.Background(), st)
	if err != nil {
		t.Fatalf("FailInterruptedReports: %v", err)
	}
	if moved != 1 {
		t.Errorf("moved = %d, want 1", moved)
	}

	status, reason := mustReadReportStatus(t, db, "orphan-1")
	if status != string(domain.ReportStatusFailed) {
		t.Errorf("status = %q, want %q", status, domain.ReportStatusFailed)
	}
	if reason != reasonInterrupted {
		t.Errorf("reason = %q, want %q", reason, reasonInterrupted)
	}
}

// TestFailInterruptedReportsLeavesFinishedOnesAlone is criterion 3: reconciling is not sweeping. A
// report that already ended, either way, carries a result somebody may have read, and rewriting it
// would be this routine inventing history.
func TestFailInterruptedReportsLeavesFinishedOnesAlone(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	mustInsertReportRow(t, db, "done-1", fx.engagementID, fx.profileID, string(domain.ReportStatusReady), "")
	mustInsertReportRow(t, db, "done-2", fx.engagementID, fx.profileID,
		string(domain.ReportStatusFailed), "falha anterior")

	if _, err := FailInterruptedReports(context.Background(), st); err != nil {
		t.Fatalf("FailInterruptedReports: %v", err)
	}

	status, reason := mustReadReportStatus(t, db, "done-1")
	if status != string(domain.ReportStatusReady) || reason != "" {
		t.Errorf("the ready report became (%q, %q), want it untouched", status, reason)
	}
	if status, reason := mustReadReportStatus(t, db, "done-2"); status != string(domain.ReportStatusFailed) ||
		reason != "falha anterior" {
		t.Errorf("the already-failed report became (%q, %q), want its own reason kept", status, reason)
	}
}

// TestFailInterruptedReportsDoesNotReachALiveJob is criterion 2, and it is what separates reconciling
// from sweeping every pending row: a report submitted after start-up is a legitimate pending one, and
// what keeps it safe is the ordering -- the reconciliation runs before the queue exists.
func TestFailInterruptedReportsDoesNotReachALiveJob(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	mustInsertReportRow(t, db, "orphan-2", fx.engagementID, fx.profileID, string(domain.ReportStatusPending), "")

	// Start-up order: reconcile, then build the queue, then accept work.
	if _, err := FailInterruptedReports(context.Background(), st); err != nil {
		t.Fatalf("FailInterruptedReports: %v", err)
	}
	release := make(chan struct{})
	q := NewQueue(st, blockingSidecar(t, release), fx.renditionRoot, t.TempDir(), t.TempDir(), 1, 2)

	live, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID,
		domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if status, _ := mustReadReportStatus(t, db, live.ID); status != string(domain.ReportStatusPending) {
		t.Fatalf("the freshly submitted report is %q, want it still pending", status)
	}

	// A second reconciliation, standing in for a routine that ran too late, must not reach it.
	if _, err := FailInterruptedReports(context.Background(), st); err != nil {
		t.Fatalf("second FailInterruptedReports: %v", err)
	}
	close(release)
	q.Close()

	if status, _ := mustReadReportStatus(t, db, "orphan-2"); status != string(domain.ReportStatusFailed) {
		t.Errorf("the orphan is %q, want it failed", status)
	}
}

// TestFailInterruptedReportsAuditsEveryReconciledReport is why the reconciliation walks the pending
// rows through MarkReportFailed instead of doing one UPDATE over all of them. The batch left the rows
// failed and the trail silent, so the one moment a process admits it lost work was the one moment
// nothing recorded it.
//
// More than one orphan on purpose: with a single row, a reconciliation that audited once regardless of
// how many it touched would look identical to one that audits each.
func TestFailInterruptedReportsAuditsEveryReconciledReport(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	const orphans = 3
	for i := 0; i < orphans; i++ {
		mustInsertReportRow(t, db, fmt.Sprintf("orphan-audit-%d", i), fx.engagementID, fx.profileID,
			string(domain.ReportStatusPending), "")
	}

	moved, err := FailInterruptedReports(context.Background(), st)
	if err != nil {
		t.Fatalf("FailInterruptedReports: %v", err)
	}
	if moved != orphans {
		t.Fatalf("moved = %d, want %d", moved, orphans)
	}

	events, err := st.ListAuditEvents(context.Background(),
		store.AuditEventFilter{Action: "generated_report.failed"}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(events) != moved {
		t.Fatalf("generated_report.failed audit entries = %d, want %d, one per reconciled report",
			len(events), moved)
	}

	// One entry per report, not several for one of them: a loop that audited the same row repeatedly
	// would also produce the right count.
	seen := map[string]bool{}
	for _, ev := range events {
		if seen[ev.SubjectID] {
			t.Errorf("report %s has more than one entry", ev.SubjectID)
		}
		seen[ev.SubjectID] = true
		if got, _ := ev.Detail["reason"].(string); got != reasonInterrupted {
			t.Errorf("entry for %s carries reason %q, want %q", ev.SubjectID, got, reasonInterrupted)
		}
	}
}

// panickingSidecar is a Client whose http client has been taken away, so the first call into the
// render path dereferences nil and panics deep inside run. The panic is synthetic; where it happens
// is not, and it is the same place pdfcpu's own panic came from on a hardened install.
func panickingSidecar(t *testing.T) *Client {
	t.Helper()
	c := fakeSidecar(t)
	c.httpClient = nil
	c.verified.Store(false)
	return c
}

// TestQueuePanicFailsOnlyItsOwnJob is why runGuarded exists. A panic inside a job used to climb out
// of the worker goroutine and end the process, so one report took down every route the internal
// surface serves. The report has to end up failed, the queue has to keep working, and this test
// process has to still be running to assert any of it.
func TestQueuePanicFailsOnlyItsOwnJob(t *testing.T) {
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	q := NewQueue(st, panickingSidecar(t), fx.renditionRoot, t.TempDir(), t.TempDir(), 1, 4)

	first, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID,
		domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	// The second job is the assertion that the worker survived the first: a dead goroutine never
	// drains the channel, and this would stay pending forever.
	second, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID,
		domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("Submit the second job: %v", err)
	}

	q.Close()

	for _, r := range []struct {
		name string
		id   string
	}{{"the job that panicked", first.ID}, {"the job behind it", second.ID}} {
		got, gerr := st.GetGeneratedReport(context.Background(), fx.engagementID, r.id)
		if gerr != nil {
			t.Fatalf("GetGeneratedReport(%s): %v", r.name, gerr)
		}
		if got.Status != domain.ReportStatusFailed {
			t.Errorf("%s: status = %q, want %q", r.name, got.Status, domain.ReportStatusFailed)
		}
	}
}

// TestQueuePanicReasonSaysNothingAboutTheSystem is criterion 3's own half: the panic's value and
// stack name a library, a file and a line, and none of that may reach the report list a pentester
// reads. What is stored is the same generic sentence every other failure in this file uses.
func TestQueuePanicReasonSaysNothingAboutTheSystem(t *testing.T) {
	logged := captureSlog(t)
	st, db := newQueueTestStore(t)
	fx := newQueueTestFixture(t, st, db)
	q := NewQueue(st, panickingSidecar(t), fx.renditionRoot, t.TempDir(), t.TempDir(), 1, 1)

	report, err := q.Submit(
		context.Background(), fx.engagementID, fx.profileID,
		domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	q.Close()

	got, err := st.GetGeneratedReport(context.Background(), fx.engagementID, report.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if got.Error != reasonGenerationFailed {
		t.Errorf("stored reason = %q, want the generic %q", got.Error, reasonGenerationFailed)
	}
	for _, leak := range []string{"runtime", "goroutine", "nil pointer", "/", ".go:", "pdfcpu", "http"} {
		if strings.Contains(got.Error, leak) {
			t.Errorf("the reason a pentester reads contains %q: %q", leak, got.Error)
		}
	}

	// The other side of the split: what the operator gets has to name the panic and where it came
	// from, or the generic sentence above would be the only record and the defect would be invisible.
	out := logged()
	for _, want := range []string{"report generation panicked", "nil pointer", "stack"} {
		if !strings.Contains(out, want) {
			t.Errorf("the local log does not carry %q:\n%s", want, out)
		}
	}
}

// captureSlog redirects the default logger into a buffer for one test and returns a reader for it.
// The buffer is guarded because the workers log from their own goroutines.
func captureSlog(t *testing.T) func() string {
	t.Helper()
	var mu sync.Mutex
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{mu: &mu, w: &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
