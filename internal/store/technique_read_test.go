package store

import (
	"context"
	"reflect"
	"testing"
)

// newTechniqueLibrary returns a Store already populated by ImportBundledTechniques, the shared
// fixture every read test below builds on.
func newTechniqueLibrary(t *testing.T) *Store {
	t.Helper()
	s := newTestStoreWithSchema(t)
	if _, err := ImportBundledTechniques(context.Background(), s); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	return s
}

func TestListTechniques(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)

	list, err := s.ListTechniques(ctx, "en")
	if err != nil {
		t.Fatalf("ListTechniques: %v", err)
	}
	if len(list) != 99 {
		t.Fatalf("len(list) = %d, want 99", len(list))
	}

	for i := 1; i < len(list); i++ {
		if list[i-1].ExternalID >= list[i].ExternalID {
			t.Fatalf("not ordered by external_id: %q before %q", list[i-1].ExternalID, list[i].ExternalID)
		}
	}

	var confOne *TechniqueSummary
	for i := range list {
		if list[i].ExternalID == "TECH-CONF-001" {
			confOne = &list[i]
		}
	}
	if confOne == nil {
		t.Fatalf("TECH-CONF-001 not found in list")
	}
	if confOne.Title != "Security Configuration and Transport Controls Testing" {
		t.Errorf("title = %q", confOne.Title)
	}
	if !reflect.DeepEqual(confOne.AppliesTo, []string{"web", "rest_api", "graphql"}) {
		t.Errorf("applies_to = %v", confOne.AppliesTo)
	}
}

