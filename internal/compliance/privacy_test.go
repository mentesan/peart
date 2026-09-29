// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import (
	"regexp"
	"testing"
)

// loadTestPrivacyCrosswalk is every test's own shared entry point: LoadPrivacyCrosswalk's real,
// embedded file.
func loadTestPrivacyCrosswalk(t *testing.T) PrivacyCrosswalk {
	t.Helper()
	cw, err := LoadPrivacyCrosswalk()
	if err != nil {
		t.Fatalf("LoadPrivacyCrosswalk: %v", err)
	}
	return cw
}

// loadTestNexusArticleTable is every test's own shared entry point: LoadNexusArticleTable's real,
// embedded file.
func loadTestNexusArticleTable(t *testing.T) NexusArticleTable {
	t.Helper()
	tbl, err := LoadNexusArticleTable()
	if err != nil {
		t.Fatalf("LoadNexusArticleTable: %v", err)
	}
	return tbl
}

func TestLoadPrivacyCrosswalk(t *testing.T) {
	cw := loadTestPrivacyCrosswalk(t)
	if cw.Version == "" {
		t.Error("Version is empty")
	}
	if cw.CWEVersion == "" {
		t.Error("CWEVersion is empty")
	}
	if cw.CWEVersion != "4.20" {
		t.Errorf("CWEVersion = %q, want 4.20, the same MITRE release the NIST crosswalk pins", cw.CWEVersion)
	}
	if len(cw.Mappings) == 0 {
		t.Error("Mappings is empty")
	}
}

func TestLoadNexusArticleTable(t *testing.T) {
	tbl := loadTestNexusArticleTable(t)
	if tbl.Version == "" {
		t.Error("Version is empty")
	}
	if tbl.LGPDLaw != LawLGPD {
		t.Errorf("LGPDLaw = %q, want %q", tbl.LGPDLaw, LawLGPD)
	}
	if tbl.GDPRLaw != LawGDPR {
		t.Errorf("GDPRLaw = %q, want %q", tbl.GDPRLaw, LawGDPR)
	}
	if len(tbl.Rows) == 0 {
		t.Error("Rows is empty")
	}
}

// validNexuses is the closed set every PrivacyLink.Nexuses entry, and every NexusArticleRow.Nexus,
// must draw from -- nist_test.go's own validRelations/validConfidences pattern, applied to this
// crosswalk's own closed vocabulary instead.
var validNexuses = map[string]bool{
	NexusSEC: true, NexusCONF: true, NexusMIN: true, NexusSTOR: true, NexusIncident: true,
}

// validIncidentProperties is the closed set a NexusIncident ref's own Properties draws from.
var validIncidentProperties = map[string]bool{
	IncidentConfidentiality: true, IncidentIntegrity: true, IncidentAvailability: true,
}

var privacyCWEPattern = regexp.MustCompile(`^CWE-\d+$`)

