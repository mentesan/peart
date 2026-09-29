// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { classLabels, severityLabels } from "../labels.js";
import { renderLibraryItemFields } from "./library-item-fields.js";
import "./list-state.js";

/**
 * PeartLibraryList is task 11.4's own "biblioteca de achados": GET/POST /library/items and
 * PATCH /library/items/{id} have existed, tested, since task 9.13 -- editing an item never touches
 * a finding already created from it, ADR 0006, content copied at creation time and never referenced
 * afterwards -- but nothing anywhere called any of them. Unlike report profiles and frameworks, every
 * route here is Authenticated(), not AdminOnly(): the library exists to solve a pentester's own daily
 * friction (docs/prd.md section 9), so no admin gate is needed for either the create form or the
 * per-item edit form this element renders.
 *
 * Mappings (framework test case linkage) are deliberately not exposed here: nothing in this
 * codebase's own interface lets a caller browse a framework's test cases to pick from yet (task 11.3
 * only lists frameworks themselves), so a mappings field here would have no real picker behind it --
 * an abstraction for a second case that does not exist, which CLAUDE.md's own protocol refuses.
 *
 * Task 14.6 removes this element's own `<h2>` heading: `web/library.html` now shows the same text
 * condensed into the page's own header, alongside "PEART".
 *
 * Task REDESIGN-LIBRARY brings this screen to the house pattern REDESIGN-USERS established
 * (user-list.js) and CLIENTS-REDESIGN (client-list.js) already followed: the always-open inline
 * create form and the in-place edit row both go, replaced by a card table as the primary content and
 * a single `.peart-drawer` for both create and edit -- `_editingId` empty means create, set means
 * edit, the same one-flag switch client-list.js's own drawer already uses. The field markup itself
 * moves to library-item-fields.js's shared renderLibraryItemFields, so this drawer and
 * peart-library-item-dialog.js's own "add from finding" dialog render the identical ten fields
 * rather than two forms that can drift.
 *
 * Task LIBRARY-DRAWER-WIDTH widens this drawer to `.peart-drawer--wide` (56rem, the settings
 * drawer's own width, not `.peart-drawer--finding`'s 72rem -- components.css's own comment on that
 * modifier is explicit that it exists for the finding editor's density, "não um formulário com uma
 * dúzia de campos," which is exactly what this one is) and lays its own fields out two columns wide
 * (`.peart-form-2col`, reused as-is): title/class/severity/tags share a row two at a time, every
 * textarea spans the full width via library-item-fields.js's own peart-field--long mark, made to
 * mean something only inside `.peart-library-drawer-fields` (components.css) -- a scope
 * peart-library-item-dialog.js never carries, so its own already-`.peart-form-2col` layout is
 * unaffected by fields that now happen to be marked long right next to the ones it renders too.
 *
 * Task LIBRARY-ITEM-DELETE adds "Excluir" to the edit drawer's own footer -- edit mode only
 * (`isEdit`), never the create drawer, and never the card in the list itself: the footer of an
 * already-open drawer is a deliberate destination a caller reaches only after choosing to edit a
 * specific item, not a click a stray tap on a card row could trigger by accident. Confirms with
 * window.confirm, then closes the drawer and reloads the list, the same shape client-list.js's own
 * _delete and methodology-list.js's own _delete already use. No "in use" refusal to handle: unlike
 * those two, store.DeleteLibraryItem has none -- migrations/0001's own CASCADE (tags, mappings) and
 * SET NULL (a finding's own library_item_id) already make the delete safe by schema alone.
 */
