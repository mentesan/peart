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
var themeCSS = template.CSS(themeCSSBytes)
