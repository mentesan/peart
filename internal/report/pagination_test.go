package report_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Pagination is measured on the rendered PDF, never on the stylesheet. A test that asserts a rule is
// written in theme.css is satisfied by the very thing it judges: it would pass with a selector that
// matches nothing, which is the whole failure mode here.
//
// pdfcpu v0.14.0 gives api.PageCount, which is a true measurement of the behaviour; it has no text
// extraction, so "the heading's page also carries the first finding" cannot be asserted directly and
// the page count stands in for it. The reasoning that makes the count sufficient: the fixtures differ
// only in the rule under test, so a page that disappears is the blank one the heading was left on.

// paginationDocument builds a report with n findings, optionally split across groups, each finding
// short enough to occupy one page on its own. Short on purpose: a finding that overflowed would add
// pages for a reason that has nothing to do with the rule being measured.
func paginationDocument(n, groups int) report.Document {
	doc := report.Document{
		Sections:     []report.SectionKey{report.SectionFindingsDetail},
		GroupByAsset: groups > 0,
	}
	perGroup := n
	if groups > 0 {
		perGroup = n / groups
	}
	total := 0
	for g := 0; ; g++ {
		if groups > 0 && g >= groups {
			break
		}
		var details []report.FindingDetail
		for i := 0; i < perGroup; i++ {
			total++
			id := fmt.Sprintf("2026-001-%02d", total)
			details = append(details, report.FindingDetail{
				MatrixRow: report.MatrixRow{
					DisplayID: id, Title: "Achado " + id, Class: "vulnerability", Severity: "high",
				},
				ExecutiveSummary:     "Resumo executivo curto.",
				TechnicalDescription: "Descrição técnica curta.",
				Recommendation:       "Recomendação curta.",
			})
		}
		group := report.AssetGroup{Details: details}
		if groups > 0 {
			group.Asset = report.AssetRef{ID: fmt.Sprintf("asset-%d", g+1), Name: fmt.Sprintf("alvo %d", g+1)}
		}
		doc.AssetGroups = append(doc.AssetGroups, group)
		if groups == 0 {
			break
		}
	}
	return doc
}

// renderedPageCount renders doc through the real sidecar and returns how many pages came back. It is
// the whole measurement: the fixture, WeasyPrint and pdfcpu, with nothing mocked in between.
func renderedPageCount(t *testing.T, doc report.Document) int {
	t.Helper()
	work := t.TempDir()
	addr, _ := startRealSidecar(t, work)

	client, err := report.NewClient(
		"http://"+addr, sidecarTestToken, work, 90*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("report.NewClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	pdf, err := client.Render(ctx, doc, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	pages, err := api.PageCount(bytes.NewReader(pdf), conf)
	if err != nil {
		t.Fatalf("PageCount: %v", err)
	}
	return pages
}

// TestHeadingSharesItsPageWithTheFirstFinding is criterion 1. Ungrouped, the section heading is
// immediately followed by the first finding, whose forced page break wins over the heading's
// break-after: avoid -- leaving the heading alone on a page of its own. With the exemption the two
// share a page, so the document is exactly one page shorter.
func TestHeadingSharesItsPageWithTheFirstFinding(t *testing.T) {
	const findings = 3
	pages := renderedPageCount(t, paginationDocument(findings, 0))
	t.Logf("ungrouped, %d findings: %d pages", findings, pages)
	if pages != findings {
		t.Errorf("pages = %d, want %d: one page per finding, the first sharing the heading's page",
			pages, findings)
	}
}

// TestEachAssetHeadingSharesItsPageToo is criterion 2. Grouped, the collision happens once per group,
// because every asset's h3 is immediately followed by that group's own first finding -- so the report
// loses one page per group, not one page in total.
//
// The count that follows is findings-groups+1. Each group's first finding shares its heading's page,
// which is one page saved per group; the +1 is the section h2, which never had a page to itself here
// because the first group's h3 already shared it. Two shapes rather than one, so the formula is
// measured and not fitted to a single number.
func TestEachAssetHeadingSharesItsPageToo(t *testing.T) {
	for _, tc := range []struct{ findings, groups int }{{4, 2}, {6, 3}} {
		pages := renderedPageCount(t, paginationDocument(tc.findings, tc.groups))
		want := tc.findings - tc.groups + 1
		t.Logf("grouped, %d findings in %d groups: %d pages", tc.findings, tc.groups, pages)
		if pages != want {
			t.Errorf("%d findings in %d groups gave %d pages, want %d (findings-groups+1): each group's "+
				"first finding shares its own heading's page", tc.findings, tc.groups, pages, want)
		}
	}
}

// TestEveryOtherFindingStillOpensItsOwnPage is criterion 3, and it is what keeps the exemption narrow.
// Widening the rule to .finding { break-before: auto } packs findings together and collapses the count
// well below one page each; this asserts the floor that only the exempt ones share.
func TestEveryOtherFindingStillOpensItsOwnPage(t *testing.T) {
	for _, n := range []int{2, 5} {
		pages := renderedPageCount(t, paginationDocument(n, 0))
		t.Logf("ungrouped, %d findings: %d pages", n, pages)
		if pages != n {
			t.Errorf("with %d findings the report is %d pages, want %d: every finding after the first "+
				"still opens a page of its own", n, pages, n)
		}
	}
}
