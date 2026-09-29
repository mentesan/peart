// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func insertRawReportProfile(t *testing.T, s *Store, id string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO report_profile (
			id, slug, name, is_builtin, chain_mode, coverage_detail, watermark_text, confidentiality_label,
			created_at, updated_at
		) VALUES (?, ?, ?, 0, 'summary', 'category', 'CONFIDENTIAL', 'Client Eyes Only', ?, ?)`,
		id, id, id, now, now,
	)
	if err != nil {
		t.Fatalf("insert report_profile: %v", err)
	}
}

func TestGetReportProfile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	insertRawReportProfile(t, s, "profile-1")

	got, err := s.GetReportProfile(ctx, "profile-1")
	if err != nil {
		t.Fatalf("GetReportProfile: %v", err)
	}
	wrong := got.ID != "profile-1" || got.ChainMode != domain.ChainModeSummary ||
		got.CoverageDetail != domain.CoverageDetailCategory
	if wrong {
		t.Fatalf("got = %+v", got)
	}
	if got.WatermarkText != "CONFIDENTIAL" || got.ConfidentialityLabel != "Client Eyes Only" {
		t.Fatalf("got = %+v", got)
	}
	if got.IsBuiltin {
		t.Error("IsBuiltin = true, want false")
	}
}

func TestGetReportProfileNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if _, err := s.GetReportProfile(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestListReportProfileSectionsOrderedByPosition(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	insertRawReportProfile(t, s, "profile-1")

	for _, row := range []struct {
		key     string
		enabled bool
		pos     int
	}{
		{"glossary", true, 2},
		{"attack_chains", true, 0},
		{"residual_risks", false, 1},
	} {
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO report_profile_section (profile_id, section_key, enabled, position) VALUES (?, ?, ?, ?)`,
			"profile-1", row.key, row.enabled, row.pos,
		); err != nil {
			t.Fatalf("insert report_profile_section: %v", err)
		}
	}

	got, err := s.ListReportProfileSections(ctx, "profile-1")
	if err != nil {
		t.Fatalf("ListReportProfileSections: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d sections, want 3", len(got))
	}
	wantOrder := []string{"attack_chains", "residual_risks", "glossary"}
	for i, key := range wantOrder {
		if got[i].SectionKey != key {
			t.Errorf("got[%d].SectionKey = %q, want %q", i, got[i].SectionKey, key)
		}
	}
	if got[1].Enabled {
		t.Error("residual_risks.Enabled = true, want false")
	}
}

func TestListReportProfileSectionsEmptyByDefault(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	insertRawReportProfile(t, s, "profile-1")

	got, err := s.ListReportProfileSections(ctx, "profile-1")
	if err != nil {
		t.Fatalf("ListReportProfileSections: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got = %+v, want none", got)
	}
}

func TestListReportProfileFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	insertRawReportProfile(t, s, "profile-1")

	for key, enabled := range map[string]bool{"cvss_vector": true, "chain_note": false} {
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO report_profile_field (profile_id, field_key, enabled) VALUES (?, ?, ?)`,
			"profile-1", key, enabled,
		); err != nil {
			t.Fatalf("insert report_profile_field: %v", err)
		}
	}

	got, err := s.ListReportProfileFields(ctx, "profile-1")
	if err != nil {
		t.Fatalf("ListReportProfileFields: %v", err)
	}
	if got["cvss_vector"] != true || got["chain_note"] != false {
		t.Fatalf("got = %+v", got)
	}
	if len(got) != 2 {
		t.Fatalf("got = %+v, want exactly 2 entries", got)
	}
}

func TestListReportProfileFieldOverridesIsSparse(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f, err := s.CreateFinding(ctx, e.ID, FindingInput{
		AssetID: a.ID, Title: "x", Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	insertRawReportProfile(t, s, "profile-1")

	got, err := s.ListReportProfileFieldOverrides(ctx, "profile-1", f.ID)
	if err != nil {
		t.Fatalf("ListReportProfileFieldOverrides: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got = %+v, want none: no override rows inserted", got)
	}

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO report_profile_field_override (profile_id, finding_id, field_key, visible) VALUES (?, ?, ?, ?)`,
		"profile-1", f.ID, "chain_note", true,
	); err != nil {
		t.Fatalf("insert report_profile_field_override: %v", err)
	}

	got, err = s.ListReportProfileFieldOverrides(ctx, "profile-1", f.ID)
	if err != nil {
		t.Fatalf("ListReportProfileFieldOverrides: %v", err)
	}
	if len(got) != 1 || got["chain_note"] != true {
		t.Fatalf("got = %+v", got)
	}
}

