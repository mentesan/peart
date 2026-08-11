// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/**
 * PeartEngagementPanel is task 9.21's own "painel lista as páginas que já existem": findings.html
 * and coverage.html both need an `?engagement=` id (findings-list.js's own doc comment -- this
 * surface has no client-side router, ADR 0014, to pass one any other way), and nothing anywhere
 * lists engagements to link to one from. This is that list, the internal surface's own counterpart
 * to web/portal/js/components/engagement-list.js, reusing that file's own loading/empty catalogue
 * keys (engagementList.loading, engagementList.empty): the same words describe the same situation
 * on either surface.
 *
 * It renders its own heading, unlike findings-list.js: that page has a fixed, single purpose its
 * static HTML already names in a hardcoded <h2>, but index.html now serves two entirely different
 * screens (the first-boot setup form, task 9.20, or this panel), so neither one can hardcode a
 * heading the static shell would show unconditionally.
 *
 * Task 10.1 adds the other half of "criar um engajamento pela interface": POST /engagements is
 * AdminOnly(), same as POST /clients, so this element fetches its own session (the same
 * self-gating pattern PeartClientList uses) to decide whether to render the create form at all,
 * and loads the client list POST /engagements' own client_id needs a picker for. A pentester
 * session still sees the same list this always rendered, unchanged.
 *
 * Task 11.2 adds the "responsável" (lead) field EngagementInput.lead_user_id already accepted with
 * no picker anywhere to set it from, on creation and afterwards: GET /users is AdminOnly() too, so
 * the lead picker loads alongside the client picker, behind the same _isAdmin gate, and a pentester
 * session sees the lead already assigned (or "—") as plain text, never an editable control.
 */
export class PeartEngagementPanel extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _isAdmin: { state: true },
    _clients: { state: true },
    _users: { state: true },
    _clientId: { state: true },
    _title: { state: true },
    _leadUserId: { state: true },
    _creating: { state: true },
    _createError: { state: true },
    _leadUpdateError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Engagement>} */
    this._items = [];
    this._isAdmin = false;
    /** @type {Array<import("../api.js").Client>} */
    this._clients = [];
    /** @type {Array<import("../api.js").User>} */
    this._users = [];
    this._clientId = "";
    this._title = "";
    this._leadUserId = "";
    this._creating = false;
    this._createError = "";
    this._leadUpdateError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
      if (this._isAdmin) {
        this._clients = await api.collectAllPages(api.listClients());
        this._clientId = this._clients[0]?.id ?? "";
        this._users = await api.collectAllPages(api.listUsers());
      }
    } catch {
      // No session at all: PeartHeaderIdentity's own guard is what redirects to /login.html: this
      // element just leaves the create form hidden, the same as a pentester session would.
    }
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listEngagements());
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
      await api.createEngagement({
        client_id: this._clientId, title: this._title, lead_user_id: this._leadUserId || undefined,
      });
      this._title = "";
      this._leadUserId = "";
      await this._load();
    } catch (err) {
      this._createError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._creating = false;
    }
  }

  // engagementPatch's own JSON decoding cannot tell "lead_user_id": null apart from the field being
  // absent (the same ambiguity source_ips works around with an explicit SourceIPsSet flag, not
  // applied to this field) -- a request only ever reassigns to a real user, never clears one.
  /** @param {string} engagementId @param {string} leadUserId */
  async _changeLead(engagementId, leadUserId) {
    if (!leadUserId) return;
    this._leadUpdateError = "";
    try {
      await api.updateEngagement(engagementId, { lead_user_id: leadUserId });
      await this._load();
    } catch (err) {
      this._leadUpdateError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    }
  }

  /** @param {?string} userId */
  _userDisplayName(userId) {
    if (!userId) return "—";
    return this._users.find((u) => u.id === userId)?.display_name ?? "—";
  }

  render() {
    return html`
      <h2>${this.t("panel.heading")}</h2>
      ${this._isAdmin ? this._renderCreateForm() : ""}
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("engagementList.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("engagementList.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("engagementList.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderCreateForm() {
    if (this._clients.length === 0) {
      return html`<p>${this.t("panel.createEngagementNoClients")}</p>`;
    }
    return html`
      <form @submit=${this._submitCreate}>
        <h3>${this.t("panel.createEngagementHeading")}</h3>
        ${this._createError ? html`<p class="peart-setup-error">${this._createError}</p>` : ""}
        <div class="peart-field">
          <label for="engagement-client">${this.t("panel.clientLabel")}</label>
          <select
            id="engagement-client" name="client_id" required
            @change=${(/** @type {Event} */ e) => { this._clientId = /** @type {HTMLSelectElement} */ (e.target).value; }}
          >
            ${this._clients.map(
              (c) => html`<option value=${c.id} ?selected=${c.id === this._clientId}>${c.display_name}</option>`,
            )}
          </select>
        </div>
        <div class="peart-field">
          <label for="engagement-title">${this.t("field.title")}</label>
          <input
            id="engagement-title" name="title" type="text" required
            .value=${this._title}
            @input=${(/** @type {InputEvent} */ e) => { this._title = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="engagement-lead">${this.t("panel.leadLabel")}</label>
          <select
            id="engagement-lead" name="lead_user_id"
            @change=${(/** @type {Event} */ e) => { this._leadUserId = /** @type {HTMLSelectElement} */ (e.target).value; }}
          >
            <option value="" ?selected=${this._leadUserId === ""}>${this.t("panel.leadUnassigned")}</option>
            ${this._users.map(
              (u) => html`<option value=${u.id} ?selected=${u.id === this._leadUserId}>${u.display_name}</option>`,
            )}
          </select>
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
          ${this.t("panel.createEngagementButton")}
        </button>
      </form>
    `;
  }

  /** @param {import("../api.js").User} u @param {?string} selectedId */
  _renderLeadOption(u, selectedId) {
    return html`<option value=${u.id} ?selected=${u.id === selectedId}>${u.display_name}</option>`;
  }

  _renderTable() {
    return html`
      ${this._leadUpdateError ? html`<p class="peart-setup-error">${this._leadUpdateError}</p>` : ""}
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("common.id")}</th>
            <th>${this.t("field.title")}</th>
            <th>${this.t("common.status")}</th>
            <th>${this.t("panel.leadLabel")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (e) => html`
              <tr>
                <td>${e.code}</td>
                <td>${e.title}</td>
                <td>${e.status}</td>
                <td>
                  ${this._isAdmin
                    ? html`
                        <select
                          aria-label=${this.t("panel.leadLabel")}
                          @change=${(/** @type {Event} */ ev) =>
                            this._changeLead(e.id, /** @type {HTMLSelectElement} */ (ev.target).value)}
                        >
                          ${!e.lead_user_id
                            ? html`<option value="" selected>${this.t("panel.leadUnassigned")}</option>`
                            : ""}
                          ${this._users.map((u) => this._renderLeadOption(u, e.lead_user_id))}
                        </select>
                      `
                    : this._userDisplayName(e.lead_user_id)}
                </td>
                <td>
                  <a href="/findings.html?engagement=${encodeURIComponent(e.id)}">${this.t("common.findings")}</a>
                  ·
                  <a href="/coverage.html?engagement=${encodeURIComponent(e.id)}">${this.t("panel.coverageLink")}</a>
                </td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }
}
customElements.define("peart-engagement-panel", PeartEngagementPanel);
