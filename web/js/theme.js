// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Theme preference, task REDESIGN-LOGIN.
 *
 * web/tokens.css has carried three theme states since the beginning -- bare :root for light, a
 * prefers-color-scheme block for the reader whose system asked for dark, and :root[data-theme] for
 * an explicit choice that overrides both -- but nothing anywhere ever set that attribute, so the
 * third state was unreachable. This is the missing half: one stored preference, applied before
 * anything paints, and one function to flip it.
 *
 * Every page gets the applying half, because web/js/base.js imports this module and every component
 * extends BaseElement; only the login screen currently offers the control that sets it
 * (peart-theme-toggle). A preference the reader has never expressed leaves the attribute off
 * entirely, which is what keeps "follow the system" the default rather than a third value this
 * module would have to invent.
 */

const STORAGE_KEY = "peart.theme";

/** @typedef {"light"|"dark"} Theme */

/**
 * storedTheme reads the saved preference, or null when there is none.
 *
 * Every access is guarded: localStorage throws outright, not returns null, in a browser configured
 * to block site data, and a theme is not worth a broken page.
 * @returns {Theme|null}
 */
export function storedTheme() {
  try {
    const value = localStorage.getItem(STORAGE_KEY);
    return value === "light" || value === "dark" ? value : null;
  } catch {
    return null;
  }
}

/**
 * activeTheme is what the reader is actually looking at right now: their own stored choice if they
 * made one, and otherwise whatever their system asked for.
 * @returns {Theme}
 */
export function activeTheme() {
  return storedTheme() ?? (window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
}

/** applyStoredTheme stamps a stored preference onto <html>, and does nothing at all without one. */
export function applyStoredTheme() {
  const theme = storedTheme();
  if (theme) document.documentElement.setAttribute("data-theme", theme);
}

/**
 * toggleTheme switches to the other theme, stamps it and stores it, and returns what it switched
 * to. Storing can fail the same way reading can; the switch still applies for this page either way,
 * which is the part the reader asked for.
 * @returns {Theme}
 */
export function toggleTheme() {
  const next = activeTheme() === "dark" ? "light" : "dark";
  document.documentElement.setAttribute("data-theme", next);
  try {
    localStorage.setItem(STORAGE_KEY, next);
  } catch {
    // Ignored on purpose: an unstorable preference is still worth applying to the page in hand.
  }
  return next;
}
