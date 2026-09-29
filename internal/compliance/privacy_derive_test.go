// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import (
	"reflect"
	"testing"
)

// testPrivacyCrosswalk is TestDeriveNISTControls' own small, hand-built crosswalk, adapted to
// PrivacyLink's shape: pure union/dedup/strongest-wins logic is this file's job, a real crosswalk's
// own content is privacy_test.go's.
var testPrivacyCrosswalk = PrivacyCrosswalk{
	Version: "test", CWEVersion: "4.20",
	Mappings: []PrivacyLink{
		{
			CWE: "CWE-89", Nexuses: []PrivacyNexusRef{
				{Nexus: NexusSEC}, {Nexus: NexusCONF},
				{Nexus: NexusIncident, Properties: []string{IncidentConfidentiality, IncidentIntegrity}},
			},
			Confidence: "conditional", Condition: "quando o alvo contém dado pessoal", Justification: "sqli",
		},
		{
			CWE: "CWE-79", Nexuses: []PrivacyNexusRef{
				{Nexus: NexusSEC}, {Nexus: NexusCONF},
				{Nexus: NexusIncident, Properties: []string{IncidentAvailability}},
			},
			Confidence: "conditional", Condition: "quando o alvo contém dado pessoal", Justification: "xss",
		},
		{
			CWE: "CWE-284", Nexuses: []PrivacyNexusRef{{Nexus: NexusSEC}, {Nexus: NexusCONF}},
			Confidence: "high", Justification: "acesso indevido",
		},
		{
			CWE: "CWE-9998", Nexuses: []PrivacyNexusRef{{Nexus: NexusMIN}},
			Confidence: "high", Justification: "minimização",
		},
	},
}

