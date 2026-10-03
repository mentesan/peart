// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"encoding/hex"
	"os"
	"regexp"
	"strings"
	"testing"

	gohtml "golang.org/x/net/html"
	"gopkg.in/yaml.v3"
)

// corpusPath mirrors internal/content/corpus_test.go's own constant: one file governs what
// "hostile content" means across every package that renders it, this one included.
const corpusPath = "../../testdata/payloads/payloads.yaml"

type payload struct {
	ID          string   `yaml:"id"`
	Input       string   `yaml:"input"`
	InputHex    string   `yaml:"input_hex"`
	Disposition string   `yaml:"disposition"`
	Contexts    []string `yaml:"contexts"`
}

func (p payload) value(t *testing.T) string {
	t.Helper()
	if p.InputHex != "" {
		raw, err := hex.DecodeString(p.InputHex)
		if err != nil {
			t.Fatalf("payload %s: decode input_hex: %v", p.ID, err)
		}
		return string(raw)
	}
	return p.Input
}

func (p payload) hasContext(name string) bool {
	for _, c := range p.Contexts {
		if c == name {
			return true
		}
	}
	return false
}

func loadCorpus(t *testing.T) []payload {
	t.Helper()
	raw, err := os.ReadFile(corpusPath)
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	var doc struct {
		Payloads []payload `yaml:"payloads"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse corpus: %v", err)
	}
	if len(doc.Payloads) == 0 {
		t.Fatal("corpus is empty, which would make every test below vacuously pass")
	}
	return doc.Payloads
}

// documentWithPayload plants s in every field GenerateHTML places on the page: the plain,
// html/template-escaped ones (client name, asset name, finding title) and the ones content.Renderer
// runs as restricted Markdown (executive summary, technical description, recommendation, chain
// note, disposition reason, scope, methodology, a coverage row's reason). One Document exercises
// every code path GenerateHTML has, per payload, in a single call.
func documentWithPayload(s string) Document {
	return Document{
		Sections: []SectionKey{
			SectionCover, SectionEngagementInfo, SectionScopeMethodology,
			SectionFindingsMatrix, SectionFindingsDetail, SectionCoverageAnnex, SectionConclusion,
		},
		Cover: Cover{
			ClientName: s,
			Assets:     []AssetRef{{ID: "asset-1", Name: s, Kind: "web_app"}},
		},
		ScopeText:       s,
		MethodologyText: s,
		GroupByAsset:    false,
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{{DisplayID: "2026-001-01", Title: s, Class: "vulnerability", Severity: "high"}},
			Details: []FindingDetail{{
				MatrixRow:            MatrixRow{DisplayID: "2026-001-01", Title: s, Class: "vulnerability", Severity: "high"},
				ExecutiveSummary:     s,
				TechnicalDescription: s,
				Recommendation:       s,
				ChainNote:            s,
				Disposition:          "risk_accepted",
				DispositionReason:    s,
			}},
		}},
		CoverageRows: []CoverageRow{{CategoryID: "auth", TestCaseCode: "AUTH-01", Status: "tested_no_finding", Reason: s}},
	}
}

// forbiddenSchemes are checked against every attribute of every element in GenerateHTML's output.
// file is never legitimate anywhere; the network schemes are never legitimate either, because
// GenerateHTML unwraps every <a href> into visible text (see unwrapLink) and only ever writes a
// local, allowlisted path into an <img src> (see resolveImg) -- there is no attribute left in the
// output where a network reference could still be correct.
var forbiddenSchemes = map[string]bool{
	"file": true, "http": true, "https": true, "ftp": true, "ftps": true, "ws": true, "wss": true,
}

var schemeChars = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// attributeScheme returns the lowercase scheme of a raw attribute value, or the empty string when
// the value is not a URL with a scheme (a relative path, plain text, or a bare local filename).
func attributeScheme(raw string) string {
	trimmed := strings.TrimSpace(raw)
	i := strings.IndexByte(trimmed, ':')
	if i <= 0 {
		return ""
	}
	candidate := strings.ToLower(strings.TrimSpace(trimmed[:i]))
	if !schemeChars.MatchString(candidate) {
		return ""
	}
	return candidate
}

// scanForForbiddenReferences parses out, the way a browser or WeasyPrint's own HTML parser would,
// and reports every attribute anywhere in the tree whose value resolves to a forbidden scheme. It
// does not special case which attribute or which element carries it -- src, href, poster, a
// hand rolled data-* attribute -- because docs/security.md section 6.2 draws no such distinction
// either: "the emitted HTML cannot contain any external reference at all."
func scanForForbiddenReferences(t *testing.T, out string) []string {
	t.Helper()
	doc, err := gohtml.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatalf("parse generated html: %v", err)
	}

	var problems []string
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode {
			for _, attr := range n.Attr {
				scheme := attributeScheme(attr.Val)
				if scheme != "" && forbiddenSchemes[scheme] {
					problems = append(problems, "<"+n.Data+" "+attr.Key+"> carries scheme "+scheme+": "+attr.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return problems
}

// TestGenerateHTMLNeverEmitsNetworkOrFileReference is the test task 7.2 exists to add. Layer one of
// docs/security.md section 6.2's PDF rendering defence is only as good as this: if the intermediate
// HTML never carries a network or file: scheme in any attribute, the renderer's own url_fetcher has
// no attacker-controlled URL to be tricked into requesting, no matter how it is configured.
func TestGenerateHTMLNeverEmitsNetworkOrFileReference(t *testing.T) {
	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" || !p.hasContext("pdf_html") {
			continue
		}

		t.Run(p.ID, func(t *testing.T) {
			doc := documentWithPayload(p.value(t))
			out, err := GenerateHTML(doc, EvidencePaths{"legit-evidence-id": "evidence/legit-evidence-id.png"})
			if err != nil {
				t.Fatalf("GenerateHTML: %v", err)
			}

			for _, problem := range scanForForbiddenReferences(t, out) {
				t.Errorf("output carries an external reference: %s", problem)
			}
		})
	}
}

// TestGenerateHTMLResolvesAllowlistedEvidenceImage is the counterweight to the negative test above:
// an evidence reference this render job did stage still has to survive as a real, local image.
func TestGenerateHTMLResolvesAllowlistedEvidenceImage(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow:        MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		ExecutiveSummary: "See the capture below.\n\n![capture](evidence:01HQ8Z1J0000000000000000)",
	})

	out, err := GenerateHTML(doc, EvidencePaths{"01HQ8Z1J0000000000000000": "evidence/01HQ8Z1J0000000000000000.png"})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, `src="evidence/01HQ8Z1J0000000000000000.png"`) {
		t.Errorf("allowlisted evidence image did not survive as a local path: %s", out)
	}
}

// TestGenerateHTMLSeverityAccentsUseAdjustedWhenPresent is the required proof for the matrix row's
// own sev-<severity> class (report.css's tr.sev-* left-border accent) and the finding heading's own
// sev-<severity> class (theme.css's h4.sev-* colour): both must use SeverityAdjusted when a finding
// has one, never the original Severity underneath it -- the adjusted value is the one that actually
// matters to a reader, the same precedence severity-badge.js's own severity_adjusted ?? severity
// already uses in the interface.
// TestGenerateHTMLRendersNISTControlsLine is task COMPLIANCE-NIST-SLICE's own required proof at the
// actual HTML output layer, one step past TestResolveRendersNISTControlsWithProvenance (model_test.go):
// FindingDetail.ComplianceBlocks actually reach the page, inside the discreet .nist-controls markup,
// right under the title -- and are absent entirely, not rendered empty, for a finding with nothing
// derived. Task SELECTION-2 generalized the field from a single NISTControlsText/NISTProvenance pair
// to a slice, but the markup for a lone NIST block stays byte-identical -- the whole point of that
// task's own "prova de inércia."
func TestGenerateHTMLRendersNISTControlsLine(t *testing.T) {
	row := MatrixRow{DisplayID: "2026-001-01", Title: "Weak transport", Class: "vulnerability", Severity: "medium"}
	withNIST := Document{
		Sections:     []SectionKey{SectionFindingsMatrix, SectionFindingsDetail},
		GroupByAsset: false,
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{row},
			Details: []FindingDetail{{
				MatrixRow: row,
				ComplianceBlocks: []RenderedComplianceBlock{{
					Framework:    "NIST-800-53",
					ControlsText: "Related NIST 800-53 controls: SC-8.",
					Provenance:   "NIST 800-53 rev5, PEART crosswalk v1.0",
				}},
			}},
		}},
	}
	out, err := GenerateHTML(withNIST, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, `<p class="nist-controls">Related NIST 800-53 controls: SC-8.`) {
		t.Errorf("output missing the .nist-controls line: %s", out)
	}
	// The provenance left the finding block and states itself once for the document, in its own
	// section before the findings (task FINDING-BLOCK-READS-AS-ONE).
	if !strings.Contains(out, `<section id="compliance-provenance">`) {
		t.Errorf("output missing the provenance section: %s", out)
	}
	if !strings.Contains(out, `<p class="nist-provenance">NIST 800-53 rev5, PEART crosswalk v1.0</p>`) {
		t.Errorf("output missing the provenance line: %s", out)
	}
	if strings.Contains(out, `<span class="nist-provenance">`) {
		t.Errorf("the provenance is still inside the finding block: %s", out)
	}

	without := Document{
		Sections:     []SectionKey{SectionFindingsMatrix, SectionFindingsDetail},
		GroupByAsset: false,
		AssetGroups:  []AssetGroup{{Matrix: []MatrixRow{row}, Details: []FindingDetail{{MatrixRow: row}}}},
	}
	out, err = GenerateHTML(without, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	// <p class="nist-controls">, not the bare substring "nist-controls": theme.css's own embedded
	// <style> block always defines that class, whether or not any finding actually uses it.
	if strings.Contains(out, `<p class="nist-controls">`) {
		t.Errorf("output has a .nist-controls line for a finding with nothing derived: %s", out)
	}
}

func TestGenerateHTMLSeverityAccentsUseAdjustedWhenPresent(t *testing.T) {
	adjusted := "critical"
	cases := []struct {
		name             string
		severityAdjusted *string
		wantClass        string
	}{
		{"no adjustment, uses Severity", nil, "sev-high"},
		{"adjusted, uses SeverityAdjusted, not Severity", &adjusted, "sev-critical"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			row := MatrixRow{
				DisplayID: "2026-001-01", Title: "x", Class: "vulnerability",
				Severity: "high", SeverityAdjusted: c.severityAdjusted,
			}
			doc := Document{
				Sections:     []SectionKey{SectionFindingsMatrix, SectionFindingsDetail},
				GroupByAsset: false,
				AssetGroups: []AssetGroup{{
					Matrix:  []MatrixRow{row},
					Details: []FindingDetail{{MatrixRow: row}},
				}},
			}
			out, err := GenerateHTML(doc, nil)
			if err != nil {
				t.Fatalf("GenerateHTML: %v", err)
			}
			if !strings.Contains(out, `<tr class="`+c.wantClass+`">`) {
				t.Errorf("matrix row class = missing %q in: %s", c.wantClass, out)
			}
			if !strings.Contains(out, `<h4 class="`+c.wantClass+`">`) {
				t.Errorf("finding heading class = missing %q in: %s", c.wantClass, out)
			}
		})
	}
}

// TestGenerateHTMLCVSSShowsOnlyTheScore is the required proof that the finding detail block shows
// CVSS as a bare, severity-coloured score (reported directly: "só o número"), never the full vector
// string, and that it is gated on CVSSScore being present, not CVSSVector.
func TestGenerateHTMLCVSSShowsOnlyTheScore(t *testing.T) {
	vector := "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"
	score := 9.2
	cases := []struct {
		name      string
		vector    *string
		score     *float64
		wantScore bool
	}{
		{"vector and score", &vector, &score, true},
		{"score only", nil, &score, true},
		{"vector only, no score: nothing shown", &vector, nil, false},
		{"neither: nothing shown", nil, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := documentWithFinding(FindingDetail{
				MatrixRow:  MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
				CVSSVector: c.vector, CVSSScore: c.score,
			})
			out, err := GenerateHTML(doc, nil)
			if err != nil {
				t.Fatalf("GenerateHTML: %v", err)
			}
			if strings.Contains(out, vector) {
				t.Errorf("full CVSS vector leaked into the output, want only the score: %s", out)
			}
			gotScore := strings.Contains(out, `class="badge badge-high">9.2<`)
			if gotScore != c.wantScore {
				t.Errorf("CVSS score badge present = %v, want %v: %s", gotScore, c.wantScore, out)
			}
		})
	}
}

// TestGenerateHTMLEmbedsFindingImagesAutomatically is FindingDetail.Images's own required proof:
// reported directly, evidence attached to a finding never appeared in a generated report by itself
// -- only a manually typed evidence:<id> reference inside a content field did. A finding's own
// Images list now renders automatically, no reference typed anywhere in its text fields. Also
// proves the "no reference typed" half explicitly: ExecutiveSummary here carries no evidence: text
// at all, only Images does the work.
func TestGenerateHTMLEmbedsFindingImagesAutomatically(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow:        MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		ExecutiveSummary: "No evidence reference typed here at all.",
		Images: []FindingImage{
			{ID: "evid-1", Caption: "Login form before the payload"},
			{ID: "evid-2"},
		},
	})
	out, err := GenerateHTML(doc, EvidencePaths{"evid-1": "assets/evid-1.png", "evid-2": "assets/evid-2.png"})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, `<img src="assets/evid-1.png">`) {
		t.Errorf("first image not embedded: %s", out)
	}
	if !strings.Contains(out, "<figcaption>Login form before the payload</figcaption>") {
		t.Errorf("caption not embedded: %s", out)
	}
	if !strings.Contains(out, `<img src="assets/evid-2.png">`) {
		t.Errorf("second (caption-less) image not embedded: %s", out)
	}
}

// TestGenerateHTMLDropsFindingImageNotInEvidence mirrors resolveImg's own drop rule for a manually
// typed reference, applied to the automatic gallery: an image id with no rendition ever staged
// (loader.go's own "silently absent from the report rather than blocking generation on it") must
// not survive as a dangling reference either.
func TestGenerateHTMLDropsFindingImageNotInEvidence(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow: MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		Images:    []FindingImage{{ID: "missing", Caption: "never staged"}},
	})
	out, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, "<img") || strings.Contains(out, "never staged") {
		t.Errorf("image with no staged rendition survived: %s", out)
	}
}

// TestGenerateHTMLShowsNoFindingsMessageForEmptyMatrix is the required proof that an asset with zero
// findings gets Labels.NoFindings instead of a table with only its own header row and no data rows
// -- reported directly.
func TestGenerateHTMLShowsNoFindingsMessageForEmptyMatrix(t *testing.T) {
	doc := Document{
		Sections:     []SectionKey{SectionFindingsMatrix},
		GroupByAsset: true,
		AssetGroups: []AssetGroup{{
			Asset:  AssetRef{ID: "a1", Name: "app.example.com"},
			Matrix: nil,
		}},
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, "<table") {
		t.Errorf("empty matrix still produced a <table>: %s", out)
	}
	if !strings.Contains(out, "No relevant findings.") {
		t.Errorf("no-findings message missing: %s", out)
	}
}

// TestGenerateHTMLDropsImageNotInEvidence proves an evidence reference this render job never
// staged does not fall back to leaving the evidence: URL in the output -- see resolveImg's own doc
// comment for why that would be worse than dropping the image.
func TestGenerateHTMLDropsImageNotInEvidence(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow:        MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		ExecutiveSummary: "![missing](evidence:00000000000000000000000000)",
	})

	out, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, "<img") {
		t.Errorf("image with an id not in the allowlist survived: %s", out)
	}
	if strings.Contains(out, "evidence:") {
		t.Errorf("dangling evidence: scheme survived into the output: %s", out)
	}
}

// TestGenerateHTMLUnwrapsLegitimateLinks proves the extra guarantee GenerateHTML adds on top of
// content.Renderer: even a link content.Renderer's own allowlist accepts (http, https, mailto)
// never becomes a live href in the PDF-intermediate HTML, per docs/security.md section 6.2.
func TestGenerateHTMLUnwrapsLegitimateLinks(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow:        MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		ExecutiveSummary: "See [OWASP](https://owasp.org/) for background.",
	})

	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, "<a ") || strings.Contains(out, "href=") {
		t.Errorf("a legitimate link still produced a live anchor: %s", out)
	}
	if !strings.Contains(out, "OWASP (https://owasp.org/)") {
		t.Errorf("link label and destination did not survive as visible text: %s", out)
	}
}

// TestGenerateHTMLEscapesPlainFields proves that fields never routed through content.Renderer --
// titles, names -- still cannot introduce markup: html/template's own contextual escaping is what
// is relied on for them, and this is the test that would catch a regression to string concatenation.
func TestGenerateHTMLEscapesPlainFields(t *testing.T) {
	doc := documentWithPayload(`<script>alert(1)</script>`)
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, "<script>") {
		t.Fatalf("payload was interpreted as markup: %s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("payload was silenced instead of escaped: %s", out)
	}
}

// TestGenerateHTMLEmbedsTheme is the required proof that the page's own <style> block is populated
// with the real theme.css content, not empty: reported directly, every PDF rendered with zero CSS
// at all before this, WeasyPrint's own UA stylesheet standing in for it (a much bigger font, no
// colour, no table styling). A few distinctive, load-bearing selectors from theme.css are enough to
// prove the whole file made it into the output; this is not meant to re-verify theme.css's own
// content, only that it is actually there.
func TestGenerateHTMLEmbedsTheme(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow: MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
	})
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, "<style>") {
		t.Fatalf("no <style> block in the output at all: %s", out)
	}
	for _, want := range []string{"table.matrix", "#cover", ".finding-evidence img", "@page"} {
		if !strings.Contains(out, want) {
			t.Errorf("theme.css selector %q missing from the embedded <style> block", want)
		}
	}
}

// TestGenerateHTMLSkipsSectionsWithoutPayload asserts task 7.1's own scope cut holds all the way
// through HTML generation: a section with no data source anywhere in the codebase yet must not
// produce even an empty placeholder, which would invent presentation for content that does not
// exist.
func TestGenerateHTMLSkipsSectionsWithoutPayload(t *testing.T) {
	doc := documentWithPayload("x")
	doc.Sections = append(doc.Sections, SectionAttackChains, SectionGlossary, SectionResidualRisks)

	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	for _, id := range []string{"attack-chains", "glossary", "residual-risks"} {
		if strings.Contains(out, `id="`+id+`"`) {
			t.Errorf("section %s was rendered despite having no data source", id)
		}
	}
}

// TestGenerateHTMLRendersNarrativeFieldsWhenPresent proves every new report narrative field
// (migrations/0011_engagement_report_narrative.sql, model.go's Document) reaches the page when
// set, each under its own heading, and that the two auto-composed sentences accompany scope and
// the findings matrix respectively.
func TestGenerateHTMLRendersNarrativeFieldsWhenPresent(t *testing.T) {
	doc := Document{
		Sections:             []SectionKey{SectionScopeMethodology, SectionFindingsMatrix},
		ReportOpeningTitle:   "Web Application Penetration Test Report",
		ReportOpeningText:    "This report presents the results.",
		ConfidentialityText:  "This document is confidential.",
		ScopeText:            "In scope: app.example.com.",
		ScopeWindowSentence:  "Between July 1, 2026 and July 29, 2026, testing was carried out.",
		ScopeLimitationsText: "Payment gateway excluded.",
		TestTypeNotes:        "Grey-box testing.",
		ObjectiveText:        "Identify exploitable vulnerabilities.",
		LegalNotesText:       "Testing was authorized in writing.",
		MethodologyText:      "OWASP Testing Guide.",
		ContactInfoText:      "Jane Doe, jane@example.com",
		FindingsSummaryIntro: "1 findings were identified, distributed across severities:",
		FindingsSummaryRows:  []FindingsSummaryRow{{Severity: "Critical", Count: 1, Verification: "Open"}},
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "critical"}},
		}},
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	for _, want := range []string{
		"Web Application Penetration Test Report", "This report presents the results.",
		"This document is confidential.",
		"Between July 1, 2026 and July 29, 2026, testing was carried out.",
		"Payment gateway excluded.", "Grey-box testing.", "Identify exploitable vulnerabilities.",
		"Testing was authorized in writing.", "Jane Doe, jane@example.com",
		"1 findings were identified, distributed across severities:",
		// The summary is a table now (task RETEST-SUMMARY-CROSSES-SEVERITY-AND-VERIFICATION): severity,
		// how many, and how they ended.
		"<td>Critical</td><td>1</td><td>Open</td>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q\n---\n%s", want, out)
		}
	}
}

// TestGenerateHTMLOmitsNarrativeFieldsWhenEmpty is the required proof that an unset optional
// narrative field never leaves an empty heading behind: the same "never appears empty" rule
// ScopeText/MethodologyText already followed, extended to every field this task added.
func TestGenerateHTMLOmitsNarrativeFieldsWhenEmpty(t *testing.T) {
	doc := Document{
		Sections:  []SectionKey{SectionScopeMethodology},
		ScopeText: "In scope: app.example.com.", MethodologyText: "OWASP Testing Guide.",
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	for _, id := range []string{"report-opening", "confidentiality", "scope-limitations", "test-type", "objective", "legal-aspects", "contact-info"} {
		if strings.Contains(out, `id="`+id+`"`) {
			t.Errorf("section %s was rendered despite its field being empty", id)
		}
	}
}

// TestGenerateHTMLRendersReleaseIdentifierWhenPresent and
// TestGenerateHTMLOmitsReleaseIdentifierWhenEmpty are task REPORT-SIGNED-IMPORT item 1's own
// present/empty pair for Document.ReleaseIdentifier, the same shape every other optional field in
// this file already follows: never an orphaned label for a document assembled with no report
// context (LoadInput's own reportID == "" case).
func TestGenerateHTMLRendersReleaseIdentifierWhenPresent(t *testing.T) {
	doc := Document{
		Sections:          []SectionKey{SectionCover},
		Cover:             Cover{ClientName: "Acme", EngagementTitle: "Web app pentest", EngagementCode: "2026-001"},
		ReleaseIdentifier: "2026-001 / 01M1HX2XX14XETV6DW1YSZYTKE / 2026-09-02T17:00:00Z",
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, "2026-001 / 01M1HX2XX14XETV6DW1YSZYTKE / 2026-09-02T17:00:00Z") {
		t.Errorf("output does not contain the release identifier\n---\n%s", out)
	}
	if !strings.Contains(out, `class="release-identifier"`) {
		t.Errorf("output does not wrap the release identifier in .release-identifier\n---\n%s", out)
	}
}

func TestGenerateHTMLOmitsReleaseIdentifierWhenEmpty(t *testing.T) {
	doc := Document{
		Sections: []SectionKey{SectionCover},
		Cover:    Cover{ClientName: "Acme", EngagementTitle: "Web app pentest", EngagementCode: "2026-001"},
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, `class="release-identifier"`) {
		t.Errorf("release identifier rendered despite Document.ReleaseIdentifier being empty\n---\n%s", out)
	}
}

// TestGenerateHTMLRendersRiskWhenPresent and TestGenerateHTMLOmitsRiskHeadingWhenEmpty are task
// FIELD-RISK's own required proof, the same present/empty pair
// TestGenerateHTMLRendersNarrativeFieldsWhenPresent/TestGenerateHTMLOmitsNarrativeFieldsWhenEmpty
// already prove for the document-level narrative fields, but for a per-finding one: the "Risks"
// heading and its content appear only when the finding's own Risk is non-empty, never an orphaned
// heading for a legacy finding that has none.
func TestGenerateHTMLRendersRiskWhenPresent(t *testing.T) {
	row := MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"}
	doc := Document{
		Sections: []SectionKey{SectionFindingsDetail},
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{row},
			Details: []FindingDetail{{
				MatrixRow: row, ExecutiveSummary: "summary", TechnicalDescription: "technical",
				Recommendation: "recommend", Risk: "Client data exposure and reputational damage if exploited.",
			}},
		}},
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, "<h5>Risks</h5>") {
		t.Errorf("output does not contain the Risks heading\n---\n%s", out)
	}
	if !strings.Contains(out, "Client data exposure and reputational damage if exploited.") {
		t.Errorf("output does not contain the risk content\n---\n%s", out)
	}
}

func TestGenerateHTMLOmitsRiskHeadingWhenEmpty(t *testing.T) {
	row := MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"}
	doc := Document{
		Sections: []SectionKey{SectionFindingsDetail},
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{row},
			Details: []FindingDetail{{
				MatrixRow: row, ExecutiveSummary: "summary", TechnicalDescription: "technical", Recommendation: "recommend",
			}},
		}},
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, "<h5>Risks</h5>") {
		t.Error("Risks heading rendered despite an empty Risk field")
	}
}

// TestGenerateHTMLRendersCoverImageWhenPresent is Part C3's own required proof: a resolved cover
// image reaches the page as a real <img>, inside the cover section's own "big image" class, and is
// dropped (not left as a dangling reference) when its id has no staged path -- the same
// "resolveDocImage mirrors resolveFindingImages' own rule" this function's doc comment already says.
func TestGenerateHTMLRendersCoverImageWhenPresent(t *testing.T) {
	doc := Document{
		Sections:     []SectionKey{SectionCover},
		CoverImageID: "cover-1",
	}
	out, err := GenerateHTML(doc, EvidencePaths{"cover-1": "assets/0000.png"})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, `<section id="cover" class="cover-with-image">`) {
		t.Errorf("cover section does not carry the cover-with-image class: %s", out)
	}
	if !strings.Contains(out, `<img class="cover-image" src="assets/0000.png" alt="">`) {
		t.Errorf("cover image not embedded: %s", out)
	}
}

func TestGenerateHTMLDropsCoverImageNotInEvidence(t *testing.T) {
	doc := Document{
		Sections:     []SectionKey{SectionCover},
		CoverImageID: "cover-1",
	}
	out, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	// theme.css's own #cover .cover-image rule is always embedded regardless of whether a cover
	// image is configured, so the check is for the actual <img> tag, not the class name appearing
	// anywhere in the output at all.
	if strings.Contains(out, "<img") {
		t.Errorf("cover image with an id not in the allowlist survived: %s", out)
	}
}

// TestGenerateHTMLRendersHeaderImageAndSuppressesOnCoverPage is Part C3's own required proof for the
// running header image: a real, out-of-flow <img> reaches the page, and the wrapper around
// everything after the cover section carries the class that resolves it into the correct corner --
// see theme.css's own doc comments for why the cover section itself is never given that class
// (naming the very first box in the document was found, empirically, to force a spurious blank
// leading page).
func TestGenerateHTMLRendersHeaderImageAndSuppressesOnCoverPage(t *testing.T) {
	doc := Document{
		Sections:            []SectionKey{SectionCover, SectionFindingsMatrix},
		HeaderImageID:       "header-1",
		HeaderImagePosition: "right",
		AssetGroups:         []AssetGroup{{Matrix: []MatrixRow{{DisplayID: "x", Title: "x", Class: "vulnerability", Severity: "high"}}}},
	}
	out, err := GenerateHTML(doc, EvidencePaths{"header-1": "assets/0000.png"})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, `<img class="running-header-image" src="assets/0000.png" alt="">`) {
		t.Errorf("running header image not embedded: %s", out)
	}
	if !strings.Contains(out, `<div class="header-image-right">`) {
		t.Errorf("wrapper div does not carry the header-image-right page class: %s", out)
	}
	if strings.Contains(out, `<section id="cover" class="`) {
		t.Errorf("cover section carries a class attribute, want none: naming it would force a blank leading page: %s", out)
	}
}

