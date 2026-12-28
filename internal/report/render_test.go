// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"context"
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
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// minimalPDF returns a byte-exact, hand-assembled one-page PDF-1.4 document: real xref offsets
// computed from what was actually written, not guessed constants, so a bug in this fixture would
// fail loudly instead of silently exercising pdfcpu's tolerance for a malformed one. It stands in
// for whatever bytes the real sidecar would have returned, in every test that needs
// normalizeMetadata or a fake sidecar's /render handler to have a real PDF to work with.
func minimalPDF() []byte {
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

// minimalPDFWithXMP returns minimalPDF's document with an XMP packet attached to the catalog through
// a /Metadata entry, which is the shape normalizeMetadata's second half exists to strip. The packet
// names a creator tool on purpose: XMP carries its own copy of the document's metadata, independent of
// the Info dictionary and untouched by any rewrite of it, so a stream that survives normalization
// republishes exactly the rendering-pipeline fingerprint docs/security.md section 6.3 requires the
// output not to inherit.
func minimalPDFWithXMP() []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	write := func(s string) int {
		offset := buf.Len()
		buf.WriteString(s)
		return offset
	}

	xmp := `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>` +
		`<x:xmpmeta xmlns:x="adobe:ns:meta/">` +
		`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description rdf:about="" xmlns:xmp="http://ns.adobe.com/xap/1.0/">` +
		`<xmp:CreatorTool>WeasyPrint 70.0</xmp:CreatorTool>` +
		`</rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`

	off1 := write("1 0 obj\n<< /Type /Catalog /Pages 2 0 R /Metadata 4 0 R >>\nendobj\n")
	off2 := write("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	off3 := write("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> >>\nendobj\n")
	off4 := write(fmt.Sprintf(
		"4 0 obj\n<< /Type /Metadata /Subtype /XML /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(xmp), xmp))

	xrefOffset := buf.Len()
	buf.WriteString("xref\n0 5\n0000000000 65535 f \n")
	for _, off := range []int{off1, off2, off3, off4} {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	buf.WriteString("trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n")
	fmt.Fprintf(&buf, "%d\n", xrefOffset)
	buf.WriteString("%%EOF")

	return buf.Bytes()
}

// pdfInfo parses raw and returns its Info dictionary as plain strings, keyed by PDF field name.
// Absent from the result entirely, not empty-string, for a field the produced PDF never set.
func pdfInfo(t *testing.T, raw []byte) map[string]string {
	t.Helper()

	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		t.Fatalf("load stateless pdf configuration: %v", err)
	}
	conf.ValidationMode = model.ValidationRelaxed
	pdfDoc, err := api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(raw), conf, nil)
	if err != nil {
		t.Fatalf("parse produced pdf: %v", err)
	}
	if pdfDoc.Info == nil {
		return nil
	}

	d, err := pdfDoc.DereferenceDict(*pdfDoc.Info)
	if err != nil {
		t.Fatalf("dereference info dict: %v", err)
	}

	out := make(map[string]string, len(d))
	for k, v := range d {
		sl, ok := v.(types.StringLiteral)
		if !ok {
			continue
		}
		s, err := types.StringLiteralToString(sl)
		if err != nil {
			t.Fatalf("decode info entry %s: %v", k, err)
		}
		out[k] = s
	}
	return out
}

// pdfCatalogHasMetadata reports whether raw's document catalog still carries the /Metadata entry that
// points at an XMP stream. It reads with the same relaxed validation normalizeMetadata itself uses, so
// a fixture this helper accepts is one that function can also read.
func pdfCatalogHasMetadata(t *testing.T, raw []byte) bool {
	t.Helper()

	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		t.Fatalf("load stateless pdf configuration: %v", err)
	}
	conf.ValidationMode = model.ValidationRelaxed
	pdfDoc, err := api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(raw), conf, nil)
	if err != nil {
		t.Fatalf("parse pdf: %v", err)
	}
	root, err := pdfDoc.Catalog()
	if err != nil {
		t.Fatalf("read document catalog: %v", err)
	}
	_, found := root.Find("Metadata")
	return found
}

// minimalDocument returns the smallest Document GenerateHTML renders without error: no findings,
// no assets, only a title, which is enough to exercise Render's own plumbing without pulling in
// html_test.go's payload machinery.
func minimalDocument(title string) Document {
	return Document{
		Cover: Cover{EngagementTitle: title},
	}
}

