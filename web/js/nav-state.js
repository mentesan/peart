// @ts-check

/**
 * The navigation rail's own collapsed preference (task REDESIGN-NAV), read and applied before any
 * component renders.
 *
 * Its own module for the same reason web/js/theme.js is one: base.js applies it at import time, and
 * peart-nav reads and writes it, so a shared module is what keeps the two from each holding a copy of
 * the key. Every access is guarded -- localStorage throws outright, not returns null, in a browser
 * configured to block site data, and a menu is not worth a broken page.
 */

const COLLAPSED_KEY = "peart.nav.collapsed";

/** The class the document element wears while the rail is collapsed. On the root because the grid
 * that lays the shell out is the page's own, and because that lets it be applied before any element
 * upgrades -- a rail that starts wide and snaps narrow one frame later is worse than either. */
export const COLLAPSED_CLASS = "app--nav-collapsed";

/** The class the document wears while the narrow-screen drawer is open. Never stored: a gesture, not
 * a preference. */
export const OPEN_CLASS = "app--nav-open";

/** @returns {boolean} whether the reader collapsed the rail. */
export function navCollapsed() {
  try {
    return localStorage.getItem(COLLAPSED_KEY) === "1";
  } catch {
    return false;
  }
}

/** @param {boolean} collapsed */
export function setNavCollapsed(collapsed) {
  document.documentElement.classList.toggle(COLLAPSED_CLASS, collapsed);
  try {
    localStorage.setItem(COLLAPSED_KEY, collapsed ? "1" : "0");
  } catch {
    // The rail still collapses for this page; only the memory is lost.
  }
}

/** applyStoredNavState stamps the stored preference onto <html>, and does nothing without one. */
export function applyStoredNavState() {
  document.documentElement.classList.toggle(COLLAPSED_CLASS, navCollapsed());
}
