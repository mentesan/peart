package portal

import (
	"errors"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/auth"
)

// RegisterAuthRoutes registers every route under /auth against authSvc and readSvc:
// api/openapi-portal.yaml's POST /auth/login, POST /auth/totp, GET /auth/session,
// DELETE /auth/session, and, since task 11.5, POST /auth/enroll and POST /auth/enroll/confirm for
// redeeming an administrator-issued portal invite. Login, TOTP completion and enrollment are each
// rate limited per client IP -- docs/security.md section 11's "limitação de taxa nas rotas de
// autenticação" -- on top of the account/origin lockout AuthService already enforces itself for
// login: two independent defenses against two different costs, a flood of requests regardless of
// target, and repeated guesses against one account.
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

	enrollLimiter := NewRateLimiter(10, time.Minute)
	r.Handle("POST /auth/enroll", Public(), enrollLimiter.Middleware(beginEnrollmentHandler(authSvc)))
	r.Handle("POST /auth/enroll/confirm", Public(), enrollLimiter.Middleware(confirmEnrollmentHandler(authSvc, readSvc)))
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

type beginEnrollmentRequest struct {
	Token string `json:"token"`
}

type beginEnrollmentResponse struct {
	Email        string `json:"email"`
	PendingToken string `json:"pending_token"`
}

// beginEnrollmentHandler is POST /auth/enroll: the lookup entry point for a portal invite
// task 11.5's admin-initiated account creation issues. Every failure -- unknown, expired or
// already-used token, or one issued to an internal rather than client account -- answers with the
// same 401, so a caller probing tokens learns nothing about which part was wrong, the same
// indistinguishability ChallengeSigner's own doc comment describes for challenge_id.
func beginEnrollmentHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body beginEnrollmentRequest
		if err := decodeJSON(r, &body); err != nil || body.Token == "" {
			WriteProblem(w, Unauthorized("invalid or expired link"))
			return
		}

		email, pendingToken, err := authSvc.BeginEnrollment(r.Context(), body.Token, time.Now())
		if err != nil {
			if errors.Is(err, auth.ErrEnrollmentTokenInvalid) {
				WriteProblem(w, Unauthorized("invalid or expired link"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, beginEnrollmentResponse{Email: email, PendingToken: pendingToken})
	}
}

type confirmEnrollmentRequest struct {
	Token        string `json:"token"`
	PendingToken string `json:"pending_token"`
	Password     string `json:"password"`
}

// confirmEnrollmentHandler is POST /auth/enroll/confirm: sets the invited account's own first
// password and, on success, establishes a real session in the same response -- writeSession, the
// same helper /auth/totp's own success path already shares, so this answers with the identical
// PortalSession shape a fresh login would.
func confirmEnrollmentHandler(authSvc *AuthService, readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body confirmEnrollmentRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, Unauthorized("invalid request body"))
			return
		}
		if body.Token == "" || body.PendingToken == "" {
			WriteProblem(w, Unauthorized("invalid or expired link"))
			return
		}
		if body.Password == "" {
			WriteProblem(w, Unauthorized("password is required"))
			return
		}

		result, err := authSvc.ConfirmEnrollment(
			r.Context(), body.Token, body.PendingToken, body.Password, clientIP(r), r.UserAgent(), time.Now(),
		)
		if err != nil {
			if errors.Is(err, ErrInvalidChallenge) {
				WriteProblem(w, Unauthorized("invalid or expired link"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		http.SetCookie(w, result.Cookie)
		writeSession(w, r, readSvc, result.Actor)
	}
}