func TestGetTechnique(t *testing.T) {
	ctx := context.Background()

	t.Run("en and pt-br return the right locale content", func(t *testing.T) {
		s := newTechniqueLibrary(t)

		en, err := s.GetTechnique(ctx, "TECH-CONF-001", "en")
		if err != nil {
			t.Fatalf("GetTechnique en: %v", err)
		}
		if en.ServedLocale != "en" {
			t.Errorf("ServedLocale = %q, want en", en.ServedLocale)
		}
		if en.ExternalID != "TECH-CONF-001" || en.Origin != "system" {
			t.Errorf("external_id/origin = %s/%s", en.ExternalID, en.Origin)
		}
		if en.Objective == "" {
			t.Errorf("en objective is empty")
		}

		ptbr, err := s.GetTechnique(ctx, "TECH-CONF-001", "pt-br")
		if err != nil {
			t.Fatalf("GetTechnique pt-br: %v", err)
		}
		if ptbr.ServedLocale != "pt-br" {
			t.Errorf("ServedLocale = %q, want pt-br", ptbr.ServedLocale)
		}
		if ptbr.Objective == "" {
			t.Errorf("pt-br objective is empty")
		}
		if ptbr.Objective == en.Objective {
			t.Errorf("pt-br objective identical to en, want a distinct translation")
		}
		// The spine is identical regardless of which locale was served.
		if en.Title != ptbr.Title || !reflect.DeepEqual(en.AppliesTo, ptbr.AppliesTo) {
			t.Errorf("spine differs across locales: en=%+v pt-br=%+v", en, ptbr)
		}
	})

	t.Run("unknown locale falls back to en and reports it", func(t *testing.T) {
		s := newTechniqueLibrary(t)

		got, err := s.GetTechnique(ctx, "TECH-CONF-001", "fr")
		if err != nil {
			t.Fatalf("GetTechnique fr: %v", err)
		}
		if got.ServedLocale != "en" {
			t.Errorf("ServedLocale = %q, want en (fallback)", got.ServedLocale)
		}
		want, err := s.GetTechnique(ctx, "TECH-CONF-001", "en")
		if err != nil {
			t.Fatalf("GetTechnique en: %v", err)
		}
		if got.Objective != want.Objective {
			t.Errorf("fallback content does not match a direct en read: %q vs %q", got.Objective, want.Objective)
		}
	})

	t.Run("WSTG, ASVS and CWE mappings resolve to the right display title", func(t *testing.T) {
		s := newTechniqueLibrary(t)

		got, err := s.GetTechnique(ctx, "TECH-CONF-001", "en")
		if err != nil {
			t.Fatalf("GetTechnique: %v", err)
		}

		byCode := make(map[string]TechniqueMappingView, len(got.Mappings))
		for _, m := range got.Mappings {
			byCode[m.Framework+"/"+m.Code] = m
		}

		wstg, ok := byCode["WSTG/WSTG-CONF-07"]
		if !ok {
			t.Fatalf("mapping WSTG-CONF-07 not found")
		}
		if wstg.DisplayTitle != "Test HTTP Strict Transport Security" {
			t.Errorf("WSTG-CONF-07 display_title = %q, want %q", wstg.DisplayTitle, "Test HTTP Strict Transport Security")
		}

		var foundASVS, foundCWE bool
		for _, m := range got.Mappings {
			switch m.Framework {
			case "ASVS":
				foundASVS = true
				if m.DisplayTitle == "" || m.DisplayTitle == m.Code {
					t.Errorf("ASVS mapping %s did not resolve a catalogue title, display_title = %q", m.Code, m.DisplayTitle)
				}
			case "CWE":
				foundCWE = true
				if m.DisplayTitle != m.Title {
					t.Errorf("CWE mapping %s display_title = %q, want stored title %q", m.Code, m.DisplayTitle, m.Title)
				}
				if m.DisplayTitle == "" {
					t.Errorf("CWE mapping %s has an empty display_title", m.Code)
				}
			}
		}
		if !foundASVS {
			t.Errorf("no ASVS mapping found on TECH-CONF-001")
		}
		if !foundCWE {
			t.Errorf("no CWE mapping found on TECH-CONF-001")
		}
	})

	t.Run("unresolved WSTG/ASVS code falls back to the code itself", func(t *testing.T) {
		s := newTechniqueLibrary(t)

		tech, _, err := s.UpsertTechnique(ctx, TechniqueUpsertInput{
			ExternalID: "TECH-TEST-030", Title: "Example", AppliesTo: []string{"web"},
		})
		if err != nil {
			t.Fatalf("UpsertTechnique: %v", err)
		}
		if err := s.ReplaceTechniqueMappings(ctx, tech.ID, []TechniqueMapping{
			{Framework: "WSTG", Code: "WSTG-DOES-NOT-EXIST", Version: "4.2"},
		}); err != nil {
			t.Fatalf("ReplaceTechniqueMappings: %v", err)
		}
		if err := s.UpsertTechniqueLocale(ctx, tech.ID, TechniqueLocaleInput{
			Locale: "en", Objective: "x", Requirements: []string{"x"}, Procedure: []string{"x"},
			SecureBehavior: "x", Evidence: []string{"x"}, Safety: "x", Remediation: "x",
		}); err != nil {
			t.Fatalf("UpsertTechniqueLocale: %v", err)
		}

		got, err := s.GetTechnique(ctx, "TECH-TEST-030", "en")
		if err != nil {
			t.Fatalf("GetTechnique: %v", err)
		}
		if len(got.Mappings) != 1 {
			t.Fatalf("len(mappings) = %d, want 1", len(got.Mappings))
		}
		if got.Mappings[0].DisplayTitle != "WSTG-DOES-NOT-EXIST" {
			t.Errorf("display_title = %q, want the code itself as fallback", got.Mappings[0].DisplayTitle)
		}
	})

	t.Run("by external_id and by ULID id return the same result", func(t *testing.T) {
		s := newTechniqueLibrary(t)

		byExternalID, err := s.GetTechnique(ctx, "TECH-CONF-001", "en")
		if err != nil {
			t.Fatalf("GetTechnique by external_id: %v", err)
		}
		byID, err := s.GetTechnique(ctx, byExternalID.ID, "en")
		if err != nil {
			t.Fatalf("GetTechnique by id: %v", err)
		}
		if !reflect.DeepEqual(byExternalID, byID) {
			t.Errorf("results differ: by external_id=%+v, by id=%+v", byExternalID, byID)
		}
	})
}
