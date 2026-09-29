// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func mustCreateMethodology(t *testing.T, s *Store, in MethodologyInput) Methodology {
	t.Helper()
	m, err := s.CreateMethodology(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateMethodology: %v", err)
	}
	return m
}

func mustAddStep(t *testing.T, s *Store, methodologyID string, in MethodologyStepInput) MethodologyStep {
	t.Helper()
	step, err := s.AddStep(context.Background(), methodologyID, in)
	if err != nil {
		t.Fatalf("AddStep: %v", err)
	}
	return step
}

func mustLinkTechnique(t *testing.T, s *Store, stepID, techniqueID string, position int) {
	t.Helper()
	if err := s.LinkTechniqueToStep(context.Background(), stepID, techniqueID, position); err != nil {
		t.Fatalf("LinkTechniqueToStep: %v", err)
	}
}

// techniqueIDByExternalID resolves external_id to its ULID id through the read-side ListTechniques
// (TECHNIQUES-READ), the only lookup this package exposes for it -- s must already be a
// newTechniqueLibrary fixture.
func techniqueIDByExternalID(t *testing.T, s *Store, externalID string) string {
	t.Helper()
	list, err := s.ListTechniques(context.Background(), "en")
	if err != nil {
		t.Fatalf("ListTechniques: %v", err)
	}
	for _, tc := range list {
		if tc.ExternalID == externalID {
			return tc.ID
		}
	}
	t.Fatalf("technique %s not found in library", externalID)
	return ""
}

func TestCreateAndGetMethodology(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "web-pentest", Title: "Web Pentest", Version: "1.0"})
	if m.Origin != "user" {
		t.Errorf("origin = %q, want user", m.Origin)
	}
	if m.ID == "" {
		t.Fatalf("empty id")
	}

	got, err := s.GetMethodology(ctx, m.ID)
	if err != nil {
		t.Fatalf("GetMethodology by id: %v", err)
	}
	if got.Methodology != m {
		t.Errorf("header = %+v, want %+v", got.Methodology, m)
	}
	if len(got.Steps) != 0 {
		t.Errorf("steps = %v, want empty", got.Steps)
	}

	bySlug, err := s.GetMethodology(ctx, "web-pentest")
	if err != nil {
		t.Fatalf("GetMethodology by slug: %v", err)
	}
	if bySlug.Methodology != m {
		t.Errorf("by slug header = %+v, want %+v", bySlug.Methodology, m)
	}
}

func TestListMethodologies(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	mustCreateMethodology(t, s, MethodologyInput{Slug: "zzz", Title: "Z", Version: "1.0"})
	mustCreateMethodology(t, s, MethodologyInput{Slug: "aaa", Title: "A", Version: "1.0"})

	list, err := s.ListMethodologies(ctx)
	if err != nil {
		t.Fatalf("ListMethodologies: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list) = %d, want 2", len(list))
	}
	if list[0].Slug != "aaa" || list[1].Slug != "zzz" {
		t.Errorf("not ordered by slug: %+v", list)
	}
}

