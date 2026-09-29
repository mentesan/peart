// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";

/**
 * PeartLoginForm is the internal surface's own copy of web/portal/js/components/login-form.js,
 * task 9.21: email and password first, then, since TOTP is mandatory for every active internal
 * account (store.InternalCredential's own doc comment), a second step asking for the code.
 * api.login's own totp_required flag decides which the account needs, never a client-side guess.
 * On success it redirects to "/", the panel (task 9.21's own PeartEngagementPanel).
 *
 * The totp step (task RECOVERY-LOGIN) can submit either a TOTP code or one of the account's own
 * recovery codes -- POST /auth/totp (internal/httpapi/auth.go) already accepts both, C-05, and
 * already answers a wrong code, a used or wrong recovery code, and an unknown challenge with the
 * exact same generic failure either way. _useRecovery only ever picks which of the two mutually
 * exclusive fields _submitTotp reads and sends; it changes nothing about how a failure is reported.
 * Portal has no counterpart: web/portal/js/components/login-form.js is password-only, no TOTP step
 * at all, so there is nothing here for it to inherit.
 */
export class PeartLoginForm extends BaseElement {
  static properties = {
    _step: { state: true },
    _email: { state: true },
    _password: { state: true },
    _challengeId: { state: true },
    _code: { state: true },
    _useRecovery: { state: true },
    _recoveryCode: { state: true },
    _busy: { state: true },
    _error: { state: true },
    _passwordVisible: { state: true },
  };

