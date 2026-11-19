// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/store"
)

// RegisterPortalAccountRoutes registers the lifecycle of a client's portal accounts, task
// CLIENT-PORTAL-ACCESS-HAS-A-LIFECYCLE. Before it, the product could create such an account and
// then had no way to list, revoke or restore one: ListAccounts, DeactivateAccount and DeleteAccount
// are all kind = 'internal' only, so the screen that created the account was the screen that could
// not show it, and revoking a client's access to their own findings at the end of an engagement
// meant an UPDATE by hand.
//
// They hang off the client rather than off /users because a kind = 'client' account does not exist
// without a client_id, while an internal one has no client at all: two populations where "remove
// this user" means two different things. Revoking access is an act performed on a client, at the
// end of an engagement, and that is where somebody goes looking for it.
//
// Every route carries clientId in its own path, so no read or write here can reach an account
// belonging to a different client -- CLAUDE.md's first invariant, applied to the one table that
// holds both populations.
//
// AdminOnly throughout, including the re-issue: nothing here lets a client re-invite themselves.
func RegisterPortalAccountRoutes(r *Router, st *store.Store, portalPublicURL string) {
	r.HandleFunc("GET /clients/{clientId}/portal-accounts", AdminOnly(), listPortalAccountsHandler(st))
	r.HandleFunc("POST /clients/{clientId}/portal-accounts", AdminOnly(),
		invitePortalAccountHandler(st, portalPublicURL))
	r.HandleFunc("PATCH /clients/{clientId}/portal-accounts/{userId}", AdminOnly(),
		patchPortalAccountHandler(st))
	r.HandleFunc("POST /clients/{clientId}/portal-accounts/{userId}/invite", AdminOnly(),
		reissuePortalInviteHandler(st, portalPublicURL))
	r.HandleFunc("DELETE /clients/{clientId}/portal-accounts/{userId}", AdminOnly(),
		deletePortalAccountHandler(st))
}

// portalAccountResponse is api/openapi.yaml's PortalAccount schema, and its field list is the
// contract rather than an accident of what a struct happened to hold. It is built from
// store.PortalAccount, which cannot carry a password hash or a TOTP secret at all, instead of from
// auth.Account or store.PortalCredential -- the point being that there is no path from a secret to
// this type for a future edit to take by mistake.
type portalAccountResponse struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	IsActive    bool   `json:"is_active"`
	TOTPEnabled bool   `json:"totp_enabled"`
	// DeactivatedAt answers the question is_active cannot: whether an administrator withdrew this
	// client's access, as opposed to the account having been invited and never enrolled. Both of
	// those read is_active = false. It is a date and not credential material, so it does not touch
	// the rule above about what this type may carry.
	DeactivatedAt *string `json:"deactivated_at"`
	LastLoginAt   *string `json:"last_login_at"`
}

func newPortalAccountResponse(a store.PortalAccount) portalAccountResponse {
	out := portalAccountResponse{
		ID: a.ID, Email: a.Email, DisplayName: a.DisplayName,
		IsActive: a.IsActive, TOTPEnabled: a.TOTPEnabled,
	}
	if a.DeactivatedAt != nil {
		s := a.DeactivatedAt.Format(time.RFC3339)
		out.DeactivatedAt = &s
	}
	if a.LastLoginAt != nil {
		s := a.LastLoginAt.Format(time.RFC3339)
		out.LastLoginAt = &s
	}
	return out
}

// portalInviteResponse is what both the first invite and a re-issue answer with. The token is shown
// once and never retrievable again; enrolment_url is the absolute link, built from portal.public_url
// because a client redeems it on the portal and reaches no other surface, and omitted entirely when
// that surface has no public_url configured. Never a guessed host, and never the internal
// surface's: that substitution is the defect this task's addendum was written for.
type portalInviteResponse struct {
	Account        portalAccountResponse `json:"account"`
	EnrolmentToken string                `json:"enrolment_token"`
	EnrolmentURL   *string               `json:"enrolment_url,omitempty"`
}

func listPortalAccountsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		clientID := r.PathValue("clientId")
		if _, err := st.GetClient(r.Context(), clientID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		accounts, err := st.ListPortalAccounts(r.Context(), clientID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		items := make([]portalAccountResponse, 0, len(accounts))
		for _, a := range accounts {
			items = append(items, newPortalAccountResponse(a))
		}
		writeJSON(w, http.StatusOK, Page[portalAccountResponse]{Items: items})
	}
}

type invitePortalAccountBody struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

