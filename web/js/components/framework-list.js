// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/**
 * PeartFrameworkList is task 11.3's own catalogue half: GET /frameworks and POST /frameworks/import
 * (framework adopted through a real route stays immutable, task 9.15) have existed, tested, since
 * Fase 9, but nothing anywhere called either from the interface. This lists the installation's own
 * catalogue and, for an admin session, imports a new one from a file -- never edits or deletes one,
 * matching the same immutability the backend itself already enforces. Linking a framework to a
 * specific engagement is PeartEngagementPanel's own job (task 11.3's other half); this element only
 * ever shows the installation-wide list a caller picks from there.
 */
export class PeartFrameworkList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _isAdmin: { state: true },
    _importing: { state: true },
    _importError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Framework>} */
    this._items = [];
    this._isAdmin = false;
    this._importing = false;
    this._importError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
    } catch {
      // No session at all: PeartHeaderIdentity's own guard is what redirects to /login.html.
    }
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listFrameworks());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {SubmitEvent} event */
  async _submitImport(event) {
    event.preventDefault();
    this._importError = "";
    const form = /** @type {HTMLFormElement} */ (event.target);
    const fileInput = /** @type {HTMLInputElement} */ (form.elements.namedItem("catalogue"));
    const file = fileInput.files?.[0];
    if (!file) return;
    this._importing = true;
    try {
      const text = await file.text();
      await api.importFramework(text);
      form.reset();
      await this._load();
    } catch (err) {
      this._importError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._importing = false;
    }
  }

  render() {
    return html`
      <h2>${this.t("methodologies.heading")}</h2>
      ${this._isAdmin ? this._renderImportForm() : ""}
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("methodologies.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("methodologies.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("methodologies.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderImportForm() {
    return html`
      <form @submit=${this._submitImport}>
        <h3>${this.t("methodologies.importHeading")}</h3>
        ${this._importError ? html`<p class="peart-setup-error">${this._importError}</p>` : ""}
        <div class="peart-field">
          <label for="framework-file">${this.t("methodologies.fileLabel")}</label>
          <input id="framework-file" name="catalogue" type="file" accept=".yaml,.yml" required>
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._importing}>
          ${this.t("methodologies.importButton")}
        </button>
      </form>
    `;
  }

  _renderTable() {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("methodologies.nameLabel")}</th>
            <th>${this.t("methodologies.versionLabel")}</th>
            <th>${this.t("methodologies.testCaseCountLabel")}</th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (f) => html`
              <tr>
                <td>${f.name}</td>
                <td>${f.version}</td>
                <td>${f.test_case_count}</td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }
}
customElements.define("peart-framework-list", PeartFrameworkList);
