// @ts-check
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";

/**
 * PeartLoginForm is docs/ux-flows.md section 9 step 1: email and password first, then, only when
 * the account has TOTP enabled, a second step asking for the code -- api.login's own
 * totp_required flag decides which the account needs, never a client-side guess. On success it
 * redirects to "/", the engagement list.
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
      this._error = err instanceof api.ApiError ? err.detail || err.title : "Falha inesperada.";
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
      this._error = err instanceof api.ApiError ? err.detail || err.title : "Falha inesperada.";
    } finally {
      this._busy = false;
    }
  }

  render() {
    return html`
      <div class="peart-login-card">
        ${this._error ? html`<p class="peart-login-error">${this._error}</p>` : ""}
        ${this._step === "credentials" ? this._renderCredentialsStep() : this._renderTotpStep()}
      </div>
    `;
  }

  _renderCredentialsStep() {
    return html`
      <h2>Entrar</h2>
      <form @submit=${this._submitCredentials}>
        <div class="peart-login-field">
          <label for="email">E-mail</label>
          <input
            id="email" name="email" type="email" required autocomplete="username"
            .value=${this._email}
            @input=${(/** @type {InputEvent} */ e) => { this._email = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-login-field">
          <label for="password">Senha</label>
          <input
            id="password" name="password" type="password" required autocomplete="current-password"
            .value=${this._password}
            @input=${(/** @type {InputEvent} */ e) => { this._password = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          Entrar
        </button>
      </form>
    `;
  }

  _renderTotpStep() {
    return html`
      <h2>Código de verificação</h2>
      <form @submit=${this._submitTotp}>
        <div class="peart-login-field">
          <label for="code">Código do aplicativo autenticador</label>
          <input
            id="code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" required
            .value=${this._code}
            @input=${(/** @type {InputEvent} */ e) => { this._code = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._busy}>
          Confirmar
        </button>
      </form>
    `;
  }
}
customElements.define("peart-login-form", PeartLoginForm);
