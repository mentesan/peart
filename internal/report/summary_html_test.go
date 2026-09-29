// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"strings"
	"testing"
)

// summaryMarker is a string no label, no fixture and no template carries, planted in the one place
// the summary must never reach: a finding's own content. A test that only checked the marker's
// absence would pass against an empty document, so every case that asserts it is absent here is
// paired with the full report carrying it.
const summaryMarker = "MARCADOR-QUE-NAO-PODE-VAZAR-7Z"

// summaryFixture is a document with everything the summary prints and everything it must not: a
// cover, a scope with limitations, the severity-by-verification table, and a finding whose title and
// description carry the marker.
func summaryFixture() Document {
	return Document{
		ProfileName: "Perfil de entrega",
		Locale:      "pt-BR",
		Sections:    []SectionKey{SectionCover, SectionScopeMethodology, SectionFindingsMatrix, SectionFindingsDetail},
		Cover: Cover{
			ClientName:      "Cliente Exemplo",
			EngagementCode:  "2026-002",
			EngagementTitle: "Pentest de aplicação",
			StartsOn:        strptr("2026-03-01"),
			EndsOn:          strptr("2026-03-10"),
		},
		ReleaseIdentifier:    "2026-002/01M2ABC",
		ScopeWindowSentence:  "Entre 1 e 10 de março de 2026, o teste foi executado.",
		ScopeText:            "Aplicação web em app.exemplo.com.",
		ScopeLimitationsText: "Não foi testado o ambiente de produção fora da janela.",
		FindingsSummaryIntro: "Foram identificados 2 achados, distribuídos entre as severidades:",
		FindingsSummaryRows: []FindingsSummaryRow{
			{Severity: "Alta", Count: 1, Verification: "Corrigido"},
			{Severity: "Baixa", Count: 1, Verification: "Aberto"},
		},
		AssetGroups: []AssetGroup{{
			Matrix: []MatrixRow{{DisplayID: "2026-002-01", Title: summaryMarker, Class: "vulnerability", Severity: "high"}},
			Details: []FindingDetail{{
				MatrixRow: MatrixRow{
					DisplayID: "2026-002-01", Title: summaryMarker, Class: "vulnerability", Severity: "high",
				},
				ExecutiveSummary:     summaryMarker,
				TechnicalDescription: summaryMarker,
				Recommendation:       summaryMarker,
			}},
		}},
	}
}

func strptr(s string) *string { return &s }

// TestSummaryHTMLCarriesItsFourBlocks is contract 5: the summary is identification, scope with its
// limitations, the severity-by-verification table, and the reference -- and nothing else.
func TestSummaryHTMLCarriesItsFourBlocks(t *testing.T) {
	doc := summaryFixture()
	ref := &SummaryReference{
		ID: "01M2REPORT", Format: "pdf", GeneratedAt: "2026-03-12T10:00:00Z", SHA256: strings.Repeat("a", 64),
	}

	out, err := GenerateSummaryHTML(doc, ref)
	if err != nil {
		t.Fatalf("GenerateSummaryHTML: %v", err)
	}

	for _, want := range []string{
		// 1. Identification: the same cover data the full report carries.
		"Cliente Exemplo", "Pentest de aplicação", "2026-002", "2026-03-01", "2026-03-10",
		"2026-002/01M2ABC", "Perfil de entrega",
		// 2. Scope and its limitations, resolved the same way.
		"Entre 1 e 10 de março", "app.exemplo.com", "ambiente de produção fora da janela",
		// 3. The table.
		"Alta", "Corrigido", "Baixa", "Aberto",
		// 4. The reference.
		"01M2REPORT", "pdf", "2026-03-12T10:00:00Z", strings.Repeat("a", 64),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the summary does not carry %q", want)
		}
	}
}

