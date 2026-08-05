package domain

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func sampleSnapshot() FindingSnapshot {
	vector := "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"
	score := 9.8
	due := "2026-09-01"
	adjusted := SeverityHigh

	return FindingSnapshot{
		DisplayID:            "2026-014-01",
		AssetID:              "asset-1",
		Title:                "Injeção de SQL no parâmetro de busca",
		Class:                FindingClassVulnerability,
		Severity:             SeverityCritical,
		SeverityAdjusted:     &adjusted,
		SeverityAdjustReason: "Controle compensatório: WAF em bloqueio ativo.",
		CVSSVector:           &vector,
		CVSSScore:            &score,
		ExecutiveSummary:     "O parâmetro de busca não é vinculado, permitindo leitura de dados de outros clientes.",
		TechnicalDescription: "O endpoint /search?q= concatena o parâmetro diretamente na query.",
		Recommendation:       "Usar parâmetros vinculados em toda consulta.",
		DefenseNote:          "",
		DeepeningImpact:      "Acesso de leitura a todo o banco via UNION SELECT.",
		ChainNote:            "",
		RemediationDueOn:     &due,
		Mappings: []FindingMapping{
			{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
			{Taxonomy: "owasp", Code: "A03:2021", Label: "Injection"},
		},
	}
}

// TestCanonicalIsStableUnderMappingReorder is the property the task exists to prove: reordering
// fields in the input structure must not change the hash. The struct's own fields cannot be
// reordered at runtime, since a Go struct literal with named fields is order independent by
// construction; the one place order genuinely varies at runtime is the Mappings slice, which a
// database query without an explicit ORDER BY is not guaranteed to return in the same order twice.
func TestCanonicalIsStableUnderMappingReorder(t *testing.T) {
	a := sampleSnapshot()

	b := sampleSnapshot()
	b.Mappings = []FindingMapping{
		{Taxonomy: "owasp", Code: "A03:2021", Label: "Injection"},
		{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
	}

	hashA, err := a.Hash()
	if err != nil {
		t.Fatalf("a.Hash(): %v", err)
	}
	hashB, err := b.Hash()
	if err != nil {
		t.Fatalf("b.Hash(): %v", err)
	}
	if hashA != hashB {
		t.Errorf("hash changed when only Mappings order changed: %s != %s", hashA, hashB)
	}
}

// TestCanonicalIsStableAcrossRepeatedCalls guards against any source of nondeterminism sneaking
// in later, such as a map that replaces the Mappings slice.
func TestCanonicalIsStableAcrossRepeatedCalls(t *testing.T) {
	s := sampleSnapshot()
	first, err := s.Canonical()
	if err != nil {
		t.Fatalf("Canonical(): %v", err)
	}
	for i := 0; i < 20; i++ {
		again, err := s.Canonical()
		if err != nil {
			t.Fatalf("Canonical() call %d: %v", i, err)
		}
		if string(again) != string(first) {
			t.Fatalf("call %d produced different bytes than the first call", i)
		}
	}
}

// TestHashChangesOnOneCharacter is the other half of the task's requirement: a single changed
// character in content must change the hash.
func TestHashChangesOnOneCharacter(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()
	b.TechnicalDescription = strings.Replace(b.TechnicalDescription, "endpoint", "endpont", 1)

	if a.TechnicalDescription == b.TechnicalDescription {
		t.Fatal("test setup is broken: the two descriptions are identical")
	}

	hashA, err := a.Hash()
	if err != nil {
		t.Fatalf("a.Hash(): %v", err)
	}
	hashB, err := b.Hash()
	if err != nil {
		t.Fatalf("b.Hash(): %v", err)
	}
	if hashA == hashB {
		t.Error("hash did not change after a one character content edit")
	}
}

// TestHashChangesWhenOptionalFieldsAreSet proves the nil-able fields are actually part of what
// gets hashed, not silently dropped by the encoder. A snapshot with SeverityAdjusted, CVSS or
// RemediationDueOn newly set must hash differently from one where they are nil.
func TestHashChangesWhenOptionalFieldsAreSet(t *testing.T) {
	bare := FindingSnapshot{
		DisplayID: "2026-014-02",
		AssetID:   "asset-1",
		Title:     "Cabeçalhos de segurança ausentes",
		Class:     FindingClassObservation,
		Severity:  SeverityLow,
	}
	bareHash, err := bare.Hash()
	if err != nil {
		t.Fatalf("bare.Hash(): %v", err)
	}

	adjusted := SeverityMedium
	withAdjustment := bare
	withAdjustment.SeverityAdjusted = &adjusted
	withAdjustment.SeverityAdjustReason = "Aceito com controle compensatório."
	adjustedHash, err := withAdjustment.Hash()
	if err != nil {
		t.Fatalf("withAdjustment.Hash(): %v", err)
	}
	if bareHash == adjustedHash {
		t.Error("setting SeverityAdjusted did not change the hash")
	}

	due := "2026-10-01"
	withDueDate := bare
	withDueDate.RemediationDueOn = &due
	dueHash, err := withDueDate.Hash()
	if err != nil {
		t.Fatalf("withDueDate.Hash(): %v", err)
	}
	if bareHash == dueHash {
		t.Error("setting RemediationDueOn did not change the hash")
	}
}

// TestCanonicalDoesNotHTMLEscapeContent asserts SetEscapeHTML(false) is actually in effect: a
// payload documenting a stored XSS vector must survive as literal text in the canonical bytes, the
// same corollary docs/security.md section 4.1 applies everywhere else in this system, not encoded
// away as <script>.
func TestCanonicalDoesNotHTMLEscapeContent(t *testing.T) {
	s := sampleSnapshot()
	s.TechnicalDescription = "Payload observado: <script>alert(1)</script>"

	canonical, err := s.Canonical()
	if err != nil {
		t.Fatalf("Canonical(): %v", err)
	}
	if !strings.Contains(string(canonical), "<script>alert(1)</script>") {
		t.Errorf("payload was HTML-escaped in the canonical snapshot: %s", canonical)
	}
}

// TestFindingSnapshotHasNoInternalOnlyField is a mechanical check for the requirement the task
// states in the strongest terms: if an internal_only field enters this struct, it leaks to the
// portal. Reflection over the field names catches the mistake at test time instead of relying on
// every future edit remembering the type comment.
func TestFindingSnapshotHasNoInternalOnlyField(t *testing.T) {
	forbidden := []string{
		"ExploitationSteps",
		"ReproductionChecklist",
		"ObjectionDraft",
		"PresentationNotes",
		"OriginTestCase",
		"LibraryItem",
		"VerificationStatus",
		"Disposition",
		"Retest",
		"SeverityAdjustedBy",
		"SeverityAdjustedAt",
	}

	typ := reflect.TypeOf(FindingSnapshot{})
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		for _, bad := range forbidden {
			if strings.Contains(name, bad) {
				t.Errorf("FindingSnapshot.%s looks internal_only (matches %q); "+
					"see the exclusion list in this type's doc comment and docs/prd.md section 4.2",
					name, bad)
			}
		}
	}
}

// TestFindingSnapshotFieldsAllHaveJSONTags is what makes jsonFieldName's panic path
// unreachable in practice: every field of the struct is checked mechanically, once, here, rather
// than trusted by inspection.
func TestFindingSnapshotFieldsAllHaveJSONTags(t *testing.T) {
	typ := reflect.TypeOf(FindingSnapshot{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := field.Tag.Get("json")
		if tag == "" {
			t.Errorf("FindingSnapshot.%s has no json tag", field.Name)
		}
	}
}

func TestDiffNoChanges(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()

	got := Diff(a, b)
	if len(got) != 0 {
		t.Errorf("Diff on two identical snapshots = %v, want none", got)
	}
}

func TestDiffFieldChanged(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()
	b.Recommendation = "Usar ORM com parâmetros vinculados em toda consulta, sem exceção."

	got := Diff(a, b)
	want := []string{"recommendation"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() = %v, want %v", got, want)
	}
}

func TestDiffFieldEmptied(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()
	b.DeepeningImpact = ""

	got := Diff(a, b)
	want := []string{"deepening_impact"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() = %v, want %v", got, want)
	}
}

func TestDiffFieldFilledForTheFirstTime(t *testing.T) {
	a := sampleSnapshot()
	a.DefenseNote = ""
	b := sampleSnapshot()
	b.DefenseNote = "O time de desenvolvimento contesta a severidade, alegando WAF em produção."

	got := Diff(a, b)
	want := []string{"defense_note"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() = %v, want %v", got, want)
	}
}

// TestDiffFieldFilledForTheFirstTimePointer covers the other shape "filled for the first time"
// takes in this struct: a pointer field going from nil to set, not a string going from "" to
// something. The two are different zero values in Go and worth proving separately.
func TestDiffFieldFilledForTheFirstTimePointer(t *testing.T) {
	a := sampleSnapshot()
	a.SeverityAdjusted = nil
	a.SeverityAdjustReason = ""
	b := sampleSnapshot()
	adjusted := SeverityMedium
	b.SeverityAdjusted = &adjusted
	b.SeverityAdjustReason = "Aceito com controle compensatório."

	got := Diff(a, b)
	want := []string{"severity_adjust_reason", "severity_adjusted"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() = %v, want %v", got, want)
	}
}

func TestDiffMultipleFieldsSortedAlphabetically(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()
	b.Title = "Injeção de SQL cega no parâmetro de busca"
	b.Severity = SeverityHigh
	b.AssetID = "asset-2"

	got := Diff(a, b)
	want := []string{"asset_id", "severity", "title"} // alphabetical, not edit order
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() = %v, want %v (sorted alphabetically)", got, want)
	}
}

// TestDiffIgnoresMappingOrderOnly matches the same rule Canonical follows: two snapshots whose
// Mappings list the same taxonomy entries in a different order describe the same content, because
// a database query without an explicit ORDER BY is not guaranteed to return rows the same way
// twice, and that is not a content change a pentester made.
func TestDiffIgnoresMappingOrderOnly(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()
	b.Mappings = []FindingMapping{
		{Taxonomy: "owasp", Code: "A03:2021", Label: "Injection"},
		{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
	}

	got := Diff(a, b)
	if len(got) != 0 {
		t.Errorf("Diff() = %v, want none: only Mappings order differs", got)
	}
}

// TestDiffDetectsMappingContentChange is the counterpart to the order-only test: an actual
// addition to Mappings must be reported, under the field name "mappings", not one entry per tag.
func TestDiffDetectsMappingContentChange(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()
	b.Mappings = append(append([]FindingMapping(nil), a.Mappings...),
		FindingMapping{Taxonomy: "capec", Code: "CAPEC-66", Label: "SQL Injection"})

	got := Diff(a, b)
	want := []string{"mappings"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() = %v, want %v", got, want)
	}
}

// TestDiffUsesAPIContractNamesNotGoFieldNames is the requirement stated in the task's own words:
// the names returned are the ones api/openapi.yaml's Finding schema uses, because that is the
// contract the interface renders, not this package's Go identifiers or the database's column
// names, which happen to agree here except in casing and are not the reason these strings exist.
func TestDiffUsesAPIContractNamesNotGoFieldNames(t *testing.T) {
	a := sampleSnapshot()
	b := sampleSnapshot()
	vector := "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:L/A:L"
	b.CVSSVector = &vector

	got := Diff(a, b)
	want := []string{"cvss_vector"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() = %v, want %v (the api/openapi.yaml field name, not \"CVSSVector\")",
			got, want)
	}
}

func TestValidateAcceptsACompleteSnapshot(t *testing.T) {
	if err := sampleSnapshot().Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil for a complete snapshot", err)
	}
}

// TestValidateRejectsEachEmptyRequiredField is table-driven because docs/prd.md section 4.2 names
// four Obrigatório fields that are not already guaranteed non-empty by a schema constraint, and
// each has to be checked, not just the first one a naive implementation might stop at.
func TestValidateRejectsEachEmptyRequiredField(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(s *FindingSnapshot)
		want   string
	}{
		{"empty title", func(s *FindingSnapshot) { s.Title = "" }, "title"},
		{"empty executive summary", func(s *FindingSnapshot) { s.ExecutiveSummary = "" }, "executive_summary"},
		{"empty technical description", func(s *FindingSnapshot) { s.TechnicalDescription = "" }, "technical_description"},
		{"empty recommendation", func(s *FindingSnapshot) { s.Recommendation = "" }, "recommendation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sampleSnapshot()
			tt.mutate(&s)

			err := s.Validate()
			if !errors.Is(err, ErrIncompleteSnapshot) {
				t.Fatalf("Validate() = %v, want it to wrap ErrIncompleteSnapshot", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Validate() = %q, want it to name %q", err, tt.want)
			}
		})
	}
}

// TestValidateReportsEveryMissingFieldAtOnce checks the error names all four fields together when
// all four are empty, not just the first one found, so a pentester sees the whole list in one pass
// instead of fixing one field at a time and re-submitting.
func TestValidateReportsEveryMissingFieldAtOnce(t *testing.T) {
	s := sampleSnapshot()
	s.Title = ""
	s.ExecutiveSummary = ""
	s.TechnicalDescription = ""
	s.Recommendation = ""

	err := s.Validate()
	if !errors.Is(err, ErrIncompleteSnapshot) {
		t.Fatalf("Validate() = %v, want it to wrap ErrIncompleteSnapshot", err)
	}
	for _, field := range []string{"title", "executive_summary", "technical_description", "recommendation"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("Validate() = %q, want it to name %q", err, field)
		}
	}
}
