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
 *
 * Task 14.2 adds editing: `PATCH /clients/{id}` already existed, tested, since the same task that
 * built creation, with nothing in the interface ever calling it. Editing replaces a row's own cells
 * with an inline form (`_editingId`), the same "one row edits itself in place" shape
 * `engagement-panel.js` already uses for its own frameworks checklist, rather than a second,
 * separate edit screen for three fields.
 *
 * Task 14.6 removes this element's own `<h2>` heading: `web/clients.html` now shows the same text
 * condensed into the page's own header, alongside "PEART", rather than repeating it on its own line
 * inside `<main>` before any real content appears.
 *
 * Task TOAST-2 adds per-row logo upload/removal (PUT/DELETE /clients/{id}/logo, api.uploadClientLogo/
 * deleteClientLogo -- store and route already existed, tested, with no interface path before this
 * task) inside the same edit row _startEdit already opens, the same "one row edits itself in place"
 * shape this element's own doc comment already describes for its three text fields. Create keeps its
 * own inline formError on failure and adds a success toast; delete and the logo controls (none of
 * them a <form> submit) move both directions -- success, previously silent for delete and entirely
 * absent for logo, and failure, previously this._rowActionError -- to the toast instead. Edit
 * (_submitEdit) is unchanged: this task's own instructions name create, delete and logo, not edit.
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
    _editingId: { state: true },
    _editDisplayName: { state: true },
    _editLegalName: { state: true },
    _editNotes: { state: true },
    _editIsActive: { state: true },
    _editSaving: { state: true },
    _editError: { state: true },
    _logoBust: { state: true },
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
    this._editingId = "";
    this._editDisplayName = "";
    this._editLegalName = "";
    this._editNotes = "";
    this._editIsActive = true;
    this._editSaving = false;
    this._editError = "";
    // Bumped after every successful logo upload or removal, the same cache-busting query parameter
    // convention profile.js's own _avatarBust already uses: clientLogoURL(clientId) never changes
    // for a given client, so the browser would otherwise keep painting a cached copy of the old file.
    this._logoBust = 0;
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
      this.notify(this.t("common.createdToast"));
    } catch (err) {
      this._createError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creating = false;
    }
  }

  /** @param {import("../api.js").Client} c */
  _startEdit(c) {
    this._editingId = c.id;
    this._editDisplayName = c.display_name;
    this._editLegalName = c.legal_name;
    this._editNotes = c.notes ?? "";
    this._editIsActive = c.is_active;
    this._editError = "";
  }

  _cancelEdit() {
    this._editingId = "";
  }

  /** @param {SubmitEvent} event @param {string} clientId */
  async _submitEdit(event, clientId) {
    event.preventDefault();
    this._editError = "";
    this._editSaving = true;
    try {
      await api.updateClient(clientId, {
        display_name: this._editDisplayName, legal_name: this._editLegalName,
        notes: this._editNotes || undefined, is_active: this._editIsActive,
      });
      this._editingId = "";
      await this._load();
    } catch (err) {
      this._editError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._editSaving = false;
    }
  }

  /** Refused with a 409 while the client still has an engagement -- store.ErrClientHasEngagements,
   * surfaced through the shared ApiError shape the same way every other row action here already
   * reads it. @param {string} clientId */
  async _delete(clientId) {
    if (!window.confirm(this.t("clientList.deleteConfirm"))) return;
    try {
      await api.deleteClient(clientId);
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {Event} event @param {string} clientId */
  async _uploadLogo(event, clientId) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    try {
      await api.uploadClientLogo(clientId, file);
      this._logoBust += 1;
      await this._load();
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {string} clientId */
  async _removeLogo(clientId) {
    try {
      await api.deleteClientLogo(clientId);
      this._logoBust += 1;
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  render() {
    return html`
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
      <form class="peart-finding-form peart-admin-create-form" @submit=${this._submitCreate}>
        <h3 class="peart-field--wide">${this.t("clientList.createHeading")}</h3>
        ${this.formError(this._createError, "peart-field--wide")}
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
        <div class="peart-field peart-field--auto">
          <label>&nbsp;</label>
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
            ${this.t("clientList.createButton")}
          </button>
        </div>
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
            ${this._isAdmin ? html`<th></th>` : ""}
          </tr>
        </thead>
        <tbody>
          ${this._items.map((c) => (this._editingId === c.id ? this._renderEditRow(c) : this._renderRow(c)))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").Client} c */
  _renderRow(c) {
    return html`
      <tr>
        <td>${c.display_name}</td>
        <td>${c.legal_name}</td>
        <td>${c.is_active ? this.t("clientList.activeLabel") : this.t("clientList.inactiveLabel")}</td>
        ${this._isAdmin
          ? html`
              <td>
                <button class="peart-button peart-button--secondary" type="button" @click=${() => this._startEdit(c)}>
                  ${this.t("common.edit")}
                </button>
                <button
                  class="peart-button peart-button--danger peart-client-delete" type="button"
                  @click=${() => this._delete(c.id)}
                >
                  ${this.t("clientList.deleteButton")}
                </button>
              </td>
            `
          : ""}
      </tr>
    `;
  }

  /** @param {import("../api.js").Client} c */
  _renderEditRow(c) {
    return html`
      <tr>
        <td colspan="4">
          <form class="peart-finding-form" @submit=${(/** @type {SubmitEvent} */ e) => this._submitEdit(e, c.id)}>
            ${this.formError(this._editError, "peart-field--wide")}
            <div class="peart-field">
              <label for="client-edit-display-name">${this.t("clientList.displayNameLabel")}</label>
              <input
                id="client-edit-display-name" name="display_name" type="text" required
                .value=${this._editDisplayName}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._editDisplayName = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <div class="peart-field">
              <label for="client-edit-legal-name">${this.t("clientList.legalNameLabel")}</label>
              <input
                id="client-edit-legal-name" name="legal_name" type="text" required
                .value=${this._editLegalName}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._editLegalName = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <div class="peart-field">
              <label for="client-edit-notes">${this.t("clientList.notesLabel")}</label>
              <input
                id="client-edit-notes" name="notes" type="text"
                .value=${this._editNotes}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._editNotes = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <div class="peart-field">
              <label>${this.t("clientList.logoLabel")}</label>
              <div class="installation-settings-image">
                ${c.has_logo
                  ? html`<img
                      class="installation-settings-preview"
                      src="${api.clientLogoURL(c.id)}?v=${this._logoBust}"
                      alt=""
                    >`
                  : ""}
                <input
                  id="client-edit-logo-upload" type="file" accept="image/*" hidden
                  @change=${(/** @type {Event} */ e) => this._uploadLogo(e, c.id)}
                >
                <button type="button" class="peart-button peart-button--secondary"
                  @click=${() => this.querySelector("#client-edit-logo-upload")?.click()}>
                  ${this.t("installationSettings.uploadButton")}
                </button>
                ${c.has_logo
                  ? html`
                      <button
                        class="peart-button peart-button--secondary" type="button"
                        @click=${() => this._removeLogo(c.id)}
                      >
                        ${this.t("installationSettings.removeButton")}
                      </button>
                    `
                  : ""}
              </div>
            </div>
            <div class="peart-field">
              <label>&nbsp;</label>
              <span>
                <label for="client-edit-active" class="peart-inline-checkbox">
                  <input
                    id="client-edit-active" name="is_active" type="checkbox"
                    .checked=${this._editIsActive}
                    @change=${(/** @type {Event} */ e) => {
                      this._editIsActive = /** @type {HTMLInputElement} */ (e.target).checked;
                    }}
                  >
                  ${this.t("clientList.activeLabel")}
                </label>
                <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._editSaving}>
                  ${this.t("common.save")}
                </button>
                <button class="peart-button peart-button--secondary" type="button" @click=${this._cancelEdit}>
                  ${this.t("common.dismiss")}
                </button>
              </span>
            </div>
          </form>
        </td>
      </tr>
    `;
  }
}
customElements.define("peart-client-list", PeartClientList);
