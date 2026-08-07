# Vendored front-end dependencies

Task 8.2, docs/adr/0014-frontend-lit-sem-build.md: "o arquivo do Lit fica versionado em
`web/vendor/`, com versão fixada e registrada... nunca vem de CDN." This file is that record, kept
current by whoever bumps a version here, the same discipline `go.mod` already applies to every Go
dependency.

Every file below is copied byte for byte from the official npm tarball named next to it — nothing
here is minified, re-bundled or edited, including each file's own `//# sourceMappingURL` comment,
which points at a `.map` file this project does not vendor (an optional devtools aid, not a runtime
dependency; a browser's request for it 404s harmlessly). Anyone can re-derive every file here from
`npm pack <name>@<version>` and diff.

## Lit 3.3.3 (BSD-3-Clause)

`lit` is the umbrella package PEART code imports as `"lit"`. Its own `index.js` re-exports from
`lit-element` and `lit-html`, which in turn depends on `@lit/reactive-element` -- three more
packages, each vendored here at exactly the version `lit@3.3.3` itself depends on.

| npm package | version | integrity (npm registry `dist.integrity`) |
|---|---|---|
| `lit` | 3.3.3 | `sha512-fycuvZg/hkpozL00lm1pEJH5nN/lr9ZXd6mJI2HSN4+Bzc+LDNdEApJ6HFbPkdFNHLvOplIIuJvxkS4XUxqirw==` |
| `lit-html` | 3.3.3 | `sha512-el8M6jK2o3RXBnrSHX3ZKrsN8zEV63pSExTO1wYJz7QndGYZ8353e2a5PPX+qHe2aGayfnchQmkAojaWAREOIA==` |
| `lit-element` | 4.2.2 | `sha512-aFKhNToWxoyhkNDmWZwEva2SlQia+jfG0fjIWV//YeTaWrVnOxD89dPKfigCUspXFmjzOEUQpOkejH5Ly6sG0w==` |
| `@lit/reactive-element` | 2.1.2 | `sha512-pbCDiVMnne1lYUIaYNN5wrwQXDtHaYtg7YEFPeW+hws6U47WeFvISGUWekPGKWOP1ygrs0ef0o1VJMk1exos5A==` |

### Files vendored, and why only these

Each package publishes far more than PEART needs right now -- decorators, directives (`repeat`,
`classMap`, `until`, ...), an SSR code path -- none of it reachable from `LitElement`, `html` and
`css`, the only three names task 8.2's base class imports. Rather than vendor entire packages
speculatively, every file below was traced by hand from `lit/index.js`'s own imports, transitively,
stopping the moment a branch stopped needing another file. `@lit-labs/ssr-dom-shim`, a dependency
of both `lit-element` and `@lit/reactive-element` in their `package.json`, is never vendored at all:
both packages' `exports` maps route it only through their `node` condition, which a browser's
`browser`/`default` resolution never reaches -- confirmed by reading the files themselves, not
assumed from the dependency list.

A future task that needs a directive or a decorator vendors that one additional file when it
actually needs it, the same way this task vendored exactly six.

- `lit/index.js` -- the "lit" import in application code resolves here.
- `lit-element/lit-element.js` -- `LitElement` itself.
- `lit-html/lit-html.js` -- `html`, `render`, `noChange`; lit-element's own runtime dependency.
- `lit-html/is-server.js` -- re-exported by `lit/index.js`; a single `const isServer = false`.
- `@lit/reactive-element/reactive-element.js` -- `ReactiveElement`, the class `LitElement` extends.
- `@lit/reactive-element/css-tag.js` -- `css`, `CSSResult`, `unsafeCSS`.

### Resolving bare specifiers without a bundler

Every file above imports at least one sibling package by its bare npm name (`"lit-html"`,
`"@lit/reactive-element"`), which only Node-style module resolution or a browser import map can
follow -- a plain relative `<script type="module">` cannot. Chrome (the version this project's own
browser tests run against, confirmed empirically before committing to this design) does not support
an *external* import map (`<script type="importmap" src="...">`); only an inline one resolves bare
specifiers at all, and CSP's `script-src 'self'` blocks an inline script unless it is exempted by
its own SHA-256 hash -- not by `unsafe-inline`, which stays forbidden.

`web/importmap.go` is the single source of truth for that inline block's exact text; a future page
that imports from `"lit"` embeds it verbatim, and `internal/httpapi`'s CSP header already computes
its script-src hash from that same Go constant, so the two can never silently drift apart --
`TestBaseElementRendersLightDOM` (`internal/httpapi`) proves this end to end, in a real browser,
before any page ships that actually needs it. See `web/importmap.go`'s own doc comment for the
mapping itself.
