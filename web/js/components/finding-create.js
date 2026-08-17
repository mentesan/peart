// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { assetKindLabels, classLabels, fieldLabels, severityLabels, testTypeLabels } from "../labels.js";
import {
  ALWAYS_VISIBLE_CONTENT_FIELD_COUNT,
  CONTENT_FIELD_KEYS,
  DEFAULT_REMEDIATION_DUE_DAYS,
  EXTRA_FIELD_TIER1_COUNT,
} from "./finding-fields.js";
import { rememberedTextareaSizeClass, rememberTextareaSizeOnResize } from "./finding-editor.js";
import {
  CVSS_V31_METRICS,
  buildCvssV31Vector,
  calculateCvssV31Score,
  cvssOptionDescription,
  parseCvssV31Vector,
} from "../cvss.js";
import "./evidence-annotator.js";
import "./finding-editor.js";
import "./finding-publish.js";
import "./library-item-dialog.js";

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
 * single "Campos extra" toggle finding-editor.js's own _renderExtraFieldsToggle uses. This element
 * keeps its own separate `_content` object rather than sharing finding-editor.js's `_form`: the two
 * components' state shapes differ enough (this one also carries asset_id, library_item_id and the
 * new-asset sub-form; finding-editor.js carries none of those) that merging them would cost more
 * than the render code the two now duplicate. CreateFinding and UpdateFinding both already accept
 * every one of these fields (store.FindingInput, api/openapi.yaml) -- _submitFinding already sends
 * everything typed here in one call, content included, so nothing about the API layer needed to
 * change for this.
 *
 * On success this used to redirect straight to finding.html?id=<new id> for that content-filling
 * step; a later fix (task 15.6) embeds <peart-finding-editor auto-edit> right here instead, in place
 * of the create form, the same component finding.html mounts standalone and findings-list.js already
 * embeds inline for editing an existing finding -- creating a finding was the one path left that
 * still navigated away, an inconsistency reported once inline editing existed to compare it against.
 * Fase 21 also means that transition now rarely shows anything new: the fields were already on
 * screen, filled in, before the finding even existed server side. "Done" (`_finishCreatedFinding`)
 * dispatches `peart-finding-created` (bubbles, composed) so findings-list.js can reload its own
 * table, then brings the create form back, reset, for the next finding.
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
 * mirrors evidence-annotator.js's own markup and paste handling verbatim (the same CSS class,
 * `tabindex="0"`, `@paste`), just without a finding-id to upload against yet; once
 * `_ensureDraftFinding` resolves, this element renders the real `<peart-evidence-annotator>` in its
 * place, which takes over every later paste, its own undo stack (task 13.1) included. The library
 * item picker only applies at creation time (createFinding's own library_item_id parameter copies
 * its content in as a starting point) and this codebase has no route to apply one to a finding that
 * already exists, so it is disabled, not hidden, once a draft exists -- a control that would
 * silently do nothing is worse than one visibly turned off.
 *
 * "Cancel and delete everything" (`_cancelAndDeleteDraft`) only appears once a draft exists, and
 * only deletes for real: DELETE /findings/{id} (also task 14.9) refuses outright once a finding is
 * published, but a fresh draft never is, so the refusal never actually applies here -- the check
 * exists in the store layer, not duplicated in this element. A draft still showing its own
 * auto-generated placeholder title, with no evidence attached, is deleted on one click; anything
 * more substantive asks for confirmation first, docs/prompts.md's own distinction for this task.
 */
