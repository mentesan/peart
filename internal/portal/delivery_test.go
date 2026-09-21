package portal

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
)

// minimalDeliveryTestPDF is the same byte-exact PDF-1.4 fixture internal/report's own tests build,
// duplicated here because it is unexported there: something Client.Render's normalizeMetadata step
// (pdfcpu) can actually parse, standing in for whatever the real sidecar would have produced.
func minimalDeliveryTestPDF() []byte {
	var buf []byte
	write := func(s string) int {
		offset := len(buf)
		buf = append(buf, s...)
		return offset
	}
	write("%PDF-1.4\n")
	off1 := write("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	off2 := write("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	off3 := write("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> >>\nendobj\n")
	xrefOffset := len(buf)
	write("xref\n0 4\n0000000000 65535 f \n")
	for _, off := range []int{off1, off2, off3} {
		write(fmt.Sprintf("%010d 00000 n \n", off))
	}
	write("trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n")
	write(fmt.Sprintf("%d\n", xrefOffset))
	write("%%EOF")
	return buf
}

// fakeDeliverySidecar starts an httptest server answering peart-render's own /healthz and /render
// shape, always producing minimalDeliveryTestPDF(). It returns a *report.Client already past
// CheckVersion.
func fakeDeliverySidecar(t *testing.T) *report.Client {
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
		if err := os.WriteFile(filepath.Join(jobDir, "out.pdf"), minimalDeliveryTestPDF(), 0o600); err != nil {
			t.Fatalf("write fake rendered pdf: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"job_id": req.JobID, "size_bytes": len(minimalDeliveryTestPDF())})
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

func mustInsertDeliveryReportProfile(t *testing.T, db *sql.DB, id string) {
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

// TestGeneratedButUnreleasedReportIsInvisibleToPortal is task 7.5's own required test: "escreva o
// teste que gera um relatório, não libera, e confirma que ele não aparece nem é baixável pelo
// portal." A report reaching status ready is not the same as a report the client can see -- ADR-
// level, docs/prd.md section 12.1's "gerar não é entregar" -- and this exercises the real
// production path end to end: the same Queue task 7.4 built, then this package's own ListReports
// and GetReportContent, the two reads api/openapi-portal.yaml exposes.
func TestGeneratedButUnreleasedReportIsInvisibleToPortal(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	st := store.New(db)

	client := mustCreateTestClient(t, st, "Acme")
	engagement := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, engagement.ID)
	finding, err := st.CreateFinding(ctx, engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.Publish(ctx, engagement.ID, finding.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + engagement.ID
	mustInsertDeliveryReportProfile(t, db, profileID)

	reportRoot := t.TempDir()
	q := report.NewQueue(st, fakeDeliverySidecar(t), t.TempDir(), reportRoot, t.TempDir(), 2, 4)
	generated, err := q.Submit(
		ctx, engagement.ID, profileID, domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	q.Close()

	confirmed, err := st.GetGeneratedReport(ctx, engagement.ID, generated.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if confirmed.Status != domain.ReportStatusReady {
		t.Fatalf("Status = %q (error %q), want %q: the rest of this test assumes generation succeeded",
			confirmed.Status, confirmed.Error, domain.ReportStatusReady)
	}

	rs := NewReadService(db, st, t.TempDir(), reportRoot)
	actor := testActor(client.ID)

	// Before release: invisible in the list, and not downloadable.
	reports, err := rs.ListReports(ctx, actor, engagement.ID)
	if err != nil {
		t.Fatalf("ListReports before release: %v", err)
	}
	if len(reports) != 0 {
		t.Errorf("ListReports before release = %v, want empty: generating is not delivering", reports)
	}
	if _, err := rs.GetReportContent(ctx, actor, generated.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetReportContent before release = %v, want store.ErrNotFound", err)
	}

	// Release, then confirm the same report is now visible and downloadable, with the exact bytes
	// FinalizeGeneratedReport wrote.
	releasedBy := "releaser-1"
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, role, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'internal', 'admin', ?, 'Releaser', 'x', 1, 1, ?, ?)`,
		releasedBy, releasedBy+"@example.com", now, now,
	); err != nil {
		t.Fatalf("insert releaser account: %v", err)
	}
	if _, err := st.ReleaseGeneratedReport(ctx, engagement.ID, generated.ID, &releasedBy, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	reports, err = rs.ListReports(ctx, actor, engagement.ID)
	if err != nil {
		t.Fatalf("ListReports after release: %v", err)
	}
	if len(reports) != 1 || reports[0].ID != generated.ID {
		t.Fatalf("ListReports after release = %v, want exactly [%s]", reports, generated.ID)
	}

	content, err := rs.GetReportContent(ctx, actor, generated.ID)
	if err != nil {
		t.Fatalf("GetReportContent after release: %v", err)
	}
	// Not a byte-for-byte match against minimalDeliveryTestPDF(): Client.Render's own
	// normalizeMetadata step (task 7.3) always re-serialises the PDF on the way out of the sidecar
	// client, before FinalizeGeneratedReport ever sees it. What must match is the delivery hash
	// GeneratedReport itself records, since that is the value anyone verifying "is this the report
	// that was handed over" would actually check.
	sum := sha256.Sum256(content.Data)
	digest := hex.EncodeToString(sum[:])
	if confirmed.SHA256 == nil || digest != *confirmed.SHA256 {
		t.Errorf("downloaded content hash = %s, want the recorded delivery hash %v", digest, confirmed.SHA256)
	}

	// Withdraw, then confirm it goes invisible again without ceasing to exist.
	if _, err := st.WithdrawGeneratedReport(ctx, engagement.ID, generated.ID, nil); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}
	reports, err = rs.ListReports(ctx, actor, engagement.ID)
	if err != nil {
		t.Fatalf("ListReports after withdrawal: %v", err)
	}
	if len(reports) != 0 {
		t.Errorf("ListReports after withdrawal = %v, want empty again", reports)
	}
	if _, err := rs.GetReportContent(ctx, actor, generated.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetReportContent after withdrawal = %v, want store.ErrNotFound", err)
	}
}
