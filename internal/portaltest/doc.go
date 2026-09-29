// SPDX-License-Identifier: AGPL-3.0-only

// Package portaltest is task 8.14's own browser-test infrastructure for the client portal: real
// headless Chrome, driven by chromedp, against a real cmd/peart-portal-shaped server -- a real
// temporary SQLite database, migrated and seeded with two demonstration client tenants, the
// complete router from tasks 8.11-8.14, no Node anywhere in the process.
//
// This is a new, separate package from internal/webtest, not an extension of it, for a reason
// specific to this codebase: internal/webtest.App wires the internal surface's own routers
// (internal/httpapi), and ADR 0007's trust boundary is exactly the one this whole browser-test
// package exists to exercise honestly -- a test harness for the portal that happened to import
// internal/httpapi too would blur the same boundary the production code goes out of its way to
// keep apart. What genuinely has nothing to do with either surface -- Watcher (CSP and console
// error capture) and RequireChrome (skip when no browser is available) -- is reused directly from
// internal/webtest instead of copied, since both are already generic.
//
// App (app.go) boots a real server once per test and tears it down via t.Cleanup. seed.go supplies
// two independent client tenants with real content (published and draft findings, evidence
// renditions, a retest, a released report), the raw material docs/ux-flows.md section 9's own six
// steps need a browser test to click through. session.go supplies two ways into a session: LoginAs
// injects an already-issued cookie via CDP, for every test that is not itself testing the login
// form; LoginViaUI drives the real /login.html form, for the one test that is.
package portaltest
