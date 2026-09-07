package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// RegisterUserRoutes registers task 5.12's account management routes: list, create, get,
// deactivate and (task 14.4) delete an internal account, reset a lost second factor, and, since
// task 11.5, invite a portal (client) account too. AdminOnly() throughout -- api/openapi.yaml's own
// /users description says "requires the admin role," and docs/prd.md gives "gestão de usuários" to
// the administrator alone, unlike client reads (engagement.go), which both roles may do.
//
// POST /users/{userId}/password-reset (task 9.17) issues a single-use reset link, the same shape
// DELETE /users/{userId}/totp already uses for a lost second factor: task 4.6 only ever built
// account *enrolment* (invitation), a different flow with a different token purpose, and this is
// the same token mechanism reused for a forgotten password instead of a first-time invite.
//
// internalPublicURL and portalPublicURL (task PUBLIC-URL) are config.Config.Internal.PublicURL and
// .Portal.PublicURL, threaded through so every route here that issues a token can also hand back the
// real, absolute link it redeems at -- an internal account's own enrolment/reset link, or a client's
// portal enrolment link, built server-side (config.SurfaceConfig.EnrollURL) instead of a browser
// guessing one from window.location.origin, which cannot know the portal's own address at all. Either
// left empty is not an error: every handler below omits the URL field rather than invent a host,
// falling back to the raw token alone, exactly cmd/peart/user.go's own CLI policy.
func RegisterUserRoutes(r *Router, st *store.Store, internalPublicURL, portalPublicURL string) {
	r.HandleFunc("GET /users", AdminOnly(), listUsersHandler(st))
	r.HandleFunc("POST /users", AdminOnly(), createUserHandler(st, internalPublicURL, portalPublicURL))
	r.HandleFunc("GET /users/{userId}", AdminOnly(), getUserHandler(st))
	r.HandleFunc("PATCH /users/{userId}", AdminOnly(), patchUserHandler(st))
	r.HandleFunc("DELETE /users/{userId}", AdminOnly(), deleteUserHandler(st))
	r.HandleFunc("DELETE /users/{userId}/totp", AdminOnly(), resetTOTPHandler(st, internalPublicURL))
	r.HandleFunc("POST /users/{userId}/password-reset", AdminOnly(), resetPasswordHandler(st, internalPublicURL))
}

// enrollURLPtr is config.SurfaceConfig.EnrollURL adapted to this file's own response shape: a *string
// that is nil, not an empty string, when publicURL is unset -- so json.Marshal omits the field
// entirely (every response type below tags it omitempty) rather than send a URL key the client would
// have to know means "absent" some other way.
func enrollURLPtr(publicURL, token string) *string {
	u, ok := (config.SurfaceConfig{PublicURL: publicURL}).EnrollURL(token)
	if !ok {
		return nil
	}
	return &u
}

// userResponse is api/openapi.yaml's User schema. newUserResponse (below) always builds one with
// Kind "internal" and ClientID nil: store.ListAccounts/GetAccount only ever return internal
// accounts (see GetAccount's own doc comment). createPortalUser is the one place this package
// builds a userResponse directly, with Kind "client" and Role nil, for the portal account it just
// created.
type userResponse struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Role        *string `json:"role"`
	ClientID    *string `json:"client_id"`
	Email       string  `json:"email"`
	DisplayName string  `json:"display_name"`
	Locale      string  `json:"locale"`
	TOTPEnabled bool    `json:"totp_enabled"`
	HasAvatar   bool    `json:"has_avatar"`
	IsActive    bool    `json:"is_active"`
	LastLoginAt *string `json:"last_login_at"`
	CreatedAt   string  `json:"created_at"`
}

