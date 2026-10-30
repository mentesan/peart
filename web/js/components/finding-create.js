// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { registerUnsavedProvider } from "../unsaved-guard.js";
import { assetKindLabels, classLabels, fieldLabels, severityLabels, testTypeLabels } from "../labels.js";
import {
  ALWAYS_VISIBLE_CONTENT_FIELD_COUNT,
  CONTENT_FIELD_KEYS,
  DEFAULT_REMEDIATION_DUE_DAYS,
  PUBLISH_REQUIRED_FIELDS,
} from "./finding-fields.js";
import { extractPastedImageFile } from "../evidence-paste.js";
import {
  DEFAULT_TEXTAREA_SIZE_CLASS,
  applyRememberedHeights,
  migrateTextareaSizes,
  rememberHeightOnResize,
} from "../textarea-size.js";
import {
  CVSS_V31_METRICS,
  buildCvssV31Vector,
  calculateCvssV31Score,
  cvssOptionDescription,
  parseCvssV31Vector,
  severityFromCvssScore,
} from "../cvss.js";
import "./evidence-annotator.js";
import {
  renderDispositionCard,
  renderEvidenceCard,
  renderMappingsCard,
  renderSeverityCard,
  renderSeverityPills,
} from "./finding-rail.js";
import "./finding-techniques.js";
import "./library-item-dialog.js";
// finding-editor.js's own customElements.define("peart-finding-editor", ...) needs a real import to
// run at all -- findings.html only ever loads finding-create.js and findings-list.js as <script
// type="module">, and findings-list.js does not import finding-editor.js itself (its own inline row
// editor is plain markup naming the tag, upgraded once something else defines it). Before task
// SIZE-MEM-1, the named import of rememberedTextareaSizeClass/rememberTextareaSizeOnResize below --
// now moved to ../textarea-size.js -- was this side effect's only source on this page; losing it
// silently would leave <peart-finding-editor> forever an inert, un-upgraded HTMLElement here.
import "./finding-editor.js";

/**
 * PeartFindingCreate is task 11.1's own "criar um achado pela interface": POST
 * /engagements/{id}/findings has existed, tested, since the earliest engagement-level routes, but
 * web/js/components/finding-editor.js only ever edits a finding that already exists -- it requires
 * `?id=` in the URL and has no code path that omits it. Nothing anywhere could create the first
 * finding of an engagement except a direct API call.
 *
 * FindingInput.asset_id is required, and the same investigation found the identical gap one level
 * down: POST /engagements/{id}/assets existed with no interface either. Rather than build a second,
 * separate page for that, this element folds asset creation in as a small inline step -- forced open
 * when the engagement has no asset yet (there is nothing else to pick), otherwise reachable through
 * its own toggle so a second or third asset does not need a different screen either.
 *
 * Fase 21's own "o 'novo achado' já é um 'criar achado', os campos devem estar todos lá": the
 * content fields (CONTENT_FIELD_KEYS, imported from finding-editor.js so the two never list them
 * twice) render right here in the pre-submit form too, not only after creation -- Title paired with
 * Executive summary, Technical description paired with Recommendation, the rest behind the same
 * single "Campos extra" toggle finding-editor.js's own _renderExtraFieldsToggleButton/
 * _renderExtraFieldsContent pair uses. This element
 * keeps its own separate `_content` object rather than sharing finding-editor.js's `_form`: the two
 * components' state shapes differ enough (this one also carries asset_id, library_item_id and the
 * new-asset sub-form; finding-editor.js carries none of those) that merging them would cost more
 * than the render code the two now duplicate. CreateFinding and UpdateFinding both already accept
 * every one of these fields (store.FindingInput, api/openapi.yaml) -- _submitFinding already sends
 * everything typed here in one call, content included, so nothing about the API layer needed to
 * change for this.
 *
 * On success this used to redirect straight to finding.html?id=<new id> for that content-filling
 * step; a later fix (task 15.6) embedded <peart-finding-editor auto-edit> right here instead, in
 * place of the create form -- Fase 21 already meant that transition rarely showed anything new,
 * since the fields were on screen, filled in, before the finding even existed server side, which is
 * exactly what made the required extra click to leave it ("Concluir") read as redundant rather than
 * as a real step: two clicks for the common case of a finding that needed nothing more. Fase 23's
 * own fix: _submitFinding itself now finishes the moment the finding is created, dispatching
 * `peart-finding-created` (bubbles, composed) so findings-list.js can reload its own table and
 * resetting this element straight back to a blank form for the next finding, with no intermediate
 * embedded-editor screen at all. Continuing to edit content, attach evidence or publish a finding
 * just created is reached the same way as any other: opening it again from the list.
 *
 * Task 13.3 removed the toggle that used to hide this form behind a "Create finding" button: the
 * form is now always visible below findings-list.js on findings.html, since the request that drives
 * the pentester here is usually "record what I just found," not a separate navigation step.
 *
 * Task 14.8 adds an optional origin test case picker: FindingInput.origin_test_case_id existed
 * end to end (store, API, and already excluded from the portal response, internal/portal/read.go's
 * own comment) with nothing in the interface ever setting it. Options are drawn from the
 * engagement's own adopted frameworks (api.listEngagementFrameworks + api.listTestCases, the same
 * pair coverage-matrix.js already uses), never the installation's full catalogue, since a test case
 * from a framework this engagement never adopted would have nothing behind it on the coverage
 * screen. `?asset=` and `?test_case=` in the URL pre-select both fields -- coverage-matrix.js's own
 * "create a finding from this test case" action (also task 14.8) links here with both set, so the
 * pentester lands with the right context already chosen instead of picking it twice.
 *
 * Task 14.9 lets this form start from a pasted screenshot instead of a filled-in title, matching
 * how the operator actually works ("às vezes começo pelo print"): pasting an image into the paste
 * zone below, or leaving the title field with real text in it, creates the underlying finding
 * (`_ensureDraftFinding`) the moment either happens -- whichever comes first, never demanding both
 * before there is something to attach evidence to. Before that finding exists, the paste zone here
 * mirrors finding-editor.js's own markup verbatim (the same CSS class, `tabindex="0"`, `@paste`) and
 * shares its actual extraction logic (../evidence-paste.js's own extractPastedImageFile), just
 * without a finding-id to upload against yet; once
 * `_ensureDraftFinding` resolves, this element renders the real `<peart-evidence-annotator>` in its
 * place, which takes over every later paste, its own undo stack (task 13.1) included. The library
 * item picker only applies at creation time (createFinding's own library_item_id parameter copies
 * its content in as a starting point) and this codebase has no route to apply one to a finding that
 * already exists, so it is disabled, not hidden, once a draft exists -- a control that would
 * silently do nothing is worse than one visibly turned off.
 *
 * Task FINAL-4 adds a from-technique seed, following the same precedent ?asset= and ?test_case=
 * already set: with technique-id, methodology-step-id and asset-id given (the cockpit passes all
 * three through peart-finding-drawer, as attributes rather than as a URL, so the drawer's own "no
 * navigation in the middle" holds), the four inheritable fields are pre-filled from
 * api.getFindingFromTechniqueDefaults in the engagement's own report locale, the asset comes from
 * the seed instead of the picker's own first entry, and the zero-asset bootstrap is skipped -- that
 * step exists for an engagement with no asset at all, which is never the case when the cockpit
 * already has one selected.
 *
 * With that seed, creation goes through api.createFindingFromTechnique instead of api.createFinding,
 * in both places this element creates: the explicit submit and _ensureDraftFinding's own early
 * create on a paste or a title blur. That route creates the finding already linked to the technique
 * as its default (task FINAL-1) and turns the (asset, step, technique) coverage row
 * tested_with_finding, in one transaction. Routing only the submit would have left a screenshot-first
 * finding unlinked and the coverage dark, which is the failure the cockpit's own quick-capture form
 * never had.
 *
 * "Cancel and delete everything" (`_cancelAndDeleteDraft`) only appears once a draft exists, and
 * only deletes for real: DELETE /findings/{id} (also task 14.9) refuses outright once a finding is
 * published, but a fresh draft never is, so the refusal never actually applies here -- the check
 * exists in the store layer, not duplicated in this element. A draft still showing its own
 * auto-generated placeholder title, with no evidence attached, is deleted on one click; anything
 * more substantive asks for confirmation first, docs/prompts.md's own distinction for this task.
 */
/** The asset switcher's own chips-vs-search split (task EDITOR-ADJUST-6): a handful of chips read
 * at a glance, but an engagement scoped wide enough to need search would turn the same chips into a
 * wall the header cannot hold -- the ticket's own "poucos vs muitos" resolved as a single number
 * rather than two separate code paths to keep in step. */
const ASSET_CHIP_THRESHOLD = 8;

