// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterAttackChainRoutes registers attack chain management, task 9.14: docs/prd.md section 8.
// All four routes are Authenticated(), matching docs/prd.md section 2's role table, which lists
// "cadeias" among a pentester's own capabilities in an engagement it belongs to -- unlike report
// profiles and frameworks, an attack chain is not installation-wide shared configuration.
func RegisterAttackChainRoutes(r *Router, st *store.Store) {
	r.HandleFunc("GET /engagements/{engagementId}/attack-chains", Authenticated(), listAttackChainsHandler(st))
	r.HandleFunc("POST /engagements/{engagementId}/attack-chains", Authenticated(), createAttackChainHandler(st))
	r.HandleFunc("PATCH /attack-chains/{chainId}", Authenticated(), updateAttackChainHandler(st))
	r.HandleFunc("DELETE /attack-chains/{chainId}", Authenticated(), deleteAttackChainHandler(st))
}

// requireAttackChain resolves chainID to its owning engagement and confirms actor may see that
// engagement, failing with store.ErrNotFound indistinguishably whether the chain does not exist at
// all or belongs to an engagement actor is not a member of -- the same negation-by-default
// requireFinding (finding.go) already applies to a resource addressed by its own flat id, without
// an engagementId in the route path.
func requireAttackChain(ctx context.Context, st *store.Store, actor Actor, chainID string) (store.AttackChain, error) {
	engagementID, err := st.AttackChainEngagementID(ctx, chainID)
	if err != nil {
		return store.AttackChain{}, err
	}
	if !actor.CanSeeEngagement(ctx, engagementID) {
		return store.AttackChain{}, store.ErrNotFound
	}
	return st.GetAttackChain(ctx, chainID)
}

// ---------------------------------------------------------------------------------------------
// Response and request shapes
// ---------------------------------------------------------------------------------------------

// attackChainStepResponse is one entry of api/openapi.yaml's AttackChain.steps.
type attackChainStepResponse struct {
	FindingID string `json:"finding_id"`
	DisplayID string `json:"display_id"`
	Position  int    `json:"position"`
	Note      string `json:"note"`
}

// attackChainResponse is api/openapi.yaml's AttackChain schema.
type attackChainResponse struct {
	ID                string                    `json:"id"`
	EngagementID      string                    `json:"engagement_id"`
	Title             string                    `json:"title"`
	Summary           string                    `json:"summary"`
	Narrative         string                    `json:"narrative"`
	ResultingSeverity string                    `json:"resulting_severity"`
	Steps             []attackChainStepResponse `json:"steps"`
}

func newAttackChainResponse(chain store.AttackChain, steps []store.AttackChainStep) attackChainResponse {
	items := make([]attackChainStepResponse, len(steps))
	for i, s := range steps {
		items[i] = attackChainStepResponse{FindingID: s.FindingID, DisplayID: s.DisplayID, Position: s.Position, Note: s.Note}
	}
	return attackChainResponse{
		ID: chain.ID, EngagementID: chain.EngagementID, Title: chain.Title, Summary: chain.Summary,
		Narrative: chain.Narrative, ResultingSeverity: string(chain.ResultingSeverity), Steps: items,
	}
}

// attackChainStepBody is one entry of api/openapi.yaml's AttackChainInput.steps.
type attackChainStepBody struct {
	FindingID string `json:"finding_id"`
	Position  int    `json:"position"`
	Note      string `json:"note"`
}

// attackChainBody is api/openapi.yaml's AttackChainInput schema, shared by POST and PATCH: both
// carry the chain's complete, current step list, not a delta.
type attackChainBody struct {
	Title             string                `json:"title"`
	Summary           string                `json:"summary"`
	Narrative         string                `json:"narrative"`
	ResultingSeverity string                `json:"resulting_severity"`
	Steps             []attackChainStepBody `json:"steps"`
}

func (b attackChainBody) toInput() (store.AttackChainInput, []store.AttackChainStepInput, []FieldError) {
	var errs []FieldError

	in := store.AttackChainInput{Title: b.Title, Summary: b.Summary, Narrative: b.Narrative}

	if b.Title == "" {
		errs = append(errs, FieldError{Field: "title", Code: "required", Message: "title is required"})
	}
	if b.ResultingSeverity == "" {
		errs = append(errs, FieldError{
			Field: "resulting_severity", Code: "required", Message: "resulting_severity is required",
		})
	} else if sev, err := domain.ParseSeverity(b.ResultingSeverity); err != nil {
		errs = append(errs, FieldError{
			Field: "resulting_severity", Code: "invalid", Message: "resulting_severity is not a recognized value",
		})
	} else {
		in.ResultingSeverity = sev
	}

	// docs/prd.md section 8: "relaciona dois ou mais achados," api/openapi.yaml's own minItems: 2.
	if len(b.Steps) < 2 {
		errs = append(errs, FieldError{
			Field: "steps", Code: "invalid", Message: "steps must include at least two findings",
		})
	}
	seenFinding := map[string]bool{}
	seenPosition := map[int]bool{}
	steps := make([]store.AttackChainStepInput, 0, len(b.Steps))
	for _, s := range b.Steps {
		if s.FindingID == "" {
			errs = append(errs, FieldError{Field: "steps", Code: "invalid", Message: "finding_id is required for every step"})
			continue
		}
		if seenFinding[s.FindingID] {
			errs = append(errs, FieldError{Field: "steps", Code: "invalid", Message: "finding_id repeated: " + s.FindingID})
			continue
		}
		if seenPosition[s.Position] {
			errs = append(errs, FieldError{Field: "steps", Code: "invalid", Message: "position repeated in the step list"})
			continue
		}
		seenFinding[s.FindingID] = true
		seenPosition[s.Position] = true
		steps = append(steps, store.AttackChainStepInput{FindingID: s.FindingID, Position: s.Position, Note: s.Note})
	}

	return in, steps, errs
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

func listAttackChainsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		chains, err := st.ListAttackChains(r.Context(), engagementID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		items := make([]attackChainResponse, len(chains))
		for i, c := range chains {
			steps, err := st.ListAttackChainSteps(r.Context(), engagementID, c.ID)
			if err != nil {
				WriteProblem(w, InternalError(r.Context(), err))
				return
			}
			items[i] = newAttackChainResponse(c, steps)
		}
		writeJSON(w, http.StatusOK, items)
	}
}

func createAttackChainHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body attackChainBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		in, steps, errs := body.toInput()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		userID := actor.UserID
		chain, chainSteps, err := st.CreateAttackChainWithSteps(r.Context(), engagementID, in, steps, &userID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newAttackChainResponse(chain, chainSteps))
	}
}

func updateAttackChainHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		chainID := r.PathValue("chainId")
		chain, err := requireAttackChain(r.Context(), st, actor, chainID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body attackChainBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}
		in, steps, errs := body.toInput()
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		updated, chainSteps, err := st.UpdateAttackChain(r.Context(), chain.EngagementID, chainID, in, steps)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newAttackChainResponse(updated, chainSteps))
	}
}

func deleteAttackChainHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		chainID := r.PathValue("chainId")
		chain, err := requireAttackChain(r.Context(), st, actor, chainID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		if err := st.DeleteAttackChain(r.Context(), chain.EngagementID, chainID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
