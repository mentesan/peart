// @ts-check
import { html, nothing } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { classLabels, severityLabels, publicationLabels, verificationLabels, fieldLabels } from "../labels.js";
import {
  CVSS_V31_METRICS,
  buildCvssV31Vector,
  calculateCvssV31Score,
  cvssOptionDescription,
  parseCvssV31Vector,
} from "../cvss.js";
import {
  ALWAYS_VISIBLE_CONTENT_FIELD_COUNT,
  CONTENT_FIELD_KEYS,
  DEFAULT_REMEDIATION_DUE_DAYS,
  EXTRA_FIELD_TIER1_COUNT,
} from "./finding-fields.js";
import { renderFindingContentSections, renderFindingPentesterOnlySection } from "./finding-content-preview.js";
import { extractPastedImageFile } from "../evidence-paste.js";
import { DEFAULT_TEXTAREA_SIZE_CLASS, applyRememberedHeights, rememberHeightOnResize } from "../textarea-size.js";
import "./severity-badge.js";
import "./list-state.js";
import "./library-item-dialog.js";

// LOCK_RENEWAL_INTERVAL_MS must stay comfortably under internal/httpapi/lock.go's findingLockTTL
// (15 minutes): a third of it gives two missed renewals of margin before the server would ever
// treat the lock as abandoned.
const LOCK_RENEWAL_INTERVAL_MS = 5 * 60 * 1000;

// HIGHLIGHT_DURATION_MS bounds how long a field stays highlighted after a failed publish names it
// missing (see _onPublishIncomplete below) if the pentester never touches it -- _setField itself
// clears a field's own highlight the moment they start fixing it, this is only the fallback for
// "read it, then went to make coffee."
const HIGHLIGHT_DURATION_MS = 6000;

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
 * @attr {string} highlight-fields Comma-separated field keys to highlight the instant edit mode
 *   starts, read once in _startEditing -- findings-list.js's own reaction to a failed publish
 *   (peart-publish-incomplete) sets this on the fresh element it mounts, since that element does
 *   not exist yet when the event fires and so cannot have heard it directly. A standalone mount
 *   (finding.html) that is already on the page when the event fires instead reaches
 *   _onPublishIncomplete's own document-level listener below.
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
/**
 * COMPOSABLE_FIELDS are the four content fields a technique has an opinion about -- exactly what
 * GET .../findings/from-technique/defaults returns for one, resolved in the engagement's own report
 * locale. They are the fields that get composition tabs when a finding satisfies more than one
 * technique; everything else on a finding (severity, CVSS, evidence, the internal-only fields) is
 * the pentester's alone and has no per-technique reference to offer.
 */
const COMPOSABLE_FIELDS = new Set(["title", "technical_description", "recommendation", "references_note"]);