func TestDerivePrivacyNexuses(t *testing.T) {
	tests := []struct {
		name string
		cwes []string
		want []DerivedNexus
	}{
		{
			name: "a single CWE mapped to multiple nexos derives both",
			cwes: []string{"CWE-284"},
			want: []DerivedNexus{
				{Nexus: NexusCONF, Confidence: "high", Justification: "acesso indevido"},
				{Nexus: NexusSEC, Confidence: "high", Justification: "acesso indevido"},
			},
		},
		{
			name: "two CWEs mapping to the same nexus union without duplicating it",
			cwes: []string{"CWE-89", "CWE-284"},
			want: []DerivedNexus{
				{Nexus: NexusCONF, Confidence: "high", Justification: "acesso indevido"},
				{
					Nexus: NexusIncident, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
					Justification: "sqli", Properties: []string{IncidentConfidentiality, IncidentIntegrity},
				},
				{Nexus: NexusSEC, Confidence: "high", Justification: "acesso indevido"},
			},
		},
		{
			name: "a repeated CWE in the input still derives its nexos once",
			cwes: []string{"CWE-89", "CWE-89"},
			want: []DerivedNexus{
				{
					Nexus: NexusCONF, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
					Justification: "sqli",
				},
				{
					Nexus: NexusIncident, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
					Justification: "sqli", Properties: []string{IncidentConfidentiality, IncidentIntegrity},
				},
				{
					Nexus: NexusSEC, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
					Justification: "sqli",
				},
			},
		},
		{
			name: "a CWE outside the crosswalk derives nothing",
			cwes: []string{"CWE-0000"},
			want: nil,
		},
		{
			name: "no CWEs at all derives nothing",
			cwes: nil,
			want: nil,
		},
		{
			name: "two CWEs both naming INCIDENT union their own properties rather than replacing them",
			cwes: []string{"CWE-89", "CWE-79"},
			want: []DerivedNexus{
				{
					Nexus: NexusCONF, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
					Justification: "sqli",
				},
				{
					Nexus: NexusIncident, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
					Justification: "sqli",
					Properties:    []string{IncidentAvailability, IncidentConfidentiality, IncidentIntegrity},
				},
				{
					Nexus: NexusSEC, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
					Justification: "sqli",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DerivePrivacyNexuses(testPrivacyCrosswalk, tt.cwes)
			assertNexusesEqual(t, got, tt.want)
		})
	}
}

// TestDerivePrivacyNexusesStrongestLinkWins is its own test, not folded into the table above: it
// needs two links for the SAME nexus that disagree on confidence, which the shared fixture above
// never has for a plain (non-INCIDENT) nexus.
func TestDerivePrivacyNexusesStrongestLinkWins(t *testing.T) {
	cw := PrivacyCrosswalk{
		Version: "test", CWEVersion: "4.20",
		Mappings: []PrivacyLink{
			{
				CWE: "CWE-1", Nexuses: []PrivacyNexusRef{{Nexus: NexusSEC}},
				Confidence: "conditional", Condition: "weak path", Justification: "weak",
			},
			{CWE: "CWE-2", Nexuses: []PrivacyNexusRef{{Nexus: NexusSEC}}, Confidence: "high", Justification: "strong"},
		},
	}
	got := DerivePrivacyNexuses(cw, []string{"CWE-1", "CWE-2"})
	want := []DerivedNexus{{Nexus: NexusSEC, Confidence: "high", Justification: "strong"}}
	assertNexusesEqual(t, got, want)
}

func assertNexusesEqual(t *testing.T, got, want []DerivedNexus) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("DerivePrivacyNexuses returned %d nexuses, want %d\ngot:  %+v\nwant: %+v", len(got), len(want), got, want)
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("nexus %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// testNexusArticleTable is ResolveArticles' own small, hand-built table -- LoadNexusArticleTable's
// real, embedded content is privacy_test.go's job (TestNexusArticleTableIntegrity).
var testNexusArticleTable = NexusArticleTable{
	Version: "test", LGPDLaw: LawLGPD, GDPRLaw: LawGDPR,
	Rows: []NexusArticleRow{
		{Nexus: NexusSEC, LGPDArticle: "Art. 46", GDPRArticle: "Art. 32"},
		{Nexus: NexusCONF, LGPDArticle: "Art. 6, VII", GDPRArticle: "Art. 5(1)(f)"},
		{Nexus: NexusIncident, LGPDArticle: "Art. 48", GDPRArticle: "Arts. 33-34"},
	},
}

func TestResolveArticles(t *testing.T) {
	nexuses := []DerivedNexus{
		{Nexus: NexusCONF, Confidence: "high", Justification: "acesso indevido"},
		{
			Nexus: NexusIncident, Confidence: "conditional", Condition: "quando o alvo contém dado pessoal",
			Justification: "sqli", Properties: []string{IncidentConfidentiality},
		},
		{Nexus: NexusSEC, Confidence: "high", Justification: "acesso indevido"},
	}

	t.Run("LGPD", func(t *testing.T) {
		got := ResolveArticles(FrameworkLGPD, testNexusArticleTable, nexuses)
		want := []DerivedArticle{
			{
				Framework: FrameworkLGPD, Nexus: NexusCONF, Article: "Art. 6, VII", Confidence: "high",
				Justification: "acesso indevido",
			},
			{
				Framework: FrameworkLGPD, Nexus: NexusIncident, Article: "Art. 48", Confidence: "conditional",
				Condition: "quando o alvo contém dado pessoal", Justification: "sqli",
				Properties: []string{IncidentConfidentiality},
			},
			{
				Framework: FrameworkLGPD, Nexus: NexusSEC, Article: "Art. 46", Confidence: "high",
				Justification: "acesso indevido",
			},
		}
		assertArticlesEqual(t, got, want)
	})

	t.Run("GDPR", func(t *testing.T) {
		got := ResolveArticles(FrameworkGDPR, testNexusArticleTable, nexuses)
		want := []DerivedArticle{
			{
				Framework: FrameworkGDPR, Nexus: NexusCONF, Article: "Art. 5(1)(f)", Confidence: "high",
				Justification: "acesso indevido",
			},
			{
				Framework: FrameworkGDPR, Nexus: NexusIncident, Article: "Arts. 33-34", Confidence: "conditional",
				Condition: "quando o alvo contém dado pessoal", Justification: "sqli",
				Properties: []string{IncidentConfidentiality},
			},
			{
				Framework: FrameworkGDPR, Nexus: NexusSEC, Article: "Art. 32", Confidence: "high",
				Justification: "acesso indevido",
			},
		}
		assertArticlesEqual(t, got, want)
	})

	t.Run("a nexus with no row in the table resolves nothing", func(t *testing.T) {
		got := ResolveArticles(FrameworkLGPD, testNexusArticleTable, []DerivedNexus{{Nexus: NexusMIN, Confidence: "high"}})
		if len(got) != 0 {
			t.Errorf("got %+v, want empty", got)
		}
	})

	t.Run("an empty nexus list resolves nothing", func(t *testing.T) {
		got := ResolveArticles(FrameworkLGPD, testNexusArticleTable, nil)
		if len(got) != 0 {
			t.Errorf("got %+v, want empty", got)
		}
	})

	t.Run("an unknown framework resolves nothing, never a wrong law's article", func(t *testing.T) {
		got := ResolveArticles("CCPA", testNexusArticleTable, nexuses)
		if len(got) != 0 {
			t.Errorf("got %+v, want empty", got)
		}
	})
}

func assertArticlesEqual(t *testing.T, got, want []DerivedArticle) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("ResolveArticles returned %d articles, want %d\ngot:  %+v\nwant: %+v", len(got), len(want), got, want)
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("article %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
