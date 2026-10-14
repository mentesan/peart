// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, svg } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import {
  COLLAPSED_CLASS, OPEN_CLASS, navCollapsed, setNavCollapsed, lastEngagementId, rememberEngagementFromURL,
} from "../nav-state.js";
import { ADMIN_PAGES } from "../admin-pages.js";

/**
 * PeartNav is the product's navigation: a sidebar down the left of every authenticated page
 * (task REDESIGN-NAV, mockups/peart-app-shell.html).
 *
 * It replaces the retractable top panel task 15.5 introduced. That panel existed because five links
 * plus the identity block crowded a charcoal header bar on a laptop screen; a sidebar solves the same
 * problem by not competing for that row at all, and it is where a reader of any app this shape looks
 * first. What the panel had that is kept: the admin gate, the focus handling, and Escape -- the last
 * two now serve the narrow-screen drawer rather than a desktop panel.
 *
 * The item list is fixed and small on purpose. docs/ux-flows.md section 2's own per-engagement pages
 * (findings.html?engagement=, coverage.html?engagement=) need an id this element has no way to
 * supply (ADR 0014, no client-side router), so they stay reachable from the engagement's own
 * screens, never from here. components.html is deliberately absent too: it is a design reference,
 * not a feature anyone visits day to day, and listing it once confused its demo widgets for the real
 * Clients screen.
 *
 * Cockpit (task NAV-2) and Findings (task FINDINGS-NAV-ITEM) are the two exceptions: both are always
 * of one engagement too, but each is a common enough destination that going without it in the menu
 * at all was the wrong trade -- findings.html was reachable only by already being on an engagement's
 * own page and hunting for its link there, the exact asymmetry Cockpit itself used to have before
 * NAV-2. The honest answer this element gives either one is the last engagement any page's own URL
 * named, remembered by browser (nav-state.js's own rememberEngagementFromURL, called below on every
 * mount) -- never invented, and never validated here either: an id for an engagement since deleted is
 * still handed straight through, which each destination page already shows its own error state for,
 * the same way a stale bookmark would. With nothing remembered yet, both items fall back to "/", the
 * engagement panel that is the only place to choose one in the first place.
 *
 * "Usuários" and "Configurações" are admin-only, decided by this element's own GET /auth/session --
 * the same call PeartHeaderIdentity makes for its own reasons. A failed fetch here redirects nowhere:
 * it simply leaves those two out, the same degrade a 403 from clicking them would produce, and
 * components.html mounts this with no session guard at all.
 *
 * Two states, two controls, deliberately not unified. Collapsing is a desktop preference -- the rail
 * of icons -- remembered per browser and applied as a class on the document element so the page never
 * flashes expanded before this element upgrades. The drawer is a narrow-screen gesture, opened by
 * peart-nav-burger in the top bar and never remembered. They share nothing but the root element they
 * write their class onto, which is also why neither has to know the other exists.
 *
 * The collapse control is the ">_" mark itself (task NAV-2), not a separate chevron beside it: a
 * second glyph in front of the mark read as a stray ">" glued onto its own front, and the mark was
 * already the one fixed thing on screen in both states, expanded or down to the icon rail, so it is
 * what a caller reaches for either way.
 *
 * Task FRAMEWORKS-RENAME fixes the item that used to point at web/methodologies.html, labelled
 * "Metodologias": that screen (PeartFrameworkList) has always managed frameworks (WSTG/ASVS
 * taxonomy), never store.Methodology's own execution plan, so it now reads "Frameworks" and points
 * at web/frameworks.html, its own ICONS key renamed methodologies -> frameworks alongside it. The
 * i18n key nav.methodologies is deliberately left unclaimed for what it was always meant to name.
 *
 * Task METHODOLOGIES-SCREEN claims it: a new item, right after Frameworks (its conceptual
 * neighbour -- both are catalogues, one of checklist taxonomy, one of ordered execution plans),
 * pointing at the URL FRAMEWORKS-RENAME freed the same way, web/methodologies.html, now
 * PeartMethodologyList. Its own ICONS.methodologies is a fresh icon (three linked dots, an ordered
 * route), never the frameworks bars this key used to draw before the rename moved it away.
 */

/** @param {string} d @returns {unknown} one stroked path, the shape every icon here is made of. */
function icon(...paths) {
  return svg`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"
    stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths}</svg>`;
}

// Inline SVG, not an icon font and not a sprite fetched at runtime: this product ships no build step
// and its CSP allows no external anything, so the drawing lives in the template. Each is a plain
// stroked outline that takes its colour from the item it sits in.
const ICONS = {
  panel: icon(svg`<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/>
    <rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>`),
  clients: icon(svg`<path d="M3 21h18M5 21V7l7-4 7 4v14M9 9h.01M15 9h.01M9 13h.01M15 13h.01M9 17h.01M15 17h.01"/>`),
  cockpit: icon(svg`<path d="M9 11l3 3L22 4M21 12v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11"/>`),
  findings: icon(svg`<path d="M12 3 22 20 2 20Z"/><path d="M12 9v4"/><path d="M12 17h.01"/>`),
  frameworks: icon(svg`<path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01"/>`),
  methodologies: icon(svg`<circle cx="5" cy="6" r="2"/><circle cx="12" cy="12" r="2"/><circle cx="19" cy="18" r="2"/>
    <path d="M6.7 7.4 10.3 10.6M13.7 13.4 17.3 16.6"/>`),
  library: icon(svg`<path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z"/>`),
  users: icon(svg`<path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8z
    M23 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/>`),
  settings: icon(svg`<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83
    l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33
    l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9
    a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0
    v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9
    a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`),
};

