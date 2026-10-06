// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, nothing } from "lit";
import { classLabels, publicationLabels, severityLabels, verificationLabels } from "../labels.js";
import { t } from "../i18n.js";
import { CWE_SUGGESTIONS } from "../cwe-suggestions.js";

/**
 * The finding rail: one implementation of the panel beside a finding's prose -- its severity, its
 * disposition, the live mappings of the techniques it covers, and its evidence.
 *
 * Why a module of render functions rather than an element or a method on either component: creation
 * and editing hold genuinely different state (the creation form has no finding id until it submits,
 * and carries a new-asset sub-form and a library picker; the editor holds a _form over a finding that
 * already exists), so neither can host the other. What they can share is the markup. Each function
 * here takes a small view model and the callbacks that act on it, and knows nothing about either
 * component.
 *
 * This exists because the two surfaces had drifted for the third time -- fields, then the rail. The
 * creation screen was still showing an older rail with no mappings card, no evidence card and a
 * disposition missing half its rows, because that markup was mirrored by hand. Mirrored markup drifts;
 * a shared function cannot.
 *
 * Nothing here holds state or calls an endpoint. Every value arrives as a parameter and every action
 * leaves through a callback, so both hosts keep the handlers, the validation and the lifecycle they
 * already had.
 */

/** @typedef {"critical"|"high"|"medium"|"low"|"info"} Severity */

/**
 * The severity picker as pills rather than a select (mockups/peart-finding-editor.html).
 *
 * The active pill is filled with its own severity colour through a class per severity, never an
 * inline style: this product's CSP forbids the style attribute outright, so a colour computed into
 * markup would render in a test and be dropped in a real browser.
 *
 * A hidden input carries the value under the name the form and the tests already use, so what is
 * submitted, and what a selector like `[name="severity"]` finds, is unchanged by the control above it
 * becoming a set of buttons.
 *
 * @param {string} current
 * @param {(value: string) => void} onPick
 * @param {{name?: string, disabled?: boolean}} [config]
 */
export function renderSeverityPills(current, onPick, config = {}) {
  const { name = "severity", disabled = false } = config;
  // "Info" on the pill, its full name everywhere else: five pills have to sit on one line in a 20rem
  // rail, and "Informational" is the only one of the five long enough to break it.
  const labels = { ...severityLabels(), info: t("severity.infoShort") };
  return html`
    <div class="peart-sevpick" role="radiogroup" aria-label=${t("field.severity")}>
      ${Object.entries(labels).map(
        ([value, label]) => html`
          <button
            type="button"
            role="radio"
            aria-checked=${current === value ? "true" : "false"}
            data-severity=${value}
            ?disabled=${disabled}
            class="peart-sevpick-btn peart-sevpick-btn--${value} ${current === value ? "is-on" : ""}"
            @click=${() => onPick(value)}
          >
            ${label}
          </button>
        `,
      )}
      <input type="hidden" name=${name} .value=${current} />
    </div>
  `;
}

/**
 * The severity card: the pills, the adjustment (mockups/peart-finding-editor.html's own "Ajuste"
 * row), and for a vulnerability the CVSS score and vector.
 *
 * The adjustment row and the CVSS score are both controls that open their own dialog, shown as a
 * value in one place rather than a readout beside the button that edits it -- the same summary/
 * dialog split, and for the same reason: a rail row is too dense to also carry the picker. Both
 * dialogs stay with whichever component owns them (finding-editor.js/finding-create.js); this only
 * renders the summaries.
 *
 * severityAdjusted (task SEVERITY-ADJUSTMENT) is not a new field -- store.Finding has carried
 * SeverityAdjusted/SeverityAdjustReason/SeverityAdjustedBy/SeverityAdjustedAt, PUT/DELETE
 * /findings/{id}/severity-adjustment, report rendering and full test coverage since task 9.19. What
 * was missing was only ever this row: api.js's own setSeverityAdjustment/removeSeverityAdjustment
 * had no caller anywhere in web/js until this task. Client-facing by the PRD's own design
 * (docs/prd.md: "o relatório exibe severidade original e ajustada... com o motivo"), gated per
 * report profile like any other field -- not the internal-only note a first read of this task's own
 * ticket assumed, corrected once the existing mechanism came to light rather than building a second,
 * duplicate note field beside it.
 *
 * @param {{severity: string, severityAdjusted: string|null|undefined,
 *   cvssScore: number|string|null|undefined, cvssVector: string|null|undefined,
 *   isVulnerability: boolean}} model
 * @param {{onSeverity: (value: string) => void, onOpenCvss: () => void,
 *   onOpenAdjustment: () => void, severityName?: string}} actions
 */
