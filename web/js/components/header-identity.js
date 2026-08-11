// @ts-check
import { html } from "lit";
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

  render() {
    if (!this._session) return html``;
    return html`
      <div class="app-header-identity">
        <a href="/profile.html">${this._session.display_name}</a>
        <button type="button" @click=${this._logout}>${this.t("common.signOut")}</button>
      </div>
    `;
  }
}
customElements.define("peart-header-identity", PeartHeaderIdentity);
