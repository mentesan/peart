// SPDX-License-Identifier: AGPL-3.0-only

import { html, nothing } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { isAdminPage } from "../admin-pages.js";

/**
 * PeartAdminGate mounts the page's own component only for an administrator, and shows a refusal in
 * the interface's own language to anybody else (task THE-ADMIN-PAGE-REFUSES-BEFORE-IT-OFFERS).
 *
 * **It is not the authorization control, and reading it as one would be the mistake this comment
 * exists to prevent.** Every route these pages call is AdminOnly() on the server; the server refuses
 * regardless of what any browser does, and if this element were deleted tomorrow nothing would
 * change about who can read or write anything. What it changes is that the interface stops offering
 * what it is going to refuse: a pentester who typed /users.html used to get the whole invite form,
 * including the control that grants the administrator role, and then a 403 on submit. That is
 * defence in depth and a defect in the interface, not a hole in the API, and a real pentest of this
 * product reported it as a finding because nothing on screen said which of the two it was.
 *
 * Not mounted, rather than hidden: the page component is created here instead of sitting in the
 * static HTML, so for a non-administrator it never exists and never sends the administrative
 * requests its own connectedCallback would. Hiding it with CSS or an `if` in its template would
 * still have fetched.
 *
 * Which pages are gated comes from web/js/admin-pages.js, the same array the navigation reads, so a
 * page this element sits on but nobody declared is mounted for everybody -- the element refuses to
 * invent policy it was not told.
 */
export class PeartAdminGate extends BaseElement {
  static properties = {
    /** The tag name of the component this page exists to show, created only for an administrator. */
    component: { type: String },
    _state: { state: true },
  };

  constructor() {
    super();
    this.component = "";
    /** @type {"checking"|"allowed"|"refused"} */
    this._state = "checking";
  }

  async connectedCallback() {
    await super.connectedCallback();
    if (!isAdminPage(window.location.pathname)) {
      // Not a declared administrative page: nothing to gate, and inventing a rule here would put a
      // second policy beside the declared one.
      this._mount();
      return;
    }
    try {
      const session = await api.getSession();
      if (session.role === "admin") {
        this._mount();
        return;
      }
    } catch {
      // No readable session at all. peart-header-identity is what redirects to the login page; this
      // only has to not mount, which refusing does.
    }
    this._state = "refused";
  }

  /**
   * Creates the page component and appends it. Appended rather than rendered through the template
   * because the tag name is only known at runtime and this project has no static-html from Lit
   * vendored; Lit leaves alone what sits after the markers its own first render wrote, which is
   * where this lands, and the refusal branch renders nothing by then.
   */
  _mount() {
    this._state = "allowed";
    if (!this.component || this.querySelector(this.component)) return;
    this.appendChild(document.createElement(this.component));
  }

  render() {
    if (this._state !== "refused") return nothing;
    return html`
      <div class="peart-card peart-admin-refusal" role="alert">
        <h2>${this.t("adminGate.heading")}</h2>
        <p>${this.t("adminGate.body")}</p>
        <a class="peart-button peart-button--primary" href="/">${this.t("adminGate.back")}</a>
      </div>
    `;
  }
}
customElements.define("peart-admin-gate", PeartAdminGate);
