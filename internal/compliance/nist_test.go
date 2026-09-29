// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import (
	"regexp"
	"testing"

	"github.com/mentesan/peart/internal/techniques"
)

// loadTestCrosswalk is every test's own shared entry point: LoadNISTCrosswalk's real, embedded file.
func loadTestCrosswalk(t *testing.T) NISTCrosswalk {
	t.Helper()
	cw, err := LoadNISTCrosswalk()
	if err != nil {
		t.Fatalf("LoadNISTCrosswalk: %v", err)
	}
	return cw
}

func TestLoadNISTCrosswalk(t *testing.T) {
	cw := loadTestCrosswalk(t)
	if cw.Version == "" {
		t.Error("Version is empty")
	}
	if cw.NISTRevision == "" {
		t.Error("NISTRevision is empty")
	}
	if cw.CWEVersion == "" {
		t.Error("CWEVersion is empty")
	}
	if len(cw.Mappings) == 0 {
		t.Error("Mappings is empty")
	}
}

// cweVersionPattern is a well-formed MITRE CWE release version's own shape: a major.minor pair of
// plain decimal numbers (4.20, 5.0), the same style CWE's own release notes use -- never a leading
// "v", never a third component.
var cweVersionPattern = regexp.MustCompile(`^\d+\.\d+$`)

// TestNISTCrosswalkHasWellFormedCWEVersion is task COMPLIANCE-PROVENANCE-LICENSE's own required
// proof that cwe_version is both present and well-formed in the real, embedded crosswalk -- the
// second of the two data-level fixes the task asks for (the first, buildNISTProvenance citing three
// axes rather than two, is proven in internal/report's own model_test.go).
func TestNISTCrosswalkHasWellFormedCWEVersion(t *testing.T) {
	cw := loadTestCrosswalk(t)
	if !cweVersionPattern.MatchString(cw.CWEVersion) {
		t.Errorf("CWEVersion = %q, want it to match %s", cw.CWEVersion, cweVersionPattern)
	}
	if cw.CWEVersion != "4.20" {
		t.Errorf("CWEVersion = %q, want the fixed %q task COMPLIANCE-PROVENANCE-LICENSE pins", cw.CWEVersion, "4.20")
	}
}

// cwePattern is the CWE id shape every link's own CWE must satisfy: "CWE-<digits>" (internal/
// techniques' own Mapping.ID convention, confirmed against every technique catalogue file).
// controlPattern is NISTControlIDPattern (nist.go): kept as its own name here rather than referenced
// inline everywhere below, purely so every other var/func in this file reads the same "pattern" name
// it always has.
var (
	cwePattern     = regexp.MustCompile(`^CWE-\d+$`)
	controlPattern = NISTControlIDPattern
)

// validRelations and validConfidences are the two closed sets a link's own Relation and Confidence
// must come from -- the crosswalk file's own header names both explicitly.
var (
	validRelations   = map[string]bool{"mitigates": true, "supports": true}
	validConfidences = map[string]bool{"high": true, "conditional": true}
)