func TestMinimalPDFFixtureParses(t *testing.T) {
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		t.Fatalf("load stateless pdf configuration: %v", err)
	}
	conf.ValidationMode = model.ValidationRelaxed
	if _, err := api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(minimalPDF()), conf, nil); err != nil {
		t.Fatalf("minimalPDF does not parse: %v", err)
	}
}

func TestNewClient(t *testing.T) {
	validDir := t.TempDir()
	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids := domain.NewIDGenerator()

	tests := []struct {
		name     string
		baseURL  string
		token    string
		workRoot string
		timeout  time.Duration
		ids      *domain.IDGenerator
		wantErr  bool
	}{
		{"valid", "http://localhost:8090", "tok", validDir, time.Second, ids, false},
		{"missing base url", "", "tok", validDir, time.Second, ids, true},
		{"missing token", "http://localhost:8090", "", validDir, time.Second, ids, true},
		{"work root does not exist", "http://localhost:8090", "tok", filepath.Join(validDir, "nope"), time.Second, ids, true},
		{"work root is a file", "http://localhost:8090", "tok", notADir, time.Second, ids, true},
		{"zero timeout", "http://localhost:8090", "tok", validDir, 0, ids, true},
		{"negative timeout", "http://localhost:8090", "tok", validDir, -time.Second, ids, true},
		{"nil id generator", "http://localhost:8090", "tok", validDir, time.Second, nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewClient(tt.baseURL, tt.token, tt.workRoot, tt.timeout, tt.ids)
			if (err != nil) != tt.wantErr {
				t.Fatalf("NewClient() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b []int
		want int
	}{
		{[]int{70, 0}, []int{70, 0}, 0},
		{[]int{70, 1}, []int{70, 0}, 1},
		{[]int{69, 9}, []int{70, 0}, -1},
		{[]int{70}, []int{70, 0}, -1}, // Python: (70,) < (70, 0)
		{[]int{70, 0, 1}, []int{70, 0}, 1},
		{[]int{}, []int{70, 0}, -1},
		{[]int{71}, []int{70, 0}, 1},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%v_vs_%v", tt.a, tt.b), func(t *testing.T) {
			if got := compareVersions(tt.a, tt.b); got != tt.want {
				t.Errorf("compareVersions(%v, %v) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestMeetsMinVersion(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{"70.0", true},
		{"70.1", true},
		{"71.0", true},
		{"72", true},
		{"70.0.1", true},
		{"70.0rc1", true},
		{"69.9", false},
		{"69.99.99", false},
		{"70", false}, // a bare major with no minor is still older than "70.0"
		{"not-a-version", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			if got := meetsMinVersion(tt.raw); got != tt.want {
				t.Errorf("meetsMinVersion(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestExtensionForMIME(t *testing.T) {
	tests := []struct {
		mime    string
		want    string
		wantErr bool
	}{
		{"image/png", ".png", false},
		{"image/jpeg", ".jpg", false},
		{"image/webp", "", true},
		{"application/pdf", "", true},
		{"", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.mime, func(t *testing.T) {
			got, err := extensionForMIME(tt.mime)
			if (err != nil) != tt.wantErr {
				t.Fatalf("extensionForMIME(%q) error = %v, wantErr %v", tt.mime, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("extensionForMIME(%q) = %q, want %q", tt.mime, got, tt.want)
			}
		})
	}
}

func TestStageAssets(t *testing.T) {
	t.Run("no assets", func(t *testing.T) {
		jobDir := t.TempDir()
		paths, err := stageAssets(jobDir, nil)
		if err != nil {
			t.Fatalf("stageAssets: %v", err)
		}
		if len(paths) != 0 {
			t.Fatalf("expected no evidence paths, got %v", paths)
		}
		if _, err := os.Stat(filepath.Join(jobDir, "assets")); err == nil {
			t.Fatal("expected no assets directory to be created for zero assets")
		}
	})

	t.Run("writes files with index-based names", func(t *testing.T) {
		jobDir := t.TempDir()
		assets := []Asset{
			{ID: "ev-1", MIME: "image/png", Data: []byte("png-bytes")},
			{ID: "ev-2", MIME: "image/jpeg", Data: []byte("jpeg-bytes")},
		}
		paths, err := stageAssets(jobDir, assets)
		if err != nil {
			t.Fatalf("stageAssets: %v", err)
		}
		if paths["ev-1"] != "assets/0000.png" {
			t.Errorf("ev-1 path = %q, want assets/0000.png", paths["ev-1"])
		}
		if paths["ev-2"] != "assets/0001.jpg" {
			t.Errorf("ev-2 path = %q, want assets/0001.jpg", paths["ev-2"])
		}
		got, err := os.ReadFile(filepath.Join(jobDir, "assets", "0000.png"))
		if err != nil {
			t.Fatalf("read staged asset: %v", err)
		}
		if string(got) != "png-bytes" {
			t.Errorf("staged asset content = %q, want %q", got, "png-bytes")
		}
	})

	t.Run("unsupported mime is refused", func(t *testing.T) {
		jobDir := t.TempDir()
		_, err := stageAssets(jobDir, []Asset{{ID: "ev-1", MIME: "image/webp", Data: []byte("x")}})
		if err == nil {
			t.Fatal("expected an error for an unsupported mime type")
		}
	})
}

func TestNormalizeMetadata(t *testing.T) {
	t.Run("with a title", func(t *testing.T) {
		out, err := normalizeMetadata(context.Background(), minimalPDF(), "Relatório de Pentest — Acme")
		if err != nil {
			t.Fatalf("normalizeMetadata: %v", err)
		}

		info := pdfInfo(t, out)
		if info["Title"] != "Relatório de Pentest — Acme" {
			t.Errorf("Title = %q, want the engagement title preserved, including non-ASCII", info["Title"])
		}
		if info["Creator"] != "PEART" {
			t.Errorf("Creator = %q, want %q", info["Creator"], "PEART")
		}
		for _, field := range []string{"Author", "Subject", "Keywords", "Trapped"} {
			if v, ok := info[field]; ok {
				t.Errorf("%s = %q, want it stripped entirely", field, v)
			}
		}
		if producer := strings.ToLower(info["Producer"]); strings.Contains(producer, "weasyprint") {
			t.Errorf("Producer = %q, must never name weasyprint", info["Producer"])
		}
	})

	t.Run("without a title", func(t *testing.T) {
		out, err := normalizeMetadata(context.Background(), minimalPDF(), "")
		if err != nil {
			t.Fatalf("normalizeMetadata: %v", err)
		}
		info := pdfInfo(t, out)
		if v, ok := info["Title"]; ok {
			t.Errorf("Title = %q, want it absent when no title was given", v)
		}
		if info["Creator"] != "PEART" {
			t.Errorf("Creator = %q, want %q", info["Creator"], "PEART")
		}
	})

	t.Run("rejects a non-pdf input", func(t *testing.T) {
		if _, err := normalizeMetadata(context.Background(), []byte("not a pdf"), "x"); err == nil {
			t.Fatal("expected an error for non-PDF input")
		}
	})
}

// TestNormalizeMetadataRemovesTheXMPStream covers the half of docs/security.md section 6.3 that the
// Info rewrite leaves uncovered. Metadata is set explicitly and never inherited, and XMP is a second
// copy of it that no Info rewrite reaches, so removing the stream is a separate behaviour needing a
// separate proof.
//
// The pre-condition assertion is the test and not ceremony: without it this passes against an
// implementation that removes nothing, because there was nothing to remove, and then it judges its own
// fixture instead of the code.
func TestNormalizeMetadataRemovesTheXMPStream(t *testing.T) {
	in := minimalPDFWithXMP()
	if !pdfCatalogHasMetadata(t, in) {
		t.Fatal("fixture carries no XMP stream, so this test cannot judge whether one is removed")
	}

	out, err := normalizeMetadata(context.Background(), in, "Relatório de Pentest")
	if err != nil {
		t.Fatalf("normalizeMetadata: %v", err)
	}

	if pdfCatalogHasMetadata(t, out) {
		t.Error("document catalog still carries /Metadata: the XMP stream survived normalization")
	}

	// The catalog check above and this one judge different levels, and only the pair covers the
	// behaviour. root.Delete removes the reference; what drops the now-unreachable stream object is
	// api.Write, and nothing here owns that. A writer that kept the orphan would leave the packet in
	// the file, outside the catalog, where the check above cannot see it and a reader scanning bytes
	// still can. Measured on pdfcpu v0.14.0 before this assertion was written, because an assertion
	// that cannot fail is worse than none: with the reference preserved the output grows from 735 to
	// 1157 bytes and carries every marker below, and with it deleted none of them survives.
	for _, marker := range []string{"x:xmpmeta", "xmp:CreatorTool", "WeasyPrint 70.0"} {
		if bytes.Contains(out, []byte(marker)) {
			t.Errorf("output bytes still carry %q: the XMP packet survived outside the catalog", marker)
		}
	}
}

// healthResponder returns an http.HandlerFunc that answers /healthz with weasyPrintVersion.
func healthResponder(weasyPrintVersion string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(healthResponse{Status: "ok", WeasyPrint: weasyPrintVersion}); err != nil {
			panic(err)
		}
	}
}

// newTestClient builds a Client against baseURL with a fresh, empty work root and a short timeout
// suited to httptest servers.
func newTestClient(t *testing.T, baseURL, workRoot string) *Client {
	t.Helper()
	c, err := NewClient(baseURL, "test-token", workRoot, 2*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func TestClient_CheckVersion(t *testing.T) {
	tests := []struct {
		name         string
		handler      http.HandlerFunc
		wantErr      bool
		wantVerified bool
	}{
		{
			name:         "exact minimum version",
			handler:      healthResponder("70.0"),
			wantErr:      false,
			wantVerified: true,
		},
		{
			name:         "newer version",
			handler:      healthResponder("70.2"),
			wantErr:      false,
			wantVerified: true,
		},
		{
			name:         "older version",
			handler:      healthResponder("69.9"),
			wantErr:      true,
			wantVerified: false,
		},
		{
			name: "non-200 status",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantErr:      true,
			wantVerified: false,
		},
		{
			name: "malformed body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("not json"))
			},
			wantErr:      true,
			wantVerified: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()

			c := newTestClient(t, srv.URL, t.TempDir())
			err := c.CheckVersion(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckVersion() error = %v, wantErr %v", err, tt.wantErr)
			}
			if c.verified.Load() != tt.wantVerified {
				t.Fatalf("verified = %v, want %v", c.verified.Load(), tt.wantVerified)
			}
		})
	}

	t.Run("unreachable sidecar", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		unreachableURL := srv.URL
		srv.Close()

		c := newTestClient(t, unreachableURL, t.TempDir())
		if err := c.CheckVersion(context.Background()); err == nil {
			t.Fatal("expected an error calling an unreachable sidecar")
		}
		if c.verified.Load() {
			t.Fatal("expected verified to remain false")
		}
	})

	t.Run("downgrade after a prior successful check locks the client again", func(t *testing.T) {
		version := "70.0"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			healthResponder(version)(w, r)
		}))
		defer srv.Close()

		c := newTestClient(t, srv.URL, t.TempDir())
		if err := c.CheckVersion(context.Background()); err != nil {
			t.Fatalf("first CheckVersion: %v", err)
		}
		if !c.verified.Load() {
			t.Fatal("expected verified after a passing check")
		}

		version = "60.0"
		if err := c.CheckVersion(context.Background()); err == nil {
			t.Fatal("expected an error after the sidecar reports a downgraded version")
		}
		if c.verified.Load() {
			t.Fatal("expected verified to flip back to false after a failing recheck")
		}
	})
}

func TestClient_Render_RequiresVersionCheck(t *testing.T) {
	workRoot := t.TempDir()
	c := newTestClient(t, "http://127.0.0.1:0", workRoot)

	if _, err := c.Render(context.Background(), minimalDocument("x"), nil); err == nil {
		t.Fatal("expected an error when CheckVersion was never called")
	}

	entries, err := os.ReadDir(workRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no job directory to be created, found %d entries", len(entries))
	}
}

// TestClient_Render_RecoversFromNeverVerified is Render's own required proof for the reported
// startup-order gap: "deu falha ao gerar o PDF, o serviço está no ar." cmdServe's own CheckVersion
// call at process start is best effort, not fatal (serve.go's own doc comment) -- a sidecar not yet
// reachable at that exact moment previously left every later Render permanently refusing for the
// rest of that process's life, since nothing ever called CheckVersion again. This Client never calls
// CheckVersion at all before Render, the same as a process whose one startup attempt happened to run
// before the sidecar was actually listening; Render must still succeed, by retrying it lazily.
func TestClient_Render_RecoversFromNeverVerified(t *testing.T) {
	workRoot := t.TempDir()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthResponder("70.0"))
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		var req renderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode render request: %v", err)
		}
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(minimalPDF())
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := newTestClient(t, srv.URL, workRoot)
	// No CheckVersion call here -- that is the whole point of this test.

	if _, err := c.Render(context.Background(), minimalDocument("x"), nil); err != nil {
		t.Fatalf("Render on a never-verified Client with a healthy sidecar = %v, want it to self-heal", err)
	}
}

func TestClient_Render_Success(t *testing.T) {
	workRoot := t.TempDir()
	var renderCalled bool

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthResponder("70.0"))
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Peart-Token"); got != "test-token" {
			t.Errorf("sidecar received token %q, want %q", got, "test-token")
		}

		var req renderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode render request: %v", err)
		}

		jobDir := filepath.Join(workRoot, req.JobID)
		html, err := os.ReadFile(filepath.Join(jobDir, "index.html"))
		if err != nil {
			t.Fatalf("sidecar could not read job html: %v", err)
		}
		if !strings.Contains(string(html), `src="assets/0000.png"`) {
			t.Errorf("job html does not reference the staged asset by its job-relative path: %s", html)
		}
		if _, err := os.Stat(filepath.Join(jobDir, "assets", "0000.png")); err != nil {
			t.Errorf("staged asset missing from job directory: %v", err)
		}

		renderCalled = true

		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(minimalPDF())
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := newTestClient(t, srv.URL, workRoot)
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("CheckVersion: %v", err)
	}

	doc := Document{
		Sections: []SectionKey{SectionCover, SectionFindingsDetail},
		Cover:    Cover{ClientName: "Acme Corp", EngagementCode: "2026-001", EngagementTitle: "Pentest de Aplicação Web"},
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{{DisplayID: "2026-001-01", Title: "SQLi", Class: "vulnerability", Severity: "high"}},
			Details: []FindingDetail{{
				MatrixRow:            MatrixRow{DisplayID: "2026-001-01", Title: "SQLi", Class: "vulnerability", Severity: "high"},
				ExecutiveSummary:     "Prova em anexo: ![prova](evidence:img1)",
				TechnicalDescription: "Detalhes técnicos.",
				Recommendation:       "Corrigir a validação de entrada.",
			}},
		}},
	}
	assets := []Asset{{ID: "img1", MIME: "image/png", Data: []byte("fake-png-bytes")}}

	pdf, err := c.Render(context.Background(), doc, assets)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !renderCalled {
		t.Fatal("sidecar /render was never called")
	}

	entries, err := os.ReadDir(workRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected the job directory to be destroyed after a successful render, found %d entries", len(entries))
	}

	info := pdfInfo(t, pdf)
	if info["Title"] != doc.Cover.EngagementTitle {
		t.Errorf("Title = %q, want %q", info["Title"], doc.Cover.EngagementTitle)
	}
	if info["Creator"] != "PEART" {
		t.Errorf("Creator = %q, want %q", info["Creator"], "PEART")
	}
	if strings.Contains(strings.ToLower(info["Producer"]), "weasyprint") {
		t.Errorf("Producer = %q, must never name weasyprint", info["Producer"])
	}
}