export class PeartNav extends BaseElement {
  static properties = {
    _isAdmin: { state: true },
    _collapsed: { state: true },
  };

  constructor() {
    super();
    this._isAdmin = false;
    this._collapsed = navCollapsed();
    this._onKeydown = (/** @type {KeyboardEvent} */ e) => {
      if (e.key === "Escape" && document.documentElement.classList.contains(OPEN_CLASS)) this._closeDrawer();
    };
  }

  async connectedCallback() {
    await super.connectedCallback();
    document.addEventListener("keydown", this._onKeydown);
    this._applyCollapsed();
    rememberEngagementFromURL();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
    } catch {
      // No session, or a page with no session guard of its own: leave the admin-only items out.
    }
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener("keydown", this._onKeydown);
  }

  _applyCollapsed() {
    document.documentElement.classList.toggle(COLLAPSED_CLASS, this._collapsed);
  }

  _toggleCollapsed() {
    this._collapsed = !this._collapsed;
    setNavCollapsed(this._collapsed);
  }

  /** Closes the narrow-screen drawer and hands focus back to what opened it, the same courtesy the
   * retractable panel this replaced already paid: a keyboard caller is never left with focus inside
   * something that just slid off screen. */
  _closeDrawer() {
    document.documentElement.classList.remove(OPEN_CLASS);
    /** @type {HTMLElement | null} */ (document.querySelector(".app-burger"))?.focus();
  }

  render() {
    const path = window.location.pathname;
    const engagementId = lastEngagementId();
    const items = [
      { href: "/", label: this.t("nav.panel"), icon: ICONS.panel },
      { href: "/clients.html", label: this.t("nav.clients"), icon: ICONS.clients },
      {
        href: engagementId ? `/cockpit.html?engagement=${engagementId}` : "/",
        // Matched against the path alone, not the href above: the query string names which
        // engagement, not whether Cockpit itself is the page on screen.
        matchPath: "/cockpit.html",
        label: this.t("nav.cockpit"), icon: ICONS.cockpit,
      },
      {
        href: engagementId ? `/findings.html?engagement=${engagementId}` : "/",
        matchPath: "/findings.html",
        label: this.t("nav.findings"), icon: ICONS.findings,
      },
      { href: "/frameworks.html", label: this.t("nav.frameworks"), icon: ICONS.frameworks },
      { href: "/methodologies.html", label: this.t("nav.methodologies"), icon: ICONS.methodologies },
      { href: "/library.html", label: this.t("nav.library"), icon: ICONS.library },
    ];
    // From web/js/admin-pages.js, the one declaration of which pages are administrative, shared
    // with <peart-admin-gate> (task THE-ADMIN-PAGE-REFUSES-BEFORE-IT-OFFERS). A page declared there
    // and missing here would be a page the gate refuses and the menu never offers, which is the
    // second list this import exists to not have.
    const adminItems = this._isAdmin
      ? ADMIN_PAGES.map((page) => ({
          href: page.href,
          label: this.t(page.labelKey),
          icon: ICONS[page.icon],
        }))
      : [];
    return html`
      <div class="app-sidebar-brand">
        <button
          type="button" class="app-sidebar-mark"
          aria-pressed=${this._collapsed ? "true" : "false"}
          aria-label=${this._collapsed ? this.t("nav.expand") : this.t("nav.collapse")}
          title=${this._collapsed ? this.t("nav.expand") : this.t("nav.collapse")}
          @click=${this._toggleCollapsed}
        >&gt;<span class="app-sidebar-cursor">_</span></button>
        <span class="app-sidebar-wordmark">PEART</span>
      </div>

      <nav class="app-nav" aria-label=${this.t("nav.toggleLabel")}>
        ${items.map((item) => this._renderItem(item, path))}
        ${adminItems.length === 0
          ? ""
          : html`
              <span class="app-nav-section">${this.t("nav.administration")}</span>
              ${adminItems.map((item) => this._renderItem(item, path))}
            `}
      </nav>
    `;
  }

  /** @param {{href: string, label: string, icon: unknown, matchPath?: string}} item @param {string} path */
  _renderItem(item, path) {
    const current = path === (item.matchPath ?? item.href);
    return html`
      <a
        href=${item.href} class="app-nav-item ${current ? "is-on" : ""}" title=${item.label}
        aria-current=${current ? "page" : "false"} @click=${this._closeDrawer}
      >
        ${item.icon}<span class="app-nav-item-label">${item.label}</span>
      </a>
    `;
  }
}
customElements.define("peart-nav", PeartNav);