// invitePortalAccountHandler is where inviting a client moved to, from POST /users with
// kind: "client". Creating an account on the users screen and administering it on the client screen
// would have handed the same confusion one screen further along.
func invitePortalAccountHandler(st *store.Store, portalPublicURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		clientID := r.PathValue("clientId")

		var body invitePortalAccountBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		var errs []FieldError
		if body.Email == "" {
			errs = append(errs, FieldError{Field: "email", Code: "required", Message: "email is required"})
		}
		if body.DisplayName == "" {
			errs = append(errs, FieldError{Field: "display_name", Code: "required", Message: "display_name is required"})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		// The client is checked up front rather than left to the insert's own foreign key:
		// Read the client first so a bad id is a 404 before any work is done. The store no longer
		// needs this to tell the two refusals apart -- it looks the client up in the same
		// transaction as the insert now (task CREATING-A-PORTAL-ACCOUNT-SAYS-WHAT-FAILED-AND-WHO
		// -TRIED) -- but a client deleted between this read and that one still has to come back as
		// the right refusal, which is what mapping ErrClientNotFound below is for.
		if _, err := st.GetClient(r.Context(), clientID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		userID, token, err := auth.CreatePortalAccount(
			r.Context(), st, store.AdminActor(actor.UserID), auth.DefaultPasswordParams,
			body.Email, body.DisplayName, clientID, time.Now().UTC(),
		)
		if err != nil {
			if errors.Is(err, store.ErrEmailAlreadyExists) {
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "email", Code: "conflict", Message: "an account with this email already exists"},
				}))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		account, err := st.GetPortalAccount(r.Context(), clientID, userID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, portalInviteResponse{
			Account:        newPortalAccountResponse(account),
			EnrolmentToken: token,
			EnrolmentURL:   enrollURLPtr(portalPublicURL, token),
		})
	}
}

type patchPortalAccountBody struct {
	IsActive *bool `json:"is_active"`
}

// patchPortalAccountHandler carries both halves of the revocation: is_active false is the
// revocation itself, true is the undo. Deactivation takes effect on the next request rather than
// the next login, because portal.Authenticate reads is_active every time and
// SetPortalAccountActive revokes the open sessions in the same transaction.
//
// Unlike PATCH /users, reactivation is allowed here. An internal account is deactivated because
// somebody left; a portal account is deactivated because an engagement ended, and an engagement
// that turns out to have a loose end is ordinary rather than exceptional.
func patchPortalAccountHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		clientID, userID := r.PathValue("clientId"), r.PathValue("userId")

		var body patchPortalAccountBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, invalidBodyProblem(err))
			return
		}
		if body.IsActive == nil {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "is_active", Code: "required", Message: "is_active is the only supported change"},
			}))
			return
		}

		// Read before write, scoped by client: this is what makes an id belonging to another
		// client, or to an internal account, a 404 rather than something this route acts on.
		if _, err := st.GetPortalAccount(r.Context(), clientID, userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		if err := st.SetPortalAccountActive(r.Context(), clientID, userID, actor.UserID, *body.IsActive); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		account, err := st.GetPortalAccount(r.Context(), clientID, userID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newPortalAccountResponse(account))
	}
}

// reissuePortalInviteHandler re-sends the activation link, which is the fifth operation and the one
// the first real release asked for. It goes through auth.ResetPassword, the same write that backs
// POST /users/{userId}/password-reset: the enrolment token table does not distinguish an invite
// from a reset, and portal.BeginPortalEnrollment only requires that the account owning the token be
// a client, so the token issued here is redeemed by the portal's own activation flow.
//
// It revokes the account's open sessions, which is ResetPassword's existing behaviour and the right
// one -- re-issuing a link is what somebody does when they are not sure who holds the old one --
// and the interface says so before the button is pressed.
func reissuePortalInviteHandler(st *store.Store, portalPublicURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		clientID, userID := r.PathValue("clientId"), r.PathValue("userId")

		if _, err := st.GetPortalAccount(r.Context(), clientID, userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		token, err := auth.ResetPassword(r.Context(), st, userID, actor.UserID, time.Now().UTC())
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		account, err := st.GetPortalAccount(r.Context(), clientID, userID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, portalInviteResponse{
			Account:        newPortalAccountResponse(account),
			EnrolmentToken: token,
			EnrolmentURL:   enrollURLPtr(portalPublicURL, token),
		})
	}
}

// deletePortalAccountHandler removes a client's portal account for good, which is the operation the
// interface was missing: before it, a client that had ever been given portal access could not be
// deleted at all, because nothing could clear what was holding it
// (task A-PORTAL-ACCOUNT-CAN-BE-REMOVED-NOT-ONLY-SILENCED).
//
// Read before write, scoped by client, exactly as the patch handler does: an id belonging to
// another client, or to an internal account, is a 404 here rather than something this route acts on.
func deletePortalAccountHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		clientID, userID := r.PathValue("clientId"), r.PathValue("userId")

		if _, err := st.GetPortalAccount(r.Context(), clientID, userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		if err := st.DeletePortalAccount(r.Context(), store.AdminActor(actor.UserID), clientID, userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
