package webtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
)

// minimalTestPDF returns a byte-exact, hand-assembled one-page PDF-1.4 document, the same fixture
// internal/httpapi/reports_test.go and internal/report/render_test.go each build for the same reason
// (duplicated, not imported: both are unexported inside a _test.go file in a different package):
// Client.Render's own post-render normalizeMetadata step (pdfcpu) parses the sidecar's response as a
// real PDF, so arbitrary bytes fail there with an xref error before a job can ever reach ready.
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

// fakeReportSidecar starts an httptest.Server standing in for peart-render, the same shape
// internal/report/queue_test.go's own unexported fakeSidecar and internal/httpapi/reports_test.go's
// own fakeRenderSidecar already build -- duplicated here because both are unexported inside a
// _test.go file in a different package, unreachable from this one. Answers /healthz like the real
// sidecar and /render with minimalTestPDF(); which format the caller actually asked for is out of
// scope for a browser test, which only ever exercises the generate/poll/download/release/withdraw
// UI, never the rendered bytes' own content.
func fakeReportSidecar(t *testing.T) *report.Client {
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
			t.Fatalf("webtest: decode fake render request: %v", err)
		}
		jobDir := filepath.Join(workRoot, req.JobID)
		if err := os.MkdirAll(jobDir, 0o700); err != nil {
			t.Fatalf("webtest: create fake job dir: %v", err)
		}
		body := minimalTestPDF()
		if err := os.WriteFile(filepath.Join(jobDir, "out.pdf"), body, 0o600); err != nil {
			t.Fatalf("webtest: write fake rendered artefact: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"job_id": req.JobID, "size_bytes": len(body)})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, err := report.NewClient(srv.URL, "test-token", workRoot, 2*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("webtest: report.NewClient: %v", err)
	}
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("webtest: fake sidecar CheckVersion: %v", err)
	}
	return c
}