func TestClient_Render_SidecarErrorDestroysJobDir(t *testing.T) {
	workRoot := t.TempDir()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthResponder("70.0"))
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := newTestClient(t, srv.URL, workRoot)
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("CheckVersion: %v", err)
	}

	if _, err := c.Render(context.Background(), minimalDocument("x"), nil); err == nil {
		t.Fatal("expected an error when the sidecar fails")
	}

	entries, err := os.ReadDir(workRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected the job directory to be destroyed after a failed render, found %d entries", len(entries))
	}
}

func TestClient_Render_TimeoutDestroysJobDir(t *testing.T) {
	workRoot := t.TempDir()
	// release is closed once the test has what it needs from the timed-out client call, so that
	// the handler this test deliberately stalls can finally return and httptest.Server.Close --
	// which blocks until every outstanding handler returns -- does not deadlock waiting for it.
	release := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthResponder("70.0"))
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewClient(srv.URL, "test-token", workRoot, 50*time.Millisecond, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("CheckVersion: %v", err)
	}

	_, err = c.Render(context.Background(), minimalDocument("x"), nil)
	close(release)
	if err == nil {
		t.Fatal("expected a timeout error from a sidecar that never responds within the client timeout")
	}

	entries, readErr := os.ReadDir(workRoot)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("expected the job directory to be destroyed after a client-side timeout, found %d entries", len(entries))
	}
}

