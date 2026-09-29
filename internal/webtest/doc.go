// SPDX-License-Identifier: AGPL-3.0-only

// Package webtest is the browser-test infrastructure task 8.5 (docs/adr/0014-frontend-lit-sem-build.md)
// asks for: chromedp driving real, headless Chrome against a real PEART internal server -- a real
// temporary SQLite database, migrated and seeded with demonstration data, every currently-implemented
// route wired together the same way a production boot eventually will -- with no Node anywhere in the
// process. Two things live here:
//
//   - App (app.go) boots that real server once per test and tears it down via t.Cleanup. seed.go and
//     session.go supply the demonstration data and the two demo logins (admin and pentester) a browser
//     test authenticates as.
//   - Watcher (watch.go) is the utility the task names directly: it collects every CSP violation,
//     console error and uncaught exception a browser session reports and fails the test if it saw any.
//     This is what keeps the CSP rule (CLAUDE.md invariant 14) from quietly becoming a recommendation --
//     a page that regresses into an inline handler or a broken import fails the very next time its test
//     runs, not months later when someone happens to open devtools.
//
// # Running locally
//
// go test ./... already runs every browser test in this repository; no separate command or flag is
// needed. Two things make that safe on a machine that has never touched this project before:
//
//   - RequireChrome (chrome.go) skips a test outright, with a clear reason, on any machine where no
//     working Chrome or Chromium is found -- checked once per test binary run, not once per test, so
//     the cost of finding out is paid at most once. Install Google Chrome, Chromium, or set CHROME_PATH
//     (chromedp's own environment variable) to a binary, and the same tests that were skipping start
//     running with no other change.
//   - go test -short skips every browser test unconditionally, for the fast inner loop of iterating on
//     non-front-end code without paying Chrome's startup cost at all.
//
// ADR 0014 accepts Chromium as a permanent development dependency for exactly this reason: real
// browser behavior is the only thing that actually proves a CSP header, an import map or a light DOM
// component works, and no amount of reading source substitutes for it.
package webtest