  constructor() {
    super();
    /** @type {"credentials"|"totp"} */
    this._step = "credentials";
    this._email = "";
    this._password = "";
    this._challengeId = "";
    this._code = "";
    this._useRecovery = false;
    this._recoveryCode = "";
    this._busy = false;
    this._error = "";
    this._passwordVisible = false;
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
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._busy = false;
    }
  }

  /**
   * The same generic error either way (api.apiErrorMessage's own fallback for a 401 here): the
   * backend already collapses a wrong TOTP code, a used or wrong recovery code, and an invalid
   * challenge into one indistinguishable failure (docs/security.md's own no-oracle requirement),
   * so this method has no more specific reason to report even if it wanted to.
   * @param {SubmitEvent} event
   */
  async _submitTotp(event) {
    event.preventDefault();
    this._error = "";
    this._busy = true;
    try {
      const input = this._useRecovery
        ? { challenge_id: this._challengeId, recovery_code: this._recoveryCode }
        : { challenge_id: this._challengeId, code: this._code };
      await api.completeTotp(input);
      window.location.href = "/";
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._busy = false;
    }
  }

  // Task RECOVERY-LOGIN: the counterpart field's own value is left as typed, not cleared, on the
  // chance the caller toggles back -- there is no reason to discard it, and _submitTotp only ever
  // reads whichever field _useRecovery currently points at.
  _toggleRecovery() {
    this._useRecovery = !this._useRecovery;
  }

  render() {
    return html`
      <div class="peart-setup-card peart-login-card">
        ${this.formError(this._error)}
        ${this._step === "credentials" ? this._renderCredentialsStep() : this._renderTotpStep()}
      </div>
    `;
  }

  /**
   * Moves keyboard focus to the field the caller needs to type into next -- email on first
   * render, the TOTP or recovery-code field the moment the totp step appears or the caller toggles
   * between the two -- so signing in never requires reaching for the mouse. Each of those fields is
   * a genuinely new element every time it (re)appears (a fresh render(), not a toggled `hidden`), so
   * a static `autofocus` attribute alone is not enough; updated() is the one lifecycle hook Lit
   * guarantees runs after that element actually exists in the DOM.
   */
  firstUpdated() {
    this._focusField("login-email");
  }

  /** @param {Map<string, unknown>} changedProperties */
  updated(changedProperties) {
    const enteredOrSwitchedTotpStep = changedProperties.has("_step") || changedProperties.has("_useRecovery");
    if (this._step === "totp" && enteredOrSwitchedTotpStep) {
      this._focusField(this._useRecovery ? "login-recovery-code" : "login-code");
    }
  }

  /** @param {string} id */
  _focusField(id) {
    /** @type {HTMLInputElement | null} */ (this.querySelector(`#${id}`))?.focus();
  }

  /**
   * Task REDESIGN-LOGIN: the reveal is entirely client-side -- it retypes nothing, sends nothing and
   * remembers nothing, it only asks the browser to render the field the caller is already looking
   * at. It exists because a long password typed blind into a screen that answers wrong credentials
   * with one deliberately uninformative message is a bad place to have a typo.
   */
  _togglePasswordVisible() {
    this._passwordVisible = !this._passwordVisible;
  }

  _renderCredentialsStep() {
    return html`
      <h2>${this.t("login.heading")}</h2>
      <p class="peart-login-lead">${this.t("login.lead")}</p>
      <form @submit=${this._submitCredentials}>
        <div class="peart-field">
          <label for="login-email">${this.t("common.email")}</label>
          <div class="peart-login-inbox">
            <span class="peart-login-inbox-icon" aria-hidden="true">✉</span>
            <input
              id="login-email" name="email" type="email" required autocomplete="username"
              .value=${this._email}
              @input=${(/** @type {InputEvent} */ e) => { this._email = /** @type {HTMLInputElement} */ (e.target).value; }}
            >
          </div>
        </div>
        <div class="peart-field">
          <label for="login-password">${this.t("common.password")}</label>
          <div class="peart-login-inbox">
            <span class="peart-login-inbox-icon" aria-hidden="true">🔒</span>
            <input
              id="login-password" name="password" required autocomplete="current-password"
              type=${this._passwordVisible ? "text" : "password"}
              .value=${this._password}
              @input=${(/** @type {InputEvent} */ e) => { this._password = /** @type {HTMLInputElement} */ (e.target).value; }}
            >
            <button class="peart-login-show" type="button" @click=${this._togglePasswordVisible}>
              ${this.t(this._passwordVisible ? "login.hidePassword" : "login.showPassword")}
            </button>
          </div>
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          ${this.t("common.signIn")}
        </button>
      </form>
      <p class="peart-login-mfa">
        <span class="peart-login-mfa-pill">
          <span class="peart-login-mfa-dot" aria-hidden="true"></span> ${this.t("login.mfaProtected")}
        </span>
        <span>${this.t("login.mfaNext")}</span>
      </p>
    `;
  }

  _renderTotpStep() {
    return html`
      <h2>${this.t("login.totpHeading")}</h2>
      <p class="peart-login-lead">${this.t("login.totpLead")}</p>
      <form @submit=${this._submitTotp}>
        ${this._useRecovery ? this._renderRecoveryCodeField() : this._renderTotpCodeField()}
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          ${this.t("common.confirm")}
        </button>
      </form>
    `;
  }

  _renderTotpCodeField() {
    return html`
      <div class="peart-field">
        <label for="login-code">${this.t("login.totpCodeLabel")}</label>
        <div class="peart-login-inbox">
          <span class="peart-login-inbox-icon" aria-hidden="true">🔑</span>
          <input
            id="login-code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" required
            .value=${this._code}
            @input=${(/** @type {InputEvent} */ e) => { this._code = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button type="button" class="peart-button--link" @click=${this._toggleRecovery}>
          ${this.t("login.useRecoveryCodeLink")}
        </button>
      </div>
    `;
  }

  // type="text" with neither inputmode="numeric" nor autocomplete="one-time-code": a recovery code
  // (auth.GenerateRecoveryCode) is not numeric, and it is not the kind of one-time code a browser's
  // own one-time-code autofill heuristic (SMS/email OTP) is meant for -- either attribute here would
  // actively fight typing or pasting one correctly.
  _renderRecoveryCodeField() {
    return html`
      <div class="peart-field">
        <label for="login-recovery-code">
          ${this.t("login.recoveryCodeLabel")}
          <span class="peart-field-hint-icon" title=${this.t("login.recoveryCodeHint")}>?</span>
        </label>
        <div class="peart-login-inbox">
          <span class="peart-login-inbox-icon" aria-hidden="true">🔑</span>
          <input
            id="login-recovery-code" name="recovery_code" type="text" required
            .value=${this._recoveryCode}
            @input=${(/** @type {InputEvent} */ e) => {
              this._recoveryCode = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <button type="button" class="peart-button--link" @click=${this._toggleRecovery}>
          ${this.t("login.useAuthenticatorCodeLink")}
        </button>
      </div>
    `;
  }
}
customElements.define("peart-login-form", PeartLoginForm);
