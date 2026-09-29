// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// findingLockTTL is how long an acquired or renewed edit lock stays valid without another renewal.
// docs/ux-flows.md section 5's own error case ("trava vencida por inatividade é liberada") needs
// some finite value; fifteen minutes is long enough that ordinary editing never trips it through
// periodic client-side renewal, short enough that a genuinely abandoned browser tab stops blocking
// the finding well within the same working session.
const findingLockTTL = 15 * time.Minute

// RegisterFindingLockRoutes registers the two routes api/openapi.yaml declares for the finding edit
// lock. Kept apart from RegisterFindingRoutes (finding.go) the same way publish.go, retest.go and
// coverage.go are each their own file for one finding-adjacent concern: the lock's own composition
// of internal/store's AcquireLock/RenewLock/ReleaseLock/ForceReleaseLock is a self-contained piece
// of logic that does not belong mixed into finding.go's own CRUD.
func RegisterFindingLockRoutes(r *Router, st *store.Store) {
	r.HandleFunc("POST /findings/{findingId}/lock", Authenticated(), acquireFindingLockHandler(st))
	r.HandleFunc("DELETE /findings/{findingId}/lock", Authenticated(), releaseFindingLockHandler(st))
}

// ---------------------------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------------------------

// findingLockResponse is api/openapi.yaml's FindingLock schema.
type findingLockResponse struct {
	FindingID   string `json:"finding_id"`
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
	AcquiredAt  string `json:"acquired_at"`
	ExpiresAt   string `json:"expires_at"`
}

func newFindingLockResponse(ctx context.Context, st *store.Store, lock store.FindingLock) (findingLockResponse, error) {
	account, err := st.GetAccount(ctx, lock.UserID)
	if err != nil {
		return findingLockResponse{}, err
	}
	return findingLockResponse{
		FindingID: lock.FindingID, UserID: lock.UserID, DisplayName: account.DisplayName,
		AcquiredAt: lock.AcquiredAt, ExpiresAt: lock.ExpiresAt,
	}, nil
}

// findingLockConflictProblem is api/openapi.yaml's FindingLockConflict schema: Problem's own fields,
// promoted to the top level by json's normal embedded-struct handling, plus exactly what
// docs/ux-flows.md section 5 asks the interface to show while another pentester edits -- "quem e
// desde quando."
type findingLockConflictProblem struct {
	Problem
	HolderDisplayName string `json:"holder_display_name"`
	HolderSince       string `json:"holder_since"`
}

// writeLockConflict mirrors WriteProblem's own body (problem.go): the one difference is the wire
// shape, which carries the two extra fields WriteProblem's Problem parameter has no room for.
func writeLockConflict(w http.ResponseWriter, p findingLockConflictProblem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// newLockConflictProblem resolves held's holder to a display name -- falling back to the raw user
// id only if that lookup itself fails, which should not happen for a lock this package's own
// AcquireLock only ever attaches to a real user_account row -- and builds the 409 body.
func newLockConflictProblem(ctx context.Context, st *store.Store, held *store.ErrLockHeld) findingLockConflictProblem {
	displayName := held.HolderUserID
	if account, err := st.GetAccount(ctx, held.HolderUserID); err == nil {
		displayName = account.DisplayName
	}
	return findingLockConflictProblem{
		Problem: Problem{
			Type:   problemTypeConflict,
			Title:  "Conflict",
			Status: http.StatusConflict,
			Detail: fmt.Sprintf("Locked by %s since %s.", displayName, held.AcquiredAt),
		},
		HolderDisplayName: displayName,
		HolderSince:       held.AcquiredAt,
	}
}

// ---------------------------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------------------------

// acquireFindingLockHandler implements "acquire or renew" (api/openapi.yaml's own summary for this
// route) by composing two store primitives that, individually, only do one of those things:
// AcquireLock succeeds when the lock is free or expired, and fails with *store.ErrLockHeld
// otherwise -- including when the caller is the current holder, since AcquireLock's own job is
// deciding who may take a lock, not renewing one already held. When that failure names the caller
// itself, this handler calls RenewLock instead of surfacing a conflict for a lock the caller already
// holds.
func acquireFindingLockHandler(st *store.Store) http.HandlerFunc {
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

		lock, err := st.AcquireLock(r.Context(), f.EngagementID, findingID, actor.UserID, findingLockTTL)
		if err != nil {
			var held *store.ErrLockHeld
			if !errors.As(err, &held) {
				WriteProblem(w, storeErrorProblem(r.Context(), err))
				return
			}
			if held.HolderUserID != actor.UserID {
				writeLockConflict(w, newLockConflictProblem(r.Context(), st, held))
				return
			}
			lock, err = st.RenewLock(r.Context(), f.EngagementID, findingID, actor.UserID, findingLockTTL)
			if err != nil {
				WriteProblem(w, storeErrorProblem(r.Context(), err))
				return
			}
		}

		resp, err := newFindingLockResponse(r.Context(), st, lock)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// releaseFindingLockHandler releases the lock, with different rules by role: an admin's DELETE
// always succeeds via ForceReleaseLock (a no-op, still 204, if nothing was held -- docs/prd.md
// section 5.3's override, unconditional on purpose). A pentester's DELETE releases only its own
// lock; releasing when it holds nothing is treated the same idempotent way any release-style
// endpoint in this codebase is (see auth.RevokeSession's own doc comment for the same reasoning),
// but a pentester asking to release a lock that is live and held by someone else is refused with
// Forbidden -- that pentester has no authority over another user's lock at all.
func releaseFindingLockHandler(st *store.Store) http.HandlerFunc {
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

		// only_mine=true is the release that never forces, whatever the role (task
		// LOCK-RELEASED-ON-LEAVE). Every automatic release the editor makes -- switching findings,
		// unmounting, leaving the page -- uses it, because none of those is a person deciding to take
		// a lock away from a colleague: an admin whose own lock had expired and been picked up by
		// someone else would otherwise release that colleague's lock, and record a forced release
		// nobody asked for.
		//
		// A parameter rather than a second route, because it is the same gesture with the force
		// withheld; absent, the behaviour is exactly what it has always been.
		if r.URL.Query().Get("only_mine") == "true" {
			releaseOwnLock(w, r, st, f.EngagementID, findingID, actor.UserID)
			return
		}

		if actor.Role == domain.UserRoleAdmin {
			if err := st.ForceReleaseLock(r.Context(), f.EngagementID, findingID, actor.UserID); err != nil {
				WriteProblem(w, storeErrorProblem(r.Context(), err))
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		releaseOwnLock(w, r, st, f.EngagementID, findingID, actor.UserID)
	}
}

// releaseOwnLock releases the lock only if this actor is the one holding it, which is what every
// non-admin release has always done and what only_mine=true now gives every role.
//
// A lock held by someone else is left alone. For a person who asked explicitly that is a 403, which
// is the answer they need; for the editor's own automatic releases it never happens, because those
// only fire while this client believes it holds the lock, and if that belief is stale the right
// outcome is precisely to do nothing.
func releaseOwnLock(
	w http.ResponseWriter, r *http.Request, st *store.Store, engagementID, findingID, userID string,
) {
	err := st.ReleaseLock(r.Context(), engagementID, findingID, userID)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrLockNotHeld):
		if _, getErr := st.GetLock(r.Context(), engagementID, findingID); getErr != nil {
			// Nothing live to release at all: releasing what is already gone is not a violation.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// A live lock exists and it belongs to someone else.
		WriteProblem(w, Forbidden("this lock is held by another user"))
	default:
		WriteProblem(w, storeErrorProblem(r.Context(), err))
	}
}
