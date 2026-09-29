// SPDX-License-Identifier: AGPL-3.0-only

// Package portal embeds the client portal's own static front-end: one HTML shell per route, the
// portal's own vendored Lit runtime and component base class, its own API client, and the assets/
// subset of brand/web/ (favicon and app-icon) every page links to -- a complete copy independent
// of the top-level web package, per ADR 0007 and task 8.14's own acceptance line ("nada
// compartilhado além dos tokens CSS"). It holds no handler logic of its own; internal/portal
// mounts FS onto routes and applies its own security headers.
package portal

// ImportMapJSON is the browser import map every portal page that imports from "lit" embeds
// verbatim inside its own inline `<script type="importmap">` block. See web/vendor/MANIFEST.md
// (the internal surface's own copy) for why an inline, hash-allowlisted import map is what this
// architecture needs at all: an external import map does not resolve in this project's own test
// browser, and CSP's `script-src 'self'` blocks an inline script unless exempted by its own
// SHA-256 hash.
//
// Every key is a bare specifier one of web/portal/vendor's files imports by name; every value is
// that file's own path under /vendor, exactly as this package's FS serves it.
const ImportMapJSON = `{"imports":{"lit":"/vendor/lit/index.js","lit-element/lit-element.js":"/vendor/lit-element/lit-element.js","lit-html":"/vendor/lit-html/lit-html.js","lit-html/is-server.js":"/vendor/lit-html/is-server.js","@lit/reactive-element":"/vendor/@lit/reactive-element/reactive-element.js","@lit/reactive-element/css-tag.js":"/vendor/@lit/reactive-element/css-tag.js"}}`

// ImportMapScriptContent is the exact text a portal page's own
// `<script type="importmap">...</script>` block must contain, byte for byte, between its tags: a
// single leading and trailing newline around ImportMapJSON. cmd/peart-portal computes its CSP
// script-src hash from this exact string (portal.SecurityHeaders' importMapScriptHash parameter),
// so the constant, the hash and each page's own copy can never silently drift apart.
const ImportMapScriptContent = "\n" + ImportMapJSON + "\n"
