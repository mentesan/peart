// @ts-check
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { qrcode } from "/vendor/qrcode-generator/qrcode.mjs";

/** cellPixels is the on-screen size of one QR module, chosen so a typical TOTP otpauth:// URI (well
 * under version 10's capacity) renders large enough to scan comfortably on a phone camera without
 * the canvas itself becoming unwieldy on the page. */
const cellPixels = 6;

/**
 * renderQRToCanvas draws text as a QR code directly onto canvas's own pixels via the Canvas 2D API
 * -- fillRect calls, nothing else -- deliberately not qrcode-generator's own createImgTag,
 * createDataURL or createTableTag helpers: those produce a data: image, or elements carrying inline
 * style attributes, and this surface's CSP (docs/security.md section 11) is `img-src 'self'` and
 * `style-src 'self'`, neither of which a data: URI or an inline style="" satisfies. Canvas drawing
 * operations are not covered by either directive at all.
 * @param {HTMLCanvasElement} canvas
 * @param {string} text
 */
function renderQRToCanvas(canvas, text) {
  const code = qrcode(0, "M");
  code.addData(text);
  code.make();

  const moduleCount = code.getModuleCount();
  const size = moduleCount * cellPixels;
  canvas.width = size;
  canvas.height = size;

  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  ctx.fillStyle = "#ffffff";
  ctx.fillRect(0, 0, size, size);
  ctx.fillStyle = "#000000";
  for (let row = 0; row < moduleCount; row += 1) {
    for (let col = 0; col < moduleCount; col += 1) {
      if (code.isDark(row, col)) {
        ctx.fillRect(col * cellPixels, row * cellPixels, cellPixels, cellPixels);
      }
    }
  }
}

/**
 * PeartAdminSetup is docs/ux-flows.md section 3, steps 2 through 6: the installation's first
 * administrator, created and TOTP-enrolled in one sequence, ending with a session already
 * established -- no separate login step after this one. index.html's own bootstrap check
 * (api.bootstrapStatus) is what decides whether this element is ever rendered at all; this
 * component itself does not repeat that check.
 */
export class PeartAdminSetup extends BaseElement {
  static properties = {
    _step: { state: true },
    _email: { state: true },
    _displayName: { state: true },
    _password: { state: true },
    _pendingToken: { state: true },
    _provisioningURI: { state: true },
    _code: { state: true },
    _recoveryCodes: { state: true },
    _recoveryConfirmed: { state: true },
    _busy: { state: true },
    _error: { state: true },
  };

  constructor() {
    super();
    /** @type {"credentials"|"totp"|"recovery"} */
    this._step = "credentials";
    this._email = "";
    this._displayName = "";
    this._password = "";
    this._pendingToken = "";
    this._provisioningURI = "";
    this._code = "";
    /** @type {string[]} */
    this._recoveryCodes = [];
    this._recoveryConfirmed = false;
    this._busy = false;
    this._error = "";
  }

  /** Draws the QR code once the totp step's own canvas exists in the DOM: render() cannot do this
   * itself, since a <canvas> only becomes a real element, with a 2D context to draw into, after
   * Lit has committed this update. */
  updated() {
    if (this._step !== "totp") return;
    const canvas = /** @type {HTMLCanvasElement|null} */ (this.querySelector("#setup-qr-canvas"));
    if (canvas) renderQRToCanvas(canvas, this._provisioningURI);
  }

  /** @param {SubmitEvent} event */
  async _submitCredentials(event) {
    event.preventDefault();
    this._error = "";
    this._busy = true;
    try {
      const result = await api.startBootstrap({
        email: this._email, display_name: this._displayName, password: this._password,
      });
      this._pendingToken = result.pending_token;
      this._provisioningURI = result.provisioning_uri;
      this._step = "totp";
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
      const result = await api.confirmBootstrap({ pending_token: this._pendingToken, code: this._code });
      this._recoveryCodes = result.recovery_codes;
      this._step = "recovery";
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._busy = false;
    }
  }

  /** The session is already established by the time this step is showing (confirmBootstrap's own
   * Set-Cookie header); this just navigates on, docs/ux-flows.md section 3 step 6. */
  _continueToPanel() {
    window.location.href = "/";
  }

  render() {
    return html`
      <div class="peart-setup-card">
        ${this._error ? html`<p class="peart-setup-error">${this._error}</p>` : ""}
        ${this._step === "credentials" ? this._renderCredentialsStep() : ""}
        ${this._step === "totp" ? this._renderTotpStep() : ""}
        ${this._step === "recovery" ? this._renderRecoveryStep() : ""}
      </div>
    `;
  }

  _renderCredentialsStep() {
    return html`
      <h2>${this.t("setup.heading")}</h2>
      <form @submit=${this._submitCredentials}>
        <div class="peart-field">
          <label for="setup-email">${this.t("common.email")}</label>
          <input
            id="setup-email" name="email" type="email" required autocomplete="username"
            .value=${this._email}
            @input=${(/** @type {InputEvent} */ e) => { this._email = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="setup-display-name">${this.t("common.displayName")}</label>
          <input
            id="setup-display-name" name="display_name" type="text" required autocomplete="name"
            .value=${this._displayName}
            @input=${(/** @type {InputEvent} */ e) => { this._displayName = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="setup-password">${this.t("common.password")}</label>
          <input
            id="setup-password" name="password" type="password" required autocomplete="new-password"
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

  _renderTotpStep() {
    return html`
      <h2>${this.t("setup.totpHeading")}</h2>
      <p>${this.t("setup.totpInstructions")}</p>
      <div class="peart-setup-qr">
        <canvas id="setup-qr-canvas"></canvas>
      </div>
      <p class="peart-setup-secret">${this._provisioningURI}</p>
      <form @submit=${this._submitTotp}>
        <div class="peart-field">
          <label for="setup-code">${this.t("login.totpCodeLabel")}</label>
          <input
            id="setup-code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" required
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

  _renderRecoveryStep() {
    return html`
      <h2>${this.t("setup.recoveryHeading")}</h2>
      <p>${this.t("setup.recoveryInstructions")}</p>
      <ul class="peart-setup-recovery-codes">
        ${this._recoveryCodes.map((code) => html`<li>${code}</li>`)}
      </ul>
      <p class="peart-setup-master-key-warning">${this.t("setup.masterKeyWarning")}</p>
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
customElements.define("peart-admin-setup", PeartAdminSetup);
