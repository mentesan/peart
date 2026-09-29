// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";

/**
 * PeartHeaderIdentity is every protected page's session guard and identity display in one: on
 * connect it calls GET /auth/session, and a caller with no valid session is redirected to
 * /login.html immediately, before this component renders anything meaningful -- the same
 * client-side gate every protected page in this tree relies on, since the static shell itself
 * carries no server-side check (CLAUDE.md invariant 16: the shell never carries data, so it cannot
 * carry an authorization decision either). A successful session shows the client's display name, a
 * link to account.html (task TOTP-PORTAL's own self-service two-factor screen) and a logout
 * control.
 *
 * It dispatches a bubbling, composed "peart-session-ready" CustomEvent with the resolved
 * PortalSession as detail once the guard passes, so a sibling component on the same page (the
 * engagement list, an engagement's own header) can wait for it instead of racing its own
 * GET /auth/session call.
 */
export class PeartHeaderIdentity extends BaseElement {
  static properties = {
    _session: { state: true },
  };

  constructor() {
    super();
    /** @type {import("/js/api.js").PortalSession | null} */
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
    // Always ends up on the login page, even if the DELETE itself failed (a dropped connection,
    // a session already expired server-side): logout is a client-side exit, not a request whose
    // failure should strand the user on a page that still claims to be signed in. The error is
    // deliberately swallowed here, not surfaced -- there is no form on this page to show it in,
    // and "you tried to leave and it didn't work" has no useful action for the user to take.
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
        <span>${this._session.display_name} · ${this._session.client_name}</span>
        <a href="/account.html">${this.t("account.securityHeading")}</a>
        <button type="button" @click=${this._logout}>${this.t("common.signOut")}</button>
      </div>
    `;
  }
}
customElements.define("peart-header-identity", PeartHeaderIdentity);
