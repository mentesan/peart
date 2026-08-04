package domain

import (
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
