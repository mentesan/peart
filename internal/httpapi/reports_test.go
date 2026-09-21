package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
)

// newReportsTestStore is newTestStore's own body, plus the raw *sql.DB: this package has no route
// yet to create a report_profile row (that CRUD is a different, not-yet-built task), so tests that
// need one insert it directly, the same way internal/store/profile_test.go's own
// insertRawReportProfile does from inside that package.
func newReportsTestStore(t *testing.T) (*store.Store, *sql.DB) {
	t.Helper()
	db := openMigratedTestDB(t)
	return store.New(db), db
}

func mustInsertTestReportProfile(t *testing.T, db *sql.DB, id string) {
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

// minimalTestPDF returns a byte-exact, hand-assembled one-page PDF-1.4 document, the same fixture
// internal/report/render_test.go builds for the same reason: something Client.Render's own
// normalizeMetadata step (pdfcpu) can actually parse, standing in for whatever the real sidecar
// would have produced.
func minimalTestPDF() []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	write := func(s string) int {
		offset := buf.Len()
		buf.WriteString(s)
		return offset
	}
	off1 := write("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	off2 := write("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	off3 := write("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> >>\nendobj\n")
	xrefOffset := buf.Len()
	buf.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, off := range []int{off1, off2, off3} {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	buf.WriteString("trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n")
	fmt.Fprintf(&buf, "%d\n", xrefOffset)
	buf.WriteString("%%EOF")
	return buf.Bytes()
}

// fakeRenderSidecar starts an httptest server answering peart-render's own /healthz and /render
// shape, always producing minimalTestPDF(). It returns a *report.Client already past CheckVersion.
func fakeRenderSidecar(t *testing.T) *report.Client {
	t.Helper()
	workRoot := t.TempDir()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "weasyprint": "68.0"})
	})
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JobID string `json:"job_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode render request: %v", err)
		}
		jobDir := filepath.Join(workRoot, req.JobID)
		if err := os.MkdirAll(jobDir, 0o700); err != nil {
			t.Fatalf("create fake job dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(jobDir, "out.pdf"), minimalTestPDF(), 0o600); err != nil {
			t.Fatalf("write fake rendered pdf: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"job_id": req.JobID, "size_bytes": len(minimalTestPDF())})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, err := report.NewClient(srv.URL, "test-token", workRoot, 2*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("report.NewClient: %v", err)
	}
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("CheckVersion: %v", err)
	}
	return c
}

// reportsTestFixture is one publishable finding, published, in an engagement, plus the report
// profile submitReportHandler will resolve against.
type reportsTestFixture struct {
	engagement store.Engagement
	profileID  string
	root       string
}

func newReportsTestFixture(t *testing.T, st *store.Store, db *sql.DB) reportsTestFixture {
	t.Helper()
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f, err := st.CreateFinding(context.Background(), e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.Publish(context.Background(), e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertTestReportProfile(t, db, profileID)

	return reportsTestFixture{engagement: e, profileID: profileID, root: t.TempDir()}
}

func newReportsTestMux(t *testing.T, st *store.Store, q *report.Queue, root string) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterEngagementRoutes(r, st, t.TempDir(), t.TempDir(), t.TempDir())
	RegisterFindingRoutes(r, st, t.TempDir())
	RegisterReportRoutes(r, st, q, root, nil, "")
	RegisterGeneratedReportSignatureRoutes(r, st, root)
	RegisterComplianceRoutes(r, st)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

// TestListGeneratedReportsHandler is the required proof that GET /engagements/{id}/reports exists
// and, unlike the portal's own list (internal/portal/read.go's ListReports, released_at IS NOT NULL
// only), includes a report that never reached ready -- the pentester who just submitted it is
// exactly who needs to see why it failed, not only what a client would eventually be shown.
func TestListGeneratedReportsHandler(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	// workers=0, queueDepth=0: Submit's own job never runs, so it comes back already failed
	// (backlog full) -- the one non-ready status this test can construct deterministically, no
	// timing race against a worker goroutine required.
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 0, 0)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	submitRec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, submitRec)
	if submitted.Status != "failed" {
		t.Fatalf("submit status with no workers = %q, want %q (backlog full)", submitted.Status, "failed")
	}

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+fx.engagement.ID+"/reports", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[[]generatedReportResponse](t, rec)
	if len(got) != 1 {
		t.Fatalf("len(list) = %d, want 1", len(got))
	}
	if got[0].ID != submitted.ID || got[0].Status != "failed" {
		t.Errorf("list[0] = %+v, want id %q and status %q (failed rows must not be filtered out)",
			got[0], submitted.ID, "failed")
	}

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	if rec := doRequest(t, mux, http.MethodGet, "/engagements/"+fx.engagement.ID+"/reports", &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("list status for a non-member = %d, want 404", rec.Code)
	}
}

func TestSubmitReportFullCycleViaHTTP(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	submitted := decodeBody[generatedReportResponse](t, rec)
	if submitted.Status != "pending" {
		t.Errorf("Status right after submit = %q, want %q", submitted.Status, "pending")
	}
	if submitted.RevisionIDs == nil {
		t.Error("RevisionIDs = nil, want an empty slice, never null")
	}

	q.Close() // waits for the one submitted job to finish

	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[generatedReportResponse](t, rec)
	if got.Status != "ready" {
		t.Fatalf("Status after Close = %q (error %q), want %q", got.Status, got.Error, "ready")
	}
	if got.SizeBytes == nil || *got.SizeBytes <= 0 {
		t.Errorf("SizeBytes = %v, want > 0", got.SizeBytes)
	}
	if got.SHA256 == nil || len(*got.SHA256) != 64 {
		t.Errorf("SHA256 = %v, want a 64-character hex digest", got.SHA256)
	}

	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID+"/download", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("download status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q, want application/octet-stream", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("X-Content-Type-Options is not nosniff")
	}
	if disposition := rec.Header().Get("Content-Disposition"); !strings.Contains(disposition, "report.pdf") {
		t.Errorf("Content-Disposition = %q, want it to name report.pdf", disposition)
	}
	if rec.Body.Len() == 0 {
		t.Error("download body is empty, want the rendered artefact bytes")
	}
}

func TestDownloadReportRequiresReady(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 0, 0)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)

	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID+"/download", &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("download status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

func TestDownloadReportNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID+"/download", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("download status = %d, want 404", rec.Code)
	}
}

func TestSubmitReportValidatesBody(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 1, 1)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	tests := []struct {
		name string
		body map[string]any
	}{
		{"missing profile_id", map[string]any{"format": "pdf"}},
		{"missing format", map[string]any{"profile_id": fx.profileID}},
		{"invalid format", map[string]any{"profile_id": fx.profileID, "format": "docx"}},
		{"unknown profile", map[string]any{"profile_id": "no-such-profile", "format": "pdf"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin, tt.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestReportRoutesNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 1, 1)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	if rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &nonMember,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"}); rec.Code != http.StatusNotFound {
		t.Errorf("submit status = %d, want 404", rec.Code)
	}
	if rec := doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID, &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("get status = %d, want 404", rec.Code)
	}
}

func TestReleaseReportRequiresReady(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	// workers=0, queueDepth=0: Submit's own job never runs, so the report stays pending forever,
	// exactly the state this test needs.
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 0, 0)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	if submitted.Status != "failed" {
		t.Fatalf("submit status with no workers = %q, want %q (backlog full)", submitted.Status, "failed")
	}

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("release status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

func TestReleaseAndWithdrawReportFullCycle(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d, body = %s", rec.Code, rec.Body.String())
	}
	released := decodeBody[generatedReportResponse](t, rec)
	if released.ReleasedAt == nil {
		t.Error("ReleasedAt = nil after release, want it set")
	}
	if released.ReleasedBy == nil || *released.ReleasedBy != admin.UserID {
		t.Errorf("ReleasedBy = %v, want a pointer to %q", released.ReleasedBy, admin.UserID)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/reports/"+submitted.ID+"/release", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("withdraw status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID, &admin, nil)
	got := decodeBody[generatedReportResponse](t, rec)
	if got.ReleasedAt != nil {
		t.Errorf("ReleasedAt = %v after withdrawal, want nil", got.ReleasedAt)
	}
	if got.Status != "ready" {
		t.Errorf("Status = %q after withdrawal, want it to stay %q", got.Status, "ready")
	}
}

// TestReleaseReportAcceptsOptionalReleaseNotes proves release_notes (migrations/0012_report_
// release_notes.sql) round-trips through the release endpoint, and that a release with no body at
// all -- what every caller before this task, and reports-list.js's own withdraw call, already send
// -- still succeeds with an empty note rather than a 4xx.
func TestReleaseReportAcceptsOptionalReleaseNotes(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin,
		map[string]any{"release_notes": "Fixed the CVSS score on finding 01."})
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d, body = %s", rec.Code, rec.Body.String())
	}
	released := decodeBody[generatedReportResponse](t, rec)
	if released.ReleaseNotes != "Fixed the CVSS score on finding 01." {
		t.Errorf("ReleaseNotes = %q, want the note sent in the request body", released.ReleaseNotes)
	}

	got := decodeBody[generatedReportResponse](t, doRequest(t, mux, http.MethodGet, "/reports/"+submitted.ID, &admin, nil))
	if got.ReleaseNotes != "Fixed the CVSS score on finding 01." {
		t.Errorf("ReleaseNotes on GET = %q, want the note to survive a fresh read", got.ReleaseNotes)
	}
}

func TestReleaseWithdrawNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	if rec := doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("release status = %d, want 404", rec.Code)
	}
	if rec := doRequest(t, mux, http.MethodDelete, "/reports/"+submitted.ID+"/release", &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("withdraw status = %d, want 404", rec.Code)
	}
}

// TestSubmitRetestSummaryViaHTTP is contract 3: the body carries document_kind, it defaults to the
// full report, and a summary in anything but PDF is refused by name rather than by a constraint
// violation the caller would have to interpret.
func TestSubmitRetestSummaryViaHTTP(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	t.Run("a summary in xlsx is refused, naming the field", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
			map[string]any{"profile_id": fx.profileID, "format": "xlsx", "document_kind": "retest_summary"})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422; body = %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "document_kind") {
			t.Errorf("body = %s, want it to name document_kind", rec.Body.String())
		}
	})

	t.Run("a kind nothing reads is refused", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
			map[string]any{"profile_id": fx.profileID, "format": "pdf", "document_kind": "resumo"})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422; body = %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("a body with no kind still asks for the full report", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
			map[string]any{"profile_id": fx.profileID, "format": "markdown"})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		got := decodeBody[generatedReportResponse](t, rec)
		if got.DocumentKind != "full" {
			t.Errorf("DocumentKind = %q, want full: every caller written before the kind existed has to "+
				"keep getting what it always got", got.DocumentKind)
		}
		if got.SummaryOfReportID != nil {
			t.Errorf("SummaryOfReportID = %v, want null on a full report", got.SummaryOfReportID)
		}
	})

	t.Run("a summary in pdf is accepted and says what it is", func(t *testing.T) {
		rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
			map[string]any{"profile_id": fx.profileID, "format": "pdf", "document_kind": "retest_summary"})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		got := decodeBody[generatedReportResponse](t, rec)
		if got.DocumentKind != "retest_summary" {
			t.Errorf("DocumentKind = %q, want retest_summary", got.DocumentKind)
		}

		q.Close() // waits for the job, so the summary is asserted as a document that really rendered
		rec = doRequest(t, mux, http.MethodGet, "/reports/"+got.ID, &admin, nil)
		ready := decodeBody[generatedReportResponse](t, rec)
		if ready.Status != "ready" {
			t.Fatalf("Status = %q (error %q), want ready", ready.Status, ready.Error)
		}
		if ready.DocumentKind != "retest_summary" {
			t.Errorf("DocumentKind after generation = %q, want retest_summary", ready.DocumentKind)
		}
	})
}

// TestWithdrawIsIdempotentOverHTTP is task WITHDRAW-ONLY-WHAT-WAS-RELEASED at the route: withdrawing
// is idempotent, so a repeated DELETE still answers 204 -- but idempotent has to mean the second call
// does nothing, not that it repeats the first one's effects.
func TestWithdrawIsIdempotentOverHTTP(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	// Never released: the route is asked to reach a state that is already the current one.
	rec = doRequest(t, mux, http.MethodDelete, "/reports/"+submitted.ID+"/release", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("withdraw of a report that was never released = %d, want 204", rec.Code)
	}

	// Released, then withdrawn twice: the second call answers the same way and changes nothing.
	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d, body = %s", rec.Code, rec.Body.String())
	}
	for i := 0; i < 2; i++ {
		rec := doRequest(t, mux, http.MethodDelete, "/reports/"+submitted.ID+"/release", &admin, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("withdraw call %d = %d, want 204", i+1, rec.Code)
		}
	}

	var withdrawals int
	if err := db.QueryRow(
		`SELECT count(*) FROM audit_event WHERE action = ? AND subject_id = ?`,
		"generated_report.withdrawn", submitted.ID,
	).Scan(&withdrawals); err != nil {
		t.Fatalf("count withdrawal events: %v", err)
	}
	if withdrawals != 1 {
		t.Errorf("withdrawal events = %d, want 1: three DELETEs, one of them on a report that was never "+
			"released and one repeating a withdrawal already done", withdrawals)
	}
}

// TestReleasingTwiceOverHTTPAnswersWithTheFirstRelease is criterion 3: the second POST answers the
// way it always did, carrying the state of the release that actually happened.
func TestReleasingTwiceOverHTTPAnswersWithTheFirstRelease(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin,
		map[string]any{"release_notes": "Primeira entrega."})
	if rec.Code != http.StatusOK {
		t.Fatalf("first release = %d, body = %s", rec.Code, rec.Body.String())
	}
	first := decodeBody[generatedReportResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin,
		map[string]any{"release_notes": ""})
	if rec.Code != http.StatusOK {
		t.Fatalf("second release = %d, body = %s", rec.Code, rec.Body.String())
	}
	second := decodeBody[generatedReportResponse](t, rec)

	if second.ReleasedAt == nil || first.ReleasedAt == nil || *second.ReleasedAt != *first.ReleasedAt {
		t.Errorf("released_at = %v, want the first release's own %v", second.ReleasedAt, first.ReleasedAt)
	}

	var notifications int
	if err := db.QueryRow(
		`SELECT count(*) FROM notification WHERE type = 'report_ready' AND subject_id = ?`, submitted.ID,
	).Scan(&notifications); err != nil {
		t.Fatalf("count notifications: %v", err)
	}
	if notifications != 1 {
		t.Errorf("report_ready notifications = %d, want 1: a re-sent request must not reach the client "+
			"as a new document", notifications)
	}
}