// TestCheckDirShare covers the comparison on its own, over constructed stat results rather than real
// directories: proving the rejection for real would need a second group this process belongs to, which
// no test host owes us.
func TestCheckDirShare(t *testing.T) {
	tests := []struct {
		name      string
		root, job dirShare
		wantErr   bool
		// wantIn is what the message has to name beyond the paths, for the cases where the mode is the
		// thing that went wrong: a message that does not print the mode it refused is a message that
		// sends the reader looking in the wrong place.
		wantIn []string
	}{
		{
			name: "the same group, and the group can read and traverse",
			root: dirShare{gid: 4242, perm: 0o750},
			job:  dirShare{gid: 4242, perm: 0o750},
		},
		{
			name:    "a different group means the work root never handed peart-work down",
			root:    dirShare{gid: 4242, perm: 0o750},
			job:     dirShare{gid: 1000, perm: 0o750},
			wantErr: true,
		},
		{
			// The right group and no access to it: what a UMask= tighter than 0027 on the unit would
			// produce. The gid check alone passes this, and the failure then lands as a permission
			// error inside the sidecar instead of being named here.
			name:    "the right group cannot read the directory",
			root:    dirShare{gid: 4242, perm: 0o750},
			job:     dirShare{gid: 4242, perm: 0o700},
			wantErr: true,
			wantIn:  []string{"0700", "0050", "umask"},
		},
		{
			name:    "the group can read but not traverse",
			root:    dirShare{gid: 4242, perm: 0o750},
			job:     dirShare{gid: 4242, perm: 0o740},
			wantErr: true,
			wantIn:  []string{"0740", "umask"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkDirShare("/var/lib/peart/work", "/var/lib/peart/work/01JOB", tt.root, tt.job)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want an error naming the group mismatch, got nil")
				}
				if !strings.Contains(err.Error(), "/var/lib/peart/work/01JOB") {
					t.Errorf("the error does not name the job directory: %v", err)
				}
				for _, want := range tt.wantIn {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the error does not name %q: %v", want, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("want the correct arrangement accepted, got %v", err)
			}
		})
	}
}

