// @ts-check
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { renderQRToCanvas } from "/js/components/totp-qr.js";

/**
 * PeartEnrollForm is task 9.22's single redemption screen for every shape
 * account_enrollment_token holds: a new invite (task 4.6), a lost-TOTP reset
 * (auth.ResetSecondFactor, task 9.17) or a password reset (auth.ResetPassword, task 9.17).
 * requires_totp in POST /auth/enroll's own response is the only thing that tells the three apart,
 * never a client-side guess -- the invite and lost-TOTP shapes both need a fresh QR code and TOTP
 * confirmation here, the password-reset shape needs neither. Unlike PeartAdminSetup, the account
 * this redeems already carries its own display_name and email; this form only ever asks for what
 * POST /auth/enroll/confirm actually needs.
 */
export class PeartEnrollForm extends BaseElement {
  static properties = {
    _step: { state: true },
    _requiresTOTP: { state: true },
    _pendingToken: { state: true },
    _provisioningURI: { state: true },
    _password: { state: true },
    _code: { state: true },
    _recoveryCodes: { state: true },
    _recoveryConfirmed: { state: true },
    _busy: { state: true },
    _error: { state: true },
  };

  constructor() {
    super();
    /** @type {"loading"|"error"|"form"|"recovery"} */
    this._step = "loading";
    this._requiresTOTP = false;
    this._pendingToken = "";
    this._provisioningURI = "";
    this._password = "";
    this._code = "";
    /** @type {string[]} */
    this._recoveryCodes = [];
    this._recoveryConfirmed = false;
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
      this._requiresTOTP = result.requires_totp;
      this._pendingToken = result.pending_token;
      this._provisioningURI = result.provisioning_uri ?? "";
      this._step = "form";
    } catch {
      this._step = "error";
    }
  }

  /** Draws the QR code once the form step's own canvas exists in the DOM, mirroring
   * PeartAdminSetup's own updated(): a <canvas> only becomes a real element, with a 2D context to
   * draw into, after Lit has committed this update. */
  updated() {
    if (this._step !== "form" || !this._requiresTOTP) return;
    const canvas = /** @type {HTMLCanvasElement|null} */ (this.querySelector("#enroll-qr-canvas"));
    if (canvas) renderQRToCanvas(canvas, this._provisioningURI);
  }

  /** @param {SubmitEvent} event */
  async _submit(event) {
    event.preventDefault();
    this._error = "";
    this._busy = true;
    try {
      const result = await api.confirmEnrollment({
        token: this._token, pending_token: this._pendingToken,
        code: this._requiresTOTP ? this._code : undefined, password: this._password,
      });
      if (result.recovery_codes && result.recovery_codes.length > 0) {
        this._recoveryCodes = result.recovery_codes;
        this._step = "recovery";
      } else {
        window.location.href = "/";
      }
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._busy = false;
    }
  }

  /** The session is already established by the time this step is showing (confirmEnrollment's own
   * Set-Cookie header); this just navigates on, the same as PeartAdminSetup's recovery step. */
  _continueToPanel() {
    window.location.href = "/";
  }

  render() {
    return html`
      <div class="peart-setup-card">
        ${this._error ? html`<p class="peart-setup-error">${this._error}</p>` : ""}
        ${this._step === "error" ? html`<p class="peart-setup-error">${this.t("enroll.invalidLinkError")}</p>` : ""}
        ${this._step === "form" ? this._renderFormStep() : ""}
        ${this._step === "recovery" ? this._renderRecoveryStep() : ""}
      </div>
    `;
  }

  _renderFormStep() {
    return html`
      <h2>${this.t(this._requiresTOTP ? "enroll.heading" : "enroll.passwordResetHeading")}</h2>
      ${this._requiresTOTP ? this._renderTOTPSetup() : ""}
      <form @submit=${this._submit}>
        <div class="peart-field">
          <label for="enroll-password">${this.t("common.password")}</label>
          <input
            id="enroll-password" name="password" type="password" required autocomplete="new-password"
            .value=${this._password}
            @input=${(/** @type {InputEvent} */ e) => { this._password = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        ${this._requiresTOTP ? html`
          <div class="peart-field">
            <label for="enroll-code">${this.t("login.totpCodeLabel")}</label>
            <input
              id="enroll-code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" required
              .value=${this._code}
              @input=${(/** @type {InputEvent} */ e) => { this._code = /** @type {HTMLInputElement} */ (e.target).value; }}
            >
          </div>
        ` : ""}
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          ${this.t("common.confirm")}
        </button>
      </form>
    `;
  }

  _renderTOTPSetup() {
    return html`
      <p>${this.t("setup.totpInstructions")}</p>
      <div class="peart-setup-qr">
        <canvas id="enroll-qr-canvas"></canvas>
      </div>
      <p class="peart-setup-secret">${this._provisioningURI}</p>
    `;
  }

  _renderRecoveryStep() {
    return html`
      <h2>${this.t("setup.recoveryHeading")}</h2>
      <p>${this.t("setup.recoveryInstructions")}</p>
      <ul class="peart-setup-recovery-codes">
        ${this._recoveryCodes.map((code) => html`<li>${code}</li>`)}
      </ul>
      <div class="peart-field">
        <label>
          <input
            type="checkbox"
            .checked=${this._recoveryConfirmed}
            @change=${(/** @type {Event} */ e) => {
              this._recoveryConfirmed = /** @type {HTMLInputElement} */ (e.target).checked;
            }}
          >
          ${this.t("setup.recoverySavedConfirm")}
        </label>
      </div>
      <button
        class="peart-button peart-button--primary"
        type="button"
        ?disabled=${!this._recoveryConfirmed}
        @click=${this._continueToPanel}
      >
        ${this.t("common.confirm")}
      </button>
    `;
  }
}
customElements.define("peart-enroll-form", PeartEnrollForm);
