package store

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/domain"
)

// ---------------------------------------------------------------------------------------------
// Compliance framework selection (task SELECTION-1)
// ---------------------------------------------------------------------------------------------

func TestGetEnabledComplianceFrameworksDefaultsToNISTOnly(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	got, err := s.GetEnabledComplianceFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetEnabledComplianceFrameworks: %v", err)
	}
	if len(got) != 1 || got[0] != compliance.FrameworkNIST80053 {
		t.Fatalf("got = %v, want exactly [%s] for an engagement with no opt-in rows", got, compliance.FrameworkNIST80053)
	}
}

// TestGetEnabledComplianceFrameworksOrderedAfterOptIn is the mutation-verified proof of this
// package's own ordering promise: NIST always first (the implicit baseline), the opt-in rows after
// it in a stable order -- alphabetical here, with GDPR sorting before LGPD -- and no duplicate even
// when the caller names the same framework twice in one call.
func TestGetEnabledComplianceFrameworksOrderedAfterOptIn(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if err := s.SetEngagementComplianceFrameworks(ctx, e.ID,
		[]string{compliance.FrameworkLGPD, compliance.FrameworkGDPR, compliance.FrameworkLGPD},
	); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}

	got, err := s.GetEnabledComplianceFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetEnabledComplianceFrameworks: %v", err)
	}
	want := []string{compliance.FrameworkNIST80053, compliance.FrameworkGDPR, compliance.FrameworkLGPD}
	if len(got) != len(want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got = %v, want %v", got, want)
		}
	}
}

// TestSetEngagementComplianceFrameworksReplacesNotAccumulates confirms the delete-then-insert shape
// SetEngagementFrameworks already gives engagement_framework: a second call replaces the opt-in set
// outright, it does not merge with or add to the first.
func TestSetEngagementComplianceFrameworksReplacesNotAccumulates(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if err := s.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks (first): %v", err)
	}
	if err := s.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkGDPR}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks (second): %v", err)
	}

	got, err := s.GetEnabledComplianceFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetEnabledComplianceFrameworks: %v", err)
	}
	want := []string{compliance.FrameworkNIST80053, compliance.FrameworkGDPR}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got = %v, want %v (LGPD from the first call must be gone, not merged)", got, want)
	}

	// Empty is a valid third call: "opt out of everything, only NIST."
	if err := s.SetEngagementComplianceFrameworks(ctx, e.ID, nil); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks (empty): %v", err)
	}
	got, err = s.GetEnabledComplianceFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetEnabledComplianceFrameworks: %v", err)
	}
	if len(got) != 1 || got[0] != compliance.FrameworkNIST80053 {
		t.Fatalf("got = %v after clearing, want exactly [%s]", got, compliance.FrameworkNIST80053)
	}
}

func TestSetEngagementComplianceFrameworksRejectsNIST(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	err := s.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkNIST80053})
	if !errors.Is(err, ErrComplianceFrameworkAlwaysOn) {
		t.Fatalf("SetEngagementComplianceFrameworks(NIST) = %v, want ErrComplianceFrameworkAlwaysOn", err)
	}

	// The refusal must not have written anything -- a rejected call leaves the set exactly as it was.
	got, err := s.GetEnabledComplianceFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetEnabledComplianceFrameworks: %v", err)
	}
	if len(got) != 1 || got[0] != compliance.FrameworkNIST80053 {
		t.Fatalf("got = %v after a refused call, want unchanged [%s]", got, compliance.FrameworkNIST80053)
	}
}

func TestSetEngagementComplianceFrameworksRejectsUnknown(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	err := s.SetEngagementComplianceFrameworks(ctx, e.ID, []string{"ISO-27001"})
	if !errors.Is(err, ErrUnknownComplianceFramework) {
		t.Fatalf("SetEngagementComplianceFrameworks(ISO-27001) = %v, want ErrUnknownComplianceFramework", err)
	}
}

func TestSetEngagementComplianceFrameworksUnknownEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	err := s.SetEngagementComplianceFrameworks(ctx, "does-not-exist", []string{compliance.FrameworkLGPD})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetEngagementComplianceFrameworks(unknown engagement) = %v, want ErrNotFound", err)
	}
}