func TestGenerateHTMLOmitsHeaderImageWhenNeverConfigured(t *testing.T) {
	doc := Document{Sections: []SectionKey{SectionCover}}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	// theme.css's own .running-header-image rule is always embedded regardless of whether a header
	// image is configured, so the check is for the actual <img> tag, not the class name appearing
	// anywhere in the output at all.
	if strings.Contains(out, "<img") {
		t.Errorf("running header image markup present despite no header image being configured: %s", out)
	}
	if !strings.Contains(out, `<div class="">`) {
		t.Errorf("wrapper div does not default to an empty page class: %s", out)
	}
}

// TestGenerateHTMLRendersVersionHistoryWhenPresent and the "empty" counterpart below are the
// version-control table's own required proof: it renders as a table, using the already-styled
// table.matrix class, only when at least one release exists.
func TestGenerateHTMLRendersVersionHistoryWhenPresent(t *testing.T) {
	doc := Document{
		Sections: []SectionKey{SectionScopeMethodology},
		VersionHistory: []VersionEntry{
			{Date: "2026-07-01T10:00:00Z", Version: "v1", Author: "Alice", Notes: "First release."},
			{Date: "2026-07-15T10:00:00Z", Version: "v2", Author: "Bob", Notes: ""},
		},
	}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(out, `id="version-history"`) {
		t.Fatalf("output does not contain the version-history section: %s", out)
	}
	for _, want := range []string{"2026-07-01T10:00:00Z", "v1", "Alice", "First release.", "2026-07-15T10:00:00Z", "v2", "Bob"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q\n---\n%s", want, out)
		}
	}
}

