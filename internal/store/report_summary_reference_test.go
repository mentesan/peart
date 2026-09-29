// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// readyReleasedReport creates a report and takes it all the way to released, which is the only state
// a summary may cite. Returns its id.
func readyReleasedReport(
	t *testing.T, s *Store, engagementID, locale string, format domain.ReportFormat,
	kind domain.ReportDocumentKind, releaser string,
) string {
	t.Helper()
	ctx := context.Background()
	r, err := s.CreateGeneratedReport(ctx, engagementID, nil, "Perfil", format, kind, locale, nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, engagementID, r.ID, []byte("documento"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	if _, err := s.ReleaseGeneratedReport(ctx, engagementID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	return r.ID
}

// TestSummaryReferenceChoosesTheRightFullReport is ADR 0018, decision 2, case by case. Each thing
// the rule excludes gets its own case, because a resolution that ignored the wrong one would still
// pass a test that only checked the happy path.
func TestSummaryReferenceChoosesTheRightFullReport(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	other := mustCreateEngagement(t, s, client.ID)
	const releaser = "releaser-1"
	insertRawUser(t, s, releaser)

	// Everything this must not choose, created first so a resolution that simply took the newest row
	// would take one of these.
	notReleased, err := s.CreateGeneratedReport(
		ctx, engagement.ID, nil, "Perfil", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (not released): %v", err)
	}
	if _, err := s.FinalizeGeneratedReport(ctx, engagement.ID, notReleased.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	withdrawn := readyReleasedReport(t, s, engagement.ID, "pt-BR", domain.ReportFormatPDF,
		domain.ReportDocumentKindFull, releaser)
	if _, err := s.WithdrawGeneratedReport(ctx, engagement.ID, withdrawn, nil); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}
	otherLocale := readyReleasedReport(t, s, engagement.ID, "en", domain.ReportFormatPDF,
		domain.ReportDocumentKindFull, releaser)
	otherEngagement := readyReleasedReport(t, s, other.ID, "pt-BR", domain.ReportFormatPDF,
		domain.ReportDocumentKindFull, releaser)

	// With only those around, there is nothing to cite, and that is an answer rather than an error.
	summaryWithout, err := s.CreateGeneratedReport(
		ctx, engagement.ID, nil, "Perfil", domain.ReportFormatPDF,
		domain.ReportDocumentKindRetestSummary, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (summary with nothing to cite): %v", err)
	}
	if summaryWithout.SummaryOfReportID != nil {
		t.Errorf("the summary cites %q, want nothing: every candidate was excluded",
			*summaryWithout.SummaryOfReportID)
	}

	// The one it must choose, plus an older one it must not, plus another summary that is not a
	// candidate at all even though it is a released PDF of this engagement and locale.
	older := readyReleasedReport(t, s, engagement.ID, "pt-BR", domain.ReportFormatMarkdown,
		domain.ReportDocumentKindFull, releaser)
	newest := readyReleasedReport(t, s, engagement.ID, "pt-BR", domain.ReportFormatXLSX,
		domain.ReportDocumentKindFull, releaser)
	anotherSummary := readyReleasedReport(t, s, engagement.ID, "pt-BR", domain.ReportFormatPDF,
		domain.ReportDocumentKindRetestSummary, releaser)

	summary, err := s.CreateGeneratedReport(
		ctx, engagement.ID, nil, "Perfil", domain.ReportFormatPDF,
		domain.ReportDocumentKindRetestSummary, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport (summary): %v", err)
	}
	if summary.SummaryOfReportID == nil {
		t.Fatal("the summary cites nothing although a released full report of this engagement and locale exists")
	}

	got := *summary.SummaryOfReportID
	if got != newest {
		t.Errorf("the summary cites %q, want the most recently released full report %q", got, newest)
	}
	for _, wrong := range []struct{ name, id string }{
		{"a report that was never released", notReleased.ID},
		{"a report whose release was withdrawn", withdrawn},
		{"a report in another locale", otherLocale},
		{"a report of another engagement", otherEngagement},
		{"another retest summary", anotherSummary},
		{"an older release", older},
	} {
		if got == wrong.id {
			t.Errorf("the summary cites %s", wrong.name)
		}
	}

	// And what is stored is what a reader gets back: the invariant is about one decision, so the row
	// has to carry it, not just the return value.
	reread, err := s.GetGeneratedReport(ctx, engagement.ID, summary.ID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	if reread.SummaryOfReportID == nil || *reread.SummaryOfReportID != got {
		t.Errorf("the stored reference is %v, want the one the creation returned (%q)",
			reread.SummaryOfReportID, got)
	}
	if reread.DocumentKind != domain.ReportDocumentKindRetestSummary {
		t.Errorf("the stored kind is %q, want retest_summary", reread.DocumentKind)
	}
}

// TestCreateGeneratedReportRefusesASummaryThatCannotCirculate is the Go-side half of the CHECK: the
// refusal has a name before a constraint violation would have to be read out of a driver error.
func TestCreateGeneratedReportRefusesASummaryThatCannotCirculate(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)

	for _, format := range []domain.ReportFormat{
		domain.ReportFormatMarkdown, domain.ReportFormatXLSX, domain.ReportFormatKit,
	} {
		t.Run(string(format), func(t *testing.T) {
			_, err := s.CreateGeneratedReport(ctx, engagement.ID, nil, "Perfil", format,
				domain.ReportDocumentKindRetestSummary, "pt-BR", nil)
			if err == nil {
				t.Fatalf("a retest summary was accepted as %s", format)
			}
		})
	}
}
