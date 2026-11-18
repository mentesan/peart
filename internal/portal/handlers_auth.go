// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"errors"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/auth"

	"github.com/mentesan/peart/internal/config"
)

// RegisterAuthRoutes registers every route under /auth against authSvc and readSvc:
// api/openapi-portal.yaml's POST /auth/login, POST /auth/totp, GET /auth/session,
// DELETE /auth/session, and, since task 11.5, POST /auth/enroll and POST /auth/enroll/confirm for
// redeeming an administrator-issued portal invite. Login, TOTP completion and enrollment are each
// rate limited per client IP -- docs/security.md section 11's "limitação de taxa nas rotas de
// autenticação" -- on top of the per-account lockout AuthService already enforces itself, in Login
// (account and origin keys) and, since task THE-PORTAL-SECOND-FACTOR-IS-LIMITED-TOO, in
// CompleteTOTP (its own second-factor key): two independent defenses against two different costs, a
// flood of requests regardless of target, and repeated guesses against one account from wherever
// they come from.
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

	// Task TOTP-PORTAL: self-service TOTP, opt in per ADR 0009, never required. Under /auth/ (not a
	// separate /account prefix) because make portal-guard's own rule is "writes only under /auth" --
	// these three are real writes (activating or deactivating TOTP), and this surface has no other
	// place a write is allowed to live. Authenticated()/RequireSession, the same as GET
	// /auth/session just above: every one of these acts on the caller's own account, from the
	// session, never a path parameter naming someone else's.
	wrap := RequireSession(authSvc)
	r.Handle("POST /auth/totp/activation", Authenticated(), wrap(beginTOTPActivationHandler(authSvc)))
	r.Handle("POST /auth/totp/activation/confirm", Authenticated(), wrap(confirmTOTPActivationHandler(authSvc)))
	r.Handle("DELETE /auth/totp/activation", Authenticated(), wrap(disableTOTPHandler(authSvc)))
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

		result, err := authSvc.Login(
			r.Context(), body.Email, body.Password, config.ClientIPFrom(r), r.UserAgent(), time.Now())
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

		result, err := authSvc.CompleteTOTP(
			r.Context(), body.ChallengeID, body.Code, config.ClientIPFrom(r), r.UserAgent(), time.Now())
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
	// TOTPEnabled is task TOTP-PORTAL's own addition: the account security page needs this on the
	// same round trip GET /auth/session already makes, rather than a second call just to learn
	// whether to offer "activate" or "deactivate".
	TOTPEnabled bool `json:"totp_enabled"`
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
		Locale: actor.Locale, ExpiresAt: actor.ExpiresAt, TOTPEnabled: actor.TOTPEnabled,
	})
}

// logoutHandler is DELETE /auth/session: always 204, per AuthService.Logout's own idempotency.
func logoutHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := authSvc.Logout(r.Context(), r, config.ClientIPFrom(r), r.UserAgent(), time.Now()); err != nil {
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
			r.Context(), body.Token, body.PendingToken, body.Password, config.ClientIPFrom(r), r.UserAgent(), time.Now(),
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

// ---------------------------------------------------------------------------------------------
// Self-service TOTP (task TOTP-PORTAL)
// ---------------------------------------------------------------------------------------------

type beginTOTPActivationResponse struct {
	PendingToken    string `json:"pending_token"`
	ProvisioningURI string `json:"provisioning_uri"`
}

// beginTOTPActivationHandler is POST /auth/totp/activation: generates a fresh secret for the
// caller's own account and returns it packed into pending_token plus a provisioning_uri for a QR
// code -- nothing is written to the account until confirmTOTPActivationHandler verifies a code
// against it.
func beginTOTPActivationHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := ActorFromContext(r.Context())
		if !ok {
			WriteProblem(w, Unauthorized("no valid session"))
			return
		}

		pendingToken, provisioningURI, err := authSvc.BeginTOTPActivation(r.Context(), actor.UserID, time.Now())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, beginTOTPActivationResponse{
			PendingToken: pendingToken, ProvisioningURI: provisioningURI,
		})
	}
}

type confirmTOTPActivationRequest struct {
	PendingToken string `json:"pending_token"`
	Code         string `json:"code"`
}

// confirmTOTPActivationHandler is POST /auth/totp/activation/confirm: the second step
// beginTOTPActivationHandler's own pending_token exists for. Every failure -- a missing field, an
// expired or forged pending_token, one issued to a different session, or a wrong code -- answers
// with the same 401, the same indistinguishability this file's own enrollment handlers already give
// their equivalent failures.
func confirmTOTPActivationHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := ActorFromContext(r.Context())
		if !ok {
			WriteProblem(w, Unauthorized("no valid session"))
			return
		}

		var body confirmTOTPActivationRequest
		if err := decodeJSON(r, &body); err != nil || body.PendingToken == "" || body.Code == "" {
			WriteProblem(w, Unauthorized("invalid or expired challenge"))
			return
		}

		err := authSvc.ConfirmTOTPActivation(
			r.Context(), actor.UserID, body.PendingToken, body.Code, config.ClientIPFrom(r), r.UserAgent(), time.Now(),
		)
		if err != nil {
			if errors.Is(err, ErrInvalidChallenge) {
				WriteProblem(w, Unauthorized("invalid or expired challenge"))
				return
			}
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// disableTOTPHandler is DELETE /auth/totp/activation: the client's own self-service "desativar",
// while already authenticated -- always 204, the same idempotency logoutHandler's own doc comment
// describes for a comparable "turn something off, no matter its current state" action.
func disableTOTPHandler(authSvc *AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := ActorFromContext(r.Context())
		if !ok {
			WriteProblem(w, Unauthorized("no valid session"))
			return
		}

		if err := authSvc.DisableTOTP(r.Context(), actor.UserID, config.ClientIPFrom(r), r.UserAgent()); err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
