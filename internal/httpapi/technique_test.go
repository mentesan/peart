// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

// newTechniqueTestStore returns a Store already populated by store.ImportBundledTechniques
// (TECH-CONF-001 among the bundled catalogue's own techniques), the shared fixture every test
// below builds on.
func newTechniqueTestStore(t *testing.T) *store.Store {
	t.Helper()
	st := newTestStore(t)
	if _, err := store.ImportBundledTechniques(context.Background(), st); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	return st
}

func TestListTechniques(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/techniques", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[techniqueListResponse](t, rec)
	if len(got.Items) == 0 {
		t.Fatalf("len(items) = 0, want the bundled catalogue's own techniques")
	}

	// The store's own order (external_id) must survive unreordered.
	want, err := st.ListTechniques(context.Background(), "")
	if err != nil {
		t.Fatalf("ListTechniques: %v", err)
	}
	if len(want) != len(got.Items) {
		t.Fatalf("store returned %d, handler returned %d", len(want), len(got.Items))
	}
	for i, w := range want {
		if got.Items[i].ID != w.ID || got.Items[i].ExternalID != w.ExternalID {
			t.Fatalf("item %d out of order: got %+v, want external_id %s", i, got.Items[i], w.ExternalID)
		}
	}

	first := got.Items[0]
	if first.Title == "" || len(first.AppliesTo) == 0 {
		t.Errorf("first item looks incomplete: %+v", first)
	}
	// TECH-API-001, the alphabetically-first external_id, authors keywords of its own (task
	// TECHNIQUE-KEYWORDS) -- this is the summary response's own proof that keywords reach GET
	// /techniques, not just store.ListTechniques.
	if len(first.Keywords) == 0 {
		t.Errorf("first item (%s) has no keywords, want the catalogue's own authored aliases", first.ExternalID)
	}
}

func TestListTechniquesRequiresAuthentication(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/techniques", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestGetTechniqueByExternalID(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/techniques/TECH-CONF-001", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[store.TechniqueDetail](t, rec)
	if got.ExternalID != "TECH-CONF-001" {
		t.Fatalf("external_id = %q, want TECH-CONF-001", got.ExternalID)
	}
	if got.ServedLocale != "en" {
		t.Errorf("served_locale = %q, want en (default, no locale requested)", got.ServedLocale)
	}
	if len(got.Mappings) == 0 || len(got.References) == 0 {
		t.Errorf("mappings/references look empty: %+v", got)
	}
	for _, m := range got.Mappings {
		if m.DisplayTitle == "" {
			t.Errorf("mapping %+v has no display_title", m)
		}
	}
}

func TestGetTechniqueByID(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	byExternalID := decodeBody[store.TechniqueDetail](t,
		doRequest(t, mux, http.MethodGet, "/techniques/TECH-CONF-001", &admin, nil))

	rec := doRequest(t, mux, http.MethodGet, "/techniques/"+byExternalID.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	byID := decodeBody[store.TechniqueDetail](t, rec)
	if byID.ExternalID != "TECH-CONF-001" || byID.ID != byExternalID.ID {
		t.Fatalf("byID = %+v, want the same technique as byExternalID = %+v", byID, byExternalID)
	}
}

// TestGetTechniqueExplicitLocale covers both spellings of the same tag, because this is the request
// the cockpit actually makes: web/js/i18n.js sets document.documentElement.lang to the resolved
// locale, "pt-BR", and cockpit.js hands that straight to getTechnique. Serving English for that and
// Portuguese for "pt-br" is the bug task LOCALE-MATCH fixed, and only an uppercase request through
// the handler proves it stays fixed at the layer the interface talks to.
func TestGetTechniqueExplicitLocale(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	en := decodeBody[store.TechniqueDetail](t,
		doRequest(t, mux, http.MethodGet, "/techniques/TECH-CONF-001?locale=en", &admin, nil))

	for _, locale := range []string{"pt-br", "pt-BR"} {
		t.Run(locale, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodGet, "/techniques/TECH-CONF-001?locale="+locale, &admin, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			got := decodeBody[store.TechniqueDetail](t, rec)
			if got.ServedLocale != locale {
				t.Errorf("served_locale = %q, want %q", got.ServedLocale, locale)
			}
			if got.Objective == en.Objective {
				t.Errorf("%s and en objectives are identical, want distinct translations", locale)
			}
		})
	}
}

func TestGetTechniqueUnknownLocaleFallsBack(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/techniques/TECH-CONF-001?locale=fr", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[store.TechniqueDetail](t, rec)
	if got.ServedLocale != "en" {
		t.Errorf("served_locale = %q, want en (fallback for an untranslated locale)", got.ServedLocale)
	}
}

func TestGetTechniqueNotFound(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/techniques/does-not-exist", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
	prob := decodeBody[Problem](t, rec)
	if prob.Status != http.StatusNotFound {
		t.Errorf("problem status = %d, want 404", prob.Status)
	}
}

func TestGetTechniqueRequiresAuthentication(t *testing.T) {
	st := newTechniqueTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/techniques/TECH-CONF-001", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
