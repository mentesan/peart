// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterRetestRoutes registers task 5.8's routes: record, correct, delete and list retest
// cycles, and declare a finding's disposition. Retest cycles and disposition management are
// Authenticated(), the same as finding and publish routes: docs/prd.md lists "retestes" directly
// among what a pentester may do in an engagement it is linked to.
//
// No route in this file, or anywhere else in this package, accepts a verification_status field:
// FindingInput's HTTP schema has never carried one (task 5.6), and retestBody/dispositionBody below
// don't either. finding.verification_status only ever changes as a side effect of
// store.CreateRetest/UpdateRetest/DeleteRetest recomputing it from the real retest history --
// exactly the guarantee this task asks to be proven, not just assumed; see
// TestVerificationStatusIsNeverClientWritable in retest_test.go.
func RegisterRetestRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /findings/{findingId}/retests", Authenticated(), listRetestsHandler(st))
	r.HandleFunc("POST /findings/{findingId}/retests", Authenticated(), createRetestHandler(st))
	r.HandleFunc("PATCH /retests/{retestId}", Authenticated(), updateRetestHandler(st))
	r.HandleFunc("DELETE /retests/{retestId}", Authenticated(), deleteRetestHandler(st))
	r.HandleFunc("PUT /findings/{findingId}/disposition", Authenticated(), setDispositionHandler(st))
}

// requireRetestScope resolves retestID to its owning finding and engagement, and confirms actor may
// see that engagement -- the same negation-by-default shape requireFinding (finding.go) applies to
// /findings/{findingId}, for /retests/{retestId}'s equally flat, engagement-independent path.
func requireRetestScope(ctx context.Context, st *store.Store, actor Actor, retestID string) (findingID, engagementID string, err error) {
	findingID, engagementID, err = st.RetestScope(ctx, retestID)
	if err != nil {
		return "", "", err
	}
	if !actor.CanSeeEngagement(ctx, engagementID) {
		return "", "", store.ErrNotFound
	}
	return findingID, engagementID, nil
}

// ---------------------------------------------------------------------------------------------
// Retest
// ---------------------------------------------------------------------------------------------

// retestResponse is api/openapi.yaml's Retest schema. Evidence is always empty: evidence CRUD is
// task 5.10, not built yet, so nothing could ever populate it today.
type retestResponse struct {
	ID          string `json:"id"`
	FindingID   string `json:"finding_id"`
	PerformedOn string `json:"performed_on"`
	Result      string `json:"result"`
	Notes       string `json:"notes"`
	PerformedBy string `json:"performed_by"`
	Evidence    []any  `json:"evidence"`
}

func newRetestResponse(r store.Retest) retestResponse {
	var performedBy string
	if r.PerformedBy != nil {
		performedBy = *r.PerformedBy
	}
	return retestResponse{
		ID: r.ID, FindingID: r.FindingID, PerformedOn: r.PerformedOn, Result: string(r.Result),
		Notes: r.Notes, PerformedBy: performedBy, Evidence: []any{},
	}
}

// retestActionResponse is what create and update against a retest return: the retest itself and
// the finding's verification_status immediately after recomputing it, so a caller never needs a
// second request just to see whether this action changed it.
type retestActionResponse struct {
	Retest             retestResponse `json:"retest"`
	VerificationStatus string         `json:"verification_status"`
}

// retestBody is api/openapi.yaml's RetestInput, shared by create and update: it has no
// verification_status field, and no performed_by field either -- who performed a retest is the
// current session actor on create, and is left untouched on update (see store.UpdateRetest's own
// doc comment).
type retestBody struct {
	PerformedOn string `json:"performed_on"`
	Result      string `json:"result"`
	Notes       string `json:"notes"`
}

func (b retestBody) toInput(performedBy *string) store.RetestInput {
	return store.RetestInput{PerformedOn: b.PerformedOn, Result: domain.RetestResult(b.Result), Notes: b.Notes, PerformedBy: performedBy}
}

func (b retestBody) validate() []FieldError {
	var errs []FieldError
	if b.PerformedOn == "" {
		errs = append(errs, FieldError{Field: "performed_on", Code: "required", Message: "performed_on is required"})
	}
	if b.Result == "" {
		errs = append(errs, FieldError{Field: "result", Code: "required", Message: "result is required"})
	} else if _, err := domain.ParseRetestResult(b.Result); err != nil {
		errs = append(errs, FieldError{Field: "result", Code: "invalid", Message: "result is not a recognized value"})
	}
	return errs
}

func listRetestsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		retests, err := st.ListRetests(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		items := make([]retestResponse, len(retests))
		for i, rt := range retests {
			items[i] = newRetestResponse(rt)
		}
		writeJSON(w, http.StatusOK, items)
	}
}

func createRetestHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body retestBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		rt, err := st.CreateRetest(r.Context(), f.EngagementID, findingID, body.toInput(&userID))
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		updated, err := st.GetFinding(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, retestActionResponse{
			Retest: newRetestResponse(rt), VerificationStatus: string(updated.VerificationStatus),
		})
	}
}

func updateRetestHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		retestID := r.PathValue("retestId")
		findingID, engagementID, err := requireRetestScope(r.Context(), st, actor, retestID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body retestBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		if errs := body.validate(); len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		rt, err := st.UpdateRetest(r.Context(), engagementID, findingID, retestID, body.toInput(nil))
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		updated, err := st.GetFinding(r.Context(), engagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, retestActionResponse{
			Retest: newRetestResponse(rt), VerificationStatus: string(updated.VerificationStatus),
		})
	}
}

func deleteRetestHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		retestID := r.PathValue("retestId")
		findingID, engagementID, err := requireRetestScope(r.Context(), st, actor, retestID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		if err := st.DeleteRetest(r.Context(), engagementID, findingID, retestID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---------------------------------------------------------------------------------------------
// Disposition
// ---------------------------------------------------------------------------------------------

// dispositionBody is PUT /findings/{findingId}/disposition's request body. validate is where this
// task's own instruction lives literally: any disposition other than none requires a reason,
// refused here rather than left to finding.disposition's CHECK constraint to catch as an opaque 500.
type dispositionBody struct {
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
}

func (b dispositionBody) validate() (domain.Disposition, []FieldError) {
	d, err := domain.ParseDisposition(b.Disposition)
	if err != nil {
		return "", []FieldError{{Field: "disposition", Code: "invalid", Message: "disposition is not a recognized value"}}
	}
	if d != domain.DispositionNone && b.Reason == "" {
		return "", []FieldError{{Field: "reason", Code: "required", Message: "reason is required when disposition is not none"}}
	}
	return d, nil
}

func setDispositionHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body dispositionBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		disposition, errs := body.validate()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		updated, err := st.SetDisposition(r.Context(), f.EngagementID, findingID, disposition, body.Reason, &userID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		resp, err := newFindingResponse(r.Context(), st, updated)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}
