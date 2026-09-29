// SPDX-License-Identifier: AGPL-3.0-only

// Package locales embeds the interface string catalogues (docs/prd.md section 16): one JSON file
// per locale, versioned in this directory so contributing a new language is a pull request, not an
// installation-time upload. It holds no logic of its own -- internal/i18n parses and validates what
// this package only carries as bytes, the same split web/embed.go and internal/httpapi keep for the
// page shell.
//
// en.json is canonical: docs/prd.md section 16's own default, and the fallback every other locale
// falls back to key by key. Every other locale file may be an incomplete subset; internal/i18n's
// MissingKeys is what the CI check (make i18n-check) and each surface's own browser runtime use to
// find the gaps, never silently.
package locales

import "embed"

//go:embed en.json pt-BR.json
var FS embed.FS