func newUserResponse(a auth.Account) userResponse {
	role := string(a.Role)
	var lastLoginAt *string
	if a.LastLoginAt != nil {
		s := a.LastLoginAt.Format(time.RFC3339)
		lastLoginAt = &s
	}
	return userResponse{
		ID: a.ID, Kind: "internal", Role: &role, ClientID: nil,
		Email: a.Email, DisplayName: a.DisplayName, Locale: a.Locale,
		TOTPEnabled: a.TOTPEnabled, HasAvatar: a.AvatarPath != nil, IsActive: a.IsActive,
		LastLoginAt: lastLoginAt, CreatedAt: a.CreatedAt.Format(time.RFC3339),
	}
}

// paginateAccounts is ListAccounts' own pagination, done here in Go rather than in SQL:
// ListAccounts orders by created_at DESC, id DESC -- newest account first, what an operator
// managing a roster wants -- which is not the ascending-by-id order page.go's Paginate assumes
// elsewhere, and an internal account roster is inherently small (a self-hosted consultancy's own
// staff, not a table that grows with the data an engagement produces), so a full in-memory scan
// costs nothing worth a second keyset query shape built just for this one list.
func paginateAccounts(accounts []auth.Account, after string, limit int) ([]auth.Account, *string) {
	start := 0
	if after != "" {
		for i, a := range accounts {
			if a.ID == after {
				start = i + 1
				break
			}
		}
	}
	if start > len(accounts) {
		start = len(accounts)
	}
	end := start + limit
	if end > len(accounts) {
		end = len(accounts)
	}
	page := accounts[start:end]
	var next *string
	if end < len(accounts) {
		c := EncodeCursor(accounts[end-1].ID)
		next = &c
	}
	return page, next
}

func listUsersHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		q := r.URL.Query()
		if q.Get("kind") == "client" || q.Get("client_id") != "" {
			// createPortalUser (task 11.5) can create one, but store.ListAccounts stays
			// internal-only (see GetAccount's own doc comment on why) -- an honestly empty page,
			// not an error: the filter is valid, listing portal accounts here is simply not
			// supported yet, a real, separate gap this task does not close.
			writeJSON(w, http.StatusOK, Page[userResponse]{Items: []userResponse{}})
			return
		}

		limit := ParseLimit(q.Get("limit"))
		after, err := DecodeCursor(q.Get("cursor"))
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid cursor", nil))
			return
		}

		accounts, err := st.ListAccounts(r.Context())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		page, next := paginateAccounts(accounts, after, limit)
		items := make([]userResponse, len(page))
		for i, a := range page {
			items[i] = newUserResponse(a)
		}
		writeJSON(w, http.StatusOK, Page[userResponse]{Items: items, NextCursor: next})
	}
}

