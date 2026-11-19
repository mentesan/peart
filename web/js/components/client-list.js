// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/**
 * PeartClientList is task 10.1's own "criar um cliente pela interface": POST /clients and
 * GET /clients already exist, tested, in internal/httpapi/engagement.go, but nothing anywhere
 * called either from the interface -- the only ways to seed a client before this were `make seed`
 * or a direct API call. Reads are Authenticated() (either role); creating one is AdminOnly(), so
 * this element fetches the session itself to decide whether to render the toolbar's own "+ Novo
 * cliente" button at all, the same "each protected element gates itself independently" pattern
 * PeartHeaderIdentity's own doc comment already establishes -- not a role read shared through some
 * other component's event, which would only race against this element's own connectedCallback
 * timing.
 *
 * Task CLIENTS-REDESIGN replaces the old always-open inline create form and in-place row edit with
 * the toolbar + drawer + table shape PeartUserList's own REDESIGN-USERS task already established:
 * a search+count toolbar, a native <dialog class="peart-drawer"> for both create and edit (title
 * and submit handler switch on whether _editingId is set), and button-based row actions (Editar,
 * Logo, Excluir) instead of a raw clickable link. GET /clients now returns engagement_count per
 * row (store.ClientListItem, mirroring store.EngagementListItem's own finding_count), shown in its
 * own column -- no new endpoint.
 *
 * The drawer also grows a Contacts section, task CLIENTS-REDESIGN's own second half: the backend
 * (GET/PUT /clients/{id}/contacts, both existing, tested, since task 5.12) had no interface path
 * before this. PUT replaces the whole list every time, so the drawer follows that shape rather than
 * fighting it: edit mode loads the current list with GET when it opens, every add/remove/field edit
 * only touches this element's own in-memory _contacts, and PUT writes the whole array back on save.
 * Create mode has no client id to PUT against until the POST returns one, so it defers the write:
 * POST the client, then PUT contacts to the new id only when _contacts is non-empty -- an engagement
 * -less client created without a contact never sends the empty-array PUT nobody asked for. Every
 * contact write stays AdminOnly on the server, unchanged; this element does not attempt to guess
 * that role client-side beyond the same _isAdmin gate that already hides the rest of the admin UI.
 */

/**
 * initials is this table's own stand-in for a client with no uploaded logo: at most two letters,
 * from the first and last word of the display name -- the same shape PeartUserList's own initials()
 * already establishes for an account with no avatar. Not shared between the two: this codebase has
 * no place for a two-line function to live that both a user list and a client list would import
 * from, short of inventing a generic "helpers" package CLAUDE.md already forbids.
 * @param {string} name
 * @returns {string}
 */
function initials(name) {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "";
  const letters = words.length === 1 ? [words[0][0]] : [words[0][0], words[words.length - 1][0]];
  return letters.join("").toUpperCase();
}

/**
 * emptyContact is the shape "+ Adicionar contato" appends to _contacts: every field a
 * ClientContactInput accepts, blank, ready to be edited in place before the drawer is ever saved.
 * @returns {import("../api.js").ClientContact}
 */
function emptyContact() {
  return { name: "", role: "", email: null, phone: null, is_authorizer: false };
}

// CLIENT_SEARCH_DEBOUNCE_MS is the pause after the last keystroke before the search reads. It
// follows the shape of finding-editor.js's AUTOSAVE_DEBOUNCE_MS and not its value, and it has no
// ceiling on purpose: there the ceiling exists because typing that never pauses would otherwise
// never save, and nothing is lost here by not reading until the typing does stop.
const CLIENT_SEARCH_DEBOUNCE_MS = 250;

export class PeartClientList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _isAdmin: { state: true },
    _query: { state: true },
    _editingId: { state: true },
    _displayName: { state: true },
    _legalName: { state: true },
    _notes: { state: true },
    _isActive: { state: true },
    _contacts: { state: true },
    _portalAccounts: { state: true },
    _portalEmail: { state: true },
    _portalDisplayName: { state: true },
    // One busy flag for the whole portal access section, never one per row, because every write
    // in it ends in _loadPortalAccounts and that reload replaces the entire list: a second
    // operation started during the first acts on rows that are about to be thrown away, and on an
    // account id read from a listing that is already stale. Nothing changes on screen while a write
    // is in flight -- the list is only swapped when the reload returns -- so somebody clicking twice
    // is reading the screen correctly, and the fix belongs here rather than in their attention
    // (task THE-PORTAL-SECTION-DISABLES-WHAT-IS-IN-FLIGHT).
    _portalBusy: { state: true },
    _portalError: { state: true },
    _portalLink: { state: true },
    _portalCopied: { state: true },
    _saving: { state: true },
    _formError: { state: true },
    _logoBust: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Client>} */
    this._items = [];
    this._isAdmin = false;
    this._query = "";
    // "" means the drawer is either closed or in create mode; a client id means it is editing that
    // client -- the same single-flag switch PeartUserList's own _kind uses to pick a form branch,
    // here picking a submit handler and a PUT-vs-skip contacts decision instead.
    this._editingId = "";
    this._displayName = "";
    this._legalName = "";
    this._notes = "";
    this._isActive = true;
    /** @type {Array<import("../api.js").ClientContact>} */
    this._contacts = [];
    /** @type {Array<import("../api.js").PortalAccount>} */
    this._portalAccounts = [];
    this._portalEmail = "";
    this._portalDisplayName = "";
    this._portalBusy = false;
    this._portalError = "";
    /** @type {{label: string, url: string, note?: string} | null} */
    this._portalLink = null;
    this._portalCopied = false;
    this._saving = false;
    this._formError = "";
    // Bumped after every successful logo upload, the same cache-busting query parameter convention
    // PeartUserList's own _avatarBust already uses: clientLogoURL(clientId) never changes for a
    // given client, so the browser would otherwise keep painting a cached copy of the old file.
    this._logoBust = 0;
    /** @type {ReturnType<typeof setTimeout> | null} the trailing debounce on the search box */
    this._searchTimer = null;
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
    } catch {
      // No session at all: PeartHeaderIdentity's own guard is what redirects to /login.html: this
      // element just leaves the "+ Novo cliente" button and every row action hidden, the same as a
      // pentester session would (pentester reads are allowed; management is not).
    }
    this._load();
  }

  /** Reads the list for whatever _query holds when it is called, and writes only if that is still
   * the question being asked. The key is the query itself, read into a local before the request so
   * that the request and the key cannot disagree, and compared in both the try and the catch.
   *
   * The debounce below is not what makes this unnecessary: it reduces the number of reads, not the
   * order in which their answers arrive. A server slower than CLIENT_SEARCH_DEBOUNCE_MS still has
   * the answer to a shorter query in flight when a longer one is asked, and without this guard the
   * shorter answer lands over the longer question. */
  async _load() {
    const query = this._query;
    this._status = "loading";
    try {
      const items = await api.collectAllPages(api.listClients(query ? { q: query } : undefined));
      if (query !== this._query) return;
      this._items = items;
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      if (query !== this._query) return;
      this._status = "error";
    }
  }

  /** @param {Event} event */
  _onSearchInput(event) {
    this._query = /** @type {HTMLInputElement} */ (event.target).value;
    this._scheduleSearch();
  }

  /** Arms the trailing debounce. Every input event comes through here, clearing and deleting
   * included: one path that always waits for the pause is simpler to read and to test than a rule
   * per kind of keystroke, and none of the exceptions would earn its own branch. */
  _scheduleSearch() {
    if (this._searchTimer) clearTimeout(this._searchTimer);
    this._searchTimer = setTimeout(() => {
      this._searchTimer = null;
      this._load();
    }, CLIENT_SEARCH_DEBOUNCE_MS);
  }

  /** Releases the pending timer, so a search armed by the last keystroke before a navigation does
   * not fire against a detached element. */
  disconnectedCallback() {
    if (this._searchTimer) clearTimeout(this._searchTimer);
    this._searchTimer = null;
    super.disconnectedCallback();
  }

  /** @returns {HTMLDialogElement | null} */
  _drawer() {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-drawer"));
  }

  /** Resets the form to a blank client and opens the drawer in create mode. A stale error or a
   * contact list left over from a previous open belongs to that attempt, not this one. */
  _openCreateDrawer() {
    this._editingId = "";
    this._displayName = "";
    this._legalName = "";
    this._notes = "";
    this._isActive = true;
    this._contacts = [];
    this._formError = "";
    this._drawer()?.showModal();
  }

  /** Opens the drawer in edit mode for c, loading its current contact list with GET before the
   * drawer appears -- the load this element's own save flow later overwrites wholesale with PUT,
   * so it has to start from what the server actually has, not an empty list.
   * @param {import("../api.js").Client} c */
  async _openEditDrawer(c) {
    this._editingId = c.id;
    this._displayName = c.display_name;
    this._legalName = c.legal_name;
    this._notes = c.notes ?? "";
    this._isActive = c.is_active;
    this._formError = "";
    this._portalEmail = "";
    this._portalDisplayName = "";
    this._portalError = "";
    this._portalLink = null;
    try {
      this._contacts = await api.listClientContacts(c.id);
    } catch (err) {
      this._contacts = [];
      this._formError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
    await this._loadPortalAccounts(c.id);
    this._drawer()?.showModal();
  }

  _closeDrawer() {
    this._drawer()?.close();
  }

  _addContact() {
    this._contacts = [...this._contacts, emptyContact()];
  }

  /** @param {number} index */
  _removeContact(index) {
    this._contacts = this._contacts.filter((_, i) => i !== index);
  }

  /**
   * @param {number} index
   * @param {Partial<import("../api.js").ClientContact>} patch
   */
  _patchContact(index, patch) {
    this._contacts = this._contacts.map((c, i) => (i === index ? { ...c, ...patch } : c));
  }

  /** @param {SubmitEvent} event */
  async _submitForm(event) {
    event.preventDefault();
    this._formError = "";
    this._saving = true;
    try {
      if (this._editingId) {
        await this._saveEdit(this._editingId);
        this.notify(this.t("common.savedToast"));
      } else {
        await this._saveCreate();
        this.notify(this.t("common.createdToast"));
      }
      await this._load();
      this._closeDrawer();
    } catch (err) {
      this._formError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._saving = false;
    }
  }

  async _saveCreate() {
    const created = await api.createClient({
      display_name: this._displayName, legal_name: this._legalName,
      notes: this._notes || undefined, is_active: this._isActive,
    });
    if (this._contacts.length > 0) {
      await api.replaceClientContacts(created.id, this._contacts.map(normalizeContact));
    }
  }

  /** @param {string} clientId */
  async _saveEdit(clientId) {
    await api.updateClient(clientId, {
      display_name: this._displayName, legal_name: this._legalName,
      notes: this._notes || undefined, is_active: this._isActive,
    });
    // Unlike create, edit always writes -- a full removal (down to zero contacts) has to reach the
    // server too, and PUT is the only way to express that: skipping the call for an empty list here
    // would leave whatever contacts the client already had untouched instead of cleared.
    await api.replaceClientContacts(clientId, this._contacts.map(normalizeContact));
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

  /** @param {string} key @param {number} count */
  _tCount(key, count) {
    return this.t(key).replace("{count}", String(count));
  }

  render() {
    return html`
      <div class="peart-list-toolbar">
        <span class="peart-list-toolbar-count">${this._tCount("clientList.countLabel", this._items.length)}</span>
        <span class="peart-list-toolbar-grow"></span>
        <input
          class="peart-list-toolbar-search" type="search"
          placeholder=${this.t("clientList.searchPlaceholder")} .value=${this._query}
          @input=${this._onSearchInput}
        >
        ${this._isAdmin
          ? html`
              <button class="peart-button peart-button--primary" type="button" @click=${this._openCreateDrawer}>
                ${this.t("clientList.addClientButton")}
              </button>
            `
          : ""}
      </div>
      ${this._renderDrawer()}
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

  _renderTable() {
    return html`
      <table class="peart-table peart-table--card">
        <thead>
          <tr>
            <th>${this.t("clientList.clientColumn")}</th>
            <th>${this.t("common.status")}</th>
            <th>${this.t("clientList.engagementsColumn")}</th>
            <th>${this.t("clientList.createdAtColumn")}</th>
            ${this._isAdmin ? html`<th></th>` : ""}
          </tr>
        </thead>
        <tbody>
          ${this._items.map((c) => this._renderRow(c))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").Client} c */
  _renderRow(c) {
    const inputId = `client-logo-upload-${c.id}`;
    return html`
      <tr>
        <td>
          <div class="peart-client-cell">
            ${c.has_logo
              ? html`<img class="peart-avatar-thumb" src="${api.clientLogoURL(c.id)}?v=${this._logoBust}" alt="">`
              : html`<span class="peart-avatar-initials" aria-hidden="true">${initials(c.display_name)}</span>`}
            <span class="peart-client-cell-who">
              <span class="peart-client-cell-name">${c.display_name}</span>
              <span class="peart-client-cell-legal">${c.legal_name}</span>
            </span>
          </div>
        </td>
        <td>
          <span class="peart-status-dot ${c.is_active ? "peart-status-dot--active" : "peart-status-dot--inactive"}">
            ${c.is_active ? this.t("clientList.activeLabel") : this.t("clientList.inactiveLabel")}
          </span>
        </td>
        <td class="peart-num">${c.engagement_count ?? 0}</td>
        <td class="peart-when">${(c.created_at ?? "").slice(0, 10)}</td>
        ${this._isAdmin
          ? html`
              <td>
                <div class="peart-user-row-actions">
                  <button class="peart-button peart-button--secondary" type="button" @click=${() => this._openEditDrawer(c)}>
                    ${this.t("common.edit")}
                  </button>
                  <input
                    id=${inputId} type="file" accept="image/*" hidden
                    @change=${(/** @type {Event} */ e) => this._uploadLogo(e, c.id)}
                  >
                  <button
                    class="peart-button peart-button--secondary" type="button"
                    @click=${() => this.querySelector("#" + CSS.escape(inputId))?.click()}
                  >
                    ${this.t("clientList.logoButton")}
                  </button>
                  <span class="peart-user-row-actions-sep" aria-hidden="true"></span>
                  <button
                    class="peart-button peart-button--danger peart-client-delete" type="button"
                    @click=${() => this._delete(c.id)}
                  >
                    ${this.t("clientList.deleteButton")}
                  </button>
                </div>
              </td>
            `
          : ""}
      </tr>
    `;
  }

  _renderDrawer() {
    const isEdit = this._editingId !== "";
    const client = isEdit ? this._items.find((c) => c.id === this._editingId) : undefined;
    return html`
      <dialog class="peart-drawer" aria-labelledby="client-drawer-title">
        <header class="peart-drawer-head">
          <h2 id="client-drawer-title">
            ${isEdit ? this.t("clientList.editHeading") : this.t("clientList.createHeading")}
          </h2>
          <button class="peart-drawer-close" type="button" aria-label=${this.t("common.close")} @click=${this._closeDrawer}>
            &times;
          </button>
        </header>
        <form class="peart-drawer-form" @submit=${this._submitForm}>
          <div class="peart-drawer-body">
            ${this.formError(this._formError)}
            <div class="peart-field">
              <label for="client-display-name">${this.t("clientList.displayNameLabel")}</label>
              <input
                id="client-display-name" name="display_name" type="text" required autofocus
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
            <label class="peart-inline-checkbox">
              <input
                type="checkbox" .checked=${this._isActive}
                @change=${(/** @type {Event} */ e) => {
                  this._isActive = /** @type {HTMLInputElement} */ (e.target).checked;
                }}
              >
              ${this.t("clientList.activeLabel")}
            </label>
            ${isEdit ? this._renderLogoField(client) : ""}
            ${this._renderContactsSection()}
            ${isEdit ? this._renderPortalAccountsSection() : ""}
          </div>
          <footer class="peart-drawer-foot">
            <button class="peart-button peart-button--secondary" type="button" @click=${this._closeDrawer}>
              ${this.t("common.cancel")}
            </button>
            <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._saving}>
              ${this.t("common.save")}
            </button>
          </footer>
        </form>
      </dialog>
    `;
  }

  /** @param {import("../api.js").Client} [client] */
  _renderLogoField(client) {
    if (!client) return "";
    return html`
      <div class="peart-field">
        <label>${this.t("clientList.logoLabel")}</label>
        <div class="installation-settings-image">
          ${client.has_logo
            ? html`<img class="installation-settings-preview" src="${api.clientLogoURL(client.id)}?v=${this._logoBust}" alt="">`
            : ""}
          <input
            id="client-drawer-logo-upload" type="file" accept="image/*" hidden
            @change=${(/** @type {Event} */ e) => this._uploadLogo(e, client.id)}
          >
          <button type="button" class="peart-button peart-button--secondary"
            @click=${() => this.querySelector("#client-drawer-logo-upload")?.click()}>
            ${this.t("installationSettings.uploadButton")}
          </button>
          ${client.has_logo
            ? html`
                <button class="peart-button peart-button--secondary" type="button" @click=${() => this._removeLogo(client.id)}>
                  ${this.t("installationSettings.removeButton")}
                </button>
              `
            : ""}
        </div>
      </div>
    `;
  }

  /**
   * The client's portal accounts, which is where granting and revoking a client's access to their
   * own findings lives (task CLIENT-PORTAL-ACCESS-HAS-A-LIFECYCLE). It sits on the client, and not
   * on the users screen, because a portal account does not exist without a client_id while an
   * internal one has no client at all: two populations where "remove this user" means two different
   * things, and revoking is an act performed on a client at the end of an engagement.
   *
   * Edit-only, the same gate the logo field uses and for the same reason: there is no client id to
   * hang an account off until the client has been saved once.
   *
   * @param {string} clientId
   */
  async _loadPortalAccounts(clientId) {
    try {
      const page = await api.listPortalAccounts(clientId);
      // _editingId is which client's drawer is open, which is this read's own freshness key: it
      // moves when another client's drawer is opened and clears when one is closed. Without the
      // comparison, client A's portal accounts land in client B's drawer, and the actions there
      // send this._editingId with an account id taken from the list. The delete route does scope
      // (store.DeletePortalAccount filters on client_id and turns a miss into ErrNotFound), so the
      // worst case is a confusing refusal rather than the wrong client losing an account, which is
      // why this site is a display defect and not an integrity one
      // (task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE).
      if (clientId !== this._editingId) return;
      this._portalAccounts = page.items;
    } catch (err) {
      if (clientId !== this._editingId) return;
      this._portalAccounts = [];
      this._portalError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
  }

  async _invitePortalAccount() {
    this._portalError = "";
    this._portalBusy = true;
    try {
      const result = await api.invitePortalAccount(this._editingId, {
        email: this._portalEmail, display_name: this._portalDisplayName,
      });
      this._portalEmail = "";
      this._portalDisplayName = "";
      this._setPortalLink(this.t("clientList.portalInviteLinkLabel"), result.enrolment_token, result.enrolment_url);
      await this._loadPortalAccounts(this._editingId);
    } catch (err) {
      this._portalError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._portalBusy = false;
    }
  }

  /** @param {import("../api.js").PortalAccount} account */
  async _setPortalAccountActive(account) {
    const next = !account.is_active;
    if (!next && !window.confirm(this.t("clientList.portalRevokeConfirm"))) return;
    this._portalError = "";
    // Marked after the confirmation and not before it: declining is not an operation, and a section
    // left disabled because somebody said no would need a second clearing path to undo.
    this._portalBusy = true;
    try {
      await api.setPortalAccountActive(this._editingId, account.id, { is_active: next });
      await this._loadPortalAccounts(this._editingId);
      this.notify(this.t("common.updatedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    } finally {
      this._portalBusy = false;
    }
  }

  /**
   * Removes the account, which is not what revoking does and must not read like it. The confirmation
   * says both halves -- revoking keeps the row and can be undone, removing does not -- because this
   * is the only place a client's access can be ended for good, and because until this existed a
   * client that had ever been given portal access could not be deleted at all
   * (task A-PORTAL-ACCOUNT-CAN-BE-REMOVED-NOT-ONLY-SILENCED).
   * @param {import("../api.js").PortalAccount} account
   */
  async _removePortalAccount(account) {
    if (!window.confirm(this.t("clientList.portalRemoveConfirm"))) return;
    this._portalError = "";
    // The path where the missing flag was not merely redundant but misleading: a second DELETE of
    // the same account is answered ErrNotFound, and the catch below showed that as a failure for an
    // operation that had in fact succeeded.
    this._portalBusy = true;
    try {
      await api.deletePortalAccount(this._editingId, account.id);
      await this._loadPortalAccounts(this._editingId);
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    } finally {
      this._portalBusy = false;
    }
  }

  /** @param {import("../api.js").PortalAccount} account */
  async _reissuePortalInvite(account) {
    // The warning lives in the confirmation and not in the label: this is where the administrator
    // has already stopped to decide, and a label long enough to carry it is a label nobody reads.
    const question = this._portalRowState(account) === "withdrawn"
      ? this.t("clientList.portalReissueConfirmWithdrawn")
      : this.t("clientList.portalReissueConfirm");
    if (!window.confirm(question)) return;
    this._portalError = "";
    this._portalBusy = true;
    try {
      const result = await api.reissuePortalInvite(this._editingId, account.id);
      this._setPortalLink(this.t("clientList.portalInviteLinkLabel"), result.enrolment_token, result.enrolment_url);
      await this._loadPortalAccounts(this._editingId);
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    } finally {
      this._portalBusy = false;
    }
  }

  /**
   * Shows the server's own link, or the raw token when the portal has no public_url configured.
   * Never a link assembled here: this browser is talking to the internal surface and cannot know
   * the portal's own address, and a guessed link looks usable, which is worse than none.
   * @param {string} label @param {string} token @param {string} [url]
   */
  _setPortalLink(label, token, url) {
    this._portalLink = url
      ? { label, url }
      : { label, url: token, note: this.t("clientList.portalNoPublicURLNote") };
    this._portalCopied = false;
  }

  async _copyPortalLink() {
    if (!this._portalLink) return;
    try {
      await navigator.clipboard.writeText(this._portalLink.url);
      this._portalCopied = true;
    } catch {
      this._portalCopied = false;
    }
  }

  _renderPortalAccountsSection() {
    return html`
      <div class="peart-drawer-section-head">${this.t("clientList.portalAccountsHeading")}</div>
      <p class="peart-field-help">${this.t("clientList.portalAccountsCaption")}</p>
      ${this._portalError ? this.formError(this._portalError) : ""}
      ${this._portalLink ? this._renderPortalLink() : ""}
      ${this._portalAccounts.length === 0
        ? html`<p class="peart-field-help">${this.t("clientList.portalAccountsEmpty")}</p>`
        : this._portalAccounts.map((a) => this._renderPortalAccountRow(a))}
      <div class="peart-portal-invite-row">
        <div class="peart-portal-account-fields">
          <input
            type="email" aria-label=${this.t("common.email")} placeholder=${this.t("common.email")}
            .value=${this._portalEmail}
            @input=${(/** @type {Event} */ e) => {
              this._portalEmail = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
          <input
            type="text" aria-label=${this.t("clientList.portalDisplayNameLabel")}
            placeholder=${this.t("clientList.portalDisplayNameLabel")}
            .value=${this._portalDisplayName}
            @input=${(/** @type {Event} */ e) => {
              this._portalDisplayName = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <button
          type="button" class="peart-button peart-button--secondary "
          ?disabled=${this._portalBusy}
          @click=${this._invitePortalAccount}
        >${this.t("clientList.portalInviteButton")}</button>
      </div>
    `;
  }

  /**
   * _portalRowState is the three realities one client account can be in, and the order of the two
   * questions is the contract rather than a matter of taste. deactivated_at is asked first because
   * an account whose access was withdrawn also reads is_active false: ask that column first and
   * every withdrawal is filed as "awaiting enrolment", which is the confusion this screen told the
   * administrator for as long as it decided everything from one boolean. user-list.js's own
   * _rowState asks the same two questions in the same order for the internal population.
   *
   * One row reads wrong here, knowingly. A client revoked before migration 0034, whose audit event
   * the retention window had already removed by the time that migration ran, carries deactivated_at
   * null and therefore shows as awaiting enrolment, without the restore button. The way back is
   * still open, because re-sending the link restores the access when it is redeemed, and revoking
   * the account again records the date, after which it reads correctly for good. That is the
   * admitted cost of recovering a fact nobody had stored, and it beats inventing a date.
   * @param {import("../api.js").PortalAccount} account
   */
  _portalRowState(account) {
    if (account.deactivated_at !== null) return "withdrawn";
    return account.is_active ? "active" : "awaiting";
  }

  /** @param {import("../api.js").PortalAccount} account */
  _portalStatusLabel(account) {
    switch (this._portalRowState(account)) {
      case "withdrawn":
        return this.t("clientList.portalRevoked");
      case "active":
        return this.t("clientList.portalActive");
      default:
        return this.t("clientList.portalAwaitingEnrolment");
    }
  }

  /** The name of the button that issues a fresh activation link. One action and one route, three
   * names, because what redeeming the link does depends on the state it is redeemed from:
   * CompletePortalEnrollment writes password_hash, is_active = 1 and deactivated_at = NULL whatever
   * the row held before (internal/store/account.go). From an active account that is a password
   * change, from one that never enrolled it is the first enrolment, and from one whose access was
   * withdrawn it is the way back in. Calling all three "re-send link" was true of none of them in
   * particular and hid the third, which is the one the administrator has to decide about.
   * @param {import("../api.js").PortalAccount} account */
  _portalReissueLabel(account) {
    switch (this._portalRowState(account)) {
      case "withdrawn":
        return this.t("clientList.portalReactivateButton");
      case "active":
        return this.t("clientList.portalResetPasswordButton");
      default:
        return this.t("clientList.portalResendInviteButton");
    }
  }

  /** @param {import("../api.js").PortalAccount} account */
  _renderPortalAccountRow(account) {
    const state = account.is_active ? "active" : "inactive";
    return html`
      <div class="peart-portal-account-row">
        <div class="peart-portal-account-text">
          <span class="peart-portal-account-identity">
            <span class="peart-status-dot peart-status-dot--${state}" aria-hidden="true"></span>
            ${account.display_name} &lt;${account.email}&gt;
          </span>
          <span class="peart-field-help">
            ${this._portalStatusLabel(account)}
            &middot;
            ${account.totp_enabled ? this.t("clientList.portalTotpOn") : this.t("clientList.portalTotpOff")}
            &middot;
            ${account.last_login_at
              ? this.t("clientList.portalLastLogin") + " " + new Date(account.last_login_at).toLocaleString()
              : this.t("clientList.portalNeverUsed")}
          </span>
        </div>
        <div class="peart-user-row-actions">
          ${this._portalRowState(account) === "awaiting" ? "" : html`
            <button
              type="button" class="peart-button peart-button--secondary"
              ?disabled=${this._portalBusy}
              @click=${() => this._setPortalAccountActive(account)}
            >${this._portalRowState(account) === "active"
              ? this.t("clientList.portalRevokeButton")
              : this.t("clientList.portalRestoreButton")}</button>
            <span class="peart-user-row-actions-sep" aria-hidden="true"></span>
          `}
          <button
            type="button" class="peart-button peart-button--secondary"
            ?disabled=${this._portalBusy}
            @click=${() => this._reissuePortalInvite(account)}
          >${this._portalReissueLabel(account)}</button>
          <span class="peart-user-row-actions-sep" aria-hidden="true"></span>
          <button
            type="button" class="peart-button peart-button--secondary peart-portal-account-remove"
            ?disabled=${this._portalBusy}
            @click=${() => this._removePortalAccount(account)}
          >${this.t("clientList.portalRemoveButton")}</button>
        </div>
      </div>
    `;
  }

  _renderPortalLink() {
    const link = this._portalLink;
    if (!link) return "";
    return html`
      <div class="peart-pending-link">
        <p><strong>${link.label}</strong></p>
        <p>${this.t("clientList.portalLinkShownOnce")}</p>
        ${link.note ? html`<p>${link.note}</p>` : ""}
        <input type="text" readonly .value=${link.url} @click=${(/** @type {Event} */ e) => {
          /** @type {HTMLInputElement} */ (e.target).select();
        }}>
        <div class="peart-pending-link-actions">
          <button class="peart-button peart-button--primary" type="button" @click=${this._copyPortalLink}>
            ${this._portalCopied ? this.t("clientList.portalCopied") : this.t("clientList.portalCopyButton")}
          </button>
          <button
            class="peart-button peart-button--secondary" type="button"
            @click=${() => { this._portalLink = null; }}
          >${this.t("common.dismiss")}</button>
        </div>
      </div>
    `;
  }

  _renderContactsSection() {
    return html`
      <div class="peart-drawer-section-head">${this.t("clientList.contactsHeading")}</div>
      <p class="peart-field-help">${this.t("clientList.authorizerCaption")}</p>
      ${this._contacts.map((contact, i) => this._renderContactRow(contact, i))}
      <button type="button" class="peart-button peart-button--secondary peart-contact-add" @click=${this._addContact}>
        ${this.t("clientList.addContactButton")}
      </button>
    `;
  }

  /** @param {import("../api.js").ClientContact} contact @param {number} index */
  _renderContactRow(contact, index) {
    return html`
      <div class="peart-contact-row">
        <div class="peart-contact-fields">
          <input
            type="text" required aria-label=${this.t("clientList.contactNameLabel")}
            placeholder=${this.t("clientList.contactNameLabel")}
            .value=${contact.name}
            @input=${(/** @type {InputEvent} */ e) => {
              this._patchContact(index, { name: /** @type {HTMLInputElement} */ (e.target).value });
            }}
          >
          <input
            type="text" aria-label=${this.t("clientList.contactRoleLabel")}
            placeholder=${this.t("clientList.contactRoleLabel")}
            .value=${contact.role ?? ""}
            @input=${(/** @type {InputEvent} */ e) => {
              this._patchContact(index, { role: /** @type {HTMLInputElement} */ (e.target).value });
            }}
          >
          <input
            type="email" aria-label=${this.t("clientList.contactEmailLabel")}
            placeholder=${this.t("clientList.contactEmailLabel")}
            .value=${contact.email ?? ""}
            @input=${(/** @type {InputEvent} */ e) => {
              this._patchContact(index, { email: /** @type {HTMLInputElement} */ (e.target).value });
            }}
          >
          <input
            type="text" aria-label=${this.t("clientList.contactPhoneLabel")}
            placeholder=${this.t("clientList.contactPhoneLabel")}
            .value=${contact.phone ?? ""}
            @input=${(/** @type {InputEvent} */ e) => {
              this._patchContact(index, { phone: /** @type {HTMLInputElement} */ (e.target).value });
            }}
          >
        </div>
        <div class="peart-contact-side">
          <label class="peart-inline-checkbox">
            <input
              type="checkbox" .checked=${!!contact.is_authorizer}
              @change=${(/** @type {Event} */ e) => {
                this._patchContact(index, { is_authorizer: /** @type {HTMLInputElement} */ (e.target).checked });
              }}
            >
            ${this.t("clientList.authorizerLabel")}
          </label>
          <button
            type="button" class="peart-button peart-button--secondary peart-contact-remove"
            @click=${() => this._removeContact(index)}
          >
            ${this.t("clientList.removeContactButton")}
          </button>
        </div>
      </div>
    `;
  }
}
customElements.define("peart-client-list", PeartClientList);

/** normalizeContact converts an in-progress contact row (email/phone as "" for "not entered yet",
 * this element's own editing convenience) into ClientContactInput's own shape: an empty string is
 * not a value, so it goes over the wire as null, the same way ClientContact schema's own [string,
 * "null"] type expects a contact with no email to say so.
 * @param {import("../api.js").ClientContact} c
 * @returns {import("../api.js").ClientContact}
 */
function normalizeContact(c) {
  return {
    name: c.name,
    role: c.role ?? "",
    email: c.email || null,
    phone: c.phone || null,
    is_authorizer: !!c.is_authorizer,
  };
}