// TestListMethodologiesReportsStepAndTechniqueCounts is task METHODOLOGIES-SCREEN-2's own store-side
// acceptance line: a methodology with N steps and M technique links across them reports StepCount N
// and TechniqueCount M, counted live by ListMethodologies' own correlated subselects -- and a
// methodology with neither reports 0 and 0, not a null or an error.
func TestListMethodologiesReportsStepAndTechniqueCounts(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)

	empty := mustCreateMethodology(t, s, MethodologyInput{Slug: "empty-plan", Title: "Empty", Version: "1.0"})

	populated := mustCreateMethodology(t, s, MethodologyInput{Slug: "full-plan", Title: "Full", Version: "1.0"})
	confOne := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	confTwo := techniqueIDByExternalID(t, s, "TECH-CONF-002")
	infoOne := techniqueIDByExternalID(t, s, "TECH-INFO-001")
	step1 := mustAddStep(t, s, populated.ID, MethodologyStepInput{Position: 0, Title: "Setup", Objective: "Prepare"})
	step2 := mustAddStep(t, s, populated.ID, MethodologyStepInput{Position: 1, Title: "Recon", Objective: "Find"})
	mustLinkTechnique(t, s, step1.ID, confOne, 0)
	mustLinkTechnique(t, s, step1.ID, confTwo, 1)
	mustLinkTechnique(t, s, step2.ID, infoOne, 0)

	list, err := s.ListMethodologies(ctx)
	if err != nil {
		t.Fatalf("ListMethodologies: %v", err)
	}
	byID := make(map[string]Methodology, len(list))
	for _, m := range list {
		byID[m.ID] = m
	}

	gotEmpty, ok := byID[empty.ID]
	if !ok {
		t.Fatalf("empty-plan methodology not found in list")
	}
	if gotEmpty.StepCount != 0 || gotEmpty.TechniqueCount != 0 {
		t.Errorf("empty-plan counts = {%d %d}, want {0 0}", gotEmpty.StepCount, gotEmpty.TechniqueCount)
	}

	gotPopulated, ok := byID[populated.ID]
	if !ok {
		t.Fatalf("full-plan methodology not found in list")
	}
	if gotPopulated.StepCount != 2 || gotPopulated.TechniqueCount != 3 {
		t.Errorf("full-plan counts = {%d %d}, want {2 3}", gotPopulated.StepCount, gotPopulated.TechniqueCount)
	}
}

func TestAddStepsLinkTechniques_GetOrdered(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "web-pentest", Title: "Web Pentest", Version: "1.0"})

	confOne := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	confTwo := techniqueIDByExternalID(t, s, "TECH-CONF-002")
	infoOne := techniqueIDByExternalID(t, s, "TECH-INFO-001")

	step2 := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 1, Title: "Recon", Objective: "Find stuff"})
	step1 := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "Setup", Objective: "Prepare"})

	mustLinkTechnique(t, s, step1.ID, confTwo, 1)
	mustLinkTechnique(t, s, step1.ID, confOne, 0)
	mustLinkTechnique(t, s, step2.ID, infoOne, 0)

	got, err := s.GetMethodology(ctx, m.ID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if len(got.Steps) != 2 {
		t.Fatalf("len(steps) = %d, want 2", len(got.Steps))
	}
	if got.Steps[0].ID != step1.ID || got.Steps[1].ID != step2.ID {
		t.Fatalf("steps not ordered by position: %+v", got.Steps)
	}

	if len(got.Steps[0].Techniques) != 2 {
		t.Fatalf("len(step1 techniques) = %d, want 2", len(got.Steps[0].Techniques))
	}
	want1 := []MethodologyStepTechniqueLink{
		{TechniqueID: confOne, ExternalID: "TECH-CONF-001", Position: 0},
		{TechniqueID: confTwo, ExternalID: "TECH-CONF-002", Position: 1},
	}
	if !reflect.DeepEqual(got.Steps[0].Techniques, want1) {
		t.Errorf("step1 techniques = %+v, want %+v", got.Steps[0].Techniques, want1)
	}

	want2 := []MethodologyStepTechniqueLink{{TechniqueID: infoOne, ExternalID: "TECH-INFO-001", Position: 0}}
	if !reflect.DeepEqual(got.Steps[1].Techniques, want2) {
		t.Errorf("step2 techniques = %+v, want %+v", got.Steps[1].Techniques, want2)
	}
}