// createUserBody is api/openapi.yaml's UserInput.
type createUserBody struct {
	Kind        string `json:"kind"`
	Role        string `json:"role"`
	ClientID    string `json:"client_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Locale      string `json:"locale"`
}

type createUserResponse struct {
	User           userResponse `json:"user"`
	EnrolmentToken string       `json:"enrolment_token"`
	// EnrolmentURL (task PUBLIC-URL) is the absolute link built from the right surface's own
	// public_url -- internal.public_url for an internal invite, portal.public_url for a client one --
	// omitted when that surface has none configured, never a guessed host.
	EnrolmentURL *string `json:"enrolment_url,omitempty"`
}

func createUserHandler(st *store.Store, internalPublicURL, portalPublicURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body createUserBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		kind := body.Kind
		if kind == "" {
			kind = "internal"
		}
		switch kind {
		case "internal":
			createInternalUser(w, r, st, body, internalPublicURL)
		case "client":
			createPortalUser(w, r, st, body, portalPublicURL)
		default:
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "kind", Code: "invalid", Message: "kind must be internal or client"},
			}))
		}
	}
}

// createInternalUser is createUserHandler's kind: "internal" branch, task 4.6/10.2's own flow,
// unchanged by task 11.5. publicURL is internal.public_url (task PUBLIC-URL).
func createInternalUser(
	w http.ResponseWriter, r *http.Request, st *store.Store, body createUserBody, publicURL string,
) {
	var errs []FieldError
	if body.Email == "" {
		errs = append(errs, FieldError{Field: "email", Code: "required", Message: "email is required"})
	}
	if body.DisplayName == "" {
		errs = append(errs, FieldError{Field: "display_name", Code: "required", Message: "display_name is required"})
	}
	role, roleErr := domain.ParseUserRole(body.Role)
	if roleErr != nil {
		errs = append(errs, FieldError{Field: "role", Code: "invalid", Message: "role is required and must be admin or pentester"})
	}
	if len(errs) > 0 {
		WriteProblem(w, ValidationFailed("validation failed", errs))
		return
	}

	userID, token, err := auth.CreateAccount(r.Context(), st, auth.DefaultPasswordParams, body.Email, body.DisplayName, role, time.Now().UTC())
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

	account, err := st.GetAccount(r.Context(), userID)
	if err != nil {
		WriteProblem(w, InternalError(r.Context(), err))
		return
	}
	writeJSON(w, http.StatusCreated, createUserResponse{
		User: newUserResponse(account), EnrolmentToken: token, EnrolmentURL: enrollURLPtr(publicURL, token),
	})
}

// createPortalUser is createUserHandler's kind: "client" branch, task 11.5's own addition: invites
// a portal account tied to client_id. store.GetAccount stays internal-only (see its own doc
// comment), so the response is built directly from the input and auth.CreatePortalAccount's return
// value, rather than a round trip through a store method nothing else needs yet. publicURL is
// portal.public_url (task PUBLIC-URL): a client redeems this token on the PORTAL surface, never the
// internal one, so its own link must derive from the portal's own address, not the internal
// surface's.
func createPortalUser(w http.ResponseWriter, r *http.Request, st *store.Store, body createUserBody, publicURL string) {
	var errs []FieldError
	if body.Email == "" {
		errs = append(errs, FieldError{Field: "email", Code: "required", Message: "email is required"})
	}
	if body.DisplayName == "" {
		errs = append(errs, FieldError{Field: "display_name", Code: "required", Message: "display_name is required"})
	}
	if body.ClientID == "" {
		errs = append(errs, FieldError{Field: "client_id", Code: "required", Message: "client_id is required"})
	}
	if len(errs) > 0 {
		WriteProblem(w, ValidationFailed("validation failed", errs))
		return
	}

	// Checked up front, not left to the insert's own foreign key: store.isConstraintViolation
	// cannot tell a bad client_id apart from a duplicate email, and this way the caller gets a field
	// error naming which one is actually wrong.
	if _, err := st.GetClient(r.Context(), body.ClientID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "client_id", Code: "not_found", Message: "no client with this id exists"},
			}))
			return
		}
		WriteProblem(w, InternalError(r.Context(), err))
		return
	}

	userID, token, err := auth.CreatePortalAccount(
		r.Context(), st, auth.DefaultPasswordParams, body.Email, body.DisplayName, body.ClientID, time.Now().UTC(),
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

	clientID := body.ClientID
	writeJSON(w, http.StatusCreated, createUserResponse{
		User: userResponse{
			ID: userID, Kind: "client", Role: nil, ClientID: &clientID,
			Email: body.Email, DisplayName: body.DisplayName, Locale: "en",
			TOTPEnabled: false, IsActive: false, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		},
		EnrolmentToken: token,
		EnrolmentURL:   enrollURLPtr(publicURL, token),
	})
}

func getUserHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		account, err := st.GetAccount(r.Context(), r.PathValue("userId"))
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newUserResponse(account))
	}
}

// patchUserBody is api/openapi.yaml's PATCH /users/{userId} body. Only is_active: false is honored;
// see RegisterUserRoutes' doc comment for why display_name, role and locale updates, and
// reactivation, are refused rather than silently ignored.
type patchUserBody struct {
	DisplayName *string `json:"display_name"`
	Role        *string `json:"role"`
	Locale      *string `json:"locale"`
	IsActive    *bool   `json:"is_active"`
}

func patchUserHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		userID := r.PathValue("userId")

		var body patchUserBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		if body.DisplayName != nil || body.Role != nil || body.Locale != nil {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "display_name", Code: "unsupported", Message: "profile fields are not editable; only is_active: false (deactivation) is supported"},
			}))
			return
		}
		if body.IsActive == nil || *body.IsActive {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "is_active", Code: "unsupported", Message: "an account can only be deactivated (is_active: false), never reactivated or deleted"},
			}))
			return
		}

		if err := auth.DeactivateAccount(r.Context(), st, userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		account, err := st.GetAccount(r.Context(), userID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newUserResponse(account))
	}
}

// deleteUserHandler is task 14.4's DELETE /users/{userId}: a real, hard delete, only reachable for
// an account never referenced by a RESTRICT foreign key elsewhere (store.DeleteAccount's own doc
// comment). Any other account, or the installation's only remaining active administrator, gets a
// clean 422 through storeErrorProblem instead of the underlying SQL constraint violation leaking
// out as an internal error.
func deleteUserHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		if err := st.DeleteAccount(r.Context(), r.PathValue("userId")); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// resetTOTPHandler is DELETE /users/{userId}/totp. Its behaviour splits by account kind (task
// TOTP-PORTAL-2): an internal account's TOTP is mandatory (ADR 0009), so a lost second factor forces
// re-enrolment -- the account is deactivated and a fresh enrolment token issued, exactly as before,
// its link always derived from internal.public_url (task PUBLIC-URL). A client account's TOTP is
// opt-in (docs/adr/0009), so there is no recovery-code mechanism to fall back on and none is needed:
// losing the device just rebases the account to the password-only state it was in before TOTP was
// ever activated -- store.DowngradePortalSecondFactor clears the secret and the flag, revokes every
// session, and leaves is_active untouched, so the client keeps using their existing password with no
// new enrolment link to redeem. The two paths are never conflated: an internal account never gets
// the 204 downgrade, and a client account never gets a re-enrolment token it has no use for.
func resetTOTPHandler(st *store.Store, publicURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}
		userID := r.PathValue("userId")

		kind, err := st.AccountKind(r.Context(), userID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		if kind == "client" {
			if err := st.DowngradePortalSecondFactor(r.Context(), userID); err != nil {
				WriteProblem(w, storeErrorProblem(r.Context(), err))
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		token, err := auth.ResetSecondFactor(r.Context(), st, userID, time.Now().UTC())
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, struct {
			EnrolmentToken string  `json:"enrolment_token"`
			EnrolmentURL   *string `json:"enrolment_url,omitempty"`
		}{EnrolmentToken: token, EnrolmentURL: enrollURLPtr(publicURL, token)})
	}
}

// resetPasswordHandler is POST /users/{userId}/password-reset: issues a single-use, short-lived
// reset token and revokes every existing session of the affected account in the same write
// (auth.ResetPassword, store.ResetPassword) -- docs/security.md section 3.3's unconditional "toda
// sessão do usuário é invalidada em troca de senha" applies from the moment the reset is issued,
// not only once it is redeemed. actor.UserID, the administrator issuing this, is what the audit
// event records as who acted -- never the affected userID.
// publicURL is internal.public_url (task PUBLIC-URL): this route only ever resets an internal
// account's password (RegisterUserRoutes is AdminOnly() throughout, and the portal has its own,
// separate account recovery), so its own link always derives from the internal surface's address.
func resetPasswordHandler(st *store.Store, publicURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		token, err := auth.ResetPassword(r.Context(), st, r.PathValue("userId"), actor.UserID, time.Now().UTC())
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, struct {
			ResetToken string  `json:"reset_token"`
			ResetURL   *string `json:"reset_url,omitempty"`
		}{ResetToken: token, ResetURL: enrollURLPtr(publicURL, token)})
	}
}