// TestNISTCrosswalkIntegrity is table-driven over every link the real, embedded crosswalk carries:
// every cwe is a well-formed id, every control is a well-formed rev5 id, relation and confidence come
// from their own closed sets, and a conditional link always carries a condition -- a link the crosswalk
// itself calls conditional but gives no context for is not honestly reportable (report.go's own
// wording depends on Condition being there whenever Confidence says it must be).
//
// A CWE may span more than one link (CWE-295 does: IA-9/SC-23 at "mitigates", SC-8 at "supports" --
// NISTLink carries one Relation for the whole line, so two true relations for the same CWE need two
// lines). What must stay unique is (cwe, control): DeriveNISTControls unions links by CWE already, so
// the same control cited twice for the same CWE would just mean one silently shadows the other there,
// which is the real duplication this test guards against.
func TestNISTCrosswalkIntegrity(t *testing.T) {
	cw := loadTestCrosswalk(t)
	seenCWEControl := make(map[string]bool, len(cw.Mappings))
	for _, link := range cw.Mappings {
		t.Run(link.CWE, func(t *testing.T) {
			if !cwePattern.MatchString(link.CWE) {
				t.Errorf("cwe %q does not match %s", link.CWE, cwePattern)
			}
			if len(link.Controls) == 0 {
				t.Error("controls is empty")
			}
			for _, c := range link.Controls {
				if !controlPattern.MatchString(c) {
					t.Errorf("control %q does not match %s", c, controlPattern)
				}
				key := link.CWE + "|" + c
				if seenCWEControl[key] {
					t.Errorf("cwe %q maps to control %q more than once in the crosswalk", link.CWE, c)
				}
				seenCWEControl[key] = true
			}
			if !validRelations[link.Relation] {
				t.Errorf("relation = %q, want one of mitigates|supports", link.Relation)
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

// deliberatelyBlankCWEs mirrors, byte for byte, the crosswalk file's own trailing comment ("Deliberately
// blank"): the 24 CWEs the DPO considered and left unmapped on purpose. Kept here, not in the YAML
// itself, exactly as the file's own header says ("sem inflar com 24 entradas vazias") -- but a
// deliberate blank still has to be told apart from a CWE nobody has looked at yet, which is what
// TestNISTCrosswalkCoversEveryTechniqueCWE below uses this list for.
var deliberatelyBlankCWEs = map[string]bool{
	"CWE-200": true, "CWE-201": true,
	"CWE-203": true, "CWE-204": true,
	"CWE-352": true,
	"CWE-362": true, "CWE-367": true,
	"CWE-436": true, "CWE-441": true,
	"CWE-444": true,
	"CWE-524": true, "CWE-525": true,
	"CWE-610": true, "CWE-668": true,
	"CWE-693": true,
	"CWE-799": true,
	"CWE-829": true, "CWE-837": true, "CWE-840": true, "CWE-841": true,
	"CWE-942":  true,
	"CWE-1004": true,
	"CWE-1021": true, "CWE-1022": true,
}

// TestNISTCrosswalkCoversEveryTechniqueCWE is the honesty check task COMPLIANCE-NIST-SLICE's own
// coverage principle asks for, the other direction from TestNISTCrosswalkIntegrity: every CWE a real
// technique in catalogs/techniques actually cites is either mapped in the crosswalk or named in
// deliberatelyBlankCWEs above -- never silently absent from both, which would read as "considered and
// found nothing" when it was really just never looked at. Catches the mutation case the ticket itself
// names: remove a CWE's own link from the crosswalk without also either restoring it or adding it to
// deliberatelyBlankCWEs, and this fails, naming exactly the CWE that fell through the gap.
func TestNISTCrosswalkCoversEveryTechniqueCWE(t *testing.T) {
	cw := loadTestCrosswalk(t)
	mapped := make(map[string]bool, len(cw.Mappings))
	for _, link := range cw.Mappings {
		mapped[link.CWE] = true
	}

	for cwe := range deliberatelyBlankCWEs {
		if mapped[cwe] {
			t.Errorf("%s is both mapped in the crosswalk and listed as deliberately blank -- pick one", cwe)
		}
	}

	files, err := techniques.Load()
	if err != nil {
		t.Fatalf("techniques.Load: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("techniques.Load returned no files")
	}

	seen := make(map[string]bool)
	for _, f := range files {
		for _, tc := range f.Techniques {
			for _, m := range tc.Mappings {
				if m.Framework != "CWE" {
					continue
				}
				if seen[m.ID] {
					continue
				}
				seen[m.ID] = true
				if !mapped[m.ID] && !deliberatelyBlankCWEs[m.ID] {
					t.Errorf(
						"%s (technique %s) is neither mapped in the crosswalk nor listed as deliberately blank",
						m.ID, tc.ID,
					)
				}
			}
		}
	}
}

// TestDeriveNISTControls covers the derivation table-driven, against a small, hand-built crosswalk
// rather than the real embedded one: a real crosswalk's own content is TestNISTCrosswalkIntegrity's
// job, this is the pure union/dedup/strongest-wins logic's.
func TestDeriveNISTControls(t *testing.T) {
	cw := NISTCrosswalk{
		Version: "test", NISTRevision: "5",
		Mappings: []NISTLink{
			{CWE: "CWE-89", Controls: []string{"SI-10(6)"}, Relation: "mitigates", Confidence: "high", Justification: "sqli"},
			{CWE: "CWE-79", Controls: []string{"SI-10(6)"}, Relation: "mitigates", Confidence: "high", Justification: "xss"},
			{
				CWE: "CWE-22", Controls: []string{"AC-3", "SI-10"}, Relation: "mitigates", Confidence: "high",
				Justification: "path",
			},
			{
				CWE: "CWE-327", Controls: []string{"SC-13"}, Relation: "mitigates", Confidence: "conditional",
				Condition: "when encryption serves a security purpose", Justification: "weak crypto",
			},
			{
				CWE: "CWE-345", Controls: []string{"SI-7"}, Relation: "supports", Confidence: "conditional",
				Condition: "when authenticity protects stored data", Justification: "data authenticity",
			},
		},
	}

	tests := []struct {
		name string
		cwes []string
		want []DerivedControl
	}{
		{
			name: "a single CWE mapped to multiple controls derives both",
			cwes: []string{"CWE-22"},
			want: []DerivedControl{
				{ControlID: "AC-3", Relation: "mitigates", Confidence: "high", Justification: "path"},
				{ControlID: "SI-10", Relation: "mitigates", Confidence: "high", Justification: "path"},
			},
		},
		{
			name: "two CWEs mapping to the same control union without duplicating it",
			cwes: []string{"CWE-89", "CWE-79"},
			want: []DerivedControl{
				{ControlID: "SI-10(6)", Relation: "mitigates", Confidence: "high", Justification: "sqli"},
			},
		},
		{
			name: "a repeated CWE in the input still derives its controls once",
			cwes: []string{"CWE-89", "CWE-89"},
			want: []DerivedControl{
				{ControlID: "SI-10(6)", Relation: "mitigates", Confidence: "high", Justification: "sqli"},
			},
		},
		{
			name: "a CWE outside the crosswalk derives nothing",
			cwes: []string{"CWE-9999"},
			want: nil,
		},
		{
			name: "no CWEs at all derives nothing",
			cwes: nil,
			want: nil,
		},
		{
			name: "a conditional link is preserved with its own condition",
			cwes: []string{"CWE-327"},
			want: []DerivedControl{
				{
					ControlID: "SC-13", Relation: "mitigates", Confidence: "conditional",
					Condition: "when encryption serves a security purpose", Justification: "weak crypto",
				},
			},
		},
		{
			name: "a supports/conditional link is preserved as such, never upgraded",
			cwes: []string{"CWE-345"},
			want: []DerivedControl{
				{
					ControlID: "SI-7", Relation: "supports", Confidence: "conditional",
					Condition: "when authenticity protects stored data", Justification: "data authenticity",
				},
			},
		},
		{
			name: "a finding with two techniques' worth of CWEs unions across all of them",
			cwes: []string{"CWE-89", "CWE-22", "CWE-345"},
			want: []DerivedControl{
				{ControlID: "AC-3", Relation: "mitigates", Confidence: "high", Justification: "path"},
				{ControlID: "SI-10", Relation: "mitigates", Confidence: "high", Justification: "path"},
				{ControlID: "SI-10(6)", Relation: "mitigates", Confidence: "high", Justification: "sqli"},
				{ControlID: "SI-7", Relation: "supports", Confidence: "conditional",
					Condition: "when authenticity protects stored data", Justification: "data authenticity"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DeriveNISTControls(cw, tt.cwes)
			assertControlsEqual(t, got, tt.want)
		})
	}
}

// TestDeriveNISTControlsStrongestLinkWins is its own test, not folded into the table above: it needs
// two links for the SAME control that disagree, which the shared fixture above never has, so building
// it inline keeps the table above free of a crosswalk shape no other case needs.
func TestDeriveNISTControlsStrongestLinkWins(t *testing.T) {
	cw := NISTCrosswalk{
		Version: "test", NISTRevision: "5",
		Mappings: []NISTLink{
			{
				CWE: "CWE-1", Controls: []string{"AC-3"}, Relation: "supports", Confidence: "conditional",
				Condition: "weak path", Justification: "weak",
			},
			{CWE: "CWE-2", Controls: []string{"AC-3"}, Relation: "mitigates", Confidence: "high", Justification: "strong"},
		},
	}
	got := DeriveNISTControls(cw, []string{"CWE-1", "CWE-2"})
	want := []DerivedControl{
		{ControlID: "AC-3", Relation: "mitigates", Confidence: "high", Justification: "strong"},
	}
	assertControlsEqual(t, got, want)
}

func assertControlsEqual(t *testing.T, got, want []DerivedControl) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("DeriveNISTControls returned %d controls, want %d\ngot:  %+v\nwant: %+v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("control %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