export class PeartFindingEditor extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    autoEdit: { type: Boolean, attribute: "auto-edit" },
    highlightFields: { type: String, attribute: "highlight-fields" },
    _status: { state: true },
    _finding: { state: true },
    _errorMessage: { state: true },
    _editing: { state: true },
    _showExtraFields: { state: true },
    _showExtraFieldsTier2: { state: true },
    _cvssFreeText: { state: true },
    _cvssDraft: { state: true },
    _form: { state: true },
    _savedForm: { state: true },
    _saving: { state: true },
    _saveError: { state: true },
    _saveFieldErrors: { state: true },
    _lockConflict: { state: true },
    _originTestCase: { state: true },
    _deleting: { state: true },
    _deleteError: { state: true },
    _evidenceCollapsed: { state: true },
    _evidencePasteUploading: { state: true },
    _evidencePasteError: { state: true },
    _currentUserId: { state: true },
    _highlightFields: { state: true },
    _links: { state: true },
    _references: { state: true },
    _activeTabs: { state: true },
    _linkError: { state: true },
    _linkBusy: { state: true },
    _linkPairs: { state: true },
    _selectedPair: { state: true },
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
    this.highlightFields = "";
    /**
     * The techniques this finding satisfies, in the finding's own order: _links[0] is the primary
     * one, whose tab holds the editable field -- the finding's own content. The rest are references.
     * @type {import("../api.js").FindingTechnique[]}
     */
    this._links = [];
    /**
     * technique id -> that technique's own current text for the four inheritable fields, read live
     * (api.getFindingFromTechniqueDefaults). Live is the point: the technique_snapshot this replaced
     * froze a copy at creation, so a technique corrected afterwards left every finding quoting the
     * old wording forever.
     * @type {Map<string, import("../api.js").FindingFromTechniqueDefaults>}
     */
    this._references = new Map();
    /** field key -> which tab is showing, as an index into _links.
     * @type {Map<string, number>} */
    this._activeTabs = new Map();
    this._linkError = "";
    this._linkBusy = false;
    /** @type {{technique_id: string, technique_title: string, methodology_step_id: string,
     *   step_title: string, key: string}[]} every (step, technique) pair the engagement's own
     *   methodology has, which is what a link is allowed to name. */
    this._linkPairs = [];
    this._selectedPair = "";
    /** @type {Set<string>} */
    this._highlightFields = new Set();
    /** @type {ReturnType<typeof setTimeout> | null} */
    this._highlightTimer = null;
    this._status = "loading";
    /** @type {import("../api.js").Finding | null} */
    this._finding = null;
    this._errorMessage = "";
    this._editing = false;
    // Fase 21/22's own "Campos extra": two toggles now, tier 1 (three likeliest fields) and tier 2
    // (four least likely), each open or closed together rather than one button per field (task
    // 16.4's original shape). null, not false: "se tiver dado em algum, só expande o conjunto que
    // tiver dados" needs a tier with content to open on its own with no click at all, but a click
    // has to be able to close it again afterward -- false here would make that click a no-op
    // forever, since the content check would keep re-opening it on every render. null means "no
    // explicit choice yet, follow whether the tier has content"; true/false means the pentester
    // clicked the toggle at least once and that choice wins from then on, content or not.
    this._showExtraFields = null;
    this._showExtraFieldsTier2 = null;
    // Fase 22's own CVSS vector picker: null, same reasoning as the tiers above -- "no explicit
    // choice yet, follow whether the current vector parses as CVSS v3.1" until the pentester clicks
    // the toggle themselves. _cvssDraft holds the picker's own in-progress metric choices,
    // separately from _form.cvss_vector: a half-picked vector (some metrics chosen, others not) has
    // no valid CVSS string to assign to cvss_vector, so the draft is what keeps those choices on
    // screen without ever writing an invalid value into the field the form actually submits.
    this._cvssFreeText = null;
    /** @type {Partial<import("../cvss.js").CvssMetrics>} */
    this._cvssDraft = {};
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
    /** @type {{code: string, title: string} | null} */
    this._originTestCase = null;
    this._deleting = false;
    this._deleteError = "";
    // Collapsed by default, matching evidence-annotator.js's own writable-mount default before this
    // element took over rendering its toggle and paste zone -- see _renderEvidenceToggleButton's
    // own doc comment for why this element, not that one, owns it now.
    this._evidenceCollapsed = true;
    this._evidencePasteUploading = false;
    this._evidencePasteError = "";
    this._currentUserId = "";
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _load's own "no id" branch calls this.t() straight away,
    // outside render(), so it needs the same catalog-ready guarantee BaseElement gives render()
    // itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    if (!this.findingId) {
      this.findingId = new URLSearchParams(location.search).get("id") || "";
    }
    // Own fetch, not a listener on peart-header-identity's own "peart-session-ready" event: that
    // event only fires once, on that element's own connectedCallback, with no guarantee this
    // element's listener attaches before it does. _renderMeta needs this to tell "you hold this
    // finding's own lock" apart from "someone else does" (f.locked_by carries a plain user id
    // either way, reported directly as showing "another user" even for the pentester's own lock).
    api.getSession().then((session) => { this._currentUserId = session.user_id; }).catch(() => {
      // Left "": _renderMeta's own comparison against it just never matches, so the badge falls
      // back to "someone" rather than ever claiming a lock is the viewer's own without proof.
    });
    this._load();
    // finding-publish.js dispatches this at document level (composed: true) on every successful
    // publish; the two components otherwise never reference each other directly (see that file's
    // own doc comment). A reload picks up the new published_revision/publication_state without the
    // publish component having to know anything about this one's internal state.
    this._onPublished = () => this._load();
    document.addEventListener("peart-published", this._onPublished);
    // finding-publish.js's own doc comment on this event: a standalone mount (finding.html) is
    // already on the page, so unlike findings-list.js's own freshly-mounted-per-failure case it can
    // hear this directly instead of needing highlight-fields passed in at mount time. Opens edit mode
    // first if not already in it -- a refused publish happens from the read-only view too.
    this._onPublishIncomplete = async (/** @type {CustomEvent<{findingId: string, missingFields: string[]}>} */ event) => {
      if (event.detail?.findingId !== this.findingId) return;
      if (!this._editing) await this._startEditing();
      if (!this._editing) return; // lock conflict: nothing to highlight in a view that stayed read-only
      this._highlightFields = new Set(event.detail.missingFields ?? []);
      this._scheduleHighlightClear();
    };
    document.addEventListener("peart-publish-incomplete", this._onPublishIncomplete);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this._stopRenewal();
    if (this._highlightTimer) clearTimeout(this._highlightTimer);
    if (this._onPublished) {
      document.removeEventListener("peart-published", this._onPublished);
    }
    if (this._onPublishIncomplete) {
      document.removeEventListener("peart-publish-incomplete", this._onPublishIncomplete);
    }
  }

  /** Pushes _evidenceCollapsed to whichever <peart-evidence-annotator> currently matches this
   * element's own findingId, every render: that sibling can mount after this element does (document
   * order in finding.html), or not exist yet at all the first few renders, so a one-time push in
   * connectedCallback would miss it -- this keeps retrying for free on every update instead. Cheap
   * and idempotent when nothing changed. */
  updated() {
    const annotator = this._findEvidenceAnnotator();
    if (annotator) annotator.collapsed = this._evidenceCollapsed;
    applyRememberedHeights(this);
  }

  /** Reaches the sibling <peart-evidence-annotator> that finding.html (or findings-list.js's own
   * inline edit row) mounts alongside this element -- never a child of it, so this.querySelector
   * (the pattern _openLibraryItemDialog uses for a real child) cannot reach it. Matched by findingId
   * rather than a fixed DOM position: findings-list.js can have more than one row's own pair mounted
   * at once, each sharing the same finding-id between its own <peart-finding-editor> and
   * <peart-evidence-annotator>, so a bare document.querySelector would risk grabbing a different
   * row's own instance. @returns {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
  _findEvidenceAnnotator() {
    for (const el of document.querySelectorAll("peart-evidence-annotator")) {
      if (/** @type {any} */ (el).findingId === this.findingId) {
        return /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator} */ (el);
      }
    }
    return null;
  }

  /** Shared upload body for both the paste path (_handleEvidencePaste) and the accessible
   * file-picker path (_handleEvidenceFileChange) below: finds the sibling annotator, uploads, and
   * reveals the evidence area on success -- a failure surfaces the same way regardless of how the
   * file arrived.
   * @param {File} file */
  async _uploadEvidenceFile(file) {
    const annotator = this._findEvidenceAnnotator();
    if (!annotator) return;

    this._evidencePasteUploading = true;
    this._evidencePasteError = "";
    try {
      await annotator.uploadFile(file);
      // A successful upload always reveals the evidence area, even from collapsed: the pentester
      // acted on this specific screenshot moments ago, so hiding the result of their own action
      // would be surprising regardless of the section's resting state.
      this._evidenceCollapsed = false;
    } catch (err) {
      this._evidencePasteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._evidencePasteUploading = false;
    }
  }

  /** @param {ClipboardEvent} event */
  async _handleEvidencePaste(event) {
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
   * associated hidden input is invisible to a screen reader either way). */
  _openEvidenceFilePicker() {
    /** @type {HTMLInputElement | null} */
    const input = this.querySelector("#evidence-file-input");
    input?.click();
  }

  /** "Mostrar evidências" alone, compact -- split from the paste zone (below) since the two no
   * longer always render together: the editing view's own actions row interleaves "Adicionar à
   * biblioteca" between them (the exact order reported: "Campos extra, Mostrar evidências,
   * Adicionar à biblioteca, Cole aqui..., Salvar, Concluir edição"), and the read-only view renders
   * this toggle alone, with no paste zone at all -- pasting new evidence is an edit action, reported
   * directly as wrong to still offer before "Editar" was ever clicked; toggling whether to look at
   * evidence already there is not. evidence-annotator.js no longer renders this itself for a
   * writable mount (see that element's own class-level doc comment); this element owns it now,
   * keeping the actual <peart-evidence-annotator> sibling's own collapsed state in sync through
   * _findEvidenceAnnotator and updated() (above) -- in both views alike, since viewing evidence
   * never required edit mode even before this. */
  _renderEvidenceToggleButton() {
    return html`
      <button
        type="button"
        class="peart-button peart-button--secondary peart-evidence-toggle-hidden"
        aria-expanded=${!this._evidenceCollapsed}
        @click=${() => { this._evidenceCollapsed = !this._evidenceCollapsed; }}
      >
        ${this._evidenceCollapsed ? this.t("evidenceAnnotator.showButton") : this.t("evidenceAnnotator.hideButton")}
      </button>
    `;
  }

  /** The paste zone alone, compact -- see _renderEvidenceToggleButton's own doc comment for why it
   * split from the toggle button, and for why the read-only view never renders this half at all.
   * Reaches the actual <peart-evidence-annotator> sibling through _findEvidenceAnnotator to act on a
   * paste. */
  _renderEvidencePasteZone() {
    return html`
      <div class="peart-evidence-paste-zone" tabindex="0" @paste=${this._handleEvidencePaste}>
        ${this._evidencePasteUploading ? this.t("evidenceAnnotator.uploading") : this.t("evidenceAnnotator.pasteHint")}
      </div>
      <button
        type="button"
        class="peart-button peart-button--secondary"
        ?disabled=${this._evidencePasteUploading}
        @click=${this._openEvidenceFilePicker}
      >
        ${this.t("evidenceAnnotator.chooseFileButton")}
      </button>
      <input id="evidence-file-input" type="file" accept="image/*" hidden @change=${this._handleEvidenceFileChange} />
      ${this._evidencePasteError ? html`<p class="peart-field-error" role="alert">${this._evidencePasteError}</p>` : ""}
    `;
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
    this._loadLinks();
    this._originTestCase = null;
    if (this._finding.origin_test_case_id) {
      await this._resolveOriginTestCase(this._finding.engagement_id, this._finding.origin_test_case_id);
    }
    if (this.autoEdit && !this._autoEditDone) {
      this._autoEditDone = true;
      await this._startEditing();
    }
  }

  /**
   * The finding's own technique links, plus the live text of every one that is not the primary link
   * -- the primary one's text is not shown as a reference because it is already the finding's own
   * content, which is exactly what the editable tab holds.
   *
   * Failures leave the section empty rather than failing the editor: the links are an addition to a
   * screen whose job is editing a finding, and a finding must stay editable when they cannot load.
   */
  async _loadLinks() {
    try {
      this._links = await api.listFindingTechniques(this.findingId);
    } catch {
      this._links = [];
      return;
    }
    this._activeTabs = new Map();
    await Promise.all(this._links.slice(1).map((link) => this._loadReference(link)));
    this._loadLinkPairs();
  }

  /** @param {import("../api.js").FindingTechnique} link */
  async _loadReference(link) {
    if (this._references.has(link.technique_id)) return;
    try {
      const defaults = await api.getFindingFromTechniqueDefaults(
        /** @type {import("../api.js").Finding} */ (this._finding).engagement_id,
        link.technique_id,
      );
      this._references = new Map([...this._references, [link.technique_id, defaults]]);
    } catch {
      // A reference that cannot be read simply has no panel content; the tab still says which
      // technique it is, which is the part that comes from the link itself.
    }
  }

  /**
   * Every (step, technique) pair the engagement's adopted methodology has, which is the only thing a
   * link may name -- the server refuses anything else (task FINAL-2), and offering only real pairs is
   * how the picker agrees with that instead of finding out by being refused.
   */
  async _loadLinkPairs() {
    try {
      const methodology = await api.getEngagementMethodology(
        /** @type {import("../api.js").Finding} */ (this._finding).engagement_id,
      );
      // A step names its techniques by id and external id only, so the titles come from the
      // technique list itself -- one call, not one per pair.
      const titles = new Map();
      try {
        for (const technique of await api.listTechniques()) {
          titles.set(technique.id, technique.title);
        }
      } catch {
        // Falls back to the external id below, which still identifies the technique.
      }
      const pairs = [];
      for (const step of methodology.steps) {
        for (const technique of step.techniques) {
          pairs.push({
            technique_id: technique.technique_id,
            technique_title: titles.get(technique.technique_id) ?? technique.external_id,
            methodology_step_id: step.id,
            step_title: step.title,
            key: `${technique.technique_id}:${step.id}`,
          });
        }
      }
      this._linkPairs = pairs;
    } catch {
      // No methodology bound, or it could not be read: the section still lists what is linked and
      // still unlinks; there is simply nothing to offer adding.
      this._linkPairs = [];
    }
  }

  /**
   * Links the technique the picker is showing. Never touches the finding's own content: a link says
   * which technique this finding answers to, and what it says is the pentester's, written once.
   *
   * The two refusals the route can give are both about this request and both said plainly: the
   * finding already links that technique under that step (409), or the step does not run it in this
   * engagement's methodology (422 on technique_id).
   */
  async _linkTechnique() {
    const pair = this._linkPairs.find((p) => p.key === this._selectedPair);
    if (!pair) return;
    this._linkBusy = true;
    this._linkError = "";
    try {
      await api.linkFindingTechnique(this.findingId, {
        technique_id: pair.technique_id,
        methodology_step_id: pair.methodology_step_id,
      });
      this._selectedPair = "";
      await this._loadLinks();
    } catch (err) {
      const status = /** @type {{status?: number}} */ (err)?.status;
      this._linkError = status === 409
        ? this.t("findingEditor.techniqueAlreadyLinked")
        : api.apiErrorMessage(err, this.t("findingEditor.techniqueLinkError"));
    } finally {
      this._linkBusy = false;
    }
  }

  /**
   * Unlinks one technique. Removing the primary one promotes the next -- the store renumbers, and
   * the finding's content stays exactly as it was, because there was never any content per technique
   * to carry over.
   * @param {import("../api.js").FindingTechnique} link
   */
  async _unlinkTechnique(link) {
    this._linkBusy = true;
    this._linkError = "";
    try {
      await api.unlinkFindingTechnique(this.findingId, link.technique_id, link.methodology_step_id);
      this._references = new Map([...this._references].filter(([id]) => id !== link.technique_id));
      await this._loadLinks();
    } catch (err) {
      this._linkError = api.apiErrorMessage(err, this.t("findingEditor.techniqueUnlinkError"));
    } finally {
      this._linkBusy = false;
    }
  }

  /**
   * Copies one reference field into the editable one. This is the only thing on this screen that
   * writes content from a technique into the finding, and it happens because someone pressed a
   * button that says so -- composing from several techniques is the whole point of the tabs, and it
   * is done deliberately, field by field, not by a merge nobody asked for.
   * @param {string} key @param {string} value
   */
  _copyToPrimary(key, value) {
    this._setField(key, value);
    this._activeTabs = new Map([...this._activeTabs, [key, 0]]);
  }

  /** @param {string} key @param {number} index */
  _selectTab(key, index) {
    this._activeTabs = new Map([...this._activeTabs, [key, index]]);
  }

  /**
   * Wraps one of the four inheritable fields in composition tabs when the finding satisfies more than
   * one technique: the first tab is the finding's own content, editable; the rest show what each
   * other technique currently says for that field, read-only, each with a button that copies it in.
   *
   * With one technique or none there are no tabs at all -- one technique's own text is already the
   * finding's content, and a lone read-only copy of it would be noise around the field.
   *
   * @param {string} key @param {unknown} control the editable field, rendered by the caller
   */
  _withComposeTabs(key, control) {
    if (this._links.length < 2) return control;
    const active = this._activeTabs.get(key) ?? 0;
    const tabID = (/** @type {number} */ i) => `compose-${this.findingId}-${key}-${i}`;
    const panelID = (/** @type {number} */ i) => `compose-panel-${this.findingId}-${key}-${i}`;
    return html`
      <div class="peart-compose">
        <div
          class="peart-compose-tabs" role="tablist" aria-label=${this.t("findingEditor.composeTabsLabel")}
          @keydown=${(/** @type {KeyboardEvent} */ e) => this._onTabKeydown(e, key, active)}
        >
          ${this._links.map(
            (link, i) => html`
              <button
                type="button" role="tab" id=${tabID(i)} aria-controls=${panelID(i)}
                aria-selected=${i === active ? "true" : "false"} tabindex=${i === active ? "0" : "-1"}
                class="peart-compose-tab ${i === active ? "peart-compose-tab--active" : ""}"
                @click=${() => this._selectTab(key, i)}
              >
                ${i === 0
                  ? html`${link.technique_external_id} <span class="peart-compose-tab-role">
                      ${this.t("findingEditor.primaryTechnique")}</span>`
                  : link.technique_external_id}
              </button>
            `,
          )}
        </div>
        ${this._links.map((link, i) =>
          i === active
            ? html`
                <div role="tabpanel" id=${panelID(i)} aria-labelledby=${tabID(i)} class="peart-compose-panel">
                  ${i === 0 ? control : this._renderReferencePanel(key, link)}
                </div>
              `
            : "",
        )}
      </div>
    `;
  }

  /** @param {KeyboardEvent} e @param {string} key @param {number} active */
  _onTabKeydown(e, key, active) {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    e.preventDefault();
    const next = e.key === "ArrowRight"
      ? (active + 1) % this._links.length
      : (active - 1 + this._links.length) % this._links.length;
    this._selectTab(key, next);
    /** @type {HTMLElement | null} */
    (this.querySelector(`#compose-${this.findingId}-${key}-${next}`))?.focus();
  }

  /** @param {string} key @param {import("../api.js").FindingTechnique} link */
  _renderReferencePanel(key, link) {
    const reference = this._references.get(link.technique_id);
    // "Not loaded yet" and "this technique says nothing here" are different facts, and saying the
    // second while the first is true tells the pentester the technique is silent when nobody has
    // asked it yet.
    if (!reference) {
      return html`
        <div class="peart-compose-reference">
          <p class="peart-compose-reference-text">${this.t("findingEditor.referenceLoading")}</p>
        </div>
      `;
    }
    const value = String(reference[key] ?? "");
    return html`
      <div class="peart-compose-reference">
        <p class="peart-compose-reference-text">${value || this.t("findingEditor.referenceEmpty")}</p>
        <button
          type="button" class="peart-button peart-button--secondary peart-compose-copy"
          ?disabled=${!this._editing || value === ""}
          @click=${() => this._copyToPrimary(key, value)}
        >
          ${this.t("findingEditor.copyToPrimary")}
        </button>
      </div>
    `;
  }

  /**
   * The techniques this finding satisfies, and the controls to change that list. Rendered whether or
   * not the finding is being edited: which techniques a finding covers is a fact about it, worth
   * reading even when nobody holds the lock, and the store forbids nothing here -- what the lock
   * protects is content, and linking never writes content.
   */
  _renderTechniquesSection() {
    const linked = new Set(this._links.map((l) => `${l.technique_id}:${l.methodology_step_id}`));
    const available = this._linkPairs.filter((p) => !linked.has(p.key));
    return html`
      <section class="peart-finding-techniques">
        <h3>${this.t("findingEditor.techniquesHeading")}</h3>
        ${this._linkError ? html`<p class="peart-finding-lock-conflict">${this._linkError}</p>` : ""}
        ${this._links.length === 0
          ? html`<p class="peart-card-empty">${this.t("findingEditor.noTechniques")}</p>`
          : html`
              <ul class="peart-finding-technique-list">
                ${this._links.map(
                  (link, i) => html`
                    <li>
                      <span class="peart-report-chip">${link.technique_external_id}</span>
                      <span>${link.technique_title}</span>
                      <span class="peart-card-row-meta">${link.step_title}</span>
                      ${i === 0
                        ? html`<span class="peart-status-badge peart-status-badge--brand">
                            ${this.t("findingEditor.primaryTechnique")}</span>`
                        : ""}
                      <button
                        type="button" class="peart-button--link" ?disabled=${this._linkBusy}
                        @click=${() => this._unlinkTechnique(link)}
                      >
                        ${this.t("findingEditor.unlinkTechnique")}
                      </button>
                    </li>
                  `,
                )}
              </ul>
            `}
        ${available.length === 0
          ? ""
          : html`
              <div class="peart-finding-technique-add">
                <label class="peart-field">
                  <span>${this.t("findingEditor.addTechnique")}</span>
                  <select
                    name="link_technique" .value=${this._selectedPair}
                    @change=${(/** @type {Event} */ e) => {
                      this._selectedPair = /** @type {HTMLSelectElement} */ (e.target).value;
                    }}
                  >
                    <option value=""></option>
                    ${available.map(
                      (pair) => html`<option value=${pair.key}>
                        ${pair.technique_title} — ${pair.step_title}
                      </option>`,
                    )}
                  </select>
                </label>
                <button
                  type="button" class="peart-button peart-button--secondary"
                  ?disabled=${this._linkBusy || this._selectedPair === ""}
                  @click=${this._linkTechnique}
                >
                  ${this.t("findingEditor.linkTechnique")}
                </button>
              </div>
            `}
      </section>
    `;
  }

  /** @param {string} engagementId @param {string} testCaseId */
  async _resolveOriginTestCase(engagementId, testCaseId) {
    try {
      const frameworks = await api.listEngagementFrameworks(engagementId);
      for (const framework of frameworks) {
        const cases = await api.collectAllPages(api.listTestCases(framework.id));
        const match = cases.find((c) => c.id === testCaseId);
        if (match) {
          this._originTestCase = { code: match.code, title: match.title };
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
      risk: f.risk ?? "",
      recommendation: f.recommendation ?? "",
      references_note: f.references_note ?? "",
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
    this._showExtraFields = null;
    this._showExtraFieldsTier2 = null;
    this._cvssFreeText = null;
    this._cvssDraft = parseCvssV31Vector(/** @type {string} */ (this._form.cvss_vector ?? "")) ?? {};
    this._saveError = "";
    this._saveFieldErrors = [];
    // findings-list.js's own reaction to peart-publish-incomplete sets this attribute on the fresh
    // element it mounts (it does not exist yet when the event fires, so cannot have heard it
    // directly) -- read once, here, since auto-edit's own _load->_startEditing path is that
    // element's only route into edit mode. _onPublishIncomplete's own listener overwrites this right
    // after for the already-mounted (finding.html) case, which reaches this method with the
    // attribute empty.
    this._highlightFields = new Set(this.highlightFields ? this.highlightFields.split(",").filter(Boolean) : []);
    this._scheduleHighlightClear();
    this._startRenewal();
  }

  /** Clears every current highlight after HIGHLIGHT_DURATION_MS, for whichever field the pentester
   * never touches -- _setField's own per-key clear (below) is the immediate path for the ones they
   * do. Restarts on every call rather than accumulating timers, the same guard _startRenewal already
   * gives its own interval. */
  _scheduleHighlightClear() {
    if (this._highlightTimer) clearTimeout(this._highlightTimer);
    this._highlightTimer = null;
    if (this._highlightFields.size === 0) return;
    this._highlightTimer = setTimeout(() => {
      this._highlightFields = new Set();
      this._highlightTimer = null;
    }, HIGHLIGHT_DURATION_MS);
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
    // A field the pentester is now actively fixing does not need to keep pulsing at them; the
    // fallback timer (_scheduleHighlightClear) still covers whichever other highlighted field, if
    // any, they have not gotten to yet.
    if (this._highlightFields.has(key)) {
      this._highlightFields = new Set([...this._highlightFields].filter((k) => k !== key));
    }
  }

  /** Flips off whichever is currently shown -- the explicit _showExtraFields when set, otherwise
   * tier1HasContent's own default -- rather than blindly negating _showExtraFields itself: a tier
   * open only because it has content would otherwise never actually close on a click, since the
   * content check runs again on every render regardless of what this set _showExtraFields to. */
  _toggleExtraFields() {
    const tier1Keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT, ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT);
    const tier1HasContent = tier1Keys.some((key) => Boolean(this._form[key]));
    this._showExtraFields = !(this._showExtraFields ?? tier1HasContent);
  }

  /** Mirrors _toggleExtraFields's own reasoning, one tier down. */
  _toggleExtraFieldsTier2() {
    const tier2Keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT);
    const tier2HasContent = tier2Keys.some((key) => Boolean(this._form[key]));
    this._showExtraFieldsTier2 = !(this._showExtraFieldsTier2 ?? tier2HasContent);
  }

  get _cvssVectorParses() {
    return parseCvssV31Vector(/** @type {string} */ (this._form.cvss_vector ?? "")) !== null;
  }

  /** The single source of truth _renderCvssField, the cvss_score readonly check, and
   * _toggleCvssFreeText's own "currently shown" all read -- kept as one getter so the tri-state
   * expression (explicit choice, else parses-or-not default) is never repeated with a risk of the
   * three copies drifting apart. */
  get _cvssIsFreeText() {
    return this._cvssFreeText ?? (Boolean(this._form.cvss_vector) && !this._cvssVectorParses);
  }

  /** Mirrors _toggleExtraFields's own reasoning: an explicit click always wins over the
   * parses-or-not default, in either direction. Switching TO the picker re-syncs _cvssDraft from
   * whatever is currently in cvss_vector, so hand-typing a valid vector in free-text mode and then
   * switching back to the picker still shows it correctly. */
  _toggleCvssFreeText() {
    const currentlyFreeText = this._cvssIsFreeText;
    const next = !currentlyFreeText;
    if (!next) {
      this._cvssDraft = parseCvssV31Vector(/** @type {string} */ (this._form.cvss_vector ?? "")) ?? {};
    }
    this._cvssFreeText = next;
  }

  /** A metric picked in the CVSS picker updates the draft, then -- only once all 8 are set, so an
   * in-progress pick never submits a malformed vector -- rebuilds cvss_vector and recalculates
   * cvss_score together, in the same assignment, so the two are never inconsistent with each other
   * even momentarily.
   * @param {import("../cvss.js").CvssMetricKey} key @param {string} value */
  _setCvssMetric(key, value) {
    this._cvssDraft = { ...this._cvssDraft, [key]: value };
    const vector = buildCvssV31Vector(this._cvssDraft);
    const score = calculateCvssV31Score(this._cvssDraft);
    this._form = { ...this._form, cvss_vector: vector ?? "", cvss_score: score ?? "" };
  }

  /** Fase 22's own "manter no achado somente o campo CVSS e ao clicar em cima dele abrir um
   * popup": the row itself shows only the score, a native <dialog> (no custom overlay library,
   * no JS-built positioning -- the same CSP-safe, native-browser-feature spirit as the rest of
   * this codebase's own UI) carries the picker. querySelector, not a Lit ref: this codebase has
   * no ref.js directive vendored (web/vendor/lit/ only carries repeat.js), and light DOM
   * (BaseElement's own createRenderRoot) makes a plain this.querySelector work exactly like it
   * would on any other element here. */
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

  /** Ctrl/Cmd+Enter saves from anywhere in the form, textareas included, where a bare Enter has to
   * stay a newline -- the modifier is what keeps the shortcut from firing on ordinary typing.
   * @param {KeyboardEvent} e */
  _onEditorKeydown(e) {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !this._saving) {
      e.preventDefault();
      this._save();
    }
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

  /** "Concluir edição" used to discard an unsaved edit silently: it never called _save, so a
   * pentester who typed something and clicked this without ever clicking "Salvar" first lost it with
   * no warning beyond the dirty indicator they may not have been looking at -- reported directly as
   * the two buttons feeling redundant, which this is the actual cause of. Saving here first, exactly
   * the same _save the standalone button already calls, means the common case (edit, then leave) is
   * one click again, while "Salvar" without leaving stays meaningful on its own for a long session:
   * it persists progress without releasing the lock, this releases the lock and always persists
   * first. Bailing out on a save error leaves editing on, lock and all, so the pentester can fix
   * whatever the server rejected instead of losing it a second, more silent way. */
  async _stopEditing() {
    if (this._isDirty) {
      await this._save();
      if (this._saveError) return;
    }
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
    // The dialog is hoisted above the editing/read-only fork, not rendered inside each branch
    // separately, so toggling between them (Editar/Concluir edição) never remounts it -- a single
    // instance shared by _openLibraryItemDialog regardless of which branch's own button opened it.
    return html`${this._editing ? this._renderEditor() : this._renderReadOnly()}<peart-library-item-dialog></peart-library-item-dialog>`;
  }

  /** Opens peart-library-item-dialog.js's own dialog, pre-filled from whichever of this element's
   * two field sources is currently authoritative: this._form while editing (so a pentester who
   * changed the technical description five minutes ago and never saved yet still gets THAT text in
   * the library item, not the last-saved one), this._finding otherwise. Both already use exactly the
   * field names LibraryItemInput does, so no per-mode mapping is needed the way finding-create.js's
   * own version of this method needs one. Reported directly ("criar um item de biblioteca à partir
   * de um achado em qualquer estado, inclusive que esteja sendo editado"), this is the "sendo
   * editado" half; _renderReadOnly's own button covers the other. */
  _openLibraryItemDialog() {
    /** @type {import("./library-item-dialog.js").PeartLibraryItemDialog | null} */
    const dialog = this.querySelector("peart-library-item-dialog");
    dialog?.open(this._editing ? this._form : this._finding);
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
        ${f.locked_by
          ? html`<span class="peart-finding-locked-notice">
              ${f.locked_by === this._currentUserId
                ? this.t("findingEditor.lockedByYou")
                : this.t("findingEditor.lockedByOther")}
            </span>`
          : ""}
        ${this._originTestCase
          ? html`
              <span>
                ${this.t("findingEditor.originTestCasePrefix")}
                ${this._originTestCase.code} — ${this._originTestCase.title}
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

      <div class="peart-finding-actions">
        <button type="button" class="peart-button peart-button--primary peart-finding-edit" @click=${this._startEditing}>
          ${this.t("common.edit")}
        </button>
        <button type="button" class="peart-button peart-button--secondary peart-library-item-add-button" @click=${this._openLibraryItemDialog}>
          ${this.t("library.addFromFindingButton")}
        </button>
        ${f.publication_state === "draft"
          ? html`
              <button
                type="button" class="peart-button peart-button--danger peart-finding-delete"
                ?disabled=${this._deleting} @click=${this._delete}
              >
                ${this.t("findingEditor.deleteButton")}
              </button>
            `
          : ""}
        ${this._renderEvidenceToggleButton()}
      </div>

      <div class="peart-finding-preview">${renderFindingContentSections(f)}</div>
      ${this._renderTechniquesSection()}
      ${renderFindingPentesterOnlySection(f)}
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
      ${this._renderTechniquesSection()}

      <form
        class="peart-finding-form"
        @submit=${(/** @type {Event} */ e) => e.preventDefault()}
        @keydown=${this._onEditorKeydown}
      >
        <div class="peart-field--wide peart-primary-fields-flex">
          <div class="peart-primary-col">
            <label class="peart-field ${this._highlightFields.has("title") ? "peart-field--highlight" : ""}">
              <span>${fields.title} *</span>
              ${this._withComposeTabs("title", html`
                <input
                  type="text" name="title" required
                  .value=${this._form.title ?? ""}
                  @input=${(/** @type {Event} */ e) =>
                    this._setField("title", /** @type {HTMLInputElement} */ (e.target).value)}
                />
              `)}
            </label>
            <label class="peart-field peart-primary-techdesc ${this._highlightFields.has("technical_description") ? "peart-field--highlight" : ""}">
              <span>${fields.technical_description}</span>
              ${this._withComposeTabs("technical_description", html`
                <textarea
                  class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                  data-size-key="finding:${this.findingId}:technical_description"
                  name="technical_description"
                  .value=${this._form.technical_description ?? ""}
                  @input=${(/** @type {Event} */ e) =>
                    this._setField("technical_description", /** @type {HTMLTextAreaElement} */ (e.target).value)}
                  @mouseup=${(/** @type {MouseEvent} */ e) =>
                    rememberHeightOnResize(e, `finding:${this.findingId}:technical_description`)}
                ></textarea>
              `)}
            </label>
            <label class="peart-field ${this._highlightFields.has("risk") ? "peart-field--highlight" : ""}">
              <span>${fields.risk}</span>
              ${this._renderTextareaControl("risk")}
            </label>
            <label class="peart-field ${this._highlightFields.has("executive_summary") ? "peart-field--highlight" : ""}">
              <span>${fields.executive_summary}</span>
              ${this._renderTextareaControl("executive_summary")}
            </label>
          </div>
          <div class="peart-primary-col">
            <label class="peart-field ${this._highlightFields.has("recommendation") ? "peart-field--highlight" : ""}">
              <span>${fields.recommendation}</span>
              ${this._withComposeTabs("recommendation", this._renderTextareaControl("recommendation"))}
            </label>
            ${this._renderTextarea("references_note", fields.references_note, true)}
            <div class="peart-finding-meta-row peart-primary-meta1">
              ${this._renderSelect("class", fields.class, classLabels(), { required: true })}
              ${this._form.class === "vulnerability" ? this._renderCvssField(fields) : ""}
              ${this._renderSelect("severity", fields.severity, severityLabels(), { required: true })}
              ${this._renderInput("remediation_due_days", this.t("field.remediationDueDaysShort"), {
                type: "number", hint: this.t("field.remediationDueDaysHint"),
              })}
            </div>
          </div>
        </div>
        ${this._renderExtraFieldsContent(fields)}
      </form>

      <div class="peart-finding-actions">
        ${this._renderExtraFieldsToggleButton()}
        ${this._renderEvidenceToggleButton()}
        <button type="button" class="peart-button peart-button--secondary peart-library-item-add-button" @click=${this._openLibraryItemDialog}>
          ${this.t("library.addFromFindingButton")}
        </button>
        ${this._renderEvidencePasteZone()}
        <button
          type="button"
          class="peart-button peart-button--primary peart-finding-save"
          title="Ctrl+Enter"
          ?disabled=${this._saving}
          @click=${this._save}
        >
          ${this._saving ? this.t("common.saving") : this.t("common.save")}
        </button>
        <button
          type="button"
          class="peart-button peart-button--secondary peart-finding-stop-editing"
          ?disabled=${this._saving}
          @click=${this._stopEditing}
        >
          ${this.t("findingEditor.finishEditing")}
        </button>
        ${this._finding.publication_state === "draft"
          ? html`
              <button
                type="button" class="peart-button peart-button--danger peart-finding-delete"
                ?disabled=${this._deleting} @click=${this._delete}
              >
                ${this.t("findingEditor.deleteButton")}
              </button>
            `
          : ""}
      </div>
    `;
  }

  /** Fase 22's own CVSS vector picker: "criar um esquema listando as possibilidades de cada vetor
   * para escolha e após definir aparecer descritivo completo ao passar o mouse por cima". Picker
   * mode is the default the moment a vector is empty or already parses as CVSS v3.1; free-text mode
   * is the default the moment it doesn't (an existing v4.0 vector, or hand-typed noise) -- switching
   * a non-parsing vector straight into 8 blank dropdowns would silently discard it the instant any
   * one of them changed, which is worse than just leaving it as the text it already was. Either way
   * the toggle link lets the pentester override that default explicitly, in both directions.
   * @param {Record<string, string>} fields */
  /** Fase 22's own follow-up: "manter no achado somente o campo CVSS e ao clicar em cima dele
   * abrir um popup". The row now shows only the score (a button, not an input -- clicking it opens
   * the dialog rather than typing directly into it); the dialog carries everything the inline row
   * used to (the picker or the free-text override, its own toggle) plus, since a dialog has the
   * room a dense metadata row never did, each metric's own full name as its label and the chosen
   * option's own full sentence as visible text underneath it -- "coloque também as descrições dos
   * campos" -- not just a hover tooltip. @param {Record<string, string>} fields */
  _renderCvssField(fields) {
    const freeText = this._cvssIsFreeText;
    const score = this._form.cvss_score;
    const scoreDisplay = score !== "" && score != null ? String(score) : "—";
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
              <label class="peart-field">
                <span>${fields.cvss_vector}</span>
                <input
                  type="text" name="cvss_vector"
                  title=${this._form.cvss_vector && !this._cvssVectorParses ? this.t("cvss.customVectorHint") : ""}
                  .value=${this._form.cvss_vector ?? ""}
                  @input=${(/** @type {Event} */ e) => this._setField("cvss_vector", /** @type {HTMLInputElement} */ (e.target).value)}
                />
              </label>
              <label class="peart-field">
                <span>${this.t("field.cvssShort")}</span>
                <input
                  type="number" name="cvss_score"
                  .value=${this._form.cvss_score ?? ""}
                  @input=${(/** @type {Event} */ e) => this._setField("cvss_score", /** @type {HTMLInputElement} */ (e.target).value)}
                />
              </label>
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

  /**
   * @param {string} key @param {string} label
   * @param {{type?: string, required?: boolean, hint?: string, readonly?: boolean}} [options]
   */
  _renderInput(key, label, options = {}) {
    const { type = "text", required = false, hint = "", readonly = false } = options;
    const error = this._fieldError(key);
    const errorID = `field-error-${this.findingId}-${key}`;
    return html`
      <label class="peart-field">
        <span>${label}${required ? " *" : ""}${hint ? html`<span class="peart-field-hint-icon" title=${hint}>?</span>` : ""}</span>
        <input
          type=${type}
          name=${key}
          .value=${this._form[key] ?? ""}
          ?required=${required}
          ?readonly=${readonly}
          aria-invalid=${error ? "true" : nothing}
          aria-describedby=${error ? errorID : nothing}
          @input=${(/** @type {Event} */ e) => this._setField(key, /** @type {HTMLInputElement} */ (e.target).value)}
        />
        ${error ? html`<span class="peart-field-error" id=${errorID}>${error}</span>` : ""}
      </label>
    `;
  }

  /** fillRemaining mirrors finding-create.js's own _renderContentTextarea parameter of the same
   * name: references_note is this form's own equivalent of .peart-primary-techdesc, the one field in
   * the right column that absorbs whatever .peart-primary-fields-flex's own align-items: stretch
   * leaves once the two columns are forced to match the taller one's height.
   * @param {string} key @param {string} label @param {boolean} [fillRemaining] */
  _renderTextarea(key, label, fillRemaining = false) {
    return html`
      <label class="peart-field ${fillRemaining ? "peart-primary-fill-remaining" : ""}">
        <span>${label}</span>
        ${COMPOSABLE_FIELDS.has(key)
          ? this._withComposeTabs(key, this._renderTextareaControl(key))
          : this._renderTextareaControl(key)}
      </label>
    `;
  }

  /** @param {string} key */
  _renderTextareaControl(key) {
    const storageKey = `finding:${this.findingId}:${key}`;
    const error = this._fieldError(key);
    const errorID = `field-error-${this.findingId}-${key}`;
    return html`
      <textarea
        class=${DEFAULT_TEXTAREA_SIZE_CLASS}
        data-size-key=${storageKey}
        name=${key}
        .value=${this._form[key] ?? ""}
        aria-invalid=${error ? "true" : nothing}
        aria-describedby=${error ? errorID : nothing}
        @input=${(/** @type {Event} */ e) => this._setField(key, /** @type {HTMLTextAreaElement} */ (e.target).value)}
        @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, storageKey)}
      ></textarea>
      ${error ? html`<span class="peart-field-error" id=${errorID}>${error}</span>` : ""}
    `;
  }

  /** references_note renders directly below Technical description now (filling the primary column's
   * own dead space when there is no library item or methodology step to balance against, reported
   * directly), not behind "Campos extra" -- CONTENT_FIELD_KEYS itself stays untouched, still shared
   * with finding-create.js and finding-content-preview.js, which still group it here; this filters
   * it out of tier 1's own rendering in this component alone. Shared by
   * _renderExtraFieldsToggleButton and _renderExtraFieldsContent so the two can never compute a
   * different tier 1 by accident now that they render in two different places (the button in
   * .peart-finding-actions, the content still where it always was, right after the primary fields --
   * see both methods' own doc comments for why they split). */
  get _tier1ExtraFieldKeys() {
    return CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT, ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT).filter(
      (key) => key !== "references_note",
    );
  }

  /** "Campos extra" itself, reported directly as needing to sit in .peart-finding-actions now
   * (beside Save/Concluir edição, in the exact order asked for), permanently reachable there whether
   * or not tier 1/2 are currently expanded -- if they are and that pushes the rest of this row below
   * the fold, the pentester's own way back up is to collapse them again, an accepted tradeoff, not a
   * bug to route around with sticky positioning. _renderExtraFieldsContent (called from inside the
   * form, in this button's own former position) is what tier 1/2 actually render into now; a click
   * here toggles the very same _showExtraFields that content already reads, so the two stay in sync
   * despite no longer being adjacent in the DOM. */
  _renderExtraFieldsToggleButton() {
    const tier1Keys = this._tier1ExtraFieldKeys;
    const tier1HasContent = tier1Keys.some((key) => Boolean(this._form[key]));
    const showTier1 = this._showExtraFields ?? tier1HasContent;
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
    `;
  }

  /** Fase 22's own two-level "Campos extra" (see EXTRA_FIELD_TIER1_COUNT's own doc comment): tier 1
   * (the three likeliest fields, its own row of 3) opens on the first click of the toggle button
   * (now in .peart-finding-actions, _renderExtraFieldsToggleButton, above); tier 2 (the four least
   * likely, its own row of 4) needs a second click, on its own button that only appears once tier 1
   * is open -- that one stays right here, not moved, since it was never reported as needing to move.
   * Either tier auto-opens on its own if any of its own fields already has content -- "se tiver dado
   * em algum, só expande o conjunto que tiver dados" -- so real content already on the finding is
   * never hidden behind a click the pentester has no reason to expect they need. */
  _renderExtraFieldsContent(fields) {
    const tier1Keys = this._tier1ExtraFieldKeys;
    const tier2Keys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT + EXTRA_FIELD_TIER1_COUNT);
    const tier1HasContent = tier1Keys.some((key) => Boolean(this._form[key]));
    const tier2HasContent = tier2Keys.some((key) => Boolean(this._form[key]));
    const showTier1 = this._showExtraFields ?? tier1HasContent;
    const showTier2 = this._showExtraFieldsTier2 ?? tier2HasContent;
    return showTier1
      ? html`
          <div class="peart-field--wide peart-extra-fields-tier1">
            ${tier1Keys.map((key) => this._renderTextarea(key, fields[key] ?? key))}
          </div>
          <div class="peart-field--wide">
            <button
              type="button"
              class="peart-button peart-button--secondary peart-finding-toggle-extra-fields-tier2"
              aria-expanded=${showTier2}
              @click=${this._toggleExtraFieldsTier2}
            >
              ${this.t("findingEditor.extraFieldsTier2Button")}
              ${tier2HasContent ? html`<span class="peart-finding-collapsible-field-indicator">${this.t("findingEditor.hasContentIndicator")}</span>` : ""}
            </button>
          </div>
          ${showTier2
            ? html`
                <div class="peart-field--wide peart-extra-fields-tier2">
                  ${tier2Keys.map((key) => this._renderTextarea(key, fields[key] ?? key))}
                </div>
              `
            : ""}
        `
      : "";
  }

  /**
   * @param {string} key @param {string} label @param {Record<string, string>} options
   * @param {{required?: boolean}} [config]
   */
  _renderSelect(key, label, options, config = {}) {
    const { required = false } = config;
    const error = this._fieldError(key);
    const errorID = `field-error-${this.findingId}-${key}`;
    return html`
      <label class="peart-field">
        <span>${label}${required ? " *" : ""}</span>
        <select
          name=${key}
          ?required=${required}
          aria-invalid=${error ? "true" : nothing}
          aria-describedby=${error ? errorID : nothing}
          @change=${(/** @type {Event} */ e) => this._setField(key, /** @type {HTMLSelectElement} */ (e.target).value)}
        >
          ${Object.entries(options).map(
            ([value, text]) => html`<option value=${value} ?selected=${this._form[key] === value}>${text}</option>`,
          )}
        </select>
        ${error ? html`<span class="peart-field-error" id=${errorID}>${error}</span>` : ""}
      </label>
    `;
  }
}

customElements.define("peart-finding-editor", PeartFindingEditor);
