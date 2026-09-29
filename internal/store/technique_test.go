// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// techniqueRow reads a technique row directly by external_id, for assertions this package's own
// write-only public API has no read method to satisfy -- reading techniques belongs to a later
// task, per TECHNIQUES-IMPORTER's own scope.
func techniqueRow(t *testing.T, s *Store, externalID string) (id, title, appliesToJSON, origin string, edited, ok bool) {
	t.Helper()
	err := s.db.QueryRowContext(context.Background(),
		`SELECT id, title, applies_to, origin, edited FROM technique WHERE external_id = ?`, externalID,
	).Scan(&id, &title, &appliesToJSON, &origin, &edited)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", "", false, false
	}
	if err != nil {
		t.Fatalf("query technique %s: %v", externalID, err)
	}
	return id, title, appliesToJSON, origin, edited, true
}

// techniqueKeywords reads keywords back for externalID, decoded from JSON -- TECHNIQUE-KEYWORDS' own
// read helper, kept separate from techniqueRow rather than added to its own five-value tuple, so the
// existing call sites that do not care about keywords stay untouched.
func techniqueKeywords(t *testing.T, s *Store, externalID string) []string {
	t.Helper()
	var keywordsJSON string
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT keywords FROM technique WHERE external_id = ?`, externalID,
	).Scan(&keywordsJSON); err != nil {
		t.Fatalf("query keywords of technique %s: %v", externalID, err)
	}
	var keywords []string
	if err := json.Unmarshal([]byte(keywordsJSON), &keywords); err != nil {
		t.Fatalf("decode keywords of technique %s: %v", externalID, err)
	}
	return keywords
}

func countTechniques(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), `SELECT count(*) FROM technique`).Scan(&n); err != nil {
		t.Fatalf("count technique: %v", err)
	}
	return n
}

func countTechniqueLocales(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), `SELECT count(*) FROM technique_locale`).Scan(&n); err != nil {
		t.Fatalf("count technique_locale: %v", err)
	}
	return n
}

func fetchMappings(t *testing.T, s *Store, techniqueID string) []TechniqueMapping {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT framework, code, coalesce(version, ''), coalesce(title, '')
		FROM technique_mapping WHERE technique_id = ? ORDER BY framework, code`, techniqueID,
	)
	if err != nil {
		t.Fatalf("query mappings of technique %s: %v", techniqueID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []TechniqueMapping
	for rows.Next() {
		var m TechniqueMapping
		if err := rows.Scan(&m.Framework, &m.Code, &m.Version, &m.Title); err != nil {
			t.Fatalf("scan mapping of technique %s: %v", techniqueID, err)
		}
		out = append(out, m)
	}
	return out
}

func fetchReferences(t *testing.T, s *Store, techniqueID string) []TechniqueReference {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT title, publisher, type, url FROM technique_reference WHERE technique_id = ? ORDER BY title`, techniqueID,
	)
	if err != nil {
		t.Fatalf("query references of technique %s: %v", techniqueID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []TechniqueReference
	for rows.Next() {
		var r TechniqueReference
		if err := rows.Scan(&r.Title, &r.Publisher, &r.Type, &r.URL); err != nil {
			t.Fatalf("scan reference of technique %s: %v", techniqueID, err)
		}
		out = append(out, r)
	}
	return out
}

// localeContent is fetchLocale's own result: technique_locale's seven translatable fields, JSON
// lists already decoded.
type localeContent struct {
	Objective      string
	Requirements   []string
	Procedure      []string
	SecureBehavior string
	Evidence       []string
	Safety         string
	Remediation    string
}

func fetchLocale(t *testing.T, s *Store, techniqueID, locale string) (localeContent, bool) {
	t.Helper()
	var lc localeContent
	var reqJSON, procJSON, evJSON string
	err := s.db.QueryRowContext(context.Background(), `
		SELECT objective, requirements, procedure, secure_behavior, evidence, safety, remediation
		FROM technique_locale WHERE technique_id = ? AND locale = ?`, techniqueID, locale,
	).Scan(&lc.Objective, &reqJSON, &procJSON, &lc.SecureBehavior, &evJSON, &lc.Safety, &lc.Remediation)
	if errors.Is(err, sql.ErrNoRows) {
		return localeContent{}, false
	}
	if err != nil {
		t.Fatalf("query locale %s of technique %s: %v", locale, techniqueID, err)
	}
	if err := json.Unmarshal([]byte(reqJSON), &lc.Requirements); err != nil {
		t.Fatalf("decode requirements: %v", err)
	}
	if err := json.Unmarshal([]byte(procJSON), &lc.Procedure); err != nil {
		t.Fatalf("decode procedure: %v", err)
	}
	if err := json.Unmarshal([]byte(evJSON), &lc.Evidence); err != nil {
		t.Fatalf("decode evidence: %v", err)
	}
	return lc, true
}

func TestUpsertTechnique(t *testing.T) {
	ctx := context.Background()

	t.Run("insert when absent", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		tech, outcome, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
			ExternalID: "TECH-TEST-001", Title: "Example", AppliesTo: []string{"web"}, Keywords: []string{"XSS"},
		})
		if err != nil {
			t.Fatalf("UpsertTechnique: %v", err)
		}
		if outcome != TechniqueInserted {
			t.Errorf("outcome = %v, want %v", outcome, TechniqueInserted)
		}
		if tech.Origin != "system" || tech.Edited {
			t.Errorf("origin/edited = %s/%v, want system/false", tech.Origin, tech.Edited)
		}
		if !reflect.DeepEqual(tech.AppliesTo, []string{"web"}) {
			t.Errorf("applies_to = %v, want [web]", tech.AppliesTo)
		}
		if !reflect.DeepEqual(tech.Keywords, []string{"XSS"}) {
			t.Errorf("keywords = %v, want [XSS]", tech.Keywords)
		}
	})

	t.Run("update when system and not edited", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		first, _, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
			ExternalID: "TECH-TEST-002", Title: "Old", AppliesTo: []string{"web"}, Keywords: []string{"old kw"},
		})
		if err != nil {
			t.Fatalf("UpsertTechnique (create): %v", err)
		}

		second, outcome, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
			ExternalID: "TECH-TEST-002", Title: "New", AppliesTo: []string{"rest_api"}, Keywords: []string{"new kw"},
		})
		if err != nil {
			t.Fatalf("UpsertTechnique (update): %v", err)
		}
		if outcome != TechniqueUpdated {
			t.Errorf("outcome = %v, want %v", outcome, TechniqueUpdated)
		}
		if second.ID != first.ID {
			t.Errorf("id changed across update: %s -> %s", first.ID, second.ID)
		}
		if second.Title != "New" {
			t.Errorf("title = %q, want %q", second.Title, "New")
		}
		if !reflect.DeepEqual(second.AppliesTo, []string{"rest_api"}) {
			t.Errorf("applies_to = %v, want [rest_api]", second.AppliesTo)
		}
		if !reflect.DeepEqual(second.Keywords, []string{"new kw"}) {
			t.Errorf(
				"keywords = %v, want [new kw] -- a reimport must backfill keywords like every other spine field",
				second.Keywords,
			)
		}
	})

	t.Run("skip when origin is user", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		id := s.ids.NewULID(time.Now().UTC())
		now := formatTime(time.Now().UTC())
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO technique (id, external_id, title, applies_to, keywords, origin, edited, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'user', 0, ?, ?)`,
			id, "TECH-TEST-003", "User authored", `["web"]`, `["mine"]`, now, now,
		); err != nil {
			t.Fatalf("insert user-authored technique: %v", err)
		}

		tech, outcome, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
			ExternalID: "TECH-TEST-003", Title: "Seed would overwrite", AppliesTo: []string{"rest_api"},
			Keywords: []string{"seed would overwrite"},
		})
		if err != nil {
			t.Fatalf("UpsertTechnique: %v", err)
		}
		if outcome != TechniqueSkipped {
			t.Errorf("outcome = %v, want %v", outcome, TechniqueSkipped)
		}
		if tech.Title != "User authored" {
			t.Errorf("title = %q, want unchanged %q", tech.Title, "User authored")
		}
		if !reflect.DeepEqual(tech.Keywords, []string{"mine"}) {
			t.Errorf("keywords = %v, want unchanged [mine]", tech.Keywords)
		}
	})

	t.Run("skip when edited", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		first, _, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
			ExternalID: "TECH-TEST-004", Title: "Seed title", AppliesTo: []string{"web"}, Keywords: []string{"seed kw"},
		})
		if err != nil {
			t.Fatalf("UpsertTechnique (create): %v", err)
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE technique SET edited = 1, title = 'Customised', keywords = '["customised kw"]' WHERE id = ?`, first.ID,
		); err != nil {
			t.Fatalf("mark technique edited: %v", err)
		}

		tech, outcome, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
			ExternalID: "TECH-TEST-004", Title: "Seed would overwrite", AppliesTo: []string{"graphql"},
			Keywords: []string{"seed would overwrite"},
		})
		if err != nil {
			t.Fatalf("UpsertTechnique: %v", err)
		}
		if !reflect.DeepEqual(tech.Keywords, []string{"customised kw"}) {
			t.Errorf("keywords = %v, want unchanged [customised kw]", tech.Keywords)
		}
		if outcome != TechniqueSkipped {
			t.Errorf("outcome = %v, want %v", outcome, TechniqueSkipped)
		}
		if tech.Title != "Customised" {
			t.Errorf("title = %q, want unchanged %q", tech.Title, "Customised")
		}
	})
}

func TestReplaceTechniqueMappingsAndReferences(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	tech, _, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
		ExternalID: "TECH-TEST-010", Title: "Example", AppliesTo: []string{"web"},
	})
	if err != nil {
		t.Fatalf("UpsertTechnique: %v", err)
	}

	// In fetchMappings' own ORDER BY framework, code order: CWE sorts before WSTG.
	mappings := []TechniqueMapping{
		{Framework: "CWE", Code: "CWE-319", Title: "Cleartext Transmission of Sensitive Information"},
		{Framework: "WSTG", Code: "WSTG-CONF-07", Version: "4.2"},
	}
	if err := s.ReplaceTechniqueMappings(ctx, tech.ID, mappings); err != nil {
		t.Fatalf("ReplaceTechniqueMappings: %v", err)
	}
	got := fetchMappings(t, s, tech.ID)
	for i := range got {
		got[i].ID = ""
	}
	if !reflect.DeepEqual(got, mappings) {
		t.Errorf("mappings = %+v, want %+v", got, mappings)
	}

	// Replacing again with a smaller set drops what is no longer present, not merges.
	if err := s.ReplaceTechniqueMappings(ctx, tech.ID, mappings[:1]); err != nil {
		t.Fatalf("ReplaceTechniqueMappings (shrink): %v", err)
	}
	if got := fetchMappings(t, s, tech.ID); len(got) != 1 {
		t.Errorf("mappings count = %d, want 1 after shrinking replace", len(got))
	}

	refs := []TechniqueReference{
		{Title: "HTTP Headers Cheat Sheet", Publisher: "OWASP", Type: "guide", URL: "https://example.invalid/headers"},
	}
	if err := s.ReplaceTechniqueReferences(ctx, tech.ID, refs); err != nil {
		t.Fatalf("ReplaceTechniqueReferences: %v", err)
	}
	gotRefs := fetchReferences(t, s, tech.ID)
	for i := range gotRefs {
		gotRefs[i].ID = ""
	}
	if !reflect.DeepEqual(gotRefs, refs) {
		t.Errorf("references = %+v, want %+v", gotRefs, refs)
	}
}

func TestUpsertTechniqueLocale(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	tech, _, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
		ExternalID: "TECH-TEST-020", Title: "Example", AppliesTo: []string{"web"},
	})
	if err != nil {
		t.Fatalf("UpsertTechnique: %v", err)
	}

	in := TechniqueLocaleInput{
		Locale: "en", Objective: "Determine whether X is exploitable.",
		Requirements: []string{"Authorized access"}, Procedure: []string{"Step one", "Step two"},
		SecureBehavior: "The target rejects the attempt.", Evidence: []string{"Screenshot"},
		Safety: "Do not disrupt service.", Remediation: "Fix the thing.",
	}
	if err := s.UpsertTechniqueLocale(ctx, tech.ID, in); err != nil {
		t.Fatalf("UpsertTechniqueLocale (insert): %v", err)
	}
	got, ok := fetchLocale(t, s, tech.ID, "en")
	if !ok {
		t.Fatalf("locale en not found after insert")
	}
	want := localeContent{
		Objective: in.Objective, Requirements: in.Requirements, Procedure: in.Procedure,
		SecureBehavior: in.SecureBehavior, Evidence: in.Evidence, Safety: in.Safety, Remediation: in.Remediation,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("locale = %+v, want %+v", got, want)
	}

	// A second write to the same (technique_id, locale) overwrites wholesale.
	in.Objective = "Revised objective."
	in.Requirements = []string{"Authorized access", "A second requirement"}
	if err := s.UpsertTechniqueLocale(ctx, tech.ID, in); err != nil {
		t.Fatalf("UpsertTechniqueLocale (update): %v", err)
	}
	got, ok = fetchLocale(t, s, tech.ID, "en")
	if !ok {
		t.Fatalf("locale en not found after update")
	}
	if got.Objective != "Revised objective." {
		t.Errorf("objective = %q, want %q", got.Objective, "Revised objective.")
	}
	if !reflect.DeepEqual(got.Requirements, in.Requirements) {
		t.Errorf("requirements = %v, want %v", got.Requirements, in.Requirements)
	}
	if got := countTechniqueLocales(t, s); got != 1 {
		t.Errorf("technique_locale count = %d, want 1 (overwrite, not a second row)", got)
	}
}

func TestImportBundledTechniques(t *testing.T) {
	ctx := context.Background()

	t.Run("initial import populates the catalogue", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		result, err := ImportBundledTechniques(ctx, s)
		if err != nil {
			t.Fatalf("ImportBundledTechniques: %v", err)
		}
		if result.Inserted != 103 || result.Updated != 0 || result.Skipped != 0 {
			t.Errorf("result = %+v, want {Inserted:103 Updated:0 Skipped:0}", result)
		}
		if got := countTechniques(t, s); got != 103 {
			t.Errorf("technique count = %d, want 103", got)
		}
		if got := countTechniqueLocales(t, s); got != 206 {
			t.Errorf("technique_locale count = %d, want 206 (103 techniques x 2 locales)", got)
		}

		id, title, appliesToJSON, origin, edited, ok := techniqueRow(t, s, "TECH-CONF-001")
		if !ok {
			t.Fatalf("TECH-CONF-001 not found")
		}
		if origin != "system" || edited {
			t.Errorf("origin/edited = %s/%v, want system/false", origin, edited)
		}
		if title != "Security Configuration and Transport Controls Testing" {
			t.Errorf("title = %q", title)
		}
		var appliesTo []string
		if err := json.Unmarshal([]byte(appliesToJSON), &appliesTo); err != nil {
			t.Fatalf("decode applies_to: %v", err)
		}
		if !reflect.DeepEqual(appliesTo, []string{"web", "rest_api", "graphql"}) {
			t.Errorf("applies_to = %v", appliesTo)
		}

		if got := len(fetchMappings(t, s, id)); got != 11 {
			t.Errorf("mappings count = %d, want 11", got)
		}
		if got := len(fetchReferences(t, s, id)); got != 3 {
			t.Errorf("references count = %d, want 3", got)
		}

		// TECH-CONF-001 authors no keywords of its own (its title already gives a search enough to
		// match on); TECH-INPV-001 does (task TECHNIQUE-KEYWORDS), so this is also the proof that a
		// real, bundled technique's own keywords survive the import, not just an inline fixture's.
		if got := techniqueKeywords(t, s, "TECH-CONF-001"); len(got) != 0 {
			t.Errorf("TECH-CONF-001 keywords = %v, want none authored", got)
		}
		if got := techniqueKeywords(t, s, "TECH-INPV-001"); !reflect.DeepEqual(got, []string{
			"SQLi", "SQL injection", "injection SQL", "blind SQL",
		}) {
			t.Errorf("TECH-INPV-001 keywords = %v, want the catalogue's own SQLi aliases", got)
		}
	})

	t.Run("keywords backfill on reimport of a system, non-edited technique", func(t *testing.T) {
		// Simulates an installation that imported the catalogue before task TECHNIQUE-KEYWORDS
		// existed: TECH-INPV-001 already present, origin=system, edited=false, but with no keywords
		// (the migration's own DEFAULT '[]' for every pre-existing row). A reimport must backfill
		// keywords exactly like it already backfills title and applies_to for the same provenance.
		s := newTestStoreWithSchema(t)
		id := s.ids.NewULID(time.Now().UTC())
		now := formatTime(time.Now().UTC())
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO technique (id, external_id, title, applies_to, keywords, origin, edited, created_at, updated_at)
			VALUES (?, 'TECH-INPV-001', 'stale title', '[]', '[]', 'system', 0, ?, ?)`,
			id, now, now,
		); err != nil {
			t.Fatalf("insert pre-existing technique with no keywords: %v", err)
		}

		result, err := ImportBundledTechniques(ctx, s)
		if err != nil {
			t.Fatalf("ImportBundledTechniques: %v", err)
		}
		if result.Updated == 0 {
			t.Errorf("result = %+v, want at least one updated", result)
		}

		got := techniqueKeywords(t, s, "TECH-INPV-001")
		want := []string{"SQLi", "SQL injection", "injection SQL", "blind SQL"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("keywords after reimport = %v, want backfilled to %v", got, want)
		}
	})

	t.Run("reimport is idempotent", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		if _, err := ImportBundledTechniques(ctx, s); err != nil {
			t.Fatalf("first import: %v", err)
		}
		beforeTechniques := countTechniques(t, s)
		beforeLocales := countTechniqueLocales(t, s)

		result, err := ImportBundledTechniques(ctx, s)
		if err != nil {
			t.Fatalf("second import: %v", err)
		}
		if result.Inserted != 0 || result.Updated != 103 || result.Skipped != 0 {
			t.Errorf("result = %+v, want {Inserted:0 Updated:103 Skipped:0}", result)
		}
		if got := countTechniques(t, s); got != beforeTechniques {
			t.Errorf("technique count changed across reimport: %d -> %d", beforeTechniques, got)
		}
		if got := countTechniqueLocales(t, s); got != beforeLocales {
			t.Errorf("technique_locale count changed across reimport: %d -> %d", beforeLocales, got)
		}
	})

	t.Run("edited technique is preserved byte for byte on reimport", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		if _, err := ImportBundledTechniques(ctx, s); err != nil {
			t.Fatalf("first import: %v", err)
		}

		id, _, _, _, _, ok := techniqueRow(t, s, "TECH-CONF-001")
		if !ok {
			t.Fatalf("TECH-CONF-001 not found")
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE technique SET edited = 1, title = 'Minha versão customizada' WHERE id = ?`, id,
		); err != nil {
			t.Fatalf("mark technique edited: %v", err)
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE technique_locale SET objective = 'Objetivo customizado' WHERE technique_id = ? AND locale = 'en'`, id,
		); err != nil {
			t.Fatalf("customise en locale: %v", err)
		}

		beforeMappings := fetchMappings(t, s, id)
		beforeRefs := fetchReferences(t, s, id)
		beforeEN, _ := fetchLocale(t, s, id, "en")

		result, err := ImportBundledTechniques(ctx, s)
		if err != nil {
			t.Fatalf("reimport: %v", err)
		}
		if result.Skipped == 0 {
			t.Errorf("result = %+v, want at least one skipped", result)
		}

		_, title, _, origin, edited, ok := techniqueRow(t, s, "TECH-CONF-001")
		if !ok {
			t.Fatalf("TECH-CONF-001 disappeared")
		}
		if title != "Minha versão customizada" {
			t.Errorf("title = %q, want preserved customisation", title)
		}
		if origin != "system" || !edited {
			t.Errorf("origin/edited = %s/%v, want system/true", origin, edited)
		}

		afterMappings := fetchMappings(t, s, id)
		afterRefs := fetchReferences(t, s, id)
		afterEN, _ := fetchLocale(t, s, id, "en")
		if !reflect.DeepEqual(beforeMappings, afterMappings) {
			t.Errorf("mappings changed across reimport of an edited technique")
		}
		if !reflect.DeepEqual(beforeRefs, afterRefs) {
			t.Errorf("references changed across reimport of an edited technique")
		}
		if !reflect.DeepEqual(beforeEN, afterEN) {
			t.Errorf("en locale changed across reimport of an edited technique: %+v -> %+v", beforeEN, afterEN)
		}
		if afterEN.Objective != "Objetivo customizado" {
			t.Errorf("en objective = %q, want preserved customisation", afterEN.Objective)
		}
	})

	t.Run("user-authored technique is untouched", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		if _, err := ImportBundledTechniques(ctx, s); err != nil {
			t.Fatalf("first import: %v", err)
		}

		id, _, _, _, _, ok := techniqueRow(t, s, "TECH-CONF-001")
		if !ok {
			t.Fatalf("TECH-CONF-001 not found")
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE technique SET origin = 'user', title = 'Minha própria técnica' WHERE id = ?`, id,
		); err != nil {
			t.Fatalf("mark technique user-authored: %v", err)
		}

		result, err := ImportBundledTechniques(ctx, s)
		if err != nil {
			t.Fatalf("reimport: %v", err)
		}
		if result.Skipped == 0 {
			t.Errorf("result = %+v, want at least one skipped", result)
		}

		_, title, _, origin, _, ok := techniqueRow(t, s, "TECH-CONF-001")
		if !ok {
			t.Fatalf("TECH-CONF-001 disappeared")
		}
		if origin != "user" || title != "Minha própria técnica" {
			t.Errorf("origin/title = %s/%q, want user/preserved", origin, title)
		}
	})

	t.Run("technique_locale rows correct by language", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		if _, err := ImportBundledTechniques(ctx, s); err != nil {
			t.Fatalf("import: %v", err)
		}

		id, _, _, _, _, ok := techniqueRow(t, s, "TECH-CONF-001")
		if !ok {
			t.Fatalf("TECH-CONF-001 not found")
		}

		en, ok := fetchLocale(t, s, id, "en")
		if !ok {
			t.Fatalf("en locale missing")
		}
		// "pt-BR", not "pt-br": fetchLocale matches the stored spelling exactly, on purpose, so
		// this is also the assertion that the import writes the catalogue's own declared locale
		// verbatim -- the BCP 47 form the interface asks for (task LOCALE-MATCH).
		ptbr, ok := fetchLocale(t, s, id, "pt-BR")
		if !ok {
			t.Fatalf("pt-BR locale missing")
		}

		if !strings.Contains(en.Objective, "transport security") {
			t.Errorf("en objective = %q, want it to mention transport security", en.Objective)
		}
		if en.Objective == "" || ptbr.Objective == "" {
			t.Errorf("empty objective: en=%q pt-br=%q", en.Objective, ptbr.Objective)
		}
		if en.Objective == ptbr.Objective {
			t.Errorf("en and pt-br objectives are identical, want distinct translations")
		}
		if len(en.Requirements) == 0 || len(ptbr.Requirements) == 0 {
			t.Errorf("empty requirements: en=%v pt-br=%v", en.Requirements, ptbr.Requirements)
		}
	})
}