func TestCloneMethodology(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	source := mustCreateMethodology(t, s, MethodologyInput{Slug: "web-pentest", Title: "Web Pentest", Version: "1.0"})

	confOne := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	confTwo := techniqueIDByExternalID(t, s, "TECH-CONF-002")

	step1 := mustAddStep(t, s, source.ID, MethodologyStepInput{Position: 0, Title: "Setup", Objective: "Prepare"})
	step2 := mustAddStep(t, s, source.ID, MethodologyStepInput{Position: 1, Title: "Recon", Objective: "Find stuff"})
	mustLinkTechnique(t, s, step1.ID, confOne, 0)
	mustLinkTechnique(t, s, step2.ID, confTwo, 0)

	// A step of origin "system" (only reachable today by writing the row directly -- there is no
	// methodology importer yet) must still be cloned as "user": docs/framework-format.md section
	// 4's "customização é derivação" applies regardless of the source step's own origin.
	if _, err := s.db.ExecContext(ctx, `UPDATE methodology_step SET origin = 'system' WHERE id = ?`, step1.ID); err != nil {
		t.Fatalf("mark step1 as system-origin: %v", err)
	}

	before, err := s.GetMethodology(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetMethodology before clone: %v", err)
	}

	clone, err := s.CloneMethodology(ctx, source.ID, MethodologyInput{Slug: "web-pentest-copy", Title: "Web Pentest (Copy)", Version: "1.0"})
	if err != nil {
		t.Fatalf("CloneMethodology: %v", err)
	}
	if clone.ID == source.ID {
		t.Fatalf("clone id equals source id")
	}
	if clone.Origin != "user" {
		t.Errorf("clone origin = %q, want user", clone.Origin)
	}
	if clone.Slug != "web-pentest-copy" || clone.Version != "1.0" || clone.Title != "Web Pentest (Copy)" {
		t.Errorf("clone header = %+v", clone)
	}

	after, err := s.GetMethodology(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetMethodology after clone: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("source changed by clone:\nbefore=%+v\nafter=%+v", before, after)
	}

	got, err := s.GetMethodology(ctx, clone.ID)
	if err != nil {
		t.Fatalf("GetMethodology clone: %v", err)
	}
	if len(got.Steps) != len(before.Steps) {
		t.Fatalf("len(clone steps) = %d, want %d", len(got.Steps), len(before.Steps))
	}
	for i, st := range got.Steps {
		srcStep := before.Steps[i]
		if st.ID == srcStep.ID {
			t.Errorf("clone step %d reused the source's own id %s", i, st.ID)
		}
		if st.Position != srcStep.Position || st.Title != srcStep.Title || st.Objective != srcStep.Objective {
			t.Errorf("clone step %d = %+v, want position/title/objective of %+v", i, st, srcStep)
		}
		if st.Origin != "user" {
			t.Errorf("clone step %d origin = %q, want user", i, st.Origin)
		}
		if len(st.Techniques) != len(srcStep.Techniques) {
			t.Fatalf("clone step %d techniques count = %d, want %d", i, len(st.Techniques), len(srcStep.Techniques))
		}
		for j, link := range st.Techniques {
			srcLink := srcStep.Techniques[j]
			if link.TechniqueID != srcLink.TechniqueID || link.ExternalID != srcLink.ExternalID || link.Position != srcLink.Position {
				t.Errorf("clone step %d link %d = %+v, want %+v (same technique)", i, j, link, srcLink)
			}
		}
	}
}

func TestCloneMethodologyIdentityConflict(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	source := mustCreateMethodology(t, s, MethodologyInput{Slug: "source", Title: "T", Version: "1.0"})

	if _, err := s.CloneMethodology(ctx, source.ID, MethodologyInput{Slug: "source", Title: "T", Version: "1.0"}); !errors.Is(err, ErrMethodologyIdentityConflict) {
		t.Errorf("err = %v, want ErrMethodologyIdentityConflict", err)
	}
}

func TestReorderSteps(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "reorder-steps", Title: "T", Version: "1.0"})
	a := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})
	b := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 1, Title: "B"})
	c := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 2, Title: "C"})

	if err := s.ReorderSteps(ctx, m.ID, []string{c.ID, a.ID, b.ID}); err != nil {
		t.Fatalf("ReorderSteps: %v", err)
	}

	got, err := s.GetMethodology(ctx, m.ID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	wantOrder := []string{c.ID, a.ID, b.ID}
	for i, st := range got.Steps {
		if st.ID != wantOrder[i] {
			t.Errorf("step %d = %s, want %s", i, st.ID, wantOrder[i])
		}
		if st.Position != i {
			t.Errorf("step %d position = %d, want %d", i, st.Position, i)
		}
	}

	t.Run("mismatched set is refused", func(t *testing.T) {
		err := s.ReorderSteps(ctx, m.ID, []string{a.ID, b.ID})
		if !errors.Is(err, ErrStepReorderMismatch) {
			t.Errorf("err = %v, want ErrStepReorderMismatch", err)
		}
		// Refused before any write: order from the successful reorder above must still hold.
		got, err := s.GetMethodology(ctx, m.ID)
		if err != nil {
			t.Fatalf("GetMethodology: %v", err)
		}
		for i, st := range got.Steps {
			if st.ID != wantOrder[i] {
				t.Errorf("order changed by a refused reorder: step %d = %s, want %s", i, st.ID, wantOrder[i])
			}
		}
	})
}

