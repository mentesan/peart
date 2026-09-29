// SPDX-License-Identifier: AGPL-3.0-only

package web

// ImportMapJSON is the browser import map every page that imports from "lit" embeds verbatim
// inside its own inline `<script type="importmap">` block. web/vendor/MANIFEST.md explains why an
// inline, hash-allowlisted import map is what this architecture needs, confirmed empirically
// against this project's own test browser: an *external* import map
// (`<script type="importmap" src="...">`) does not resolve there at all, and CSP's
// `script-src 'self'` -- unsafe-inline stays forbidden -- blocks any inline script unless it is
// exempted by its own SHA-256 hash.
//
// Every key is a bare specifier one of the vendored files (web/vendor/MANIFEST.md) imports by
// name; every value is that file's own path under /vendor, exactly as web.FS serves it.
// lit/directives/repeat.js and lit-html/directives/repeat.js were added for task 8.9's coverage
// matrix, the one screen ADR 0014's own text singles out for update performance; every other
// vendored file this map lists dates to task 8.2.
const ImportMapJSON = `{"imports":{"lit":"/vendor/lit/index.js","lit-element/lit-element.js":"/vendor/lit-element/lit-element.js","lit-html":"/vendor/lit-html/lit-html.js","lit-html/is-server.js":"/vendor/lit-html/is-server.js","@lit/reactive-element":"/vendor/@lit/reactive-element/reactive-element.js","@lit/reactive-element/css-tag.js":"/vendor/@lit/reactive-element/css-tag.js","lit/directives/repeat.js":"/vendor/lit/directives/repeat.js","lit-html/directives/repeat.js":"/vendor/lit-html/directives/repeat.js"}}`

// ImportMapScriptContent is the exact text a page's own
// `<script type="importmap">...</script>` block must contain, byte for byte, between its tags: a
// single leading and trailing newline around ImportMapJSON. internal/httpapi computes its CSP
// script-src hash from this exact string; every page that imports from "lit" (web/components.html,
// web/findings.html, web/finding.html and any page after them) embeds it verbatim, so the constant,
// the hash and each page's own copy can never silently drift apart -- TestComponentsPageImportMapMatchesCanonical
// (internal/httpapi) is the automated check for that.
const ImportMapScriptContent = "\n" + ImportMapJSON + "\n"