func TestGenerateHTMLOmitsVersionHistoryWhenNeverReleased(t *testing.T) {
	doc := Document{Sections: []SectionKey{SectionScopeMethodology}}
	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, `id="version-history"`) {
		t.Errorf("output contains the version-history section despite VersionHistory being empty: %s", out)
	}
}

// TestRestPageClass is the table test for the small pure function behind
// TestGenerateHTMLRendersHeaderImageAndSuppressesOnCoverPage's own real-render proof: no header
// image at all is always empty, regardless of position; a header image picks the class matching its
// own side, defaulting to left for anything other than the literal "right".
func TestRestPageClass(t *testing.T) {
	cases := []struct {
		name                           string
		headerImageSrc, headerPosition string
		want                           string
	}{
		{"no header image, position ignored", "", "right", ""},
		{"header image, left", "assets/0000.png", "left", "header-image-left"},
		{"header image, right", "assets/0000.png", "right", "header-image-right"},
		{"header image, unset position defaults left", "assets/0000.png", "", "header-image-left"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := restPageClass(c.headerImageSrc, c.headerPosition); got != c.want {
				t.Errorf("restPageClass(%q, %q) = %q, want %q", c.headerImageSrc, c.headerPosition, got, c.want)
			}
		})
	}
}

// documentWithFinding is the minimal single-finding fixture the more targeted tests in this file
// build on, where documentWithPayload's broader multi-field fixture would obscure which field is
// under test.
func documentWithFinding(d FindingDetail) Document {
	return Document{
		Sections: []SectionKey{SectionFindingsDetail},
		AssetGroups: []AssetGroup{{
			Matrix:  []MatrixRow{d.MatrixRow},
			Details: []FindingDetail{d},
		}},
	}
}

