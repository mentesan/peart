// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterLibraryRoutes registers the finding library, task 9.13: docs/prd.md section 9,
// "modelos reutilizáveis... entre engajamentos." All four routes are Authenticated(), not
// AdminOnly(): unlike report profiles and frameworks (installation-wide configuration, admin
// territory), the library exists to solve a pentester's own daily friction -- README's own "O
// problema": achados equivalentes reescritos do zero a cada engajamento -- so the pentester who
// wrote a good finding is exactly who should be able to save it as a reusable template, not
// someone who has to ask an admin to do it for them.
//
// Task LIBRARY-ITEM-DELETE adds DELETE, with no extra guard of its own: migrations/0001 already
// makes deleting a library item safe by schema alone (library_item_tag and library_item_mapping
// cascade, finding.library_item_id sets to NULL), unlike store.DeleteMethodology's own "adopted or
// in use" refusal, so this route has nothing to check beyond whether the item exists.
func RegisterLibraryRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /library/items", Authenticated(), listLibraryItemsHandler(st))
	r.HandleFunc("POST /library/items", Authenticated(), createLibraryItemHandler(st))
	r.HandleFunc("PATCH /library/items/{itemId}", Authenticated(), updateLibraryItemHandler(st))
	r.HandleFunc("DELETE /library/items/{itemId}", Authenticated(), deleteLibraryItemHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Response and request shapes
// ---------------------------------------------------------------------------------------------

// libraryItemResponse is api/openapi.yaml's LibraryItem schema. is_active has no field here on
// purpose, matching the schema: ListLibraryItems never returns a retired item in the first place,
// so there is nothing for a caller to read the flag off of.
type libraryItemResponse struct {
	ID                   string                  `json:"id"`
	Title                string                  `json:"title"`
	Class                string                  `json:"class"`
	Severity             string                  `json:"severity"`
	ExecutiveSummary     string                  `json:"executive_summary"`
	TechnicalDescription string                  `json:"technical_description"`
	Recommendation       string                  `json:"recommendation"`
	ReferencesNote       string                  `json:"references_note"`
	DefenseNote          string                  `json:"defense_note"`
	ExploitationSteps    string                  `json:"exploitation_steps"`
	Tags                 []string                `json:"tags"`
	Mappings             []domain.FindingMapping `json:"mappings"`
	Version              int                     `json:"version"`
	UsageCount           int                     `json:"usage_count"`
}

func newLibraryItemResponse(item store.LibraryItem) libraryItemResponse {
	tags := item.Tags
	if tags == nil {
		tags = []string{}
	}
	mappings := item.Mappings
	if mappings == nil {
		mappings = []domain.FindingMapping{}
	}
	return libraryItemResponse{
		ID: item.ID, Title: item.Title, Class: string(item.Class), Severity: string(item.Severity),
		ExecutiveSummary: item.ExecutiveSummary, TechnicalDescription: item.TechnicalDescription,
		Recommendation: item.Recommendation, ReferencesNote: item.ReferencesNote,
		DefenseNote: item.DefenseNote, ExploitationSteps: item.ExploitationSteps,
		Tags: tags, Mappings: mappings, Version: item.Version, UsageCount: item.UsageCount,
	}
}

// libraryItemBody is api/openapi.yaml's LibraryItemInput schema, shared by POST and PATCH.
// IsActive is a pointer for the same reason store.LibraryItemInput's own field is: PATCH omitting
// it must leave the item's current state alone, not silently retire it.
type libraryItemBody struct {
	Title                string                  `json:"title"`
	Class                string                  `json:"class"`
	Severity             string                  `json:"severity"`
	ExecutiveSummary     string                  `json:"executive_summary"`
	TechnicalDescription string                  `json:"technical_description"`
	Recommendation       string                  `json:"recommendation"`
	ReferencesNote       string                  `json:"references_note"`
	DefenseNote          string                  `json:"defense_note"`
	ExploitationSteps    string                  `json:"exploitation_steps"`
	Tags                 []string                `json:"tags"`
	Mappings             []domain.FindingMapping `json:"mappings"`
	IsActive             *bool                   `json:"is_active"`
}

func (b libraryItemBody) toInput() (store.LibraryItemInput, []FieldError) {
	var errs []FieldError

	in := store.LibraryItemInput{
		Title: b.Title, ExecutiveSummary: b.ExecutiveSummary, TechnicalDescription: b.TechnicalDescription,
		Recommendation: b.Recommendation, ReferencesNote: b.ReferencesNote,
		DefenseNote: b.DefenseNote, ExploitationSteps: b.ExploitationSteps,
		Tags: b.Tags, Mappings: b.Mappings, IsActive: b.IsActive,
	}

	if b.Title == "" {
		errs = append(errs, FieldError{Field: "title", Code: "required", Message: "title is required"})
	}
	if b.Severity == "" {
		errs = append(errs, FieldError{Field: "severity", Code: "required", Message: "severity is required"})
	} else if sev, err := domain.ParseSeverity(b.Severity); err != nil {
		errs = append(errs, FieldError{Field: "severity", Code: "invalid", Message: "severity is not a recognized value"})
	} else {
		in.Severity = sev
	}
	if b.Class != "" {
		if class, err := domain.ParseFindingClass(b.Class); err != nil {
			errs = append(errs, FieldError{Field: "class", Code: "invalid", Message: "class is not a recognized value"})
		} else {
			in.Class = class
		}
	}

	return in, errs
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

func listLibraryItemsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		q := r.URL.Query()
		limit := ParseLimit(q.Get("limit"))
		after, err := DecodeCursor(q.Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		filter := store.LibraryItemFilter{Query: q.Get("q"), Tag: q.Get("tag")}
		items, err := st.ListLibraryItems(r.Context(), filter, after, limit+1)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page := NewPage(items, limit, func(item store.LibraryItem) string { return item.ID })
		responseItems := make([]libraryItemResponse, len(page.Items))
		for i, item := range page.Items {
			responseItems[i] = newLibraryItemResponse(item)
		}
		writeJSON(w, http.StatusOK, Page[libraryItemResponse]{Items: responseItems, NextCursor: page.NextCursor})
	}
}

func createLibraryItemHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		var body libraryItemBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		in, errs := body.toInput()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		item, err := st.CreateLibraryItem(r.Context(), in, &userID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newLibraryItemResponse(item))
	}
}

func updateLibraryItemHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body libraryItemBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		in, errs := body.toInput()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		item, err := st.UpdateLibraryItem(r.Context(), r.PathValue("itemId"), in)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newLibraryItemResponse(item))
	}
}

// deleteLibraryItemHandler serves DELETE /library/items/{itemId}: removes the item outright, its
// own tags and mappings cascading with it and any finding created from it kept, only losing the
// provenance pointer (store.DeleteLibraryItem's own doc comment). A missing itemId is a 404 via
// storeErrorProblem's own store.ErrNotFound mapping, the same as every other not-found in this
// package; there is no 409 to map here, since nothing about deleting a library item can conflict.
func deleteLibraryItemHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if err := st.DeleteLibraryItem(r.Context(), r.PathValue("itemId")); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
