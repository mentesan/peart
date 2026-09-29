// SPDX-License-Identifier: AGPL-3.0-only

package portal

import "embed"

// FS is every file this package embeds, rooted at web/portal/. It is never served directly to a
// client: http.FileServerFS(FS) resolves a request path against it the same way it would against a
// real directory, index.html included for a request to "/". tokens.css is deliberately not
// embedded here -- see internal/portal.RegisterWebUIRoutes' own doc comment for why it is served
// from a byte slice the caller injects instead.
//
//go:embed login.html enroll.html index.html engagement.html finding.html account.html
//go:embed shell.css components.css js vendor assets
var FS embed.FS
