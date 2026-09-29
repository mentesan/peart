// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { fieldLabels, classLabels, severityLabels } from "../labels.js";
import { t } from "../i18n.js";

/**
 * renderLibraryItemFields is LibraryItemInput's own field markup (task REDESIGN-LIBRARY item 4),
 * shared by peart-library-list's own create/edit drawer (library-list.js) and
 * peart-library-item-dialog's own "add to library from a finding" dialog (library-item-dialog.js):
 * the two had the same ten fields written out twice, one drift away from disagreeing (the same
 * problem finding-rail.js's own doc comment names for the finding rail, "mirrored markup drifts; a
 * shared function cannot"). Nothing here holds state or calls an endpoint -- every value arrives
 * through model and every edit leaves through actions, so both hosts keep their own state, their
 * own validation, and their own submit handler unchanged.
 *
 * idPrefix keeps each host's own field ids distinct (library-dialog-title vs. library-drawer-title):
 * the two never mount at once today, but a shared id would still be a landmine for the day something
 * does, and internal/webtest's own selectors already depend on library-item-dialog.js's exact
 * "library-dialog-*" ids surviving this extraction unchanged.
 *
 * Task LIBRARY-DRAWER-WIDTH marks every textarea field's own wrapper with peart-field--long, a
 * layout-neutral class with no rule of its own anywhere in this file or its callers: it carries no
 * meaning here, only a hook a caller-side grid can act on. library-list.js's own drawer, now
 * .peart-drawer--wide with a two-column grid, is the only place that gives it one (a scoped
 * grid-column: 1 / -1, components.css), which is exactly why library-item-dialog.js -- unchanged,
 * no such grid of its own -- keeps rendering identically: the mark exists here, but nothing there
 * reads it.
 *
 * @param {{title: string, klass: string, severity: string, tags: string, executiveSummary: string,
 *   technicalDescription: string, recommendation: string, referencesNote: string, defenseNote: string,
 *   exploitationSteps: string}} model
 * @param {{idPrefix: string, autofocusTitle?: boolean, onTitle: (v: string) => void,
 *   onClass: (v: string) => void, onSeverity: (v: string) => void, onTags: (v: string) => void,
 *   onExecutiveSummary: (v: string) => void, onTechnicalDescription: (v: string) => void,
 *   onRecommendation: (v: string) => void, onReferencesNote: (v: string) => void,
 *   onDefenseNote: (v: string) => void, onExploitationSteps: (v: string) => void}} actions
 */
export function renderLibraryItemFields(model, actions) {
  const fields = fieldLabels();
  const classes = classLabels();
  const severities = severityLabels();
  const id = (/** @type {string} */ suffix) => `${actions.idPrefix}-${suffix}`;
  return html`
    <div class="peart-field">
      <label for=${id("title")}>${fields.title}</label>
      <input
        id=${id("title")} name="title" type="text" required ?autofocus=${!!actions.autofocusTitle}
        .value=${model.title}
        @input=${(/** @type {InputEvent} */ e) => actions.onTitle(/** @type {HTMLInputElement} */ (e.target).value)}
      >
    </div>
    <div class="peart-field">
      <label for=${id("class")}>${t("field.class")}</label>
      <select
        id=${id("class")} name="class"
        @change=${(/** @type {Event} */ e) => actions.onClass(/** @type {HTMLSelectElement} */ (e.target).value)}
      >
        ${Object.entries(classes).map(
          ([value, label]) => html`<option value=${value} ?selected=${value === model.klass}>${label}</option>`,
        )}
      </select>
    </div>
    <div class="peart-field">
      <label for=${id("severity")}>${t("field.severity")}</label>
      <select
        id=${id("severity")} name="severity"
        @change=${(/** @type {Event} */ e) => actions.onSeverity(/** @type {HTMLSelectElement} */ (e.target).value)}
      >
        ${Object.entries(severities).map(
          ([value, label]) => html`<option value=${value} ?selected=${value === model.severity}>${label}</option>`,
        )}
      </select>
    </div>
    <div class="peart-field">
      <label for=${id("tags")}>${t("library.tagsLabel")}</label>
      <input
        id=${id("tags")} name="tags" type="text"
        .value=${model.tags}
        @input=${(/** @type {InputEvent} */ e) => actions.onTags(/** @type {HTMLInputElement} */ (e.target).value)}
      >
    </div>
    <div class="peart-field peart-field--long">
      <label for=${id("executive-summary")}>${fields.executive_summary}</label>
      <textarea
        id=${id("executive-summary")} name="executive_summary"
        .value=${model.executiveSummary}
        @input=${(/** @type {InputEvent} */ e) =>
          actions.onExecutiveSummary(/** @type {HTMLTextAreaElement} */ (e.target).value)}
      ></textarea>
    </div>
    <div class="peart-field peart-field--long">
      <label for=${id("technical-description")}>${fields.technical_description}</label>
      <textarea
        id=${id("technical-description")} name="technical_description"
        .value=${model.technicalDescription}
        @input=${(/** @type {InputEvent} */ e) =>
          actions.onTechnicalDescription(/** @type {HTMLTextAreaElement} */ (e.target).value)}
      ></textarea>
    </div>
    <div class="peart-field peart-field--long">
      <label for=${id("recommendation")}>${fields.recommendation}</label>
      <textarea
        id=${id("recommendation")} name="recommendation"
        .value=${model.recommendation}
        @input=${(/** @type {InputEvent} */ e) =>
          actions.onRecommendation(/** @type {HTMLTextAreaElement} */ (e.target).value)}
      ></textarea>
    </div>
    <div class="peart-field peart-field--long">
      <label for=${id("references-note")}>${fields.references_note}</label>
      <textarea
        id=${id("references-note")} name="references_note"
        .value=${model.referencesNote}
        @input=${(/** @type {InputEvent} */ e) =>
          actions.onReferencesNote(/** @type {HTMLTextAreaElement} */ (e.target).value)}
      ></textarea>
    </div>
    <div class="peart-field peart-field--long">
      <label for=${id("defense-note")}>${fields.defense_note}</label>
      <textarea
        id=${id("defense-note")} name="defense_note"
        .value=${model.defenseNote}
        @input=${(/** @type {InputEvent} */ e) =>
          actions.onDefenseNote(/** @type {HTMLTextAreaElement} */ (e.target).value)}
      ></textarea>
    </div>
    <div class="peart-field peart-field--long">
      <label for=${id("exploitation-steps")}>${fields.exploitation_steps}</label>
      <textarea
        id=${id("exploitation-steps")} name="exploitation_steps"
        .value=${model.exploitationSteps}
        @input=${(/** @type {InputEvent} */ e) =>
          actions.onExploitationSteps(/** @type {HTMLTextAreaElement} */ (e.target).value)}
      ></textarea>
    </div>
  `;
}
