// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { REPORT_LOCALE_LABELS, assetKindLabels, engagementStatusLabels, testTypeLabels } from "../labels.js";
import { DEFAULT_TEXTAREA_SIZE_CLASS, applyRememberedHeights, rememberHeightOnResize } from "../textarea-size.js";
import "./list-state.js";
import "./import-findings.js";

// The nine report narrative fields task 2a/2b gave a two-state model (empty engagement value ->
// installation default; non-empty -> overrides it). scope_text/methodology_text are deliberately
// absent: those two are always per-engagement, with no installation-wide default to inherit from,
// and stay exactly as they were before task 2c. defaultKey is the matching property
// api.getInstallationSettings() returns (task 2b); labelKey reuses field.* as-is, per the task's own
// instruction not to word the same field two different ways depending which screen edits it.
const NARRATIVE_FIELDS = [
  {
    key: "report_opening_title", defaultKey: "default_report_opening_title",
    labelKey: "field.reportOpeningTitle", id: "report-opening-title", multiline: false,
  },
  {
    key: "report_opening_text", defaultKey: "default_report_opening_text",
    labelKey: "field.reportOpeningText", id: "report-opening-text", multiline: true,
  },
  {
    key: "confidentiality_text", defaultKey: "default_confidentiality_text",
    labelKey: "field.confidentialityText", id: "confidentiality-text", multiline: true,
  },
  {
    key: "scope_limitations_text", defaultKey: "default_scope_limitations_text",
    labelKey: "field.scopeLimitationsText", id: "scope-limitations-text", multiline: true,
  },
  {
    key: "test_type_notes", defaultKey: "default_test_type_notes",
    labelKey: "field.testTypeNotes", id: "test-type-notes", multiline: true,
  },
  {
    key: "objective_text", defaultKey: "default_objective_text",
    labelKey: "field.objectiveText", id: "objective-text", multiline: true,
  },
  {
    key: "legal_notes_text", defaultKey: "default_legal_notes_text",
    labelKey: "field.legalNotesText", id: "legal-notes-text", multiline: true,
  },
  {
    key: "contact_info_text", defaultKey: "default_contact_info_text",
    labelKey: "field.contactInfoText", id: "contact-info-text", multiline: true,
  },
  {
    key: "conclusion_text", defaultKey: "default_conclusion_text",
    labelKey: "field.conclusionText", id: "conclusion-text", multiline: true,
  },
];

/** @param {string} key */
function narrativeField(key) {
  const field = NARRATIVE_FIELDS.find((f) => f.key === key);
  if (!field) throw new Error(`no narrative field named ${key}`);
  return field;
}

// The three compliance-framework identifiers task SELECTION-1's own store.GetEnabledComplianceFrameworks
// and api.getEngagementComplianceFrameworks/setEngagementComplianceFrameworks deal in verbatim
// (internal/compliance's own FrameworkNIST80053/FrameworkLGPD/FrameworkGDPR Go constants) -- a fixed
// three, not a catalogue to list and paginate the way _allFrameworks (taxonomy adoption) is, so they
// are hardcoded here rather than fetched, the same "no shared frontend constants module yet" precedent
// finding-editor.js's own inline "NIST-800-53" literal already set.
const COMPLIANCE_FRAMEWORK_NIST = "NIST-800-53";
const COMPLIANCE_FRAMEWORK_LGPD = "LGPD";
const COMPLIANCE_FRAMEWORK_GDPR = "GDPR";

/**
 * PeartEngagementDetail is task 12.1's own "o engagement precisa ser editável": GET/PATCH
 * /engagements/{id} and GET/POST/PATCH/DELETE /engagements/{id}/assets/{assetId} have existed,
 * tested, since the earliest engagement-level routes, but no screen anywhere read or wrote title,
 * status, dates, timezone, report locale, scope or methodology text, and no screen let an asset be
 * edited or removed once created -- web/js/components/finding-create.js (task 11.1) can only ever
 * create one, as a forced first step, never manage the list afterwards. Reached from
 * PeartEngagementPanel's own new "detail" link, `?id=` the same convention
 * web/portal/js/components/engagement-detail.js already uses for its own, unrelated page (ADR 0007:
 * no code shared between the two).
 *
 * The engagement edit form uses FormData on submit, not a state property per field, the same
 * pattern web/js/components/library-list.js already established for its own per-row edit form:
 * a toggled, single-shot form has no reason to keep every field's value in reactive state just to
 * read it back out once on submit. Asset management mirrors that same file's create-then-list,
 * inline-edit-per-row shape.
 *
 * Left deliberately out of this task, each its own real gap: engagement members
 * (GET/PUT /engagements/{id}/members -- docs/security.md section 3.4's own "quem não é membro não
 * vê o engajamento" has no interface path to grant that membership at all), attack chains, and
 * generating or listing a generated report. Purge (task PURGE-UI) is the danger zone below.
 *
 * Task 2c makes the two-state model (task 2a/2b) explicit for the nine narrative fields:
 * _narrativeFieldValues tracks each field's own current, possibly-unsaved content (seeded from the
 * engagement when editing starts, in _startEditing), independently of the FormData-on-submit
 * pattern _submitEdit still uses unchanged -- the save contract does not change, only the fields
 * become controlled inputs so their own indicator (inheriting/overriding) reacts to typing, not just
 * to what was last saved. _installationDefaults is the same GET /installation-settings response
 * PeartInstallationSettings itself reads, loaded once here too, since only it can say what a field
 * currently inherits when it is empty.
 *
 * Task TOAST-2: every <form> submit here (_submitEdit, _submitCreateAsset, _submitEditAsset) keeps
 * its own inline formError on failure and adds a success toast. The report image controls (upload/
 * remove/position, no <form>) and _deleteAsset (a button, not a submit) move both directions to the
 * toast, the same "sem formulário" rule installation-settings.js's own image controls already
 * follow -- this._coverError/_headerError/_positionError are gone. _createAssetError keeps meaning
 * only the create form's own failure now; _deleteAsset no longer writes to it.
 *
 * Task CLONE-B2b ties CLONE-A2's own clone button into the rest of the flow: _cloneEngagement's own
 * navigation below carries edit=1&clonedFrom=<source id>, read back out in the constructor, so a
 * fresh clone opens straight into edit mode (rename, fix the dates) with a notice and CLONE-B2a's own
 * <peart-import-findings> already pointed at the engagement it was duplicated from.
 */
export class PeartEngagementDetail extends BaseElement {
  static properties = {
    /**
     * Which part of this surface to render: "edit", "assets", "settings", or "all" (the default).
     * An attribute, not state, because the caller decides it in markup and never changes it after --
     * the same way this element already reads its engagement id from the URL rather than being told.
     */
    section: { type: String },
    _status: { state: true },
    _engagement: { state: true },
    _editing: { state: true },
    _saving: { state: true },
    _saveError: { state: true },
    _assets: { state: true },
    _assetsStatus: { state: true },
    _assetName: { state: true },
    _assetKind: { state: true },
    _assetKindOther: { state: true },
    _assetTestType: { state: true },
    _assetScopeText: { state: true },
    _creatingAsset: { state: true },
    _createAssetError: { state: true },
    _editingAssetId: { state: true },
    _assetEditSaving: { state: true },
    _assetEditError: { state: true },
    _coverBust: { state: true },
    _headerBust: { state: true },
    _positionSaving: { state: true },
    _narrativeFieldValues: { state: true },
    _installationDefaults: { state: true },
    _isAdmin: { state: true },
    _roleKnown: { state: true },
    _cloning: { state: true },
    _cloneError: { state: true },
    _purgeCode: { state: true },
    _purging: { state: true },
    _purgeError: { state: true },
    _discarding: { state: true },
    // Task PAINEL: lead assignment and framework adoption move here from the now-retired
    // PeartEngagementPanel (web/js/components/engagement-panel.js, no longer mounted anywhere),
    // where they were the only UI either capability had. _users mirrors that element's own
    // admin-only load; the framework fields mirror its own toggle-checklist-save shape exactly.
    _users: { state: true },
    _members: { state: true },
    _membersStatus: { state: true },
    _memberIds: { state: true },
    _leadId: { state: true },
    _membersSaving: { state: true },
    _membersError: { state: true },
    _allFrameworks: { state: true },
    _frameworksExpanded: { state: true },
    _expandedFrameworkIds: { state: true },
    _frameworksSaving: { state: true },
    _frameworksError: { state: true },
    // Task SELECTION-3: the engagement's own compliance-framework opt-in (NIST always on, LGPD/GDPR
    // toggleable) -- a distinct concept from the taxonomy adoption above (WSTG/ASVS coverage vs.
    // which crosswalks the report presents), so its own state mirrors the taxonomy block's shape
    // rather than sharing it.
    _complianceEnabled: { state: true },
    _complianceOptIn: { state: true },
    _complianceExpanded: { state: true },
    _complianceSaving: { state: true },
    _complianceError: { state: true },
    // Its own status, not the page's (task COMPLIANCE-CHECKLIST-DOES-NOT-CLAIM-COMPLETENESS): _status
    // turns "ready" once the engagement itself is read, while this set is a second request that
    // resolves later. Sharing _status is what made a list that did not know yet look like a list with
    // nothing to show.
    _complianceStatus: { state: true },
  };

