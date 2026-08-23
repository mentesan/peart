# PEART brand assets (web)

Canonical brand assets for the internal surface, the client portal and embedded UI.

## Identity

- Motif: a terminal prompt `>_`, on charcoal, with a red accent.
- Wordmark: `PEART` in a bold geometric face, the `>_` forming the `P` and the brand red as the
  counter of the `A`. Black on light backgrounds, white on dark.
- Palette: charcoal `#0f172a`, white `#ffffff`, brand red `#b91c1c`. Red is the brand signature; it
  does not replace the semantic severity red used in the UI, both share the hue by design.

## Canonical assets

### Full logo (wordmark) — `png/`
Raster, transparent, sourced from the brand kit. 1280px is the reference width; 640px for compact
placements. More than enough for web, README and login. If a resolution-independent wordmark is ever
needed (large print, free recolor), vectorize by tracing, do not hand-edit the raster.
- `peart-wordmark-black-1280.png`, `-640.png` — light backgrounds.
- `peart-wordmark-white-1280.png`, `-640.png` — dark backgrounds and the app header.

### Compact mark / favicon / app-icon — `svg/` + `png/`
Vector. A five-letter wordmark is illegible at 16px, so the compact identity is the `>_` alone. This
is the favicon, the app icon, and the mark for tight spaces.
- `svg/peart-mark.svg` — `>_` tile, charcoal background. Canonical mark and favicon source.
- `svg/favicon.svg` — same art, named for the favicon slot.
- `svg/peart-mark-bare.svg` — `>_` with no tile, white glyphs, transparent, for placing directly on a
  charcoal UI surface.
- `png/favicon-16/32/48/180/512.png`, `png/apple-touch-icon.png` — rasterized favicon/app-icon sizes.
- `png/peart-mark-bare-64/128/256/512.png` — rasterized transparent `>_` for dark UI.

### Login illustration — `illustration/`
- `peart-login-illustration.png` — hooded-operator illustration, transparent. Pentester login screen
  only, never the portal (ADR on surface separation: the portal is the client's calm surface).

## Alternate (all-vector wordmark) — `svg/alt/`
A fully vectorized wordmark family kept as an option, not the canonical logo. Cleaner and
scale-free, but it drops the `>_` from the letters (the `>_` lives only in the mark). Use only if the
project later standardizes on an all-vector identity.
- `alt/peart-wordmark.svg`, `alt/peart-wordmark-white.svg`, `alt/peart-lockup.svg`.

## Regenerating rasters

The mark SVGs render in any browser; rasterize each at the target pixel size against a transparent
canvas (headless Chromium or `resvg`/`rsvg-convert`). Wordmark rasters are resized from the brand-kit
masters. Assets are committed pre-rendered; do not add a build step to the app for this.
