// SPDX-License-Identifier: AGPL-3.0-only

// Package i18n implements docs/prd.md section 16's interface catalogue: parsing, and comparing for
// completeness, the locale files locales/ embeds. It carries no runtime lookup of its own for a
// page to call -- ADR 0014's architecture puts every interface string in the browser, in a Lit
// component, never rendered server side -- so the actual key lookup with English fallback lives in
// web/js/i18n.js and web/portal/js/i18n.js, one independent copy per surface, mirroring every other
// piece of front-end code this codebase deliberately does not share between them. This package is
// what both those browser runtimes are served from (via each surface's own webui.go), and what the
// missing-key check (cmd/peart i18n-check, wired into `make check` as a warning, never a failure)
// runs against.
//
// The report label catalogue (docs/prd.md section 16's second, independent catalogue, task 9.6) is
// not this package: internal/report/labels.go has its own, because its language is chosen per
// Engagement and Perfil, never by the interface's own locale, and the two must never be confused
// with each other -- that independence is docs/prd.md's own explicit acceptance criterion.
package i18n