// TestEngagementComplianceFrameworkCascadeDeletesWithEngagement proves
// engagement_compliance_framework's own ON DELETE CASCADE: deleting the engagement leaves no
// orphaned row behind, the same guarantee engagement_framework already has and
// TestCloneEngagementCopiesShellAndResetsState's own sibling assertion covers for the clone side.
func TestEngagementComplianceFrameworkCascadeDeletesWithEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if err := s.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}
	if err := s.DeleteEngagement(ctx, e.ID); err != nil {
		t.Fatalf("DeleteEngagement: %v", err)
	}

	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM engagement_compliance_framework WHERE engagement_id = ?`, e.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count remaining rows: %v", err)
	}
	if count != 0 {
		t.Errorf("engagement_compliance_framework has %d row(s) after deleting the engagement, want 0", count)
	}
}

func TestUpsertComplianceControlOverrideRoundTrips(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	setBy := mustCreateTestUser(t, s, "curator@example.com")

	created, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "SC-8", Op: compliance.OpAdd,
		Relation: "mitigates", Confidence: "high",
	}, &setBy)
	if err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}
	if created.FindingID != f.ID || created.Framework != compliance.FrameworkNIST80053 || created.Control != "SC-8" {
		t.Fatalf("created = %+v, want finding %s, framework %s, control SC-8", created, f.ID, compliance.FrameworkNIST80053)
	}
	if created.Op != compliance.OpAdd {
		t.Errorf("Op = %q, want %q", created.Op, compliance.OpAdd)
	}
	if created.Relation == nil || *created.Relation != "mitigates" {
		t.Errorf("Relation = %v, want a pointer to mitigates", created.Relation)
	}
	if created.Confidence == nil || *created.Confidence != "high" {
		t.Errorf("Confidence = %v, want a pointer to high", created.Confidence)
	}
	if created.CreatedBy == nil || *created.CreatedBy != setBy {
		t.Errorf("CreatedBy = %v, want %q", created.CreatedBy, setBy)
	}
	if created.CreatedAt == "" {
		t.Error("CreatedAt is empty, want it set")
	}

	listed, err := s.ListComplianceControlOverrides(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ListComplianceControlOverrides: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("listed = %+v, want exactly the one row just created", listed)
	}
}

// TestUpsertComplianceControlOverrideReplacesOnSameKey confirms the upsert semantics
// UpsertComplianceControlOverride's own doc comment promises: calling it again for the same
// (framework, control) replaces the earlier decision -- current state, no history, one row.
func TestUpsertComplianceControlOverrideReplacesOnSameKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	firstBy := mustCreateTestUser(t, s, "first@example.com")

	first, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "SC-13", Op: compliance.OpRefine,
		Relation: "mitigates", Confidence: "conditional", Condition: "weak crypto",
	}, &firstBy)
	if err != nil {
		t.Fatalf("UpsertComplianceControlOverride (first): %v", err)
	}

	// Second call is by nobody-in-particular (nil), on purpose: this is what proves CreatedBy is
	// stamped fresh every call rather than kept from the row's first insert -- if it were kept, the
	// row would still show firstBy after this second upsert.
	second, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "SC-13", Op: compliance.OpRefine,
		Relation: "mitigates", Confidence: "high",
	}, nil)
	if err != nil {
		t.Fatalf("UpsertComplianceControlOverride (second): %v", err)
	}
	if second.ID != first.ID {
		t.Errorf("second upsert's ID = %q, want the same row id %q (replace, not a new row)", second.ID, first.ID)
	}
	if second.Confidence == nil || *second.Confidence != "high" {
		t.Errorf("Confidence = %v after second upsert, want a pointer to high", second.Confidence)
	}
	if second.CreatedBy != nil {
		t.Errorf(
			"CreatedBy = %v after second upsert, want nil (stamped fresh, not kept from the first insert)", second.CreatedBy)
	}

	listed, err := s.ListComplianceControlOverrides(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ListComplianceControlOverrides: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("listed = %+v, want exactly one row after replacing the same key", listed)
	}
}

func TestUpsertComplianceControlOverrideWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)

	_, err := s.UpsertComplianceControlOverride(ctx, e2.ID, f.ID, ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "SC-8", Op: compliance.OpAdd,
		Relation: "mitigates", Confidence: "high",
	}, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("UpsertComplianceControlOverride with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

func TestRemoveComplianceControlOverride(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	created, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "AC-3", Op: compliance.OpRemove,
	}, nil)
	if err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}

	if err := s.RemoveComplianceControlOverride(ctx, e.ID, f.ID, created.ID); err != nil {
		t.Fatalf("RemoveComplianceControlOverride: %v", err)
	}
	listed, err := s.ListComplianceControlOverrides(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ListComplianceControlOverrides: %v", err)
	}
	if len(listed) != 0 {
		t.Fatalf("listed = %+v after removal, want none", listed)
	}

	// Removing an already-gone override is not an error -- the same "already in the target state"
	// treatment ClearSeverityAdjustment gives.
	if err := s.RemoveComplianceControlOverride(ctx, e.ID, f.ID, created.ID); err != nil {
		t.Errorf("RemoveComplianceControlOverride (already removed): %v, want no error", err)
	}
}

// TestComposedNISTControlsAppliesOverrides is the store-level proof that ComposedNISTControls wires
// FindingCWEs, DeriveNISTControls and the stored overrides together correctly, without needing a real
// linked technique: a finding with no linked techniques derives nothing on its own, so an OpAdd
// override is the whole of the composed result, and it is marked Curated. The fuller proof against
// real, bundled techniques (task COMPLIANCE-NIST-SLICE's own crosswalk union/dedup behaviour) lives in
// internal/report's own loader_test.go, since assembling a technique link here would duplicate that
// fixture for no more coverage.
func TestComposedNISTControlsAppliesOverrides(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	before, err := s.ComposedNISTControls(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ComposedNISTControls (no overrides): %v", err)
	}
	if len(before) != 0 {
		t.Fatalf("ComposedNISTControls (no overrides, no linked techniques) = %+v, want empty", before)
	}

	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "SC-8", Op: compliance.OpAdd,
		Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}

	after, err := s.ComposedNISTControls(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ComposedNISTControls (with override): %v", err)
	}
	if len(after) != 1 || after[0].ControlID != "SC-8" || !after[0].Curated {
		t.Fatalf("ComposedNISTControls (with override) = %+v, want exactly one curated SC-8 control", after)
	}
}

// TestComposedControlsForFrameworkDispatches is task SELECTION-2's own required proof for the
// dispatch point internal/report's live compliance path relies on, extended by task PRIVACY-CROSSWALK:
// NIST-800-53 reaches ComposedNISTControls (same override applied, same result), LGPD and GDPR both
// reach ComposedPrivacyArticles (same derivation applied, same result), and an unknown framework comes
// back empty, not an error -- the "nothing composed yet" a caller must be able to tell apart from a
// real failure.
func TestComposedControlsForFrameworkDispatches(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	if _, err := s.UpsertComplianceControlOverride(ctx, e.ID, f.ID, ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "SC-8", Op: compliance.OpAdd,
		Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}
	stepID, techID := mustFindBundledTechnique(t, s, "TECH-CONF-001")
	if _, err := s.LinkTechnique(ctx, f.ID, techID, stepID); err != nil {
		t.Fatalf("LinkTechnique (TECH-CONF-001): %v", err)
	}

	nist, err := s.ComposedControlsForFramework(ctx, e.ID, f.ID, compliance.FrameworkNIST80053)
	if err != nil {
		t.Fatalf("ComposedControlsForFramework(NIST): %v", err)
	}
	direct, err := s.ComposedNISTControls(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ComposedNISTControls: %v", err)
	}
	if !reflect.DeepEqual(nist, direct) {
		t.Errorf("ComposedControlsForFramework(NIST) = %+v, want the same as ComposedNISTControls %+v", nist, direct)
	}
	if len(nist) != 1 || nist[0].ControlID != "SC-8" {
		t.Fatalf("ComposedControlsForFramework(NIST) = %+v, want exactly one curated SC-8 control", nist)
	}

	for _, fw := range []string{compliance.FrameworkLGPD, compliance.FrameworkGDPR} {
		viaDispatch, err := s.ComposedControlsForFramework(ctx, e.ID, f.ID, fw)
		if err != nil {
			t.Fatalf("ComposedControlsForFramework(%s): %v", fw, err)
		}
		viaDirect, err := s.ComposedPrivacyArticles(ctx, e.ID, f.ID, fw)
		if err != nil {
			t.Fatalf("ComposedPrivacyArticles(%s): %v", fw, err)
		}
		if !reflect.DeepEqual(viaDispatch, viaDirect) {
			t.Errorf(
				"ComposedControlsForFramework(%s) = %+v, want the same as ComposedPrivacyArticles %+v",
				fw, viaDispatch, viaDirect,
			)
		}
		if len(viaDispatch) == 0 {
			t.Errorf("ComposedControlsForFramework(%s) = empty, want TECH-CONF-001's own CWEs to derive something", fw)
		}
	}

	unknown, err := s.ComposedControlsForFramework(ctx, e.ID, f.ID, "ISO-27001")
	if err != nil {
		t.Fatalf("ComposedControlsForFramework(unknown): %v", err)
	}
	if len(unknown) != 0 {
		t.Errorf("ComposedControlsForFramework(unknown) = %+v, want empty: no compositor exists for it", unknown)
	}
}

// mustFindBundledTechnique returns the (step, technique) cell in the bundled "peart-web-baseline"
// methodology whose technique carries externalID, so a test can link a real, bundled technique (and
// the CWEs its own catalogue entry names) without hardcoding a store-generated ULID. s must already
// be seeded via newMethodologyLibrary.
func mustFindBundledTechnique(t *testing.T, s *Store, externalID string) (stepID, techniqueID string) {
	t.Helper()
	m, err := s.GetMethodology(context.Background(), "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	for _, step := range m.Steps {
		for _, link := range step.Techniques {
			if link.ExternalID == externalID {
				return step.ID, link.TechniqueID
			}
		}
	}
	t.Fatalf("%s not found in the bundled methodology", externalID)
	return "", ""
}

// TestComposedPrivacyArticlesDerivesFromLinkedTechniques is task PRIVACY-CROSSWALK's own required
// end-to-end proof, ComposedNISTControls' own derivation proof
// (TestLoadInputDerivesLiveNISTControlsFromLinkedTechniques, internal/report/loader_test.go) mirrored
// for privacy: TECH-CONF-001 carries CWE-319 (conditional: SEC, CONF, INCIDENT with a confidentiality
// property), CWE-614 (high: SEC, CONF) and CWE-1004 (conditional: SEC, CONF) in the real, embedded
// privacy crosswalk (catalogs/crosswalks/cwe-lgpd-gdpr-nexus-1.0.yaml) -- CWE-614's own high
// confidence must win the SEC/CONF tie-break over the two conditional links (strongerPrivacyLink),
// while INCIDENT, named only by the conditional CWE-319, stays conditional. Resolved against the real
// nexus-article table, this must derive exactly three articles per law, CONF/INCIDENT/SEC in that
// order (ResolveArticles' own nexus-alphabetical sort): LGPD {Art. 6, VII; Art. 48; Art. 46}, GDPR
// {Art. 5(1)(f); Arts. 33–34; Art. 32}. The INCIDENT article surviving this composition despite its
// own DerivedArticle carrying a non-empty Properties list -- a field compliance.ComposedControl has
// no place for -- is this test's own proof that the DerivedArticle -> ComposedControl mapping in
// composePrivacyArticles does not choke on or silently drop the one nexus shaped differently from the
// other four.
func TestComposedPrivacyArticlesDerivesFromLinkedTechniques(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	stepID, techID := mustFindBundledTechnique(t, s, "TECH-CONF-001")
	if _, err := s.LinkTechnique(ctx, f.ID, techID, stepID); err != nil {
		t.Fatalf("LinkTechnique (TECH-CONF-001): %v", err)
	}

	type wantArticle struct {
		article, confidence, condition string
	}
	for _, tt := range []struct {
		framework string
		want      []wantArticle
	}{
		{
			framework: compliance.FrameworkLGPD,
			want: []wantArticle{
				{"Art. 6, VII", "high", ""},
				{"Art. 48", "conditional", "quando o alvo contém dado pessoal"},
				{"Art. 46", "high", ""},
			},
		},
		{
			framework: compliance.FrameworkGDPR,
			want: []wantArticle{
				{"Art. 5(1)(f)", "high", ""},
				{"Arts. 33–34", "conditional", "quando o alvo contém dado pessoal"},
				{"Art. 32", "high", ""},
			},
		},
	} {
		t.Run(tt.framework, func(t *testing.T) {
			got, err := s.ComposedPrivacyArticles(ctx, e.ID, f.ID, tt.framework)
			if err != nil {
				t.Fatalf("ComposedPrivacyArticles: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("ComposedPrivacyArticles(%s) = %+v, want %d articles", tt.framework, got, len(tt.want))
			}
			for i, w := range tt.want {
				c := got[i]
				if c.Framework != tt.framework || c.ControlID != w.article ||
					c.Confidence != w.confidence || c.Condition != w.condition || c.Relation != "" || c.Curated {
					t.Errorf(
						"ComposedPrivacyArticles(%s)[%d] = %+v, want ControlID %q Confidence %q Condition %q",
						tt.framework, i, c, w.article, w.confidence, w.condition,
					)
				}
			}
		})
	}
}

// TestComposedPrivacyArticlesNoNexusForBlankCWEs is the honest-blank counterpart to
// TestComposedPrivacyArticlesDerivesFromLinkedTechniques: TECH-INPV-007 carries only CWE-601 (URL
// redirection to an untrusted site), one of the privacy crosswalk's own 11 deliberately blank CWEs
// (cwe-lgpd-gdpr-nexus-1.0.yaml's own trailer, "sem nexo de proteção do dado") -- a finding linked to
// it composes zero privacy articles for either law, not an error, the same honest-blank shape
// ResolveArticles itself already produces for a nexus with nothing derived.
func TestComposedPrivacyArticlesNoNexusForBlankCWEs(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	stepID, techID := mustFindBundledTechnique(t, s, "TECH-INPV-007")
	if _, err := s.LinkTechnique(ctx, f.ID, techID, stepID); err != nil {
		t.Fatalf("LinkTechnique (TECH-INPV-007): %v", err)
	}

	for _, fw := range []string{compliance.FrameworkLGPD, compliance.FrameworkGDPR} {
		got, err := s.ComposedPrivacyArticles(ctx, e.ID, f.ID, fw)
		if err != nil {
			t.Fatalf("ComposedPrivacyArticles(%s): %v", fw, err)
		}
		if len(got) != 0 {
			t.Errorf("ComposedPrivacyArticles(%s) = %+v, want empty: CWE-601 is a deliberately blank privacy CWE", fw, got)
		}
	}
}

// TestFindingCWEsReadsTheClassification is the rule this change is about: everything deriving from
// "what is this finding" reads the union, not one of its sources.
//
// The fixture's technique maps CWE-79 plus an ASVS and a WSTG code, which is what makes the taxonomy
// filter mean something here -- the union speaks in four taxonomies and the crosswalks key on CWE
// ids alone.
func TestFindingCWEsReadsTheClassification(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name     string
		curated  []domain.FindingMapping
		excluded []MappingKey
		want     []string
	}{
		{
			name: "inherited only, which is what it always did",
			want: []string{"CWE-79"},
		},
		{
			name: "a hand-curated CWE derives too, which it did not before",
			curated: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
			},
			want: []string{"CWE-79", "CWE-89"},
		},
		{
			name:     "an excluded CWE stops deriving",
			excluded: []MappingKey{{Taxonomy: "cwe", Code: "CWE-79"}},
			want:     nil,
		},
		{
			name: "a curated CWE the technique also maps counts once",
			curated: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-79", Label: "XSS no campo de busca"},
			},
			want: []string{"CWE-79"},
		},
		{
			// Curated beats excluded in the union, and this is that rule reaching derivation: the
			// pentester asserted the code by hand, so it still classifies the finding and still derives.
			name: "a curated CWE survives an exclusion of the same code",
			curated: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-79", Label: "XSS no campo de busca"},
			},
			excluded: []MappingKey{{Taxonomy: "cwe", Code: "CWE-79"}},
			want:     []string{"CWE-79"},
		},
		{
			// A code no crosswalk knows is not this function's problem, and not an error either: it
			// reaches derivation and matches nothing. The no-op is asserted against the crosswalk in
			// TestDerivedControlsFollowTheClassification below; here it is simply carried.
			name: "a curated code outside any crosswalk is carried, not rejected",
			curated: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "CWE-99999", Label: "Inventado"},
			},
			want: []string{"CWE-79", "CWE-99999"},
		},
		{
			// The union carries ASVS and WSTG under the owasp taxonomy; letting them through here would
			// hand the crosswalk codes it keys nothing on.
			name: "an owasp entry never passes as a CWE",
			curated: []domain.FindingMapping{
				{Taxonomy: "owasp", Code: "ASVS V1.2.1", Label: "Verify"},
				{Taxonomy: "capec", Code: "CAPEC-63", Label: "XSS"},
			},
			want: []string{"CWE-79"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newMappingUnionFixture(t)
			if len(tc.curated) > 0 {
				if _, err := fx.s.SetFindingMappings(ctx, fx.engagementID, fx.findingID, tc.curated); err != nil {
					t.Fatalf("SetFindingMappings: %v", err)
				}
			}
			if len(tc.excluded) > 0 {
				if _, err := fx.s.SetFindingMappingExclusions(
					ctx, fx.engagementID, fx.findingID, tc.excluded,
				); err != nil {
					t.Fatalf("SetFindingMappingExclusions: %v", err)
				}
			}

			got, err := fx.s.FindingCWEs(ctx, fx.findingID)
			if err != nil {
				t.Fatalf("FindingCWEs: %v", err)
			}
			sort.Strings(got)
			want := append([]string(nil), tc.want...)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("CWEs = %v, want %v", got, want)
			}
		})
	}
}
