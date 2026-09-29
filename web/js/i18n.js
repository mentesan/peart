// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The internal surface's own interface string catalogue runtime (docs/prd.md section 16). This is
 * a new, independent copy of web/portal/js/i18n.js, not shared with it -- the two surfaces read the
 * same locales/*.json files (the one resource genuinely common to both, alongside tokens.css), but
 * everything about how a page reaches them is its own copy, the same discipline every other piece
 * of JavaScript in this codebase already follows between the two surfaces.
 *
 * Locale is read from the session, GET /api/v1/auth/session, the same source
 * web/js/api.js's own Session typedef already carries a locale field for. A request with no valid
 * session -- every page before task 4.2's own session-to-request middleware exists, which is every
 * page today -- fails that fetch and falls back to English, docs/prd.md section 16's own default.
 * That fallback is not a workaround specific to this file: it is the documented default behaviour,
 * exercised the same way once a real session exists.
 */

const SESSION_URL = "/api/v1/auth/session";
const CATALOG_BASE = "/locales/";
const DEFAULT_LOCALE = "en";

/** @type {Promise<void> | null} */
let readyPromise = null;

/** @type {Record<string, string>} */
let catalog = {};

/** @returns {Promise<string>} */
async function detectLocale() {
  try {
    const res = await fetch(SESSION_URL, { credentials: "same-origin" });
    if (!res.ok) return DEFAULT_LOCALE;
    const session = await res.json();
    return typeof session.locale === "string" && session.locale ? session.locale : DEFAULT_LOCALE;
  } catch {
    return DEFAULT_LOCALE;
  }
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
  const locale = await detectLocale();
  // web/*.html's own <html lang="en"> is static, but the session's own locale can render the
  // interface in a different language -- a screen reader pronouncing that content under the wrong
  // lang profile is exactly what WCAG 3.1.1/3.1.2 name. detectLocale always returns a non-empty
  // string (DEFAULT_LOCALE on any failure), so this never needs a guard.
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
 * English, with no session) has loaded. web/js/base.js's own BaseElement awaits this before every
 * component's first render, so nothing ever paints an empty string or the wrong locale's text.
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
