// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

func TestResolveLabelsKnownLocales(t *testing.T) {
	tests := []struct {
		locale            string
		wantSectionTitle  string
		wantSeverityLabel string
	}{
		{locale: "en", wantSectionTitle: "Findings matrix", wantSeverityLabel: "Critical"},
		{locale: "pt-BR", wantSectionTitle: "Matriz de achados", wantSeverityLabel: "Crítica"},
	}
	for _, tt := range tests {
		t.Run(tt.locale, func(t *testing.T) {
			l := ResolveLabels(tt.locale)
			if l.SectionFindingsMatrix != tt.wantSectionTitle {
				t.Errorf("SectionFindingsMatrix = %q, want %q", l.SectionFindingsMatrix, tt.wantSectionTitle)
			}
			if l.SeverityLabel(string(domain.SeverityCritical)) != tt.wantSeverityLabel {
				t.Errorf("SeverityLabel(critical) = %q, want %q", l.SeverityLabel(string(domain.SeverityCritical)), tt.wantSeverityLabel)
			}
		})
	}
}

// TestResolveLabelsUnknownLocaleFallsBackToEnglish is docs/prd.md section 16's own fallback rule
// ("chave ausente... usa o inglês"), applied at the whole-catalogue level: a report locale this
// package has not shipped a translation for still produces a complete, English document, never a
// half-translated or empty one.
func TestResolveLabelsUnknownLocaleFallsBackToEnglish(t *testing.T) {
	l := ResolveLabels("fr-FR")
	if !reflect.DeepEqual(l, enLabels) {
		t.Errorf("ResolveLabels(fr-FR) = %+v, want the English catalogue verbatim", l)
	}
}

// TestClassSeverityVerificationDispositionCoverageLabelsFallBackToRawValue covers every *Label
// helper's own unmapped-value behavior: an enum value the catalogue has no caption for still
// renders as itself, never an empty cell.
func TestLabelHelpersFallBackToRawValueWhenUnmapped(t *testing.T) {
	l := enLabels
	if got := l.ClassLabel("future_class"); got != "future_class" {
		t.Errorf("ClassLabel(future_class) = %q, want it unchanged", got)
	}
	if got := l.SeverityLabel("future_severity"); got != "future_severity" {
		t.Errorf("SeverityLabel(future_severity) = %q, want it unchanged", got)
	}
	if got := l.VerificationLabel("future_status"); got != "future_status" {
		t.Errorf("VerificationLabel(future_status) = %q, want it unchanged", got)
	}
	if got := l.DispositionLabel("future_disposition"); got != "future_disposition" {
		t.Errorf("DispositionLabel(future_disposition) = %q, want it unchanged", got)
	}
	if got := l.CoverageStatusLabel("future_coverage_status"); got != "future_coverage_status" {
		t.Errorf("CoverageStatusLabel(future_coverage_status) = %q, want it unchanged", got)
	}
}

// TestEveryLocaleCoversEveryEnumValue is this package's own completeness guard, the report
// catalogue's equivalent of internal/i18n.MissingKeys -- except every locale here is a compiled Go
// value, not a file a translator PRs in, so the check is a test, not a CI warning (docs/prd.md
// section 16 draws that distinction around the interface catalogue specifically).
func TestEveryLocaleCoversEveryEnumValue(t *testing.T) {
	classes := []domain.FindingClass{domain.FindingClassVulnerability, domain.FindingClassObservation, domain.FindingClassDefect}
	severities := []domain.Severity{domain.SeverityCritical, domain.SeverityHigh, domain.SeverityMedium, domain.SeverityLow, domain.SeverityInfo}
	verifications := []domain.VerificationStatus{
		domain.VerificationOpen, domain.VerificationPartiallyFixed, domain.VerificationFixed, domain.VerificationReopened,
	}
	dispositions := []domain.Disposition{
		domain.DispositionNone, domain.DispositionRiskAccepted, domain.DispositionFalsePositive, domain.DispositionOutOfScope,
	}
	coverageStatuses := []domain.CoverageStatus{
		domain.CoverageTestedNoFinding, domain.CoverageTestedWithFinding, domain.CoverageNotTested, domain.CoverageNotApplicable,
	}

	for locale, l := range reportCatalogues {
		for _, c := range classes {
			if _, ok := l.Class[c]; !ok {
				t.Errorf("locale %q: Class has no entry for %q", locale, c)
			}
		}
		for _, s := range severities {
			if _, ok := l.Severity[s]; !ok {
				t.Errorf("locale %q: Severity has no entry for %q", locale, s)
			}
		}
		for _, v := range verifications {
			if _, ok := l.VerificationStatus[v]; !ok {
				t.Errorf("locale %q: VerificationStatus has no entry for %q", locale, v)
			}
		}
		for _, d := range dispositions {
			if _, ok := l.Disposition[d]; !ok {
				t.Errorf("locale %q: Disposition has no entry for %q", locale, d)
			}
		}
		for _, cs := range coverageStatuses {
			if _, ok := l.CoverageStatus[cs]; !ok {
				t.Errorf("locale %q: CoverageStatus has no entry for %q", locale, cs)
			}
		}
	}
}

