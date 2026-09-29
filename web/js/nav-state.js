// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The navigation rail's own browser-remembered state (task REDESIGN-NAV, extended by task NAV-2):
 * the collapsed preference, read and applied before any component renders, and the last engagement
 * a page's own URL named, which the Cockpit nav item reads back to know which one to open.
 *
 * Its own module for the same reason web/js/theme.js is one: base.js applies the collapsed class at
 * import time, and peart-nav reads and writes both keys, so a shared module is what keeps the two
 * from each holding a copy. Every access is guarded -- localStorage throws outright, not returns
 * null, in a browser configured to block site data, and a menu is not worth a broken page.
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

const LAST_ENGAGEMENT_KEY = "peart.nav.lastEngagement";

/** @returns {string | null} the id of the last engagement a page's own URL named, or null if none
 * has been remembered yet. Read by peart-nav to compute the Cockpit item's own href (task NAV-2). */
export function lastEngagementId() {
  try {
    return localStorage.getItem(LAST_ENGAGEMENT_KEY);
  } catch {
    return null;
  }
}

/** rememberEngagementFromURL reads the current page's own URL and, when it already names an
 * engagement, records that id as the one Cockpit's own nav item opens next (task NAV-2). It never
 * invents an id: a page with no engagement in its URL leaves whatever was remembered before alone.
 *
 * Every per-engagement page but one spells the id `?engagement=<id>` (cockpit.html, findings.html,
 * coverage.html) -- engagement.html is the one exception, spelling it `?id=` instead, its own
 * pre-existing convention (task 9.21) this function was not the one to change. The pathname check is
 * what keeps that single exception from reading `?id=` on some other page where it would mean
 * something else entirely (finding.html's `?id=` names a finding, not an engagement). */
export function rememberEngagementFromURL() {
  const params = new URLSearchParams(window.location.search);
  const id = params.get("engagement")
    ?? (window.location.pathname === "/engagement.html" ? params.get("id") : null);
  if (!id) return;
  try {
    localStorage.setItem(LAST_ENGAGEMENT_KEY, id);
  } catch {
    // The rest of the page still works; only the memory of which engagement to reopen is lost.
  }
}
