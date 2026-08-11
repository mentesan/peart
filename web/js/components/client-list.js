// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/**
 * PeartClientList is task 10.1's own "criar um cliente pela interface": POST /clients and
 * GET /clients already exist, tested, in internal/httpapi/engagement.go, but nothing anywhere
 * called either from the interface -- the only ways to seed a client before this were `make seed`
 * or a direct API call. Reads are Authenticated() (either role); creating one is AdminOnly(), so
 * this element fetches the session itself to decide whether to render the create form at all,
 * the same "each protected element gates itself independently" pattern PeartHeaderIdentity's own
 * doc comment already establishes -- not a role read shared through some other component's event,
 * which would only race against this element's own connectedCallback timing.
 */
export class PeartClientList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _isAdmin: { state: true },
    _displayName: { state: true },
    _legalName: { state: true },
    _notes: { state: true },
    _creating: { state: true },
    _createError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Client>} */
    this._items = [];
    this._isAdmin = false;
    this._displayName = "";
    this._legalName = "";
    this._notes = "";
    this._creating = false;
    this._createError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
    } catch {
      // No session at all: PeartHeaderIdentity's own guard is what redirects to /login.html: this
      // element just leaves the create form hidden, the same as a pentester session would.
    }
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listClients());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {SubmitEvent} event */
  async _submitCreate(event) {
    event.preventDefault();
    this._createError = "";
    this._creating = true;
    try {
      await api.createClient({
        display_name: this._displayName, legal_name: this._legalName, notes: this._notes || undefined,
      });
      this._displayName = "";
      this._legalName = "";
      this._notes = "";
      await this._load();
    } catch (err) {
      this._createError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._creating = false;
    }
  }

  render() {
    return html`
      <h2>${this.t("clientList.heading")}</h2>
      ${this._isAdmin ? this._renderCreateForm() : ""}
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("clientList.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("clientList.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("clientList.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderCreateForm() {
    return html`
      <form @submit=${this._submitCreate}>
        <h3>${this.t("clientList.createHeading")}</h3>
        ${this._createError ? html`<p class="peart-setup-error">${this._createError}</p>` : ""}
        <div class="peart-field">
          <label for="client-display-name">${this.t("clientList.displayNameLabel")}</label>
          <input
            id="client-display-name" name="display_name" type="text" required
            .value=${this._displayName}
            @input=${(/** @type {InputEvent} */ e) => {
              this._displayName = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="client-legal-name">${this.t("clientList.legalNameLabel")}</label>
          <input
            id="client-legal-name" name="legal_name" type="text" required
            .value=${this._legalName}
            @input=${(/** @type {InputEvent} */ e) => {
              this._legalName = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="client-notes">${this.t("clientList.notesLabel")}</label>
          <input
            id="client-notes" name="notes" type="text"
            .value=${this._notes}
            @input=${(/** @type {InputEvent} */ e) => { this._notes = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
          ${this.t("clientList.createButton")}
        </button>
      </form>
    `;
  }

  _renderTable() {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("clientList.displayNameLabel")}</th>
            <th>${this.t("clientList.legalNameLabel")}</th>
            <th>${this.t("common.status")}</th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (c) => html`
              <tr>
                <td>${c.display_name}</td>
                <td>${c.legal_name}</td>
                <td>${c.is_active ? this.t("clientList.activeLabel") : this.t("clientList.inactiveLabel")}</td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }
}
customElements.define("peart-client-list", PeartClientList);
