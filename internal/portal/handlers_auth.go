package portal

import (
	"errors"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/auth"
)

// RegisterAuthRoutes registers every route under /auth against authSvc and readSvc:
// api/openapi-portal.yaml's POST /auth/login, POST /auth/totp, GET /auth/session and
// DELETE /auth/session. Login and TOTP completion are each rate limited per client IP --
// docs/security.md section 11's "limitação de taxa nas rotas de autenticação" -- on top of the
// account/origin lockout AuthService already enforces itself: two independent defenses against two
// different costs, a flood of requests regardless of target, and repeated guesses against one
// account.
func RegisterAuthRoutes(r *Router, authSvc *AuthService, readSvc *ReadService) {
	loginLimiter := NewRateLimiter(10, time.Minute)
	totpLimiter := NewRateLimiter(10, time.Minute)

	r.Handle("POST /auth/login", Public(), loginLimiter.Middleware(loginHandler(authSvc)))
	r.Handle("POST /auth/totp", Public(), totpLimiter.Middleware(totpHandler(authSvc, readSvc)))
	r.Handle("GET /auth/session", Authenticated(), RequireSession(authSvc)(getSessionHandler(readSvc)))
	// DELETE /auth/session is declared Public(), not Authenticated(): AuthService.Logout is
	// deliberately idempotent for a request with no cookie, an unknown token, or an
	// already-revoked session -- the contract documents only "204 Session terminated", no 401 --
	// so gating it behind RequireSession would turn an already-logged-out client's second call
	// into a failure the contract never promised.
	r.Handle("DELETE /auth/session", Public(), logoutHandler(authSvc))
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginResponse struct {
	TOTPRequired bool   `json:"totp_required"`
	ChallengeID  string `json:"challenge_id,omitempty"`
}

// loginHandler is POST /auth/login: api/openapi-portal.yaml's own response only ever carries
// totp_required and, when true, challenge_id -- never the full PortalSession, even on immediate
// success. A caller learns the rest from GET /auth/session, once the Set-Cookie header this handler
// writes on that success path is attached to the next request.
func loginHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body loginRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, Unauthorized("invalid request body"))
			return
		}

		result, err := authSvc.Login(r.Context(), body.Email, body.Password, clientIP(r), r.UserAgent(), time.Now())
		switch {
		case err == nil:
			if result.Cookie != nil {
				http.SetCookie(w, result.Cookie)
			}
			writeJSON(w, http.StatusOK, loginResponse{TOTPRequired: result.TOTPRequired, ChallengeID: result.ChallengeID})
		case errors.Is(err, ErrLocked):
			WriteProblem(w, TooManyRequests("too many attempts, try again later"))
		case errors.Is(err, auth.ErrInvalidCredentials):
			WriteProblem(w, Unauthorized("invalid email or password"))
		default:
			WriteProblem(w, InternalError(r.Context(), err))
		}
	}
}

type totpRequest struct {
	ChallengeID string `json:"challenge_id"`
	Code        string `json:"code"`
}

// totpHandler is POST /auth/totp: on success it answers with the full PortalSession, unlike
// /auth/login, since this is the step that actually establishes the session for a TOTP-enabled
// account.
func totpHandler(authSvc *AuthService, readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body totpRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, Unauthorized("invalid request body"))
			return
		}

		result, err := authSvc.CompleteTOTP(r.Context(), body.ChallengeID, body.Code, clientIP(r), r.UserAgent(), time.Now())
		if err != nil {
			if errors.Is(err, ErrInvalidChallenge) {
				WriteProblem(w, Unauthorized("invalid or expired challenge"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		http.SetCookie(w, result.Cookie)
		writeSession(w, r, readSvc, result.Actor)
	}
}

// getSessionHandler is GET /auth/session, reached only once RequireSession has already resolved
// the caller's Actor.
func getSessionHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := ActorFromContext(r.Context())
		if !ok {
			WriteProblem(w, Unauthorized("no valid session"))
			return
		}
		writeSession(w, r, readSvc, actor)
	}
}

type portalSessionResponse struct {
	UserID      string    `json:"user_id"`
	DisplayName string    `json:"display_name"`
	ClientName  string    `json:"client_name"`
	Locale      string    `json:"locale"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// writeSession looks up actor's client name and writes the PortalSession response body, shared by
// the two routes that ever answer with one: POST /auth/totp on success, and GET /auth/session.
func writeSession(w http.ResponseWriter, r *http.Request, readSvc *ReadService, actor Actor) {
	clientName, err := readSvc.GetClientName(r.Context(), actor.ClientID)
	if err != nil {
		WriteProblem(w, InternalError(r.Context(), err))
		return
	}
	writeJSON(w, http.StatusOK, portalSessionResponse{
		UserID: actor.UserID, DisplayName: actor.DisplayName, ClientName: clientName,
		Locale: actor.Locale, ExpiresAt: actor.ExpiresAt,
	})
}

// logoutHandler is DELETE /auth/session: always 204, per AuthService.Logout's own idempotency.
func logoutHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := authSvc.Logout(r.Context(), r, clientIP(r), r.UserAgent(), time.Now()); err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
