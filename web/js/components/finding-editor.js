// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { classLabels, severityLabels, publicationLabels, verificationLabels, fieldLabels } from "../labels.js";
import "./severity-badge.js";
import "./list-state.js";

// LOCK_RENEWAL_INTERVAL_MS must stay comfortably under internal/httpapi/lock.go's findingLockTTL
// (15 minutes): a third of it gives two missed renewals of margin before the server would ever
// treat the lock as abandoned.
const LOCK_RENEWAL_INTERVAL_MS = 5 * 60 * 1000;

// CONTENT_FIELD_KEYS are FindingInput's plain string fields (api/openapi.yaml), in the order the
// edit form lays them out; always sendable as an empty string with no ambiguity, per this
// codebase's own convention that "empty" and "not informed" are the same thing for text
// (GeneratedReport.error's doc comment states this explicitly; api.js's FindingInput typedef
// mirrors it here). Labels come from labels.js's shared fieldLabels(). Exported so
// findings-list.js's own expanded-row preview (task 13.2) shows exactly the same set of fields,
// never a second, hand-maintained list that could quietly drift from this one.
export const CONTENT_FIELD_KEYS = [
  "executive_summary",
  "technical_description",
  "recommendation",
  "defense_note",
  "deepening_impact",
  "chain_note",
  "exploitation_steps",
  "reproduction_checklist",
  "objection_draft",
  "presentation_notes",
];

// Task 16.4's own feedback: ten open textareas at once made the edit form the "campos ocupando toda
// a tela" complaint by itself. The first three of CONTENT_FIELD_KEYS -- the ones every finding needs
// for a minimally usable report -- always render open; the rest render collapsed by default (a
// button, not a textarea's worth of space) and expand on demand. This slices CONTENT_FIELD_KEYS
// itself rather than naming the three again, so the two lists can never quietly drift apart.
export const ALWAYS_VISIBLE_CONTENT_FIELD_COUNT = 3;

// DEFAULT_REMEDIATION_DUE_DAYS mirrors internal/domain.Severity.DefaultRemediationDueDays exactly
// (types.go): store.CreateFinding already applies this server side when the caller sends no
// explicit value, but Fase 21 also needs it client side -- changing Severity on an already-open
// form has to overwrite whatever remediation_due_days currently holds (even a value the pentester
// typed themselves) with the new severity's own default, since a stale window from the old severity
// is actively misleading, not a preference worth preserving across the change.
export const DEFAULT_REMEDIATION_DUE_DAYS = {
  critical: 7,
  high: 15,
  medium: 30,
  low: 60,
  info: 90,
};

/**
 * PeartFindingEditor is task 8.7's page component: docs/ux-flows.md section 5's flow for a finding
 * that already exists, read-only until "Editar" acquires the edit lock. Three things the plan's own
 * acceptance line names, each owned here:
 *
 * - Quem edita: a 409 from acquiring the lock carries holder_display_name/holder_since
 *   (api/openapi.yaml's FindingLockConflict), shown verbatim.
 * - Renovação da trava: while editing, the same acquire-or-renew endpoint is called again every
 *   LOCK_RENEWAL_INTERVAL_MS, well inside the server's own TTL, so an actively open tab never loses
 *   its lock to expiry.
 * - Estado não salvo: the working form is compared against the last-saved snapshot on every
 *   keystroke; the indicator is exactly that comparison, never a timer or a guess.
 *
 * Publishing (task 8.8) is deliberately not here: this component only ever writes the working copy
 * via PATCH, matching docs/ux-flows.md section 2's "salvamento é por ação explícita" and its own
 * distinction between saving a draft and publishing it.
 *
 * @element peart-finding-editor
 * @attr {string} finding-id
 *
 * Task 14.8 adds showing the finding's own origin test case, when it has one -- pentester-only
 * (internal/portal/read.go already excludes origin_test_case_id from the portal's own response, so
 * this needs no visibility check of its own: the field is simply absent there). FindingSummary
 * carries the bare id, no label, so this element resolves it once against the engagement's own
 * adopted frameworks (the same api.listEngagementFrameworks + api.listTestCases pair
 * finding-create.js and coverage-matrix.js already use), rather than a dedicated
 * GET /test-cases/{id} route this codebase does not have and one finding-detail view does not
 * justify adding on its own.
 */
