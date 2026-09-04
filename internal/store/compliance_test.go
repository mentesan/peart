package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mentesan/peart/internal/compliance"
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
// dispatch point internal/report's live compliance path relies on: NIST-800-53 reaches
// ComposedNISTControls (same override applied, same result), and a framework with no compositor yet
// -- LGPD, opt-in since SELECTION-1, ahead of task PRIVACY-CROSSWALK actually giving it one -- comes
// back empty, not an error, the same "nothing composed yet" a caller must be able to tell apart from
// a real failure.
func TestComposedControlsForFrameworkDispatches(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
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

	lgpd, err := s.ComposedControlsForFramework(ctx, e.ID, f.ID, compliance.FrameworkLGPD)
	if err != nil {
		t.Fatalf("ComposedControlsForFramework(LGPD): %v", err)
	}
	if len(lgpd) != 0 {
		t.Errorf("ComposedControlsForFramework(LGPD) = %+v, want empty: no compositor exists yet", lgpd)
	}
}