  constructor() {
    super();
    /** @type {"all"|"edit"|"assets"|"settings"} */
    this.section = "all";
    this._status = "loading";
    /** @type {import("../api.js").Engagement | null} */
    this._engagement = null;
    this._editing = false;
    this._saving = false;
    this._saveError = "";
    /** @type {import("../api.js").Asset[]} */
    this._assets = [];
    this._assetsStatus = "loading";
    this._assetName = "";
    /** @type {import("../api.js").AssetKind} */
    this._assetKind = "web_app";
    this._assetKindOther = "";
    this._assetTestType = "";
    this._assetScopeText = "";
    this._creatingAsset = false;
    this._createAssetError = "";
    this._editingAssetId = "";
    this._assetEditSaving = false;
    this._assetEditError = "";
    this._coverBust = 0;
    this._headerBust = 0;
    this._positionSaving = false;
    /** @type {Record<string, string>} */
    this._narrativeFieldValues = {};
    /** @type {import("../api.js").InstallationSettings | null} */
    this._installationDefaults = null;
    this._isAdmin = false;
    this._roleKnown = false;
    this._cloning = false;
    this._cloneError = "";
    this._purgeCode = "";
    this._purging = false;
    this._purgeError = "";
    this._discarding = false;
    /** @type {import("../api.js").User[]} */
    this._users = [];
    /** @type {import("../api.js").EngagementMember[]} */
    this._members = [];
    this._membersStatus = "loading";
    /** Checked boxes, as a Set so the radio can ask about one id without scanning a list. */
    this._memberIds = new Set();
    /** @type {string | null} */
    this._leadId = null;
    this._membersSaving = false;
    this._membersError = "";
    /** @type {import("../api.js").Framework[]} */
    this._allFrameworks = [];
    this._frameworksExpanded = false;
    /** @type {Set<string>} */
    this._expandedFrameworkIds = new Set();
    this._frameworksSaving = false;
    this._frameworksError = "";
    // NIST is always present even before the first load resolves -- the implicit-always-on baseline
    // (SELECTION-1's own model), never a state a failed or pending load should leave unrepresented.
    /** @type {string[]} */
    this._complianceEnabled = [COMPLIANCE_FRAMEWORK_NIST];
    /** @type {Set<string>} */
    this._complianceOptIn = new Set();
    this._complianceExpanded = false;
    this._complianceSaving = false;
    this._complianceError = "";
    /** @type {"loading"|"ready"|"error"} */
    this._complianceStatus = "loading";
    const params = new URLSearchParams(window.location.search);
    this._engagementId = params.get("id") ?? "";
    // Task CLONE-B2b's own two URL params, set only by _cloneEngagement's own navigation below, never
    // typed by a user: openInEditOnLoad (edit=1) and _clonedFromId (clonedFrom=<source id>) are what
    // let a fresh clone open ready to be renamed, instead of the summary view every other visit here
    // lands on. Neither is `state`: both are read once, before the first render, and only ever drive
    // _editing (already reactive) and the notice/preselected-source below, which _clonedFromId itself
    // -- read directly in render -- covers without needing its own separate reactive property.
    this._openInEditOnLoad = params.get("edit") === "1";
    this._clonedFromId = params.get("clonedFrom") ?? "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    if (!this._engagementId) {
      this._status = "error";
      return;
    }
    await this._load();
    // _openInEditOnLoad (edit=1/clonedFrom in the URL) starts editing unconditionally, admin or not
    // -- the same pre-existing, accepted exception it has always been (a manually typed link, not
    // the ordinary click-through path every visitor takes, unlike the "edit" drawer's own new
    // default below, which does wait to know _isAdmin first). See _loadSession's own doc comment for
    // why that default cannot be applied here, synchronously, alongside this one.
    if (this._openInEditOnLoad && this._engagement) {
      this._startEditing();
    }
    this._loadAssets();
    this._loadMembers();
    this._loadInstallationDefaults();
    this._loadSession();
    this._loadEngagementFrameworks();
    this._loadComplianceFrameworks();
  }

  // Which frameworks this engagement has already adopted -- loaded unconditionally, unlike
  // engagement-panel.js's own former lazy, per-row load on expand: this page is already scoped to
  // one engagement, so there is no list of rows to spare the cost for, and both the read-only
  // display (every role) and the edit checklist (admin, pre-checked) need this before render.
  async _loadEngagementFrameworks() {
    try {
      const adopted = await api.listEngagementFrameworks(this._engagementId);
      this._expandedFrameworkIds = new Set(adopted.map((f) => f.id));
    } catch {
      // Left empty: the same "nothing to show" state as an engagement with no framework adopted.
    }
  }

  // Task SELECTION-3: the engagement's own compliance-framework opt-in, loaded unconditionally like
  // _loadEngagementFrameworks above -- both the read-only summary (every role) and the edit
  // checklist (admin) need it before render. GET .../compliance-frameworks is Authenticated(), not
  // AdminOnly(); the UI gates the edit checklist to admin anyway (this section's own doc comment on
  // _renderComplianceFrameworks explains why), deliberately narrower than the API allows.
  async _loadComplianceFrameworks() {
    try {
      const result = await api.getEngagementComplianceFrameworks(this._engagementId);
      this._complianceEnabled = result.frameworks;
      this._complianceOptIn = new Set(result.frameworks.filter((f) => f !== COMPLIANCE_FRAMEWORK_NIST));
      this._complianceStatus = "ready";
    } catch {
      // The screen stays up and NIST stays on it -- that tolerance is deliberate and kept. What ends
      // here is the failure passing for an answer: a read that did not happen said "no opt-in", which
      // is a claim about this engagement's own report that nobody made.
      this._complianceStatus = "error";
    }
  }

  /** @param {?string} userId */
  _userDisplayName(userId) {
    if (!userId) return "—";
    return this._users.find((u) => u.id === userId)?.display_name ?? "—";
  }

  /** @param {string} frameworkId @param {boolean} checked */
  _toggleFrameworkChecked(frameworkId, checked) {
    const next = new Set(this._expandedFrameworkIds);
    if (checked) next.add(frameworkId);
    else next.delete(frameworkId);
    this._expandedFrameworkIds = next;
  }

  async _saveFrameworks() {
    this._frameworksSaving = true;
    this._frameworksError = "";
    try {
      await api.replaceEngagementFrameworks(this._engagementId, Array.from(this._expandedFrameworkIds));
      this._frameworksExpanded = false;
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this._frameworksError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._frameworksSaving = false;
    }
  }

  /** @param {string} framework @param {boolean} checked */
  _toggleComplianceChecked(framework, checked) {
    const next = new Set(this._complianceOptIn);
    if (checked) next.add(framework);
    else next.delete(framework);
    this._complianceOptIn = next;
  }

  // NIST never enters the request: setEngagementComplianceFrameworks accepts only the opt-in set
  // (LGPD/GDPR), and _complianceOptIn itself never holds NIST (_toggleComplianceChecked is only ever
  // wired to the LGPD/GDPR checkboxes, never the disabled NIST one). The response is the resulting
  // full enabled set, NIST included, so _complianceEnabled is set from it directly rather than
  // re-derived locally -- unlike _saveFrameworks' own taxonomy save, which has no such response to
  // read back and instead trusts its own already-mutated local state.
  async _saveComplianceFrameworks() {
    // Guarded here as well as by the disabled button: this write replaces the whole set, so saving
    // over a set that never arrived silently drops whatever was already opted in.
    if (this._complianceStatus !== "ready") return;
    this._complianceSaving = true;
    this._complianceError = "";
    try {
      const result = await api.setEngagementComplianceFrameworks(this._engagementId, Array.from(this._complianceOptIn));
      this._complianceEnabled = result.frameworks;
      this._complianceExpanded = false;
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this._complianceError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._complianceSaving = false;
    }
  }

  /** Task SIZE-MEM-2's own applyRememberedHeights (web/js/textarea-size.js): idempotent per
   * element/key pair, so calling it on every render (every keystroke in the narrative form, once
   * editing) is cheap and correctly picks up the ten content textareas -- the eight multiline
   * narrative fields (_renderNarrativeField) plus scope_text and methodology_text -- only once
   * _editing actually renders them at all. */
  updated() {
    applyRememberedHeights(this);
  }

  // Editar and Duplicar are both admin-only (PATCH /engagements and POST .../clone are both
  // AdminOnly() -- task CLONE-A2 closes the pre-existing gap where a pentester saw "Editar" and got
  // a 403 on click). Mirrors PeartEngagementPanel's own connectedCallback: not fatal on failure, the
  // same "no session at all just means the buttons stay hidden" reasoning that element already uses,
  // since PeartHeaderIdentity's own guard is what actually redirects an unauthenticated request.
  async _loadSession() {
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
      if (this._isAdmin) {
        this._users = await api.collectAllPages(api.listUsers());
      }
    } catch {
      this._isAdmin = false;
    }
    // Set on both paths: "the role is known" and "the role is admin" are different facts, and the
    // sections this element conditions are drawn from the second while only the first says the
    // question has been asked at all.
    this._roleKnown = true;
    // Task ENGAGEMENT-EDIT-DRAWER-RESET: the "edit" drawer's own default is the form, but only once
    // _isAdmin is actually known, and only for an admin -- a non-admin has no route to a successful
    // save (PATCH /engagements is AdminOnly()), so defaulting them into an editable-looking form
    // would be CLONE-A2's own "sees Editar, gets a 403 on click" confusion moved from a button onto
    // the whole form, reached by the dashboard's own unconditional (not admin-gated) "Edit" trigger
    // instead of a manually typed link. connectedCallback's own _openInEditOnLoad check runs earlier
    // and unconditionally, since that path (edit=1/clonedFrom) has always been that one accepted
    // exception. !this._editing guards against overriding a session that has already started editing
    // by the time this resolves (_openInEditOnLoad above, or a very fast click on the summary's own
    // Editar before this settles).
    if (this._isAdmin && this.section === "edit" && !this._editing && this._engagement) {
      this._startEditing();
    }
    // GET /frameworks is Authenticated(), not AdminOnly() (engagement-panel.js's own former doc
    // comment on the same load): any role may see the installation's own catalogue, needed to
    // resolve an adopted framework's own name for the read-only list every role sees.
    try {
      this._allFrameworks = await api.collectAllPages(api.listFrameworks());
    } catch {
      // A framework catalogue that fails to load leaves the adopted-frameworks list empty; the
      // rest of the page still works.
    }
  }

  // Not fatal on failure: a pentester who cannot read installation-settings (there is no such
  // restriction today, but nothing here assumes there never will be) simply sees no inheriting/
  // overriding indicator at all, the same as an installation with every default still unset.
  async _loadInstallationDefaults() {
    try {
      this._installationDefaults = await api.getInstallationSettings();
    } catch {
      this._installationDefaults = null;
    }
  }

  async _load() {
    this._status = "loading";
    try {
      this._engagement = await api.getEngagement(this._engagementId);
      this._status = "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {Event} event */
  async _uploadCoverImage(event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    try {
      this._engagement = await api.uploadEngagementCoverImage(this._engagementId, file);
      this._coverBust += 1;
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  async _removeCoverImage() {
    try {
      await api.deleteEngagementCoverImage(this._engagementId);
      this._coverBust += 1;
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {Event} event */
  async _uploadHeaderImage(event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    try {
      this._engagement = await api.uploadEngagementHeaderImage(this._engagementId, file);
      this._headerBust += 1;
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  async _removeHeaderImage() {
    try {
      await api.deleteEngagementHeaderImage(this._engagementId);
      this._headerBust += 1;
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {Event} event */
  async _changeHeaderPosition(event) {
    const value = /** @type {HTMLSelectElement} */ (event.target).value;
    const position = /** @type {("left"|"right")|null} */ (value === "" ? null : value);
    this._positionSaving = true;
    try {
      this._engagement = await api.setEngagementHeaderImagePosition(this._engagementId, position);
      this.notify(this.t("common.updatedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    } finally {
      this._positionSaving = false;
    }
  }

  async _loadAssets() {
    this._assetsStatus = "loading";
    try {
      this._assets = await api.listAssets(this._engagementId);
      this._assetsStatus = this._assets.length === 0 ? "empty" : "ready";
    } catch {
      this._assetsStatus = "error";
    }
  }

  /**
   * The membership the engagement has now, and the selection the form starts from.
   *
   * The two are separate on purpose: _members is what the server last said, used to show who is on
   * the engagement to anyone who may look, and _memberIds/_leadId are what the admin is editing.
   * Reloading replaces both, so a failed save leaves the boxes as the person left them and a
   * successful one re-seeds them from what was actually written.
   */
  async _loadMembers() {
    this._membersStatus = "loading";
    try {
      this._members = await api.listEngagementMembers(this._engagementId);
      this._memberIds = new Set(this._members.map((m) => m.user_id));
      this._leadId = /** @type {import("../api.js").Engagement | null} */ (this._engagement)?.lead_user_id ?? null;
      this._membersStatus = "ready";
    } catch {
      this._membersStatus = "error";
    }
  }

  /** Internal accounts only: a portal account cannot hold an internal session, so it cannot be a
   * member, and the server refuses one with a field error rather than silently dropping it.
   *
   * A deactivated account is offered all the same, marked and with its checkbox refusing the
   * gesture, rather than withheld: in a small consultancy the name is known, and a silent absence
   * asks "where did so-and-so go" instead of answering it.
   *
   * The predicate is deactivated_at, never is_active (ADR 0025). An invited pentester is inactive
   * until they enroll and a lost device puts an enrolled one back there, so gating on is_active
   * would make assigning a new hire before their first login impossible -- the ordinary way a team
   * is set up, and the reason store.requireInternalMember deliberately does not check that column
   * either. Those two are offered unmarked and tickable; only the withdrawn account is refused.
   *
   * Unticking is not what this blocks, because a disabled checkbox keeps its state and _memberIds
   * is what the save sends: somebody already assigned stays assigned, which is the contract. What
   * it blocks is adding them to a new engagement. Removing them is the members list's own gesture
   * and is not this control. */
  _assignableUsers() {
    return this._users.filter((u) => u.kind === "internal");
  }

  /** @param {string} userId @param {boolean} checked */
  _toggleMember(userId, checked) {
    const next = new Set(this._memberIds);
    if (checked) {
      next.add(userId);
    } else {
      next.delete(userId);
    }
    this._memberIds = next;
    // Unchecking the lead does not silently clear the label: the radio simply has no selection, and
    // the server refuses the save asking for the new lead. Clearing is the explicit "no lead" radio.
    this.requestUpdate();
  }

  async _saveMembers() {
    this._membersError = "";
    this._membersSaving = true;
    try {
      const userIds = [...this._memberIds];
      this._members = await api.replaceEngagementMembers(this._engagementId, userIds, this._leadId);
      this._memberIds = new Set(this._members.map((m) => m.user_id));
      // The engagement in hand still carries the lead it had before this write, and the summary
      // above reads it: refetch rather than patch the field by hand, so what is on screen is what
      // the server stored.
      this._engagement = await api.getEngagement(this._engagementId);
      this._membersStatus = "ready";
      // The toast is the only sign a save happened: the table comes back with exactly the boxes the
      // person ticked, so nothing on screen changes, and the button's own disabled state blinks past
      // too fast to read. Every other write in this element says so the same way.
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      // The error stays inline, in _membersError with role="alert", rather than becoming a toast:
      // the refusal a person meets here names which box to fix, and it has to still be on screen
      // while they fix it.
      this._membersError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._membersSaving = false;
    }
  }

  /**
   * Who is on the engagement, and who leads it, in one form and one request.
   *
   * One request because the two cannot be written apart: the lead has to be a member, and two
   * requests would make a moment where the engagement is in the state this screen exists to end
   * (task THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT). A checkbox grants visibility; the radio beside it
   * names the lead among the people checked, which is why the radio for an unchecked person is
   * disabled rather than hidden -- hiding it would make the row jump as boxes are ticked.
   */
  _renderMembersSection() {
    return html`
      <h3>${this.t("members.heading")}</h3>
      ${this._membersStatus === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("members.loading")}></peart-list-state>`
        : ""}
      ${this._membersStatus === "error"
        ? html`<peart-list-state
            state="error" message=${this.t("members.loadError")} @peart-retry=${this._loadMembers}
          ></peart-list-state>`
        : ""}
      ${this._membersStatus === "ready" ? this._renderMembersBody() : ""}
    `;
  }

  _renderMembersBody() {
    if (!this._isAdmin) {
      return this._members.length === 0
        ? html`<peart-list-state state="empty" message=${this.t("members.empty")}></peart-list-state>`
        : html`<ul class="peart-member-list">
            ${this._members.map(
              (m) => html`<li data-user-id=${m.user_id}>
                ${m.display_name}
                ${m.deactivated_at === null
                  ? ""
                  : html`<span class="peart-status-dot peart-status-dot--inactive"
                      >${this.t("members.deactivatedLabel")}</span
                    >`}
              </li>`,
            )}
          </ul>`;
    }
    const users = this._assignableUsers();
    return html`
      <p class="peart-form-hint">${this.t("members.hint")}</p>
      ${this._membersError ? html`<p class="peart-form-error" role="alert">${this._membersError}</p>` : ""}
      <table class="peart-table peart-member-table">
        <thead>
          <tr>
            <th scope="col">${this.t("members.columnMember")}</th>
            <th scope="col">${this.t("members.columnName")}</th>
            <th scope="col">${this.t("members.columnStatus")}</th>
            <th scope="col">${this.t("panel.leadLabel")}</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td></td>
            <td>${this.t("panel.leadUnassigned")}</td>
            <td></td>
            <td>
              <input
                type="radio" name="lead" value="" .checked=${this._leadId === null}
                aria-label=${this.t("panel.leadUnassigned")}
                @change=${() => {
                  this._leadId = null;
                }}
              />
            </td>
          </tr>
          ${users.map(
            (u) => html`
              <tr data-user-id=${u.id}>
                <td>
                  <input
                    type="checkbox" name="member" value=${u.id} .checked=${this._memberIds.has(u.id)}
                    ?disabled=${u.deactivated_at !== null} aria-label=${u.display_name}
                    @change=${(/** @type {Event} */ ev) =>
                      this._toggleMember(u.id, /** @type {HTMLInputElement} */ (ev.target).checked)}
                  />
                </td>
                <td>${u.display_name}</td>
                <td>
                  ${u.deactivated_at === null
                    ? ""
                    : html`<span class="peart-status-dot peart-status-dot--inactive"
                        >${this.t("members.deactivatedLabel")}</span
                      >`}
                </td>
                <td>
                  <input
                    type="radio" name="lead" value=${u.id} .checked=${this._leadId === u.id}
                    ?disabled=${!this._memberIds.has(u.id)} aria-label=${u.display_name}
                    @change=${() => {
                      this._leadId = u.id;
                    }}
                  />
                </td>
              </tr>
            `,
          )}
        </tbody>
      </table>
      <button
        class="peart-button peart-button--primary" type="button" data-action="save-members"
        ?disabled=${this._membersSaving}
        @click=${this._saveMembers}
      >
        ${this.t("common.save")}
      </button>
    `;
  }

  /** @param {SubmitEvent} event */
  async _submitEdit(event) {
    event.preventDefault();
    const form = /** @type {HTMLFormElement} */ (event.target);
    const data = new FormData(form);
    this._saveError = "";
    this._saving = true;
    try {
      // Date/datetime fields left empty are omitted, not sent as an empty string: EngagementInput's
      // own PATCH semantics treat an absent field as "leave unchanged", and there is no way to clear
      // one of these back to unset from this form yet.
      //
      // lead_user_id is not sent at all, and the route would refuse it if it were (task
      // THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT). It moved to the members section, because choosing a lead
      // from every internal account -- which this form did -- is what produced engagements whose own
      // lead was not a member and therefore could not see them.
      const optional = (/** @type {string} */ name) => /** @type {string} */ (data.get(name)) || undefined;
      this._engagement = await api.updateEngagement(this._engagementId, {
        client_id: this._engagement?.client_id ?? "",
        title: /** @type {string} */ (data.get("title")),
        status: /** @type {import("../api.js").EngagementStatus} */ (data.get("status")),
        starts_on: optional("starts_on"),
        ends_on: optional("ends_on"),
        test_window_start: optional("test_window_start"),
        test_window_end: optional("test_window_end"),
        timezone: optional("timezone"),
        report_locale: optional("report_locale"),
        scope_text: /** @type {string} */ (data.get("scope_text") ?? ""),
        methodology_text: /** @type {string} */ (data.get("methodology_text") ?? ""),
        report_opening_title: /** @type {string} */ (data.get("report_opening_title") ?? ""),
        report_opening_text: /** @type {string} */ (data.get("report_opening_text") ?? ""),
        confidentiality_text: /** @type {string} */ (data.get("confidentiality_text") ?? ""),
        scope_limitations_text: /** @type {string} */ (data.get("scope_limitations_text") ?? ""),
        test_type_notes: /** @type {string} */ (data.get("test_type_notes") ?? ""),
        objective_text: /** @type {string} */ (data.get("objective_text") ?? ""),
        legal_notes_text: /** @type {string} */ (data.get("legal_notes_text") ?? ""),
        contact_info_text: /** @type {string} */ (data.get("contact_info_text") ?? ""),
        conclusion_text: /** @type {string} */ (data.get("conclusion_text") ?? ""),
      });
      this._editing = false;
      // The clone is committed the moment the first save succeeds: this._clonedFromId's own reasoning
      // comment (constructor) already covers why reading it fresh in render is enough for the cancel
      // button to revert to a plain "Dispensar" next time the form opens, without declaring it
      // reactive here too. The URL loses clonedFrom/edit as well, so a reload cannot resurrect
      // "Descartar duplicata" for an engagement that is no longer a fresh, unsaved duplicate.
      this._clonedFromId = "";
      history.replaceState(null, "", "/engagement.html?id=" + this._engagementId);
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this._saveError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._saving = false;
    }
  }

  /** @param {SubmitEvent} event */
  async _submitCreateAsset(event) {
    event.preventDefault();
    this._createAssetError = "";
    this._creatingAsset = true;
    try {
      await api.createAsset(this._engagementId, {
        name: this._assetName,
        kind: this._assetKind,
        kind_other: this._assetKind === "other" ? this._assetKindOther : undefined,
        test_type: this._assetTestType || undefined,
        scope_text: this._assetScopeText || undefined,
      });
      this._assetName = "";
      this._assetKindOther = "";
      this._assetTestType = "";
      this._assetScopeText = "";
      await this._loadAssets();
      this.notify(this.t("common.createdToast"));
    } catch (err) {
      this._createAssetError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creatingAsset = false;
    }
  }

  /** @param {import("../api.js").Asset} asset */
  _startEditAsset(asset) {
    this._editingAssetId = asset.id;
    this._assetEditError = "";
  }

  /** @param {SubmitEvent} event @param {import("../api.js").Asset} asset */
  async _submitEditAsset(event, asset) {
    event.preventDefault();
    const form = /** @type {HTMLFormElement} */ (event.target);
    const data = new FormData(form);
    this._assetEditError = "";
    this._assetEditSaving = true;
    try {
      const kind = /** @type {import("../api.js").AssetKind} */ (data.get("kind"));
      await api.updateAsset(this._engagementId, asset.id, {
        name: /** @type {string} */ (data.get("name")),
        kind,
        kind_other: kind === "other" ? /** @type {string} */ (data.get("kind_other")) : undefined,
        test_type: /** @type {string} */ (data.get("test_type")) || undefined,
        scope_text: /** @type {string} */ (data.get("scope_text")) || undefined,
      });
      this._editingAssetId = "";
      await this._loadAssets();
      this.notify(this.t("common.updatedToast"));
    } catch (err) {
      this._assetEditError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._assetEditSaving = false;
    }
  }

  /**
   * The three outcomes this asks the user to confirm mirror exactly what store.DeleteAsset itself
   * enforces (internal/store/engagement.go): the findings fetched here only decide which prompt to
   * show, never whether the delete is allowed -- that check runs again, authoritatively, on the
   * server, so a finding published in the gap between this fetch and the click still refuses there.
   * @param {import("../api.js").Asset} asset
   */
  async _deleteAsset(asset) {
    let findings;
    try {
      findings = await api.collectAllPages(api.listFindings(this._engagementId, { asset_id: asset.id }));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
      return;
    }
    const published = findings.filter((f) => f.publication_state !== "draft");
    const drafts = findings.filter((f) => f.publication_state === "draft");

    if (published.length > 0) {
      window.alert(
        `${this.t("engagementEdit.deleteAssetBlockedByPublished")}\n\n${this._findingsSummaryList(published)}`,
      );
      return;
    }

    let confirmCascade = false;
    if (drafts.length > 0) {
      const prompt = `${this.t("engagementEdit.deleteAssetConfirmWithDrafts")}\n\n${this._findingsSummaryList(drafts)}`;
      if (!window.confirm(prompt)) return;
      confirmCascade = true;
    } else if (!window.confirm(this.t("engagementEdit.deleteAssetConfirm"))) {
      return;
    }

    try {
      await api.deleteAsset(this._engagementId, asset.id, confirmCascade);
      await this._loadAssets();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {import("../api.js").FindingSummary[]} findings */
  _findingsSummaryList(findings) {
    return findings.map((f) => `${f.display_id} — ${f.title}`).join("\n");
  }

  /**
   * Task ENGAGEMENT-DASH-2: this element renders one section of itself, chosen by the `section`
   * attribute, so the dashboard can host it three times -- once per focused drawer -- instead of
   * once as a single drawer holding everything at once.
   *
   * Nothing about what this element *does* changed. Every handler, every load, every piece of state
   * is exactly where it was; the switch below only decides which of the blocks this method already
   * emitted is emitted this time. That is deliberately the cheapest possible way to split the
   * surface: moving the metadata form, the asset CRUD and the danger zone into three components
   * would move a thousand lines of working behaviour to gain the same three drawers.
   *
   * "all" stays the default and renders exactly what this method rendered before, so an element
   * mounted without the attribute behaves as it always did.
   */
  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("engagementEdit.loading")}></peart-list-state>`;
    }
    if (this._status === "error" || !this._engagement) {
      return html`<peart-list-state state="error" message=${this.t("engagementEdit.loadError")}></peart-list-state>`;
    }
    switch (this.section) {
      case "edit":
        return this._renderEditSection();
      case "assets":
        return this._renderAssetsSection();
      case "members":
        return this._renderMembersSection();
      case "settings":
        return this._renderSettingsSection();
      default:
        return html`
          ${this._renderEditSection()}
          ${this._renderAssetsSection()}
          ${this._renderMembersSection()}
          ${this._renderSettingsSection()}
        `;
    }
  }

  /** The engagement's own identity and metadata: title, the clone notice, and summary or edit form. */
  _renderEditSection() {
    return html`
      <h2>${/** @type {import("../api.js").Engagement} */ (this._engagement).title}</h2>
      ${this._clonedFromId ? html`<p class="peart-clone-notice">${this.t("engagementEdit.clonedNotice")}</p>` : ""}
      ${this._editing ? this._renderEditForm() : this._renderSummary()}
    `;
  }

  /** Scope: the assets in it, and, for an administrator, the form that adds one.
   *
   * The reading stays for every role and only the writing goes (task
   * THE-CONTROL-ASKS-WHAT-THE-ROUTE-REQUIRES, etapa 2): GET .../assets is Authenticated() and
   * knowing what is in scope is the pentester's own business, while POST, PATCH and DELETE on the
   * same path are all AdminOnly(). Hiding the section would take away information the read route
   * grants on purpose; leaving the controls promises three verbs the server refuses. Same shape
   * _renderMembersBody and _renderFrameworks already use in this file. */
  _renderAssetsSection() {
    return html`
      <h3>${this.t("engagementEdit.assetsHeading")}</h3>
      ${this._assetsStatus === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("engagementEdit.assetsLoading")}></peart-list-state>`
        : ""}
      ${this._assetsStatus === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("engagementEdit.assetsLoadError")}
            @peart-retry=${this._loadAssets}
          ></peart-list-state>`
        : ""}
      ${this._assetsStatus === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("engagementEdit.assetsEmpty")}></peart-list-state>`
        : ""}
      ${this._assetsStatus === "ready" ? this._renderAssetsTable() : ""}
      ${this._isAdmin ? this._renderCreateAssetForm() : ""}
    `;
  }

  /** The rarely-touched and the irreversible, together and out of the everyday path. */
  _renderSettingsSection() {
    return html`
      <h3>${this.t("panel.frameworksLabel")}</h3>
      ${this._renderFrameworks()}
      <h3>${this.t("complianceFrameworks.heading")}</h3>
      ${this._renderComplianceFrameworks()}
      <h3>${this.t("engagementEdit.reportImagesHeading")}</h3>
      ${this._renderReportImages()}
      ${this._isAdmin
        ? html`
            <h3>${this.t("importFindings.heading")}</h3>
            <peart-import-findings
              engagement-id=${this._engagementId}
              client-id=${/** @type {import("../api.js").Engagement} */ (this._engagement).client_id}
              preselected-source=${this._clonedFromId}
            ></peart-import-findings>
          `
        : ""}
      ${this._isAdmin ? this._renderCloneAction() : ""}
      ${this._isAdmin ? this._renderDangerZone() : ""}
    `;
  }

  /** Task ENGAGEMENT-EDIT-DRAWER-RESET: moved here from _renderSummary(), which the "edit" drawer no
   * longer shows -- that drawer now opens straight into the edit form, every time, and duplicating
   * an engagement has no other entry point anywhere in the interface, so it needs one that survives
   * that change. Settings, not a new button on the dashboard's own top row: this stays inside the
   * one component that already owns _cloneEngagement/_cloning/_cloneError, with no second copy of
   * the clone call or its own error state for engagement-dashboard.js to keep in step. */
  _renderCloneAction() {
    return html`
      <h3>${this.t("engagementEdit.cloneHeading")}</h3>
      ${this.formError(this._cloneError)}
      <button
        class="peart-button peart-button--secondary" type="button"
        ?disabled=${this._cloning}
        @click=${this._cloneEngagement}
      >
        ${this._cloning ? this.t("engagementEdit.cloning") : this.t("engagementEdit.cloneButton")}
      </button>
    `;
  }

  // Frameworks this engagement has adopted: a plain, read-only list for every role (PUT
  // .../frameworks is AdminOnly(), but seeing what is already adopted is not), plus, for an admin,
  // a toggled checklist to change it -- moved here from engagement-panel.js (task PAINEL), the same
  // toggle-checklist-save shape that element used, adapted since this page needs no per-row expand
  // state: there is only ever one engagement in view.
  _renderFrameworks() {
    const adopted = this._allFrameworks.filter((f) => this._expandedFrameworkIds.has(f.id));
    return html`
      ${adopted.length === 0
        ? html`<p>${this.t("panel.frameworksEmpty")}</p>`
        : html`<ul class="peart-framework-checklist">
            ${adopted.map((f) => html`<li>${f.name} (${f.version})</li>`)}
          </ul>`}
      ${this._isAdmin
        ? html`
            <button
              class="peart-button peart-button--secondary" type="button"
              @click=${() => { this._frameworksExpanded = !this._frameworksExpanded; }}
            >
              ${this.t("panel.frameworksToggle")}
            </button>
            ${this._frameworksExpanded
              ? html`
                  ${this.formError(this._frameworksError)}
                  <ul class="peart-framework-checklist">
                    ${this._allFrameworks.map(
                      (f) => html`
                        <li>
                          <label>
                            <input
                              type="checkbox" .checked=${this._expandedFrameworkIds.has(f.id)}
                              @change=${(/** @type {Event} */ ev) =>
                                this._toggleFrameworkChecked(f.id, /** @type {HTMLInputElement} */ (ev.target).checked)}
                            >
                            ${f.name} (${f.version})
                          </label>
                        </li>
                      `,
                    )}
                  </ul>
                  <button
                    class="peart-button peart-button--primary" type="button"
                    ?disabled=${this._frameworksSaving}
                    @click=${this._saveFrameworks}
                  >
                    ${this.t("common.save")}
                  </button>
                `
              : ""}
          `
        : ""}
    `;
  }

  // Which compliance frameworks the report presents for this engagement -- NIST-800-53 always
  // (SELECTION-1's own implicit-always-on baseline, never a toggle), LGPD/GDPR opt-in. A distinct
  // concept from _renderFrameworks above (taxonomy/checklist coverage, not compliance crosswalks),
  // so its own adjacent section rather than folded into that one, same toggle-checklist-save shape.
  // Gated to admin for the edit checklist even though GET .../compliance-frameworks itself is
  // Authenticated(): which crosswalks a report cites is engagement-scope policy, the same "lead/
  // admin decision, not any operator's" reasoning _renderFrameworks' own PUT gate already applies to
  // taxonomy adoption -- deliberately narrower than the API allows, easy to loosen later.
  //
  // A report already released keeps whatever it froze (task SELECTION-2-FREEZE): toggling here only
  // ever changes what a draft or a future release presents, never rewrites a report already
  // delivered -- complianceFrameworks.freezeNote says so once, plainly, since a save button that
  // silently means "not retroactive" is the kind of thing an operator only discovers the hard way.
  /** The row that stands where the opt-in frameworks would be until the read answers.
   *
   * A list showing NIST alone says two different things -- "this engagement opted into nothing" and
   * "the read has not come back" -- and on a screen that decides what the delivered report presents,
   * the second must not be read as the first (task COMPLIANCE-CHECKLIST-DOES-NOT-CLAIM-COMPLETENESS).
   * A failed read gets its own row rather than the pending one: it is not going to resolve on its
   * own, so it says what to do about it. */
  _renderComplianceUnknown() {
    return this._complianceStatus === "error"
      ? html`<li class="peart-compliance-framework-unknown peart-compliance-framework-unknown--failed">
          ${this.t("complianceFrameworks.loadFailed")}
        </li>`
      : html`<li class="peart-compliance-framework-unknown peart-compliance-framework-unknown--pending">
          ${this.t("complianceFrameworks.stillLoading")}
        </li>`;
  }

  _renderComplianceFrameworks() {
    return html`
      <p class="peart-compliance-framework-freeze-note">${this.t("complianceFrameworks.freezeNote")}</p>
      <ul class="peart-compliance-framework-checklist">
        <li>${this.t("complianceFrameworks.nist")}</li>
        ${this._complianceStatus === "ready"
          ? html`
              ${this._complianceEnabled.includes(COMPLIANCE_FRAMEWORK_LGPD)
                ? html`<li>${this.t("complianceFrameworks.lgpd")}</li>`
                : ""}
              ${this._complianceEnabled.includes(COMPLIANCE_FRAMEWORK_GDPR)
                ? html`<li>${this.t("complianceFrameworks.gdpr")}</li>`
                : ""}
            `
          : this._renderComplianceUnknown()}
      </ul>
      ${this._isAdmin
        ? html`
            <button
              class="peart-button peart-button--secondary" type="button"
              @click=${() => { this._complianceExpanded = !this._complianceExpanded; }}
            >
              ${this.t("panel.frameworksToggle")}
            </button>
            ${this._complianceExpanded
              ? html`
                  ${this.formError(this._complianceError)}
                  <ul class="peart-compliance-framework-checklist">
                    <li>
                      <label>
                        <input type="checkbox" checked disabled>
                        ${this.t("complianceFrameworks.nist")}
                      </label>
                      <span class="peart-compliance-framework-note">
                        ${this.t("complianceFrameworks.alwaysOnNote")}
                      </span>
                    </li>
                    ${this._complianceStatus === "ready"
                      ? html`
                          <li>
                            <label>
                              <input
                                type="checkbox" .checked=${this._complianceOptIn.has(COMPLIANCE_FRAMEWORK_LGPD)}
                                @change=${(/** @type {Event} */ ev) => this._toggleComplianceChecked(
                                  COMPLIANCE_FRAMEWORK_LGPD, /** @type {HTMLInputElement} */ (ev.target).checked,
                                )}
                              >
                              ${this.t("complianceFrameworks.lgpd")}
                            </label>
                          </li>
                          <li>
                            <label>
                              <input
                                type="checkbox" .checked=${this._complianceOptIn.has(COMPLIANCE_FRAMEWORK_GDPR)}
                                @change=${(/** @type {Event} */ ev) => this._toggleComplianceChecked(
                                  COMPLIANCE_FRAMEWORK_GDPR, /** @type {HTMLInputElement} */ (ev.target).checked,
                                )}
                              >
                              ${this.t("complianceFrameworks.gdpr")}
                            </label>
                          </li>
                        `
                      : this._renderComplianceUnknown()}
                  </ul>
                  <button
                    class="peart-button peart-button--primary" type="button"
                    ?disabled=${this._complianceSaving || this._complianceStatus !== "ready"}
                    @click=${this._saveComplianceFrameworks}
                  >
                    ${this.t("common.save")}
                  </button>
                `
              : ""}
          `
        : ""}
    `;
  }

  _renderSummary() {
    const e = /** @type {import("../api.js").Engagement} */ (this._engagement);
    const statuses = engagementStatusLabels();
    return html`
      <p><strong>${this.t("common.status")}:</strong> ${statuses[e.status] ?? e.status}</p>
      <p><strong>${this.t("panel.leadLabel")}:</strong> ${this._userDisplayName(e.lead_user_id)}</p>
      ${e.starts_on || e.ends_on
        ? html`<p><strong>${this.t("field.startsOn")}–${this.t("field.endsOn")}:</strong> ${e.starts_on ?? "—"} – ${e.ends_on ?? "—"}</p>`
        : ""}
      ${e.test_window_start || e.test_window_end
        ? html`<p>
            <strong>${this.t("field.testWindowStart")}–${this.t("field.testWindowEnd")}:</strong>
            ${e.test_window_start ?? "—"} – ${e.test_window_end ?? "—"} (${e.timezone})
          </p>`
        : ""}
      ${e.client_fix_declared_findings > 0
        ? html`<p class="peart-client-declared-count">
            <strong>${this.t("engagementDetail.clientDeclaredCount")}:</strong>
            ${e.client_fix_declared_findings}
          </p>`
        : ""}
      ${e.scope_text ? html`<p><strong>${this.t("field.scopeText")}:</strong> ${e.scope_text}</p>` : ""}
      ${e.methodology_text ? html`<p><strong>${this.t("field.methodologyText")}:</strong> ${e.methodology_text}</p>` : ""}
      ${this._isAdmin
        ? html`
            <button class="peart-button peart-button--primary" type="button" @click=${this._startEditing}>
              ${this.t("common.edit")}
            </button>
            ·
          `
        : ""}
      <a href="/findings.html?engagement=${encodeURIComponent(this._engagementId)}">${this.t("common.findings")}</a>
      ·
      <a href="/cockpit.html?engagement=${encodeURIComponent(this._engagementId)}">${this.t("panel.cockpitLink")}</a>
      ·
      <a href="/reports.html?engagement=${encodeURIComponent(this._engagementId)}">${this.t("common.reports")}</a>
    `;
  }

  // No finally resetting _cloning on success: a successful clone navigates away immediately, the
  // task's own required behavior ("no sucesso, navega para /engagement.html?id=<novo id>"), so there
  // is no later render where a re-enabled button would ever matter.
  //
  // Task CLONE-B2b's own edit=1&clonedFrom=<source id>: a fresh clone is not useful with the source's
  // own title and dates still on it, so this ties the navigation straight into edit mode and hands
  // the source id to <peart-import-findings> below, both read back out in the constructor above.
  async _cloneEngagement() {
    this._cloneError = "";
    this._cloning = true;
    try {
      const clone = await api.cloneEngagement(this._engagementId);
      const params = new URLSearchParams({ id: clone.id, edit: "1", clonedFrom: this._engagementId });
      window.location.href = `/engagement.html?${params}`;
    } catch (err) {
      this._cloneError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._cloning = false;
    }
  }

  /**
   * PurgeEngagementHandler (internal/httpapi/engagement.go) reports a wrong confirm_code as a
   * field error on that one field rather than a generic 422 -- checking for it here, instead of
   * showing apiErrorMessage's own generic server text, is what the task itself asks for: a clear,
   * localized "code does not match," not the raw English detail string every other form here shows
   * unchanged. No finally resetting _purging on success, same reasoning as _cloneEngagement: a
   * successful purge navigates away immediately, so there is no later render a reset would matter to.
   */
  async _purgeEngagement() {
    const e = /** @type {import("../api.js").Engagement} */ (this._engagement);
    if (this._purgeCode !== e.code) return;
    this._purgeError = "";
    this._purging = true;
    try {
      await api.purgeEngagement(this._engagementId, this._purgeCode);
      window.location.href = "/";
    } catch (err) {
      const mismatch = err instanceof api.ApiError && err.errors.some((fe) => fe.field === "confirm_code");
      this._purgeError = mismatch
        ? this.t("engagementEdit.dangerZoneCodeMismatch")
        : api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._purging = false;
    }
  }

  /**
   * _discardDuplicate is DUPLICATE-DISCARD's own fix: _cloneEngagement above creates the clone on
   * the server immediately, before the user ever gets to rename or review it, because the edit form
   * and <peart-import-findings> both need a real engagement id to target. That means the plain
   * "Dispensar" button (leaving edit mode with no server call) left a committed, orphaned duplicate
   * behind whenever the user actually meant to cancel the whole clone -- "cancelar não cancela".
   * While this._clonedFromId is still set (a fresh, unsaved clone; cleared by the first successful
   * save in _submitEdit above), discarding reuses the same purge endpoint _purgeEngagement already
   * calls -- the engagement's own code is on hand from this._engagement, so no separate confirmation
   * field is needed here the way the danger zone's own permanent-delete form requires one -- and
   * returns to the source engagement the clone was made from, rather than the dashboard.
   */
  async _discardDuplicate() {
    if (!window.confirm(this.t("engagementEdit.discardDuplicateConfirm"))) return;
    const e = /** @type {import("../api.js").Engagement} */ (this._engagement);
    this._saveError = "";
    this._discarding = true;
    try {
      await api.purgeEngagement(this._engagementId, e.code);
      window.location.href = "/engagement.html?id=" + this._clonedFromId;
    } catch (err) {
      this._saveError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._discarding = false;
    }
  }

  // Seeds _narrativeFieldValues from the engagement's own last-saved narrative content every time
  // editing starts -- the only place _editing ever becomes true -- so a field's own indicator always
  // begins in step with what is actually saved, then diverges only from what this session types.
  _startEditing() {
    const e = /** @type {import("../api.js").Engagement} */ (this._engagement);
    this._narrativeFieldValues = {
      report_opening_title: e.report_opening_title ?? "",
      report_opening_text: e.report_opening_text ?? "",
      confidentiality_text: e.confidentiality_text ?? "",
      scope_limitations_text: e.scope_limitations_text ?? "",
      test_type_notes: e.test_type_notes ?? "",
      objective_text: e.objective_text ?? "",
      legal_notes_text: e.legal_notes_text ?? "",
      contact_info_text: e.contact_info_text ?? "",
      conclusion_text: e.conclusion_text ?? "",
    };
    this._editing = true;
  }

  /** Puts this element back to the edit drawer's own default view -- the edit form, freshly reset
   * -- for every open after the first (task ENGAGEMENT-EDIT-DRAWER-RESET). engagement-dashboard.js's
   * own _openDrawer calls this before every showModal() on the "edit" section, since this element
   * stays mounted for the drawer's whole lifetime (never destroyed on close, only hidden) and would
   * otherwise carry forward whatever _editing/_narrativeFieldValues a previous session left it in --
   * "first open shows the summary, every open after the first shows whatever was on screen when it
   * was last closed" is exactly the bug this method exists to close.
   *
   * A no-op while this._engagement has not loaded yet: that can only happen on the very first open,
   * mid-fetch, and _loadSession's own admin-gated default already lands on the edit form itself the
   * moment both that fetch and the session's own _isAdmin resolve, so there is nothing here to force
   * yet. Also a no-op for a non-admin: PATCH /engagements is AdminOnly(), so forcing them into an
   * editable-looking form on every reopen would be exactly the "sees Editar, gets a 403 on click"
   * confusion task CLONE-A2 closed, just moved from a button onto the whole form -- a non-admin has
   * no route to _editing = true at all (the summary's own Editar is admin-gated too), so leaving
   * them alone here is what keeps their reopen showing the same read-only summary it always did.
   *
   * _startEditing() reseeds the nine controlled narrative fields from this._engagement, but the
   * remaining edit-form fields (title, status, lead, dates, timezone, report locale, scope/
   * methodology text) are uncontrolled -- read once via FormData on submit, per this class's own doc
   * comment -- so a value typed (or a different <option> picked) and never saved lives only in the
   * field's own live value, which merely re-rendering (even via _startEditing() itself) never
   * touches. HTMLFormElement.reset() is not the fix here, despite looking like the obvious one: every
   * one of these fields binds through Lit's own .value=${...} property directive (not the plain
   * value=${...} attribute one), so the HTML value attribute -- and so the field's own defaultValue,
   * which is exactly what .reset() restores -- was never actually written; .reset() would revert
   * title to "", not back to the engagement's own saved title (caught by
   * TestEngagementEditDrawerResetsOnReopenOverBrowser before this fix). Explicit field-by-field
   * reassignment from this._engagement, bypassing Lit's own diffing (which skips rewriting a bound
   * expression whose computed value has not changed since the last render, even though the live DOM
   * value has since diverged from it), is what actually forces each field back to the saved value.
   */
  resetForReopen() {
    if (!this._engagement || !this._isAdmin) return;
    this._startEditing();
    const form = this.querySelector("form");
    if (!form) return;
    const e = this._engagement;
    const setField = (/** @type {string} */ name, /** @type {string | null | undefined} */ value) => {
      const field = /** @type {HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | null} */ (
        form.elements.namedItem(name)
      );
      if (field) field.value = value ?? "";
    };
    setField("title", e.title);
    setField("status", e.status);
    setField("starts_on", e.starts_on);
    setField("ends_on", e.ends_on);
    setField("test_window_start", e.test_window_start);
    setField("test_window_end", e.test_window_end);
    setField("timezone", e.timezone);
    setField("report_locale", e.report_locale);
    setField("scope_text", e.scope_text);
    setField("methodology_text", e.methodology_text);
  }

  /** @param {string} key @param {Event} event */
  _onNarrativeFieldInput(key, event) {
    const value = /** @type {HTMLInputElement|HTMLTextAreaElement} */ (event.target).value;
    this._narrativeFieldValues = { ...this._narrativeFieldValues, [key]: value };
  }

  // Client-side only, per task 2c: clearing here does not itself save anything -- _submitEdit still
  // sends whatever FormData reads off the now-empty controlled field, the same '' = inherit contract
  // every other path through this form already has.
  /** @param {string} key */
  _revertNarrativeField(key) {
    this._narrativeFieldValues = { ...this._narrativeFieldValues, [key]: "" };
  }

  /** @param {{key: string, defaultKey: string, labelKey: string, id: string, multiline: boolean}} field */
  _renderNarrativeField(field) {
    const value = this._narrativeFieldValues[field.key] ?? "";
    const fieldId = `narrative-${field.id}`;
    const hintId = `${fieldId}-hint`;
    const onInput = (/** @type {Event} */ ev) => this._onNarrativeFieldInput(field.key, ev);
    // Task SIZE-MEM-2's own per-engagement storage key: "engagement:<id>:<field>", so each
    // engagement remembers its own size for a field, not a size shared across every engagement.
    const storageKey = `engagement:${this._engagementId}:${field.key}`;
    return html`
      <div class="peart-field">
        <label for=${fieldId}>${this.t(field.labelKey)}</label>
        ${field.multiline
          ? html`<textarea
              class=${DEFAULT_TEXTAREA_SIZE_CLASS}
              data-size-key=${storageKey}
              id=${fieldId} name=${field.key} aria-describedby=${hintId}
              .value=${value} @input=${onInput}
              @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, storageKey)}
            ></textarea>`
          : html`<input
              id=${fieldId} name=${field.key} type="text" aria-describedby=${hintId}
              .value=${value} @input=${onInput}
            >`}
        ${this._renderNarrativeFieldHint(field, hintId, value)}
      </div>
    `;
  }

  /** @param {{key: string, defaultKey: string}} field @param {string} hintId @param {string} value */
  _renderNarrativeFieldHint(field, hintId, value) {
    // field.defaultKey is dynamic (one of nine InstallationSettings properties, picked at render
    // time), which JSDoc has no clean typed way to index by.
    const defaults = /** @type {any} */ (this._installationDefaults);
    const defaultValue = defaults?.[field.defaultKey] ?? "";

    // A <div>, not a <p>, wraps every variant below: the inheriting variant nests a <details>, and
    // <details> is flow content, not phrasing content -- inside a real <p> a parser auto-closes the
    // <p> right before it, silently detaching it from the id aria-describedby and this method's own
    // caller both expect to contain it.
    if (value) {
      return html`
        <div id=${hintId} class="peart-narrative-field-hint peart-narrative-field-hint--overriding">
          ${this.t("engagementEdit.narrativeOverriding")}
          <button
            class="peart-button peart-button--secondary peart-narrative-revert" type="button"
            @click=${() => this._revertNarrativeField(field.key)}
          >
            ${this.t("engagementEdit.narrativeRevertToInherit")}
          </button>
        </div>
      `;
    }
    if (defaultValue) {
      return html`
        <div id=${hintId} class="peart-narrative-field-hint">
          ${this.t("engagementEdit.narrativeInheriting")}
          <details class="peart-narrative-default-preview">
            <summary>${this.t("engagementEdit.narrativeViewDefault")}</summary>
            <p>${defaultValue}</p>
          </details>
        </div>
      `;
    }
    return html`
      <div id=${hintId} class="peart-narrative-field-hint peart-narrative-field-hint--none">
        ${this.t("engagementEdit.narrativeNoDefault")}
      </div>
    `;
  }

  /**
   * _reportLocaleOptions is the option list for the report locale select: every locale
   * internal/report ships a catalogue for (REPORT_LOCALE_LABELS), plus whatever this engagement
   * already holds when that is something else.
   *
   * The extra option exists because report_locale was a free-text field until task LOCALE-PICKER,
   * so an engagement can hold a value no catalogue answers to -- "pt-br", "portugues". Dropping it
   * from the list would silently rewrite the engagement's own stored value to whichever option the
   * browser selected first the next time anyone saved this form, from a field the pentester never
   * touched. It is offered as-is, labelled by its own value, and the server decides: a case variant
   * of a supported locale is accepted and stored in the catalogue's own spelling, anything else is
   * refused as a field error, which is the point at which a wrong value gets noticed instead of
   * quietly producing an English report.
   * @param {string} current
   * @returns {[string, string][]}
   */
  _reportLocaleOptions(current) {
    /** @type {[string, string][]} */
    const options = Object.entries(REPORT_LOCALE_LABELS);
    if (current && !options.some(([value]) => value === current)) {
      return [...options, [current, current]];
    }
    return options;
  }

  _renderEditForm() {
    const e = /** @type {import("../api.js").Engagement} */ (this._engagement);
    const statuses = engagementStatusLabels();
    return html`
      <form class="peart-finding-form peart-admin-create-form" @submit=${this._submitEdit}>
        ${this.formError(this._saveError, "peart-field--wide")}
        <div class="peart-field">
          <label>${this.t("field.title")}</label>
          <input name="title" type="text" required .value=${e.title}>
        </div>
        <div class="peart-field">
          <label>${this.t("common.status")}</label>
          <select name="status">
            ${Object.entries(statuses).map(
              ([value, label]) => html`<option value=${value} ?selected=${value === e.status}>${label}</option>`,
            )}
          </select>
        </div>
        <div class="peart-field peart-field--compact">
          <label>${this.t("field.startsOn")}</label>
          <input name="starts_on" type="date" .value=${e.starts_on ?? ""}>
        </div>
        <div class="peart-field peart-field--compact">
          <label>${this.t("field.endsOn")}</label>
          <input name="ends_on" type="date" .value=${e.ends_on ?? ""}>
        </div>
        <div class="peart-field peart-field--compact">
          <label>${this.t("field.testWindowStart")}</label>
          <input name="test_window_start" type="datetime-local" .value=${e.test_window_start ?? ""}>
        </div>
        <div class="peart-field peart-field--compact">
          <label>${this.t("field.testWindowEnd")}</label>
          <input name="test_window_end" type="datetime-local" .value=${e.test_window_end ?? ""}>
        </div>
        <div class="peart-field peart-field--compact">
          <label>${this.t("field.timezone")}</label>
          ${this._renderTimezoneField(e.timezone)}
        </div>
        <div class="peart-field peart-field--narrow">
          <label>${this.t("field.reportLocale")}</label>
          <select name="report_locale" .value=${e.report_locale}>
            ${this._reportLocaleOptions(e.report_locale).map(
              ([value, label]) => html`
                <option value=${value} ?selected=${value === e.report_locale}>${label}</option>
              `,
            )}
          </select>
        </div>

        <div class="peart-form-heading-row">
          <h4>${this.t("engagementEdit.reportContentHeading")}</h4>
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._saving}>
            ${this.t("common.save")}
          </button>
          ${this._clonedFromId
            ? html`
                <button
                  class="peart-button peart-button--danger" type="button"
                  ?disabled=${this._discarding}
                  @click=${this._discardDuplicate}
                >
                  ${this.t("engagementEdit.discardDuplicateButton")}
                </button>
              `
            : html`
                <button
                  class="peart-button peart-button--secondary" type="button"
                  @click=${() => { this._editing = false; }}
                >
                  ${this.t("common.dismiss")}
                </button>
              `}
        </div>
        <div class="peart-form-section peart-narrative-fields-flex">
          <div class="peart-narrative-col">
            ${this._renderNarrativeField(narrativeField("report_opening_title"))}
            ${this._renderNarrativeField(narrativeField("report_opening_text"))}
            ${this._renderNarrativeField(narrativeField("confidentiality_text"))}
            <div class="peart-field">
              <label>${this.t("field.scopeText")}</label>
              <textarea
                class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                data-size-key="engagement:${this._engagementId}:scope_text"
                name="scope_text" .value=${e.scope_text}
                @mouseup=${(/** @type {MouseEvent} */ ev) => rememberHeightOnResize(ev, `engagement:${this._engagementId}:scope_text`)}
              ></textarea>
            </div>
            <div class="peart-narrative-subrow">
              ${this._renderNarrativeField(narrativeField("scope_limitations_text"))}
              ${this._renderNarrativeField(narrativeField("test_type_notes"))}
            </div>
          </div>
          <div class="peart-narrative-col">
            ${this._renderNarrativeField(narrativeField("objective_text"))}
            ${this._renderNarrativeField(narrativeField("legal_notes_text"))}
            <div class="peart-field">
              <label>${this.t("field.methodologyText")}</label>
              <textarea
                class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                data-size-key="engagement:${this._engagementId}:methodology_text"
                name="methodology_text" .value=${e.methodology_text}
                @mouseup=${(/** @type {MouseEvent} */ ev) => rememberHeightOnResize(ev, `engagement:${this._engagementId}:methodology_text`)}
              ></textarea>
            </div>
            ${this._renderNarrativeField(narrativeField("contact_info_text"))}
            ${this._renderNarrativeField(narrativeField("conclusion_text"))}
          </div>
        </div>
      </form>
    `;
  }

  /**
   * Part C2's own per-engagement override of the installation's own cover/header image
   * (web/js/components/installation-settings.js): each control here acts immediately, the same
   * upload-then-refresh shape that element already established, not part of the toggled edit form
   * above. No override uploaded means the engagement's report uses the installation's own default,
   * made explicit in each hint's own copy rather than left to be discovered at generation time.
   */
  /** The engagement's own cover and header images: previews and hint for every role, the five
   * writes for an administrator only (task THE-CONTROL-ASKS-WHAT-THE-ROUTE-REQUIRES, etapa 2).
   * PUT and DELETE on .../cover-image and .../header-image, and PATCH .../header-image-position,
   * are all AdminOnly(); the images themselves are served to any session, and a pentester seeing
   * which ones the report will carry is the point of showing them. */
  _renderReportImages() {
    const e = /** @type {import("../api.js").Engagement} */ (this._engagement);
    return html`
      <p>${this.t("engagementEdit.reportImagesHint")}</p>

      <div class="peart-report-images-row">
        <div class="peart-report-image-block">
          <h4>${this.t("installationSettings.coverImageHeading")}</h4>
          <div class="installation-settings-image">
            ${e.has_cover_image
              ? html`<img class="installation-settings-preview" src="${api.engagementCoverImageURL(this._engagementId)}?v=${this._coverBust}" alt="">`
              : ""}
            ${this._isAdmin
              ? html`
                  <input id="engagement-cover-image-upload" type="file" accept="image/*" hidden @change=${this._uploadCoverImage}>
                  <button type="button" class="peart-button peart-button--secondary"
                    @click=${() => this.querySelector("#engagement-cover-image-upload")?.click()}>
                    ${this.t("installationSettings.uploadButton")}
                  </button>
                `
              : ""}
            ${this._isAdmin && e.has_cover_image
              ? html`
                  <button class="peart-button peart-button--secondary" type="button" @click=${this._removeCoverImage}>
                    ${this.t("installationSettings.removeButton")}
                  </button>
                `
              : ""}
          </div>
        </div>

        <div class="peart-report-image-block">
          <h4>${this.t("installationSettings.headerImageHeading")}</h4>
          <div class="installation-settings-image">
            ${e.has_header_image
              ? html`<img class="installation-settings-preview" src="${api.engagementHeaderImageURL(this._engagementId)}?v=${this._headerBust}" alt="">`
              : ""}
            ${this._isAdmin
              ? html`
                  <input id="engagement-header-image-upload" type="file" accept="image/*" hidden @change=${this._uploadHeaderImage}>
                  <button type="button" class="peart-button peart-button--secondary"
                    @click=${() => this.querySelector("#engagement-header-image-upload")?.click()}>
                    ${this.t("installationSettings.uploadButton")}
                  </button>
                `
              : ""}
            ${this._isAdmin && e.has_header_image
              ? html`
                  <button class="peart-button peart-button--secondary" type="button" @click=${this._removeHeaderImage}>
                    ${this.t("installationSettings.removeButton")}
                  </button>
                `
              : ""}
          </div>
        </div>

        ${this._isAdmin
          ? html`
              <div class="peart-field">
                <label for="engagement-header-image-position">${this.t("installationSettings.headerPositionLabel")}</label>
                <select
                  id="engagement-header-image-position" ?disabled=${this._positionSaving}
                  @change=${this._changeHeaderPosition}
                >
                  <option value="" ?selected=${e.header_image_position === null}>${this.t("engagementEdit.headerPositionInherit")}</option>
                  <option value="left" ?selected=${e.header_image_position === "left"}>${this.t("installationSettings.positionLeft")}</option>
                  <option value="right" ?selected=${e.header_image_position === "right"}>${this.t("installationSettings.positionRight")}</option>
                </select>
              </div>
            `
          : ""}
      </div>
    `;
  }

  /** @param {string} value @param {string} label @param {string} selectedValue */
  _renderEnumOption(value, label, selectedValue) {
    return html`<option value=${value} ?selected=${value === selectedValue}>${label}</option>`;
  }

  /**
   * The engagement's timezone, chosen rather than typed (task THE-WINDOW-SAYS-WHICH-CLOCK-IT-MEANS).
   *
   * The list comes from the browser's own Intl.supportedValuesOf("timeZone"), never from a list
   * maintained here: a hand-kept copy of the IANA database goes stale the first time a country
   * changes its rules, and the server validates against the real database anyway, so a select built
   * from a stale list would offer values the server refuses.
   *
   * Falls back to the text input this replaced where that function does not exist, which keeps the
   * field usable on a browser without it; the server's own validation is what makes either shape
   * safe. The stored value is always offered as an option even when the browser does not list it,
   * so editing an engagement whose zone the browser does not know never silently changes it to
   * whatever happened to be first.
   */
  _renderTimezoneField(current) {
    const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : null;
    if (!zones) {
      return html`<input name="timezone" type="text" .value=${current}>`;
    }
    const options = zones.includes(current) || !current ? zones : [current, ...zones];
    return html`
      <select name="timezone">
        ${options.map((zone) => html`<option value=${zone} ?selected=${zone === current}>${zone}</option>`)}
      </select>
    `;
  }

  _renderCreateAssetForm() {
    const kinds = assetKindLabels();
    const testTypes = testTypeLabels();
    return html`
      <form class="peart-finding-form peart-admin-create-form" @submit=${this._submitCreateAsset}>
        <div class="peart-form-heading-row">
          <h4>${this.t("findingCreate.newAssetHeading")}</h4>
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creatingAsset}>
            ${this.t("engagementEdit.createAssetButton")}
          </button>
        </div>
        ${this.formError(this._createAssetError, "peart-field--wide")}
        <div class="peart-field">
          <label for="new-asset-name">${this.t("findingCreate.assetNameLabel")}</label>
          <input
            id="new-asset-name" name="name" type="text" required
            .value=${this._assetName}
            @input=${(/** @type {InputEvent} */ ev) => { this._assetName = /** @type {HTMLInputElement} */ (ev.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="new-asset-kind">${this.t("findingCreate.assetKindLabel")}</label>
          <select
            id="new-asset-kind" name="kind"
            @change=${(/** @type {Event} */ ev) => {
              this._assetKind = /** @type {HTMLSelectElement} */ (ev.target).value;
            }}
          >
            ${Object.entries(kinds).map(([value, label]) => this._renderEnumOption(value, label, this._assetKind))}
          </select>
        </div>
        ${this._assetKind === "other"
          ? html`
              <div class="peart-field">
                <label for="new-asset-kind-other">${this.t("findingCreate.assetKindOtherLabel")}</label>
                <input
                  id="new-asset-kind-other" name="kind_other" type="text" required
                  .value=${this._assetKindOther}
                  @input=${(/** @type {InputEvent} */ ev) => {
                    this._assetKindOther = /** @type {HTMLInputElement} */ (ev.target).value;
                  }}
                >
              </div>
            `
          : ""}
        <div class="peart-field">
          <label for="new-asset-test-type">${this.t("field.testType")}</label>
          <select
            id="new-asset-test-type" name="test_type"
            @change=${(/** @type {Event} */ ev) => {
              this._assetTestType = /** @type {HTMLSelectElement} */ (ev.target).value;
            }}
          >
            <option value="" ?selected=${this._assetTestType === ""}>${this.t("common.allMasculine")}</option>
            ${Object.entries(testTypes).map(
              ([value, label]) => this._renderEnumOption(value, label, this._assetTestType),
            )}
          </select>
        </div>
        <div class="peart-field">
          <label for="new-asset-scope">${this.t("field.scopeText")}</label>
          <textarea
            id="new-asset-scope" name="scope_text"
            .value=${this._assetScopeText}
            @input=${(/** @type {InputEvent} */ ev) => {
              this._assetScopeText = /** @type {HTMLTextAreaElement} */ (ev.target).value;
            }}
          ></textarea>
        </div>
      </form>
    `;
  }

  /**
   * The danger zone (task PURGE-UI): store.PurgeEngagement has no lighter delete -- this is the
   * only way to remove an engagement, docs/security.md section 10's own irreversible expurgo. The
   * button stays disabled until the typed text equals the engagement's own code exactly, shown
   * right next to the label instead of memorized or copy-pasted from elsewhere on the page, the
   * same confirm-by-typing shape store.PurgeEngagement itself already enforces server-side.
   */
  _renderDangerZone() {
    const e = /** @type {import("../api.js").Engagement} */ (this._engagement);
    const confirmed = this._purgeCode !== "" && this._purgeCode === e.code;
    return html`
      <section class="peart-danger-zone">
        <h3>${this.t("engagementEdit.dangerZoneHeading")}</h3>
        <p><strong>${this.t("engagementEdit.dangerZoneWarning")}</strong></p>
        ${this.formError(this._purgeError)}
        <div class="peart-field">
          <label for="purge-confirm-code">
            ${this.t("engagementEdit.dangerZoneConfirmLabel")} <code>${e.code}</code>
          </label>
          <input
            id="purge-confirm-code" type="text" autocomplete="off"
            .value=${this._purgeCode}
            @input=${(/** @type {InputEvent} */ ev) => {
              this._purgeCode = /** @type {HTMLInputElement} */ (ev.target).value;
            }}
          >
        </div>
        <button
          id="purge-engagement-button"
          class="peart-button peart-button--danger" type="button"
          ?disabled=${!confirmed || this._purging}
          @click=${this._purgeEngagement}
        >
          ${this._purging
            ? this.t("engagementEdit.dangerZoneDeleting")
            : this.t("engagementEdit.dangerZoneDeleteButton")}
        </button>
      </section>
    `;
  }

  _renderAssetsTable() {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("findingCreate.assetNameLabel")}</th>
            <th>${this.t("findingCreate.assetKindLabel")}</th>
            <th>${this.t("field.testType")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._assets.map((a) => this._renderAssetRows(a))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").Asset} asset */
  _renderAssetRows(asset) {
    const kinds = assetKindLabels();
    const testTypes = testTypeLabels();
    return html`
      <tr>
        <td>${asset.name}</td>
        <td>${asset.kind === "other" ? asset.kind_other : kinds[asset.kind]}</td>
        <td>${asset.test_type ? testTypes[asset.test_type] : "—"}</td>
        <td>
          ${this._isAdmin
            ? html`
                <button
                  class="peart-button peart-button--secondary" type="button"
                  @click=${() => this._startEditAsset(asset)}
                >
                  ${this.t("common.edit")}
                </button>
                <button
                  class="peart-button peart-button--danger" type="button"
                  @click=${() => this._deleteAsset(asset)}
                >
                  ${this.t("common.remove")}
                </button>
              `
            : ""}
        </td>
      </tr>
      ${this._editingAssetId === asset.id ? this._renderAssetEditRow(asset) : ""}
    `;
  }

  /** @param {import("../api.js").Asset} asset */
  _renderAssetEditRow(asset) {
    const kinds = assetKindLabels();
    const testTypes = testTypeLabels();
    return html`
      <tr>
        <td colspan="4">
          <form @submit=${(/** @type {SubmitEvent} */ ev) => this._submitEditAsset(ev, asset)}>
            ${this.formError(this._assetEditError)}
            <div class="peart-field">
              <label>${this.t("findingCreate.assetNameLabel")}</label>
              <input name="name" type="text" required .value=${asset.name}>
            </div>
            <div class="peart-field">
              <label>${this.t("findingCreate.assetKindLabel")}</label>
              <select name="kind">
                ${Object.entries(kinds).map(
                  ([value, label]) => html`<option value=${value} ?selected=${value === asset.kind}>${label}</option>`,
                )}
              </select>
            </div>
            <div class="peart-field">
              <label>${this.t("findingCreate.assetKindOtherLabel")}</label>
              <input name="kind_other" type="text" .value=${asset.kind_other ?? ""}>
            </div>
            <div class="peart-field">
              <label>${this.t("field.testType")}</label>
              <select name="test_type">
                <option value="" ?selected=${!asset.test_type}>${this.t("common.allMasculine")}</option>
                ${Object.entries(testTypes).map(
                  ([value, label]) => html`<option value=${value} ?selected=${value === asset.test_type}>${label}</option>`,
                )}
              </select>
            </div>
            <div class="peart-field peart-field--wide">
              <label>${this.t("field.scopeText")}</label>
              <textarea name="scope_text" .value=${asset.scope_text ?? ""}></textarea>
            </div>
            <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._assetEditSaving}>
              ${this.t("common.save")}
            </button>
            <button
              class="peart-button peart-button--secondary" type="button"
              @click=${() => { this._editingAssetId = ""; }}
            >
              ${this.t("common.dismiss")}
            </button>
          </form>
        </td>
      </tr>
    `;
  }
}
customElements.define("peart-engagement-detail", PeartEngagementDetail);