export class PeartLibraryList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _editingId: { state: true },
    _title: { state: true },
    _class: { state: true },
    _severity: { state: true },
    _executiveSummary: { state: true },
    _technicalDescription: { state: true },
    _recommendation: { state: true },
    _referencesNote: { state: true },
    _defenseNote: { state: true },
    _exploitationSteps: { state: true },
    _tags: { state: true },
    _saving: { state: true },
    _formError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").LibraryItem>} */
    this._items = [];
    // "" means the drawer is either closed or in create mode; an item id means it is editing that
    // item -- client-list.js's own _editingId convention.
    this._editingId = "";
    this._title = "";
    /** @type {import("../api.js").FindingClass} */
    this._class = "vulnerability";
    /** @type {import("../api.js").Severity} */
    this._severity = "medium";
    this._executiveSummary = "";
    this._technicalDescription = "";
    this._recommendation = "";
    this._referencesNote = "";
    this._defenseNote = "";
    this._exploitationSteps = "";
    this._tags = "";
    this._saving = false;
    this._formError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.searchLibraryItems());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {string} tagsField @returns {string[]} */
  _parseTags(tagsField) {
    return tagsField
      .split(",")
      .map((t) => t.trim())
      .filter((t) => t !== "");
  }

  /** @returns {HTMLDialogElement | null} */
  _drawer() {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-drawer"));
  }

  /** Resets the form to a blank item and opens the drawer in create mode. A stale error from a
   * previous attempt belongs to that attempt, not this one. */
  _openCreateDrawer() {
    this._editingId = "";
    this._title = "";
    this._class = "vulnerability";
    this._severity = "medium";
    this._executiveSummary = "";
    this._technicalDescription = "";
    this._recommendation = "";
    this._referencesNote = "";
    this._defenseNote = "";
    this._exploitationSteps = "";
    this._tags = "";
    this._formError = "";
    this._drawer()?.showModal();
  }

  /** Opens the drawer in edit mode for item, pre-filled from it.
   * @param {import("../api.js").LibraryItem} item */
  _openEditDrawer(item) {
    this._editingId = item.id;
    this._title = item.title;
    this._class = /** @type {import("../api.js").FindingClass} */ (item.class ?? "vulnerability");
    this._severity = item.severity;
    this._executiveSummary = item.executive_summary ?? "";
    this._technicalDescription = item.technical_description ?? "";
    this._recommendation = item.recommendation ?? "";
    this._referencesNote = item.references_note ?? "";
    this._defenseNote = item.defense_note ?? "";
    this._exploitationSteps = item.exploitation_steps ?? "";
    this._tags = (item.tags ?? []).join(", ");
    this._formError = "";
    this._drawer()?.showModal();
  }

  _closeDrawer() {
    this._drawer()?.close();
  }

  /** @returns {import("../api.js").LibraryItemInput} */
  _buildInput() {
    return {
      title: this._title, class: this._class, severity: this._severity,
      executive_summary: this._executiveSummary || undefined,
      technical_description: this._technicalDescription || undefined,
      recommendation: this._recommendation || undefined,
      references_note: this._referencesNote || undefined,
      defense_note: this._defenseNote || undefined,
      exploitation_steps: this._exploitationSteps || undefined,
      tags: this._parseTags(this._tags),
    };
  }

  /** Deletes itemId, confirming first: a real, irreversible action, the same window.confirm gate
   * client-list.js's own _delete and methodology-list.js's own _delete already use. No "in use"
   * check to report -- store.DeleteLibraryItem has none, migrations/0001's own CASCADE and SET NULL
   * already make the delete safe by schema -- so the only failure worth a message here is a genuine
   * request error, surfaced the same way every other row action in this codebase already does.
   * @param {string} itemId */
  async _delete(itemId) {
    if (!window.confirm(this.t("library.deleteConfirm"))) return;
    try {
      await api.deleteLibraryItem(itemId);
      await this._load();
      this._closeDrawer();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {SubmitEvent} event */
  async _submitForm(event) {
    event.preventDefault();
    this._formError = "";
    this._saving = true;
    try {
      if (this._editingId) {
        await api.updateLibraryItem(this._editingId, this._buildInput());
        this.notify(this.t("common.savedToast"));
      } else {
        await api.createLibraryItem(this._buildInput());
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

  render() {
    return html`
      <div class="peart-list-toolbar">
        <button class="peart-button peart-button--primary" type="button" @click=${this._openCreateDrawer}>
          ${this.t("library.addItemButton")}
        </button>
      </div>
      ${this._renderDrawer()}
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("library.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("library.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("library.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderTable() {
    const classes = classLabels();
    const severities = severityLabels();
    return html`
      <table class="peart-table peart-table--card">
        <thead>
          <tr>
            <th>${this.t("field.title")}</th>
            <th>${this.t("field.class")}</th>
            <th>${this.t("field.severity")}</th>
            <th>${this.t("library.usageCountLabel")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (item) => html`
              <tr>
                <td>${item.title}</td>
                <td>${classes[item.class ?? ""] ?? item.class}</td>
                <td>${severities[item.severity]}</td>
                <td class="peart-num">${item.usage_count}</td>
                <td>
                  <button class="peart-button peart-button--secondary" type="button" @click=${() => this._openEditDrawer(item)}>
                    ${this.t("library.editButton")}
                  </button>
                </td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }

  _renderDrawer() {
    const isEdit = this._editingId !== "";
    return html`
      <dialog class="peart-drawer peart-drawer--wide" aria-labelledby="library-drawer-title">
        <header class="peart-drawer-head">
          <h2 id="library-drawer-title">
            ${isEdit ? this.t("library.editHeading") : this.t("library.createHeading")}
          </h2>
          <button class="peart-drawer-close" type="button" aria-label=${this.t("common.close")} @click=${this._closeDrawer}>
            &times;
          </button>
        </header>
        <form class="peart-drawer-form" @submit=${this._submitForm}>
          <div class="peart-drawer-body">
            <div class="peart-form-2col peart-library-drawer-fields">
              ${this.formError(this._formError, "peart-field--wide")}
              ${renderLibraryItemFields(
                {
                  title: this._title, klass: this._class, severity: this._severity, tags: this._tags,
                  executiveSummary: this._executiveSummary, technicalDescription: this._technicalDescription,
                  recommendation: this._recommendation, referencesNote: this._referencesNote,
                  defenseNote: this._defenseNote, exploitationSteps: this._exploitationSteps,
                },
                {
                  idPrefix: "library-drawer", autofocusTitle: true,
                  onTitle: (v) => { this._title = v; },
                  onClass: (v) => { this._class = /** @type {import("../api.js").FindingClass} */ (v); },
                  onSeverity: (v) => { this._severity = /** @type {import("../api.js").Severity} */ (v); },
                  onTags: (v) => { this._tags = v; },
                  onExecutiveSummary: (v) => { this._executiveSummary = v; },
                  onTechnicalDescription: (v) => { this._technicalDescription = v; },
                  onRecommendation: (v) => { this._recommendation = v; },
                  onReferencesNote: (v) => { this._referencesNote = v; },
                  onDefenseNote: (v) => { this._defenseNote = v; },
                  onExploitationSteps: (v) => { this._exploitationSteps = v; },
                },
              )}
            </div>
          </div>
          <footer class="peart-drawer-foot">
            ${isEdit
              ? html`
                  <button
                    class="peart-button peart-button--danger" type="button"
                    @click=${() => this._delete(this._editingId)}
                  >
                    ${this.t("library.deleteButton")}
                  </button>
                `
              : ""}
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
}
customElements.define("peart-library-list", PeartLibraryList);
