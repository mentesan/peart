// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	_ "embed"
	"html/template"
)

// themeCSS is theme.css's own bytes, embedded once here and injected inline into every generated
// page's own <head> (GenerateHTML, html.go) -- see theme.css's own doc comment for why this is a
// live copy distinct from web/theme/report.css, and why inline rather than a <link>.
//
//go:embed theme.css
var themeCSSBytes []byte

// themeCSS is themeCSSBytes typed as template.CSS, so html/template's own contextual escaping
// treats it as already-safe CSS content instead of applying its (much more restrictive, and here
// actively wrong) plain-string CSS-context escaping to a real stylesheet.
// G203 false positive: themeCSSBytes is go:embed'd from theme.css above, baked into the binary at
// compile time from a file in this repo -- never runtime or user data, nothing for the cast to
// leak.
var themeCSS = template.CSS(themeCSSBytes) //nolint:gosec