// TestHTMLPrintsTheClassificationOnOneLine is the HTML half of the same rule the markdown side
// carries: one line, and no storage enum in a document a client reads.
func TestHTMLPrintsTheClassificationOnOneLine(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow: MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		Mappings:  classificationTestMappings,
	})

	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	want := "Classification: CWE-89 (SQL Injection) · ASVS V5.3.4 · WSTG-INPV-05"
	if !strings.Contains(out, want) {
		t.Errorf("HTML does not carry %q", want)
	}
	if strings.Count(out, "<li>") != 0 && strings.Contains(out, "CWE-89</li>") {
		t.Error("HTML still prints the mappings as a list; the two formats have to say the same thing")
	}
	for _, unwanted := range []string{
		"Verify that data selection uses parameterized queries", "Testing for SQL Injection",
	} {
		if strings.Contains(out, unwanted) {
			t.Errorf("HTML spells out %q; only the CWE label is worth the width", unwanted)
		}
	}
	assertNoTaxonomyEnum(t, "HTML", out)
}

// TestHTMLOmitsTheClassificationWhenThereIsNone keeps the test above honest, exactly as its markdown
// counterpart does: a finding whose snapshot froze nothing prints no line, not an empty one.
func TestHTMLOmitsTheClassificationWhenThereIsNone(t *testing.T) {
	doc := documentWithFinding(FindingDetail{
		MatrixRow: MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
	})

	out, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if strings.Contains(out, "Classification") {
		t.Error("HTML printed a classification line for a finding whose snapshot froze none")
	}
	assertNoTaxonomyEnum(t, "HTML", out)
}

