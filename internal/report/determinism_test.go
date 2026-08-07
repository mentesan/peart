package report

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// determinismTestDocument exercises every place this package could plausibly introduce
// nondeterminism between two generations over the same resolved content: more than one asset group,
// a category-level coverage summary with several statuses in one category
// (CoverageCategorySummary.StatusCounts is a map[string]int -- see formatStatusCounts, task 7.8's
// own real finding), finding mappings, and every optional field populated so no writer's "skip if
// empty" branch goes untested here.
func determinismTestDocument() Document {
	adjusted := "high"
	dueDate := "2026-09-01"
	cvssVector := "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"
	cvssScore := 9.8

	findingA := FindingDetail{
		MatrixRow: MatrixRow{
			DisplayID: "2026-001-01", Title: "SQL Injection", Class: "vulnerability", Severity: "critical",
			SeverityAdjusted: &adjusted, VerificationStatus: "open",
		},
		AssetID:              "asset-1",
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
		SeverityAdjustReason: "Confirmed remote exploitation without authentication.",
		CVSSVector:           &cvssVector,
		CVSSScore:            &cvssScore,
		DefenseNote:          "WAF rule blocks the known payload but not every variant.",
		DeepeningImpact:      "Full database compromise, including client PII.",
		ChainNote:            "Chained with PEART-0002 for full account takeover.",
		RemediationDueOn:     &dueDate,
		Mappings: []domain.FindingMapping{
			{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
			{Taxonomy: "owasp", Code: "A03:2021", Label: "Injection"},
		},
		Disposition:       "accepted",
		DispositionReason: "Fix scheduled for next sprint.",
	}
	findingB := FindingDetail{
		MatrixRow: MatrixRow{
			DisplayID: "2026-001-02", Title: "Reflected XSS", Class: "vulnerability", Severity: "medium",
			VerificationStatus: "not_tested",
		},
		AssetID:              "asset-2",
		ExecutiveSummary:     "Reflected XSS in the search endpoint.",
		TechnicalDescription: "The query parameter is reflected without encoding.",
		Recommendation:       "Encode output for the HTML context.",
	}

	return Document{
		ProfileName: "Técnico completo", Locale: "en", WatermarkText: "CONFIDENTIAL",
		ConfidentialityLabel: "Client Eyes Only",
		Sections: []SectionKey{
			SectionCover, SectionEngagementInfo, SectionScopeMethodology,
			SectionFindingsMatrix, SectionFindingsDetail, SectionCoverageAnnex, SectionConclusion,
		},
		Cover: Cover{
			ClientName: "Acme Corp", EngagementCode: "2026-001", EngagementTitle: "Web app pentest",
			Authorizers: []Authorizer{{Name: "Jane Doe", Role: "CISO"}, {Name: "John Roe", Role: "CTO"}},
			Timezone:    "UTC",
			SourceIPs:   []string{"203.0.113.10", "203.0.113.11"},
			Assets: []AssetRef{
				{ID: "asset-1", Name: "app.example.com", Kind: "web_app"},
				{ID: "asset-2", Name: "api.example.com", Kind: "api"},
			},
		},
		ScopeText:       "In scope: app.example.com, api.example.com.",
		MethodologyText: "OWASP Testing Guide.",
		Conclusion:      "Overall posture needs improvement.",
		GroupByAsset:    true,
		AssetGroups: []AssetGroup{
			{
				Asset:   AssetRef{ID: "asset-1", Name: "app.example.com"},
				Matrix:  []MatrixRow{findingA.MatrixRow},
				Details: []FindingDetail{findingA},
			},
			{
				Asset:   AssetRef{ID: "asset-2", Name: "api.example.com"},
				Matrix:  []MatrixRow{findingB.MatrixRow},
				Details: []FindingDetail{findingB},
			},
		},
		CoverageDetail: domain.CoverageDetailCategory,
		CoverageCategorySummaries: []CoverageCategorySummary{
			{
				CategoryID: "auth",
				StatusCounts: map[string]int{
					string(domain.CoverageNotApplicable):     1,
					string(domain.CoverageTestedNoFinding):   3,
					string(domain.CoverageTestedWithFinding): 2,
					string(domain.CoverageNotTested):         1,
				},
			},
			{
				CategoryID: "input-validation",
				StatusCounts: map[string]int{
					string(domain.CoverageTestedWithFinding): 1,
					string(domain.CoverageNotTested):         4,
				},
			},
		},
	}
}

func TestGenerateHTMLIsDeterministic(t *testing.T) {
	doc := determinismTestDocument()
	first, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (first): %v", err)
	}
	second, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (second): %v", err)
	}
	if first != second {
		t.Fatalf("GenerateHTML is not deterministic")
	}
}