func TestProfileSlug(t *testing.T) {
	tests := []struct{ name, want string }{
		{"Técnico completo", "t-cnico-completo"},
		{"  Executivo  ", "executivo"},
		{"Reteste!!", "reteste"},
		{"a---b", "a-b"},
	}
	for _, tt := range tests {
		if got := profileSlug(tt.name); got != tt.want {
			t.Errorf("profileSlug(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestCreateReportProfile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	locale := "pt-BR"

	got, err := s.CreateReportProfile(ctx, ReportProfileInput{
		Name: "Time-boxed", ChainMode: domain.ChainModeSummary, CoverageDetail: domain.CoverageDetailCategory,
		Locale: &locale, WatermarkText: "DRAFT", ConfidentialityLabel: "Internal",
		Sections: []ReportProfileSection{
			{SectionKey: "attack_chains", Enabled: true, Position: 0},
			{SectionKey: "glossary", Enabled: false, Position: 1},
		},
		Fields: map[string]bool{"cvss_vector": true, "chain_note": false},
	})
	if err != nil {
		t.Fatalf("CreateReportProfile: %v", err)
	}
	if got.ID == "" || got.Slug != "time-boxed" || got.IsBuiltin {
		t.Fatalf("got = %+v", got)
	}

	sections, err := s.ListReportProfileSections(ctx, got.ID)
	if err != nil {
		t.Fatalf("ListReportProfileSections: %v", err)
	}
	if len(sections) != 1 || sections[0].SectionKey != "attack_chains" {
		t.Fatalf("sections = %+v, want only attack_chains persisted", sections)
	}

	fields, err := s.ListReportProfileFields(ctx, got.ID)
	if err != nil {
		t.Fatalf("ListReportProfileFields: %v", err)
	}
	if len(fields) != 1 || !fields["cvss_vector"] {
		t.Fatalf("fields = %+v, want only cvss_vector persisted", fields)
	}
}

func TestCreateReportProfileSlugConflict(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	in := ReportProfileInput{Name: "Duplicate"}
	if _, err := s.CreateReportProfile(ctx, in); err != nil {
		t.Fatalf("first CreateReportProfile: %v", err)
	}
	if _, err := s.CreateReportProfile(ctx, in); !errors.Is(err, ErrProfileSlugConflict) {
		t.Fatalf("err = %v, want ErrProfileSlugConflict", err)
	}
}

func TestUpdateReportProfile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	created, err := s.CreateReportProfile(ctx, ReportProfileInput{
		Name: "Draft", ChainMode: domain.ChainModeNone, CoverageDetail: domain.CoverageDetailNone,
		Sections: []ReportProfileSection{{SectionKey: "glossary", Enabled: true, Position: 0}},
	})
	if err != nil {
		t.Fatalf("CreateReportProfile: %v", err)
	}

	updated, err := s.UpdateReportProfile(ctx, created.ID, ReportProfileInput{
		Name: "Final", ChainMode: domain.ChainModeFull, CoverageDetail: domain.CoverageDetailItem,
		Sections: []ReportProfileSection{{SectionKey: "attack_chains", Enabled: true, Position: 0}},
	})
	if err != nil {
		t.Fatalf("UpdateReportProfile: %v", err)
	}
	if updated.Name != "Final" || updated.ChainMode != domain.ChainModeFull {
		t.Fatalf("got = %+v", updated)
	}

	sections, err := s.ListReportProfileSections(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListReportProfileSections: %v", err)
	}
	if len(sections) != 1 || sections[0].SectionKey != "attack_chains" {
		t.Fatalf("sections = %+v, want the old glossary row replaced by attack_chains", sections)
	}
}

func TestUpdateReportProfileRefusedForBuiltin(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	insertRawBuiltinReportProfile(t, s, "builtin-1")

	_, err := s.UpdateReportProfile(ctx, "builtin-1", ReportProfileInput{Name: "Hacked"})
	if !errors.Is(err, ErrBuiltinReportProfile) {
		t.Fatalf("err = %v, want ErrBuiltinReportProfile", err)
	}
}

func TestDeleteReportProfile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	created, err := s.CreateReportProfile(ctx, ReportProfileInput{Name: "Disposable"})
	if err != nil {
		t.Fatalf("CreateReportProfile: %v", err)
	}

	if err := s.DeleteReportProfile(ctx, created.ID); err != nil {
		t.Fatalf("DeleteReportProfile: %v", err)
	}
	if _, err := s.GetReportProfile(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound after delete", err)
	}
}

func TestDeleteReportProfileRefusedForBuiltin(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	insertRawBuiltinReportProfile(t, s, "builtin-1")

	if err := s.DeleteReportProfile(ctx, "builtin-1"); !errors.Is(err, ErrBuiltinReportProfile) {
		t.Fatalf("err = %v, want ErrBuiltinReportProfile", err)
	}
}

func TestDeleteReportProfileRefusedWhenAssignedToAnEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	created, err := s.CreateReportProfile(ctx, ReportProfileInput{Name: "In use"})
	if err != nil {
		t.Fatalf("CreateReportProfile: %v", err)
	}
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE engagement SET portal_profile_id = ? WHERE id = ?`, created.ID, e.ID,
	); err != nil {
		t.Fatalf("set portal_profile_id: %v", err)
	}

	if err := s.DeleteReportProfile(ctx, created.ID); !errors.Is(err, ErrReportProfileInUse) {
		t.Fatalf("err = %v, want ErrReportProfileInUse", err)
	}
}

func TestSetReportProfileFieldOverridesReplacesThePreviousSet(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f, err := s.CreateFinding(ctx, e.ID, FindingInput{
		AssetID: a.ID, Title: "x", Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	insertRawReportProfile(t, s, "profile-1")

	if err := s.SetReportProfileFieldOverrides(ctx, "profile-1", f.ID, map[string]bool{"cvss_vector": true}); err != nil {
		t.Fatalf("SetReportProfileFieldOverrides: %v", err)
	}
	if err := s.SetReportProfileFieldOverrides(ctx, "profile-1", f.ID, map[string]bool{"chain_note": false}); err != nil {
		t.Fatalf("SetReportProfileFieldOverrides (second call): %v", err)
	}

	got, err := s.ListReportProfileFieldOverrides(ctx, "profile-1", f.ID)
	if err != nil {
		t.Fatalf("ListReportProfileFieldOverrides: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got = %+v, want the first call's row gone", got)
	}
	if visible, ok := got["chain_note"]; !ok || visible {
		t.Fatalf("got = %+v", got)
	}
}

func TestListReportProfilesOrdersBuiltinFirst(t *testing.T) {
	ctx := context.Background()
	// A fresh schema already carries the three profiles migrations/0007 seeds
	// (TestMigrateSeedsTheThreeBuiltinReportProfiles asserts on those directly); this test only
	// adds one more of each kind and checks that every built-in row, seeded or not, sorts before
	// every custom one.
	s := newTestStoreWithSchema(t)
	insertRawReportProfile(t, s, "custom-1")
	insertRawBuiltinReportProfile(t, s, "builtin-1")

	got, err := s.ListReportProfiles(ctx)
	if err != nil {
		t.Fatalf("ListReportProfiles: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("got %d profiles, want 5 (3 seeded + 2 inserted by this test)", len(got))
	}
	firstCustom := -1
	for i, p := range got {
		if !p.IsBuiltin {
			firstCustom = i
			break
		}
	}
	if firstCustom == -1 {
		t.Fatalf("got = %+v, want at least one non-builtin profile", got)
	}
	for i, p := range got {
		if p.IsBuiltin != (i < firstCustom) {
			t.Fatalf("got[%d] = %+v out of order: every built-in profile must sort before every custom one", i, p)
		}
	}
}

func TestMigrateSeedsTheThreeBuiltinReportProfiles(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	got, err := s.ListReportProfiles(ctx)
	if err != nil {
		t.Fatalf("ListReportProfiles: %v", err)
	}
	wantSlugs := map[string]bool{"executivo": true, "tecnico-completo": true, "reteste": true}
	found := map[string]bool{}
	for _, p := range got {
		if !p.IsBuiltin {
			t.Fatalf("got a non-builtin profile on a fresh schema: %+v", p)
		}
		found[p.Slug] = true
		_, updateErr := s.UpdateReportProfile(ctx, p.ID, ReportProfileInput{Name: "hacked"})
		if !errors.Is(updateErr, ErrBuiltinReportProfile) {
			t.Errorf("UpdateReportProfile(%s): err = %v, want ErrBuiltinReportProfile", p.Slug, updateErr)
		}
		if err := s.DeleteReportProfile(ctx, p.ID); !errors.Is(err, ErrBuiltinReportProfile) {
			t.Errorf("DeleteReportProfile(%s): err = %v, want ErrBuiltinReportProfile", p.Slug, err)
		}
	}
	for slug := range wantSlugs {
		if !found[slug] {
			t.Errorf("missing seeded profile with slug %q", slug)
		}
	}
}

func insertRawBuiltinReportProfile(t *testing.T, s *Store, id string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO report_profile (
			id, slug, name, is_builtin, chain_mode, coverage_detail, watermark_text, confidentiality_label,
			created_at, updated_at
		) VALUES (?, ?, ?, 1, 'none', 'none', '', '', ?, ?)`,
		id, id, id, now, now,
	)
	if err != nil {
		t.Fatalf("insert built-in report_profile: %v", err)
	}
}