// TestMarkdownAndHTMLAgreeOnTheClassification is the assertion that keeps this task from decaying.
// The two formats are two renderers of one model; if one compacts and the other does not, or one
// spells out a label the other drops, the client receives two documents that disagree about the same
// finding. They share classificationLine precisely so they cannot, and this is what says so -- the
// same shape of agreement test that already holds the mappings route to what publication freezes.
//
// Compared on the composed line rather than on a set of codes: the wording is the thing that could
// drift, and a set would be satisfied by two documents printing the same codes in different forms.
func TestMarkdownAndHTMLAgreeOnTheClassification(t *testing.T) {
	detail := FindingDetail{
		MatrixRow: MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		Mappings:  classificationTestMappings,
	}

	markdown, err := GenerateMarkdown(documentWithFinding(detail))
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(documentWithFinding(detail), nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	// Each document's own line is extracted and the two compared, rather than each being checked to
	// contain the composed string. Containment is satisfied by two documents that print the same codes
	// in different shapes -- one as a paragraph, the other wrapped in a list, one with the prefix and
	// one without -- which is exactly the divergence this is here to catch.
	fromMarkdown := markdownClassificationLine(t, markdown)
	fromHTML := htmlClassificationLine(t, html)
	if fromMarkdown != fromHTML {
		t.Errorf("markdown prints %q and HTML prints %q: two renderers of one model, two documents that "+
			"disagree about the same finding", fromMarkdown, fromHTML)
	}
	// Prefix included on both sides, so a format that drops "Classification:" is a difference too --
	// with it trimmed away, two documents disagreeing about the prefix would compare equal.
	if want := "Classification: " + classificationLine(classificationTestMappings); fromMarkdown != want {
		t.Errorf("both formats print %q, want %q -- they agree with each other but not with the one "+
			"function that composes the line", fromMarkdown, want)
	}
}

// markdownClassificationLine is the whole classification line as the markdown document carries it,
// prefix included, failing rather than returning "" when there is none: an agreement test that
// compared two absences would pass on two empty documents.
func markdownClassificationLine(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "Classification: ") {
			return strings.TrimSpace(line)
		}
	}
	t.Fatalf("no classification line in the markdown:\n%s", out)
	return ""
}

