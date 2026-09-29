// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { renderLibraryItemFields } from "./library-item-fields.js";

/**
 * PeartLibraryItemDialog is a native <dialog> a caller opens with `open(prefill)`, pre-filled from
 * whatever finding fields are in scope at the time -- library-list.js's own create drawer always
 * starts blank, but this is for the opposite direction: "this finding would make a good reusable
 * template," decided while looking at a real one. Reported directly ("criar um
 * item de biblioteca à partir de um achado em qualquer estado, inclusive que esteja sendo editado"),
 * so this mounts identically in finding-create.js's own pre-submit form, finding-editor.js's editing
 * form, and finding-editor.js's read-only view -- the three places a finding's own fields live in
 * three different pieces of component state, none of which share a single object shape with the
 * other two. Callers normalize whatever they have into this dialog's own prefill shape (the same
 * field names LibraryItemInput already uses) rather than this dialog knowing about three different
 * source shapes itself.
 *
 * Submitting calls api.createLibraryItem directly, right here, independent of whatever finding the
 * prefill came from: CLAUDE.md invariant 11 ("Biblioteca é copiada, nunca referenciada") already
 * means a finding's own fields are copied *into* a library item at creation time in the reverse
 * direction (CreateFindingFromLibraryItem, ADR 0006); this is the same one-shot copy semantics run
 * backwards. Nothing here holds a reference back to the finding it was opened from, so the created
 * library item is unaffected by the source finding being edited further, or cancelled, afterwards --
 * exactly the guarantee asked for ("mesmo que o achado sendo criado seja cancelado ou alterado, deve
 * funcionar a adição do item à biblioteca").
 *
 * Evidence is deliberately not part of this dialog: library items have no capacity to store an
 * image at all today (evidence is always encrypted per-engagement, and a library item is global,
 * with no engagement of its own) -- a real capability, not a UI gap, and out of scope here.
 *
 * Task REDESIGN-LIBRARY converges this dialog's own ten fields with library-list.js's own
 * create/edit drawer onto library-item-fields.js's shared renderLibraryItemFields, rather than the
 * two forms drifting a third time. Every field id here (library-dialog-*) is unchanged by that
 * extraction -- internal/webtest's own selectors depend on them.
 *
 * @element peart-library-item-dialog
 * @fires peart-library-item-created
 */
export class PeartLibraryItemDialog extends BaseElement {
  static properties = {
    _status: { state: true },
    _title: { state: true },
    _class: { state: true },
    _severity: { state: true },
    _tags: { state: true },
    _executiveSummary: { state: true },
    _technicalDescription: { state: true },
    _recommendation: { state: true },
    _referencesNote: { state: true },
    _defenseNote: { state: true },
    _exploitationSteps: { state: true },
    _saving: { state: true },
    _error: { state: true },
  };

  constructor() {
    super();
    this._resetForm();
  }

  _resetForm() {
    this._status = "form";
    this._title = "";
    /** @type {import("../api.js").FindingClass} */
    this._class = "vulnerability";
    /** @type {import("../api.js").Severity} */
    this._severity = "medium";
    this._tags = "";
    this._executiveSummary = "";
    this._technicalDescription = "";
    this._recommendation = "";
    this._referencesNote = "";
    this._defenseNote = "";
    this._exploitationSteps = "";
    this._saving = false;
    this._error = "";
  }

  /** Opens the dialog pre-filled from source, whose keys match LibraryItemInput's own field names
   * (title, class, severity, executive_summary, technical_description, recommendation,
   * references_note, defense_note, exploitation_steps) -- a Finding, a finding-editor.js `_form`,
   * and finding-create.js's own draft state (mapped to this shape by the caller) all satisfy it
   * identically, so this method never needs to know which of the three it was called from.
   * @param {Partial<import("../api.js").LibraryItemInput>} source */
  async open(source) {
    this._resetForm();
    this._title = source.title ?? "";
    this._class = /** @type {import("../api.js").FindingClass} */ (source.class ?? "vulnerability");
    this._severity = /** @type {import("../api.js").Severity} */ (source.severity ?? "medium");
    this._executiveSummary = source.executive_summary ?? "";
    this._technicalDescription = source.technical_description ?? "";
    this._recommendation = source.recommendation ?? "";
    this._referencesNote = source.references_note ?? "";
    this._defenseNote = source.defense_note ?? "";
    this._exploitationSteps = source.exploitation_steps ?? "";
    // Fields must actually be in the DOM (the dialog's own inputs read .value=${this._title} etc.)
    // before showModal opens it, or the pentester would see last time's values flash briefly.
    await this.updateComplete;
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-library-item-dialog");
    dialog?.showModal();
  }

  _close() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-library-item-dialog");
    dialog?.close();
  }

  /** @param {string} tagsField @returns {string[]} */
  _parseTags(tagsField) {
    return tagsField
      .split(",")
      .map((t) => t.trim())
      .filter((t) => t !== "");
  }

  /** @param {SubmitEvent} event */
  async _submit(event) {
    event.preventDefault();
    this._error = "";
    this._saving = true;
    try {
      const item = await api.createLibraryItem({
        title: this._title,
        class: this._class,
        severity: this._severity,
        executive_summary: this._executiveSummary || undefined,
        technical_description: this._technicalDescription || undefined,
        recommendation: this._recommendation || undefined,
        references_note: this._referencesNote || undefined,
        defense_note: this._defenseNote || undefined,
        exploitation_steps: this._exploitationSteps || undefined,
        tags: this._parseTags(this._tags),
      });
      this._status = "success";
      this.dispatchEvent(new CustomEvent("peart-library-item-created", { bubbles: true, composed: true, detail: { item } }));
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._saving = false;
    }
  }

  render() {
    return html`
      <dialog class="peart-library-item-dialog">
        <h3>${this.t("library.addFromFindingHeading")}</h3>
        ${this._status === "success"
          ? html`
              <p class="peart-library-item-dialog-success">${this.t("library.addFromFindingSuccess")}</p>
              <button type="button" class="peart-button peart-button--secondary" @click=${this._close}>
                ${this.t("common.close")}
              </button>
            `
          : html`
              <form class="peart-finding-form peart-form-2col" @submit=${this._submit}>
                ${this.formError(this._error, "peart-field--wide")}
                ${renderLibraryItemFields(
                  {
                    title: this._title, klass: this._class, severity: this._severity, tags: this._tags,
                    executiveSummary: this._executiveSummary, technicalDescription: this._technicalDescription,
                    recommendation: this._recommendation, referencesNote: this._referencesNote,
                    defenseNote: this._defenseNote, exploitationSteps: this._exploitationSteps,
                  },
                  {
                    idPrefix: "library-dialog",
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
                <div class="peart-field--wide peart-library-item-dialog-actions">
                  <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._saving}>
                    ${this._saving ? this.t("common.saving") : this.t("library.createButton")}
                  </button>
                  <button type="button" class="peart-button peart-button--secondary" @click=${this._close}>
                    ${this.t("common.dismiss")}
                  </button>
                </div>
              </form>
            `}
      </dialog>
    `;
  }
}
customElements.define("peart-library-item-dialog", PeartLibraryItemDialog);