// TestSummaryHTMLIgnoresTheProfilesOptionalSections is the other half of contract 5: no profile takes
// anything out of the summary and none puts anything in. A profile with every optional section off
// produces the same four blocks, because they were never the profile's to decide.
func TestSummaryHTMLIgnoresTheProfilesOptionalSections(t *testing.T) {
	doc := summaryFixture()
	doc.Sections = nil // every section off, which is what a stripped-down profile resolves to

	out, err := GenerateSummaryHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateSummaryHTML: %v", err)
	}
	for _, want := range []string{
		"Cliente Exemplo", "app.exemplo.com", "ambiente de produção fora da janela", "Alta", "Corrigido",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("with every section off the summary lost %q, which no profile decides", want)
		}
	}
}

// TestSummaryHTMLCarriesNoFindingContent is criterion 5's own control, and it is deliberately two
// assertions: the marker is absent from the summary, and present in the full report built from the
// same fixture. Without the second, the first would pass against any empty document -- including one
// this generator failed to produce at all.
func TestSummaryHTMLCarriesNoFindingContent(t *testing.T) {
	doc := summaryFixture()

	summary, err := GenerateSummaryHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateSummaryHTML: %v", err)
	}
	full, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	if strings.Contains(summary, summaryMarker) {
		t.Error("the summary carries a finding's own title and description: it is a document that " +
			"circulates precisely because it does not")
	}
	if !strings.Contains(full, summaryMarker) {
		t.Fatal("the full report does not carry the marker either, so the check above proves nothing: " +
			"this control has stopped being a control")
	}
}

// TestSummaryHTMLReferenceBlock is criterion 6: with a reference it prints the identifier, format,
// date and hash, and says the hash is the generated document's; without one it says, in writing, that
// there was no released full report when it was generated.
func TestSummaryHTMLReferenceBlock(t *testing.T) {
	t.Run("with a reference", func(t *testing.T) {
		out, err := GenerateSummaryHTML(summaryFixture(), &SummaryReference{
			ID: "01M2REPORT", Format: "markdown", GeneratedAt: "2026-03-12T10:00:00Z",
			SHA256: strings.Repeat("b", 64),
		})
		if err != nil {
			t.Fatalf("GenerateSummaryHTML: %v", err)
		}
		for _, want := range []string{"01M2REPORT", "markdown", strings.Repeat("b", 64), "hash próprio"} {
			if !strings.Contains(out, want) {
				t.Errorf("the reference block does not carry %q", want)
			}
		}
		if strings.Contains(out, "Não havia relatório completo liberado") {
			t.Error("the reference block says there is no reference while printing one")
		}
	})

	t.Run("without one", func(t *testing.T) {
		out, err := GenerateSummaryHTML(summaryFixture(), nil)
		if err != nil {
			t.Fatalf("GenerateSummaryHTML: %v", err)
		}
		if !strings.Contains(out, "Não havia relatório completo liberado") {
			t.Error("with no reference the summary has to say so in writing, since a reader has no other " +
				"way to tell that block apart from one that was left out")
		}
		if strings.Contains(out, "hash próprio") {
			t.Error("the summary explains a hash it never printed")
		}
	})
}

// TestSummaryHTMLNeverClaimsARetestThatDidNotHappen is contract 6: the sentence above the table
// changes with the engagement, and the two states say different things.
func TestSummaryHTMLNeverClaimsARetestThatDidNotHappen(t *testing.T) {
	t.Run("with a retest", func(t *testing.T) {
		doc := summaryFixture()
		doc.LatestRetestAt = strptr("2026-04-02")
		out, err := GenerateSummaryHTML(doc, nil)
		if err != nil {
			t.Fatalf("GenerateSummaryHTML: %v", err)
		}
		if !strings.Contains(out, "2026-04-02") || !strings.Contains(out, "reteste realizado em") {
			t.Error("with a retest recorded the summary has to say so, and when")
		}
		if strings.Contains(out, "Nenhum reteste foi registrado") {
			t.Error("the summary says both that there was a retest and that there was none")
		}
	})

	t.Run("without one", func(t *testing.T) {
		out, err := GenerateSummaryHTML(summaryFixture(), nil)
		if err != nil {
			t.Fatalf("GenerateSummaryHTML: %v", err)
		}
		if !strings.Contains(out, "Nenhum reteste foi registrado") {
			t.Error("with no retest the summary has to say the states reflect the initial test: a document " +
				"called a retest summary must not let a reader assume one happened")
		}
		if strings.Contains(out, "reteste realizado em") {
			t.Error("the summary claims a retest the engagement never had")
		}
	})
}