// htmlClassificationLine is the same line out of the HTML, read from the element the template is
// required to use, so wrapping it in anything else is a difference this notices.
func htmlClassificationLine(t *testing.T, out string) string {
	t.Helper()
	match := classificationParagraph.FindStringSubmatch(out)
	if match == nil {
		t.Fatalf("no <p class=\"mappings\"> in the HTML:\n%s", out)
	}
	return strings.TrimSpace(match[1])
}

// classificationParagraph matches the one element the classification is allowed to be: a paragraph
// of its own, which is what makes "the HTML went back to a list" a failure here and not a detail
// nobody checks.
var classificationParagraph = regexp.MustCompile(`(?s)<p class="mappings">(.*?)</p>`)

// styleBlockPattern captures the contents of every <style> block the generated document carries.
var styleBlockPattern = regexp.MustCompile(`(?s)<style>(.*?)</style>`)

// styleAttrPattern finds a style attribute anywhere in the output, however it is spaced.
var styleAttrPattern = regexp.MustCompile(`(?i)\sstyle\s*=`)

// TestGenerateHTMLKeepsUserContentOutOfEveryStyleContext closes docs/security-verification.md's two
// lines about the fixed theme, which argued the point structurally instead of measuring it.
//
// Structural arguments are reasoning about the code rather than measurement of it, and the two forms
// are not equally strong here. Asserting that the payload's own text is absent from the style block
// would be the weak form: it holds for the payloads in the corpus and says nothing about a shape
// nobody thought of. What is asserted instead is that the style block is byte for byte the theme and
// that the document carries no style attribute at all, which leaves no room for user content of any
// shape, known or not.
//
// Measured before being written: with a marked payload in every user field the output has exactly
// one <style> block, 17929 bytes, and zero style attributes.
func TestGenerateHTMLKeepsUserContentOutOfEveryStyleContext(t *testing.T) {
	for _, p := range loadCorpus(t) {
		if p.Disposition != "preserve" || !p.hasContext("pdf_html") {
			continue
		}

		t.Run(p.ID, func(t *testing.T) {
			out, err := GenerateHTML(documentWithPayload(p.value(t)), EvidencePaths{})
			if err != nil {
				t.Fatalf("GenerateHTML: %v", err)
			}

			blocks := styleBlockPattern.FindAllStringSubmatch(out, -1)
			if len(blocks) != 1 {
				t.Fatalf("the document has %d <style> blocks, want exactly 1: a second one is a style"+
					" context this assertion was not written to watch", len(blocks))
			}
			if blocks[0][1] != string(themeCSSBytes) {
				t.Errorf("the <style> block is not the theme and nothing else. The theme is fixed and"+
					" takes no input, so anything else in there came from somewhere, and a document field"+
					" is the only somewhere there is. Block is %d bytes, theme is %d.",
					len(blocks[0][1]), len(themeCSSBytes))
			}
			if found := styleAttrPattern.FindAllString(out, -1); len(found) > 0 {
				t.Errorf("the document carries %d style attribute(s). There are none today, and the"+
					" reason to keep it that way is that a style attribute is the other CSS context a"+
					" user field could reach, and it is not escaped by the same rules as element text",
					len(found))
			}
		})
	}
}