export class PeartFindingCreate extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    _assets: { state: true },
    _libraryItems: { state: true },
    _showAssetForm: { state: true },
    _assetId: { state: true },
    _title: { state: true },
    _severity: { state: true },
    _findingClass: { state: true },
    _cvssVector: { state: true },
    _cvssScore: { state: true },
    _cvssFreeText: { state: true },
    _cvssDraft: { state: true },
    _remediationDueDays: { state: true },
    _content: { state: true },
    _showExtraFields: { state: true },
    _showExtraFieldsTier2: { state: true },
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
    _pasteUploading: { state: true },
    _pasteError: { state: true },
    _deletingDraft: { state: true },
    _deleteError: { state: true },
    _createdFinding: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    /** @type {import("../api.js").Asset[]} */
    this._assets = [];
    /** @type {import("../api.js").LibraryItem[]} */
    this._libraryItems = [];
    this._showAssetForm = false;
    this._assetId = "";
    this._title = "";
    /** @type {import("../api.js").Severity} */
    this._severity = "medium";
    /** @type {import("../api.js").FindingClass} */
    this._findingClass = "vulnerability";
    this._cvssVector = "";
    this._cvssScore = "";
    // Mirrors finding-editor.js's own _cvssFreeText/_cvssDraft -- see that file's own doc comment.
    this._cvssFreeText = null;
    /** @type {Partial<import("../cvss.js").CvssMetrics>} */
    this._cvssDraft = {};
    /** @type {number|string} */
    this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[this._severity];
    /** @type {Record<string, string>} keyed by CONTENT_FIELD_KEYS; every key always present so a
     * field never being visible yet (behind "Campos extra") never loses what was typed into it
     * before it was hidden -- the same guarantee finding-editor.js's own _form gives its content
     * fields. */
    this._content = Object.fromEntries(CONTENT_FIELD_KEYS.map((key) => [key, ""]));
    // null, not false: mirrors finding-editor.js's own _showExtraFields doc comment -- "se tiver
    // dado em algum, só expande o conjunto que tiver dados" needs a tier with content to open with
    // no click, but a later click still has to be able to close it, which false would make a no-op.
    this._showExtraFields = null;
    this._showExtraFieldsTier2 = null;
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
    this._draftCreating = false;
    /** @type {Promise<string> | null} not a reactive property: this is bookkeeping for
     * _ensureDraftFinding's own de-duplication, never read by render(). */
    this._draftCreatingPromise = null;
    this._pasteUploading = false;
    this._pasteError = "";
    this._deletingDraft = false;
    this._deleteError = "";
    /** @type {import("../api.js").Finding | null} */
    this._createdFinding = null;
  }

  async connectedCallback() {
    await super.connectedCallback();
    const params = new URLSearchParams(location.search);
    if (!this.engagementId) {
      this.engagementId = params.get("engagement") || "";
    }
    await this._loadFormData(params.get("asset") || "", params.get("test_case") || "");
  }

  /** @param {string} preselectAssetId @param {string} preselectTestCaseId */
  async _loadFormData(preselectAssetId, preselectTestCaseId) {
    if (!this.engagementId) return;
    try {
      this._assets = await api.listAssets(this.engagementId);
      this._assetId = (preselectAssetId && this._assets.some((a) => a.id === preselectAssetId))
        ? preselectAssetId
        : (this._assets[0]?.id ?? "");
      this._showAssetForm = this._assets.length === 0;
    } catch {
      this._assets = [];
    }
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

  /** @param {SubmitEvent} event */
  async _submitFinding(event) {
    event.preventDefault();
    this._error = "";
    this._creating = true;
    try {
      const input = this._buildInput();
      // Finalizes a draft already created by an earlier paste or title blur (_ensureDraftFinding)
      // instead of creating a second finding: whichever field values the pentester landed on here
      // are the ones that count, draft or not.
      const finding = this._draftFindingId
        ? await api.updateFinding(this._draftFindingId, input)
        : await api.createFinding(this.engagementId, input, this._libraryItemId || undefined);
      this._createdFinding = finding;
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creating = false;
    }
  }

  /** Leaves the embedded editor for the finding _submitFinding just created, tells
   * findings-list.js to reload its own table (peart-finding-created, the same document-level
   * custom-event-bus pattern finding-publish.js's own peart-published already uses), and resets
   * this element back to a fresh create form for the next one. */
  _finishCreatedFinding() {
    document.dispatchEvent(new CustomEvent("peart-finding-created", { bubbles: true, composed: true }));
    this._createdFinding = null;
    this._resetForm();
  }

  _resetForm() {
    this._title = "";
    this._severity = "medium";
    this._findingClass = "vulnerability";
    this._cvssVector = "";
    this._cvssScore = "";
    this._cvssFreeText = null;
    this._cvssDraft = {};
    this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[this._severity];
    this._content = Object.fromEntries(CONTENT_FIELD_KEYS.map((key) => [key, ""]));
    this._showExtraFields = null;
    this._showExtraFieldsTier2 = null;
    this._libraryItemId = "";
    this._originTestCaseId = "";
    this._draftFindingId = "";
    this._error = "";
  }

  /** Creates the underlying finding on first real input (a pasted screenshot or a typed title,
   * whichever comes first), idempotently: a second caller while one is already in flight -- title
   * blur and an immediate paste can land close enough together to overlap, since blur fires this
   * without awaiting it -- shares the same in-flight promise instead of racing a second POST, and a
   * caller after one already succeeded just gets the same id back.
   * @returns {Promise<string>} the draft finding's own id, or "" if creation failed */
  _ensureDraftFinding() {
    if (this._draftFindingId) return Promise.resolve(this._draftFindingId);
    if (this._draftCreatingPromise) return this._draftCreatingPromise;

    this._draftCreatingPromise = (async () => {
      this._draftCreating = true;
      try {
        const input = { ...this._buildInput(), title: this._title.trim() || this.t("findingCreate.untitledPlaceholder") };
        const finding = await api.createFinding(this.engagementId, input, this._libraryItemId || undefined);
        this._draftFindingId = finding.id;
        if (!this._title.trim()) this._title = finding.title;
      } catch (err) {
        this._pasteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      } finally {
        this._draftCreating = false;
        this._draftCreatingPromise = null;
      }
      return this._draftFindingId;
    })();
    return this._draftCreatingPromise;
  }

  _onTitleBlur() {
    if (this._title.trim() && !this._draftFindingId) {
      this._ensureDraftFinding();
    }
  }

  /** @param {string} key @param {string} value */
  _setContentField(key, value) {
    this._content = { ...this._content, [key]: value };
  }

  /** Mirrors finding-editor.js's own _setField: changing severity overwrites remediation_due_days
   * with the new severity's own default, even over a value already typed -- see
   * DEFAULT_REMEDIATION_DUE_DAYS's own doc comment for why.
   * @param {import("../api.js").Severity} value */
  _setSeverity(value) {
    this._severity = value;
    this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[value];
  }

  /** Mirrors finding-editor.js's own _toggleExtraFields: flips off whichever is currently shown
   * (the explicit choice when set, otherwise the content-based default), never a blind negation of
   * _showExtraFields itself -- see that method's own doc comment for why a tier open only because
   * it has content would otherwise never actually close on a click. */
  _toggleExtraFields() {
    const tier1Keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT, ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT);
    const tier1HasContent = tier1Keys.some((key) => Boolean(this._content[key]));
    this._showExtraFields = !(this._showExtraFields ?? tier1HasContent);
  }

  _toggleExtraFieldsTier2() {
    const tier2Keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT);
    const tier2HasContent = tier2Keys.some((key) => Boolean(this._content[key]));
    this._showExtraFieldsTier2 = !(this._showExtraFieldsTier2 ?? tier2HasContent);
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

  /** Mirrors finding-editor.js's own _setCvssMetric.
   * @param {import("../cvss.js").CvssMetricKey} key @param {string} value */
  _setCvssMetric(key, value) {
    this._cvssDraft = { ...this._cvssDraft, [key]: value };
    this._cvssVector = buildCvssV31Vector(this._cvssDraft) ?? "";
    this._cvssScore = calculateCvssV31Score(this._cvssDraft) ?? "";
  }

  /** Mirrors evidence-annotator.js's own _handlePaste, with one difference: this runs before any
   * finding-id exists, so the first image ever pasted here also has to create the finding it will
   * attach to. Once _ensureDraftFinding resolves, render() switches to the real
   * <peart-evidence-annotator>, which lists this same upload back (GET /findings/{id}/evidence) the
   * moment it mounts -- nothing here duplicates that list itself.
   * @param {ClipboardEvent} event */
  async _handlePrePaste(event) {
    const items = event.clipboardData ? Array.from(event.clipboardData.items) : [];
    const imageItem = items.find((item) => item.type.startsWith("image/"));
    if (!imageItem) return;
    event.preventDefault();
    const file = imageItem.getAsFile();
    if (!file) return;

    this._pasteUploading = true;
    this._pasteError = "";
    try {
      const findingId = await this._ensureDraftFinding();
      if (!findingId) return;
      await api.uploadEvidence(findingId, file);
    } catch (err) {
      this._pasteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._pasteUploading = false;
    }
  }

  /** "Cancelar e apagar tudo" (docs/prompts.md task 14.9): a draft still at its own untouched
   * placeholder title, with no evidence attached, is deleted on one click; anything more real asks
   * for confirmation first, the same window.confirm() gate engagement-detail.js's own _deleteAsset
   * already uses for a destructive action with no undo. */
  async _cancelAndDeleteDraft() {
    if (!this._draftFindingId) return;

    const untouchedTitle = !this._title.trim() || this._title === this.t("findingCreate.untitledPlaceholder");
    // Fase 21's own content fields are reachable before the finding is even submitted now, so an
    // untouched title alone no longer proves there is nothing real to lose -- the pentester may
    // have started with Executive summary instead.
    const untouchedContent = CONTENT_FIELD_KEYS.every((key) => !this._content[key].trim());
    let hasContent = !untouchedTitle || !untouchedContent;
    if (!hasContent) {
      try {
        hasContent = (await api.listEvidence(this._draftFindingId)).length > 0;
      } catch {
        hasContent = true; // Unknown state: err on the side of asking before destroying anything.
      }
    }
    if (hasContent && !window.confirm(this.t("findingCreate.cancelConfirm"))) return;

    this._deletingDraft = true;
    this._deleteError = "";
    try {
      await api.deleteFinding(this._draftFindingId);
      this._draftFindingId = "";
      this._title = "";
      this._severity = "medium";
      this._findingClass = "vulnerability";
      this._cvssVector = "";
      this._cvssScore = "";
      this._cvssFreeText = null;
      this._cvssDraft = {};
      this._remediationDueDays = DEFAULT_REMEDIATION_DUE_DAYS[this._severity];
      this._content = Object.fromEntries(CONTENT_FIELD_KEYS.map((key) => [key, ""]));
      this._showExtraFields = null;
      this._showExtraFieldsTier2 = null;
      this._libraryItemId = "";
      this._originTestCaseId = "";
    } catch (err) {
      this._deleteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._deletingDraft = false;
    }
  }

  render() {
    if (!this.engagementId) return "";
    if (this._createdFinding) {
      return html`
        <div>
          <peart-finding-editor finding-id=${this._createdFinding.id} auto-edit></peart-finding-editor>
          <peart-finding-publish finding-id=${this._createdFinding.id}></peart-finding-publish>
          <h4>${this.t("common.evidence")}</h4>
          <peart-evidence-annotator finding-id=${this._createdFinding.id}></peart-evidence-annotator>
          <button
            class="peart-button peart-button--primary peart-finding-create-done" type="button"
            @click=${this._finishCreatedFinding}
          >
            ${this.t("findingCreate.doneButton")}
          </button>
        </div>
      `;
    }
    return html`
      <div>
        <h3>${this.t("findingCreate.heading")}</h3>
        ${this._error ? html`<p class="peart-setup-error">${this._error}</p>` : ""}
        ${this._showAssetForm && this._assets.length === 0 ? this._renderAssetForm() : this._renderFindingForm()}
        <!-- Not nested inside _renderFindingForm's own <form>: peart-library-item-dialog.js carries
             its own <form>, and HTML forbids a <form> descendant of another <form> -- the browser's
             own parser silently breaks whichever one loses, which is exactly what made
             ".peart-finding-create form button[type='submit']" (finding_create_test.go's own
             selector, matching the FIRST submit button in document order) click this dialog's own
             "Create item" button instead of the real asset/finding form submit further down. -->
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

  /** Mirrors finding-editor.js's own _renderCvssField -- see that method's own doc comment for why
   * the row shows only the score, a native <dialog> carrying the picker (or the free-text
   * override) and each metric's own full name and chosen description.
   * @param {Record<string, string>} fields */
  _renderCvssField(fields) {
    const freeText = this._cvssIsFreeText;
    const scoreDisplay = this._cvssScore !== "" && this._cvssScore != null ? String(this._cvssScore) : "—";
    return html`
      <div class="peart-field peart-cvss-field">
        <span>${this.t("field.cvssShort")}</span>
        <button type="button" class="peart-cvss-summary" @click=${this._openCvssDialog}>${scoreDisplay}</button>
      </div>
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
                        @change=${(/** @type {Event} */ e) =>
                          this._setCvssMetric(metric.key, /** @type {HTMLSelectElement} */ (e.target).value)}
                      >
                        <option value="" ?selected=${!this._cvssDraft[metric.key]}>—</option>
                        ${metric.values.map(
                          (v) => html`<option value=${v.value} ?selected=${this._cvssDraft[metric.key] === v.value}>${this.t(v.labelKey)}</option>`,
                        )}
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

  /** @param {string} key @param {string} label */
  _renderContentTextarea(key, label) {
    return html`
      <label class="peart-field">
        <span>${label}</span>
        <textarea
          class=${rememberedTextareaSizeClass(key)}
          name=${key}
          .value=${this._content[key]}
          @input=${(/** @type {Event} */ e) => this._setContentField(key, /** @type {HTMLTextAreaElement} */ (e.target).value)}
          @mouseup=${(/** @type {MouseEvent} */ e) => rememberTextareaSizeOnResize(e, key)}
        ></textarea>
      </label>
    `;
  }

  /** Shared by _renderExtraFieldsToggleButtons and _renderExtraFieldsContent -- computed once so
   * the two, now rendered in different parts of the form (Fase 22's own follow-up: "trazer o botão
   * Criar achado ao lado do botão 'Campos extra'" moved the buttons down into the actions row,
   * while the fields they reveal stay where they were, right after the metadata row, so opening
   * them never pushes the Create finding button itself down the page), can never read a different
   * showTier1/showTier2 than each other. */
  get _extraFieldsState() {
    const tier1Keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT, ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT);
    const tier2Keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT);
    const tier1HasContent = tier1Keys.some((key) => Boolean(this._content[key]));
    const tier2HasContent = tier2Keys.some((key) => Boolean(this._content[key]));
    return {
      tier1Keys, tier2Keys, tier1HasContent, tier2HasContent,
      showTier1: this._showExtraFields ?? tier1HasContent,
      showTier2: this._showExtraFieldsTier2 ?? tier2HasContent,
    };
  }

  /** Mirrors finding-editor.js's own _renderExtraFieldsToggle (see that method's doc comment for
   * why the two are not one shared implementation, and EXTRA_FIELD_TIER1_COUNT's own doc comment
   * for the tier split): tier 1 (three likeliest fields) opens first; tier 2 (four least likely)
   * needs a second click, and either tier auto-opens on its own the moment it already has content.
   * Just the buttons -- rendered inline with Create finding in the actions row; see
   * _renderExtraFieldsContent for the fields they reveal. */
  _renderExtraFieldsToggleButtons() {
    const { tier1HasContent, tier2HasContent, showTier1, showTier2 } = this._extraFieldsState;
    return html`
      <button
        type="button"
        class="peart-button peart-button--secondary peart-finding-toggle-extra-fields"
        aria-expanded=${showTier1}
        @click=${this._toggleExtraFields}
      >
        ${this.t("findingEditor.extraFieldsButton")}
        ${tier1HasContent ? html`<span class="peart-finding-collapsible-field-indicator">${this.t("findingEditor.hasContentIndicator")}</span>` : ""}
      </button>
      ${showTier1
        ? html`
            <button
              type="button"
              class="peart-button peart-button--secondary peart-finding-toggle-extra-fields-tier2"
              aria-expanded=${showTier2}
              @click=${this._toggleExtraFieldsTier2}
            >
              ${this.t("findingEditor.extraFieldsTier2Button")}
              ${tier2HasContent ? html`<span class="peart-finding-collapsible-field-indicator">${this.t("findingEditor.hasContentIndicator")}</span>` : ""}
            </button>
          `
        : ""}
    `;
  }

  /** The fields _renderExtraFieldsToggleButtons's own buttons reveal -- see that method's own doc
   * comment for why the two are separate now. */
  _renderExtraFieldsContent() {
    const fields = fieldLabels();
    const { tier1Keys, tier2Keys, showTier1, showTier2 } = this._extraFieldsState;
    if (!showTier1) return "";
    return html`
      <div class="peart-field--wide peart-extra-fields-tier1">
        ${tier1Keys.map((key) => this._renderContentTextarea(key, fields[key] ?? key))}
      </div>
      ${showTier2
        ? html`
            <div class="peart-field--wide peart-extra-fields-tier2">
              ${tier2Keys.map((key) => this._renderContentTextarea(key, fields[key] ?? key))}
            </div>
          `
        : ""}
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

  /** Zero-asset bootstrapping only (_loadFormData sets _showAssetForm when the engagement has none
   * yet): the finding form has no asset to pick from in that state, so this is the only thing on
   * the page, in its own <form>. */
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
      <form class="peart-finding-form" @submit=${this._submitFinding}>
        <div class="peart-field--wide peart-primary-fields-flex">
          <div class="peart-primary-col">
            <div class="peart-field">
              <label for="finding-title">${fields.title} *</label>
              <input
                id="finding-title" name="title" type="text" required
                .value=${this._title}
                @input=${(/** @type {InputEvent} */ e) => { this._title = /** @type {HTMLInputElement} */ (e.target).value; }}
                @blur=${this._onTitleBlur}
              >
            </div>
            <label class="peart-field">
              <span>${fields.executive_summary}</span>
              <textarea
                class=${rememberedTextareaSizeClass("executive_summary")}
                name="executive_summary"
                .value=${this._content.executive_summary}
                @input=${(/** @type {Event} */ e) => this._setContentField("executive_summary", /** @type {HTMLTextAreaElement} */ (e.target).value)}
                @mouseup=${(/** @type {MouseEvent} */ e) => rememberTextareaSizeOnResize(e, "executive_summary")}
              ></textarea>
            </label>
            <label class="peart-field">
              <span>${fields.recommendation}</span>
              <textarea
                class=${rememberedTextareaSizeClass("recommendation")}
                name="recommendation"
                .value=${this._content.recommendation}
                @input=${(/** @type {Event} */ e) => this._setContentField("recommendation", /** @type {HTMLTextAreaElement} */ (e.target).value)}
                @mouseup=${(/** @type {MouseEvent} */ e) => rememberTextareaSizeOnResize(e, "recommendation")}
              ></textarea>
            </label>
          </div>
          <div class="peart-primary-col">
            <label class="peart-field peart-primary-techdesc">
              <span>${fields.technical_description}</span>
              <textarea
                name="technical_description"
                .value=${this._content.technical_description}
                @input=${(/** @type {Event} */ e) =>
                  this._setContentField("technical_description", /** @type {HTMLTextAreaElement} */ (e.target).value)}
              ></textarea>
            </label>
            <div class="peart-finding-meta-row peart-primary-meta1">
              <div class="peart-field">
                <label for="finding-asset">${this.t("field.assetId")}</label>
                <select
                  id="finding-asset" name="asset_id" required
                  @change=${(/** @type {Event} */ e) => { this._assetId = /** @type {HTMLSelectElement} */ (e.target).value; }}
                >
                  ${this._assets.map(
                    (a) => html`<option value=${a.id} ?selected=${a.id === this._assetId}>${a.name}</option>`,
                  )}
                </select>
              </div>
              <div class="peart-field">
                <label for="finding-severity">${this.t("field.severity")}</label>
                <select
                  id="finding-severity" name="severity"
                  @change=${(/** @type {Event} */ e) => this._setSeverity(/** @type {HTMLSelectElement} */ (e.target).value)}
                >
                  ${Object.entries(severities).map(([value, label]) => this._renderEnumOption(value, label, this._severity))}
                </select>
              </div>
              <div class="peart-field">
                <label for="finding-class">${this.t("field.class")}</label>
                <select
                  id="finding-class" name="class"
                  @change=${(/** @type {Event} */ e) => {
                    this._findingClass = /** @type {HTMLSelectElement} */ (e.target).value;
                  }}
                >
                  ${Object.entries(classes).map(
                    ([value, label]) => this._renderEnumOption(value, label, this._findingClass),
                  )}
                </select>
              </div>
              ${this._findingClass === "vulnerability" ? this._renderCvssField(fields) : ""}
              <div class="peart-field">
                <label for="finding-remediation-due-days">
                  ${this.t("field.remediationDueDaysShort")}
                  <span class="peart-field-hint-icon" title=${this.t("field.remediationDueDaysHint")}>?</span>
                </label>
                <input
                  id="finding-remediation-due-days" name="remediation_due_days" type="number"
                  .value=${this._remediationDueDays}
                  @input=${(/** @type {InputEvent} */ e) => { this._remediationDueDays = /** @type {HTMLInputElement} */ (e.target).value; }}
                >
              </div>
            </div>
            <div class="peart-finding-meta-row peart-primary-meta2">
              <div class="peart-field">
                <label for="finding-library-item">${this.t("findingCreate.libraryItemLabel")}</label>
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
                ${this._draftFindingId ? html`<p class="peart-field-hint">${this.t("findingCreate.libraryItemLockedHint")}</p>` : ""}
              </div>
              <button
                type="button" class="peart-button peart-button--secondary peart-library-item-add-button"
                @click=${this._openLibraryItemDialog}
              >
                ${this.t("library.addFromFindingButton")}
              </button>
              ${this._testCases.length > 0
                ? html`
                    <div class="peart-field">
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
                  `
                : ""}
            </div>
          </div>
        </div>
        <div class="peart-field--wide">${this._renderEvidenceArea()}</div>
        ${this._renderExtraFieldsContent()}
        <div class="peart-field--wide peart-finding-create-actions">
          <div class="peart-finding-create-actions-left">
            ${this._deleteError ? html`<p class="peart-setup-error">${this._deleteError}</p>` : ""}
            <div class="peart-finding-create-actions-buttons">
              ${this._renderExtraFieldsToggleButtons()}
              <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
                ${this.t("findingCreate.createButton")}
              </button>
              ${this._draftFindingId
                ? html`
                    <button
                      class="peart-button peart-button--secondary peart-finding-cancel-draft" type="button"
                      ?disabled=${this._deletingDraft}
                      @click=${this._cancelAndDeleteDraft}
                    >
                      ${this._deletingDraft ? this.t("common.saving") : this.t("findingCreate.cancelButton")}
                    </button>
                  `
                : ""}
            </div>
          </div>
          <div class="peart-field peart-new-asset-field">
            <label for="finding-new-asset-name">${this.t("findingCreate.newAssetButton")}</label>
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
            ${this._showAssetForm ? this._renderInlineAssetFields() : ""}
          </div>
        </div>
      </form>
    `;
  }

  /** Before a draft finding exists, a paste zone identical in shape to evidence-annotator.js's own
   * (same class, tabindex, @paste) but with nowhere yet to upload to except through
   * _ensureDraftFinding; once one exists, the real component takes over, undo stack and all. */
  _renderEvidenceArea() {
    if (this._draftFindingId) {
      return html`<peart-evidence-annotator finding-id=${this._draftFindingId}></peart-evidence-annotator>`;
    }
    return html`
      <div
        class="peart-evidence-paste-zone"
        tabindex="0"
        @paste=${this._handlePrePaste}
      >
        ${this._pasteUploading ? this.t("evidenceAnnotator.uploading") : this.t("evidenceAnnotator.pasteHint")}
      </div>
      ${this._pasteError ? html`<p class="peart-field-error">${this._pasteError}</p>` : ""}
    `;
  }
}
customElements.define("peart-finding-create", PeartFindingCreate);