func TestReorderStepTechniques(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "reorder-links", Title: "T", Version: "1.0"})
	step := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})

	confOne := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	confTwo := techniqueIDByExternalID(t, s, "TECH-CONF-002")
	infoOne := techniqueIDByExternalID(t, s, "TECH-INFO-001")
	mustLinkTechnique(t, s, step.ID, confOne, 0)
	mustLinkTechnique(t, s, step.ID, confTwo, 1)
	mustLinkTechnique(t, s, step.ID, infoOne, 2)

	if err := s.ReorderStepTechniques(ctx, step.ID, []string{infoOne, confOne, confTwo}); err != nil {
		t.Fatalf("ReorderStepTechniques: %v", err)
	}

	got, err := s.GetMethodology(ctx, m.ID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	want := []MethodologyStepTechniqueLink{
		{TechniqueID: infoOne, ExternalID: "TECH-INFO-001", Position: 0},
		{TechniqueID: confOne, ExternalID: "TECH-CONF-001", Position: 1},
		{TechniqueID: confTwo, ExternalID: "TECH-CONF-002", Position: 2},
	}
	if !reflect.DeepEqual(got.Steps[0].Techniques, want) {
		t.Errorf("techniques = %+v, want %+v", got.Steps[0].Techniques, want)
	}

	t.Run("mismatched set is refused", func(t *testing.T) {
		err := s.ReorderStepTechniques(ctx, step.ID, []string{confOne, confTwo})
		if !errors.Is(err, ErrStepTechniqueReorderMismatch) {
			t.Errorf("err = %v, want ErrStepTechniqueReorderMismatch", err)
		}
	})
}

func TestUnlinkTechniqueFromStep(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "unlink-test", Title: "T", Version: "1.0"})
	step := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})
	techID := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	mustLinkTechnique(t, s, step.ID, techID, 0)

	if err := s.UnlinkTechniqueFromStep(ctx, step.ID, techID); err != nil {
		t.Fatalf("UnlinkTechniqueFromStep: %v", err)
	}

	got, err := s.GetMethodology(ctx, m.ID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if len(got.Steps[0].Techniques) != 0 {
		t.Errorf("techniques = %+v, want empty", got.Steps[0].Techniques)
	}

	if err := s.UnlinkTechniqueFromStep(ctx, step.ID, techID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second unlink err = %v, want ErrNotFound", err)
	}
}

func TestDeleteStep(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "delete-step-test", Title: "T", Version: "1.0"})
	step := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})
	techID := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	mustLinkTechnique(t, s, step.ID, techID, 0)

	if err := s.DeleteStep(ctx, step.ID); err != nil {
		t.Fatalf("DeleteStep: %v", err)
	}

	got, err := s.GetMethodology(ctx, m.ID)
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if len(got.Steps) != 0 {
		t.Errorf("steps = %+v, want empty after delete", got.Steps)
	}

	if err := s.DeleteStep(ctx, step.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestBindEngagementMethodology(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)

	m1 := mustCreateMethodology(t, s, MethodologyInput{Slug: "m1", Title: "M1", Version: "1.0"})
	m2 := mustCreateMethodology(t, s, MethodologyInput{Slug: "m2", Title: "M2", Version: "1.0"})

	if err := s.BindEngagementMethodology(ctx, engagement.ID, m1.ID); err != nil {
		t.Fatalf("Bind m1: %v", err)
	}
	got, err := s.GetEngagementMethodology(ctx, engagement.ID)
	if err != nil {
		t.Fatalf("GetEngagementMethodology: %v", err)
	}
	if got.ID != m1.ID {
		t.Errorf("bound = %s, want %s", got.ID, m1.ID)
	}

	if err := s.BindEngagementMethodology(ctx, engagement.ID, m2.ID); err != nil {
		t.Fatalf("Bind m2 (rebind): %v", err)
	}
	got, err = s.GetEngagementMethodology(ctx, engagement.ID)
	if err != nil {
		t.Fatalf("GetEngagementMethodology after rebind: %v", err)
	}
	if got.ID != m2.ID {
		t.Errorf("after rebind, bound = %s, want %s (second bind must replace the first)", got.ID, m2.ID)
	}
}