export class PeartFindingCreate extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    techniqueId: { type: String, attribute: "technique-id" },
    methodologyStepId: { type: String, attribute: "methodology-step-id" },
    seedAssetId: { type: String, attribute: "asset-id" },
    _assets: { state: true },
    _libraryItems: { state: true },
    _showAssetForm: { state: true },
    _isAdmin: { state: true },
    _roleKnown: { state: true },
    _assetsFailed: { state: true },
    _assetId: { state: true },
    _assetSwitcherOpen: { state: true },
    _assetSwitcherSearch: { state: true },
    _title: { state: true },
    _severity: { state: true },
    _severityTouched: { state: true },
    _findingClass: { state: true },
    _cvssVector: { state: true },
    _cvssScore: { state: true },
    _cvssFreeText: { state: true },
    _cvssDraft: { state: true },
    _severityAdjusted: { state: true },
    _severityAdjustReason: { state: true },
    _adjustmentDraftSeverity: { state: true },
    _adjustmentDraftReason: { state: true },
    _adjustmentSaving: { state: true },
    _adjustmentError: { state: true },
    _remediationDueDays: { state: true },
    _content: { state: true },
    _showExtraFields: { state: true },
    _extraFieldsOrder: { state: true },
    _libraryItemId: { state: true },
    _testCases: { state: true },
    _originTestCaseId: { state: true },
    _assetName: { state: true },
    _assetKind: { state: true },
    _assetKindOther: { state: true },
    _assetTestType: { state: true },
    _creatingAsset: { state: true },
    _creating: { state: true },
    _error: { state: true },
    _draftFindingId: { state: true },
    _draftCreating: { state: true },
    _evidenceItems: { state: true },
    _mappingEntries: { state: true },
    _pasteUploading: { state: true },
    _pasteError: { state: true },
    _deletingDraft: { state: true },
    _deleteError: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    // The from-technique seed (task FINAL-4). All three are set together or not at all: a technique
    // without the step it runs in cannot be linked, and the route that links it takes both.
    this.techniqueId = "";
    this.methodologyStepId = "";
    this.seedAssetId = "";
    /** @type {import("../api.js").Asset[]} */
    this._assets = [];
    /** @type {import("../api.js").LibraryItem[]} */
    this._libraryItems = [];
    this._showAssetForm = false;
    this._isAdmin = false;
    this._roleKnown = false;
    /** The session read, awaited by _loadAssets before it decides the zero-asset branch. Resolved
     * from the start so a path reaching _loadAssets without _loadFormData awaits nothing. */
    this._sessionLoaded = Promise.resolve();
    this._assetId = "";
    // The chip-or-search switcher (task EDITOR-ADJUST-6): closed by default, and search starts
    // empty every time it opens (see _openAssetSwitcher) so a stale filter never survives a close.
    this._assetSwitcherOpen = false;
    this._assetSwitcherSearch = "";
    this._title = "";
    /** @type {import("../api.js").Severity} */
    this._severity = "medium";
    // See _setCvssMetric's own doc comment: false until the pentester picks Severity themselves,
    // which is the one thing that ever sets it true again for the rest of this finding's own
    // creation.
    this._severityTouched = false;
    /** @type {import("../api.js").FindingClass} */
    this._findingClass = "vulnerability";
    this._cvssVector = "";
    this._cvssScore = "";
    // Mirrors finding-editor.js's own _cvssFreeText/_cvssDraft -- see that file's own doc comment.
    this._cvssFreeText = null;
    /** @type {Partial<import("../cvss.js").CvssMetrics>} */
    this._cvssDraft = {};
    // The severity adjustment (task SEVERITY-ADJUSTMENT): nothing to adjust before a draft finding
    // exists (store.SetSeverityAdjustment needs a real id), so these two start empty and this
    // element's own version of _saveAdjustment ensures a draft first, mirroring _ensureDraftFinding's
    // own use for linking a technique before anything else has created one. The dialog's own draft
    // state is separate, the same split finding-editor.js's own _adjustmentDraft* keeps from
    // _finding.
    this._severityAdjusted = null;
    this._severityAdjustReason = "";
    this._adjustmentDraftSeverity = "";
    this._adjustmentDraftReason = "";
    this._adjustmentSaving = false;
    this._adjustmentError = "";
    /** @type {number|string} */
    this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[this._severity];
    /** @type {Record<string, string>} keyed by CONTENT_FIELD_KEYS; every key always present so a
     * field never being visible yet (behind "Campos extra") never loses what was typed into it
     * before it was hidden -- the same guarantee finding-editor.js's own _form gives its content
     * fields. */
    this._content = Object.fromEntries(CONTENT_FIELD_KEYS.map((key) => [key, ""]));
    // Task EDITOR-ADJUST-7: mirrors finding-editor.js's own _extraFieldsOrder -- a snapshot of the
    // filled/empty split, seeded here and re-seeded wherever _content resets (_resetForm,
    // _discardDraft), recomputed only on an extra field's own blur. See _computeExtraFieldsOrder and
    // _reorderExtraFieldsOnBlur for why this cannot be a live read of this._content instead.
    this._extraFieldsOrder = this._computeExtraFieldsOrder();
    // Mirrors finding-editor.js's own _showExtraFields doc comment (task EDITOR-ADJUST-6): a plain
    // boolean is enough now that a filled field never depends on this flag to render in the first
    // place, only the still-empty ones do.
    this._showExtraFields = false;
    this._libraryItemId = "";
    /** @type {Array<import("../api.js").TestCase & {frameworkName: string}>} */
    this._testCases = [];
    this._originTestCaseId = "";
    this._assetName = "";
    /** @type {import("../api.js").AssetKind} */
    this._assetKind = "web_app";
    this._assetKindOther = "";
    this._assetTestType = "";
    this._creatingAsset = false;
    this._creating = false;
    this._error = "";
    this._draftFindingId = "";
    /** What the server already has of the text; see _writableSnapshot. */
    this._lastWritten = "";
    /** Whether a person has typed into the title or a content field. Not a reactive property: it
     * qualifies isDirty for saveIfDirty's own creation branch and is never read by render(). The
     * cockpit seeds the title and three content fields from the technique
     * (_loadTechniqueDefaults), which leaves the form dirty with nobody having entered anything,
     * so isDirty alone cannot tell an untouched form from a worked one. */
    this._textEntered = false;
    this._draftCreating = false;
    /** @type {Promise<string> | null} not a reactive property: this is bookkeeping for
     * _ensureDraftFinding's own de-duplication, never read by render(). */
    this._draftCreatingPromise = null;
    /** What the annotator says is attached, mirrored for the rail's evidence card.
     * @type {import("../api.js").Evidence[]} */
    this._evidenceItems = [];
    /** Every mapping of every technique this finding will cover, for the rail's mappings card. Live
     * from the catalogue, never stored: a mapping belongs to the technique.
     * @type {import("../api.js").TechniqueMappingView[]} */
    /** @type {import("../api.js").FindingMappingEntry[]} */
    this._mappingEntries = [];
    this._pasteUploading = false;
    this._pasteError = "";
    /** The asset list's own load, awaited by _ensureDraftFinding so no draft is ever POSTed before
     * the form knows which asset it belongs to. Null until _loadFormData starts.
     * @type {Promise<void> | null} */
    this._assetsLoaded = null;
    /** "The list could not be read" as its own state, never conflated with "this engagement has no
     * asset": one is a failure to say out loud, the other is the bootstrap form's own turn. */
    this._assetsFailed = false;
    /** Remembered so a retry can ask for the same preselection the first load was given. */
    this._preselectAssetId = "";
    this._deletingDraft = false;
    this._deleteError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    // The rail's evidence and mappings cards mirror what two other elements own -- the annotator's own
    // item list and peart-finding-techniques' own links -- through the events both already announce.
    this._onEvidenceItems = (/** @type {CustomEvent<{findingId: string, items: import("../api.js").Evidence[]}>} */ event) => {
      if (!this._draftFindingId || event.detail?.findingId !== this._draftFindingId) return;
      this._evidenceItems = event.detail.items ?? [];
    };
    document.addEventListener("peart-evidence-items-changed", this._onEvidenceItems);
    // Asked while this form is on screen and never after: unregistering is what keeps the prompt
    // from appearing for a form that is gone -- see unsaved-guard.js's own doc comment.
    this._unregisterUnsavedGuard = registerUnsavedProvider(() => this.isDirty);
    this._onTechniquesChanged = () => {
      this._loadMappingEntries();
    };
    this.addEventListener("peart-finding-techniques-changed", this._onTechniquesChanged);
    const params = new URLSearchParams(location.search);
    if (!this.engagementId) {
      this.engagementId = params.get("engagement") || "";
    }
    // The seed attribute wins over the URL: the drawer passes it in directly, and this element is
    // mounted on a page whose own query string is about the list behind it, not about this form.
    await this._loadFormData(this.seedAssetId || params.get("asset") || "", params.get("test_case") || "");
    if (this.techniqueId) {
      await this._loadTechniqueDefaults();
      await this._loadMappingEntries();
    }
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this._unregisterUnsavedGuard?.();
    document.removeEventListener("peart-evidence-items-changed", this._onEvidenceItems);
    this.removeEventListener("peart-finding-techniques-changed", this._onTechniquesChanged);
  }

  /**
   * The rail's Mappings card, read whole from GET /findings/{id}/mappings once a draft exists.
   *
   * Two sources, because this form has two states. Once a draft exists there is a finding to ask
   * about, and the answer is the union route's, the same one finding-editor.js reads. Before that --
   * a form seeded from a technique, where nothing has been typed yet -- there is no finding, and what
   * the card honestly shows is what that technique will contribute. That comes from the technique's
   * own read, which now carries taxonomy and normalized_code from the very same
   * normalizeTechniqueMapping publication uses, so this side still normalizes nothing.
   *
   * Failures leave the card empty: mappings are context beside a finding being written, never
   * something it waits on.
   */
  async _loadMappingEntries() {
    if (this._draftFindingId) {
      try {
        this._mappingEntries = (await api.listFindingMappings(this._draftFindingId)).entries ?? [];
      } catch {
        this._mappingEntries = [];
      }
      return;
    }
    if (!this.techniqueId) {
      this._mappingEntries = [];
      return;
    }
    try {
      const detail = await api.getTechnique(this.techniqueId, document.documentElement.lang);
      this._mappingEntries = (detail.mappings ?? []).map((m) => ({
        taxonomy: m.taxonomy, code: m.normalized_code, label: m.display_title || m.normalized_code,
        origin: "technique",
      }));
    } catch {
      this._mappingEntries = [];
    }
  }

  /** Pre-fills the four inheritable fields from the technique this form was seeded with (task
   * FINAL-4). The server resolves the engagement's own report_locale, never the interface's, so what
   * is on screen is exactly what createFindingFromTechnique would have written unedited.
   *
   * A failure here is reported and leaves the form empty rather than closing it: the technique's
   * text is a starting point, and a pentester who has just found something can still write it out. */
  async _loadTechniqueDefaults() {
    try {
      const defaults = await api.getFindingFromTechniqueDefaults(this.engagementId, this.techniqueId);
      this._title = defaults.title;
      this._content = {
        ...this._content,
        technical_description: defaults.technical_description,
        recommendation: defaults.recommendation,
        references_note: defaults.references_note,
      };
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("findingCreate.techniqueDefaultsError"));
    }
  }

  /** Task SIZE-MEM-1's own applyRememberedHeights (web/js/textarea-size.js), same reasoning as
   * finding-editor.js's own updated(): idempotent per element/key pair, so calling it on every
   * render (every keystroke in the whole form) is cheap and correctly picks up a content textarea's
   * own data-size-key changing from "finding:new:<field>" to "finding:<id>:<field>" the moment
   * _ensureDraftFinding gives the draft a real id. */
  updated() {
    applyRememberedHeights(this);
    // Task EDITOR-ADJUST-4: see finding-editor.js's own updated() for why -- the drawer that hosts
    // this element renders its footer actions and its own asset-header picker into structures
    // outside this element's own subtree, and has no other way to learn this element's state
    // changed.
    this.dispatchEvent(new CustomEvent("peart-finding-panel-changed", { bubbles: true, composed: true }));
  }

  /** Whether this session may create an asset. POST /engagements/{id}/assets is AdminOnly(), so a
   * pentester offered either asset control gets a 403 on submit; in the zero-asset case that is
   * worse than an ugly message, because the finding form is replaced by the asset form and the
   * pentester is left with no way forward at all on a route that is theirs (POST .../findings is
   * Authenticated()). False on failure, deliberately: a session that could not be read offers
   * nothing, the same degrade every other role check in this codebase uses.
   *
   * Hiding a control is courtesy, never authorization. The server still refuses; this only stops
   * the screen from promising what it will refuse. */
  async _loadSession() {
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
    } catch {
      this._isAdmin = false;
    }
    // Set on both paths: "the role is known" and "the role is admin" are different facts, and only
    // the first one says the zero-asset branch may be drawn at all. A reader with just _isAdmin
    // cannot tell "not an administrator" from "not asked yet".
    this._roleKnown = true;
  }

  /** @param {string} preselectAssetId @param {string} preselectTestCaseId */
  async _loadFormData(preselectAssetId, preselectTestCaseId) {
    if (!this.engagementId) return;
    // Started here and awaited inside _loadAssets, never awaited before it: _assetsLoaded has to be
    // assigned in the same synchronous run as this call, because _ensureDraftFinding awaits that
    // promise and a title blur landing while it is still undefined creates nothing at all --
    // task DRAFT-WAITS-FOR-ITS-ASSET's own defect, which an await here reopened.
    this._sessionLoaded = this._loadSession();
    // Kept as a promise, not merely awaited: _ensureDraftFinding awaits this same one, which is how a
    // gesture that lands before the list arrives waits for it instead of creating without an asset.
    this._preselectAssetId = preselectAssetId;
    this._assetsLoaded = this._loadAssets(preselectAssetId);
    await this._assetsLoaded;
    await this._loadRemainingFormData(preselectTestCaseId);
  }

  /** The asset list and the selection that follows from it, apart from the rest of the form's data
   * because it is the one piece a draft cannot be created without.
   * @param {string} preselectAssetId */
  async _loadAssets(preselectAssetId) {
    try {
      this._assets = await api.listAssets(this.engagementId);
      this._assetId = (preselectAssetId && this._assets.some((a) => a.id === preselectAssetId))
        ? preselectAssetId
        : (this._assets[0]?.id ?? "");
      // Awaited here and not in the caller: the next line is the one that can put the zero-asset
      // branch on screen, and that branch must never be chosen while the role is still the
      // constructor's default -- it would flash the asset form at a pentester and take it away.
      await this._sessionLoaded;
      // Never the bootstrap form when the asset came from a seed: that step exists for an engagement
      // with no asset at all, and the cockpit only ever opens this with one already selected.
      this._showAssetForm = this._assets.length === 0 && !this.seedAssetId;
      this._assetsFailed = false;
    } catch {
      // Said, not swallowed. A form drawn as if it had an asset, over a list nobody could read, lets
      // a pentester type a finding that will never be created and never be explained -- which is the
      // shape this file has now been through twice (task ASSET-LIST-FAILURE-IS-SAID).
      //
      // And never the bootstrap form here: offering to create a first asset when the answer is "the
      // list could not be read" invites a duplicate of an asset that may well already exist.
      this._assets = [];
      this._assetId = "";
      this._showAssetForm = false;
      this._assetsFailed = true;
      this._error = this.t("findingCreate.assetsLoadFailed");
    }
  }

  /** Asks for the list again, in place, so a failure that was a blip does not cost the pentester the
   * title they already typed -- which reopening the pane would. */
  async _retryAssets() {
    this._assetsFailed = false;
    this._error = "";
    this._assetsLoaded = this._loadAssets(this._preselectAssetId);
    await this._assetsLoaded;
  }

  /** Everything the form shows but no draft waits on: a slow library or framework read must not hold
   * back the finding a pentester is already typing.
   * @param {string} preselectTestCaseId */
  async _loadRemainingFormData(preselectTestCaseId) {
    try {
      this._libraryItems = await api.collectAllPages(api.searchLibraryItems());
    } catch {
      this._libraryItems = [];
    }
    try {
      const frameworks = await api.listEngagementFrameworks(this.engagementId);
      /** @type {Array<import("../api.js").TestCase & {frameworkName: string}>} */
      const cases = [];
      for (const framework of frameworks) {
        const frameworkCases = await api.collectAllPages(api.listTestCases(framework.id));
        for (const testCase of frameworkCases) {
          cases.push({ ...testCase, frameworkName: framework.name });
        }
      }
      this._testCases = cases;
      if (preselectTestCaseId && cases.some((c) => c.id === preselectTestCaseId)) {
        this._originTestCaseId = preselectTestCaseId;
      }
    } catch {
      this._testCases = [];
    }
  }

  /** Doubles as a form submit handler (the zero-asset bootstrapping form, _renderAssetForm) and a
   * plain button click handler (the inline "add another asset" panel next to the finding form,
   * _renderInlineAssetFields) -- event is only ever a SubmitEvent in the first case, where
   * preventDefault stops the page from navigating.
   * @param {SubmitEvent} [event] */
  async _submitAsset(event) {
    event?.preventDefault();
    this._error = "";
    this._creatingAsset = true;
    try {
      const asset = await api.createAsset(this.engagementId, {
        name: this._assetName,
        kind: this._assetKind,
        kind_other: this._assetKind === "other" ? this._assetKindOther : undefined,
        test_type: this._assetTestType || undefined,
      });
      this._assets = [...this._assets, asset];
      this._assetId = asset.id;
      this._assetName = "";
      this._assetKindOther = "";
      this._showAssetForm = false;
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creatingAsset = false;
    }
  }

  /** Everything CreateFinding/UpdateFinding both accept (store.FindingInput), read off this
   * element's own state -- title through the content fields, Fase 21 adds all of them here since
   * they are all on screen from the start now, not only after the finding already exists. */
  _buildInput() {
    /** @type {Record<string, unknown>} */
    const input = {
      asset_id: this._assetId, title: this._title, severity: this._severity, class: this._findingClass,
      origin_test_case_id: this._originTestCaseId || undefined,
      ...this._content,
    };
    if (this._findingClass === "vulnerability" && this._cvssVector) input.cvss_vector = this._cvssVector;
    if (this._findingClass === "vulnerability" && this._cvssScore !== "") input.cvss_score = Number(this._cvssScore);
    if (this._remediationDueDays !== "") input.remediation_due_days = Number(this._remediationDueDays);
    return input;
  }

  /** Ctrl/Cmd+Enter submits from anywhere in the finding form, textareas included, where a bare
   * Enter has to stay a newline -- the modifier is what keeps the shortcut from firing on ordinary
   * typing. _submitFinding already calls event.preventDefault() itself, so calling it directly here
   * is enough; there is no second preventDefault needed for the keydown itself.
   * @param {KeyboardEvent} e */
  _onCreateKeydown(e) {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !this._creating) {
      e.preventDefault();
      this._submitFinding(e);
    }
  }

  /** Fase 23's own "criar achado já finaliza tudo de uma vez": success tells findings-list.js to
   * reload its own table (peart-finding-created, the same document-level custom-event-bus pattern
   * finding-publish.js's own peart-published already uses) and resets this element straight back to
   * a blank form for the next finding -- no intermediate embedded-editor screen, no separate
   * "Concluir" click. The finding created still exists in full, evidence-paste-before-title included;
   * a pentester who wants to keep refining it opens it again from the list, the same as any other.
   * @param {SubmitEvent} event */
  async _submitFinding(event) {
    event.preventDefault();
    this._error = "";
    this._creating = true;
    try {
      // Reported directly: a screenshot pasted and annotated, then "Criar achado" clicked without
      // ever clicking the annotator's own "Salvar anotações" first, discarded the drawing silently --
      // _resetForm below unmounts <peart-evidence-annotator> the moment this succeeds, with the
      // unsaved shapes still only in that element's own memory. Flushed here, before that reset can
      // happen; saveIfDirty's own doc comment (evidence-annotator.js) covers why it throws instead of
      // swallowing a failed save the way its toolbar button does.
      /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
      const annotator = this.querySelector("peart-evidence-annotator");
      await annotator?.saveIfDirty();

      // One door for creating, so idempotency never depends on which event arrived first. The title
      // blur fires _ensureDraftFinding without awaiting it, and clicking "create" is exactly what
      // blurs the title, so the draft is very often still in flight right here. This used to read
      // _draftFindingId at this moment, see an empty field, and POST a second, identical finding --
      // measured at two duplicates in six runs, and worse on the technique-seeded path, where the
      // duplicate brought its own link and its own coverage row. Awaiting the same promise the blur
      // started is what makes the two paths converge.
      //
      // The common case is now POST then PATCH, one request more than a create with no draft used to
      // cost. That is the price of a single door, and it is the same pair the draft flow already
      // made; a conditional that skipped it would put the second door straight back.
      const findingId = await this._ensureDraftFinding();
      if (!findingId) {
        // _ensureDraftFinding reports its own failure into _error and hands back "". Distinguished
        // from success here rather than pressed on with: a finding that was never created must not
        // announce itself as created, and the form must keep what the pentester typed. The fallback
        // covers the one silent return, an engagement whose asset list came back empty -- or could
        // not be read at all, which has its own sentence and must not be flattened into "something
        // went wrong" by the pentester's own next click.
        this._error = this._assetsFailed
          ? this.t("findingCreate.assetsLoadFailed")
          : this._error || this.t("common.unexpectedFailure");
        return;
      }
      // Built after the draft exists, not before: creating with an empty title substitutes the
      // untitled placeholder and writes it into _title, and an input built a moment earlier would
      // PATCH that back to empty.
      await api.updateFinding(findingId, this._buildInput());
      // detail.findingId, added by task FINAL-4 for the cockpit: it shows an "open in editor" link
      // for what was just created, which it used to read off its own POST's response before the
      // creation moved in here. findings-list.js's own listener ignores the detail and only reloads.
      document.dispatchEvent(new CustomEvent("peart-finding-created", {
        bubbles: true, composed: true, detail: { findingId },
      }));
      this._resetForm();
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creating = false;
    }
  }

  /** The one place that decides how a finding is created here (task FINAL-4). Seeded from a
   * technique, it goes through the from-technique route, which links the finding to that technique as
   * its default and turns the coverage row tested_with_finding in the same transaction; otherwise it
   * is the plain create, with the library item copied in when one was picked.
   *
   * Both callers go through this -- the explicit submit and _ensureDraftFinding's own early create --
   * so a finding that starts life as a pasted screenshot is linked exactly like one that starts as a
   * filled-in form.
   * @param {Record<string, unknown>} input @returns {Promise<import("../api.js").Finding>} */
  _createFinding(input) {
    if (this.techniqueId) {
      return api.createFindingFromTechnique(this.engagementId, {
        ...input,
        methodology_step_id: this.methodologyStepId,
        technique_id: this.techniqueId,
      });
    }
    return api.createFinding(this.engagementId, input, this._libraryItemId || undefined);
  }

  _resetForm() {
    this._title = "";
    this._severity = "medium";
    this._severityTouched = false;
    this._findingClass = "vulnerability";
    this._cvssVector = "";
    this._cvssScore = "";
    this._cvssFreeText = null;
    this._cvssDraft = {};
    this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[this._severity];
    this._content = Object.fromEntries(CONTENT_FIELD_KEYS.map((key) => [key, ""]));
    this._extraFieldsOrder = this._computeExtraFieldsOrder();
    this._showExtraFields = false;
    this._libraryItemId = "";
    this._originTestCaseId = "";
    this._draftFindingId = "";
    this._lastWritten = "";
    this._textEntered = false;
    this._error = "";
  }

  /** Linking a technique is real input, so it creates the finding the same way a pasted screenshot or
   * a typed title does (task MULTILINK-CREATE): peart-finding-techniques has no finding to link to on
   * this screen until something makes one, and it asks through this rather than creating anything
   * itself. Seeded from a technique, _ensureDraftFinding goes through createFindingFromTechnique, so
   * the seeded technique is already the primary link and the one being added lands after it.
   * @returns {Promise<string>} */
  _ensureFindingForLink = () => this._ensureDraftFinding();

  /** Creates the underlying finding on first real input (a pasted screenshot or a typed title,
   * whichever comes first), idempotently: a second caller while one is already in flight -- title
   * blur and an immediate paste can land close enough together to overlap, since blur fires this
   * without awaiting it -- shares the same in-flight promise instead of racing a second POST, and a
   * caller after one already succeeded just gets the same id back.
   *
   * @param {"form"|"paste"} [reportTo] where a failure's message lands. The first gesture to ask
   * wins: a second one joining a creation already in flight shares its promise and its reporting.
   * @returns {Promise<string>} the draft finding's own id, or "" if nothing was created */
  _ensureDraftFinding(reportTo = "form") {
    if (this._draftFindingId) return Promise.resolve(this._draftFindingId);
    if (this._draftCreatingPromise) return this._draftCreatingPromise;

    this._draftCreatingPromise = (async () => {
      this._draftCreating = true;
      try {
        // The form is typeable from its first paint, deliberately, while listAssets is still in the
        // air. Waiting here is what keeps a gesture inside that window from POSTing without the
        // asset the server requires -- which used to fail with "asset_id is required" and leave the
        // draft uncreated for good (task DRAFT-WAITS-FOR-ITS-ASSET).
        await this._assetsLoaded;
        // An engagement with no asset at all has nothing to attach a finding to. Its own bootstrap
        // form is what the pentester needs next, so this says nothing and creates nothing.
        if (!this._assetId) return "";
        const input = { ...this._buildInput(), title: this._title.trim() || this.t("findingCreate.untitledPlaceholder") };
        const written = this._snapshotOf(input);
        const finding = await this._createFinding(input);
        migrateTextareaSizes("finding:new", `finding:${finding.id}`);
        this._draftFindingId = finding.id;
        if (!this._title.trim()) this._title = finding.title;
        this._lastWritten = written;
      } catch {
        // The catalogue's own sentence, never api.apiErrorMessage: this failure reaches a pentester
        // who did nothing but type a title, and the API's field-level wording ("asset_id is
        // required") named a field no one on this screen has heard of.
        const message = this.t("findingCreate.draftCreateFailed");
        if (reportTo === "paste") this._pasteError = message;
        else this._error = message;
      } finally {
        this._draftCreating = false;
        this._draftCreatingPromise = null;
      }
      return this._draftFindingId;
    })();
    return this._draftCreatingPromise;
  }

  /** The title and content fields of one payload, as a comparable string, so "dirty" is a comparison
   * instead of a flag somebody has to remember to clear. Severity, class and the rest are left out on
   * purpose: they have defaults, so they are never unsaved work in the sense this is about -- text
   * that was typed and would be gone.
   *
   * Taken from a payload rather than read off the element, because the two differ exactly where it
   * matters: a request is built, then awaited, and anything typed while it is in flight was not in
   * it. Reading the element on the way back would record that text as written when the server never
   * received it. Reasoning, not a measurement: staging that window reliably in a browser test is not
   * something the suite here manages, so this is the cheaper of two orderings rather than a fix for
   * an observed loss.
   * @param {{title?: unknown}} payload @returns {string} */
  _snapshotOf(payload) {
    return JSON.stringify([
      String(payload.title ?? ""),
      ...CONTENT_FIELD_KEYS.map((key) => String(/** @type {Record<string, unknown>} */ (payload)[key] ?? "")),
    ]);
  }

  /** What is on screen right now, in the same shape _snapshotOf produces for a payload.
   * @returns {string} */
  _writableSnapshot() {
    return this._snapshotOf({ title: this._title, ...this._content });
  }

  /** Whether there is typed text that the server does not have. Before any draft exists _lastWritten
   * is empty, so anything typed counts -- which is right: leaving then loses all of it. */
  get isDirty() {
    const snapshot = this._writableSnapshot();
    if (snapshot === this._lastWritten) return false;
    return this._title.trim() !== "" || CONTENT_FIELD_KEYS.some((key) => (this._content[key] ?? "").trim() !== "");
  }

  /** Writes what has been typed, without submitting, creating the draft first when the typing never
   * produced one: closing the form has to have somewhere to put the text instead of dropping it.
   *
   * Only four gestures create a draft on their own -- blurring a filled title, pasting a capture,
   * linking a technique, adjusting the severity -- so a form carrying nothing but a typed content
   * field reached this with no draft at all, and the early return dropped every word of it. Typed
   * text is not lesser work than a pasted screenshot, and _ensureDraftFinding already knows how to
   * name a draft that has no title of its own, so the draft is created here rather than refused
   * (task THE-ESCAPE-DOES-NOT-TAKE-THE-TITLE-WITH-IT, stage 2).
   *
   * Still a no-op on a form nobody worked: isDirty decides whether anything is written at all, and
   * _textEntered decides whether something may be created, which is the narrower question. They
   * differ on exactly one surface and it is the busiest one: the cockpit seeds the title and three
   * content fields from the technique, so an untouched creation drawer is dirty, and creating on
   * dirty alone would leave a finding behind every time somebody opened that drawer and changed
   * their mind.
   *
   * Throws on failure, the same contract evidence-annotator.js's own saveIfDirty established, so
   * finding-drawer.js can keep the drawer open rather than close over an error.
   *
   * Only the fields _buildInput carries: nothing here touches publication, the severity adjustment,
   * or anything else the submit does beyond the finding's own content. */
  async saveIfDirty() {
    // A title blur fires _ensureDraftFinding without awaiting it, so the id can still be in the air
    // at this very moment. Reading _draftFindingId before that promise settles is what lost the text
    // typed after the title: the field read empty, the early return fired, and the POST landed a
    // moment later carrying only what had been written before it.
    //
    // Measured, because it matters to anyone deciding whether this line may go: it and the creation
    // below each repair that loss on their own, since _ensureDraftFinding joins the very same
    // promise rather than racing a second POST. Removing either one keeps the in-flight case green
    // and removing both is the state this task found. What this line adds is that every decision
    // after it reads a settled element, so the no-op promise below ("nothing changed") is answered
    // against what the server has rather than against what it is in the middle of being told.
    if (this._draftCreatingPromise) await this._draftCreatingPromise;
    if (!this.isDirty) return;
    if (!this._draftFindingId) {
      if (!this._textEntered) return;
      await this._ensureDraftFinding();
      if (!this._draftFindingId) {
        // Two silences that are not the same thing. An engagement with no asset has nothing to
        // attach a finding to, and _ensureDraftFinding saying so by creating nothing is not a
        // failure anybody needs told. Anything else is a creation that failed with its own message
        // already on screen, and resolving here would close the drawer over the text this exists to
        // keep.
        if (!this._assetId) return;
        throw new Error("the draft finding could not be created");
      }
      // The POST carried the text, so there is nothing left for the PATCH below to write.
      if (!this.isDirty) return;
    }
    this._error = "";
    try {
      const input = this._buildInput();
      const written = this._snapshotOf(input);
      await api.updateFinding(this._draftFindingId, input);
      this._lastWritten = written;
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      throw err;
    }
  }

  _onTitleBlur() {
    if (this._title.trim() && !this._draftFindingId) {
      this._ensureDraftFinding();
    }
  }

  /** The title as a person typed it, apart from the seed _loadTechniqueDefaults writes: both end in
   * _title, and only one of them is work that closing the form must not drop.
   * @param {string} value */
  _setTitle(value) {
    this._title = value;
    this._textEntered = true;
  }

  /** @param {string} key @param {string} value */
  _setContentField(key, value) {
    this._content = { ...this._content, [key]: value };
    this._textEntered = true;
  }

  /** Mirrors finding-editor.js's own _setField: changing severity overwrites remediation_due_days
   * with the new severity's own default, even over a value already typed -- see
   * DEFAULT_REMEDIATION_DUE_DAYS's own doc comment for why. Also the one thing that ever marks
   * _severityTouched true: from here on, _setCvssMetric's own suggestion never overwrites this
   * field again for the rest of this finding's own creation -- see that method's own doc comment.
   * @param {import("../api.js").Severity} value */
  _setSeverity(value) {
    this._severity = value;
    this._severityTouched = true;
    this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[value];
  }

  /** Mirrors finding-editor.js's own _toggleExtraFields (task EDITOR-ADJUST-6): a plain flip, since
   * a filled field never depends on this flag to render any more -- only the still-empty ones do,
   * and there is no content in that group left to fall back to a default from. */
  _toggleExtraFields() {
    this._showExtraFields = !this._showExtraFields;
  }

  get _cvssVectorParses() {
    return parseCvssV31Vector(this._cvssVector) !== null;
  }

  /** Mirrors finding-editor.js's own _cvssIsFreeText -- see that getter's own doc comment. */
  get _cvssIsFreeText() {
    return this._cvssFreeText ?? (Boolean(this._cvssVector) && !this._cvssVectorParses);
  }

  /** Mirrors finding-editor.js's own _toggleCvssFreeText -- see that method's own doc comment. */
  _toggleCvssFreeText() {
    const currentlyFreeText = this._cvssIsFreeText;
    const next = !currentlyFreeText;
    if (!next) {
      this._cvssDraft = parseCvssV31Vector(this._cvssVector) ?? {};
    }
    this._cvssFreeText = next;
  }

  /** Mirrors finding-editor.js's own _setCvssMetric, plus one thing that element deliberately does
   * not do: once the vector is complete, this fills Severity with the CVSS v3.1 score's own
   * official qualitative rating (severityFromCvssScore) as a starting suggestion -- reported
   * directly ("a Severidade deve ser 'a princípio' calculada a partir do CVSS, mas passível de ser
   * alterada") -- but only while _severityTouched is still false, i.e. only before the pentester has
   * ever picked Severity themselves on this finding; _setSeverity is the one thing that flips it,
   * permanently, for the rest of this creation. docs/prd.md section 4.1 ("CVSS é documental... nunca
   * sobrescreve a severidade automaticamente") is why this stays scoped to the moment a value is
   * merely a placeholder nobody chose yet. finding-editor.js's own copy derives too since task
   * EDITOR-ADJUST-3, but on a narrower rule -- see its own _deriveSeverityFromCvss: there, editing
   * the CVSS is the gesture that hands the decision to the score, and a finding merely opened never
   * has its stored severity touched. */
  _setCvssMetric(key, value) {
    this._cvssDraft = { ...this._cvssDraft, [key]: value };
    this._cvssVector = buildCvssV31Vector(this._cvssDraft) ?? "";
    const score = calculateCvssV31Score(this._cvssDraft);
    this._cvssScore = score ?? "";
    if (score !== null && !this._severityTouched) {
      this._severity = severityFromCvssScore(score);
      this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[this._severity];
    }
  }

  /** The action row's own single upload target, shared by the paste path (_handlePaste) and the
   * accessible file-picker path (_handleEvidenceFileChange) below, before or after a draft finding
   * exists: with no draft yet, the first file ever attached here also has to create the finding it
   * will attach to (_ensureDraftFinding), then uploads directly since peart-evidence-annotator has
   * not mounted yet to do it instead. _ensureDraftFinding setting _draftFindingId is what makes that
   * element mount for the very first time (_renderEvidenceAnnotator's own condition), on the SAME
   * render pass this function is still paused inside its own `await api.uploadEvidence(...)` line
   * for -- its first _load() fires immediately on mount and reliably beats that upload to the
   * server, finding nothing yet. reload() afterward is what makes it actually pick up what it
   * missed; without it the item would stay invisible here until a full page reload happened to call
   * _load() again with the upload already long done. With a draft already there, none of this
   * applies: the element mounted and loaded a while ago, so this forwards straight to its own public
   * uploadFile instead (its own doc comment explains why paste zones are the host's job now), which
   * updates its _items directly with no fetch to race. Either way, a successful upload always
   * reveals the evidence area, even from collapsed: the pentester acted on this specific file
   * moments ago, so hiding the result of their own action would be surprising regardless of the
   * section's resting state.
   * @param {File} file */
  async _uploadEvidenceFile(file) {
    this._pasteUploading = true;
    this._pasteError = "";
    try {
      if (this._draftFindingId) {
        /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
        const annotator = this.querySelector("peart-evidence-annotator");
        await annotator?.uploadFile(file);
      } else {
        // "paste": this gesture is a paste, so a failed creation belongs in the paste card's own
        // message, beside the thumbnail that never appeared, and not in the form's general slot.
        const findingId = await this._ensureDraftFinding("paste");
        if (!findingId) return;
        const created = await api.uploadEvidence(findingId, file);
        await this.updateComplete;
        /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
        const annotator = this.querySelector("peart-evidence-annotator");
        await annotator?.reload();
        // ...and open what was just pasted for marking, which the other branch gets for free from
        // uploadFile's own select (task EDITOR-ADJUST: a paste opens the markup surface, always).
        annotator?.openEvidence(created.id);
      }
      /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
      const annotator = this.querySelector("peart-evidence-annotator");
      if (annotator) annotator.collapsed = false;
    } catch (err) {
      this._pasteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._pasteUploading = false;
    }
  }

  /** @param {ClipboardEvent} event */
  async _handlePaste(event) {
    const file = extractPastedImageFile(event);
    if (!file) return;
    event.preventDefault();
    await this._uploadEvidenceFile(file);
  }

  /** Task A11Y-EVIDENCE-FILE's own keyboard/screen-reader path: the native file picker's own
   * "change" event, fired once a file is actually chosen (or the picker is dismissed with none,
   * which files?.[0] below leaves as a no-op). Resetting the input's own value is what lets the
   * same file be re-chosen a second time -- browsers do not fire "change" again for an unchanged
   * value otherwise.
   * @param {Event} event */
  async _handleEvidenceFileChange(event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files?.[0];
    if (!file) return;
    input.value = "";
    await this._uploadEvidenceFile(file);
  }

  /** Opens the native file picker via the hidden <input type=file> below -- a real, focusable,
   * keyboard-operable <button> driving it, not the label+hidden-input pattern the avatar/cover/
   * header pickers elsewhere in this codebase use (a <label> is never focusable, and its own
   * associated hidden input is invisible to a screen reader either way). Its own id
   * ("evidence-file-input-create") is distinct from finding-editor.js's own "evidence-file-input":
   * both elements can coexist on the same page (findings-list.js's own inline row editor), and a
   * shared id would make this querySelector -- and the browser's own id-based label association, if
   * either ever grew one -- resolve to whichever instance happens to come first in document order. */
  _openEvidenceFilePicker() {
    /** @type {HTMLInputElement | null} */
    const input = this.querySelector("#evidence-file-input-create");
    input?.click();
  }

  /** "Cancelar e apagar tudo" (docs/prompts.md task 14.9): a draft still at its own untouched
   * placeholder title, with no evidence attached, is deleted on one click; anything more real asks
   * for confirmation first, the same window.confirm() gate engagement-detail.js's own _deleteAsset
   * already uses for a destructive action with no undo. */
  /**
   * Whether this draft holds anything worth keeping. One rule, asked by both the cancel button and
   * every automatic exit (discardEmptyDraft), so the two can never disagree about what "empty" is.
   *
   * An upload still in flight counts as content. listEvidence can honestly answer "none" while a
   * paste is still being sent, which is unlikely right after someone clicks Cancel and entirely
   * ordinary when they paste a screenshot and close the drawer straight after. Every unknown here
   * resolves to "has content": the wrong answer in that direction costs an empty row in the list,
   * and in the other it deletes the capture the pentester just pasted.
   */
  async _draftHasContent() {
    const untouchedTitle = !this._title.trim() || this._title === this.t("findingCreate.untitledPlaceholder");
    // Fase 21's own content fields are reachable before the finding is even submitted now, so an
    // untouched title alone no longer proves there is nothing real to lose -- the pentester may
    // have started with Executive summary instead.
    const untouchedContent = CONTENT_FIELD_KEYS.every((key) => !this._content[key].trim());
    if (!untouchedTitle || !untouchedContent) return true;
    if (this._pasteUploading) return true;
    try {
      return (await api.listEvidence(this._draftFindingId)).length > 0;
    } catch {
      return true; // Unknown state: err on the side of keeping, never of destroying.
    }
  }

  /**
   * Deletes this draft if, and only if, it is provably empty -- and says nothing either way.
   *
   * Called by whoever takes the creation pane off screen: the drawer closing, the findings list
   * switching to another finding or changing a filter. Reported from real use: those exits left a
   * row reading "Achado sem título" behind every time, because _ensureDraftFinding has to create the
   * finding on the first blur or paste so evidence has somewhere to attach.
   *
   * Leaving and cancelling are different gestures and behave differently on purpose. Cancel means "I
   * want this gone", so it may ask before destroying something substantive. Leaving means "I am going
   * elsewhere": it never destroys anything substantive and never asks. A draft with a pasted
   * screenshot, a typed title or any filled field simply stays, silently -- a confirmation dialog on
   * every close would be worse than the rows this exists to stop.
   *
   * A failed delete is swallowed: the pane closes, the draft stays, and that is exactly today's
   * behaviour. An error dialog in the middle of someone leaving would be the same mistake as asking.
   */
  async discardEmptyDraft() {
    if (!this._draftFindingId) return;
    if (await this._draftHasContent()) return;
    const id = this._draftFindingId;
    try {
      await api.deleteFinding(id);
      this._draftFindingId = "";
      this._lastWritten = "";
    } catch {
      // Stays. See this method's own doc comment.
    }
  }

  async _cancelAndDeleteDraft() {
    if (!this._draftFindingId) return;

    if ((await this._draftHasContent()) && !window.confirm(this.t("findingCreate.cancelConfirm"))) return;

    this._deletingDraft = true;
    this._deleteError = "";
    try {
      await api.deleteFinding(this._draftFindingId);
      this._draftFindingId = "";
      this._title = "";
      this._severity = "medium";
      this._severityTouched = false;
      this._findingClass = "vulnerability";
      this._cvssVector = "";
      this._cvssScore = "";
      this._cvssFreeText = null;
      this._cvssDraft = {};
      this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[this._severity];
      this._content = Object.fromEntries(CONTENT_FIELD_KEYS.map((key) => [key, ""]));
      this._extraFieldsOrder = this._computeExtraFieldsOrder();
      this._showExtraFields = false;
      this._libraryItemId = "";
      this._originTestCaseId = "";
      this._textEntered = false;
    } catch (err) {
      this._deleteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._deletingDraft = false;
    }
  }

  render() {
    if (!this.engagementId) return "";
    return html`
      <div>
        <!-- No heading of its own since task FINAL-3b: this form is mounted inside the finding
             drawer, whose own head already names it. Two headings one above the other was the first
             thing the drawer made visible about this surface. -->
        ${this.formError(this._error)}
        ${this._assetsFailed
          ? html`
              <button
                class="peart-button peart-button--secondary peart-finding-assets-retry" type="button"
                @click=${() => this._retryAssets()}
              >
                ${this.t("findingCreate.assetsRetry")}
              </button>
            `
          : ""}
        ${this._showAssetForm && this._assets.length === 0
          ? (this._isAdmin ? this._renderAssetForm() : this._renderNoAssetNotice())
          : this._renderFindingForm()}
        <!-- Not nested inside _renderFindingForm's own <form>: peart-library-item-dialog.js carries
             its own <form>, and HTML forbids a <form> descendant of another <form> -- the browser's
             own parser silently breaks whichever one loses, which is exactly what made
             ".peart-finding-create form button[type='submit']" (finding_create_test.go's own
             selector, matching the FIRST submit button in document order) click this dialog's own
             "Create item" button instead of the real finding submit further down, twice more after
             that (cockpit_test.go, the same shape of selector), before task HYGIENE-2 stopped
             re-deriving this per test: internal/webtest's own SubmitFinding() is the one place that
             knows the real submit lives in .peart-drawer-foot, a sibling of this element rather than
             a descendant of its own <form>, and every finding-submitting test now goes through it
             instead of writing this selector by hand again. -->
        <peart-library-item-dialog></peart-library-item-dialog>
      </div>
    `;
  }

  /** @param {string} value @param {string} label @param {string} selectedValue */
  _renderEnumOption(value, label, selectedValue) {
    return html`<option value=${value} ?selected=${value === selectedValue}>${label}</option>`;
  }

  /** @param {import("../api.js").LibraryItem} item @param {string} selectedId */
  _renderLibraryItemOption(item, selectedId) {
    return html`<option value=${item.id} ?selected=${item.id === selectedId}>${item.title}</option>`;
  }

  /** Opens peart-library-item-dialog.js's own dialog, pre-filled from whatever is currently typed
   * into this pre-submit form -- title/class/severity plus the same content fields
   * library-item-dialog.js's own `open` doc comment names, mapped from this element's own separate
   * state (`_title`/`_findingClass`/`_severity`/`_content`) into that dialog's shared prefill shape.
   * Nothing here waits for _ensureDraftFinding: adding to the library is independent of whether this
   * finding itself is ever actually created, exactly the guarantee reported directly ("mesmo que o
   * achado sendo criado seja cancelado ou alterado, deve funcionar a adição do item à biblioteca"). */
  _openLibraryItemDialog() {
    /** @type {import("./library-item-dialog.js").PeartLibraryItemDialog | null} */
    const dialog = this.querySelector("peart-library-item-dialog");
    dialog?.open({
      title: this._title,
      class: this._findingClass,
      severity: this._severity,
      executive_summary: this._content.executive_summary,
      technical_description: this._content.technical_description,
      recommendation: this._content.recommendation,
      references_note: this._content.references_note,
      defense_note: this._content.defense_note,
      exploitation_steps: this._content.exploitation_steps,
    });
  }

  /** Mirrors finding-editor.js's own _openCvssDialog/_closeCvssDialog -- see that method's own doc
   * comment. */
  _openCvssDialog() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-cvss-dialog");
    dialog?.showModal();
  }

  _closeCvssDialog() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-cvss-dialog");
    dialog?.close();
  }

  /** Mirrors finding-editor.js's own _openAdjustmentDialog/_closeAdjustmentDialog: the draft is
   * seeded from this._severityAdjusted/_severityAdjustReason, the last value the server confirmed
   * (empty until a draft finding exists and an adjustment has actually been saved to it) -- there is
   * no this._finding here to read instead. */
  _openAdjustmentDialog() {
    this._adjustmentDraftSeverity = this._severityAdjusted ?? "";
    this._adjustmentDraftReason = this._severityAdjustReason;
    this._adjustmentError = "";
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-severity-adjustment-dialog");
    dialog?.showModal();
  }

  _closeAdjustmentDialog() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-severity-adjustment-dialog");
    dialog?.close();
  }

  /** PUT /findings/{id}/severity-adjustment needs a real finding id, which does not exist yet on a
   * fresh creation screen -- _ensureDraftFinding is the same "create on first real input" this
   * element's own technique-linking path (_ensureFindingForLink) already goes through, reused here
   * rather than a second way to bring a draft into existence. */
  async _saveAdjustment() {
    if (!this._adjustmentDraftSeverity) {
      this._adjustmentError = this.t("findingEditor.adjustmentSeverityRequired");
      return;
    }
    if (!this._adjustmentDraftReason.trim()) {
      this._adjustmentError = this.t("findingEditor.adjustmentReasonRequired");
      return;
    }
    this._adjustmentSaving = true;
    this._adjustmentError = "";
    try {
      const findingId = await this._ensureDraftFinding();
      if (!findingId) {
        this._adjustmentError = this.t("common.unexpectedFailure");
        return;
      }
      const updated = await api.setSeverityAdjustment(findingId, {
        severity_adjusted: /** @type {import("../api.js").Severity} */ (this._adjustmentDraftSeverity),
        reason: this._adjustmentDraftReason.trim(),
      });
      this._severityAdjusted = updated.severity_adjusted;
      this._severityAdjustReason = updated.severity_adjust_reason ?? "";
      this._closeAdjustmentDialog();
    } catch (err) {
      this._adjustmentError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._adjustmentSaving = false;
    }
  }

  /** Clearing an adjustment that was never saved (the draft finding does not exist, or exists but
   * carries none) is simply closing the dialog -- there is nothing on the server to delete yet. */
  async _clearAdjustment() {
    if (!this._draftFindingId || !this._severityAdjusted) {
      this._closeAdjustmentDialog();
      return;
    }
    this._adjustmentSaving = true;
    this._adjustmentError = "";
    try {
      await api.removeSeverityAdjustment(this._draftFindingId);
      this._severityAdjusted = null;
      this._severityAdjustReason = "";
      this._closeAdjustmentDialog();
    } catch (err) {
      this._adjustmentError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._adjustmentSaving = false;
    }
  }

  /** The CVSS dialog, carrying the picker (or the free-text override) and each metric's own full name
   * and chosen description. The summary button that opens it comes from the shared rail since task
   * EDITOR-RAIL-UNIFY, the same as the editor's.
   * @param {Record<string, string>} fields */
  _renderCvssDialog(fields) {
    const freeText = this._cvssIsFreeText;
    return html`
      <dialog class="peart-cvss-dialog">
        <h3>${fields.cvss_vector}</h3>
        <p class="peart-cvss-dialog-toggle">
          <button type="button" class="peart-button--link" @click=${this._toggleCvssFreeText}>
            ${freeText ? this.t("cvss.pickerToggle") : this.t("cvss.freeTextToggle")}
          </button>
        </p>
        ${freeText
          ? html`
              <div class="peart-field">
                <label for="finding-cvss-vector">${fields.cvss_vector}</label>
                <input
                  id="finding-cvss-vector" name="cvss_vector" type="text"
                  title=${this._cvssVector && !this._cvssVectorParses ? this.t("cvss.customVectorHint") : ""}
                  .value=${this._cvssVector}
                  @input=${(/** @type {InputEvent} */ e) => { this._cvssVector = /** @type {HTMLInputElement} */ (e.target).value; }}
                >
              </div>
              <div class="peart-field">
                <label for="finding-cvss-score">${this.t("field.cvssShort")}</label>
                <input
                  id="finding-cvss-score" name="cvss_score" type="number"
                  .value=${this._cvssScore}
                  @input=${(/** @type {InputEvent} */ e) => { this._cvssScore = /** @type {HTMLInputElement} */ (e.target).value; }}
                >
              </div>
            `
          : html`
              <div class="peart-cvss-dialog-metrics">
                ${CVSS_V31_METRICS.map(
                  (metric) => html`
                    <label class="peart-cvss-dialog-metric">
                      <span>${metric.key} — ${this.t(metric.nameKey)}</span>
                      <select
                        .value=${this._cvssDraft[metric.key] ?? ""}
                        @change=${(/** @type {Event} */ e) =>
                          this._setCvssMetric(metric.key, /** @type {HTMLSelectElement} */ (e.target).value)}
                      >
                        <option value="">—</option>
                        ${metric.values.map((v) => html`<option value=${v.value}>${this.t(v.labelKey)}</option>`)}
                      </select>
                      <span class="peart-cvss-dialog-desc">
                        ${this._cvssDraft[metric.key] ? cvssOptionDescription(metric.key, this._cvssDraft[metric.key]) : ""}
                      </span>
                    </label>
                  `,
                )}
              </div>
              <p class="peart-cvss-dialog-vector">${buildCvssV31Vector(this._cvssDraft) ?? this.t("cvss.incomplete")}</p>
            `}
        <button type="button" class="peart-button peart-button--secondary" @click=${this._closeCvssDialog}>
          ${this.t("common.close")}
        </button>
      </dialog>
    `;
  }

  /** Mirrors finding-editor.js's own _renderAdjustmentDialog -- see that method's own doc comment.
   * hasAdjustment reads this._severityAdjusted, the last value the server confirmed, not the
   * dialog's own draft. */
  _renderAdjustmentDialog() {
    const hasAdjustment = !!this._severityAdjusted;
    return html`
      <dialog class="peart-severity-adjustment-dialog">
        <h3>${this.t("field.severityAdjusted")}</h3>
        ${renderSeverityPills(
          this._adjustmentDraftSeverity,
          (value) => { this._adjustmentDraftSeverity = value; },
          { name: "severity_adjusted" },
        )}
        <label class="peart-field">
          <span>${this.t("field.severityAdjustReason")}</span>
          <textarea
            .value=${this._adjustmentDraftReason}
            @input=${(/** @type {Event} */ e) => {
              this._adjustmentDraftReason = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </label>
        ${this._adjustmentError ? html`<p class="peart-field-error">${this._adjustmentError}</p>` : ""}
        <div class="peart-severity-adjustment-dialog-actions">
          ${hasAdjustment
            ? html`
                <button
                  type="button" class="peart-button peart-button--danger"
                  ?disabled=${this._adjustmentSaving}
                  @click=${this._clearAdjustment}
                >${this.t("findingEditor.adjustmentClearButton")}</button>
              `
            : ""}
          <button type="button" class="peart-button peart-button--secondary" @click=${this._closeAdjustmentDialog}>
            ${this.t("common.cancel")}
          </button>
          <button
            type="button" class="peart-button peart-button--primary"
            ?disabled=${this._adjustmentSaving}
            @click=${this._saveAdjustment}
          >${this._adjustmentSaving ? this.t("common.saving") : this.t("findingEditor.adjustmentSaveButton")}</button>
        </div>
      </dialog>
    `;
  }

  /** Fase 22's own "não mostre a string inicial 'OWASP Web Security Testing Guide -', mostre
   * apenas a partir de 'WSTG*'": frameworkName made every option (and the select's own collapsed
   * width once one was chosen) grow with the framework's full name, which for OWASP WSTG is long
   * enough on its own to be the thing "crescendo o dropdown". The code already carries everything
   * needed to place a test case (it is the catalogue's own stable identifier, e.g. "WSTG-INPV-01"),
   * so dropping frameworkName here is not a loss of information -- it is general, not a WSTG-only
   * special case, since any framework's own code prefix already identifies which catalogue it is
   * from without repeating that catalogue's full name next to it.
   * @param {import("../api.js").TestCase & {frameworkName: string}} testCase @param {string} selectedId */
  _renderTestCaseOption(testCase, selectedId) {
    return html`
      <option value=${testCase.id} ?selected=${testCase.id === selectedId}>${testCase.code} — ${testCase.title}</option>
    `;
  }

  /** fillRemaining is for the one field per column meant to absorb whatever height
   * .peart-primary-fields-flex's own align-items: stretch leaves once the two columns are forced to
   * match the taller one's height: technical_description on the left, references_note on the right
   * (see _renderFindingForm) -- title/executive_summary/recommendation and the methodology/metadata
   * block below references_note all stay their own fixed, compact size regardless of which column
   * ends up taller, so growth never lands past the fixed block at the bottom of the right column.
   * Task SIZE-MEM-1's own per-finding storage key: "finding:<id>:<field>", or "finding:new:<field>"
   * before a draft exists yet -- _ensureDraftFinding's own migrateTextareaSizes call below is what
   * carries a size dragged before that point over to the real id, rather than losing it.
   * @param {string} key @param {string} label @param {boolean} [fillRemaining] */
  /** One content field, in the shape finding-editor.js renders one (task EDITOR-REDESIGN): a label
   * row that also carries whether publication needs this field, then the control. The two surfaces
   * describe a field the same way now, which is the whole point of the mockup having one editor.
   * @param {string} key @param {string} label @param {{onBlur?: () => void}} [config] onBlur is
   * _reorderExtraFieldsOnBlur for an extra field (task EDITOR-ADJUST-7), a no-op for every other
   * caller -- mirrors finding-editor.js's own _renderTextareaControl. */
  _renderContentTextarea(key, label, config = {}) {
    const { onBlur = () => {} } = config;
    const storageKey = `finding:${this._draftFindingId || "new"}:${key}`;
    return html`
      <div class="peart-finding-field peart-field">
        <div class="peart-finding-field-head">
          <h4><label for=${`create-field-${key}`}>${label}</label></h4>
          ${PUBLISH_REQUIRED_FIELDS.has(key)
            ? html`<span class="peart-finding-req">${this.t("findingEditor.requiredToPublish")}</span>`
            : ""}
        </div>
        <textarea
          id=${`create-field-${key}`}
          class=${DEFAULT_TEXTAREA_SIZE_CLASS}
          data-size-key=${storageKey}
          name=${key}
          .value=${this._content[key]}
          @input=${(/** @type {Event} */ e) => this._setContentField(key, /** @type {HTMLTextAreaElement} */ (e.target).value)}
          @blur=${onBlur}
          @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, storageKey)}
        ></textarea>
      </div>
    `;
  }

  /**
   * The rail: everything about the finding that is not its prose, in the cards the mockup draws --
   * plus the two this surface has and the editor does not, since only creation picks an asset, a
   * library item to copy from, or creates an asset on the spot.
   * @param {Record<string, string>} fields
   */
  /**
   * The rail, from the shared helpers (task EDITOR-RAIL-UNIFY) plus the two cards only creation has.
   *
   * Before this, creation drew a rail of its own: a bare severity select, a disposition missing its
   * publication and verification rows, no mappings and no evidence. Every one of those was a
   * hand-mirrored copy that had fallen behind the editor's, which is exactly why they are function
   * calls now. Asset and Library stay here because they exist only while a finding is being created.
   *
   * The publication and verification rows read "draft" and the initial verification status because
   * that is what a finding being created actually is -- not a placeholder, the real initial state.
   * @param {Record<string, string>} fields
   */
  _renderCreateRail(fields) {
    return html`
      <aside class="peart-finding-rail">
        ${renderSeverityCard({
          severity: this._severity,
          severityAdjusted: this._severityAdjusted,
          cvssScore: this._cvssScore,
          cvssVector: this._cvssVector,
          isVulnerability: this._findingClass === "vulnerability",
        }, {
          onSeverity: (value) => this._setSeverity(value),
          onOpenCvss: this._openCvssDialog,
          onOpenAdjustment: this._openAdjustmentDialog,
        })}
        ${this._findingClass === "vulnerability" ? this._renderCvssDialog(fields) : ""}
        ${this._renderAdjustmentDialog()}
        ${renderDispositionCard({
          findingClass: this._findingClass,
          remediationDueDays: this._remediationDueDays,
          publicationState: "draft",
          verificationStatus: "open",
        }, {
          onClass: (value) => { this._findingClass = value; },
          onRemediationDays: (value) => { this._remediationDueDays = value; },
        })}
        ${renderEvidenceCard({
          thumbs: this._evidenceItems
            .filter((item) => item.kind === "image")
            .map((item) => ({
              id: item.id, src: api.evidenceContentURL(item.id), alt: item.original_filename || item.kind,
            })),
          pasteBusy: this._pasteUploading,
          pasteError: this._pasteError,
        }, {
          onPaste: this._handlePaste,
          onChooseFile: this._openEvidenceFilePicker,
          onGoToEvidence: () => this._goToEvidence(),
          fileInputId: "evidence-file-input-create",
          onFileChange: this._handleEvidenceFileChange,
        })}
        <!-- task EDITOR-ADJUST-8: Evidência is a hand-filled field (starts blank) while Mapeamentos
             is a live, automatic union of the linked techniques' own CWE/WSTG/ASVS -- what gets
             filled in comes before what gets read, the same order finding-editor.js's own rail
             already uses (EDITOR-ADJUST-7). -->
        <!-- canCurate false: a finding's own mappings are written through
             PUT /findings/{id}/mappings, and there is no id until this form has been saved. So the
             curation row is not drawn at all here, and the note takes its place (task
             CREATION-CURATION-FORM-HIDDEN). It used to be drawn disabled, to show that curation
             exists and when it arrives; what that produced was a form-shaped thing inviting the
             gesture it refuses -- reported by the pentester, who clicked the fields and went looking
             for a stale build. The note carries what the disabled row was there to say, and hiding
             an unavailable control is what the compliance section of this same card already does
             (see finding-rail.js's own comment on the compliance model). Deliberately not accumulated in
             memory for the submit: that would duplicate the write path for a small gain. -->
        ${renderMappingsCard({ entries: this._mappingEntries, canCurate: false }, { onAddMapping: () => {} })}

        <section class="peart-card peart-finding-rail-card">
          <div class="peart-card-head"><h3>${this.t("findingCreate.libraryItemLabel")}</h3></div>
          <div class="peart-card-body">
            <label class="peart-field" for="finding-library-item">
              <span>
                ${this.t("findingCreate.libraryItemLabel")}
                ${this._draftFindingId
                  ? html`<span class="peart-field-hint-icon peart-field-hint-icon--warning" title=${this.t("findingCreate.libraryItemLockedHint")}>?</span>`
                  : ""}
              </span>
              <select
                id="finding-library-item" name="library_item_id"
                ?disabled=${!!this._draftFindingId}
                @change=${(/** @type {Event} */ e) => {
                  this._libraryItemId = /** @type {HTMLSelectElement} */ (e.target).value;
                }}
              >
                <option value="" ?selected=${this._libraryItemId === ""}>${this.t("findingCreate.noLibraryItem")}</option>
                ${this._libraryItems.map((item) => this._renderLibraryItemOption(item, this._libraryItemId))}
              </select>
            </label>
            <div class="peart-finding-add-to-library">
              <button
                type="button" class="peart-button peart-button--secondary peart-library-item-add-button"
                @click=${this._openLibraryItemDialog}
              >
                ${this.t("findingCreate.addToLibraryButton")}
              </button>
              <span class="peart-field-hint-icon" title=${this.t("findingCreate.addToLibraryHint")}>?</span>
            </div>
          </div>
        </section>

        ${this._isAdmin ? this._renderNewAssetCard() : ""}
      </aside>
    `;
  }

  /**
   * The asset chip, for peart-finding-drawer's own header, beside "Novo achado" (task
   * EDITOR-ADJUST-4): the asset this finding is being written against is decided once, for the
   * whole drawer, the same way the finding's own title is -- not a field buried in the rail below.
   * Still required, still selectable, exactly as it always was; only its own framing changed (task
   * EDITOR-ADJUST-6, reported directly: a <select> with one asset in it is a dropdown-shaped box for
   * a fact that has no choice to make). A single asset now reads as a highlighted chip with nothing
   * to click into; more than one still opens the same switcher the chip always did, just without a
   * frame around it when there is nothing to switch between. See finding-editor.js's own
   * renderFooterActions for why this is public and how the host learns to re-render it.
   *
   * Reads asset_id through a hidden input rather than the chip button itself: the button's own type
   * is "button", never "submit", so nothing about it can accidentally submit the finding form the
   * way a stray <select required> inside that form already did not either -- the hidden input is
   * what #finding-create-form's own FormData.get("asset_id") still reads, unchanged.
   *
   * Every handler this template (and the switcher it opens) binds is an arrow function, never a bare
   * method reference, for the same reason renderFooterActions's own doc comment names: lit-html
   * commits this template into peart-finding-drawer's own render, not this element's, so a bare
   * `@click=${this._toggleAssetSwitcher}` would run with `this` pointing at the drawer.
   */
  renderAssetHeader() {
    if (this._assets.length === 0) return "";
    const selected = this._assets.find((a) => a.id === this._assetId) ?? null;
    return html`
      <div class="peart-finding-create-asset-header">
        <!-- No "required" attribute here: the HTML spec excludes type="hidden" from constraint
             validation outright, so it would be decorative at best, misleading at worst. What
             actually keeps asset_id non-empty whenever an asset exists is _loadFormData's own
             fallback to the first asset -- unchanged, the same guarantee the select element this
             replaced relied on too (one with no blank placeholder option auto-selects its first
             option). -->
        <input type="hidden" name="asset_id" form="finding-create-form" .value=${this._assetId}>
        <button
          type="button" class="peart-asset-chip peart-asset-chip--selected"
          aria-haspopup="true" aria-expanded=${this._assetSwitcherOpen ? "true" : "false"}
          @click=${() => this._toggleAssetSwitcher()}
        >
          <span class="peart-asset-chip-label">${this.t("field.assetId")}</span>
          <span class="peart-asset-chip-name">${selected?.name ?? ""}</span>
        </button>
        ${this._assetSwitcherOpen ? this._renderAssetSwitcher() : ""}
      </div>
    `;
  }

  _toggleAssetSwitcher() {
    this._assetSwitcherOpen = !this._assetSwitcherOpen;
    // Empty every time it opens: a filter left over from the last time it was open would otherwise
    // hide the very asset someone just picked, the next time they come back to change their mind.
    if (this._assetSwitcherOpen) this._assetSwitcherSearch = "";
  }

  /** @param {string} assetId */
  _pickAsset(assetId) {
    this._assetId = assetId;
    this._assetSwitcherOpen = false;
  }

  _openNewAssetFromSwitcher() {
    this._assetSwitcherOpen = false;
    this._showAssetForm = true;
  }

  /** Chips for a handful of assets (ASSET_CHIP_THRESHOLD), the same radiogroup-of-buttons shape
   * renderSeverityPills already established (finding-rail.js) for exactly this "one active choice
   * among a short fixed set" pattern; a compact search list past that, so a wide-scoped engagement's
   * own asset count never turns the header into a wall of chips. Either way ends in the same "＋ new
   * asset" row -- task's own "no mesmo lugar de hoje conceitualmente, sem poluir": one trigger, not
   * a second copy of the inline form beside it. */
  _renderAssetSwitcher() {
    const filtered = this._assetSwitcherSearch.trim()
      ? this._assets.filter(
          (a) => a.name.toLowerCase().includes(this._assetSwitcherSearch.trim().toLowerCase()),
        )
      : this._assets;
    return html`
      <div class="peart-asset-switcher">
        ${this._assets.length > ASSET_CHIP_THRESHOLD
          ? html`
              <input
                type="text" class="peart-asset-switcher-search"
                placeholder=${this.t("findingCreate.assetSwitcherSearchPlaceholder")}
                .value=${this._assetSwitcherSearch}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._assetSwitcherSearch = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
              <div class="peart-asset-switcher-list" role="listbox" aria-label=${this.t("field.assetId")}>
                ${filtered.length === 0
                  ? html`<p class="peart-card-empty">${this.t("findingCreate.assetSwitcherNoMatch")}</p>`
                  : filtered.map((a) => this._renderAssetSwitcherRow(a))}
              </div>
            `
          : html`
              <div class="peart-asset-switcher-chips" role="radiogroup" aria-label=${this.t("field.assetId")}>
                ${this._assets.map((a) => this._renderAssetSwitcherChip(a))}
              </div>
            `}
        <button type="button" class="peart-finding-technique-add-toggle" @click=${() => this._openNewAssetFromSwitcher()}>
          ${this.t("findingCreate.addNewAssetChip")}
        </button>
      </div>
    `;
  }

  /** @param {import("../api.js").Asset} asset */
  _renderAssetSwitcherChip(asset) {
    const isOn = asset.id === this._assetId;
    return html`
      <button
        type="button" role="radio" aria-checked=${isOn ? "true" : "false"}
        class="peart-asset-chip ${isOn ? "peart-asset-chip--selected" : ""}"
        @click=${() => this._pickAsset(asset.id)}
      >
        ${asset.name}
      </button>
    `;
  }

  /** @param {import("../api.js").Asset} asset */
  _renderAssetSwitcherRow(asset) {
    const isOn = asset.id === this._assetId;
    return html`
      <button
        type="button" role="option" aria-selected=${isOn ? "true" : "false"}
        class="peart-asset-switcher-row ${isOn ? "peart-asset-switcher-row--selected" : ""}"
        @click=${() => this._pickAsset(asset.id)}
      >
        ${asset.name}
      </button>
    `;
  }

  /** Shared by _renderExtraFieldsToggleButtons and _renderExtraFieldsContent -- computed once so
   * the two, now rendered in different parts of the form (Fase 22's own follow-up: "trazer o botão
   * Criar achado ao lado do botão 'Campos extra'" moved the buttons down into the actions row,
   * while the fields they reveal stay where they were, right after the metadata row, so opening
   * them never pushes the Create finding button itself down the page), can never read a different
   * split than each other. Filled-first (task EDITOR-ADJUST-6, replacing Fase 22's own
   * likeliest-first two-tier split -- see finding-editor.js's own _extraFieldsState for the same
   * reasoning): a field already typed into renders unconditionally; the rest collapse behind one
   * shared toggle. references_note filtered out, mirroring finding-editor.js's own _extraFieldKeys
   * getter: it renders unconditionally in the primary columns already (see _renderFindingForm), so
   * this list must not also offer it a second time. */
  get _extraFieldsState() {
    const order = this._extraFieldsOrder ?? this._computeExtraFieldsOrder();
    return { ...order, showExtra: this._showExtraFields };
  }

  /** The filled/empty split, freshly computed from the current this._content -- what
   * _extraFieldsOrder is a snapshot of. Mirrors finding-editor.js's own method of the same name;
   * see that file's own doc comment on _extraFieldsState for why a snapshot exists at all rather than
   * a live read here. */
  _computeExtraFieldsOrder() {
    const keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT).filter((key) => key !== "references_note");
    return {
      filledKeys: keys.filter((key) => Boolean(this._content[key])),
      emptyKeys: keys.filter((key) => !this._content[key]),
    };
  }

  /** The reorder's own trigger (task EDITOR-ADJUST-7): wired to an extra field's own textarea
   * @blur, never @input -- see finding-editor.js's own method of the same name. */
  _reorderExtraFieldsOnBlur() {
    this._extraFieldsOrder = this._computeExtraFieldsOrder();
  }

  /** Mirrors finding-editor.js's own _renderExtraFieldsToggleButton (task EDITOR-ADJUST-6): absent
   * once nothing is left to reveal, since every remaining field is either already filled (and so
   * already visible) or there simply are none. Rendered inline with Create finding in the actions
   * row; see _renderExtraFieldsContent for the fields it reveals. */
  _renderExtraFieldsToggleButtons() {
    const { emptyKeys, showExtra } = this._extraFieldsState;
    if (emptyKeys.length === 0 && this._originTestCaseId === "") return "";
    return html`
      <button
        type="button"
        class="peart-button peart-button--secondary peart-finding-toggle-extra-fields"
        aria-expanded=${showExtra}
        @click=${this._toggleExtraFields}
      >
        ${this.t("findingEditor.extraFieldsButton")}
      </button>
    `;
  }

  /** The fields _renderExtraFieldsToggleButtons's own button reveals -- see that method's own doc
   * comment for why it can be absent. origin_test_case_id is not one of CONTENT_FIELD_KEYS' own
   * filled/empty split (it is a <select>, not free text), so it follows the same filled-first idea
   * by its own single value instead: already chosen, it renders with the always-visible fields;
   * still unset, it waits with the rest behind the toggle. */
  _renderExtraFieldsContent() {
    const fields = fieldLabels();
    const { filledKeys, emptyKeys, showExtra } = this._extraFieldsState;
    // A key the snapshot still counts as empty (task EDITOR-ADJUST-7: the split only updates on
    // blur) can still have live content -- typed in but not yet blurred. ADJUST-6's own "recém-
    // preenchido sobrevive ao colapso" must hold regardless: this reads this._content directly,
    // live, only to decide whether such a key is VISIBLE with the toggle closed, never to decide its
    // POSITION, which stays exactly where the frozen snapshot put it -- the one thing that must not
    // move while a field is still being typed into.
    const visibleEmptyKeys = emptyKeys.filter((key) => showExtra || Boolean(this._content[key]));
    // .peart-extra-fields is a plain flex column (mirrors finding-editor.js's own, same reasoning:
    // a stable class to scope a test selector to, and the one place gap between each field lives now
    // that there is no grid to space them for it); origin_test_case_id stays outside it, the same
    // way it always rendered apart from CONTENT_FIELD_KEYS' own slice.
    const hasFieldsToShow = filledKeys.length > 0 || visibleEmptyKeys.length > 0;
    if (!hasFieldsToShow && this._originTestCaseId === "") return "";
    const onBlur = () => this._reorderExtraFieldsOnBlur();
    return html`
      ${this._originTestCaseId !== "" ? this._renderOriginTestCaseField() : ""}
      ${hasFieldsToShow
        ? html`
            <div class="peart-extra-fields">
              ${filledKeys.map((key) => this._renderContentTextarea(key, fields[key] ?? key, { onBlur }))}
              ${visibleEmptyKeys.map((key) => this._renderContentTextarea(key, fields[key] ?? key, { onBlur }))}
            </div>
          `
        : ""}
      ${showExtra && this._originTestCaseId === "" ? this._renderOriginTestCaseField() : ""}
    `;
  }

  /**
   * origin_test_case_id, an optional reference to a test case of an adopted framework. It sits with
   * the extra fields since task EDITOR-REDESIGN rather than in the primary block, and it no longer
   * says "methodology step": both changes are the same reported confusion. The word "step" is taken
   * -- an execution step is what a technique link names, and a finding created from a technique is
   * linked to one -- so a field that said "not tied to a methodology step" beside a finding that was
   * tied to one read as a contradiction. It names what it actually is instead, and the technique
   * links have a section of their own above.
   */
  _renderOriginTestCaseField() {
    if (this._testCases.length === 0) return "";
    return html`
      <div class="peart-field peart-field--wide peart-finding-origin-test-case">
        <label for="finding-origin-test-case">${this.t("findingCreate.originTestCaseLabel")}</label>
        <select
          id="finding-origin-test-case" name="origin_test_case_id"
          @change=${(/** @type {Event} */ e) => {
            this._originTestCaseId = /** @type {HTMLSelectElement} */ (e.target).value;
          }}
        >
          <option value="" ?selected=${this._originTestCaseId === ""}>
            ${this.t("findingCreate.noOriginTestCase")}
          </option>
          ${this._testCases.map((c) => this._renderTestCaseOption(c, this._originTestCaseId))}
        </select>
      </div>
    `;
  }

  /** The fields shared by the zero-asset bootstrapping form (_renderAssetForm, its own <form>) and
   * the inline "add another asset" panel (_renderInlineAssetFields, nested inside the finding
   * form's own <form> instead -- HTML forbids a nested <form>, which is why that path never gets
   * one of its own). */
  _renderAssetFormFields() {
    const kinds = assetKindLabels();
    const testTypes = testTypeLabels();
    return html`
      <div class="peart-field">
        <label for="asset-name">${this.t("findingCreate.assetNameLabel")}</label>
        <input
          id="asset-name" name="name" type="text" required
          .value=${this._assetName}
          @input=${(/** @type {InputEvent} */ e) => { this._assetName = /** @type {HTMLInputElement} */ (e.target).value; }}
        >
      </div>
      <div class="peart-field">
        <label for="asset-kind">${this.t("findingCreate.assetKindLabel")}</label>
        <select
          id="asset-kind" name="kind"
          @change=${(/** @type {Event} */ e) => {
            this._assetKind = /** @type {HTMLSelectElement} */ (e.target).value;
          }}
        >
          ${Object.entries(kinds).map(([value, label]) => this._renderEnumOption(value, label, this._assetKind))}
        </select>
      </div>
      ${this._assetKind === "other"
        ? html`
            <div class="peart-field">
              <label for="asset-kind-other">${this.t("findingCreate.assetKindOtherLabel")}</label>
              <input
                id="asset-kind-other" name="kind_other" type="text" required
                .value=${this._assetKindOther}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._assetKindOther = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
          `
        : ""}
      <div class="peart-field">
        <label for="asset-test-type">${this.t("field.testType")}</label>
        <select
          id="asset-test-type" name="test_type"
          @change=${(/** @type {Event} */ e) => {
            this._assetTestType = /** @type {HTMLSelectElement} */ (e.target).value;
          }}
        >
          <option value="" ?selected=${this._assetTestType === ""}>${this.t("common.allMasculine")}</option>
          ${Object.entries(testTypes).map(
            ([value, label]) => this._renderEnumOption(value, label, this._assetTestType),
          )}
        </select>
      </div>
    `;
  }

  /** The rail's "add another asset" card. Its own method since task
   * THE-CONTROL-ASKS-WHAT-THE-ROUTE-REQUIRES (etapa 2), because the whole card is admin-only and
   * not merely its button: the name field is itself the trigger that opens the panel whose submit
   * calls POST /engagements/{id}/assets, which is AdminOnly().
   *
   * Task EDITOR-ADJUST-4 is why only creation lives here: the asset PICKER moved to the drawer's
   * own header (renderAssetHeader, below), chosen once for the whole drawer rather than being a
   * field among the rest of this rail. */
  _renderNewAssetCard() {
    return html`
      <section class="peart-card peart-finding-rail-card">
        <div class="peart-card-head"><h3>${this.t("findingCreate.newAssetButton")}</h3></div>
        <div class="peart-card-body">
          <label class="peart-field peart-new-asset-field" for="finding-new-asset-name">
            <span>${this.t("findingCreate.newAssetButton")}</span>
            <input
              id="finding-new-asset-name" type="text"
              placeholder=${this.t("findingCreate.newAssetNamePlaceholder")}
              .value=${this._assetName}
              ?readonly=${this._showAssetForm}
              @input=${(/** @type {InputEvent} */ e) => { this._assetName = /** @type {HTMLInputElement} */ (e.target).value; }}
              @keydown=${(/** @type {KeyboardEvent} */ e) => {
                if (e.key !== "Enter") return;
                e.preventDefault();
                if (this._assetName.trim()) this._showAssetForm = true;
              }}
              @blur=${() => {
                if (this._assetName.trim()) this._showAssetForm = true;
              }}
            >
          </label>
          ${this._showAssetForm ? this._renderInlineAssetFields() : ""}
        </div>
      </section>
    `;
  }

  /** What a pentester gets in the zero-asset state instead of the bootstrapping form. Without it
   * the screen is empty: the finding form is not drawn (there is no asset to attach to) and the
   * asset form is not theirs to use, so hiding the control alone would leave no message, no error
   * and no next step. The line says who to ask. */
  _renderNoAssetNotice() {
    return html`<p class="peart-finding-no-asset-notice">${this.t("findingCreate.assetsAreAdminOnly")}</p>`;
  }

  /** Zero-asset bootstrapping only (_loadFormData sets _showAssetForm when the engagement has none
   * yet): the finding form has no asset to pick from in that state, so this is the only thing on
   * the page, in its own <form>. Admin only since task
   * THE-CONTROL-ASKS-WHAT-THE-ROUTE-REQUIRES (etapa 2). */
  _renderAssetForm() {
    return html`
      <form class="peart-finding-form" @submit=${this._submitAsset}>
        <h4 class="peart-field--wide">${this.t("findingCreate.newAssetHeading")}</h4>
        ${this._renderAssetFormFields()}
        <div class="peart-field--wide">
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creatingAsset}>
            ${this.t("findingCreate.createAssetButton")}
          </button>
        </div>
      </form>
    `;
  }

  /** Adding a second or later asset: unlike the zero-asset case, the finding form already has
   * somewhere useful to send the pentester, so it stays fully visible and this renders inline,
   * right below the "New asset" name field that triggers it -- never replacing the finding form the
   * way _renderAssetForm's own full-page swap used to. type="button", not type="submit": this lives
   * inside the finding form's own <form>, and HTML has no nested <form>. */
  _renderInlineAssetFields() {
    return html`
      <div class="peart-finding-inline-asset">
        ${this._renderAssetFormFields()}
        <div>
          <button
            class="peart-button peart-button--primary" type="button"
            ?disabled=${this._creatingAsset}
            @click=${() => this._submitAsset()}
          >
            ${this.t("findingCreate.createAssetButton")}
          </button>
          <button
            class="peart-button peart-button--secondary" type="button"
            @click=${() => { this._showAssetForm = false; }}
          >
            ${this.t("common.dismiss")}
          </button>
        </div>
      </div>
    `;
  }

  _renderFindingForm() {
    const severities = severityLabels();
    const classes = classLabels();
    const fields = fieldLabels();
    return html`
      <form
        id="finding-create-form" class="peart-finding-form peart-finding-grid"
        @submit=${this._submitFinding} @keydown=${this._onCreateKeydown}
      >
        <div class="peart-finding-main peart-primary-fields-flex">
          <!-- Techniques, then the title on its own full-width line below it (task EDITOR-ADJUST-6,
               same stacked order finding-editor.js's own _renderEditor now uses): what this finding
               will cover is part of writing it, not something that appears only after it exists, and
               is read before the finding is named. Before the draft exists it shows the technique the
               creation was seeded from; the picker follows the id. -->
          <div class="peart-finding-top">
            <peart-finding-techniques
              finding-id=${this._draftFindingId} engagement-id=${this.engagementId}
              seed-technique-id=${this.techniqueId} seed-step-id=${this.methodologyStepId}
              .ensureFinding=${this._ensureFindingForLink}
            ></peart-finding-techniques>
            <div class="peart-finding-field peart-field peart-finding-field-title">
              <div class="peart-finding-field-head">
                <h4><label for="finding-title">${fields.title}</label></h4>
                <span class="peart-finding-req">${this.t("findingEditor.requiredToPublish")}</span>
              </div>
              <input
                id="finding-title" name="title" type="text" required
                .value=${this._title}
                @input=${(/** @type {InputEvent} */ e) => this._setTitle(/** @type {HTMLInputElement} */ (e.target).value)}
                @blur=${this._onTitleBlur}
              >
            </div>
          </div>
          ${this._renderContentTextarea("technical_description", fields.technical_description)}
          ${this._renderContentTextarea("executive_summary", fields.executive_summary)}
          ${this._renderContentTextarea("risk", fields.risk)}
          ${this._renderContentTextarea("recommendation", fields.recommendation)}
          ${this._renderContentTextarea("references_note", fields.references_note)}
          ${this._renderExtraFieldsContent()}
          <!-- Extra-fields toggle stays in the body, the mockup's own spot for it (right after the
               last field), not the footer: task EDITOR-ADJUST-4's own footer is Discard/Create only,
               the same two the editor's own footer carries. -->
          <div class="peart-field--wide peart-finding-create-extra-toggle-row">
            ${this.formError(this._deleteError)}
            ${this._renderExtraFieldsToggleButtons()}
          </div>
        </div>
        ${this._renderCreateRail(fields)}
        ${this._renderEvidenceAnnotator()}
      </form>
    `;
  }

  /**
   * The footer actions, for peart-finding-drawer's own real .peart-drawer-foot (task
   * EDITOR-ADJUST-4): Discard draft, then Create finding, the same shape and the same footer class
   * the editor's own renderFooterActions returns for. type="submit" still submits
   * #finding-create-form even from outside it, through the form= attribute -- the button moved, the
   * submit handler and its own native required-field validation did not.
   *
   * Discard's own handler is an arrow function, not a bare method reference: see
   * finding-editor.js's own renderFooterActions for why a bare one would silently run with `this`
   * bound to the drawer instead of this element once embedded there.
   */
  renderFooterActions() {
    return html`
      <span class="peart-finding-actions-status"></span>
      ${this._draftFindingId
        ? html`
            <button
              class="peart-button peart-button--secondary peart-finding-cancel-draft" type="button"
              ?disabled=${this._deletingDraft}
              @click=${() => this._cancelAndDeleteDraft()}
            >
              ${this._deletingDraft ? this.t("common.saving") : this.t("findingCreate.cancelButton")}
            </button>
          `
        : ""}
      <button
        class="peart-button peart-button--primary" type="submit" form="finding-create-form" title="Ctrl+Enter"
        ?disabled=${this._creating}
      >
        ${this.t("findingCreate.createButton")}
      </button>
    `;
  }

  /** Mounted full width, directly below the action row that carries the compact paste zone
   * (the rail's evidence card) -- reported directly as broken when this instead lived inside
   * the narrow left-hand primary column, right below Recommendation: peart-evidence-annotator's own
   * picker-plus-canvas split is wide, built for a full-width spot, and squeezed that column's own
   * two-column layout. That earlier fix moved it out of the nested column but, .peart-finding-form
   * itself being a CSS grid (auto-fit, minmax(14rem, 1fr)), left it as a bare, unclassed grid item --
   * auto-placed into a single ~14rem track regardless, the same cramped toolbar reported again on
   * this screen specifically, finding.html's own copy fine because that page mounts the element
   * outside any grid entirely. class="peart-field--wide" (grid-column: 1 / -1, the same span every
   * other full-width row in this form already uses) is what actually finishes the fix. Nothing
   * renders here at all before a draft finding exists, since peart-evidence-annotator has nothing yet
   * to load or show; the toggle and paste zone in the action row work with or without a draft
   * already, this does not. It mounts closed; whether it is open is that element's own from then on
   * (see its class doc comment). */
  _renderEvidenceAnnotator() {
    if (!this._draftFindingId) return "";
    return html`<peart-evidence-annotator
      class="peart-field--wide" finding-id=${this._draftFindingId} collapsed
    ></peart-evidence-annotator>`;
  }

  /** The rail card's shortcut. With a draft there is an evidence section to go to, and the annotator
   * takes the pentester there. Before the first write there is no section at all, and what exists is
   * the card's own paste zone, so focus lands there, ready for the paste that creates the draft. */
  _goToEvidence() {
    /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
    const annotator = this.querySelector("peart-evidence-annotator");
    if (annotator) {
      annotator.reveal();
      return;
    }
    /** @type {HTMLElement | null} */
    const pasteZone = this.querySelector(".peart-finding-evidence-card .peart-evidence-paste-zone");
    pasteZone?.scrollIntoView({ block: "center" });
    pasteZone?.focus();
  }

}
customElements.define("peart-finding-create", PeartFindingCreate);