export function renderSeverityCard(model, actions) {
  const scoreDisplay = model.cvssScore !== "" && model.cvssScore != null ? String(model.cvssScore) : "—";
  // The card is already titled CVSS-adjacent (field.severity above it, the row label right below),
  // so the CVSS:x.x/ prefix every vector starts with is redundant here -- display only, task
  // EDITOR-ADJUST-4: the stored and submitted value keeps the full string, this only trims what a
  // reader's eye has to cross to reach the part that actually varies.
  const vectorDisplay = (model.cvssVector ?? "").replace(/^CVSS:\d+(?:\.\d+)?\//, "");
  const adjustedLabel = model.severityAdjusted
    ? severityLabels()[model.severityAdjusted] ?? model.severityAdjusted
    : t("field.severityAdjustedNone");
  return html`
    <section class="peart-card peart-finding-rail-card">
      <div class="peart-card-head"><h3>${t("field.severity")}</h3></div>
      <div class="peart-card-body">
        ${renderSeverityPills(model.severity, actions.onSeverity, { name: actions.severityName })}
        <div class="peart-card-row">
          <span class="peart-card-row-meta">${t("field.severityAdjustedShort")}</span>
          <button
            type="button"
            class="peart-severity-adjustment-summary"
            @click=${actions.onOpenAdjustment}
          >${adjustedLabel}</button>
        </div>
        ${model.isVulnerability
          ? html`
              <div class="peart-card-row">
                <span class="peart-card-row-meta">${t("field.cvssShort")}</span>
                <button
                  type="button"
                  class="peart-cvss-summary peart-finding-cvss-score--${model.severity}"
                  @click=${actions.onOpenCvss}
                >${scoreDisplay}</button>
              </div>
              ${vectorDisplay ? html`<code class="peart-finding-cvss-vector">${vectorDisplay}</code>` : ""}
            `
          : ""}
      </div>
    </section>
  `;
}

/**
 * The disposition card: what kind of finding this is, how long the client has, and where it stands.
 *
 * Four compact rows, label then value, in the mockup's own order (task EDITOR-ADJUST-4): Status
 * (what the retest service derived), the remediation window (still the pentester's to set),
 * Publication (what publishing did), then Class last. Status and Publication are read-only rows
 * here because they are not the pentester's to type. A finding that does not exist yet still has
 * both -- a draft, never verified -- and saying so is not inventing anything, it is the state a new
 * finding is actually in.
 *
 * "Status" and "Publicação" are this card's own labels, distinct from findingsList.stateLabel (the
 * findings table's own filter/column, "Estado") and the old, private findingEditor.verificationRow:
 * neither one is what the mockup calls this row, and findingsList.stateLabel is shared with a
 * screen this task has no reason to reword.
 *
 * The server's own field error on the remediation window travels with it: the editor links it to the
 * input by id (aria-invalid, aria-describedby) and shows it under the control, which is a behaviour
 * with a test behind it and is not the rail's to drop.
 *
 * The remediation window's own input is still a plain type="number" (task EDITOR-ADJUST-5): still
 * editable, still submitting the same bare number, only the browser's own spinner arrows hidden by
 * CSS (.peart-rail-mini-days-input) and a "days" unit added beside it as a sibling label, never
 * inside the value itself, so what api.js sends never changes.
 *
 * @param {{findingClass: string, remediationDueDays: number|string|null|undefined,
 *   publicationState: string, verificationStatus: string, dueDaysError?: string}} model
 * @param {{onClass: (value: string) => void, onRemediationDays: (value: string) => void,
 *   dueDaysId?: string, dueDaysErrorId?: string}} actions
 */
export function renderDispositionCard(model, actions) {
  const dueID = actions.dueDaysId ?? "finding-remediation-due-days";
  const dueError = model.dueDaysError ?? "";
  const dueErrorID = actions.dueDaysErrorId ?? `${dueID}-error`;
  return html`
    <section class="peart-card peart-finding-rail-card">
      <div class="peart-card-head"><h3>${t("findingEditor.dispositionCard")}</h3></div>
      <div class="peart-card-body">
        <div class="peart-card-row">
          <span class="peart-card-row-meta">${t("findingEditor.statusRow")}</span>
          <span class="peart-status-badge">
            ${verificationLabels()[model.verificationStatus] ?? model.verificationStatus}
          </span>
        </div>
        <div class="peart-card-row">
          <label class="peart-card-row-meta" for=${dueID}>
            ${t("field.remediationDueDaysShort")}
            <span class="peart-field-hint-icon" title=${t("field.remediationDueDaysHint")}>?</span>
          </label>
          <span class="peart-rail-mini-days">
            <input
              class="peart-rail-mini peart-rail-mini-days-input" id=${dueID} name="remediation_due_days"
              type="number"
              .value=${model.remediationDueDays == null ? "" : String(model.remediationDueDays)}
              aria-invalid=${dueError ? "true" : nothing}
              aria-describedby=${dueError ? dueErrorID : nothing}
              @input=${(/** @type {Event} */ e) =>
                actions.onRemediationDays(/** @type {HTMLInputElement} */ (e.target).value)}
            />
            <span class="peart-rail-mini-days-unit">${t("field.remediationDueDaysUnit")}</span>
          </span>
        </div>
        ${dueError ? html`<p class="peart-field-error" id=${dueErrorID}>${dueError}</p>` : ""}
        <div class="peart-card-row">
          <span class="peart-card-row-meta">${t("findingEditor.publicationRow")}</span>
          <span class="peart-status-badge ${
            model.publicationState === "draft" ? "peart-status-badge--draft" : "peart-status-badge--positive"
          }">
            ${publicationLabels()[model.publicationState] ?? model.publicationState}
          </span>
        </div>
        <div class="peart-card-row">
          <label class="peart-card-row-meta" for="finding-class-select">${t("field.class")}</label>
          <select
            class="peart-rail-mini" id="finding-class-select" name="class"
            @change=${(/** @type {Event} */ e) => actions.onClass(/** @type {HTMLSelectElement} */ (e.target).value)}
          >
            ${Object.entries(classLabels()).map(
              ([value, label]) => html`<option value=${value} ?selected=${model.findingClass === value}>${label}</option>`,
            )}
          </select>
        </div>
      </div>
    </section>
  `;
}

/**
 * The compliance-controls section of the Mappings card (task COMPLIANCE-OVERRIDE-CHECKPOINT): the
 * finding's own final, curation-aware view of its NIST 800-53 controls -- DeriveNISTControls' live
 * output with the specialist's own curation composed on top. Distinct from the technical mappings
 * above it (WSTG/ASVS/CWE, still purely live and read-only): here a specialist can undo a derived
 * control (`onRemoveDerived`), refine any control's own relation/confidence/condition, undo a
 * curated override back to whatever is derived (`onUndoOverride`), or add a control the crosswalk
 * never derived. Editable any time -- this is the normal editor's own card, not a release-only
 * special one; the release checkpoint (report-detail.js) reuses the same read, never a second editor.
 *
 * `model.compliance` is undefined for a finding that has no id yet (finding-create.js, before first
 * save): compliance-control curation is finding-scoped server-side
 * (PUT /findings/{id}/compliance-overrides), so there is nothing to curate yet, and this whole
 * section is omitted rather than shown disabled -- a named, deliberate boundary, not an oversight.
 *
 * `curated` (compliance.ComposedControl.Curated) is this section's own visible marker that a human
 * touched a control, the same role severity's own "adjusted" indicator plays next to the authored
 * value (renderSeverityCard above): a report reader and an editor reader both need to be able to
 * tell "the crosswalk said so" from "a specialist said so."
 *
 * @param {{controls: Array<{control_id: string, relation: string, confidence: string,
 *   condition: string, curated: boolean}>, overrides: Array<{id: string, control: string}>,
 *   form: {control: string, relation: string, confidence: string, condition: string}}} model
 * @param {{onField: (field: string, value: string) => void, onSubmit: () => void,
 *   onEdit: (control: {control_id: string, relation: string, confidence: string, condition: string}) => void,
 *   onCancel: () => void, onRemoveDerived: (controlId: string) => void,
 *   onUndoOverride: (overrideId: string) => void, error?: string}} actions
 */
// CWE_CANONICAL_FORM is the shape a cwe code has once canonicalCuratedCode
// (internal/store/finding_mapping_union.go) has had its say on the way in. Read only here: nothing
// on this screen refuses a write because of it, by decision 1 of docs/adr/0022. It exists to
// explain a derivation that came back empty, which is the one thing the store cannot do from where
// it sits.
const CWE_CANONICAL_FORM = /^CWE-\d+$/;

// cweState counts this finding's own cwe classification the way derivation reads it: only taxonomy
// cwe feeds DeriveNISTControls, and only a code in canonical form is looked up at all. The two
// counts separate the two reasons a compliance section can be empty, which is the whole point of
// task THE-EMPTY-COMPLIANCE-SAYS-WHY: codes that were searched for and not found in the bundled
// crosswalk, and codes that were never searched for because their form is not recognised.
//
// Decided here rather than asked of the server: derivation's only input is the cwe half of the
// union, and the card already draws it, so "there are well-formed CWEs and no derived control" is
// exactly "none of them is in the crosswalk" without a round trip or a field of API contract
// nobody else needs.
// @param {Array<{taxonomy: string, code: string}>} entries
function cweState(entries) {
  let wellFormed = 0;
  let unrecognised = 0;
  for (const mapping of entries) {
    if (mapping.taxonomy !== "cwe") continue;
    if (CWE_CANONICAL_FORM.test(mapping.code)) wellFormed += 1;
    else unrecognised += 1;
  }
  return { wellFormed, unrecognised };
}

// isUnrecognisedCWE is the per-chip half of the same question, for the mark contract 5 of the task
// asks for: on the chip itself, because that is where someone looks when they believe they have
// classified something.
// @param {{taxonomy: string, code: string}} mapping
function isUnrecognisedCWE(mapping) {
  return mapping.taxonomy === "cwe" && !CWE_CANONICAL_FORM.test(mapping.code);
}

function renderComplianceSection(model, actions, cwe) {
  const overrideIdByControl = new Map(model.overrides.map((o) => [o.control, o.id]));
  const formHasContent = model.form.control !== "";
  // The submit button's own label mirrors _onComplianceSubmit's own op inference (finding-editor.js):
  // "Save" when the typed control id already names one of this finding's own composed controls
  // (whichever way it got there -- refine either way), "Add" for a control id that names none of
  // them yet -- not merely "the box is non-empty," which would say "Save" while still typing a
  // brand-new control's own id.
  const editingExisting = formHasContent && model.controls.some((c) => c.control_id === model.form.control);
  return html`
    <div class="peart-compliance-section">
      <h4 class="peart-compliance-section-title">${t("compliance.sectionTitle")}</h4>
      ${model.controls.length === 0
        ? cwe.wellFormed > 0
          ? html`<p class="peart-card-empty peart-compliance-no-crosswalk">${t("compliance.noCrosswalkMatch")}</p>`
          : html`<p class="peart-card-empty">${t("compliance.noControls")}</p>`
        : html`
            <div class="peart-compliance-control-list">
              ${model.controls.map((c) => {
                const relationLabel =
                  c.relation === "supports" ? t("compliance.relationSupports") : t("compliance.relationMitigates");
                const confidenceLabel =
                  c.confidence === "conditional" ? t("compliance.confidenceConditional") : t("compliance.confidenceHigh");
                const overrideId = overrideIdByControl.get(c.control_id);
                return html`
                  <div class="peart-compliance-control-row">
                    <span class="peart-compliance-control-id">${c.control_id}</span>
                    <span class="peart-compliance-control-meta">${relationLabel} · ${confidenceLabel}</span>
                    ${c.curated
                      ? html`<span class="peart-compliance-curated-badge" title=${t("compliance.curatedHint")}
                          >${t("compliance.curatedBadge")}</span
                        >`
                      : ""}
                    <span class="peart-compliance-control-actions">
                      <button type="button" class="peart-link-btn" @click=${() => actions.onEdit(c)}>
                        ${t("compliance.refineButton")}
                      </button>
                      ${c.curated && overrideId
                        ? html`<button type="button" class="peart-link-btn" @click=${() => actions.onUndoOverride(overrideId)}>
                            ${t("compliance.undoButton")}
                          </button>`
                        : html`<button type="button" class="peart-link-btn" @click=${() => actions.onRemoveDerived(c.control_id)}>
                            ${t("compliance.removeButton")}
                          </button>`}
                    </span>
                  </div>
                `;
              })}
            </div>
          `}
      <form
        class="peart-compliance-form"
        @submit=${(/** @type {SubmitEvent} */ e) => {
          e.preventDefault();
          actions.onSubmit();
        }}
      >
        <input
          type="text" class="peart-rail-mini" placeholder=${t("compliance.controlPlaceholder")}
          .value=${model.form.control}
          @input=${(/** @type {Event} */ e) => actions.onField("control", /** @type {HTMLInputElement} */ (e.target).value)}
        />
        <select
          class="peart-rail-mini" .value=${model.form.relation}
          @change=${(/** @type {Event} */ e) => actions.onField("relation", /** @type {HTMLSelectElement} */ (e.target).value)}
        >
          <option value="mitigates">${t("compliance.relationMitigates")}</option>
          <option value="supports">${t("compliance.relationSupports")}</option>
        </select>
        <select
          class="peart-rail-mini" .value=${model.form.confidence}
          @change=${(/** @type {Event} */ e) => actions.onField("confidence", /** @type {HTMLSelectElement} */ (e.target).value)}
        >
          <option value="high">${t("compliance.confidenceHigh")}</option>
          <option value="conditional">${t("compliance.confidenceConditional")}</option>
        </select>
        ${model.form.confidence === "conditional"
          ? html`<input
              type="text" class="peart-rail-mini" placeholder=${t("compliance.conditionPlaceholder")}
              .value=${model.form.condition}
              @input=${(/** @type {Event} */ e) =>
                actions.onField("condition", /** @type {HTMLInputElement} */ (e.target).value)}
            />`
          : ""}
        <button type="submit" class="peart-link-btn">
          ${editingExisting ? t("compliance.saveButton") : t("compliance.addButton")}
        </button>
        ${formHasContent
          ? html`<button type="button" class="peart-link-btn" @click=${actions.onCancel}>
              ${t("compliance.cancelButton")}
            </button>`
          : ""}
      </form>
      ${actions.error ? html`<p class="peart-field-error">${actions.error}</p>` : ""}
    </div>
  `;
}

// CWE_SUGGESTION_LIST_ID ties the code input to its datalist. Stable and written once: the two
// halves are in the same template and an id typed twice is an id that can be typed differently.
const CWE_SUGGESTION_LIST_ID = "finding-mapping-cwe-suggestions";

// CURATED_TAXONOMIES is the enum the API accepts for a finding's own mapping (httpapi's own
// validMappingTaxonomies, and finding_mapping.taxonomy's CHECK constraint behind it). Offering a
// fifth here would produce a request the server refuses, so the picker is built from this list
// rather than from free text.
const CURATED_TAXONOMIES = ["cwe", "owasp", "capec", "other"];


/**
 * The finding's classification -- one list, each entry saying where it came from -- and (task
 * COMPLIANCE-OVERRIDE-CHECKPOINT) the finding's own curation-aware compliance controls below it.
 *
 * This renders `entries` and computes nothing. They arrive from GET /findings/{id}/mappings already
 * normalized into one vocabulary, already deduplicated by (taxonomy, code), already carrying their
 * origin. Until this task the card did that work itself, over a list the editor assembled by reading
 * the catalogue technique by technique -- a second implementation of a union that already existed in
 * Go, agreeing with it by coincidence and already disagreeing on labels. Explicit exclusion of an
 * inherited mapping is recorded against a normalized key, so the day the two drifted an exclusion
 * would have stopped matching in silence and a hand-removed code would have come back in the
 * published report. One union now, on the server, and this draws it.
 *
 * Inherited chips stay live: a mapping belongs to the technique, not to the finding, so what shows
 * here is what the catalogue says today rather than what it said when the finding was written -- the
 * same reasoning task FINAL-1 applied when it replaced the frozen technique snapshot with a link.
 * The route reads live; publication is still the only thing that freezes.
 *
 * Curation works both ways now (task MAPPING-EXCLUSION), and origin is what says which way applies
 * to a chip. The pentester's own is removed -- that deletes the row they wrote. An inherited one is
 * excluded: the technique keeps it, and the finding records that it does not apply here.
 *
 * `canCurate: false` (finding-create.js, before the first save) hides the curation row and leaves the
 * note in its place -- the same answer the compliance section above gives to the same question, and
 * for the same reason: a disabled form still reads as a form and invites the gesture it refuses.
 *
 * An exclusion write shows itself while it runs (task MAPPINGS-CARD-WRITE-LANDS-AT-ONCE): `writing`
 * disables both affordances until the card has been re-read, because nothing else on the card moves
 * before the answer arrives and a control that looks untouched reads as a dead one.
 *
 * Excluded codes do not simply vanish. A state that changes the deliverable and shows up nowhere is
 * a defect this product has already paid for; so they leave the main list and reappear in a summary
 * row at the foot of the card -- "N excluded", closed by default, opening to a list that restores.
 * Short on arrival, because this card being too long is what started the series it belongs to, and
 * recoverable always.
 *
 * @param {{entries: Array<{taxonomy: string, code: string, label?: string, origin: string}>,
 *   excluded?: Array<{taxonomy: string, code: string}>, excludedOpen?: boolean,
 *   curationForm?: {taxonomy: string, code: string, label: string},
 *   curationError?: string, canCurate?: boolean, writing?: boolean,
 *   compliance?: Parameters<typeof renderComplianceSection>[0]}} model
 * @param {{onCurationField?: (field: string, value: string) => void, onAddMapping?: () => void,
 *   onRemoveMapping?: (taxonomy: string, code: string) => void,
 *   onExcludeMapping?: (taxonomy: string, code: string) => void,
 *   onRestoreMapping?: (taxonomy: string, code: string) => void,
 *   onToggleExcluded?: () => void,
 *   compliance?: Parameters<typeof renderComplianceSection>[1]}} [actions]
 */
/**
 * What the pentester excluded, at the foot of the card: a count that opens into the list, closed by
 * default. Never nothing -- an exclusion changes what the client's report will say, and a change to
 * the deliverable that appears nowhere on screen is how this product has already lost work twice.
 * Never long either: the card being too long is what started this series, so it costs one line until
 * someone asks.
 *
 * A <details> rather than a toggle this element has to remember: the browser owns the open state,
 * which is exactly the kind of state worth not keeping, and it comes with the right keyboard
 * behaviour for free.
 * @param {Parameters<typeof renderMappingsCard>[0]} model
 * @param {Parameters<typeof renderMappingsCard>[1]} actions
 */
function renderExcludedMappings(model, actions = {}) {
  const excluded = model.excluded ?? [];
  if (excluded.length === 0) return "";
  return html`
    <details class="peart-finding-mapping-excluded" ?open=${model.excludedOpen === true}>
      <summary>${t("findingMappings.excludedSummary").replace("{n}", String(excluded.length))}</summary>
      <div class="peart-finding-mapping-chips">
        ${excluded.map(
          (mapping) => html`<span class="peart-finding-mapping-chip peart-finding-mapping-chip--excluded">
            <b>${mapping.code}</b>
            ${actions.onRestoreMapping
              ? html`<button
                  type="button"
                  class="peart-link-btn peart-finding-mapping-restore"
                  ?disabled=${model.writing === true}
                  aria-label="${t("findingMappings.restoreButton")}: ${mapping.code}"
                  @click=${() => actions.onRestoreMapping?.(mapping.taxonomy, mapping.code)}
                >
                  ${t("findingMappings.restoreButton")}
                </button>`
              : ""}
          </span>`,
        )}
      </div>
    </details>
  `;
}

export function renderMappingsCard(model, actions = {}) {
  const entries = model.entries ?? [];
  const form = model.curationForm ?? { taxonomy: "cwe", code: "", label: "" };
  return html`
    <section class="peart-card peart-finding-rail-card">
      <div class="peart-card-head"><h3>${t("cockpit.detail.mappings")}</h3></div>
      <div class="peart-card-body">
        ${entries.length === 0
          ? html`<p class="peart-card-empty">${t("findingEditor.noMappings")}</p>`
          : html`
              <div class="peart-finding-mapping-chips">
                ${entries.map(
                  (mapping) => html`<span
                    class="peart-finding-mapping-chip ${
                      mapping.origin === "curated" ? "peart-finding-mapping-chip--curated" : ""
                    } ${isUnrecognisedCWE(mapping) ? "peart-finding-mapping-chip--unrecognised" : ""}"
                    title=${mapping.label ?? nothing}
                  >
                    <b>${mapping.code}</b>
                    ${isUnrecognisedCWE(mapping)
                      ? html`<span
                          class="peart-finding-mapping-unrecognised"
                          title=${t("findingMappings.unrecognisedFormHint")}
                          >${t("findingMappings.unrecognisedFormBadge")}</span
                        >`
                      : ""}
                    ${mapping.origin === "curated"
                      ? html`<span class="peart-finding-mapping-origin">${t("findingMappings.curatedBadge")}</span>
                          ${actions.onRemoveMapping
                            ? html`<button
                                type="button"
                                class="peart-link-btn peart-finding-mapping-remove"
                                aria-label=${t("findingMappings.removeButton")}
                                @click=${() => actions.onRemoveMapping?.(mapping.taxonomy, mapping.code)}
                              >
                                ${t("findingMappings.removeButton")}
                              </button>`
                            : ""}`
                      : html`<span class="peart-finding-mapping-origin">${t("findingMappings.inheritedBadge")}</span>
                          ${actions.onExcludeMapping
                            ? html`<button
                                type="button"
                                class="peart-link-btn peart-finding-mapping-exclude"
                                ?disabled=${model.writing === true}
                                title=${t("findingMappings.excludeTitle")}
                                aria-label="${t("findingMappings.excludeButton")}: ${mapping.code}"
                                @click=${() => actions.onExcludeMapping?.(mapping.taxonomy, mapping.code)}
                              >
                                ${t("findingMappings.excludeButton")}
                              </button>`
                            : ""}`}
                  </span>`,
                )}
              </div>
            `}
        ${actions.onAddMapping
          ? html`
              ${model.canCurate === false
                ? html`<p class="peart-card-empty">${t("findingMappings.unavailableWhileCreating")}</p>`
                : html`
                    <form
                      class="peart-finding-mapping-form"
                      @submit=${(/** @type {SubmitEvent} */ e) => {
                        e.preventDefault();
                        actions.onAddMapping?.();
                      }}
                    >
                      <select
                        class="peart-rail-mini"
                        aria-label=${t("findingMappings.taxonomyLabel")}
                        .value=${form.taxonomy}
                        @change=${(/** @type {Event} */ e) =>
                          actions.onCurationField?.("taxonomy", /** @type {HTMLSelectElement} */ (e.target).value)}
                      >
                        ${CURATED_TAXONOMIES.map(
                          (taxonomy) => html`<option value=${taxonomy}>${t(`findingMappings.taxonomy.${taxonomy}`)}</option>`,
                        )}
                      </select>
                      <!-- list only under the cwe taxonomy: the suggestions are CWE codes, and offering
                           them while OWASP or CAPEC is selected would propose an answer in the wrong
                           vocabulary. The attribute is dropped entirely rather than pointed at an empty
                           datalist, so the browser shows no picker at all. -->
                      <input
                        type="text" class="peart-rail-mini"
                        aria-label=${t("findingMappings.codeLabel")}
                        placeholder=${t("findingMappings.codePlaceholder")}
                        list=${form.taxonomy === "cwe" ? CWE_SUGGESTION_LIST_ID : nothing}
                        .value=${form.code}
                        @input=${(/** @type {Event} */ e) =>
                          actions.onCurationField?.("code", /** @type {HTMLInputElement} */ (e.target).value)}
                      />
                      ${form.taxonomy === "cwe"
                        ? html`<datalist id=${CWE_SUGGESTION_LIST_ID}>
                            ${CWE_SUGGESTIONS.map(
                              (suggestion) => html`<option value=${suggestion.code}>${suggestion.title}</option>`,
                            )}
                          </datalist>`
                        : ""}
                      <input
                        type="text" class="peart-rail-mini"
                        aria-label=${t("findingMappings.labelLabel")}
                        placeholder=${t("findingMappings.labelPlaceholder")}
                        .value=${form.label}
                        @input=${(/** @type {Event} */ e) =>
                          actions.onCurationField?.("label", /** @type {HTMLInputElement} */ (e.target).value)}
                      />
                      <button type="submit" class="peart-link-btn">
                        ${t("findingMappings.addButton")}
                      </button>
                    </form>
                    ${model.curationError
                      ? html`<p class="peart-field-error" role="alert">${model.curationError}</p>`
                      : ""}
                  `}
            `
          : ""}
        ${renderExcludedMappings(model, actions)}
        ${model.compliance && actions.compliance
          ? renderComplianceSection(model.compliance, actions.compliance, cweState(entries))
          : ""}
      </div>
    </section>
  `;
}

/**
 * The evidence card: what is already attached, and the invitation to attach more.
 *
 * The paste zone is the primary gesture -- docs/ux-flows.md section 4 calls pasting "o caminho
 * principal" -- so it gets the width, and the two secondary controls share one line under it. Both
 * are still here: attaching a file is the keyboard and screen-reader path, and the shortcut takes the
 * pentester to the evidence section.
 *
 * The shortcut holds no state (task EVIDENCE-HEADING-DISCLOSURE). It used to read and flip whether the
 * section was open, labelled Show or Hide; the section's own heading is that control now, and a
 * second copy of the state here would need the annotator to report every change back to the host. It
 * only goes there -- opening the section on the way -- so its label never changes and it carries no
 * aria-expanded.
 *
 * A thumbnail is a real button when the host passes onOpenThumb, so Tab reaches it and Enter opens
 * the evidence on the annotate canvas. Optional because creation has no annotator to open yet at the
 * moment the card first renders; without it the thumbnail stays a plain, non-interactive image.
 *
 * @param {{thumbs: Array<{id: string, src: string, alt: string}>, pasteBusy: boolean,
 *   pasteError?: string}} model
 * @param {{onPaste: (event: ClipboardEvent) => void, onChooseFile: () => void, onGoToEvidence: () => void,
 *   fileInputId: string, onFileChange: (event: Event) => void,
 *   onOpenThumb?: (evidenceId: string) => void}} actions
 */
export function renderEvidenceCard(model, actions) {
  return html`
    <section class="peart-card peart-finding-rail-card">
      <div class="peart-card-head"><h3>${t("common.evidence")}</h3></div>
      <div class="peart-card-body peart-finding-evidence-card">
        ${model.thumbs.length === 0
          ? ""
          : html`
              <div class="peart-finding-evidence-thumbs">
                ${model.thumbs.map((thumb) =>
                  actions.onOpenThumb
                    ? html`<button
                        type="button"
                        class="peart-evidence-thumb-button"
                        title=${thumb.alt}
                        @click=${() => actions.onOpenThumb?.(thumb.id)}
                      >
                        <img class="peart-evidence-thumb" src=${thumb.src} alt=${thumb.alt}>
                      </button>`
                    : html`<img class="peart-evidence-thumb" src=${thumb.src} alt=${thumb.alt}>`,
                )}
              </div>
            `}
        <div class="peart-evidence-paste-zone" tabindex="0" @paste=${actions.onPaste}>
          ${model.pasteBusy ? t("evidenceAnnotator.uploading") : t("evidenceAnnotator.pasteHint")}
        </div>
        <div class="peart-finding-evidence-actions">
          <button
            type="button"
            class="peart-button peart-button--secondary"
            ?disabled=${model.pasteBusy}
            @click=${actions.onChooseFile}
          >
            ${t("evidenceAnnotator.attachButton")}
          </button>
          <button
            type="button" class="peart-button peart-button--secondary peart-evidence-go-to"
            @click=${actions.onGoToEvidence}
          >
            ${t("evidenceAnnotator.goToButton")}
          </button>
        </div>
        <input id=${actions.fileInputId} type="file" accept="image/*" hidden @change=${actions.onFileChange} />
        ${model.pasteError ? html`<p class="peart-field-error" role="alert">${model.pasteError}</p>` : ""}
      </div>
    </section>
  `;
}
