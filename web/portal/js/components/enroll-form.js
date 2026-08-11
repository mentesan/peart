// @ts-check
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";

/**
 * PeartPortalEnrollForm is task 11.5's own redemption screen for a portal (client) account invite:
 * the portal's counterpart to the internal surface's own PeartEnrollForm, deliberately simpler --
 * TOTP is optional for portal accounts (docs/security.md), so there is no QR step, no code, and no
 * recovery codes here, only a password. On success, POST /auth/enroll/confirm's own Set-Cookie
 * header already establishes the session, so this redirects straight to "/", the same as login.
 */
export class PeartPortalEnrollForm extends BaseElement {
  static properties = {
    _step: { state: true },
    _email: { state: true },
    _pendingToken: { state: true },
    _password: { state: true },
    _busy: { state: true },
    _error: { state: true },
  };

  constructor() {
    super();
    /** @type {"loading"|"error"|"form"} */
    this._step = "loading";
    this._email = "";
    this._pendingToken = "";
    this._password = "";
    this._busy = false;
    this._error = "";
    this._token = new URLSearchParams(window.location.search).get("token") ?? "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    if (!this._token) {
      this._step = "error";
      return;
    }
    try {
      const result = await api.beginEnrollment({ token: this._token });
      this._email = result.email;
      this._pendingToken = result.pending_token;
      this._step = "form";
    } catch {
      this._step = "error";
    }
  }

  /** @param {SubmitEvent} event */
  async _submit(event) {
    event.preventDefault();
    this._error = "";
    this._busy = true;
    try {
      await api.confirmEnrollment({ token: this._token, pending_token: this._pendingToken, password: this._password });
      window.location.href = "/";
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._busy = false;
    }
  }

  render() {
    return html`
      <div class="peart-setup-card">
        ${this._error ? html`<p class="peart-setup-error">${this._error}</p>` : ""}
        ${this._step === "error" ? html`<p class="peart-setup-error">${this.t("portalEnroll.invalidLinkError")}</p>` : ""}
        ${this._step === "form" ? this._renderFormStep() : ""}
      </div>
    `;
  }

  _renderFormStep() {
    return html`
      <h2>${this.t("portalEnroll.heading")}</h2>
      <p>${this.t("portalEnroll.instructions")} <strong>${this._email}</strong></p>
      <form @submit=${this._submit}>
        <div class="peart-field">
          <label for="enroll-password">${this.t("common.password")}</label>
          <input
            id="enroll-password" name="password" type="password" required autocomplete="new-password"
            .value=${this._password}
            @input=${(/** @type {InputEvent} */ e) => { this._password = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          ${this.t("common.confirm")}
        </button>
      </form>
    `;
  }
}
customElements.define("peart-portal-enroll-form", PeartPortalEnrollForm);
