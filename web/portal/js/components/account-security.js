// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { renderQRToCanvas } from "/js/components/totp-qr.js";

/**
 * PeartAccountSecurity is task TOTP-PORTAL's own self-service screen: ADR 0009 makes TOTP optional
 * for a portal account, activated or deactivated by the client themselves, never required and never
 * set by an administrator. GET /auth/session's own totp_enabled is what this reads on load -- the
 * same field the login flow already uses to decide whether a sign-in needs a second step -- so this
 * screen and the login form can never disagree about the account's own current state.
 *
 * Activation is two steps, mirroring PeartEnrollForm's own TOTP setup exactly: a fresh secret is
 * generated and shown (QR plus the raw otpauth:// text for manual entry) but never written to the
 * account until a code from it is confirmed. Cancelling before that confirmation discards the
 * secret client-side; nothing was ever persisted to discard server-side.
 */
export class PeartAccountSecurity extends BaseElement {
  static properties = {
    _state: { state: true },
    _error: { state: true },
    _totpEnabled: { state: true },
    _activating: { state: true },
    _pendingToken: { state: true },
    _provisioningURI: { state: true },
    _code: { state: true },
    _busy: { state: true },
  };

  constructor() {
    super();
    /** @type {"loading"|"ready"|"error"} */
    this._state = "loading";
    this._error = "";
    this._totpEnabled = false;
    this._activating = false;
    this._pendingToken = "";
    this._provisioningURI = "";
    this._code = "";
    this._busy = false;
  }

  async connectedCallback() {
    await super.connectedCallback();
    this._load();
  }

  async _load() {
    this._state = "loading";
    try {
      const session = await api.getSession();
      this._totpEnabled = session.totp_enabled;
      this._state = "ready";
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._state = "error";
    }
  }

  /** Draws the QR code once the activation step's own canvas exists in the DOM, mirroring
   * PeartEnrollForm's own updated(): a <canvas> only becomes a real element, with a 2D context to
   * draw into, after Lit has committed this update. */
  updated() {
    if (!this._activating) return;
    const canvas = /** @type {HTMLCanvasElement|null} */ (this.querySelector("#account-totp-qr"));
    if (canvas) renderQRToCanvas(canvas, this._provisioningURI);
  }

  async _beginActivation() {
    this._error = "";
    this._busy = true;
    try {
      const result = await api.beginTOTPActivation();
      this._pendingToken = result.pending_token;
      this._provisioningURI = result.provisioning_uri;
      this._code = "";
      this._activating = true;
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._busy = false;
    }
  }

  /** Discards the not-yet-confirmed secret client-side; there is nothing to undo server-side, since
   * beginTOTPActivation never wrote anything to the account. */
  _cancelActivation() {
    this._activating = false;
    this._pendingToken = "";
    this._provisioningURI = "";
    this._code = "";
    this._error = "";
  }

  /** @param {SubmitEvent} event */
  async _confirmActivation(event) {
    event.preventDefault();
    this._error = "";
    this._busy = true;
    try {
      await api.confirmTOTPActivation({ pending_token: this._pendingToken, code: this._code });
      this._totpEnabled = true;
      this._activating = false;
      this._pendingToken = "";
      this._provisioningURI = "";
      this._code = "";
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._busy = false;
    }
  }

  async _deactivate() {
    if (!window.confirm(this.t("account.deactivateTotpConfirm"))) return;
    this._error = "";
    this._busy = true;
    try {
      await api.disableTOTP();
      this._totpEnabled = false;
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._busy = false;
    }
  }

  render() {
    if (this._state === "loading") {
      return html`<div class="peart-list-state">${this.t("account.loading")}</div>`;
    }
    if (this._state === "error") {
      return html`<div class="peart-list-state peart-list-state--error" role="alert">${this._error}</div>`;
    }
    return html`
      <div class="peart-login-card">
        <h2>${this.t("account.securityHeading")}</h2>
        ${this.formError(this._error)}
        ${this._activating ? this._renderActivationStep() : this._renderStatus()}
      </div>
    `;
  }

  _renderStatus() {
    return html`
      <p>${this.t(this._totpEnabled ? "account.totpEnabledHint" : "account.totpDisabledHint")}</p>
      ${this._totpEnabled
        ? html`
            <button class="peart-button peart-button--secondary" type="button" ?disabled=${this._busy} @click=${this._deactivate}>
              ${this.t("account.deactivateTotpButton")}
            </button>
          `
        : html`
            <button class="peart-button peart-button--primary" type="button" ?disabled=${this._busy} @click=${this._beginActivation}>
              ${this.t("account.activateTotpButton")}
            </button>
          `}
    `;
  }

  _renderActivationStep() {
    return html`
      <p>${this.t("setup.totpInstructions")}</p>
      <div class="peart-setup-qr">
        <canvas id="account-totp-qr"></canvas>
      </div>
      <p class="peart-setup-secret">${this._provisioningURI}</p>
      <form @submit=${this._confirmActivation}>
        <div class="peart-login-field">
          <label for="account-totp-code">${this.t("login.totpCodeLabel")}</label>
          <input
            id="account-totp-code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" required
            .value=${this._code}
            @input=${(/** @type {InputEvent} */ e) => { this._code = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          ${this.t("common.confirm")}
        </button>
        <button class="peart-button peart-button--secondary" type="button" ?disabled=${this._busy} @click=${this._cancelActivation}>
          ${this.t("common.cancel")}
        </button>
      </form>
    `;
  }
}
customElements.define("peart-account-security", PeartAccountSecurity);