// TestPrivacyCrosswalkIntegrity is table-driven over every link the real, embedded crosswalk
// carries: every cwe is well-formed and appears once, every nexus comes from the closed set, only
// NexusIncident ever carries properties and only from its own closed set, confidence comes from its
// own closed set, and a conditional link always carries a condition -- nist_test.go's own
// TestNISTCrosswalkIntegrity, adapted to this crosswalk's own schema (no relation, no per-CWE
// multiple controls, an extra properties sub-field on one nexus).
func TestPrivacyCrosswalkIntegrity(t *testing.T) {
	cw := loadTestPrivacyCrosswalk(t)
	seenCWE := make(map[string]bool, len(cw.Mappings))
	for _, link := range cw.Mappings {
		t.Run(link.CWE, func(t *testing.T) {
			if !privacyCWEPattern.MatchString(link.CWE) {
				t.Errorf("cwe %q does not match %s", link.CWE, privacyCWEPattern)
			}
			if seenCWE[link.CWE] {
				t.Errorf("cwe %q appears more than once in the crosswalk", link.CWE)
			}
			seenCWE[link.CWE] = true

			if len(link.Nexuses) == 0 {
				t.Error("nexos is empty")
			}
			seenNexus := make(map[string]bool, len(link.Nexuses))
			for _, ref := range link.Nexuses {
				if !validNexuses[ref.Nexus] {
					t.Errorf("nexus %q not in the closed set", ref.Nexus)
				}
				if seenNexus[ref.Nexus] {
					t.Errorf("nexus %q appears more than once in the same link", ref.Nexus)
				}
				seenNexus[ref.Nexus] = true

				if ref.Nexus != NexusIncident && len(ref.Properties) > 0 {
					t.Errorf("nexus %q carries properties, only %s may", ref.Nexus, NexusIncident)
				}
				for _, p := range ref.Properties {
					if !validIncidentProperties[p] {
						t.Errorf("property %q not in the closed set", p)
					}
				}
			}

			if !validConfidences[link.Confidence] {
				t.Errorf("confidence = %q, want one of high|conditional", link.Confidence)
			}
			if link.Confidence == "conditional" && link.Condition == "" {
				t.Error("confidence is conditional but condition is empty")
			}
			if link.Justification == "" {
				t.Error("justification is empty")
			}
		})
	}
}

// TestNexusArticleTableIntegrity proves the article table (Artefato A) names exactly the closed
// nexus set, each once, and every row carries both a LGPD and a GDPR article -- a nexus this table
// has no row for would silently resolve nothing (ResolveArticles' own honest-blank behaviour),
// which is exactly the failure this test exists to catch before it ships quietly.
func TestNexusArticleTableIntegrity(t *testing.T) {
	tbl := loadTestNexusArticleTable(t)
	seen := make(map[string]bool, len(tbl.Rows))
	for _, row := range tbl.Rows {
		t.Run(row.Nexus, func(t *testing.T) {
			if !validNexuses[row.Nexus] {
				t.Errorf("nexus %q not in the closed set", row.Nexus)
			}
			if seen[row.Nexus] {
				t.Errorf("nexus %q appears more than once", row.Nexus)
			}
			seen[row.Nexus] = true
			if row.LGPDArticle == "" {
				t.Error("lgpd_article is empty")
			}
			if row.GDPRArticle == "" {
				t.Error("gdpr_article is empty")
			}
		})
	}
	for nexus := range validNexuses {
		if !seen[nexus] {
			t.Errorf("nexus %q has no row in the article table", nexus)
		}
	}
}

// TestPrivacyCrosswalkCWESetMatchesNIST is the parity check the ticket itself requires: the set of
// CWEs the privacy crosswalk names (mapped or deliberately blank) must be exactly the set the NIST
// crosswalk names, since both crosswalks cover the same 81-CWE universe the technique catalogue
// cites -- independently deciding, per CWE, whether a mapping exists is expected (a CWE the NIST
// crosswalk maps can be privacy-blank and vice versa); the two crosswalks disagreeing about WHICH
// CWEs exist in that universe at all is not.
func TestPrivacyCrosswalkCWESetMatchesNIST(t *testing.T) {
	nistCW := loadTestCrosswalk(t)
	privacyCW := loadTestPrivacyCrosswalk(t)

	nistCWEs := make(map[string]bool, len(nistCW.Mappings))
	for _, link := range nistCW.Mappings {
		nistCWEs[link.CWE] = true
	}
	for cwe := range deliberatelyBlankCWEs {
		nistCWEs[cwe] = true
	}

	privacyCWEs := make(map[string]bool, len(privacyCW.Mappings))
	for _, link := range privacyCW.Mappings {
		privacyCWEs[link.CWE] = true
	}
	for cwe := range deliberatelyBlankPrivacyCWEs {
		privacyCWEs[cwe] = true
	}

	for cwe := range nistCWEs {
		if !privacyCWEs[cwe] {
			t.Errorf("%s is in the NIST crosswalk's own CWE set but not in the privacy crosswalk's (mapped or blank)", cwe)
		}
	}
	for cwe := range privacyCWEs {
		if !nistCWEs[cwe] {
			t.Errorf("%s is in the privacy crosswalk's own CWE set but not in the NIST crosswalk's (mapped or blank)", cwe)
		}
	}
}

