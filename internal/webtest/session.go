// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/store"
)

// DemoUser is one demonstration internal account App creates, together with a session cookie for it
// that is already valid -- issued directly through Store.CreateSession, the same way
// internal/httpapi/engagement_test.go's own tests inject an Actor, except carried as a real cookie a
// browser can send instead of a Go context value a browser cannot.
type DemoUser struct {
	UserID string
	Role   domain.UserRole
	Cookie *http.Cookie
}

// createDemoUser creates an internal account and a fresh session for it in one step, skipping
// /auth/login and TOTP entirely. The account is left inactive (CreateInternalAccount's own default):
// nothing here checks IsActive, and internal/store deliberately has no "activate without TOTP"
// method for this package to call instead -- ADR 0009's enrolment gate is not a hurdle this package
// works around, it is simply not on the path a directly-issued session takes.
func createDemoUser(ctx context.Context, st *store.Store, email, displayName string, role domain.UserRole) (DemoUser, error) {
	now := time.Now().UTC()

	enrollmentToken, err := auth.GenerateSessionToken()
	if err != nil {
		return DemoUser{}, fmt.Errorf("webtest: generate placeholder enrollment token: %w", err)
	}
	userID, err := st.CreateInternalAccount(
		ctx, store.CLIActor(), email, displayName, role, "webtest-unused-password-hash",
		auth.HashSessionToken(enrollmentToken), now.Add(24*time.Hour),
	)
	if err != nil {
		return DemoUser{}, fmt.Errorf("webtest: create demo account %s: %w", email, err)
	}

	_, token, err := st.CreateSession(ctx, userID, auth.SurfaceInternal, "127.0.0.1", "webtest", now, auth.DefaultTimeouts)
	if err != nil {
		return DemoUser{}, fmt.Errorf("webtest: create demo session for %s: %w", email, err)
	}

	cookie := auth.NewSessionCookie(auth.SurfaceInternal, token, now.Add(auth.DefaultTimeouts.Absolute), false)
	return DemoUser{UserID: userID, Role: role, Cookie: cookie}, nil
}

// sessionBridge is test-only scaffolding standing in for the production session-to-Actor middleware
// that does not exist yet -- internal/httpapi/actor.go's own doc comment names the gap explicitly:
// "the gap flagged since task 4.2: no session-to-request middleware exists yet." A browser can only
// ever authenticate over the wire, via a cookie, so App has to supply something that turns one into
// an httpapi.Actor for the real router to see, or no route beyond Public() would ever be reachable
// from chromedp.
//
// Do not copy this into cmd/peart. A real session middleware has to get several things right that
// this one deliberately does not attempt, because deciding them is not this package's job: rotating
// the session token, touching last_seen_at at some throttled interval instead of never, recording a
// login in the audit trail, deciding what happens to a session whose account was deactivated after
// the session was issued. This function exists only to make a cookie App itself issued resolve back
// to the same Actor, inside a test.
func sessionBridge(st *store.Store) httpapi.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, err := auth.SessionTokenFromRequest(r, auth.SurfaceInternal)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			rec, err := st.GetSessionByTokenHash(r.Context(), auth.HashSessionToken(token), auth.SurfaceInternal)
			if err != nil || !rec.IsValid(time.Now(), auth.DefaultTimeouts) {
				next.ServeHTTP(w, r)
				return
			}

			account, err := st.GetAccount(r.Context(), rec.UserID)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			actor := httpapi.Actor{
				UserID:      account.ID,
				Role:        account.Role,
				DisplayName: account.DisplayName,
				Locale:      account.Locale,
				IsEngagementMember: func(ctx context.Context, engagementID string) (bool, error) {
					return st.IsEngagementMember(ctx, engagementID, account.ID)
				},
			}
			next.ServeHTTP(w, r.WithContext(httpapi.WithActor(r.Context(), actor)))
		})
	}
}

// LoginAs returns a chromedp action that installs user's session cookie into the browser for
// baseURL's origin via the DevTools protocol, so a subsequent chromedp.Navigate to that origin
// arrives already authenticated. It must run before the first navigation in the sequence passed to
// chromedp.Run: CDP's Network.setCookie writes directly into the browser's cookie jar, unlike a
// cookie a page could set for itself, which is exactly what lets it set an HttpOnly, Secure cookie
// the way a real login response does -- a page's own JavaScript could never do either.
//
// Do not use this to reach a page that mounts <peart-header-identity> (users.html, clients.html,
// profile.html, engagement.html): its own connectedCallback fires a GET /auth/session immediately,
// and that request has, in practice, consistently lost the race against this cookie actually being
// visible to the page's very first outgoing request, redirecting to /login.html before anything on
// the target page ever renders -- found while writing client_edit_test.go's own TestEditClientOverBrowser.
// Every existing LoginAs-based test already avoids this by construction, reaching only pages
// (findings.html, coverage.html, finding.html, a bare JSON endpoint) that never mount that element.
// A page that does needs the real login form instead, the way nav_test.go and client_edit_test.go
// both do.
func LoginAs(baseURL string, user DemoUser) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		expires := cdp.TimeSinceEpoch(user.Cookie.Expires)
		return network.SetCookie(user.Cookie.Name, user.Cookie.Value).
			WithURL(baseURL).
			WithPath(user.Cookie.Path).
			WithHTTPOnly(user.Cookie.HttpOnly).
			WithSecure(user.Cookie.Secure).
			WithSameSite(network.CookieSameSiteLax).
			WithExpires(&expires).
			Do(ctx)
	})
}
