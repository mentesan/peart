package web

// ImportMapJSON is the browser import map every page that imports from "lit" embeds verbatim
// inside its own inline `<script type="importmap">` block. web/vendor/MANIFEST.md explains why an
// inline, hash-allowlisted import map is what this architecture needs, confirmed empirically
// against this project's own test browser: an *external* import map
// (`<script type="importmap" src="...">`) does not resolve there at all, and CSP's
// `script-src 'self'` -- unsafe-inline stays forbidden -- blocks any inline script unless it is
// exempted by its own SHA-256 hash.
//
// Every key is a bare specifier one of the six vendored files (web/vendor/MANIFEST.md) imports by
// name; every value is that file's own path under /vendor, exactly as web.FS serves it.
const ImportMapJSON = `{"imports":{"lit":"/vendor/lit/index.js","lit-element/lit-element.js":"/vendor/lit-element/lit-element.js","lit-html":"/vendor/lit-html/lit-html.js","lit-html/is-server.js":"/vendor/lit-html/is-server.js","@lit/reactive-element":"/vendor/@lit/reactive-element/reactive-element.js","@lit/reactive-element/css-tag.js":"/vendor/@lit/reactive-element/css-tag.js"}}`

// ImportMapScriptContent is the exact text a page's own
// `<script type="importmap">...</script>` block must contain, byte for byte, between its tags: a
// single leading and trailing newline around ImportMapJSON. No page under web/ embeds it yet -- task
// 8.2 vendors Lit and this constant without shipping the first page that actually imports it -- but
// internal/httpapi computes its CSP script-src hash from this exact string, and
// TestBaseElementRendersLightDOM (internal/httpapi) embeds it verbatim in a real page served under
// that real CSP, so the constant, the hash and a page's own copy are already proven to agree before
// the first real page starts using it. A future page that adds this block copies it unchanged.
const ImportMapScriptContent = "\n" + ImportMapJSON + "\n"