export class PeartFindingEditor extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    autoEdit: { type: Boolean, attribute: "auto-edit" },
    _status: { state: true },
    _finding: { state: true },
    _errorMessage: { state: true },
    _editing: { state: true },
    _showExtraFields: { state: true },
    _form: { state: true },
    _savedForm: { state: true },
    _saving: { state: true },
    _saveError: { state: true },
    _saveFieldErrors: { state: true },
    _lockConflict: { state: true },
    _originTestCase: { state: true },
    _deleting: { state: true },
    _deleteError: { state: true },
  };

  constructor() {
    super();
    this.findingId = "";
    // Set by finding-create.js on the editor it embeds right after creating a finding (Fase 20):
    // that finding has no other pentester who could already be looking at it, so there is no reason
    // to make "keep filling it in" cost an extra click through the read-only view and its own
    // "Editar" button -- _load starts the edit lock itself the moment the finding loads, once,
    // never again after that (_autoEditDone guards it from re-firing on a later reload, e.g. after
    // a publish).
    this.autoEdit = false;
    this._autoEditDone = false;
    this._status = "loading";
    /** @type {import("../api.js").Finding | null} */
    this._finding = null;
    this._errorMessage = "";
    this._editing = false;
    // Fase 21's own "Campos extra" button: one toggle for the whole remainder of CONTENT_FIELD_KEYS
    // (Defense note through Presentation notes), replacing the earlier one-button-per-field version
    // (task 16.4) now that Fase 20/21's redesign already keeps the always-visible three from
    // overrunning the screen on their own -- a second row of N individual buttons above them was
    // its own kind of clutter once that first problem was already solved differently.
    this._showExtraFields = false;
    /** @type {Record<string, unknown>} */
    this._form = {};
    /** @type {Record<string, unknown>} */
    this._savedForm = {};
    this._saving = false;
    this._saveError = "";
    /** @type {Array<{field?: string, code?: string, message?: string}>} */
    this._saveFieldErrors = [];
    /** @type {{holderDisplayName: string, holderSince: string} | null} */
    this._lockConflict = null;
    /** @type {ReturnType<typeof setInterval> | null} */
    this._renewTimer = null;
    /** @type {{frameworkName: string, code: string, title: string} | null} */
    this._originTestCase = null;
    this._deleting = false;
    this._deleteError = "";
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _load's own "no id" branch calls this.t() straight away,
    // outside render(), so it needs the same catalog-ready guarantee BaseElement gives render()
    // itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    if (!this.findingId) {
      this.findingId = new URLSearchParams(location.search).get("id") || "";
    }
    this._load();
    // finding-publish.js dispatches this at document level (composed: true) on every successful
    // publish; the two components otherwise never reference each other directly (see that file's
    // own doc comment). A reload picks up the new published_revision/publication_state without the
    // publish component having to know anything about this one's internal state.
    this._onPublished = () => this._load();
    document.addEventListener("peart-published", this._onPublished);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this._stopRenewal();
    if (this._onPublished) {
      document.removeEventListener("peart-published", this._onPublished);
    }
  }

  async _load() {
    if (!this.findingId) {
      this._status = "error";
      this._errorMessage = this.t("findingEditor.noneSelected");
      return;
    }
    this._status = "loading";
    try {
      this._finding = await api.getFinding(this.findingId);
      this._status = "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("findingEditor.loadError"));
      return;
    }
    this._originTestCase = null;
    if (this._finding.origin_test_case_id) {
      await this._resolveOriginTestCase(this._finding.engagement_id, this._finding.origin_test_case_id);
    }
    if (this.autoEdit && !this._autoEditDone) {
      this._autoEditDone = true;
      await this._startEditing();
    }
  }

  /** @param {string} engagementId @param {string} testCaseId */
  async _resolveOriginTestCase(engagementId, testCaseId) {
    try {
      const frameworks = await api.listEngagementFrameworks(engagementId);
      for (const framework of frameworks) {
        const cases = await api.collectAllPages(api.listTestCases(framework.id));
        const match = cases.find((c) => c.id === testCaseId);
        if (match) {
          this._originTestCase = { frameworkName: framework.name, code: match.code, title: match.title };
          return;
        }
      }
    } catch {
      // Left null: the finding's own content is still fully usable without this one label, and an
      // engagement whose adopted frameworks changed since the finding was created is real, expected
      // state, not an error worth its own message.
    }
  }

  _formFromFinding() {
    const f = this._finding;
    return {
      asset_id: f.asset_id,
      title: f.title,
      class: f.class,
      severity: f.severity,
      cvss_vector: f.cvss_vector ?? "",
      cvss_score: f.cvss_score ?? "",
      remediation_due_days: f.remediation_due_days ?? "",
      executive_summary: f.executive_summary ?? "",
      technical_description: f.technical_description ?? "",
      recommendation: f.recommendation ?? "",
      defense_note: f.defense_note ?? "",
      deepening_impact: f.deepening_impact ?? "",
      chain_note: f.chain_note ?? "",
      exploitation_steps: f.exploitation_steps ?? "",
      reproduction_checklist: f.reproduction_checklist ?? "",
      objection_draft: f.objection_draft ?? "",
      presentation_notes: f.presentation_notes ?? "",
    };
  }

  async _startEditing() {
    this._lockConflict = null;
    try {
      await api.acquireFindingLock(this.findingId);
    } catch (err) {
      if (err && err.status === 409) {
        this._lockConflict = { holderDisplayName: err.holder_display_name, holderSince: err.holder_since };
      } else {
        this._errorMessage = api.apiErrorMessage(err, this.t("findingEditor.lockAcquireError"));
      }
      return;
    }
    this._form = this._formFromFinding();
    this._savedForm = { ...this._form };
    this._editing = true;
    this._showExtraFields = false;
    this._saveError = "";
    this._saveFieldErrors = [];
    this._startRenewal();
  }

  _startRenewal() {
    this._stopRenewal();
    this._renewTimer = setInterval(() => this._renew(), LOCK_RENEWAL_INTERVAL_MS);
  }

  _stopRenewal() {
    if (this._renewTimer) {
      clearInterval(this._renewTimer);
      this._renewTimer = null;
    }
  }

  async _renew() {
    try {
      await api.acquireFindingLock(this.findingId);
    } catch {
      // The lock could not be renewed (expired and reclaimed by someone else, or force released by
      // an admin): stop pretending this tab still owns it, without discarding the unsaved draft --
      // the pentester may still copy their text out before leaving.
      this._stopRenewal();
      this._editing = false;
      this._saveError = this.t("findingEditor.lockLostError");
    }
  }

  /** Changing severity overwrites remediation_due_days with the new severity's own default, even
   * over a value the pentester had already customized: see DEFAULT_REMEDIATION_DUE_DAYS's own doc
   * comment for why a stale window is never worth preserving across the change.
   * @param {string} key @param {unknown} value */
  _setField(key, value) {
    this._form = { ...this._form, [key]: value };
    if (key === "severity" && typeof value === "string" && value in DEFAULT_REMEDIATION_DUE_DAYS) {
      this._form = { ...this._form, remediation_due_days: DEFAULT_REMEDIATION_DUE_DAYS[value] };
    }
  }

  _toggleExtraFields() {
    this._showExtraFields = !this._showExtraFields;
  }

  /** @param {string} key */
  _fieldError(key) {
    const found = this._saveFieldErrors.find((e) => e.field === key);
    return found ? found.message ?? "" : "";
  }

  get _isDirty() {
    return JSON.stringify(this._form) !== JSON.stringify(this._savedForm);
  }

  _buildInput() {
    /** @type {Record<string, unknown>} */
    const input = {
      asset_id: this._form.asset_id,
      title: this._form.title,
      class: this._form.class,
      severity: this._form.severity,
    };
    for (const key of CONTENT_FIELD_KEYS) {
      input[key] = this._form[key] ?? "";
    }
    // cvss_vector, cvss_score and remediation_due_days are nullable server-side; PATCH only writes a
    // field it receives non-null, so an emptied one here cannot be cleared through this endpoint --
    // a known, accepted gap (see this task's own commit message), not something worked around here.
    if (this._form.cvss_vector) input.cvss_vector = this._form.cvss_vector;
    if (this._form.cvss_score !== "" && this._form.cvss_score !== null && this._form.cvss_score !== undefined) {
      input.cvss_score = Number(this._form.cvss_score);
    }
    // Not a truthy check: 0 is a legitimate remediation_due_days for a trivial/info finding, and
    // truthy would treat it the same as "" (empty, meaning unset).
    if (
      this._form.remediation_due_days !== "" &&
      this._form.remediation_due_days !== null &&
      this._form.remediation_due_days !== undefined
    ) {
      input.remediation_due_days = Number(this._form.remediation_due_days);
    }
    return input;
  }

  async _save() {
    this._saving = true;
    this._saveError = "";
    this._saveFieldErrors = [];
    try {
      this._finding = await api.updateFinding(this.findingId, this._buildInput());
      this._savedForm = { ...this._form };
    } catch (err) {
      this._saveError = api.apiErrorMessage(err, this.t("common.saveError"));
      this._saveFieldErrors = (err && err.errors) || [];
    } finally {
      this._saving = false;
    }
  }

  async _stopEditing() {
    this._stopRenewal();
    this._editing = false;
    try {
      await api.releaseFindingLock(this.findingId);
    } catch {
      // Best effort: an unreleased lock still expires on its own (findingLockTTL), which
      // docs/ux-flows.md section 5 already accepts as the fallback for an abandoned session.
    }
    this._finding = await api.getFinding(this.findingId).catch(() => this._finding);
  }

  // DELETE /findings/{id} (task 14.9) already refuses a published finding with a clear 422; this
  // button is only offered for a draft one (see _renderReadOnly's own guard), so that refusal
  // should never actually fire from here -- it stays server side as the real guarantee regardless.
  async _delete() {
    if (!window.confirm(this.t("findingEditor.deleteConfirm"))) return;
    this._deleting = true;
    this._deleteError = "";
    const engagementId = this._finding.engagement_id;
    try {
      await api.deleteFinding(this.findingId);
      window.location.href = `/findings.html?engagement=${encodeURIComponent(engagementId)}`;
    } catch (err) {
      this._deleteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._deleting = false;
    }
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("findingEditor.loading")}></peart-list-state>`;
    }
    if (this._status === "error") {
      return html`<peart-list-state state="error" message=${this._errorMessage} @peart-retry=${this._load}></peart-list-state>`;
    }
    return this._editing ? this._renderEditor() : this._renderReadOnly();
  }

  /** The badge strip .peart-finding-header shows in both modes: read-only reads straight off
   * _finding, mid-edit reads severity/class/remediation live off _form instead, so the badges track
   * what the pentester is actually typing rather than lagging one save behind. Everything else here
   * (publication state, verification, revision, locked-by, origin test case) has no editable control
   * anywhere in this element, so it always comes from _finding regardless of mode.
   * @param {{severity: string, severityAdjusted: string|null, cls: string, remediationDueDays: number|string|null}} live
   */
  _renderMeta(live) {
    const f = this._finding;
    const classes = classLabels();
    const publications = publicationLabels();
    const verifications = verificationLabels();
    return html`
      <div class="peart-finding-meta">
        <peart-severity-badge severity=${live.severityAdjusted ?? live.severity}></peart-severity-badge>
        <span>${classes[live.cls] ?? live.cls}</span>
        <span>${publications[f.publication_state] ?? f.publication_state}</span>
        <span>${verifications[f.verification_status] ?? f.verification_status}</span>
        ${f.remediation_due_on
          ? html`<span class=${f.is_overdue ? "peart-finding-overdue-notice" : ""}>
              ${this.t("findingEditor.remediationDuePrefix")} ${f.remediation_due_on}
            </span>`
          : live.remediationDueDays != null && live.remediationDueDays !== ""
          ? html`<span>
              ${this.t("findingEditor.remediationWindowPrefix")} ${live.remediationDueDays}
              ${this.t("findingEditor.remediationWindowSuffix")}
            </span>`
          : ""}
        ${f.published_revision
          ? html`<span>${this.t("findingEditor.revisionPrefix")} ${f.published_revision.number}</span>`
          : html`<span>${this.t("findingEditor.neverPublished")}</span>`}
        ${f.locked_by ? html`<span class="peart-finding-locked-notice">${this.t("findingEditor.lockedByOther")}</span>` : ""}
        ${this._originTestCase
          ? html`
              <span>
                ${this.t("findingEditor.originTestCasePrefix")}
                ${this._originTestCase.frameworkName} — ${this._originTestCase.code} — ${this._originTestCase.title}
              </span>
            `
          : ""}
      </div>
    `;
  }

  _renderReadOnly() {
    const f = this._finding;
    return html`
      <div class="peart-finding-header">
        <h2>${f.display_id} — ${f.title}</h2>
        ${this._renderMeta({
          severity: f.severity, severityAdjusted: f.severity_adjusted, cls: f.class,
          remediationDueDays: f.remediation_due_days,
        })}
      </div>

      ${this._lockConflict
        ? html`<p class="peart-finding-lock-conflict">
            ${this.t("findingEditor.editedByPrefix")} ${this._lockConflict.holderDisplayName}
            ${this.t("findingEditor.editedSince")} ${this._lockConflict.holderSince}.
          </p>`
        : ""}
      ${this._errorMessage ? html`<p class="peart-finding-lock-conflict">${this._errorMessage}</p>` : ""}
      ${this._deleteError ? html`<p class="peart-finding-lock-conflict">${this._deleteError}</p>` : ""}

      <button type="button" class="peart-button peart-button--primary peart-finding-edit" @click=${this._startEditing}>
        ${this.t("common.edit")}
      </button>
      ${f.publication_state === "draft"
        ? html`
            <button
              type="button" class="peart-button peart-button--secondary peart-finding-delete"
              ?disabled=${this._deleting} @click=${this._delete}
            >
              ${this.t("findingEditor.deleteButton")}
            </button>
          `
        : ""}

      ${this._renderContentReadOnly()}
    `;
  }

  _renderContentReadOnly() {
    const f = this._finding;
    const fields = fieldLabels();
    return html`
      <dl class="peart-finding-content">
        ${CONTENT_FIELD_KEYS.map(
          (key) => html`
            <dt>${fields[key] ?? key}</dt>
            <dd>${f[key] || "—"}</dd>
          `,
        )}
      </dl>
    `;
  }

  /** Fase 20's own fix for "abre outro formulário e aí tem que clicar em editar, tem que ser na
   * mesma tela": this used to be a bare "Editing" heading with no badges at all -- the read-only
   * view's own severity/class/state/remediation strip disappeared the moment editing started, which
   * is what made switching into edit feel like leaving for a different screen rather than the same
   * one becoming interactive. Reusing _renderMeta here (fed live severity/class/remediation_due_days
   * off _form, since those three are directly editable right below) is what keeps it, unbroken,
   * through that transition. */
  _renderEditor() {
    const fields = fieldLabels();
    return html`
      <div class="peart-finding-header">
        <h2>${this._finding.display_id} — ${this._form.title || this._finding.title}</h2>
        ${this._renderMeta({
          severity: /** @type {string} */ (this._form.severity), severityAdjusted: null,
          cls: /** @type {string} */ (this._form.class),
          remediationDueDays: /** @type {number|string|null} */ (this._form.remediation_due_days),
        })}
        <span class="peart-finding-dirty-indicator">${this._isDirty ? this.t("findingEditor.dirty") : this.t("findingEditor.clean")}</span>
      </div>

      ${this._saveError ? html`<p class="peart-finding-lock-conflict">${this._saveError}</p>` : ""}
      ${this._deleteError ? html`<p class="peart-finding-lock-conflict">${this._deleteError}</p>` : ""}

      <form class="peart-finding-form" @submit=${(/** @type {Event} */ e) => e.preventDefault()}>
        <div class="peart-field--wide peart-form-2col">
          ${this._renderInput("title", fields.title, { required: true })}
          ${this._renderTextarea("executive_summary", fields.executive_summary)}
        </div>
        <div class="peart-field--wide peart-form-2col">
          ${this._renderTextarea("technical_description", fields.technical_description)}
          ${this._renderTextarea("recommendation", fields.recommendation)}
        </div>
        ${this._renderSelect("class", fields.class, classLabels(), { required: true })}
        ${this._renderSelect("severity", fields.severity, severityLabels(), { required: true })}
        ${this._form.class === "vulnerability"
          ? html`
              ${this._renderInput("cvss_vector", fields.cvss_vector)}
              ${this._renderInput("cvss_score", fields.cvss_score, { type: "number" })}
            `
          : ""}
        ${this._renderInput("remediation_due_days", fields.remediation_due_days, {
          type: "number", hint: this.t("field.remediationDueDaysHint"),
        })}
        ${this._renderExtraFieldsToggle(fields)}
      </form>

      <div class="peart-finding-actions">
        <button
          type="button"
          class="peart-button peart-button--primary peart-finding-save"
          ?disabled=${this._saving}
          @click=${this._save}
        >
          ${this._saving ? this.t("common.saving") : this.t("common.save")}
        </button>
        <button type="button" class="peart-button peart-button--secondary peart-finding-stop-editing" @click=${this._stopEditing}>
          ${this.t("findingEditor.finishEditing")}
        </button>
        ${this._finding.publication_state === "draft"
          ? html`
              <button
                type="button" class="peart-button peart-button--secondary peart-finding-delete"
                ?disabled=${this._deleting} @click=${this._delete}
              >
                ${this.t("findingEditor.deleteButton")}
              </button>
            `
          : ""}
      </div>
    `;
  }

  /**
   * @param {string} key @param {string} label
   * @param {{type?: string, required?: boolean, hint?: string}} [options]
   */
  _renderInput(key, label, options = {}) {
    const { type = "text", required = false, hint = "" } = options;
    return html`
      <label class="peart-field">
        <span>${label}${required ? " *" : ""}${hint ? html`<span class="peart-field-hint-icon" title=${hint}>?</span>` : ""}</span>
        <input
          type=${type}
          name=${key}
          .value=${this._form[key] ?? ""}
          ?required=${required}
          @input=${(/** @type {Event} */ e) => this._setField(key, /** @type {HTMLInputElement} */ (e.target).value)}
        />
        ${this._fieldError(key) ? html`<span class="peart-field-error">${this._fieldError(key)}</span>` : ""}
      </label>
    `;
  }

  /** @param {string} key @param {string} label */
  _renderTextarea(key, label) {
    return html`
      <label class="peart-field">
        <span>${label}</span>
        ${this._renderTextareaControl(key)}
      </label>
    `;
  }

  /** @param {string} key */
  _renderTextareaControl(key) {
    return html`
      <textarea
        class="peart-textarea-autogrow"
        name=${key}
        .value=${this._form[key] ?? ""}
        @input=${(/** @type {Event} */ e) => this._setField(key, /** @type {HTMLTextAreaElement} */ (e.target).value)}
      ></textarea>
      ${this._fieldError(key) ? html`<span class="peart-field-error">${this._fieldError(key)}</span>` : ""}
    `;
  }

  /** Fase 21's own "Campos extra": one toggle for the whole remainder of CONTENT_FIELD_KEYS
   * (Defense note through Presentation notes), open or closed together rather than one button per
   * field (task 16.4's original shape). _form already holds every one of these regardless of
   * whether this is currently expanded, so collapsing it never clears or omits anything from the
   * next save -- the button only ever controls what is on screen. */
  _renderExtraFieldsToggle(fields) {
    const extraKeys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT);
    const hasContent = extraKeys.some((key) => Boolean(this._form[key]));
    return html`
      <div class="peart-field--wide">
        <button
          type="button"
          class="peart-button peart-button--secondary peart-finding-toggle-extra-fields"
          aria-expanded=${this._showExtraFields}
          @click=${this._toggleExtraFields}
        >
          ${this.t("findingEditor.extraFieldsButton")}
          ${hasContent ? html`<span class="peart-finding-collapsible-field-indicator">${this.t("findingEditor.hasContentIndicator")}</span>` : ""}
        </button>
      </div>
      ${this._showExtraFields
        ? html`
            <div class="peart-field--wide peart-form-2col">
              ${extraKeys.map((key) => this._renderTextarea(key, fields[key] ?? key))}
            </div>
          `
        : ""}
    `;
  }

  /**
   * @param {string} key @param {string} label @param {Record<string, string>} options
   * @param {{required?: boolean}} [config]
   */
  _renderSelect(key, label, options, config = {}) {
    const { required = false } = config;
    return html`
      <label class="peart-field">
        <span>${label}${required ? " *" : ""}</span>
        <select
          name=${key}
          ?required=${required}
          @change=${(/** @type {Event} */ e) => this._setField(key, /** @type {HTMLSelectElement} */ (e.target).value)}
        >
          ${Object.entries(options).map(
            ([value, text]) => html`<option value=${value} ?selected=${this._form[key] === value}>${text}</option>`,
          )}
        </select>
        ${this._fieldError(key) ? html`<span class="peart-field-error">${this._fieldError(key)}</span>` : ""}
      </label>
    `;
  }
}

customElements.define("peart-finding-editor", PeartFindingEditor);
