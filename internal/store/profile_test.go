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
