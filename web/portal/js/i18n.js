// @ts-check

/**
 * The client portal's own interface string catalogue runtime (docs/prd.md section 16). This is a
 * new, independent copy of web/js/i18n.js, not shared with it -- the two surfaces read the same
 * locales/*.json files (the one resource genuinely common to both, alongside tokens.css), but
 * everything about how a page reaches them is its own copy, per task 8.14's own acceptance line.
 *
 * Locale is read from the session, GET /portal/api/v1/auth/session, the same source
 * web/portal/js/api.js's own PortalSession typedef already carries a locale field for -- unlike the
 * internal surface, the portal has a real, working session (task 8.11-8.13), so this fallback is
 * only ever exercised on an anonymous page (login.html) or a genuinely expired session, not on
 * every page unconditionally.
 */

const SESSION_URL = "/portal/api/v1/auth/session";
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
