// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";

/**
 * PeartLoginForm is the internal surface's own copy of web/portal/js/components/login-form.js,
 * task 9.21: email and password first, then, since TOTP is mandatory for every active internal
 * account (store.InternalCredential's own doc comment), a second step asking for the code.
 * api.login's own totp_required flag decides which the account needs, never a client-side guess.
 * On success it redirects to "/", the panel (task 9.21's own PeartEngagementPanel).
 */
export class PeartLoginForm extends BaseElement {
  static properties = {
    _step: { state: true },
    _email: { state: true },
    _password: { state: true },
    _challengeId: { state: true },
    _code: { state: true },
    _busy: { state: true },
    _error: { state: true },
  };

  constructor() {
    super();
    /** @type {"credentials"|"totp"} */
    this._step = "credentials";
    this._email = "";
    this._password = "";
    this._challengeId = "";
    this._code = "";
    this._busy = false;
    this._error = "";
  }

  /** @param {SubmitEvent} event */
  async _submitCredentials(event) {
    event.preventDefault();
    this._error = "";
    this._busy = true;
    try {
      const result = await api.login({ email: this._email, password: this._password });
      if (result.totp_required) {
        this._challengeId = result.challenge_id ?? "";
        this._step = "totp";
      } else {
        window.location.href = "/";
      }
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._busy = false;
    }
  }

  /** @param {SubmitEvent} event */
  async _submitTotp(event) {
    event.preventDefault();
    this._error = "";
    this._busy = true;
    try {
      await api.completeTotp({ challenge_id: this._challengeId, code: this._code });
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
        ${this._step === "credentials" ? this._renderCredentialsStep() : this._renderTotpStep()}
      </div>
    `;
  }

  /**
   * Moves keyboard focus to the field the caller needs to type into next -- email on first
   * render, the TOTP code field the moment the totp step appears -- so signing in never requires
   * reaching for the mouse. The totp step's own input is a genuinely new element each time _step
   * flips to "totp" (a fresh render(), not a toggled `hidden`), so a static `autofocus` attribute
   * alone is not enough; updated() is the one lifecycle hook Lit guarantees runs after that
   * element actually exists in the DOM.
   */
  firstUpdated() {
    this._focusField("login-email");
  }

  /** @param {Map<string, unknown>} changedProperties */
  updated(changedProperties) {
    if (changedProperties.has("_step") && this._step === "totp") {
      this._focusField("login-code");
    }
  }

  /** @param {string} id */
  _focusField(id) {
    /** @type {HTMLInputElement | null} */ (this.querySelector(`#${id}`))?.focus();
  }

  _renderCredentialsStep() {
    return html`
      <h2>${this.t("login.heading")}</h2>
      <form @submit=${this._submitCredentials}>
        <div class="peart-field">
          <label for="login-email">${this.t("common.email")}</label>
          <input
            id="login-email" name="email" type="email" required autocomplete="username"
            .value=${this._email}
            @input=${(/** @type {InputEvent} */ e) => { this._email = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="login-password">${this.t("common.password")}</label>
          <input
            id="login-password" name="password" type="password" required autocomplete="current-password"
            .value=${this._password}
            @input=${(/** @type {InputEvent} */ e) => { this._password = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          ${this.t("common.signIn")}
        </button>
      </form>
    `;
  }

  _renderTotpStep() {
    return html`
      <h2>${this.t("login.totpHeading")}</h2>
      <form @submit=${this._submitTotp}>
        <div class="peart-field">
          <label for="login-code">${this.t("login.totpCodeLabel")}</label>
          <input
            id="login-code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" required
            .value=${this._code}
            @input=${(/** @type {InputEvent} */ e) => { this._code = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          ${this.t("common.confirm")}
        </button>
      </form>
    `;
  }
}
customElements.define("peart-login-form", PeartLoginForm);
