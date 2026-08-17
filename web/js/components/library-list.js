// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { classLabels, severityLabels } from "../labels.js";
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
 */
export class PeartLibraryList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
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
    _creating: { state: true },
    _createError: { state: true },
    _editingId: { state: true },
    _editSaving: { state: true },
    _editError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").LibraryItem>} */
    this._items = [];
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
    this._creating = false;
    this._createError = "";
    this._editingId = "";
    this._editSaving = false;
    this._editError = "";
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

  /** @param {SubmitEvent} event */
  async _submitCreate(event) {
    event.preventDefault();
    this._createError = "";
    this._creating = true;
    try {
      await api.createLibraryItem({
        title: this._title, class: this._class, severity: this._severity,
        executive_summary: this._executiveSummary || undefined,
        technical_description: this._technicalDescription || undefined,
        recommendation: this._recommendation || undefined,
        references_note: this._referencesNote || undefined,
        defense_note: this._defenseNote || undefined,
        exploitation_steps: this._exploitationSteps || undefined,
        tags: this._parseTags(this._tags),
      });
      this._title = "";
      this._executiveSummary = "";
      this._technicalDescription = "";
      this._recommendation = "";
      this._referencesNote = "";
      this._defenseNote = "";
      this._exploitationSteps = "";
      this._tags = "";
      await this._load();
    } catch (err) {
      this._createError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creating = false;
    }
  }

  /** @param {import("../api.js").LibraryItem} item */
  _startEdit(item) {
    this._editingId = item.id;
    this._editError = "";
  }

  /** @param {SubmitEvent} event @param {import("../api.js").LibraryItem} item */
  async _submitEdit(event, item) {
    event.preventDefault();
    const form = /** @type {HTMLFormElement} */ (event.target);
    const data = new FormData(form);
    this._editError = "";
    this._editSaving = true;
    try {
      await api.updateLibraryItem(item.id, {
        title: /** @type {string} */ (data.get("title")),
        class: /** @type {import("../api.js").FindingClass} */ (data.get("class")),
        severity: /** @type {import("../api.js").Severity} */ (data.get("severity")),
        executive_summary: /** @type {string} */ (data.get("executive_summary")) || undefined,
        technical_description: /** @type {string} */ (data.get("technical_description")) || undefined,
        recommendation: /** @type {string} */ (data.get("recommendation")) || undefined,
        references_note: /** @type {string} */ (data.get("references_note")) || undefined,
        defense_note: /** @type {string} */ (data.get("defense_note")) || undefined,
        exploitation_steps: /** @type {string} */ (data.get("exploitation_steps")) || undefined,
        tags: this._parseTags(/** @type {string} */ (data.get("tags")) ?? ""),
      });
      this._editingId = "";
      await this._load();
    } catch (err) {
      this._editError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._editSaving = false;
    }
  }

  render() {
    return html`
      ${this._renderCreateForm()}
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

  _renderCreateForm() {
    const classes = classLabels();
    const severities = severityLabels();
    return html`
      <form class="peart-finding-form peart-form-2col" @submit=${this._submitCreate}>
        <h3 class="peart-field--wide">${this.t("library.createHeading")}</h3>
        ${this._createError ? html`<p class="peart-setup-error peart-field--wide">${this._createError}</p>` : ""}
        <div class="peart-field">
          <label for="library-title">${this.t("field.title")}</label>
          <input
            id="library-title" name="title" type="text" required
            .value=${this._title}
            @input=${(/** @type {InputEvent} */ e) => { this._title = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="library-class">${this.t("field.class")}</label>
          <select
            id="library-class" name="class"
            @change=${(/** @type {Event} */ e) => { this._class = /** @type {HTMLSelectElement} */ (e.target).value; }}
          >
            ${Object.entries(classes).map(([value, label]) => html`
              <option value=${value} ?selected=${value === this._class}>${label}</option>
            `)}
          </select>
        </div>
        <div class="peart-field">
          <label for="library-severity">${this.t("field.severity")}</label>
          <select
            id="library-severity" name="severity"
            @change=${(/** @type {Event} */ e) => {
              this._severity = /** @type {HTMLSelectElement} */ (e.target).value;
            }}
          >
            ${Object.entries(severities).map(([value, label]) => html`
              <option value=${value} ?selected=${value === this._severity}>${label}</option>
            `)}
          </select>
        </div>
        <div class="peart-field">
          <label for="library-tags">${this.t("library.tagsLabel")}</label>
          <input
            id="library-tags" name="tags" type="text"
            .value=${this._tags}
            @input=${(/** @type {InputEvent} */ e) => { this._tags = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="library-executive-summary">${this.t("field.executiveSummary")}</label>
          <textarea
            id="library-executive-summary" name="executive_summary"
            .value=${this._executiveSummary}
            @input=${(/** @type {InputEvent} */ e) => {
              this._executiveSummary = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </div>
        <div class="peart-field">
          <label for="library-technical-description">${this.t("field.technicalDescription")}</label>
          <textarea
            id="library-technical-description" name="technical_description"
            .value=${this._technicalDescription}
            @input=${(/** @type {InputEvent} */ e) => {
              this._technicalDescription = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </div>
        <div class="peart-field">
          <label for="library-recommendation">${this.t("field.recommendation")}</label>
          <textarea
            id="library-recommendation" name="recommendation"
            .value=${this._recommendation}
            @input=${(/** @type {InputEvent} */ e) => {
              this._recommendation = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </div>
        <div class="peart-field">
          <label for="library-references-note">${this.t("field.referencesNote")}</label>
          <textarea
            id="library-references-note" name="references_note"
            .value=${this._referencesNote}
            @input=${(/** @type {InputEvent} */ e) => {
              this._referencesNote = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </div>
        <div class="peart-field">
          <label for="library-defense-note">${this.t("field.defenseNote")}</label>
          <textarea
            id="library-defense-note" name="defense_note"
            .value=${this._defenseNote}
            @input=${(/** @type {InputEvent} */ e) => {
              this._defenseNote = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </div>
        <div class="peart-field">
          <label for="library-exploitation-steps">${this.t("field.exploitationSteps")}</label>
          <textarea
            id="library-exploitation-steps" name="exploitation_steps"
            .value=${this._exploitationSteps}
            @input=${(/** @type {InputEvent} */ e) => {
              this._exploitationSteps = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </div>
        <div class="peart-field--wide">
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
            ${this.t("library.createButton")}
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
            <th>${this.t("field.title")}</th>
            <th>${this.t("field.class")}</th>
            <th>${this.t("field.severity")}</th>
            <th>${this.t("library.usageCountLabel")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map((item) => this._renderItemRows(item))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").LibraryItem} item */
  _renderItemRows(item) {
    const classes = classLabels();
    const severities = severityLabels();
    return html`
      <tr>
        <td>${item.title}</td>
        <td>${classes[item.class ?? ""] ?? item.class}</td>
        <td>${severities[item.severity]}</td>
        <td>${item.usage_count}</td>
        <td>
          <button class="peart-button peart-button--secondary" type="button" @click=${() => this._startEdit(item)}>
            ${this.t("library.editButton")}
          </button>
        </td>
      </tr>
      ${this._editingId === item.id ? this._renderEditRow(item) : ""}
    `;
  }

  /** @param {import("../api.js").LibraryItem} item */
  _renderEditRow(item) {
    const classes = classLabels();
    const severities = severityLabels();
    return html`
      <tr>
        <td colspan="5">
          <form class="peart-finding-form" @submit=${(/** @type {SubmitEvent} */ ev) => this._submitEdit(ev, item)}>
            ${this._editError ? html`<p class="peart-setup-error peart-field--wide">${this._editError}</p>` : ""}
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.title")}</label>
              <input name="title" type="text" required .value=${item.title}>
            </div>
            <div class="peart-field">
              <label>${this.t("field.class")}</label>
              <select name="class">
                ${Object.entries(classes).map(([value, label]) => html`
                  <option value=${value} ?selected=${value === item.class}>${label}</option>
                `)}
              </select>
            </div>
            <div class="peart-field">
              <label>${this.t("field.severity")}</label>
              <select name="severity">
                ${Object.entries(severities).map(([value, label]) => html`
                  <option value=${value} ?selected=${value === item.severity}>${label}</option>
                `)}
              </select>
            </div>
            <div class="peart-field">
              <label>${this.t("library.tagsLabel")}</label>
              <input name="tags" type="text" .value=${(item.tags ?? []).join(", ")}>
            </div>
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.executiveSummary")}</label>
              <textarea name="executive_summary" .value=${item.executive_summary ?? ""}></textarea>
            </div>
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.technicalDescription")}</label>
              <textarea name="technical_description" .value=${item.technical_description ?? ""}></textarea>
            </div>
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.recommendation")}</label>
              <textarea name="recommendation" .value=${item.recommendation ?? ""}></textarea>
            </div>
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.referencesNote")}</label>
              <textarea name="references_note" .value=${item.references_note ?? ""}></textarea>
            </div>
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.defenseNote")}</label>
              <textarea name="defense_note" .value=${item.defense_note ?? ""}></textarea>
            </div>
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.exploitationSteps")}</label>
              <textarea name="exploitation_steps" .value=${item.exploitation_steps ?? ""}></textarea>
            </div>
            <div class="peart-field--wide">
              <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._editSaving}>
                ${this.t("common.save")}
              </button>
              <button
                class="peart-button peart-button--secondary" type="button"
                @click=${() => { this._editingId = ""; }}
              >
                ${this.t("common.dismiss")}
              </button>
            </div>
          </form>
        </td>
      </tr>
    `;
  }
}
customElements.define("peart-library-list", PeartLibraryList);