// TestNormalizeMetadataWithoutAWritableHome reproduces the hardened bare-metal install without
// needing systemd: a system user with no home directory and ProtectHome=yes. pdfcpu's own
// NewDefaultConfiguration asks os.UserConfigDir and creates a directory under it, which is $HOME
// (or $XDG_CONFIG_HOME on Linux), and the MkdirAll there answers EPERM -- at which point the library
// panics through fault.Fail and takes the whole process with it.
//
// Both variables are set because the two platforms this builds for read different ones: darwin
// derives the config dir from HOME, linux prefers XDG_CONFIG_HOME when it is set.
func TestNormalizeMetadataWithoutAWritableHome(t *testing.T) {
	// The parent is made unwritable, not merely absent: a path that does not exist yet but sits under
	// a writable directory is one MkdirAll away from existing, and the first version of this test
	// passed with the fix removed for exactly that reason. What the hardened install has is a home
	// the process cannot create, which is what this builds.
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatalf("creating the unwritable parent: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	nowhere := filepath.Join(locked, "peart")
	t.Setenv("HOME", nowhere)
	t.Setenv("XDG_CONFIG_HOME", nowhere)

	out, err := normalizeMetadata(context.Background(), minimalPDF(), "Relatório")
	if err != nil {
		t.Fatalf("normalizeMetadata under an unusable HOME: %v", err)
	}
	if info := pdfInfo(t, out); info["Creator"] != "PEART" {
		t.Errorf("Creator = %q, want %q", info["Creator"], "PEART")
	}
}

// TestCheckJobFileSharedRefusesAFileTheGroupCannotRead is the files' half of the same contract. The
// mode comes from the umask and nothing chmods it, so a unit that tightened UMask= would stage files
// the renderer cannot open while the group and the directory both look right -- and the failure would
// surface as a permission error inside the sidecar rather than here, where it was caused.
func TestCheckJobFileSharedRefusesAFileTheGroupCannotRead(t *testing.T) {
	dir := t.TempDir()

	readable := filepath.Join(dir, "readable")
	if err := os.WriteFile(readable, []byte("x"), 0o640); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := checkJobFileShared(readable); err != nil {
		t.Errorf("a 0640 file was refused: %v", err)
	}

	private := filepath.Join(dir, "private")
	if err := os.WriteFile(private, []byte("x"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	err := checkJobFileShared(private)
	if err == nil {
		t.Fatal("a 0600 staged file was accepted; the renderer cannot open it")
	}
	for _, want := range []string{private, "0600", "0040", "umask"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
}