func TestGetEngagementMethodologyNotBound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)

	if _, err := s.GetEngagementMethodology(ctx, engagement.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestMethodologyIdentityConflict(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	mustCreateMethodology(t, s, MethodologyInput{Slug: "dup", Title: "T", Version: "1.0"})

	if _, err := s.CreateMethodology(ctx, MethodologyInput{Slug: "dup", Title: "T2", Version: "1.0"}); !errors.Is(err, ErrMethodologyIdentityConflict) {
		t.Errorf("err = %v, want ErrMethodologyIdentityConflict", err)
	}
	// A different version of the same slug is not a conflict.
	if _, err := s.CreateMethodology(ctx, MethodologyInput{Slug: "dup", Title: "T3", Version: "2.0"}); err != nil {
		t.Errorf("create with a different version: %v", err)
	}
}

func TestStepPositionConflict(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "pos-conflict", Title: "T", Version: "1.0"})
	mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})

	if _, err := s.AddStep(ctx, m.ID, MethodologyStepInput{Position: 0, Title: "B"}); !errors.Is(err, ErrStepPositionConflict) {
		t.Errorf("err = %v, want ErrStepPositionConflict", err)
	}
}

func TestTechniqueAlreadyLinked(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "dup-link", Title: "T", Version: "1.0"})
	step := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})
	techID := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	mustLinkTechnique(t, s, step.ID, techID, 0)

	if err := s.LinkTechniqueToStep(ctx, step.ID, techID, 1); !errors.Is(err, ErrTechniqueAlreadyLinked) {
		t.Errorf("err = %v, want ErrTechniqueAlreadyLinked", err)
	}
}

func TestGetMethodologyAmbiguousSlug(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	mustCreateMethodology(t, s, MethodologyInput{Slug: "shared", Title: "T", Version: "1.0"})
	mustCreateMethodology(t, s, MethodologyInput{Slug: "shared", Title: "T", Version: "2.0"})

	if _, err := s.GetMethodology(ctx, "shared"); !errors.Is(err, ErrMethodologyAmbiguousRef) {
		t.Errorf("err = %v, want ErrMethodologyAmbiguousRef", err)
	}
}

