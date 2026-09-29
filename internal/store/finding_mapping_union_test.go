// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// unionTestTitles stands in for the bundled catalogue index without reading the real catalogues: the
// point of these cases is the normalization and dedup rules, not whether ASVS 5.0.0 really carries a
// given code. One real resolution and one deliberate miss is enough to exercise both fallbacks.
var unionTestTitles = mappingTitleIndex{
	"ASVS": {"V1.2.1": "Verify that a unique application account is used"},
	"WSTG": {"WSTG-INPV-02": "Testing for Stored Cross Site Scripting"},
}

func TestNormalizeTechniqueMapping(t *testing.T) {
	tests := []struct {
		name string
		in   TechniqueMapping
		want domain.FindingMapping
	}{
		{
			name: "CWE keeps its code and taxonomy",
			in:   TechniqueMapping{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
			want: domain.FindingMapping{Taxonomy: "cwe", Code: "CWE-79", Label: "Cross-site Scripting"},
		},
		{
			name: "CWE with no stored title falls back to the code",
			in:   TechniqueMapping{Framework: "CWE", Code: "CWE-89"},
			want: domain.FindingMapping{Taxonomy: "cwe", Code: "CWE-89", Label: "CWE-89"},
		},
		{
			name: "ASVS gains the framework prefix its bare code lacks",
			in:   TechniqueMapping{Framework: "ASVS", Code: "V1.2.1", Version: "5.0.0"},
			want: domain.FindingMapping{
				Taxonomy: "owasp", Code: "ASVS V1.2.1",
				Label: "Verify that a unique application account is used",
			},
		},
		{
			name: "WSTG already carries its prefix and is left alone",
			in:   TechniqueMapping{Framework: "WSTG", Code: "WSTG-INPV-02", Version: "4.2"},
			want: domain.FindingMapping{
				Taxonomy: "owasp", Code: "WSTG-INPV-02",
				Label: "Testing for Stored Cross Site Scripting",
			},
		},
		{
			name: "prefix comparison ignores case, so no doubled prefix",
			in:   TechniqueMapping{Framework: "WSTG", Code: "wstg-athn-01", Title: "Lowercase in the wild"},
			want: domain.FindingMapping{Taxonomy: "owasp", Code: "wstg-athn-01", Label: "Lowercase in the wild"},
		},
		{
			name: "APISEC is OWASP too, and gets the same treatment",
			in:   TechniqueMapping{Framework: "APISEC", Code: "API1:2023", Title: "Broken Object Level Authorization"},
			want: domain.FindingMapping{
				Taxonomy: "owasp", Code: "APISEC API1:2023", Label: "Broken Object Level Authorization",
			},
		},
		{
			name: "a catalogue miss falls back to the stored title, not straight to the code",
			in:   TechniqueMapping{Framework: "ASVS", Code: "V99.9.9", Title: "Stored title for an unlisted code"},
			want: domain.FindingMapping{
				Taxonomy: "owasp", Code: "ASVS V99.9.9", Label: "Stored title for an unlisted code",
			},
		},
		{
			name: "no catalogue entry and no stored title leaves the code as the label",
			in:   TechniqueMapping{Framework: "ASVS", Code: "V98.7.6"},
			want: domain.FindingMapping{Taxonomy: "owasp", Code: "ASVS V98.7.6", Label: "ASVS V98.7.6"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeTechniqueMapping(tc.in, unionTestTitles)
			if got != tc.want {
				t.Errorf("normalizeTechniqueMapping(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestUnionFindingMappings(t *testing.T) {
	tests := []struct {
		name      string
		curated   []domain.FindingMapping
		inherited []TechniqueMapping
		excluded  []MappingKey
		want      []domain.FindingMapping
	}{
		{
			name: "a finding with nothing of its own inherits the technique's whole set",
			inherited: []TechniqueMapping{
				{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
				{Framework: "ASVS", Code: "V1.2.1", Version: "5.0.0"},
				{Framework: "WSTG", Code: "WSTG-INPV-02", Version: "4.2"},
			},
			want: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-79", Label: "Cross-site Scripting"},
				{Taxonomy: "owasp", Code: "ASVS V1.2.1", Label: "Verify that a unique application account is used"},
				{Taxonomy: "owasp", Code: "WSTG-INPV-02", Label: "Testing for Stored Cross Site Scripting"},
			},
		},
		{
			name:    "curated survives on its own when no technique is linked",
			curated: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-20", Label: "Improper Input Validation"}},
			want:    []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-20", Label: "Improper Input Validation"}},
		},
		{
			name:    "curated wins the tie and keeps its own wording",
			curated: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-79", Label: "XSS refletido no campo de busca"}},
			inherited: []TechniqueMapping{
				{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
			},
			want: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-79", Label: "XSS refletido no campo de busca"}},
		},
		{
			name: "two techniques mapping to the same CWE yield one entry",
			inherited: []TechniqueMapping{
				{Framework: "CWE", Code: "CWE-89", Title: "SQL Injection"},
				{Framework: "CWE", Code: "CWE-89", Title: "SQL Injection"},
				{Framework: "WSTG", Code: "WSTG-INPV-05", Title: "Testing for SQL Injection"},
			},
			want: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
				{Taxonomy: "owasp", Code: "WSTG-INPV-05", Label: "Testing for SQL Injection"},
			},
		},
		{
			name: "dedup happens after normalization, so a bare ASVS code matches a curated prefixed one",
			curated: []domain.FindingMapping{
				{Taxonomy: "owasp", Code: "ASVS V1.2.1", Label: "Curada pelo pentester"},
			},
			inherited: []TechniqueMapping{{Framework: "ASVS", Code: "V1.2.1", Version: "5.0.0"}},
			want: []domain.FindingMapping{
				{Taxonomy: "owasp", Code: "ASVS V1.2.1", Label: "Curada pelo pentester"},
			},
		},
		{
			name:      "a technique with no mappings contributes nothing",
			curated:   []domain.FindingMapping{{Taxonomy: "other", Code: "INT-1", Label: "Interna"}},
			inherited: nil,
			want:      []domain.FindingMapping{{Taxonomy: "other", Code: "INT-1", Label: "Interna"}},
		},
		{
			name: "a curated set with its own duplicate still yields one entry",
			curated: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-20", Label: "Primeira"},
				{Taxonomy: "cwe", Code: "CWE-20", Label: "Segunda, ignorada"},
			},
			want: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-20", Label: "Primeira"}},
		},
		{
			name: "an exclusion filters the inherited code it names",
			inherited: []TechniqueMapping{
				{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
				{Framework: "WSTG", Code: "WSTG-INPV-02", Version: "4.2"},
			},
			excluded: []MappingKey{{Taxonomy: "cwe", Code: "CWE-79"}},
			want: []domain.FindingMapping{
				{Taxonomy: "owasp", Code: "WSTG-INPV-02", Label: "Testing for Stored Cross Site Scripting"},
			},
		},
		{
			name: "curated beats excluded: a code written by hand stays",
			curated: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-200", Label: "Exposição de dados do painel"},
			},
			inherited: []TechniqueMapping{{Framework: "CWE", Code: "CWE-200", Title: "Information Exposure"}},
			excluded:  []MappingKey{{Taxonomy: "cwe", Code: "CWE-200"}},
			want: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-200", Label: "Exposição de dados do painel"},
			},
		},
		{
			name:      "excluding a code nobody inherits is inert, never an error",
			inherited: []TechniqueMapping{{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"}},
			// The row outlives the link that made it relevant: a technique unlinked and linked again
			// has to find its exclusion still standing, so nothing prunes these.
			excluded: []MappingKey{{Taxonomy: "cwe", Code: "CWE-352"}, {Taxonomy: "owasp", Code: "ASVS V9.9.9"}},
			want: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-79", Label: "Cross-site Scripting"},
			},
		},
		{
			name: "one exclusion covers a code two techniques both map",
			inherited: []TechniqueMapping{
				{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
				{Framework: "ASVS", Code: "V1.2.1", Version: "5.0.0"},
				{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
			},
			excluded: []MappingKey{{Taxonomy: "cwe", Code: "CWE-79"}},
			want: []domain.FindingMapping{
				{Taxonomy: "owasp", Code: "ASVS V1.2.1", Label: "Verify that a unique application account is used"},
			},
		},
		{
			name: "nothing at all yields nothing",
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := unionFindingMappings(tc.curated, tc.inherited, tc.excluded, unionTestTitles)
			if len(got) != len(tc.want) {
				t.Fatalf("union = %+v (%d entries), want %+v (%d)", got, len(got), tc.want, len(tc.want))
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("union[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestUnionDoesNotDependOnItsOwnOrderForTheHash is the assertion behind unionFindingMappings' own
// refusal to sort: the content hash comes from domain.FindingSnapshot.Canonical, which sorts before
// encoding, so two unions carrying the same set in different orders are the same revision. Were that
// not true, adding a sort here would be required rather than redundant -- and there would be two
// places deciding the order, which is the thing being avoided.
func TestUnionDoesNotDependOnItsOwnOrderForTheHash(t *testing.T) {
	inherited := []TechniqueMapping{
		{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
		{Framework: "ASVS", Code: "V1.2.1", Version: "5.0.0"},
		{Framework: "WSTG", Code: "WSTG-INPV-02", Version: "4.2"},
	}
	reversed := []TechniqueMapping{inherited[2], inherited[1], inherited[0]}

	forward := domain.FindingSnapshot{
		DisplayID: "F-001", AssetID: "a", Title: "t", Class: "vulnerability", Severity: "high",
		Mappings: unionFindingMappings(nil, inherited, nil, unionTestTitles),
	}
	backward := forward
	backward.Mappings = unionFindingMappings(nil, reversed, nil, unionTestTitles)

	forwardHash, err := forward.Hash()
	if err != nil {
		t.Fatalf("hash forward: %v", err)
	}
	backwardHash, err := backward.Hash()
	if err != nil {
		t.Fatalf("hash backward: %v", err)
	}
	if forwardHash != backwardHash {
		t.Errorf("hash depends on the order the union was built in: %s vs %s", forwardHash, backwardHash)
	}
}

// TestEmptyUnionHashesLikeNoMappingsAtAll guards a migration hazard rather than a feature. A finding
// with no mappings and no techniques published a nil Mappings before this change and must go on
// hashing the same afterwards -- if it did not, every such finding would produce a spurious new
// revision on its next republish, with nothing about its content actually changed.
func TestEmptyUnionHashesLikeNoMappingsAtAll(t *testing.T) {
	base := domain.FindingSnapshot{
		DisplayID: "F-001", AssetID: "a", Title: "t", Class: "vulnerability", Severity: "high",
	}
	nilHash, err := base.Hash()
	if err != nil {
		t.Fatalf("hash with nil mappings: %v", err)
	}

	withEmpty := base
	withEmpty.Mappings = unionFindingMappings(nil, nil, nil, unionTestTitles)
	emptyHash, err := withEmpty.Hash()
	if err != nil {
		t.Fatalf("hash with the empty union: %v", err)
	}
	if nilHash != emptyHash {
		t.Errorf("an empty union hashes differently from no mappings at all (%s vs %s): every finding with "+
			"neither curated mappings nor techniques would get a spurious revision on its next republish",
			emptyHash, nilHash)
	}
}

// TestInheritedTechniqueMappingsReadsLinkedTechniquesOnly proves the query half: the rows come from
// the techniques this finding links, in link order, and a technique linked to some other finding
// contributes nothing.
func TestInheritedTechniqueMappingsReadsLinkedTechniquesOnly(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	got, err := inheritedTechniqueMappings(ctx, fx.s.db, fx.findingID)
	if err != nil {
		t.Fatalf("inheritedTechniqueMappings: %v", err)
	}

	var codes []string
	for _, m := range got {
		codes = append(codes, m.Framework+" "+m.Code)
	}
	want := []string{"ASVS V1.2.1", "CWE CWE-79", "WSTG WSTG-INPV-02"}
	if len(codes) != len(want) {
		t.Fatalf("inherited mappings = %v, want %v", codes, want)
	}
	for i := range want {
		if codes[i] != want[i] {
			t.Errorf("inherited[%d] = %q, want %q", i, codes[i], want[i])
		}
	}

	other, err := inheritedTechniqueMappings(ctx, fx.s.db, fx.unlinkedFindingID)
	if err != nil {
		t.Fatalf("inheritedTechniqueMappings for the unlinked finding: %v", err)
	}
	if len(other) != 0 {
		t.Errorf("a finding with no linked technique inherited %d mapping(s): %+v", len(other), other)
	}
}

// mappingUnionFixture is a finding created from a technique whose mappings this test wrote itself,
// plus a second finding in the same engagement with no technique linked at all. The technique's
// mappings are replaced rather than taken from the bundled methodology so these tests assert against
// codes they chose, and do not start failing when a catalogue is updated for unrelated reasons.
type mappingUnionFixture struct {
	s                 *Store
	engagementID      string
	assetID           string
	userID            string
	techniqueID       string
	findingID         string
	unlinkedFindingID string
}

func newMappingUnionFixture(t *testing.T) mappingUnionFixture {
	t.Helper()
	ctx := context.Background()
	base := setupFindingFromTechniqueFixture(t)

	if err := base.s.ReplaceTechniqueMappings(ctx, base.techniqueID, []TechniqueMapping{
		{Framework: "CWE", Code: "CWE-79", Title: "Cross-site Scripting"},
		{Framework: "ASVS", Code: "V1.2.1", Version: "5.0.0"},
		{Framework: "WSTG", Code: "WSTG-INPV-02", Version: "4.2"},
	}); err != nil {
		t.Fatalf("ReplaceTechniqueMappings: %v", err)
	}

	// Publish validates that the client-facing prose is present, so the fixture fills it: this test is
	// about mappings, and a finding that cannot be published would prove nothing about them.
	findingID, err := base.s.CreateFindingFromTechnique(ctx, base.engagementID, base.assetID, base.stepID,
		base.techniqueID, FindingInput{
			Title: "Achado nascido da técnica", Severity: domain.SeverityHigh,
			ExecutiveSummary:     "Resumo executivo.",
			TechnicalDescription: "Descrição técnica.",
			Recommendation:       "Recomendação.",
		}, &base.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}

	unlinked := mustCreateFinding(t, base.s, base.engagementID, base.assetID)

	return mappingUnionFixture{
		s: base.s, engagementID: base.engagementID, assetID: base.assetID, userID: base.userID,
		techniqueID: base.techniqueID, findingID: findingID, unlinkedFindingID: unlinked.ID,
	}
}

// TestPublishFreezesTheUnionOfCuratedAndInheritedMappings is the end-to-end proof of what this task
// is for: a finding created from a technique carries no mappings of its own, and used to publish with
// no classification at all while the editor showed the technique's ASVS, WSTG and CWE on screen. The
// published snapshot must now carry them, normalized.
func TestPublishFreezesTheUnionOfCuratedAndInheritedMappings(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	// The premise: a finding created from a technique has no mappings of its own. If that ever stops
	// being true, this test stops proving that the inherited half reaches the snapshot.
	var own int
	if err := fx.s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM finding_mapping WHERE finding_id = ?`, fx.findingID,
	).Scan(&own); err != nil {
		t.Fatalf("count the finding's own mappings: %v", err)
	}
	if own != 0 {
		t.Fatalf("the finding starts with %d mapping(s) of its own: this test no longer isolates the "+
			"inherited half it is about", own)
	}

	res, err := fx.s.Publish(ctx, fx.engagementID, fx.findingID, "", &fx.userID)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if !res.Created {
		t.Fatal("Publish created no revision")
	}

	got := map[string]string{}
	for _, m := range res.Revision.Snapshot.Mappings {
		got[m.Taxonomy+" "+m.Code] = m.Label
	}
	for _, want := range []string{"cwe CWE-79", "owasp ASVS V1.2.1", "owasp WSTG-INPV-02"} {
		if _, ok := got[want]; !ok {
			t.Errorf("published snapshot has no %q; it carries %v", want, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("published snapshot carries %d mappings (%v), want exactly the technique's three", len(got), got)
	}
}

// TestPublishLetsCuratedMappingsWinOverInherited pins the precedence at the level that actually
// reaches the client: the pentester's own wording for a code the technique also maps is what gets
// frozen, and the inherited one does not appear a second time.
func TestPublishLetsCuratedMappingsWinOverInherited(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	if _, err := fx.s.SetFindingMappings(ctx, fx.engagementID, fx.findingID, []domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-79", Label: "XSS refletido no campo de busca"},
		{Taxonomy: "cwe", Code: "CWE-20", Label: "Improper Input Validation"},
	}); err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}

	res, err := fx.s.Publish(ctx, fx.engagementID, fx.findingID, "", &fx.userID)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	labels := map[string]string{}
	for _, m := range res.Revision.Snapshot.Mappings {
		key := m.Taxonomy + " " + m.Code
		if _, dup := labels[key]; dup {
			t.Errorf("%q appears more than once in the published snapshot", key)
		}
		labels[key] = m.Label
	}
	if labels["cwe CWE-79"] != "XSS refletido no campo de busca" {
		t.Errorf("CWE-79 label = %q, want the curated wording to win over the technique's own",
			labels["cwe CWE-79"])
	}
	if labels["cwe CWE-20"] != "Improper Input Validation" {
		t.Errorf("curated-only CWE-20 is missing from the published snapshot: %v", labels)
	}
	for _, inheritedOnly := range []string{"owasp ASVS V1.2.1", "owasp WSTG-INPV-02"} {
		if _, ok := labels[inheritedOnly]; !ok {
			t.Errorf("inherited %q dropped out once the finding had curated mappings: %v", inheritedOnly, labels)
		}
	}
}

// TestEmptyUnionRoundTripsAsNil is why unionFindingMappings hands back nil rather than an empty
// slice for a finding with nothing on either side. Canonical encodes both the same way, so this is
// invisible in the stored bytes -- but a revision decoded back out of the database holds nil, and an
// in-memory revision holding an empty slice would not compare equal to it. That comparison is what
// TestPublishNeverMutatesAnExistingRevision makes, field by field, and it caught this.
func TestEmptyUnionRoundTripsAsNil(t *testing.T) {
	snapshot := domain.FindingSnapshot{
		DisplayID: "F-001", AssetID: "a", Title: "t", Class: "vulnerability", Severity: "high",
		Mappings: unionFindingMappings(nil, nil, nil, unionTestTitles),
	}
	canonical, err := snapshot.Canonical()
	if err != nil {
		t.Fatalf("Canonical: %v", err)
	}

	var decoded domain.FindingSnapshot
	if err := json.Unmarshal(canonical, &decoded); err != nil {
		t.Fatalf("decode the canonical form back: %v", err)
	}
	if !reflect.DeepEqual(decoded.Mappings, snapshot.Mappings) {
		t.Errorf("an empty union does not survive a round trip through the stored form: in memory %#v, "+
			"decoded %#v -- a published revision would not compare equal to itself re-read",
			snapshot.Mappings, decoded.Mappings)
	}
}

// mappingEntryKeys is what the union tests below compare: the (taxonomy, code, origin) of every
// entry, as a sorted list of strings, so a failure prints the whole set rather than the first
// element that differed.
func mappingEntryKeys(entries []FindingMappingEntry) []string {
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		keys = append(keys, e.Taxonomy+" "+e.Code+" ("+string(e.Origin)+")")
	}
	sort.Strings(keys)
	return keys
}

// TestFindingMappingUnionReadsWhatTheCardShows covers the four shapes the editor's Mappings card can
// be asked for, each asserting the whole (taxonomy, code, origin) set rather than a count.
func TestFindingMappingUnionReadsWhatTheCardShows(t *testing.T) {
	ctx := context.Background()

	t.Run("a finding created from a technique, with none of its own", func(t *testing.T) {
		fx := newMappingUnionFixture(t)
		got, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.findingID)
		if err != nil {
			t.Fatalf("FindingMappingUnion: %v", err)
		}
		want := []string{
			"cwe CWE-79 (technique)", "owasp ASVS V1.2.1 (technique)", "owasp WSTG-INPV-02 (technique)",
		}
		if !reflect.DeepEqual(mappingEntryKeys(got), want) {
			t.Errorf("union = %v, want %v -- the case the union was built for: a finding born from a "+
				"technique has no mappings of its own and everything it shows is inherited",
				mappingEntryKeys(got), want)
		}
	})

	t.Run("curated and inherited together", func(t *testing.T) {
		fx := newMappingUnionFixture(t)
		if _, err := fx.s.SetFindingMappings(ctx, fx.engagementID, fx.findingID, []domain.FindingMapping{
			{Taxonomy: "cwe", Code: "CWE-79", Label: "XSS refletido no campo de busca"},
			{Taxonomy: "cwe", Code: "CWE-20", Label: "Improper Input Validation"},
		}); err != nil {
			t.Fatalf("SetFindingMappings: %v", err)
		}
		got, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.findingID)
		if err != nil {
			t.Fatalf("FindingMappingUnion: %v", err)
		}
		want := []string{
			"cwe CWE-20 (curated)", "cwe CWE-79 (curated)",
			"owasp ASVS V1.2.1 (technique)", "owasp WSTG-INPV-02 (technique)",
		}
		if !reflect.DeepEqual(mappingEntryKeys(got), want) {
			t.Errorf("union = %v, want %v", mappingEntryKeys(got), want)
		}
		// A code both sides carry is the pentester's, once, in their own words -- the same precedence
		// publication freezes, which is what makes the origin badge honest.
		for _, e := range got {
			if e.Code == "CWE-79" && e.Label != "XSS refletido no campo de busca" {
				t.Errorf("CWE-79 label = %q, want the curated wording", e.Label)
			}
		}
	})

	t.Run("curated only, on a finding linking no technique", func(t *testing.T) {
		fx := newMappingUnionFixture(t)
		if _, err := fx.s.SetFindingMappings(ctx, fx.engagementID, fx.unlinkedFindingID,
			[]domain.FindingMapping{{Taxonomy: "capec", Code: "CAPEC-63", Label: "Cross-Site Scripting"}},
		); err != nil {
			t.Fatalf("SetFindingMappings: %v", err)
		}
		got, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.unlinkedFindingID)
		if err != nil {
			t.Fatalf("FindingMappingUnion: %v", err)
		}
		want := []string{"capec CAPEC-63 (curated)"}
		if !reflect.DeepEqual(mappingEntryKeys(got), want) {
			t.Errorf("union = %v, want %v", mappingEntryKeys(got), want)
		}
	})

	t.Run("nothing on either side", func(t *testing.T) {
		fx := newMappingUnionFixture(t)
		got, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.unlinkedFindingID)
		if err != nil {
			t.Fatalf("FindingMappingUnion: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("union = %v, want none: this finding links no technique and carries no mappings",
				mappingEntryKeys(got))
		}
	})
}

// TestFindingMappingUnionRefusesAFindingOfAnotherEngagement holds the scope invariant every read of
// engagement data carries (CLAUDE.md's own first invariant): the route hands this method the
// engagement it resolved from the finding, and a mismatched pair must not answer.
func TestFindingMappingUnionRefusesAFindingOfAnotherEngagement(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)
	other := mustCreateEngagement(t, fx.s, mustCreateClient(t, fx.s).ID)

	if _, err := fx.s.FindingMappingUnion(ctx, other.ID, fx.findingID); err == nil {
		t.Error("a finding was read under an engagement it does not belong to")
	}
}

// TestFindingMappingUnionAgreesWithPublication is the assertion this whole route exists to make
// possible, and the one that has to outlive it.
//
// The union used to be computed in two places: here in Go, for what publication freezes, and again
// in JavaScript, for the card on screen. They agreed on (taxonomy, code) only because the same rule
// had been written twice, and they already disagreed on labels. The screen now reads this route, so
// there is one implementation -- and this test is what stops a later change from quietly growing a
// second one, by holding the route's answer and the frozen snapshot to the same set.
//
// Compared on (taxonomy, code) and not on labels, deliberately: that pair is the identity an
// explicit exclusion will be recorded against, so it is the pair whose divergence would make an
// exclusion stop matching and let a hand-removed code back into a published report.
func TestFindingMappingUnionAgreesWithPublication(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	// All three halves present, so the test covers curated, inherited and excluded at once: agreeing
	// on a finding missing one of them would leave that one free to drift. Exclusion is the case where
	// the two are most able to disagree -- the subtraction is the newest thing either does.
	if _, err := fx.s.SetFindingMappings(ctx, fx.engagementID, fx.findingID, []domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-79", Label: "XSS refletido no campo de busca"},
		{Taxonomy: "cwe", Code: "CWE-20", Label: "Improper Input Validation"},
	}); err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}
	if _, err := fx.s.SetFindingMappingExclusions(ctx, fx.engagementID, fx.findingID, []MappingKey{
		{Taxonomy: "owasp", Code: "WSTG-INPV-02"},
	}); err != nil {
		t.Fatalf("SetFindingMappingExclusions: %v", err)
	}

	entries, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.findingID)
	if err != nil {
		t.Fatalf("FindingMappingUnion: %v", err)
	}
	res, err := fx.s.Publish(ctx, fx.engagementID, fx.findingID, "", &fx.userID)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	codes := func(pairs []string) []string { sort.Strings(pairs); return pairs }
	var fromRoute, fromSnapshot []string
	for _, e := range entries {
		fromRoute = append(fromRoute, e.Taxonomy+" "+e.Code)
	}
	for _, m := range res.Revision.Snapshot.Mappings {
		fromSnapshot = append(fromSnapshot, m.Taxonomy+" "+m.Code)
	}
	if len(fromRoute) == 0 {
		t.Fatal("the route returned nothing: this fixture cannot tell agreement from two empty answers")
	}
	// And the excluded code really is absent from both, rather than the two agreeing on a set that
	// still carries it: agreement alone would be satisfied by neither side subtracting.
	for _, side := range []struct {
		name string
		set  []string
	}{{"the route", fromRoute}, {"publication", fromSnapshot}} {
		for _, code := range side.set {
			if code == "owasp WSTG-INPV-02" {
				t.Errorf("%s still carries the excluded %q", side.name, code)
			}
		}
	}
	if !reflect.DeepEqual(codes(fromRoute), codes(fromSnapshot)) {
		t.Errorf("the route answers %v and publication freezes %v -- one union, two answers: an "+
			"exclusion recorded against one of these keys would stop matching the other",
			codes(fromRoute), codes(fromSnapshot))
	}
}

// TestFindingMappingUnionHidesExcludedInheritedCodes is the read side of the three rules, driven
// through real rows rather than the table test's in-memory slices: the exclusion has to survive the
// round trip through its own table and still reach the union.
func TestFindingMappingUnionHidesExcludedInheritedCodes(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	if _, err := fx.s.SetFindingMappingExclusions(ctx, fx.engagementID, fx.findingID, []MappingKey{
		{Taxonomy: "cwe", Code: "CWE-79"},
	}); err != nil {
		t.Fatalf("SetFindingMappingExclusions: %v", err)
	}

	got, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.findingID)
	if err != nil {
		t.Fatalf("FindingMappingUnion: %v", err)
	}
	want := []string{"owasp ASVS V1.2.1 (technique)", "owasp WSTG-INPV-02 (technique)"}
	if !reflect.DeepEqual(mappingEntryKeys(got), want) {
		t.Errorf("union = %v, want %v -- the excluded code is gone and the technique's others stay",
			mappingEntryKeys(got), want)
	}

	// Nothing was removed from the technique: the exclusion is a statement about this finding.
	detail, err := fx.s.GetTechnique(ctx, fx.techniqueID, "en")
	if err != nil {
		t.Fatalf("GetTechnique: %v", err)
	}
	var stillThere bool
	for _, m := range detail.Mappings {
		if m.Code == "CWE-79" {
			stillThere = true
		}
	}
	if !stillThere {
		t.Error("CWE-79 disappeared from the technique itself: an exclusion belongs to the finding, and " +
			"the catalogue stays the source of truth")
	}
}

// TestSetFindingMappingExclusionsReplacesWholesale pins the write contract, which mirrors
// SetFindingMappings': the caller sends the whole set, so restoring one code is sending the set
// without it.
func TestSetFindingMappingExclusionsReplacesWholesale(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	if _, err := fx.s.SetFindingMappingExclusions(ctx, fx.engagementID, fx.findingID, []MappingKey{
		{Taxonomy: "cwe", Code: "CWE-79"},
		{Taxonomy: "owasp", Code: "WSTG-INPV-02"},
		// The same pair twice in one request is a sloppy list, not a conflict: deduplicated, never a
		// unique-index failure the caller has to understand.
		{Taxonomy: "cwe", Code: "CWE-79"},
	}); err != nil {
		t.Fatalf("SetFindingMappingExclusions: %v", err)
	}

	after, err := fx.s.SetFindingMappingExclusions(ctx, fx.engagementID, fx.findingID, []MappingKey{
		{Taxonomy: "cwe", Code: "CWE-79"},
	})
	if err != nil {
		t.Fatalf("SetFindingMappingExclusions (restore): %v", err)
	}
	if !reflect.DeepEqual(after, []MappingKey{{Taxonomy: "cwe", Code: "CWE-79"}}) {
		t.Errorf("exclusions after the second write = %+v, want only CWE-79: the set replaces, so the "+
			"code left out is restored", after)
	}

	union, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.findingID)
	if err != nil {
		t.Fatalf("FindingMappingUnion: %v", err)
	}
	var restored bool
	for _, e := range union {
		if e.Code == "WSTG-INPV-02" {
			restored = true
		}
	}
	if !restored {
		t.Error("WSTG-INPV-02 did not come back after being dropped from the exclusion set")
	}
}

// TestPublishFreezesWithoutExcludedMappings is the point of the whole feature: the subtraction
// happens before the freeze, so the revision is born without the code the pentester excluded.
func TestPublishFreezesWithoutExcludedMappings(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	first, err := fx.s.Publish(ctx, fx.engagementID, fx.findingID, "", &fx.userID)
	if err != nil {
		t.Fatalf("Publish (before excluding): %v", err)
	}
	beforeHash := first.Revision.ContentHash
	var carriedBefore bool
	for _, m := range first.Revision.Snapshot.Mappings {
		if m.Taxonomy == "cwe" && m.Code == "CWE-79" {
			carriedBefore = true
		}
	}
	if !carriedBefore {
		t.Fatal("the first revision does not carry CWE-79: there is nothing for the exclusion to remove")
	}

	if _, err := fx.s.SetFindingMappingExclusions(ctx, fx.engagementID, fx.findingID, []MappingKey{
		{Taxonomy: "cwe", Code: "CWE-79"},
	}); err != nil {
		t.Fatalf("SetFindingMappingExclusions: %v", err)
	}

	second, err := fx.s.Publish(ctx, fx.engagementID, fx.findingID, "", &fx.userID)
	if err != nil {
		t.Fatalf("Publish (after excluding): %v", err)
	}
	if !second.Created {
		t.Fatal("excluding a mapping produced no new revision: the classification changed, so the " +
			"content did")
	}
	for _, m := range second.Revision.Snapshot.Mappings {
		if m.Taxonomy == "cwe" && m.Code == "CWE-79" {
			t.Errorf("the new revision still carries the excluded cwe CWE-79: %+v",
				second.Revision.Snapshot.Mappings)
		}
	}
	if second.Revision.ContentHash == beforeHash {
		t.Error("the content hash did not move although the frozen classification did")
	}

	// The revision published before the exclusion is untouched -- that is what revisions are for, and
	// TestPublishNeverMutatesAnExistingRevision is the general guard; this checks it for this path.
	reread, err := fx.s.GetFindingRevisionByID(ctx, first.Revision.ID)
	if err != nil {
		t.Fatalf("GetFindingRevisionByID: %v", err)
	}
	var stillInOld bool
	for _, m := range reread.Snapshot.Mappings {
		if m.Taxonomy == "cwe" && m.Code == "CWE-79" {
			stillInOld = true
		}
	}
	if !stillInOld {
		t.Error("the already-published revision lost CWE-79: excluding a mapping must never rewrite a " +
			"revision a client may already hold")
	}
}

// TestCanonicalCuratedCode is the rule of task CURATED-CODE-CANONICAL-FORM case by case, extended to
// CAPEC by HYGIENE-CAPEC-CHECKLOG-DEADCSS: the typed shapes of a CWE and of a CAPEC become their own
// published form, a canonical code is left alone, a code neither shape recognises is kept exactly as
// typed, and a taxonomy without a published shape is not touched at all -- not even when what was
// typed looks like one that has.
func TestCanonicalCuratedCode(t *testing.T) {
	tests := []struct {
		name, taxonomy, code, want string
	}{
		{"bare digits", "cwe", "602", "CWE-602"},
		{"lowercase prefix", "cwe", "cwe-602", "CWE-602"},
		{"space as separator", "cwe", "CWE 602", "CWE-602"},
		{"lowercase prefix and space", "cwe", "cwe 602", "CWE-602"},
		{"already canonical", "cwe", "CWE-602", "CWE-602"},
		{"digits followed by a letter", "cwe", "602a", "602a"},
		{"free text", "cwe", "Improper Input Validation", "Improper Input Validation"},
		{"prefix with no separator is not a shape the contract names", "cwe", "CWE602", "CWE602"},
		{"surrounding space is not trimmed into a match", "cwe", " 602", " 602"},
		{"capec bare digits", "capec", "66", "CAPEC-66"},
		{"capec lowercase prefix", "capec", "capec-66", "CAPEC-66"},
		{"capec space as separator", "capec", "CAPEC 66", "CAPEC-66"},
		{"capec mixed case and space", "capec", "Capec 66", "CAPEC-66"},
		{"capec already canonical", "capec", "CAPEC-66", "CAPEC-66"},
		{"capec free text", "capec", "Session Hijacking", "Session Hijacking"},
		{"capec prefix with no separator is not a shape the contract names", "capec", "CAPEC66", "CAPEC66"},
		// A taxonomy whose published identifier has no shape this codebase defines passes through,
		// including when what was typed looks like one that does.
		{"owasp digits", "owasp", "602", "602"},
		{"other with a cwe-looking code", "other", "cwe-602", "cwe-602"},
		{"other with a capec-looking code", "other", "capec-66", "capec-66"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := canonicalCuratedCode(tt.taxonomy, tt.code); got != tt.want {
				t.Errorf("canonicalCuratedCode(%q, %q) = %q, want %q", tt.taxonomy, tt.code, got, tt.want)
			}
		})
	}
}

// TestCuratingTheBareNumberOfAnInheritedCWEIsOneChip is why the canonical form is not cosmetic. The
// finding inherits CWE-79 from its technique; the pentester curates it again by typing "79". The union
// matches its halves by (taxonomy, code), so a curated "79" was a second chip and a second entry in the
// published report. Stored as CWE-79, it claims the inherited key and the finding carries it once.
//
// The technique's other codes are asserted alongside, so the case cannot pass on an empty union.
func TestCuratingTheBareNumberOfAnInheritedCWEIsOneChip(t *testing.T) {
	ctx := context.Background()
	fx := newMappingUnionFixture(t)

	if _, err := fx.s.SetFindingMappings(ctx, fx.engagementID, fx.findingID, []domain.FindingMapping{
		{Taxonomy: "cwe", Code: "79", Label: "XSS, in the pentester's words"},
	}); err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}

	got, err := fx.s.FindingMappingUnion(ctx, fx.engagementID, fx.findingID)
	if err != nil {
		t.Fatalf("FindingMappingUnion: %v", err)
	}
	want := []string{
		"cwe CWE-79 (curated)", "owasp ASVS V1.2.1 (technique)", "owasp WSTG-INPV-02 (technique)",
	}
	if !reflect.DeepEqual(mappingEntryKeys(got), want) {
		t.Errorf("union = %v, want %v -- the curated number and the inherited CWE are one classification",
			mappingEntryKeys(got), want)
	}
}
