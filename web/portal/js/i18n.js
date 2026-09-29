// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The client portal's own interface string catalogue runtime (docs/prd.md section 16). This is a
 * new, independent copy of web/js/i18n.js, not shared with it -- the two surfaces read the same
 * locales/*.json files (the one resource genuinely common to both, alongside tokens.css), but
 * everything about how a page reaches them is its own copy, per task 8.14's own acceptance line.
 *
 * Fase 23's own "o idioma do portal deve acompanhar o mesmo do browser": locale used to be read
 * from the session (GET /portal/api/v1/auth/session's own locale field, set once at account
 * creation with no self-service way for a client to change it afterward). Reported directly as
 * wanting the browser's own language instead -- the account's own stored locale is no longer read
 * for this at all, on purpose: a client contact whose consultancy set one language on their behalf
 * still sees the interface in whatever language their own browser is configured for. The account's
 * `locale` column and the session response's own field are untouched (nothing else in the codebase
 * reads either client-side), in case a real per-account preference is what a future task needs.
 */

const CATALOG_BASE = "/locales/";
const DEFAULT_LOCALE = "en";
// The only two catalogues locales/ actually has (embed.go's own directive) -- detectLocale never
// returns anything outside this set, so fetchCatalog's own 404-tolerant fallback is a safety net
// for a locale this list already forgot to update, not the normal path.
const SUPPORTED_LOCALES = ["en", "pt-BR"];

/** @type {Promise<void> | null} */
let readyPromise = null;

/** @type {Record<string, string>} */
let catalog = {};

/** Picks the first of navigator.languages (falling back to the single navigator.language) that
 * SUPPORTED_LOCALES actually has a catalogue for -- an exact match first ("pt-BR" itself), then a
 * language-only prefix match (a browser reporting "pt-PT" or bare "pt" still lands on "pt-BR", the
 * only Portuguese catalogue that exists, rather than falling straight through to English for a
 * dialect difference nobody asked this codebase to distinguish). DEFAULT_LOCALE is what a language
 * with no catalogue at all falls back to.
 * @returns {string} */
function detectLocale() {
  const languages = navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language];
  for (const lang of languages) {
    if (!lang) continue;
    const exact = SUPPORTED_LOCALES.find((l) => l.toLowerCase() === lang.toLowerCase());
    if (exact) return exact;
  }
  for (const lang of languages) {
    if (!lang) continue;
    const prefix = lang.split("-")[0].toLowerCase();
    const byPrefix = SUPPORTED_LOCALES.find((l) => l.toLowerCase().startsWith(prefix));
    if (byPrefix) return byPrefix;
  }
  return DEFAULT_LOCALE;
}

/** @param {string} locale @returns {Promise<Record<string, string>>} */
async function fetchCatalog(locale) {
  try {
    const res = await fetch(CATALOG_BASE + locale + ".json", { credentials: "same-origin" });
    if (!res.ok) return {};
    return await res.json();
  } catch {
    return {};
  }
}

async function load() {
  const locale = detectLocale();
  // web/portal/*.html's own <html lang="pt-BR"> is static, but the browser's own languages can
  // resolve to a different locale -- a screen reader pronouncing that content under the wrong lang
  // profile is exactly what WCAG 3.1.1/3.1.2 name. detectLocale always returns a non-empty string
  // (DEFAULT_LOCALE on any failure), so this never needs a guard.
  document.documentElement.lang = locale;
  const en = await fetchCatalog(DEFAULT_LOCALE);
  const loc = locale === DEFAULT_LOCALE ? en : await fetchCatalog(locale);

  // A key present in English but absent from the active locale falls back silently in t() below,
  // per docs/prd.md section 16 -- but "silently" means "never shown to the user as a raw key," not
  // "never reported anywhere." This is that report: docs/prd.md's own "gera registro."
  for (const key of Object.keys(en)) {
    if (!(key in loc)) {
      console.warn(`i18n: locale "${locale}" is missing key "${key}", falling back to English`);
    }
  }

  catalog = { ...en, ...loc };
}

/**
 * ensureCatalogLoaded resolves once the interface catalogue for the current session's locale (or
 * English, with no session) has loaded. web/portal/js/base.js's own BaseElement awaits this before
 * every component's first render, so nothing ever paints an empty string or the wrong locale's text.
 * @returns {Promise<void>}
 */
export function ensureCatalogLoaded() {
  if (!readyPromise) readyPromise = load();
  return readyPromise;
}

/**
 * t looks up key in the loaded catalogue. A key missing from the active locale already fell back
 * to English and was logged by ensureCatalogLoaded; a key missing from English too is a real bug --
 * a call site referencing a key nothing ever defined -- logged here, and never shown as the raw key
 * either (docs/prd.md section 16: "nunca exibindo a chave crua").
 * @param {string} key
 * @returns {string}
 */
export function t(key) {
  const value = catalog[key];
  if (value === undefined) {
    console.error(`i18n: unknown key "${key}"`);
    return "";
  }
  return value;
}
