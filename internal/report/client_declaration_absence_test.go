// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestClientDeclarationNeverReachesTheReport is criterion 6 of task
// THE-CLIENT-DECLARES-WHAT-IT-FIXED, and it is what holds ADR 0021's third decision up in code
// instead of prose: what the report says about remediation comes from a retest, so a client saying
// they fixed something must not move one byte of it.
//
// The comparison is over rendered output, not over the Document, because a field could be loaded and
// carried without being printed and that would still be a leak waiting for a template change. Both
// encodings are compared: Markdown is the one a human diffs, and HTML is what the PDF is made from.
func TestClientDeclarationNeverReachesTheReport(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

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
	if _, err := st.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	render := func(what string) (markdown, html string) {
		t.Helper()
		in, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
		if err != nil {
			t.Fatalf("LoadInput (%s): %v", what, err)
		}
		doc := Resolve(in)
		markdown, err = GenerateMarkdown(doc)
		if err != nil {
			t.Fatalf("GenerateMarkdown (%s): %v", what, err)
		}
		html, err = GenerateHTML(doc, EvidencePaths{})
		if err != nil {
			t.Fatalf("GenerateHTML (%s): %v", what, err)
		}
		return markdown, html
	}

	beforeMD, beforeHTML := render("before the declaration")

	// A declaration whose every field is a string that could not be missed if it were printed.
	const note = "CLIENTE-DECLAROU-ISTO-E-NAO-PODE-SAIR-NO-RELATORIO"
	if _, err := st.DeclareClientFix(ctx, store.ClientFixDeclarationInput{
		FindingID: f.ID, State: store.ClientFixFixed, Note: note,
		DeclaredBy: "portal-user-acme", DeclaredByLabel: "ROTULO-DO-CLIENTE-TAMBEM-NAO",
	}, time.Now()); err != nil {
		t.Fatalf("DeclareClientFix: %v", err)
	}

	// The declaration has to have landed, or this test proves only that nothing happened at all --
	// an absence over an empty table is satisfied by the feature not existing.
	if _, err := st.LatestClientFixDeclaration(ctx, f.ID); err != nil {
		t.Fatalf("the declaration did not persist, so the comparison below would prove nothing: %v", err)
	}

	afterMD, afterHTML := render("after the declaration")

	if afterMD != beforeMD {
		t.Errorf("the Markdown report changed after a client declared. The report is the"+
			" consultancy's assertion and what it says about remediation comes from a retest"+
			" (ADR 0021, decision 3); a client's statement is input for deciding what to reverify,"+
			" never a claim the report carries.\nfirst difference at byte %d",
			firstDifference(beforeMD, afterMD))
	}
	if afterHTML != beforeHTML {
		t.Errorf("the HTML report changed after a client declared, which is what the PDF is made"+
			" from.\nfirst difference at byte %d", firstDifference(beforeHTML, afterHTML))
	}

	// Belt and braces, and the half that survives a future template gaining the field: the strings
	// must not appear at all, whatever else moved.
	for _, needle := range []string{note, "ROTULO-DO-CLIENTE-TAMBEM-NAO", "portal-user-acme"} {
		if strings.Contains(afterMD, needle) {
			t.Errorf("the Markdown report contains %q, which only the client ever wrote", needle)
		}
		if strings.Contains(afterHTML, needle) {
			t.Errorf("the HTML report contains %q, which only the client ever wrote", needle)
		}
	}
}

// firstDifference returns the byte offset where a and b diverge, or -1 when they do not, so a
// failure says where to look instead of printing two whole reports.
func firstDifference(a, b string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	if len(a) != len(b) {
		return n
	}
	return -1
}
