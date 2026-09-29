// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, svg } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";

/**
 * PeartHeaderIdentity is task 9.21's session guard and identity display for the internal surface,
 * mirroring web/portal/js/components/header-identity.js's own shape exactly (its own doc comment
 * explains why: the static shell carries no data of its own, CLAUDE.md invariant 16, so it cannot
 * carry an authorization decision either -- every protected page needs its own client-side gate).
 * On connect it calls GET /auth/session; a caller with no valid session is redirected to
 * /login.html immediately, before this element renders anything meaningful.
 *
 * Unlike the portal's own copy, there is no client_name to show alongside display_name: an
 * internal account belongs to the installation, not to one client.
 *
 * Task 11.2 makes display_name itself the entry point to web/profile.html (self-service password
 * change): the header already knows a session exists by the time it renders anything at all, so
 * this is the one place in the interface that already has "the caller's own identity" in hand
 * without a second fetch, the natural place to lead from.
 *
 * Task REDESIGN-NAV moves it to the foot of the sidebar and gives it the account block the mockup
 * draws -- initials, name, role, sign out. What it does did not change: it is still the session
 * guard, still redirects when there is none, and the name still leads to profile.html. Collapsed,
 * only the avatar shows; the name stays as the link's own title so the tooltip still says who.
 *
 * index.html (task 9.21) is the one page that must not mount this unconditionally: it only does so
 * once GET /auth/bootstrap has already reported an administrator exists, since this element's own
 * redirect would otherwise fire during the first-boot setup flow (task 9.20), which has no session
 * to check yet by design.
 */
export class PeartHeaderIdentity extends BaseElement {
  static properties = {
    _session: { state: true },
  };

  constructor() {
    super();
    /** @type {import("../api.js").Session | null} */
    this._session = null;
  }

  connectedCallback() {
    super.connectedCallback();
    this._loadSession();
  }

  async _loadSession() {
    try {
      const session = await api.getSession();
      this._session = session;
      this.dispatchEvent(new CustomEvent("peart-session-ready", { detail: session, bubbles: true, composed: true }));
    } catch {
      window.location.href = "/login.html";
    }
  }

  async _logout() {
    // Always ends up on the login page, even if the DELETE itself failed (a dropped connection, a
    // session already expired server-side): logout is a client-side exit, not a request whose
    // failure should strand the user on a page that still claims to be signed in.
    try {
      await api.logout();
    } catch {
      // See comment above.
    } finally {
      window.location.href = "/login.html";
    }
  }

  /** The initials shown when there is no room for a name: the first letter of the first two words,
   * which is what a display name gives whether it is "Fabio Almeida" or a single handle.
   * @param {string} name */
  _initials(name) {
    return name
      .split(/\s+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((word) => word[0].toUpperCase())
      .join("");
  }

  render() {
    if (!this._session) return html``;
    const name = this._session.display_name;
    const role = this._session.role === "admin" ? this.t("userList.roleAdmin") : this.t("userList.rolePentester");
    return html`
      <div class="app-header-identity">
        <a class="app-account" href="/profile.html" title=${name}>
          <span class="app-account-avatar" aria-hidden="true">${this._initials(name)}</span>
          <span class="app-account-who">
            <span class="app-account-name">${name}</span>
            <span class="app-account-role">${role}</span>
          </span>
        </a>
        <button
          type="button" class="app-account-signout"
          title=${this.t("common.signOut")} aria-label=${this.t("common.signOut")}
          @click=${this._logout}
        >
          ${svg`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"
            stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"
          ><path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9"/></svg>`}
          <span class="app-account-signout-label">${this.t("common.signOut")}</span>
        </button>
      </div>
    `;
  }
}
customElements.define("peart-header-identity", PeartHeaderIdentity);
