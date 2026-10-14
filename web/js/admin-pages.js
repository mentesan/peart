// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The pages whose entire content is administration, declared once and read twice: the navigation
 * builds its own Administration section from this, and <peart-admin-gate> decides from the same
 * array whether the page it sits on has to be gated (task THE-ADMIN-PAGE-REFUSES-BEFORE-IT-OFFERS).
 *
 * One declaration rather than two lists that happen to agree, and the recurrence this buys is worth
 * naming: a new administrative page forgotten here is also missing from the menu, which somebody
 * notices on the first visit, instead of being served to a pentester in silence.
 *
 * This is not an authorization boundary and nothing here is enforcement. Every route these pages
 * call is AdminOnly() on the server, which refuses whatever reaches it; what this changes is that
 * the interface stops offering what it is going to refuse. See <peart-admin-gate>'s own comment.
 *
 * icon is a key of nav-menu.js's own ICONS, not the glyph: which picture a menu entry wears is the
 * menu's business, and importing the map here would point this module back at the one that imports
 * it.
 *
 * @typedef {{href: string, labelKey: string, icon: string}} AdminPage
 * @type {readonly AdminPage[]}
 */
export const ADMIN_PAGES = Object.freeze([
  Object.freeze({ href: "/users.html", labelKey: "nav.users", icon: "users" }),
  Object.freeze({ href: "/settings.html", labelKey: "nav.settings", icon: "settings" }),
]);

/**
 * isAdminPage reports whether path is one of the declared administrative pages. Compared against
 * href exactly, because these are the real paths the server serves and a page reached by any other
 * spelling is not one of them.
 * @param {string} path
 * @returns {boolean}
 */
export function isAdminPage(path) {
  return ADMIN_PAGES.some((page) => page.href === path);
}
