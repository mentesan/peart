// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";

/**
 * PeartProfile is task 11.2's own other small piece: POST /auth/password (task 9.17) requires the
 * current password and revokes every other session on success, but nothing anywhere called it from
 * the interface. Reached by clicking the caller's own name in PeartHeaderIdentity -- the header
 * already knows who is signed in, so this element re-fetches GET /auth/session itself rather than
 * have that identity passed to it some other way, the same self-contained-page pattern every other
 * page under web/ already follows (ADR 0014, no client-side router to hand state through instead).
 *
 * Task 14.6 removes this element's own `<h2>` heading: `web/profile.html` now shows the same text
 * condensed into the page's own header, alongside "PEART".
 */
export class PeartProfile extends BaseElement {
  static properties = {
    _session: { state: true },
    _currentPassword: { state: true },
    _newPassword: { state: true },
    _confirmPassword: { state: true },
    _saving: { state: true },
    _error: { state: true },
    _success: { state: true },
  };

  constructor() {
    super();
    /** @type {import("../api.js").Session | null} */
    this._session = null;
    this._currentPassword = "";
    this._newPassword = "";
    this._confirmPassword = "";
    this._saving = false;
    this._error = "";
    this._success = false;
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      this._session = await api.getSession();
    } catch {
      window.location.href = "/login.html";
    }
  }

  /** @param {SubmitEvent} event */
  async _submit(event) {
    event.preventDefault();
    this._error = "";
    this._success = false;
    if (this._newPassword !== this._confirmPassword) {
      this._error = this.t("profile.passwordMismatch");
      return;
    }
    this._saving = true;
    try {
      await api.changePassword({ current_password: this._currentPassword, new_password: this._newPassword });
      this._currentPassword = "";
      this._newPassword = "";
      this._confirmPassword = "";
      this._success = true;
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._saving = false;
    }
  }

  render() {
    if (!this._session) return html``;
    return html`
      <p>${this._session.display_name} — ${this._session.role}</p>

      <h3>${this.t("profile.changePasswordHeading")}</h3>
      ${this._error ? html`<p class="peart-setup-error">${this._error}</p>` : ""}
      ${this._success ? html`<p class="profile-password-success">${this.t("profile.passwordChanged")}</p>` : ""}
      <form @submit=${this._submit}>
        <div class="peart-field">
          <label for="profile-current-password">${this.t("profile.currentPasswordLabel")}</label>
          <input
            id="profile-current-password" name="current_password" type="password" required autocomplete="current-password"
            .value=${this._currentPassword}
            @input=${(/** @type {InputEvent} */ e) => {
              this._currentPassword = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="profile-new-password">${this.t("profile.newPasswordLabel")}</label>
          <input
            id="profile-new-password" name="new_password" type="password" required autocomplete="new-password"
            .value=${this._newPassword}
            @input=${(/** @type {InputEvent} */ e) => {
              this._newPassword = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="profile-confirm-password">${this.t("profile.confirmPasswordLabel")}</label>
          <input
            id="profile-confirm-password" name="confirm_password" type="password" required autocomplete="new-password"
            .value=${this._confirmPassword}
            @input=${(/** @type {InputEvent} */ e) => {
              this._confirmPassword = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._saving}>
          ${this.t("profile.changePasswordButton")}
        </button>
      </form>
    `;
  }
}
customElements.define("peart-profile", PeartProfile);