func TestGenerateXLSXIsDeterministic(t *testing.T) {
	doc := determinismTestDocument()
	first, err := GenerateXLSX(doc)
	if err != nil {
		t.Fatalf("GenerateXLSX (first): %v", err)
	}
	second, err := GenerateXLSX(doc)
	if err != nil {
		t.Fatalf("GenerateXLSX (second): %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("GenerateXLSX is not deterministic: %d bytes vs %d bytes", len(first), len(second))
	}
}

func TestGenerateMarkdownIsDeterministic(t *testing.T) {
	doc := determinismTestDocument()
	first, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown (first): %v", err)
	}
	second, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown (second): %v", err)
	}
	if first != second {
		t.Fatalf("GenerateMarkdown is not deterministic:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestGenerateKitIsDeterministic(t *testing.T) {
	doc := determinismTestDocument()
	first, err := GenerateKit(doc)
	if err != nil {
		t.Fatalf("GenerateKit (first): %v", err)
	}
	second, err := GenerateKit(doc)
	if err != nil {
		t.Fatalf("GenerateKit (second): %v", err)
	}
	if first != second {
		t.Fatalf("GenerateKit is not deterministic:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

// TestFullPipelineIsDeterministicWithCategoryCoverage is docs/prd.md section 12's own acceptance
// criterion, exercised through the real pipeline rather than a hand-built Document: the same Input,
// including category-level coverage with more than one status in the same category (the concrete
// shape task 7.8 found buggy), resolved twice independently, must produce identical documents and
// identical writer output both ways -- not just when the very same Document value is reused, which
// would miss any nondeterminism Resolve itself introduced.
func TestFullPipelineIsDeterministicWithCategoryCoverage(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	assetA := mustCreateAsset(t, st, e.ID, "app.example.com")
	assetB := mustCreateAsset(t, st, e.ID, "api.example.com")
	findingA := mustCreateResolvedFinding(t, st, e.ID, assetA.ID, nil)
	findingB := mustCreateResolvedFinding(t, st, e.ID, assetB.ID, func(in *store.FindingInput) {
		in.Title = "IDOR in order API"
	})

	in := Input{
		Profile: store.ReportProfile{
			Name: "x", ChainMode: domain.ChainModeSummary, CoverageDetail: domain.CoverageDetailCategory,
		},
		Sections: []store.ReportProfileSection{{SectionKey: "coverage_annex", Enabled: true, Position: 0}},
		Client:   client, Engagement: e, Assets: []store.Asset{assetA, assetB},
		Findings: []ResolvedFinding{findingA, findingB},
		Coverage: []store.Coverage{
			{CategoryID: "auth", TestCaseCode: "AUTH-01", Status: domain.CoverageTestedNoFinding},
			{CategoryID: "auth", TestCaseCode: "AUTH-02", Status: domain.CoverageTestedWithFinding},
			{CategoryID: "auth", TestCaseCode: "AUTH-03", Status: domain.CoverageNotTested},
			{CategoryID: "auth", TestCaseCode: "AUTH-04", Status: domain.CoverageNotApplicable},
		},
	}

	doc1 := Resolve(in)
	doc2 := Resolve(in)
	if !reflect.DeepEqual(doc1, doc2) {
		t.Fatalf("Resolve is not deterministic with category-level coverage:\nfirst:  %+v\nsecond: %+v", doc1, doc2)
	}

	htmlFirst, err := GenerateHTML(doc1, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (doc1): %v", err)
	}
	htmlSecond, err := GenerateHTML(doc2, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (doc2): %v", err)
	}
	if htmlFirst != htmlSecond {
		t.Error("GenerateHTML disagrees across two independently-resolved documents")
	}

	xlsxFirst, err := GenerateXLSX(doc1)
	if err != nil {
		t.Fatalf("GenerateXLSX (doc1): %v", err)
	}
	xlsxSecond, err := GenerateXLSX(doc2)
	if err != nil {
		t.Fatalf("GenerateXLSX (doc2): %v", err)
	}
	if !bytes.Equal(xlsxFirst, xlsxSecond) {
		t.Error("GenerateXLSX disagrees across two independently-resolved documents")
	}

	mdFirst, err := GenerateMarkdown(doc1)
	if err != nil {
		t.Fatalf("GenerateMarkdown (doc1): %v", err)
	}
	mdSecond, err := GenerateMarkdown(doc2)
	if err != nil {
		t.Fatalf("GenerateMarkdown (doc2): %v", err)
	}
	if mdFirst != mdSecond {
		t.Error("GenerateMarkdown disagrees across two independently-resolved documents")
	}

	kitFirst, err := GenerateKit(doc1)
	if err != nil {
		t.Fatalf("GenerateKit (doc1): %v", err)
	}
	kitSecond, err := GenerateKit(doc2)
	if err != nil {
		t.Fatalf("GenerateKit (doc2): %v", err)
	}
	if kitFirst != kitSecond {
		t.Error("GenerateKit disagrees across two independently-resolved documents")
	}
}

// TestPDFRenderInputIsDeterministic covers the one format the other tests in this file cannot:
// GenerateHTML's own determinism is already proven above, but Client.Render (task 7.3) is what
// actually assembles the job directory and stages assets, and that assembly is worth proving
// deterministic too. The finished PDF's own bytes are deliberately not compared here -- pdfcpu's
// normalizeMetadata (render.go) stamps CreationDate and ModDate with the real wall-clock time on
// every call, with no override hook, a limitation already accepted in task 7.3 and not something a
// determinism test should paper over by neutralising the comparison. What is fully within this
// package's control, and what this test actually proves, is that two renders of the same Document
// send byte-identical HTML to the sidecar.
func TestPDFRenderInputIsDeterministic(t *testing.T) {
	doc := determinismTestDocument()
	assets := []Asset{{ID: "img1", MIME: "image/png", Data: []byte("fake-png-bytes")}}
	doc.AssetGroups[0].Details[0].ExecutiveSummary += " See evidence: ![proof](evidence:img1)"

	var captured []string
	workRoot := t.TempDir()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthResponder("68.0"))
	mux.HandleFunc("/render", func(w http.ResponseWriter, r *http.Request) {
		var req renderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode render request: %v", err)
		}
		html, err := os.ReadFile(filepath.Join(workRoot, req.JobID, "index.html"))
		if err != nil {
			t.Fatalf("read staged job html: %v", err)
		}
		captured = append(captured, string(html))

		if err := os.WriteFile(filepath.Join(workRoot, req.JobID, "out.pdf"), minimalPDF(), 0o600); err != nil {
			t.Fatalf("write fake rendered pdf: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"job_id": req.JobID, "size_bytes": len(minimalPDF())})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewClient(srv.URL, "test-token", workRoot, 2*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := c.CheckVersion(context.Background()); err != nil {
		t.Fatalf("CheckVersion: %v", err)
	}

	if _, err := c.Render(context.Background(), doc, assets); err != nil {
		t.Fatalf("Render (first): %v", err)
	}
	if _, err := c.Render(context.Background(), doc, assets); err != nil {
		t.Fatalf("Render (second): %v", err)
	}

	if len(captured) != 2 {
		t.Fatalf("captured %d job HTML payloads, want 2", len(captured))
	}
	if captured[0] != captured[1] {
		t.Error("the HTML staged for the sidecar differs between two renders of the same Document")
	}
}