// TestSummaryHTMLCarriesThePrivacyNoticeUnderTheSameCondition is task
// RETEST-SUMMARY-CARRIES-PRIVACY-LIMITS: the caveat that qualifies a finding count travels with the
// count, and only when the full report would print it too.
//
// Each case asserts against both documents, which is what keeps the condition honest: checking the
// summary alone would prove "it appears when I tell it to", not "it appears exactly when the full
// report says it should". The active case would pass with a notice hardcoded on; the inactive one
// catches that, and together they pin the condition rather than the output.
func TestSummaryHTMLCarriesThePrivacyNoticeUnderTheSameCondition(t *testing.T) {
	const caveat = "Ressalva de leitura de privacidade do fixture."
	const limitations = "Limitações do cruzamento de privacidade do fixture."

	tests := []struct {
		name   string
		active bool
	}{
		{name: "an engagement whose findings carry a privacy crosswalk", active: true},
		{name: "an engagement with none", active: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := summaryFixture()
			doc.PrivacyNoticeActive = tt.active
			if tt.active {
				doc.PrivacyCaveatText, doc.PrivacyLimitationsText = caveat, limitations
			}

			summary, err := GenerateSummaryHTML(doc, nil)
			if err != nil {
				t.Fatalf("GenerateSummaryHTML: %v", err)
			}
			full, err := GenerateHTML(doc, EvidencePaths{})
			if err != nil {
				t.Fatalf("GenerateHTML: %v", err)
			}

			for _, text := range []string{caveat, limitations} {
				inSummary := strings.Contains(summary, text)
				inFull := strings.Contains(full, text)
				if inSummary != tt.active {
					t.Errorf("the summary carries %q = %v, want %v", text, inSummary, tt.active)
				}
				if inFull != tt.active {
					t.Errorf("the full report carries %q = %v, want %v: the two documents no longer "+
						"answer the same question, so this comparison has stopped being one", text, inFull, tt.active)
				}
			}

			// The section itself, not only its text. With the notice inactive both texts are empty, so a
			// template that printed the block unconditionally would emit a heading over two blank
			// paragraphs and every assertion above would still pass -- measured, when the mutation that
			// drops the condition went green.
			if got := strings.Contains(summary, `id="summary-privacy-notice"`); got != tt.active {
				t.Errorf("the summary renders the privacy section = %v, want %v: an empty one is a heading "+
					"with nothing under it in a document that circulates alone", got, tt.active)
			}
			if got := strings.Contains(full, `id="privacy-notice"`); got != tt.active {
				t.Errorf("the full report renders the privacy section = %v, want %v", got, tt.active)
			}
		})
	}
}

// TestSummaryHTMLNamesItsOwnLanguage is the other half of contract 2: a document that circulates on
// its own says which language it is in, beside the rest of its identification.
func TestSummaryHTMLNamesItsOwnLanguage(t *testing.T) {
	doc := summaryFixture()
	doc.Locale = "pt-BR"

	out, err := GenerateSummaryHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateSummaryHTML: %v", err)
	}
	identification := out[strings.Index(out, `id="summary-identification"`):strings.Index(out, `id="summary-scope"`)]
	if !strings.Contains(identification, "Idioma") || !strings.Contains(identification, "pt-BR") {
		t.Errorf("the identification block does not name the document's own language:\n%s", identification)
	}
}
