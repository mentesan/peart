# Vendored front-end dependencies (client portal)

Task 8.14, docs/adr/0014-frontend-lit-sem-build.md: the portal's own copy of Lit, independent of
`web/vendor/`. ADR 0007 and the task's own acceptance line -- "nada compartilhado além dos tokens
CSS" -- rule out serving one physical copy to both surfaces; each ships its own, even though the
bytes below happen to be identical to `web/vendor/`'s own, because both were vendored from the same
npm packages at the same version. Anyone can re-derive every file here from `npm pack <name>@<version>`
and diff, the same discipline `web/vendor/MANIFEST.md` documents.

Task S-02: this tree's own byte integrity is covered by `web/vendor/SHA256SUMS`, one manifest for
both vendor trees (`make vendor-guard`) -- see that file's own doc comment for the procedure. Bumping
a version here needs the same `make vendor-guard-baseline` regeneration `web/vendor/MANIFEST.md`
describes.

## Lit 3.3.3 (BSD-3-Clause)

| npm package | version | integrity (npm registry `dist.integrity`) |
|---|---|---|
| `lit` | 3.3.3 | `sha512-fycuvZg/hkpozL00lm1pEJH5nN/lr9ZXd6mJI2HSN4+Bzc+LDNdEApJ6HFbPkdFNHLvOplIIuJvxkS4XUxqirw==` |
| `lit-html` | 3.3.3 | `sha512-el8M6jK2o3RXBnrSHX3ZKrsN8zEV63pSExTO1wYJz7QndGYZ8353e2a5PPX+qHe2aGayfnchQmkAojaWAREOIA==` |
| `lit-element` | 4.2.2 | `sha512-aFKhNToWxoyhkNDmWZwEva2SlQia+jfG0fjIWV//YeTaWrVnOxD89dPKfigCUspXFmjzOEUQpOkejH5Ly6sG0w==` |
| `@lit/reactive-element` | 2.1.2 | `sha512-pbCDiVMnne1lYUIaYNN5wrwQXDtHaYtg7YEFPeW+hws6U47WeFvISGUWekPGKWOP1ygrs0ef0o1VJMk1exos5A==` |

## qrcode-generator 2.0.4 (MIT)

Task TOTP-PORTAL, self-service TOTP activation's own QR code -- the client-portal counterpart to
`web/vendor/MANIFEST.md`'s own qrcode-generator entry, same version, same reasoning: one file, zero
runtime dependencies, no import map entry needed since `web/portal/js/components/totp-qr.js` imports
it by its own absolute path, `/vendor/qrcode-generator/qrcode.mjs`, never by bare specifier.

| npm package | version | integrity (npm registry `dist.integrity`) |
|---|---|---|
| `qrcode-generator` | 2.0.4 | `sha512-mZSiP6RnbHl4xL2Ap5HfkjLnmxfKcPWpWe/c+5XxCuetEenqmNFf1FH/ftXPCtFG5/TDobjsjz6sSNL0Sr8Z9g==` |

- `dist/qrcode.mjs` -- the package's own `exports.import` entry. Only `qrcode()`'s `addData`,
  `make`, `getModuleCount` and `isDark` are ever called; `totp-qr.js` draws the QR code itself with
  Canvas 2D `fillRect` calls, never this package's own `createImgTag`/`createDataURL`/
  `createTableTag` helpers, none of which this surface's CSP (`img-src 'self'`, `style-src 'self'`,
  neither carrying `data:` or `unsafe-inline`) would let a data: `<img>` or an inline `style=""`
  attribute through.

### Files vendored, and why only these

The portal has no screen with `web/vendor/MANIFEST.md`'s own update-performance concern (the
internal surface's coverage matrix, task 8.9) -- every list here is read only, and the largest of
them, published findings within one engagement, is realistically small. `repeat` and the directive
machinery it needs are therefore not vendored: only the six files a plain `LitElement`/`html`/`css`
component needs.

- `lit/index.js` -- the `"lit"` import in application code resolves here.
- `lit-element/lit-element.js` -- `LitElement` itself.
- `lit-html/lit-html.js` -- `html`, `render`, `noChange`; lit-element's own runtime dependency.
- `lit-html/is-server.js` -- re-exported by `lit/index.js`; a single `const isServer = false`.
- `@lit/reactive-element/reactive-element.js` -- `ReactiveElement`, the class `LitElement` extends.
- `@lit/reactive-element/css-tag.js` -- `css`, `CSSResult`, `unsafeCSS`.

### Resolving bare specifiers without a bundler

Same constraint as the internal surface: `web/portal/importmap.go` is this surface's own single
source of truth for its inline `<script type="importmap">` block, and this surface's own CSP
`script-src` hash is computed from that same Go constant -- see its doc comment for the mapping.