// TestDeleteMethodology proves the success path: a user-authored methodology, adopted by nobody
// and with no step in use, is removed along with its own steps (methodology_step's own ON DELETE
// CASCADE), and a second delete reports ErrNotFound rather than silently succeeding again.
func TestDeleteMethodology(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "delete-me", Title: "T", Version: "1.0"})
	mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})

	if err := s.DeleteMethodology(ctx, m.ID); err != nil {
		t.Fatalf("DeleteMethodology: %v", err)
	}

	if _, err := s.GetMethodology(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetMethodology after delete: err = %v, want ErrNotFound", err)
	}
	var stepCount int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM methodology_step WHERE methodology_id = ?`, m.ID,
	).Scan(&stepCount); err != nil {
		t.Fatalf("count steps: %v", err)
	}
	if stepCount != 0 {
		t.Errorf("step count = %d, want 0 (cascade)", stepCount)
	}

	if err := s.DeleteMethodology(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

// TestDeleteMethodologySystemOriginNotDeletable proves a system-origin methodology -- the embedded
// baseline ImportBundledMethodologies would only recreate -- is refused, left untouched.
func TestDeleteMethodologySystemOriginNotDeletable(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "system-methodology", Title: "T", Version: "1.0"})
	if _, err := s.db.ExecContext(ctx, `UPDATE methodology SET origin = 'system' WHERE id = ?`, m.ID); err != nil {
		t.Fatalf("mark methodology as system-origin: %v", err)
	}

	if err := s.DeleteMethodology(ctx, m.ID); !errors.Is(err, ErrMethodologyNotDeletable) {
		t.Errorf("err = %v, want ErrMethodologyNotDeletable", err)
	}
	if _, err := s.GetMethodology(ctx, m.ID); err != nil {
		t.Errorf("methodology should still exist after a refused delete: %v", err)
	}
}

// TestDeleteMethodologyAdoptedInUse proves a methodology an engagement has adopted
// (engagement_methodology) is refused rather than deleted out from under it.
func TestDeleteMethodologyAdoptedInUse(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "adopted", Title: "T", Version: "1.0"})
	if err := s.BindEngagementMethodology(ctx, engagement.ID, m.ID); err != nil {
		t.Fatalf("BindEngagementMethodology: %v", err)
	}

	if err := s.DeleteMethodology(ctx, m.ID); !errors.Is(err, ErrMethodologyInUse) {
		t.Errorf("err = %v, want ErrMethodologyInUse", err)
	}
	if _, err := s.GetMethodology(ctx, m.ID); err != nil {
		t.Errorf("methodology should still exist after a refused delete: %v", err)
	}
}

// TestDeleteMethodologyExecutionCoverageInUse proves a methodology with a step execution coverage
// already references is refused, the same protection methodology_step_id's own ON DELETE RESTRICT
// gives execution_coverage, checked here explicitly so the error names the reason.
func TestDeleteMethodologyExecutionCoverageInUse(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "covered", Title: "T", Version: "1.0"})
	step := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})
	techID := techniqueIDByExternalID(t, s, "TECH-CONF-001")
	mustLinkTechnique(t, s, step.ID, techID, 0)

	if _, err := s.SetExecutionCoverage(ctx, engagement.ID, asset.ID, step.ID, techID,
		ExecutionCoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetExecutionCoverage: %v", err)
	}

	if err := s.DeleteMethodology(ctx, m.ID); !errors.Is(err, ErrMethodologyInUse) {
		t.Errorf("err = %v, want ErrMethodologyInUse", err)
	}
	if _, err := s.GetMethodology(ctx, m.ID); err != nil {
		t.Errorf("methodology should still exist after a refused delete: %v", err)
	}
}

// TestDeleteMethodologyFindingTechniqueInUse proves a methodology with a step a finding_technique
// row references is refused, the same protection methodology_step_id's own ON DELETE RESTRICT
// gives finding_technique. The link is written directly via SQL rather than through LinkTechnique,
// which also upserts execution_coverage for the same cell (LinkTechnique's own doc comment: "an
// engagement that has a finding ... has, by definition, tested it") -- going through it here would
// exercise the execution_coverage guard too and leave the finding_technique guard itself unproven.
func TestDeleteMethodologyFindingTechniqueInUse(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)
	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	m := mustCreateMethodology(t, s, MethodologyInput{Slug: "in-finding", Title: "T", Version: "1.0"})
	step := mustAddStep(t, s, m.ID, MethodologyStepInput{Position: 0, Title: "A"})
	techID := techniqueIDByExternalID(t, s, "TECH-CONF-001")

	finding := mustCreateFinding(t, s, engagement.ID, asset.ID)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO finding_technique (id, finding_id, technique_id, methodology_step_id, position, created_at)
		VALUES (?, ?, ?, ?, 0, ?)`,
		s.ids.NewULID(time.Now().UTC()), finding.ID, techID, step.ID, formatTime(time.Now().UTC()),
	); err != nil {
		t.Fatalf("insert finding_technique link: %v", err)
	}

	if err := s.DeleteMethodology(ctx, m.ID); !errors.Is(err, ErrMethodologyInUse) {
		t.Errorf("err = %v, want ErrMethodologyInUse", err)
	}
	if _, err := s.GetMethodology(ctx, m.ID); err != nil {
		t.Errorf("methodology should still exist after a refused delete: %v", err)
	}
}