// TestReportLocaleIsIndependentOfInterfaceLocale is task 9.6's own required proof, docs/prd.md
// section 16: "trocar o idioma da interface não altera o idioma de nenhum relatório gerado" --
// "são pessoas diferentes decidindo cada um." The report's language comes exclusively from
// Document.Locale, itself resolved (model.go's resolveLocale) from the Engagement and Profile a
// report was generated against, never from anything resembling an interface session. This package
// imports nothing from internal/i18n, and nothing in internal/i18n imports this package: there is
// no shared state a change to one could leak into the other through even if some future caller
// tried. What this test actually exercises is the observable half of that guarantee: the same
// finding content, resolved and rendered under two different report locales, produces a document
// whose structural labels differ exactly as expected while every piece of pentester-authored
// content -- the PRD's own "conteúdo autorado (títulos e textos de achado) nunca é traduzido pelo
// sistema" -- stays byte-for-byte identical in both.
func TestReportLocaleIsIndependentOfInterfaceLocale(t *testing.T) {
	base := markdownTestDocument()

	enDoc := base
	enDoc.Locale = "en"
	ptDoc := base
	ptDoc.Locale = "pt-BR"

	enOut, err := GenerateMarkdown(enDoc)
	if err != nil {
		t.Fatalf("GenerateMarkdown(en): %v", err)
	}
	ptOut, err := GenerateMarkdown(ptDoc)
	if err != nil {
		t.Fatalf("GenerateMarkdown(pt-BR): %v", err)
	}

	// Structural labels follow Document.Locale.
	if !strings.Contains(enOut, "## Findings matrix") {
		t.Errorf("en report does not contain the English section title:\n%s", enOut)
	}
	if strings.Contains(enOut, "Matriz de achados") {
		t.Errorf("en report contains a Portuguese label, want none:\n%s", enOut)
	}
	if !strings.Contains(ptOut, "## Matriz de achados") {
		t.Errorf("pt-BR report does not contain the Portuguese section title:\n%s", ptOut)
	}
	if strings.Contains(ptOut, "Findings matrix") {
		t.Errorf("pt-BR report contains an English label, want none:\n%s", ptOut)
	}

	// Pentester-authored content is never translated: the same English sentences the fixture wrote
	// survive verbatim in both reports, regardless of which language the structural labels are in.
	for _, authored := range []string{
		"SQLi",
		"The login endpoint is vulnerable to SQL injection.",
		"The password parameter is concatenated directly into the query.",
		"Use parameterized queries throughout.",
		"Confirmed remote exploitation without authentication.",
	} {
		if !strings.Contains(enOut, authored) {
			t.Errorf("en report is missing authored content %q", authored)
		}
		if !strings.Contains(ptOut, authored) {
			t.Errorf("pt-BR report is missing authored content %q, want it untranslated", authored)
		}
	}
}

// TestReportLocaleFollowsProfileOverrideNotEngagement is model.go's own resolveLocale, exercised
// through the full Resolve -> Generate pipeline: the profile's own Locale wins over the
// engagement's ReportLocale when set, exactly the "sobrescrevível no Perfil" docs/prd.md section
// 16 asks for -- and, again, with no interface locale anywhere in the inputs this reads.
func TestReportLocaleFollowsProfileOverrideNotEngagement(t *testing.T) {
	ptBR := "pt-BR"
	doc := Resolve(Input{
		Profile:    store.ReportProfile{Locale: &ptBR},
		Engagement: store.Engagement{ReportLocale: "en"},
	})
	if doc.Locale != "pt-BR" {
		t.Fatalf("doc.Locale = %q, want the profile's own override %q", doc.Locale, "pt-BR")
	}

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if !strings.Contains(out, ResolveLabels("pt-BR").SectionFindingsMatrix) {
		t.Errorf("output does not contain the Portuguese findings-matrix label, want the profile override honored:\n%s", out)
	}
	if strings.Contains(out, ResolveLabels("en").SectionFindingsMatrix) {
		t.Errorf("output contains the English findings-matrix label, want the engagement's own locale overridden:\n%s", out)
	}
}

// TestEveryLabelHasAValueInEveryLocale is what catches a field added to the struct and filled in
// nowhere: the document then renders an empty <dt>, which no test asserting on the value beside it
// would notice.
//
// Found exactly that way, and that is why it exists: the retest summary printed "<dt></dt>" for its
// profile and format rows because two fields had been declared and never given a value in either
// catalogue (task RETEST-SUMMARY-GENERATES). Reflection over the struct rather than a list of names,
// so a field added tomorrow is covered without anyone remembering to add it here.
func TestEveryLabelHasAValueInEveryLocale(t *testing.T) {
	for _, tc := range []struct {
		locale string
		labels Labels
	}{{"en", enLabels}, {"pt-BR", ptBRLabels}} {
		t.Run(tc.locale, func(t *testing.T) {
			v := reflect.ValueOf(tc.labels)
			for i := 0; i < v.NumField(); i++ {
				field := v.Type().Field(i)
				if v.Field(i).Kind() != reflect.String {
					continue // the maps have their own coverage, in TestEveryLocaleCoversEveryEnumValue
				}
				if v.Field(i).String() == "" {
					t.Errorf("%s has no value in %s: a document using it prints an empty label",
						field.Name, tc.locale)
				}
			}
		})
	}
}