// deliberatelyBlankPrivacyCWEs mirrors, byte for byte, cwe-lgpd-gdpr-nexus-1.0.yaml's own trailing
// comment: the 14 CWEs the DPO considered and left with no privacy nexus on purpose. Kept here, not
// in the YAML itself, the same "sem inflar com entradas vazias" reasoning deliberatelyBlankCWEs
// already follows for the NIST crosswalk.
var deliberatelyBlankPrivacyCWEs = map[string]bool{
	"CWE-367": true,
	"CWE-436": true, "CWE-441": true,
	"CWE-489": true,
	"CWE-601": true,
	"CWE-610": true,
	"CWE-693": true,
	"CWE-799": true, "CWE-837": true,
	"CWE-840": true, "CWE-841": true,
	"CWE-1021": true, "CWE-1022": true,
	"CWE-1236": true,
}

// TestPrivacyCrosswalkCoversEveryNISTCWE is deliberatelyBlankCWEs' own honesty check, adapted: every
// CWE deliberatelyBlankPrivacyCWEs names must NOT also be mapped in the crosswalk (pick one), the
// same self-consistency nist_test.go's own TestNISTCrosswalkCoversEveryTechniqueCWE checks first
// before it ever looks at the technique catalogue.
func TestPrivacyCrosswalkCoversEveryNISTCWE(t *testing.T) {
	cw := loadTestPrivacyCrosswalk(t)
	mapped := make(map[string]bool, len(cw.Mappings))
	for _, link := range cw.Mappings {
		mapped[link.CWE] = true
	}
	for cwe := range deliberatelyBlankPrivacyCWEs {
		if mapped[cwe] {
			t.Errorf("%s is both mapped in the crosswalk and listed as deliberately blank -- pick one", cwe)
		}
	}
}

func TestLGPDProvenance(t *testing.T) {
	cw := loadTestPrivacyCrosswalk(t)
	got := LGPDProvenance(cw)
	if got.CrosswalkVersion != cw.Version {
		t.Errorf("CrosswalkVersion = %q, want %q", got.CrosswalkVersion, cw.Version)
	}
	if got.LawReference != LawLGPD {
		t.Errorf("LawReference = %q, want %q", got.LawReference, LawLGPD)
	}
	if got.CWEVersion != cw.CWEVersion {
		t.Errorf("CWEVersion = %q, want %q", got.CWEVersion, cw.CWEVersion)
	}
}

func TestGDPRProvenance(t *testing.T) {
	cw := loadTestPrivacyCrosswalk(t)
	got := GDPRProvenance(cw)
	if got.CrosswalkVersion != cw.Version {
		t.Errorf("CrosswalkVersion = %q, want %q", got.CrosswalkVersion, cw.Version)
	}
	if got.LawReference != LawGDPR {
		t.Errorf("LawReference = %q, want %q", got.LawReference, LawGDPR)
	}
	if got.CWEVersion != cw.CWEVersion {
		t.Errorf("CWEVersion = %q, want %q", got.CWEVersion, cw.CWEVersion)
	}
}

func TestPrivacyReadingCaveatAndLimitationsAreNonEmpty(t *testing.T) {
	if PrivacyReadingCaveat == "" {
		t.Error("PrivacyReadingCaveat is empty")
	}
	if PrivacyCrosswalkLimitations == "" {
		t.Error("PrivacyCrosswalkLimitations is empty")
	}
	if PrivacyReadingCaveat == PrivacyCrosswalkLimitations {
		t.Error("PrivacyReadingCaveat and PrivacyCrosswalkLimitations must be two distinct texts")
	}
}
