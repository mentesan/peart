// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, nothing } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { CWE_SUGGESTIONS } from "../cwe-suggestions.js";
import { registerUnsavedProvider } from "../unsaved-guard.js";
import {
  classLabels, severityLabels, publicationLabels, verificationLabels, fieldLabels,
  clientFixStateLabels,
} from "../labels.js";
import {
  CVSS_V31_METRICS,
  buildCvssV31Vector,
  calculateCvssV31Score,
  cvssOptionDescription,
  parseCvssV31Vector,
  severityFromCvssScore,
} from "../cvss.js";
import {
  ALWAYS_VISIBLE_CONTENT_FIELD_COUNT,
  CONTENT_FIELD_KEYS,
  PUBLISH_REQUIRED_FIELDS,
  DEFAULT_REMEDIATION_DUE_DAYS,
} from "./finding-fields.js";
import {
  renderDispositionCard,
  renderEvidenceCard,
  renderMappingsCard,
  renderSeverityCard,
  renderSeverityPills,
} from "./finding-rail.js";
import { renderFindingContentSections, renderFindingPentesterOnlySection } from "./finding-content-preview.js";
import { extractPastedImageFile } from "../evidence-paste.js";
import { DEFAULT_TEXTAREA_SIZE_CLASS, applyRememberedHeights, rememberHeightOnResize } from "../textarea-size.js";
import "./severity-badge.js";
import "./list-state.js";
import "./finding-techniques.js";
import "./library-item-dialog.js";

// LOCK_RENEWAL_INTERVAL_MS must stay comfortably under internal/httpapi/lock.go's findingLockTTL
// (15 minutes): a third of it gives two missed renewals of margin before the server would ever
// treat the lock as abandoned.
const LOCK_RENEWAL_INTERVAL_MS = 5 * 60 * 1000;

// AUTOSAVE_DEBOUNCE_MS and AUTOSAVE_CEILING_MS are the two halves of the net task
// THE-EDITOR-STOPS-LOSING-WHAT-WAS-TYPED puts under an edit in progress: until it existed, anything
// that stopped the pentester from reaching Salvar, Ctrl/Cmd+Enter or "Concluir edicao" threw the
// typing away, which happened in real use with a client on the line.
//
// The debounce is what makes the write cheap: a pause is the common shape of typing, and writing
// after one means a long sentence costs one request rather than one per key. The ceiling is what
// makes it honest for the other shape, someone who types without pausing at all: without it that
// person is never written, which is exactly the case the net exists for. The ceiling is armed once
// per unsaved stretch and deliberately never reset by further typing, or it would be a second
// debounce and cover nothing the first does not.
//
// 1.5s bounds what a freeze can take to about a sentence; 10s bounds what continuous typing can
// take to about a paragraph. Both are far above the per-key rate the task's own second risk names.
const AUTOSAVE_DEBOUNCE_MS = 1500;
const AUTOSAVE_CEILING_MS = 10 * 1000;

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
    _extraFieldsOrder: { state: true },
    _cvssFreeText: { state: true },
    _cvssDraft: { state: true },
    _adjustmentDraftSeverity: { state: true },
    _adjustmentDraftReason: { state: true },
    _adjustmentSaving: { state: true },
    _adjustmentError: { state: true },
    _form: { state: true },
    _savedForm: { state: true },
    _saving: { state: true },
    _saveError: { state: true },
    _saveFieldErrors: { state: true },
    _lockConflict: { state: true },
    _leaving: { state: true },
    _originTestCase: { state: true },
    _deleting: { state: true },
    _deleteError: { state: true },
    _evidencePasteUploading: { state: true },
    _evidencePasteError: { state: true },
    _currentUserId: { state: true },
    _highlightFields: { state: true },
    _links: { state: true },
    _mappingEntries: { state: true },
    _mappingExclusions: { state: true },
    _mappingWriting: { state: true },
    _evidenceItems: { state: true },
    _references: { state: true },
    _activeTabs: { state: true },
    _complianceControls: { state: true },
    _complianceOverrides: { state: true },
    _complianceForm: { state: true },
    _complianceError: { state: true },
    _curatedMappings: { state: true },
    _mappingForm: { state: true },
    _mappingError: { state: true },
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
    // Which findingId _load() last actually loaded (task FINDINGS-REDESIGN): findings-list.js's own
    // master-detail host reuses one instance of this element across selection changes rather than
    // mounting a fresh one per finding, so willUpdate below needs its own record of "have I already
    // loaded this one" that survives independently of the findingId property itself, which by the
    // time willUpdate runs already holds the new value.
    this._loadedFindingId = "";
    // _loadSeq is which _load is the current one, and it is deliberately NOT _loadedFindingId.
    // That field is the lock accounting: willUpdate and the two release paths read it to know whose
    // lock this element may still hold, and it is written before the fetch for exactly that reason.
    // Overloading it as a freshness key would couple two meanings and put the lock release at the
    // mercy of a response that arrived late (task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE).
    this._loadSeq = 0;
    /**
     * The techniques this finding satisfies, in the finding's own order: _links[0] is the primary
     * one, whose tab holds the editable field -- the finding's own content. The rest are references.
     * @type {import("../api.js").FindingTechnique[]}
     */
    this._links = [];
    /** technique id -> that technique's own mappings, read live from the catalogue for the rail's
     * own mappings card. Never stored on the finding: a mapping belongs to the technique.
     * @type {Map<string, import("../api.js").TechniqueMappingView[]>} */
    /** @type {import("../api.js").FindingMappingEntry[]} */
    this._mappingEntries = [];
    /** @type {import("../api.js").MappingKey[]} */
    this._mappingExclusions = [];
    // True from the click on exclude or restore until the card has been re-read (task
    // MAPPINGS-CARD-WRITE-LANDS-AT-ONCE). It is what the card shows while the write is in flight, and
    // what refuses a second one: with nothing changing on screen before the answer, a card that gave
    // no sign of working would read as a dead button.
    this._mappingWriting = false;
    this._complianceKey = "";
    this._mappingEntriesKey = "";
    /** What the annotator says this finding has attached, mirrored for the rail's evidence card. The
     * list belongs to peart-evidence-annotator; this only shows it.
     * @type {import("../api.js").Evidence[]} */
    this._evidenceItems = [];
    /**
     * technique id -> that technique's own current text for the four inheritable fields, read live
     * (api.getFindingFromTechniqueDefaults). Live is the point: the technique_snapshot this replaced
     * froze a copy at creation, so a technique corrected afterwards left every finding quoting the
     * old wording forever.
     * @type {Map<string, import("../api.js").FindingFromTechniqueDefaults>}
     */
    this._references = new Map();
    /** field key -> the technique whose reference tab is showing, by id; a key absent, or holding "",
     * means the first tab, which is the finding's own content and not a technique at all.
     *
     * By technique and never by position (task COMPOSE-TAB-KEEPS-ITS-PLACE). This used to hold an
     * index into _links, a list another element replaces on every announce, so the only safe thing to
     * do on an announce was to throw the whole selection away -- and the pentester reading a reference
     * lost their place whenever anything reannounced. An id survives a list rebuilt with the same
     * techniques, and stops pointing at anything at all when its technique is unlinked, which is
     * exactly the difference between the two failures.
     * @type {Map<string, string>} */
    this._activeTabs = new Map();
    /** @type {{technique_id: string, technique_title: string, methodology_step_id: string,
     *   step_title: string, key: string}[]} every (step, technique) pair the engagement's own
     *   methodology has, which is what a link is allowed to name. */
    /** @type {Set<string>} */
    this._highlightFields = new Set();
    /** @type {ReturnType<typeof setTimeout> | null} */
    this._highlightTimer = null;
    /** @type {ReturnType<typeof setTimeout> | null} the pause-after-typing write */
    this._autosaveTimer = null;
    /** @type {ReturnType<typeof setTimeout> | null} the write for typing that never pauses */
    this._autosaveCeiling = null;
    this._status = "loading";
    /** @type {import("../api.js").Finding | null} */
    this._finding = null;
    this._errorMessage = "";
    this._editing = false;
    // "Campos extra", one toggle (task EDITOR-ADJUST-6, replacing Fase 21/22's own two-tier
    // open-or-closed-together shape): a field with content already in it renders unconditionally
    // now, so this only ever gates the fields that have nothing in them yet -- there is no content
    // left in that group to auto-open for, so a plain boolean is enough where the old design needed
    // null to mean "follow whether the tier has content".
    this._showExtraFields = false;
    // Task EDITOR-ADJUST-7: the filled/empty split _extraFieldsState reports is a snapshot, not a
    // live read of this._form -- see _computeExtraFieldsOrder and _reorderExtraFieldsOnBlur for why.
    // null until _startEditing seeds it; _extraFieldsState computes fresh if it ever reads this
    // still null, so nothing breaks before that first seed.
    /** @type {{filledKeys: string[], emptyKeys: string[]} | null} */
    this._extraFieldsOrder = null;
    // Fase 22's own CVSS vector picker: null, same reasoning as the tiers above -- "no explicit
    // choice yet, follow whether the current vector parses as CVSS v3.1" until the pentester clicks
    // the toggle themselves. _cvssDraft holds the picker's own in-progress metric choices,
    // separately from _form.cvss_vector: a half-picked vector (some metrics chosen, others not) has
    // no valid CVSS string to assign to cvss_vector, so the draft is what keeps those choices on
    // screen without ever writing an invalid value into the field the form actually submits.
    this._cvssFreeText = null;
    /** @type {Partial<import("../cvss.js").CvssMetrics>} */
    this._cvssDraft = {};
    // The severity-adjustment dialog's own draft (task SEVERITY-ADJUSTMENT): store.SetSeverityAdjustment
    // is its own PUT, outside _form's PATCH lifecycle entirely (see that method's own doc comment), so
    // its draft lives apart from _form the same way _cvssDraft already does for the picker -- seeded
    // from this._finding, not this._form, in _openAdjustmentDialog.
    this._adjustmentDraftSeverity = "";
    this._adjustmentDraftReason = "";
    this._adjustmentSaving = false;
    this._adjustmentError = "";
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
    // True while stopEditing() is resolving this finding's own edit, which the host awaits before it
    // changes finding-id. The Editar button is refused for as long as it lasts: a lock taken on a
    // finding the application is already leaving is a lock nothing releases (task
    // LOCK-LEFT-BEHIND-ON-SWITCH).
    this._leaving = false;
    // Whether this element currently holds the server-side lock of the finding it loaded. Set when
    // _startEditing acquires it, cleared only by a release that succeeded, so a release that failed
    // leaves it standing for willUpdate to try once more on the way out.
    this._lockHeld = false;
    /** @type {ReturnType<typeof setInterval> | null} */
    this._renewTimer = null;
    /** @type {{code: string, title: string} | null} */
    this._originTestCase = null;
    this._deleting = false;
    this._deleteError = "";
    this._evidencePasteUploading = false;
    this._evidencePasteError = "";
    this._currentUserId = "";
    // The compliance-controls section of the Mappings card (task COMPLIANCE-OVERRIDE-CHECKPOINT):
    // _complianceControls is the finding's own final, composed view; _complianceOverrides is the raw
    // curated rows behind it (each with its own id, for the undo/refine affordances). Both come from
    // the same GET, refreshed after every write, the same "server response is the new truth" shape
    // _links/_evidenceItems already follow for their own cards.
    /** @type {import("../api.js").ComposedControl[]} */
    this._complianceControls = [];
    /** @type {import("../api.js").ComplianceControlOverride[]} */
    this._complianceOverrides = [];
    /** @type {{control: string, relation: string, confidence: string, condition: string}} */
    this._complianceForm = { control: "", relation: "mitigates", confidence: "high", condition: "" };
    this._complianceError = "";
    /** @type {import("../api.js").Mapping[]} */
    this._curatedMappings = [];
    this._mappingForm = { taxonomy: "cwe", code: "", label: "" };
    this._mappingError = "";
  }

  async connectedCallback() {
    // Asked while this editor is on screen and never after -- see unsaved-guard.js's own doc
    // comment. _isDirty is the same state saveIfDirty reads to decide whether to write at all, so a
    // successful save stops the prompt with nothing to reset here.
    this._unregisterUnsavedGuard = registerUnsavedProvider(() => this._isDirty);
    // Leaving the page with a lock in hand used to leave it there for the whole fifteen-minute TTL,
    // with no colleague able to edit that finding and nothing on screen saying why (task
    // LOCK-RELEASED-ON-LEAVE). pagehide rather than beforeunload: it fires for the closed tab, for
    // the navigation away, and for the tab a phone discards, and it is the last point at which a
    // request can still be sent.
    //
    // Nothing here waits for an answer. If the release does not arrive, the TTL is the fallback it
    // always was, and the unsaved-work guard still decides whether the page is left at all: it runs
    // on beforeunload, before this, so a user who chooses to stay never gets here.
    this._onPageHide = (/** @type {PageTransitionEvent} */ event) => {
      if (!this._lockHeld || !this._loadedFindingId) return;
      api.releaseOwnFindingLockOnUnload(this._loadedFindingId);
      this._lockHeld = false;
      this._stopRenewal();
      // Into the back/forward cache: this page can come back, and it must not come back believing it
      // still holds what it just released.
      this._lockReleasedOnHide = event.persisted;
    };
    // Coming back from that cache: the editor drops out of edit mode rather than silently editing
    // without a lock. The draft is untouched -- it lives in the element's own state, which the cache
    // restored with it -- so clicking Editar again reacquires, and a lock taken meanwhile surfaces as
    // the conflict it already knows how to show. Reacquiring here instead would fire a request nobody
    // asked for on every restore, and would have to handle the conflict with the user not looking.
    this._onPageShow = (/** @type {PageTransitionEvent} */ event) => {
      if (!event.persisted || !this._lockReleasedOnHide) return;
      this._lockReleasedOnHide = false;
      this._editing = false;
      this._lockHeld = false;
    };
    window.addEventListener("pagehide", this._onPageHide);
    window.addEventListener("pageshow", this._onPageShow);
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
    // The evidence card in the rail mirrors the annotator's own list (task EDITOR-ADJUST). Document
    // level, filtered by finding id: the annotator is a sibling this element does not render, and it
    // is mounted by whatever hosts them both.
    this._onEvidenceItems = (/** @type {CustomEvent<{findingId: string, items: import("../api.js").Evidence[]}>} */ event) => {
      if (event.detail?.findingId !== this.findingId) return;
      this._evidenceItems = event.detail.items ?? [];
    };
    document.addEventListener("peart-evidence-items-changed", this._onEvidenceItems);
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
    this._unregisterUnsavedGuard?.();
    this._stopRenewal();
    if (this._onPageHide) window.removeEventListener("pagehide", this._onPageHide);
    if (this._onPageShow) window.removeEventListener("pageshow", this._onPageShow);
    // An editor taken off the screen is not editing anything, so it lets go of what it holds. Not
    // awaited: disconnectedCallback cannot be async, and the TTL covers a release that does not
    // arrive.
    if (this._lockHeld && this._loadedFindingId) {
      const left = this._loadedFindingId;
      this._lockHeld = false;
      api.releaseOwnFindingLock(left).catch(() => {});
    }
    if (this._highlightTimer) clearTimeout(this._highlightTimer);
    if (this._onPublished) {
      document.removeEventListener("peart-published", this._onPublished);
    document.removeEventListener("peart-evidence-items-changed", this._onEvidenceItems);
    }
    if (this._onPublishIncomplete) {
      document.removeEventListener("peart-publish-incomplete", this._onPublishIncomplete);
    }
  }

  /** Reloads when findingId changes to a different, non-empty id on an already-connected instance
   * (task FINDINGS-REDESIGN): findings-list.js's own master-detail host reuses one
   * <peart-finding-editor> across selection changes rather than mounting a fresh one per finding,
   * and connectedCallback's own _load() call only ever fires once per instance, which would
   * otherwise leave this element showing whichever finding it first loaded forever.
   *
   * The host is required to have resolved any edit in progress (stopEditing(), releasing the lock)
   * before it ever changes finding-id -- see that method's own doc comment. This does not assume it
   * went through: _editing is forced off, the renewal timer stopped, and the lock released if this
   * element is still holding one, which happens when the release stopEditing tried failed. An id
   * change is not a save, so any draft still sitting in _form is dropped, never persisted from here.
   *
   * The release is fired and not awaited (task LOCK-LEFT-BEHIND-ON-SWITCH). Making the switch wait on
   * a request whose failure the TTL already covers would trade a rare stuck lock for a screen that
   * stalls whenever the network does. The finding being released is _loadedFindingId: findingId is
   * already the new one by the time this runs. */
  willUpdate(changed) {
    if (!changed.has("findingId")) return;
    if (!this.findingId || this.findingId === this._loadedFindingId) return;
    this._stopRenewal();
    this._editing = false;
    this._lockConflict = null;
    if (this._lockHeld) {
      const left = this._loadedFindingId;
      this._lockHeld = false;
      api.releaseOwnFindingLock(left).catch(() => {
        // Nothing to do here that the TTL does not already do: the switch must not depend on it.
      });
    }
    // Emptied here, where a change of subject is known, and not inside the two loaders: they run on the
    // new finding's announce, which only comes after its links are read, and until then the card would
    // keep drawing the finding just left. The keys go too, so that returning to that finding before its
    // announce arrived is not deduplicated into an empty card. A link change on the same finding never
    // passes through here, so its card stays filled until the new answer replaces it.
    // The open reference tabs go with the finding they belong to: the next finding's own techniques
    // have nothing to do with them (task COMPOSE-TAB-KEEPS-ITS-PLACE). This is where that happens now
    // -- _onLinksChanged used to do it as a side effect of clearing on every announce.
    this._activeTabs = new Map();
    this._mappingEntries = [];
    this._mappingExclusions = [];
    this._mappingEntriesKey = "";
    this._complianceControls = [];
    this._complianceOverrides = [];
    this._complianceKey = "";
    this._load();
  }

  updated() {
    applyRememberedHeights(this);
    // Task EDITOR-ADJUST-4: the drawer that hosts this element renders the footer actions
    // (renderFooterActions, below) into its own real .peart-drawer-foot, outside the scrolling
    // body -- see finding-drawer.js's own doc comment for why. Lit has no cross-element reactivity,
    // so the host has no other way to know this element's own saving/editing/dirty state just
    // changed and its footer needs to catch up; this fires after every render, which is cheap and
    // correct even though most of them do not actually change what the footer shows.
    this.dispatchEvent(new CustomEvent("peart-finding-panel-changed", { bubbles: true, composed: true }));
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
      annotator.collapsed = false;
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

  async _load() {
    if (!this.findingId) {
      this._status = "error";
      this._errorMessage = this.t("findingEditor.noneSelected");
      return;
    }
    // Taken before anything is awaited and compared after every one of them: willUpdate changes
    // findingId and calls this again, so a response that resolves after that switch describes a
    // finding the element is no longer showing. Writing it would put finding A's content on screen
    // under finding B's id, and _save sends this.findingId with a body built from _finding, so the
    // next save would write A's text into B.
    const seq = ++this._loadSeq;
    this._loadedFindingId = this.findingId;
    this._status = "loading";
    try {
      const finding = await api.getFinding(this.findingId);
      if (seq !== this._loadSeq) return;
      this._finding = finding;
      this._curatedMappings = finding.mappings ?? [];
      this._status = "ready";
    } catch (err) {
      if (seq !== this._loadSeq) return;
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("findingEditor.loadError"));
      return;
    }
    this._originTestCase = null;
    if (this._finding.origin_test_case_id) {
      await this._resolveOriginTestCase(this._finding.engagement_id, this._finding.origin_test_case_id);
    }
    // Not loaded here. The controls derive from the CWEs of the finding's classification, which
    // depends on its links, and the links are not known yet at this point -- _onLinksChanged is what
    // has them, always fires, and is where this is read. Loading here as well meant reading once
    // against an empty link list and again against the real one.
    // Checked again here, not only above: _resolveOriginTestCase awaits, and _startEditing acquires
    // a lock and seeds the form from _finding, which a superseded load must never do.
    if (seq !== this._loadSeq) return;
    if (this.autoEdit && !this._autoEditDone) {
      this._autoEditDone = true;
      await this._startEditing();
    }
  }

  /**
   * The live text of every linked technique that is not the primary one -- the primary one's text is
   * not shown as a reference because it is already the finding's own content, which is exactly what
   * the editable tab holds.
   *
   * peart-finding-techniques owns the links now (task EDITOR-REDESIGN) and announces them whenever
   * they change; this element keeps them only for the composition tabs, which show what each linked
   * technique currently says beside what the pentester wrote.
   * @param {CustomEvent<{links: import("../api.js").FindingTechnique[]}>} event
   */
  async _onLinksChanged(event) {
    this._links = event.detail?.links ?? [];
    // The open tabs are deliberately not touched here: an announce is not a change, and the techniques
    // element announces more than once per finding. A selection whose technique is no longer linked
    // needs no pruning either -- _activeTabIndex resolves it to the finding's own content, one rule in
    // one place, and a technique linked again finds its tab where it was left.
    await Promise.all([
      ...this._links.slice(1).map((link) => this._loadReference(link)),
      // One request for the whole card, whatever the finding links: the server answers the union.
      // This used to be one catalogue read per technique, assembled here -- three requests to open a
      // finding covering two techniques, and the shape that let a per-technique cache leak another
      // finding's chips into this one.
      this._loadMappingEntries(),
      // A linked technique's own CWEs feed DeriveNISTControls (task COMPLIANCE-OVERRIDE-CHECKPOINT):
      // linking or unlinking a technique can change what the crosswalk derives, so the composed view
      // is re-read here too, the same live-refresh treatment the mappings chips already get above.
      this._loadComplianceControls(),
    ]);
  }

  /** GET .../compliance-controls, for the Mappings card's own compliance section. Silent on
   * failure: a finding with no compliance data yet is not an error, and this runs on every load and
   * every link change, so a transient failure here should not block the rest of the editor. */
  async _loadComplianceControls(force = false) {
    if (!this.findingId) {
      this._complianceKey = "";
      return;
    }
    // The answer depends on the finding's whole classification: store's own findingCWEs reads the
    // union -- the linked techniques' CWEs plus the pentester's curated ones, minus the exclusions --
    // and the compliance overrides compose on top of that. The key covers only the links, because
    // links are what arrive by announce, and an announce is the one caller that repeats itself. The
    // other inputs change only through this element's own writes, and each of those forces the read
    // (_reloadClassification, _onUndoComplianceOverride) or takes the view from its own response.
    //
    // The key exists because peart-finding-techniques announces once per mount and the editor mounts
    // it twice, once per render template; without it, opening a finding read this four times, which
    // is the measurement this task came from.
    const key = `${this.findingId}|${this._links.map((l) => `${l.technique_id}:${l.methodology_step_id}`).join(",")}`;
    if (!force && key === this._complianceKey) return;
    this._complianceKey = key;
    try {
      const result = await api.getFindingComplianceControls(this.findingId);
      // Superseded while in flight -- by a switch to another finding, or by a later link change -- so
      // this answer describes something no longer on screen.
      if (key !== this._complianceKey) return;
      this._complianceControls = result.controls ?? [];
      this._complianceOverrides = result.overrides ?? [];
    } catch {
      if (key !== this._complianceKey) return;
      this._complianceControls = [];
      this._complianceOverrides = [];
      // Cleared so the next announce retries rather than being deduplicated against a read that
      // produced nothing.
      this._complianceKey = "";
    }
  }

  /** @param {string} field @param {string} value */
  _onComplianceField(field, value) {
    this._complianceForm = { ...this._complianceForm, [field]: value };
  }

  _onComplianceCancel() {
    this._complianceForm = { control: "", relation: "mitigates", confidence: "high", condition: "" };
    this._complianceError = "";
  }

  /** @param {{control_id: string, relation: string, confidence: string, condition: string}} control */
  _onComplianceEdit(control) {
    this._complianceForm = {
      control: control.control_id, relation: control.relation,
      confidence: control.confidence, condition: control.condition,
    };
    this._complianceError = "";
  }

  /** Saves the compliance form: op is inferred, never chosen by the specialist directly -- refine
   * when the control id already appears in the composed view (whether curated already or still
   * purely derived), add otherwise. ComposeControls (internal/compliance/override.go) treats both
   * identically; the distinction only matters for the audit trail migrations/0022 keeps. */
  async _onComplianceSubmit() {
    if (!this.findingId || !this._complianceForm.control) return;
    const alreadyComposed = this._complianceControls.some((c) => c.control_id === this._complianceForm.control);
    const op = alreadyComposed ? "refine" : "add";
    this._complianceError = "";
    try {
      const result = await api.upsertComplianceOverride(this.findingId, {
        framework: "NIST-800-53", control: this._complianceForm.control, op,
        relation: this._complianceForm.relation, confidence: this._complianceForm.confidence,
        condition: this._complianceForm.confidence === "conditional" ? this._complianceForm.condition : "",
      });
      this._complianceControls = result.controls ?? [];
      this._complianceOverrides = result.overrides ?? [];
      this._onComplianceCancel();
    } catch (err) {
      this._complianceError = api.apiErrorMessage(err, this.t("compliance.formError"));
    }
  }

  /** @param {string} controlId */
  async _onRemoveDerivedComplianceControl(controlId) {
    if (!this.findingId) return;
    this._complianceError = "";
    try {
      const result = await api.upsertComplianceOverride(this.findingId, {
        framework: "NIST-800-53", control: controlId, op: "remove",
      });
      this._complianceControls = result.controls ?? [];
      this._complianceOverrides = result.overrides ?? [];
    } catch (err) {
      this._complianceError = api.apiErrorMessage(err, this.t("compliance.removeError"));
    }
  }

  /** @param {string} overrideId */
  async _onUndoComplianceOverride(overrideId) {
    if (!this.findingId) return;
    this._complianceError = "";
    try {
      await api.removeComplianceOverride(this.findingId, overrideId);
      // Forced: the links did not change, so the key would refuse a read the write above just made
      // necessary. The two upsert paths need no equivalent -- they take the composed view straight
      // out of their own response.
      await this._loadComplianceControls(true);
    } catch (err) {
      this._complianceError = api.apiErrorMessage(err, this.t("compliance.removeError"));
    }
  }

  /** The whole card, in one read, for whatever this finding links right now.
   *
   * It replaces a Map of technique id -> that technique's own mappings, filled one catalogue read at
   * a time and flattened for display. That arrangement carried two defects at once: it cost a request
   * per linked technique, and because the Map was never scoped to a finding, the card showed the
   * union of every finding visited since the page loaded. Both are gone with the list itself -- there
   * is nothing per technique left to accumulate, and the list is replaced wholesale per finding, the
   * contract finding-create.js always had.
   *
   * Called from _onLinksChanged, which fires once per finding load and again on every link change, so
   * linking or unlinking a technique with the editor open still updates the chips immediately.
   * @param {boolean} force read even when the links did not change, after a write to the other inputs */
  async _loadMappingEntries(force = false) {
    if (!this.findingId) {
      this._mappingEntries = [];
      this._mappingExclusions = [];
      this._mappingEntriesKey = "";
      return;
    }
    // peart-finding-techniques announces more than once per finding -- twice on a mount, and it is
    // mounted again when the editor switches from the read-only template to the editing one -- so the
    // answer is keyed by what it would depend on and asked for only when that changes. Without this
    // the single request per card became four identical ones.
    const key = `${this.findingId}|${this._links.map((l) => `${l.technique_id}:${l.methodology_step_id}`).join(",")}`;
    if (!force && key === this._mappingEntriesKey) return;
    this._mappingEntriesKey = key;
    try {
      const answer = await api.listFindingMappings(this.findingId);
      // Superseded while in flight, as in _loadComplianceControls: an answer for a finding already
      // left must not land on the one now open.
      if (key !== this._mappingEntriesKey) return;
      this._mappingEntries = answer.entries ?? [];
      this._mappingExclusions = answer.excluded ?? [];
    } catch {
      if (key !== this._mappingEntriesKey) return;
      // The card goes empty rather than the editor breaking: mappings are context beside a finding
      // being written, and a finding has to stay writable when they cannot be read. Same behaviour
      // this had when it read the catalogue itself. The key is cleared so the next announce retries
      // rather than being deduplicated against a load that produced nothing.
      this._mappingEntries = [];
      this._mappingExclusions = [];
      this._mappingEntriesKey = "";
    }
  }

  /** Re-reads both halves of the card after a write to the finding's curated mappings or its
   * exclusions. Both, because compliance is derived from the same classification the chips show:
   * re-reading only the chips is how excluding a CWE left the control it derived on screen. Forced,
   * because neither write touches the links the two keys are made of. */
  async _reloadClassification() {
    await Promise.all([this._loadMappingEntries(true), this._loadComplianceControls(true)]);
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
   * Copies one reference field into the editable one. This is the only thing on this screen that
   * writes content from a technique into the finding, and it happens because someone pressed a
   * button that says so -- composing from several techniques is the whole point of the tabs, and it
   * is done deliberately, field by field, not by a merge nobody asked for.
   * @param {string} key @param {string} value
   */
  _copyToPrimary(key, value) {
    this._setField(key, value);
    this._selectTab(key, "");
  }

  /** Selects which tab key's own field shows: a technique's id for its reference, or "" for the
   * finding's own content, which is the first tab.
   * @param {string} key @param {string} techniqueID */
  _selectTab(key, techniqueID) {
    this._activeTabs = new Map([...this._activeTabs, [key, techniqueID]]);
  }

  /** Where the selection of key's own field sits in the current list: the position of the selected
   * technique, or 0 -- the finding's own content -- when nothing is selected or the selected technique
   * is not linked any more. Resolved at render, never stored, so a list rebuilt around the same
   * techniques leaves every open tab where it was.
   * @param {string} key @returns {number} */
  _activeTabIndex(key) {
    const techniqueID = this._activeTabs.get(key);
    if (!techniqueID) return 0;
    const index = this._links.findIndex((link) => link.technique_id === techniqueID);
    return index === -1 ? 0 : index;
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
  /** The tab strip alone: it lives on the field's own label row now (task EDITOR-REDESIGN), beside
   * the label rather than above the control.
   * @param {string} key @param {number} active */
  _renderComposeTabs(key, active) {
    return html`
      <div
        class="peart-compose-tabs" role="tablist" aria-label=${this.t("findingEditor.composeTabsLabel")}
        @keydown=${(/** @type {KeyboardEvent} */ e) => this._onTabKeydown(e, key, active)}
      >
        ${this._links.map(
          (link, i) => html`
            <button
              type="button" role="tab" id=${`compose-${this.findingId}-${key}-${i}`}
              aria-controls=${`compose-panel-${this.findingId}-${key}-${i}`}
              aria-selected=${i === active ? "true" : "false"} tabindex=${i === active ? "0" : "-1"}
              class="peart-compose-tab ${i === active ? "peart-compose-tab--active" : ""}"
              @click=${() => this._selectTab(key, i === 0 ? "" : link.technique_id)}
            >
              <span class="peart-compose-tab-dot" aria-hidden="true"></span>
              ${i === 0
                ? this.t("findingEditor.yourVersion")
                : html`${this.t("findingEditor.referenceTabPrefix")} ${link.technique_external_id}`}
            </button>
          `,
        )}
      </div>
    `;
  }

  /** The panel the active tab shows: the editable control on the first tab, a read-only reference on
   * every other. Only the active one is in the DOM, which is what keeps a field with five tabs the
   * height of a field with none.
   * @param {string} key @param {number} active @param {unknown} control */
  _renderComposePanel(key, active, control) {
    return html`
      ${this._links.map((link, i) =>
        i === active
          ? html`
              <div
                role="tabpanel" id=${`compose-panel-${this.findingId}-${key}-${i}`}
                aria-labelledby=${`compose-${this.findingId}-${key}-${i}`} class="peart-compose-panel"
              >
                ${i === 0 ? control : this._renderReferencePanel(key, link)}
              </div>
            `
          : "",
      )}
    `;
  }

  /** @param {KeyboardEvent} e @param {string} key @param {number} active */
  _onTabKeydown(e, key, active) {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    e.preventDefault();
    const next = e.key === "ArrowRight"
      ? (active + 1) % this._links.length
      : (active - 1 + this._links.length) % this._links.length;
    this._selectTab(key, next === 0 ? "" : this._links[next].technique_id);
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
  /** The section is peart-finding-techniques since task EDITOR-REDESIGN: one element, mounted here
   * and by the creation form, so the same finding shows the same links wherever it is being worked
   * on. This element only listens, for its own tabs. */
  _renderTechniquesSection() {
    const engagementId = /** @type {import("../api.js").Finding} */ (this._finding)?.engagement_id ?? "";
    return html`
      <peart-finding-techniques
        finding-id=${this.findingId} engagement-id=${engagementId}
        @peart-finding-techniques-changed=${this._onLinksChanged}
      ></peart-finding-techniques>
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
    // Refused while the host is leaving this finding: the button is disabled for that whole window
    // (renderFooterActions), and this is the same refusal for whatever reaches the method anyway --
    // a click already in flight, a keyboard activation, a caller of this element's own API.
    if (this._leaving) return;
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
    this._lockHeld = true;
    this._form = this._formFromFinding();
    this._savedForm = { ...this._form };
    this._extraFieldsOrder = this._computeExtraFieldsOrder();
    this._editing = true;
    this._showExtraFields = false;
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
    // Every exit from edit mode funnels through here: pagehide, disconnectedCallback, switching to
    // another finding (willUpdate), a lock lost on renewal, and stopEditing. Stopping the autosave
    // from this one place is what makes "no edit mode, no autosave" true without six callers having
    // to remember it, and _autosave guards on _editing as well so a timer that was already queued
    // when the mode ended writes nothing either.
    this._stopAutosave();
  }

  /** Arms the two timers after a change to the draft. Called from the two places that write _form
   * while editing, _setField and _setCvssMetric, and from _autosave itself when a write lands and
   * the draft moved on while it was in flight. A no-op outside edit mode, so neither of the two
   * callers has to ask. */
  _scheduleAutosave() {
    if (!this._editing) return;
    if (this._autosaveTimer) clearTimeout(this._autosaveTimer);
    this._autosaveTimer = setTimeout(() => this._autosave(), AUTOSAVE_DEBOUNCE_MS);
    if (!this._autosaveCeiling) {
      this._autosaveCeiling = setTimeout(() => this._autosave(), AUTOSAVE_CEILING_MS);
    }
  }

  _stopAutosave() {
    if (this._autosaveTimer) clearTimeout(this._autosaveTimer);
    if (this._autosaveCeiling) clearTimeout(this._autosaveCeiling);
    this._autosaveTimer = null;
    this._autosaveCeiling = null;
  }

  /** The periodic write itself, through the same _save() the three deliberate gestures already
   * call: no route of its own, no field of its own, and no part in publication, which stays the
   * separate and explicit act it was.
   *
   * Three refusals, in order, and each one is a line of the contract. Nothing is written outside
   * edit mode, nor when the draft matches what the server already has -- the second is what keeps a
   * ceiling armed before a manual Salvar from writing the same thing twice. A trigger that arrives
   * while a write is in flight waits for the next pause instead of queueing a second one, so there
   * is never more than one in the air.
   *
   * A failed write does not retry on a timer. Retrying would rewrite the same error over the screen
   * every few seconds while the pentester is still typing, and the next keystroke reschedules
   * anyway, so nothing is given up for good. The draft is never discarded on failure: _save already
   * leaves _form alone. */
  async _autosave() {
    this._stopAutosave();
    if (!this._editing || !this._isDirty) return;
    if (this._saving) {
      this._scheduleAutosave();
      return;
    }
    await this._save();
    if (!this._editing || this._saveError) return;
    if (this._isDirty) this._scheduleAutosave();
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
    this._scheduleAutosave();
  }

  /** A plain flip (task EDITOR-ADJUST-6): unlike the old two-tier toggles, the group this gates is
   * by construction all-empty (a field with content never depends on this flag to begin with, see
   * _extraFieldsState), so there is no content-driven default left to fall back to on close. */
  _toggleExtraFields() {
    this._showExtraFields = !this._showExtraFields;
  }

  get _cvssVectorParses() {
    return parseCvssV31Vector(/** @type {string} */ (this._form.cvss_vector ?? "")) !== null;
  }

  /** The single source of truth the CVSS dialog, the cvss_score readonly check, and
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
    this._deriveSeverityFromCvss(score);
    this._scheduleAutosave();
  }

  /**
   * Editing the CVSS now moves the severity with it (task EDITOR-ADJUST-3), reported directly: "ao
   * alterar o código CVSS a severidade e a cor não acompanham". A score is a severity rating; a
   * screen where the two disagree because one was edited and the other was not is the screen lying.
   *
   * This element used to refuse this on purpose -- a stored severity is somebody's real decision, and
   * overwriting it silently is a genuine footgun -- so the refusal moved rather than disappeared:
   * nothing derives unless the pentester edits the CVSS itself. Opening a finding never touches its
   * severity, and a severity picked by hand stays picked until the CVSS is edited again, which is the
   * one gesture that says "the score decides".
   *
   * Goes through _setField, so the remediation window follows the new severity exactly as it does for
   * a pill click -- see DEFAULT_REMEDIATION_DUE_DAYS for why a stale window is never kept.
   * @param {number|null} score
   */
  _deriveSeverityFromCvss(score) {
    if (score === null) return;
    this._setField("severity", severityFromCvssScore(score));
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

  /** Opens the severity-adjustment dialog (task SEVERITY-ADJUSTMENT), the same summary/dialog split
   * _openCvssDialog already uses. The draft is seeded from this._finding, the last value the server
   * actually confirmed -- not this._form, which _setField never touches for this pair, since Save
   * has no path to them at all (store.SetSeverityAdjustment's own doc comment: "a client negotiation
   * outcome the pentester authors directly, not a working-copy edit"). */
  _openAdjustmentDialog() {
    const f = /** @type {import("../api.js").Finding} */ (this._finding);
    this._adjustmentDraftSeverity = f.severity_adjusted ?? "";
    this._adjustmentDraftReason = f.severity_adjust_reason ?? "";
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

  /** PUT /findings/{id}/severity-adjustment, same route store.SetSeverityAdjustment's own doc
   * comment describes: its own action, not a PATCH field, so this never touches _form or _isDirty --
   * saving (or clearing) an adjustment does not make the rest of the finding's own draft dirty, and
   * is never rolled back by Discard. The response is the full, current Finding, so this._finding is
   * simply replaced by it rather than hand-merged. */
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
      this._finding = await api.setSeverityAdjustment(this.findingId, {
        severity_adjusted: /** @type {import("../api.js").Severity} */ (this._adjustmentDraftSeverity),
        reason: this._adjustmentDraftReason.trim(),
      });
      this._closeAdjustmentDialog();
    } catch (err) {
      this._adjustmentError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._adjustmentSaving = false;
    }
  }

  /** DELETE /findings/{id}/severity-adjustment. Unlike _saveAdjustment, the route answers 204 with
   * no body, so the three columns it clears are set here directly rather than read back off a
   * response -- store.ClearSeverityAdjustment's own doc comment names exactly this result. */
  async _clearAdjustment() {
    this._adjustmentSaving = true;
    this._adjustmentError = "";
    try {
      await api.removeSeverityAdjustment(this.findingId);
      const f = /** @type {import("../api.js").Finding} */ (this._finding);
      this._finding = { ...f, severity_adjusted: null, severity_adjust_reason: "" };
      this._closeAdjustmentDialog();
    } catch (err) {
      this._adjustmentError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._adjustmentSaving = false;
    }
  }

  /** @param {string} key */
  _fieldError(key) {
    const found = this._saveFieldErrors.find((e) => e.field === key);
    return found ? found.message ?? "" : "";
  }

  get _isDirty() {
    return JSON.stringify(this._form) !== JSON.stringify(this._savedForm);
  }

  /** Public alias of _isDirty (task FINDINGS-REDESIGN): findings-list.js's own master-detail host
   * reads this before switching the docked finding, to decide whether stopEditing() even has
   * anything to save or discard. */
  get isDirty() {
    return this._isDirty;
  }

  /** Public alias of _editing: whether this element currently holds the edit lock and shows the
   * editable form, the thing a host needs to know before it may switch which finding is docked --
   * a read-only view has nothing to save and no lock to release. */
  get isEditing() {
    return this._editing;
  }

  /** Public, read-only access to the last-loaded/last-saved finding (task FINDINGS-REDESIGN): a
   * host that just called stopEditing() successfully can read the fields its own list row shows
   * (title, severity, publication_state, updated_at) straight from here to patch that row in place,
   * the same "no reason to reload the whole list for one row" reasoning _onPublished already uses
   * for a publish. null before the first load resolves. */
  get finding() {
    return this._finding;
  }

  /** Saves the current draft if there are unsaved changes, otherwise does nothing. For a host that
   * needs the server to have the latest content before acting on it -- findings-list.js's own
   * Publish button flushing pending edits before it validates (task FINDINGS-REDESIGN) -- never for
   * this element's own UI, whose Save button and Ctrl/Cmd+Enter both call _save() directly so a
   * pentester who wants to force a round trip on unchanged content still can. Does not stop editing
   * or release the lock either way; stopEditing() below is for that.
   *
   * Resolves with nothing when there was nothing to save or the save went through, and rejects when a
   * save was attempted and failed -- the one contract evidence-annotator.js's and finding-create.js's
   * own saveIfDirty already had (task HYGIENE-2). _saveError carries the message exactly as after a
   * direct _save(), and the rejection carries the same text. This used to resolve false instead, and
   * a caller that forgot to read the boolean carried on over unsaved work in silence; a caller that
   * forgets a rejection stops, with an unhandledrejection to say where.
   * @returns {Promise<void>} */
  async saveIfDirty() {
    if (!this._isDirty) return;
    await this._save();
    if (this._saveError) throw new Error(this._saveError);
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
   * whatever the server rejected instead of losing it a second, more silent way.
   *
   * Public (task FINDINGS-REDESIGN): findings-list.js's own master-detail host calls this before
   * docking a different finding, or before closing/collapsing the detail pane, so a lock this
   * element acquired never outlives the finding it was acquired for -- the same "Concluir edição"
   * sequence, just triggered by navigation instead of a click. `discard: true` is the one path this
   * class has never had before: the host already asked the pentester (a confirm dialog it owns, not
   * this element's concern) and they chose to throw the draft away rather than save it, so the save
   * step is skipped outright and whatever is in _form is simply never persisted -- _editing turning
   * off is what makes the read-only view stop reading it, and the next _startEditing() rebuilds
   * _form fresh from the server's own row regardless, so nothing here needs to reset it by hand.
   * @param {{discard?: boolean}} [options]
   * @returns {Promise<boolean>} true once editing has stopped and the lock is released (or was
   *   never held); false only when discard is not set and a save was attempted and failed --
   *   editing stays on, the lock stays held, and the caller must not proceed with whatever it meant
   *   to do next. */
  async stopEditing({ discard = false } = {}) {
    if (!discard && this._isDirty) {
      await this._save();
      if (this._saveError) return false;
    }
    this._stopRenewal();
    this._editing = false;
    // Set for the whole resolution, which the host awaits before it changes finding-id: while it runs,
    // this finding is still on screen with its own Editar button, and a click there used to take a
    // lock nothing would release (task LOCK-LEFT-BEHIND-ON-SWITCH).
    this._leaving = true;
    try {
      // Own-lock release, like every other one this element makes: leaving edit mode is this editor
      // letting go of what it holds, never a decision to take a lock from someone else. Through the
      // forcing route, an admin whose lock had expired and been picked up would release the colleague's
      // (task LOCK-RELEASED-ON-LEAVE).
      await api.releaseOwnFindingLock(this.findingId);
      this._lockHeld = false;
    } catch {
      // Best effort: an unreleased lock still expires on its own (findingLockTTL), which
      // docs/ux-flows.md section 5 already accepts as the fallback for an abandoned session.
      // _lockHeld is deliberately left standing, so willUpdate tries once more when the id changes.
    } finally {
      this._leaving = false;
    }
    this._finding = await api.getFinding(this.findingId).catch(() => this._finding);
    return true;
  }

  // DELETE /findings/{id} (task 14.9) already refuses a published finding with a clear 422; this
  // button is only offered for a draft one (see _renderReadOnly's own guard), so that refusal
  // should never actually fire from here -- it stays server side as the real guarantee regardless.
  /** Navigating to /findings.html on a successful delete makes sense for finding.html, the only
   * caller this ever had until task FINDINGS-REDESIGN: that page is about one finding and nothing
   * else, so once it is gone there is nothing left on screen to show. It is the wrong move once
   * findings-list.js docks this element instead of opening it as a separate page (task
   * FINDINGS-REDESIGN) -- that page already IS /findings.html, and navigating to the URL it is
   * already on would hard-reload the whole master-detail screen, losing scroll position and list
   * state for no reason a page that never left needs. peart-finding-deleted is a cancelable event
   * (the same "dispatch, then check what dispatchEvent returned" contract native events like submit
   * already use) for exactly that fork: findings-list.js's own listener calls preventDefault() and
   * clears its own selection and reloads its own list in place instead; finding.html adds no
   * listener at all, so its own behavior -- navigate away -- is unchanged, by default, not by
   * special-casing either caller here. */
  async _delete() {
    if (!window.confirm(this.t("findingEditor.deleteConfirm"))) return;
    this._deleting = true;
    this._deleteError = "";
    const engagementId = this._finding.engagement_id;
    try {
      await api.deleteFinding(this.findingId);
      const event = new CustomEvent("peart-finding-deleted", {
        bubbles: true, composed: true, cancelable: true, detail: { findingId: this.findingId, engagementId },
      });
      if (this.dispatchEvent(event)) {
        window.location.href = `/findings.html?engagement=${encodeURIComponent(engagementId)}`;
      }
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
        ${f.client_fix_declaration
          ? html`<span class="peart-client-declaration-chip">
              ${this.t("findingDetail.clientDeclarationHeading")}:
              ${clientFixStateLabels()[f.client_fix_declaration.state] ?? f.client_fix_declaration.state}
            </span>`
          : ""}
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
      <!-- The client's own words, read without hovering anything: this is the first field on this
           surface written by somebody outside the consultancy, and what it establishes is the
           precedent the next such field (a client comment, a retest request) should follow. Plain
           text, bound as text -- never marked up, never through unsafeHTML, and never Markdown,
           restricted or otherwise: the formatting gained on a remediation note is small and the
           price is a renderer over third-party input on the screen of the person working. The proof
           that it holds is a browser test reading testdata/payloads/payloads.yaml, the same corpus
           the content package and the three report writers already answer to, so the whole system
           keeps one idea of what hostile input is. It lived in a title attribute until task
           THE-CLIENTS-NOTE-IS-READ-AS-TEXT-AND-READABLE, which is to say it was information that
           only existed while a cursor rested on it, for a reader deciding whether to retest. -->
      ${f.client_fix_declaration?.note
        ? html`<div class="peart-client-declaration-note">
            <span class="peart-client-declaration-note-label">
              ${this.t("findingEditor.clientNoteLabel")}
            </span>
            <span class="peart-client-declaration-note-text"
              >${f.client_fix_declaration.note}</span
            >
          </div>`
        : ""}
    `;
  }

  _renderReadOnly() {
    const f = this._finding;
    return html`
      <div class="peart-finding-header">
        <div class="peart-finding-title-row">
          <span class="peart-finding-id-chip">${f.display_id}</span>
          <h2>${f.title}</h2>
        </div>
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
  /**
   * The editable form, laid out as mockups/peart-finding-editor.html draws it (task
   * EDITOR-REDESIGN): the finding's own identity, the techniques it covers, and the four fields that
   * carry the report, down the main column; everything that is a property rather than prose -- its
   * severity, its disposition, the live mappings of its techniques, its evidence -- in a rail beside
   * them; and the actions in a footer that stays put while the body scrolls.
   *
   * Nothing here changed what a control does. The severity select is the same select, the CVSS
   * button opens the same dialog, Save saves the same way: this is where they sit, not what they are.
   */
  _renderEditor() {
    const fields = fieldLabels();
    return html`
      <!-- No heading here while editing (task EDITOR-RAIL-UNIFY): the editable title below is the
           finding's own name, and printing it again above the field that holds it was the same
           sentence twice. The read-only view keeps its heading, where it is the only title there is.
           The display_id moved to a chip beside the input, as the mockup draws it. -->
      <div class="peart-finding-header">
        ${this._renderMeta({
          severity: /** @type {string} */ (this._form.severity), severityAdjusted: null,
          cls: /** @type {string} */ (this._form.class),
          remediationDueDays: /** @type {number|string|null} */ (this._form.remediation_due_days),
        })}
        <span class="peart-finding-dirty-indicator">${this._isDirty ? this.t("findingEditor.dirty") : this.t("findingEditor.clean")}</span>
      </div>

      ${this._saveError ? html`<p class="peart-finding-lock-conflict">${this._saveError}</p>` : ""}
      ${this._deleteError ? html`<p class="peart-finding-lock-conflict">${this._deleteError}</p>` : ""}

      <form
        class="peart-finding-form peart-finding-grid"
        @submit=${(/** @type {Event} */ e) => e.preventDefault()}
        @keydown=${this._onEditorKeydown}
      >
        <div class="peart-finding-main peart-primary-fields-flex">
          <!-- Techniques, then the title on its own full-width line below it (task EDITOR-ADJUST-6,
               reported directly against EDITOR-ADJUST's own side-by-side row): what this finding
               covers is read before it is named, and the title no longer competes with the technique
               picker for half a row's width. -->
          <div class="peart-finding-top">
            ${this._renderTechniquesSection()}
            ${this._renderField("title", fields.title, this._renderTitleControl(), "peart-finding-field-title")}
          </div>
          ${this._renderField("technical_description", fields.technical_description,
            this._renderTextareaControl("technical_description"))}
          ${this._renderField("executive_summary", fields.executive_summary,
            this._renderTextareaControl("executive_summary"))}
          ${this._renderField("risk", fields.risk, this._renderTextareaControl("risk"))}
          ${this._renderField("recommendation", fields.recommendation,
            this._renderTextareaControl("recommendation"))}
          <!-- references_note stays always-visible rather than moving into the extras with the rest:
               that was reported and settled before this task, and finding-create.js keeps it visible
               too, so hiding it here would have split the two surfaces again. -->
          ${this._renderField("references_note", fields.references_note,
            this._renderTextareaControl("references_note"))}
          ${this._renderExtraFieldsToggleButton()}
          ${this._renderExtraFieldsContent(fields)}
        </div>
        ${this._renderRail(fields)}
      </form>
    `;
  }

  /**
   * The footer actions, for peart-finding-drawer's own real .peart-drawer-foot rather than a
   * position: sticky bar inside the scrolling body (task EDITOR-ADJUST-4). Public because the
   * drawer that hosts this element is the one that renders it, reached from outside through
   * document order (finding-drawer.js's own querySelector), the same way it already reaches
   * peart-evidence-annotator; see this class's own updated() for how the host learns to re-render
   * it when the state read here changes. Everything the read-only view's and the editing view's own
   * former action bars had, branched exactly the same way _renderReadOnly/_renderEditor already did.
   *
   * Every handler here is an arrow function, never a bare method reference: lit-html's own event
   * binding invokes a plain function with `this` set to whichever element's render() call is what
   * actually commits the surrounding template to the DOM -- peart-finding-drawer's, once this
   * template is embedded into ITS OWN, not this element's. A bare `@click=${this._save}` would
   * therefore run with `this` pointing at the drawer, silently missing every property and method
   * `_save` needs, unlike a same-component render() where lit-html's host is already this element.
   * An arrow function is immune: it closes over `this` lexically, from where renderFooterActions
   * itself was called (panel.renderFooterActions(), finding-drawer.js), which is exactly the actor
   * this method already runs as. Found the hard way: every button here fired and did nothing.
   *
   * this._finding can still be null here: unlike render()'s own loading/error guard, the drawer
   * calls this independently of this element's own _status, and its first call can land before
   * _load's own fetch has resolved at all. Empty until _finding exists is the correct footer for
   * that moment -- there is nothing to act on yet -- not a crash reading .publication_state off
   * null, found the same way the binding bug above was.
   */
  renderFooterActions() {
    const f = this._finding;
    if (!f) return html``;
    if (!this._editing) {
      return html`
        <button
          type="button" class="peart-button peart-button--primary peart-finding-edit"
          ?disabled=${this._leaving}
          @click=${() => this._startEditing()}
        >
          ${this.t("common.edit")}
        </button>
        <button
          type="button" class="peart-button peart-button--secondary peart-library-item-add-button"
          @click=${() => this._openLibraryItemDialog()}
        >
          ${this.t("library.addFromFindingButton")}
        </button>
        ${f.publication_state === "draft"
          ? html`
              <button
                type="button" class="peart-button peart-button--danger peart-finding-delete"
                ?disabled=${this._deleting} @click=${() => this._delete()}
              >
                ${this.t("findingEditor.deleteButton")}
              </button>
            `
          : ""}
      `;
    }
    return html`
      <span class="peart-finding-actions-status">
        ${this._isDirty ? this.t("findingEditor.dirty") : this.t("findingEditor.clean")}
      </span>
      <button
        type="button" class="peart-button peart-button--secondary peart-library-item-add-button"
        @click=${() => this._openLibraryItemDialog()}
      >
        ${this.t("library.addFromFindingButton")}
      </button>
      ${f.publication_state === "draft"
        ? html`
            <button
              type="button" class="peart-button peart-button--danger peart-finding-delete"
              ?disabled=${this._deleting} @click=${() => this._delete()}
            >
              ${this.t("findingEditor.deleteButton")}
            </button>
          `
        : ""}
      <button
        type="button"
        class="peart-button peart-button--secondary peart-finding-stop-editing"
        ?disabled=${this._saving}
        @click=${() => this.stopEditing()}
      >
        ${this.t("findingEditor.finishEditing")}
      </button>
      <button
        type="button"
        class="peart-button peart-button--primary peart-finding-save"
        title="Ctrl+Enter"
        ?disabled=${this._saving}
        @click=${() => this._save()}
      >
        ${this._saving ? this.t("common.saving") : this.t("common.save")}
      </button>
    `;
  }

  /**
   * One content field: its label, whether it is required before this finding may be published, its
   * composition tabs when it has any, and the control itself.
   *
   * The tab strip sits on the label row rather than above the control, which is what the mockup
   * draws and what keeps a field with tabs the same height as one without. .peart-compose still
   * wraps the whole field, so a control can still find its own field with closest().
   *
   * @param {string} key @param {string} label @param {unknown} control @param {string} [extraClass]
   */
  _renderField(key, label, control, extraClass = "") {
    const tabbed = COMPOSABLE_FIELDS.has(key) && this._links.length >= 2;
    const active = this._activeTabIndex(key);
    const highlight = this._highlightFields.has(key) ? "peart-field--highlight" : "";
    return html`
      <div class="peart-finding-field peart-field ${extraClass} ${tabbed ? "peart-compose" : ""} ${highlight}">
        <div class="peart-finding-field-head">
          <h4><label for=${`field-${this.findingId}-${key}`}>${label}</label></h4>
          ${PUBLISH_REQUIRED_FIELDS.has(key)
            ? html`<span class="peart-finding-req">${this.t("findingEditor.requiredToPublish")}</span>`
            : ""}
          ${tabbed ? this._renderComposeTabs(key, active) : ""}
        </div>
        ${tabbed ? this._renderComposePanel(key, active, control) : control}
      </div>
    `;
  }

  /** The title is an input rather than a textarea, and the only field with a real required
   * attribute: the server refuses a finding without one at all, where the other three are refused
   * only at publication. */
  _renderTitleControl() {
    return html`
      <div class="peart-finding-title-row">
        <span class="peart-finding-id-chip">${this._finding.display_id}</span>
        <input
          id=${`field-${this.findingId}-title`}
          type="text" name="title" required
          .value=${this._form.title ?? ""}
          @input=${(/** @type {Event} */ e) =>
            this._setField("title", /** @type {HTMLInputElement} */ (e.target).value)}
        />
      </div>
    `;
  }

  /**
   * The rail: what this finding is, beside what it says. Severity and its CVSS, the disposition and
   * the windows around it, the live mappings of every technique it covers, and its evidence.
   *
   * Every control in here is the one that used to sit in the dense metadata row -- moved, not
   * rebuilt -- so what a test clicks and what the server receives are unchanged.
   * @param {Record<string, string>} fields
   */
  _renderRail(fields) {
    return html`
      <aside class="peart-finding-rail">
        ${renderSeverityCard({
          severity: /** @type {string} */ (this._form.severity),
          severityAdjusted: this._finding?.severity_adjusted,
          cvssScore: /** @type {number|string|null} */ (this._form.cvss_score),
          cvssVector: /** @type {string|null} */ (this._form.cvss_vector),
          isVulnerability: this._form.class === "vulnerability",
        }, {
          onSeverity: (value) => this._setField("severity", value),
          onOpenCvss: this._openCvssDialog,
          onOpenAdjustment: this._openAdjustmentDialog,
        })}
        ${this._form.class === "vulnerability" ? this._renderCvssDialog(fields) : ""}
        ${this._renderAdjustmentDialog()}
        ${renderDispositionCard({
          findingClass: /** @type {string} */ (this._form.class),
          remediationDueDays: /** @type {number|string|null} */ (this._form.remediation_due_days),
          publicationState: this._finding.publication_state,
          verificationStatus: this._finding.verification_status,
          dueDaysError: this._fieldError("remediation_due_days"),
        }, {
          onClass: (value) => this._setField("class", value),
          onRemediationDays: (value) => this._setField("remediation_due_days", value),
          dueDaysId: `field-${this.findingId}-remediation_due_days`,
          dueDaysErrorId: `field-error-${this.findingId}-remediation_due_days`,
        })}
        ${renderEvidenceCard({
          thumbs: this._evidenceItems
            .filter((item) => item.kind === "image")
            .map((item) => ({
              id: item.id, src: api.evidenceContentURL(item.id), alt: item.original_filename || item.kind,
            })),
          pasteBusy: this._evidencePasteUploading,
          pasteError: this._evidencePasteError,
        }, {
          onPaste: this._handleEvidencePaste,
          onChooseFile: this._openEvidenceFilePicker,
          onGoToEvidence: () => { this._findEvidenceAnnotator()?.reveal(); },
          fileInputId: "evidence-file-input",
          onFileChange: this._handleEvidenceFileChange,
          // The card's thumbnail is the pentester's nearest handle on a screenshot they just pasted;
          // before this it was inert, and reaching the same image meant walking down to the
          // annotator's own list.
          onOpenThumb: (evidenceId) => {
            const annotator = this._findEvidenceAnnotator();
            if (!annotator) return;
            annotator.collapsed = false;
            annotator.openEvidence(evidenceId);
          },
        })}
        <!-- task EDITOR-ADJUST-7: Evidência is active (the pentester pastes, attaches) while
             Mapeamentos is passive reference, so it now renders first, right after the disposition
             card -- reported directly. -->
        ${renderMappingsCard(
          {
            entries: this._mappingEntries,
            excluded: this._mappingExclusions,
            curationForm: this._mappingForm,
            curationError: this._mappingError,
            writing: this._mappingWriting,
            canCurate: true,
            compliance: {
              controls: this._complianceControls, overrides: this._complianceOverrides, form: this._complianceForm,
            },
          },
          {
            onCurationField: (field, value) => this._onMappingField(field, value),
            onAddMapping: () => this._onAddMapping(),
            onRemoveMapping: (taxonomy, code) => this._onRemoveMapping(taxonomy, code),
            onExcludeMapping: (taxonomy, code) => this._onExcludeMapping(taxonomy, code),
            onRestoreMapping: (taxonomy, code) => this._onRestoreMapping(taxonomy, code),
            compliance: {
              onField: (field, value) => this._onComplianceField(field, value),
              onSubmit: () => this._onComplianceSubmit(),
              onEdit: (control) => this._onComplianceEdit(control),
              onCancel: () => this._onComplianceCancel(),
              onRemoveDerived: (controlId) => this._onRemoveDerivedComplianceControl(controlId),
              onUndoOverride: (overrideId) => this._onUndoComplianceOverride(overrideId),
              error: this._complianceError,
            },
          },
        )}
      </aside>
    `;
  }

  /** Every mapping of every linked technique, flattened -- the rail's own card unions them by code.
   * @returns {import("../api.js").TechniqueMappingView[]} */
  /** Picking one of the CWE suggestions fills its title in, so classifying costs the pick and
   * nothing else. Only when the label is still empty: the suggestion helps whoever does not want to
   * type, and must not undo the wording of whoever did. Only on an exact code match, so half-typed
   * text never pulls a title in behind it.
   * @param {string} field @param {string} value */
  _onMappingField(field, value) {
    const next = { ...this._mappingForm, [field]: value };
    if (field === "code" && next.taxonomy === "cwe" && next.label.trim() === "") {
      const suggestion = CWE_SUGGESTIONS.find((candidate) => candidate.code === value);
      if (suggestion) next.label = suggestion.title;
    }
    this._mappingForm = next;
  }

  /** Adds one mapping of the finding's own. The route is a PUT that replaces the whole set, so what
   * goes up is the curated list plus this entry -- and never the inherited ones. Sending an
   * inherited mapping would turn it into a row on the finding, and the next correction to the
   * catalogue would stop reaching this finding at all, which is exactly what publishing the union
   * (internal/store's own unionFindingMappings) exists to avoid.
   *
   * An empty code is refused here rather than sent: the server refuses it too, but a round trip to
   * be told what the form already knows is a worse answer than the field error the rest of this
   * editor gives. */
  async _onAddMapping() {
    if (!this.findingId) return;
    const code = this._mappingForm.code.trim();
    if (code === "") {
      this._mappingError = this.t("findingMappings.codeRequired");
      return;
    }
    this._mappingError = "";
    const next = [
      ...this._curatedMappings,
      { taxonomy: this._mappingForm.taxonomy, code, label: this._mappingForm.label.trim() },
    ];
    try {
      this._curatedMappings = await api.replaceFindingMappings(this.findingId, next);
      this._mappingForm = { taxonomy: this._mappingForm.taxonomy, code: "", label: "" };
      // The card draws the union, and the write above changed one half of it: the server is the only
      // place that knows what the two make together, including whether this code was already
      // inherited and so replaces an inherited chip rather than adding one.
      await this._reloadClassification();
    } catch (err) {
      this._mappingError = api.apiErrorMessage(err, this.t("findingMappings.saveError"));
    }
  }

  /** Removes exactly the one mapping named, by resending the rest. Only the finding's own list is
   * ever sent, for the reason _onAddMapping's own doc comment gives.
   * @param {string} taxonomy @param {string} code */
  async _onRemoveMapping(taxonomy, code) {
    if (!this.findingId) return;
    this._mappingError = "";
    const next = this._curatedMappings.filter((m) => !(m.taxonomy === taxonomy && m.code === code));
    try {
      this._curatedMappings = await api.replaceFindingMappings(this.findingId, next);
      // Removing the pentester's own copy of a code a technique also maps does not remove the chip:
      // it falls back to the inherited one. Only the server knows that, so the union is re-read.
      await this._reloadClassification();
    } catch (err) {
      this._mappingError = api.apiErrorMessage(err, this.t("findingMappings.removeError"));
    }
  }

  /**
   * Excludes an inherited mapping: it does not apply to this finding, while the technique keeps it
   * and every other finding that links that technique is untouched.
   *
   * Sends the whole set, the shape the route has, so this and _onRestoreMapping are one write path
   * with the pair added or left out. The union comes back from the server afterwards rather than
   * being guessed here: whether removing a code actually removes a chip depends on what else carries
   * it -- a code the pentester also curated by hand stays, because curation beats exclusion.
   * @param {string} taxonomy @param {string} code
   */
  async _onExcludeMapping(taxonomy, code) {
    if (!this.findingId || this._mappingWriting) return;
    this._mappingError = "";
    await this._writeExclusions([...this._mappingExclusions, { taxonomy, code }]);
  }

  /** Puts an excluded code back: the same whole-set write, with the pair left out.
   * @param {string} taxonomy @param {string} code */
  async _onRestoreMapping(taxonomy, code) {
    if (!this.findingId || this._mappingWriting) return;
    this._mappingError = "";
    await this._writeExclusions(this._mappingExclusions.filter((k) => !(k.taxonomy === taxonomy && k.code === code)));
  }

  /** The one write path both exclusion gestures take, and the reason the card changes in a single
   * render (task MAPPINGS-CARD-WRITE-LANDS-AT-ONCE).
   *
   * The PUT's own answer is deliberately not applied to anything the card draws. It carries the
   * exclusions alone, which the footer draws, while the chips above come from the union -- so applying
   * it left the card saying, for one round trip, that a code was both classified and excluded. Both
   * halves arrive together now, from the read that follows, which is the only place that knows what
   * the two make together (the argument _onAddMapping's own comment already makes). The answer still
   * does what it always did: a rejected write throws instead of reaching the read.
   *
   * On failure nothing the card draws has changed, since nothing was applied before the write
   * returned.
   * @param {import("../api.js").MappingKey[]} next */
  async _writeExclusions(next) {
    this._mappingWriting = true;
    try {
      await api.replaceFindingMappingExclusions(this.findingId, next);
      await this._reloadClassification();
    } catch (err) {
      this._mappingError = api.apiErrorMessage(err, this.t("findingMappings.excludeError"));
    } finally {
      this._mappingWriting = false;
    }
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
   * abrir um popup". The summary button that opens this lives in the shared rail since task
   * EDITOR-RAIL-UNIFY (web/js/components/finding-rail.js); what stays here is the dialog itself,
   * which carries everything the inline row used to (the picker or the free-text override, its own toggle) plus, since a dialog has the
   * room a dense metadata row never did, each metric's own full name as its label and the chosen
   * option's own full sentence as visible text underneath it -- "coloque também as descrições dos
   * campos" -- not just a hover tooltip. @param {Record<string, string>} fields */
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
                  @input=${(/** @type {Event} */ e) => {
                    const raw = /** @type {HTMLInputElement} */ (e.target).value;
                    this._setField("cvss_score", raw);
                    this._deriveSeverityFromCvss(raw === "" ? null : Number(raw));
                  }}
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

  /** The severity-adjustment dialog (task SEVERITY-ADJUSTMENT): five pills, never a sixth "none"
   * option -- severityAdjustmentBody's own doc comment (internal/httpapi/finding.go) says DELETE,
   * not an empty PUT, is how an adjustment is removed, so Remove is its own button here, shown only
   * once one exists to remove. this._finding, not this._form, decides that: this action has no
   * unsaved draft of its own the way the rest of the form does. */
  _renderAdjustmentDialog() {
    const f = /** @type {import("../api.js").Finding} */ (this._finding);
    const hasAdjustment = !!f?.severity_adjusted;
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

  /** @param {string} key @param {{onBlur?: () => void}} [config] onBlur is _reorderExtraFieldsOnBlur
   * for an extra field (task EDITOR-ADJUST-7); every other caller of this shared control has no
   * reorder of its own to trigger, so it is a no-op by default rather than a required argument every
   * primary-field call site would otherwise have to pass. */
  _renderTextareaControl(key, config = {}) {
    const { onBlur = () => {} } = config;
    const storageKey = `finding:${this.findingId}:${key}`;
    const error = this._fieldError(key);
    const errorID = `field-error-${this.findingId}-${key}`;
    return html`
      <textarea
        id=${`field-${this.findingId}-${key}`}
        class=${DEFAULT_TEXTAREA_SIZE_CLASS}
        data-size-key=${storageKey}
        name=${key}
        .value=${this._form[key] ?? ""}
        aria-invalid=${error ? "true" : nothing}
        aria-describedby=${error ? errorID : nothing}
        @input=${(/** @type {Event} */ e) => this._setField(key, /** @type {HTMLTextAreaElement} */ (e.target).value)}
        @blur=${onBlur}
        @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, storageKey)}
      ></textarea>
      ${error ? html`<span class="peart-field-error" id=${errorID}>${error}</span>` : ""}
    `;
  }

  /** references_note renders directly below Technical description now (filling the primary column's
   * own dead space when there is no library item or methodology step to balance against, reported
   * directly), not among the extra fields -- CONTENT_FIELD_KEYS itself stays untouched, still shared
   * with finding-create.js and finding-content-preview.js, which still group it here; this filters
   * it out of this component's own extra-field rendering alone. */
  get _extraFieldKeys() {
    return CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT).filter((key) => key !== "references_note");
  }

  /** Filled-first (task EDITOR-ADJUST-6, replacing Fase 22's own likeliest-first two-tier split):
   * a field the pentester already used renders immediately, right below Referências, full width, no
   * click needed -- "a pessoa vê o que já usou primeiro". Everything still empty collapses behind one
   * shared toggle instead. Shared by _renderExtraFieldsToggleButton and _renderExtraFieldsContent so
   * the two, rendered in two different places in .peart-finding-main, can never compute a different
   * split by accident.
   *
   * Task EDITOR-ADJUST-7: the split itself reads _extraFieldsOrder, a snapshot, not this._form
   * directly -- see _computeExtraFieldsOrder and _reorderExtraFieldsOnBlur. Recomputing on every
   * keystroke (the original bug) reordered the list while a field was still being typed into: Lit
   * diffs .map() output by position, not by key, so the reorder moved the DOM node under the
   * pentester's own caret out from under it mid-word ("uma letra em cada caixa descendo"). Freezing
   * the split between blurs, still computed fresh here if _startEditing has not seeded it yet, keeps
   * every field's node in place while it is the one actually being edited. */
  get _extraFieldsState() {
    const order = this._extraFieldsOrder ?? this._computeExtraFieldsOrder();
    return { ...order, showExtra: this._showExtraFields };
  }

  /** The filled/empty split, freshly computed from the current this._form -- the one thing
   * _extraFieldsOrder is a snapshot of. Never read directly by a render method; see
   * _extraFieldsState. */
  _computeExtraFieldsOrder() {
    const keys = this._extraFieldKeys;
    return {
      filledKeys: keys.filter((key) => Boolean(this._form[key])),
      emptyKeys: keys.filter((key) => !this._form[key]),
    };
  }

  /** The reorder's own trigger (task EDITOR-ADJUST-7): wired to an extra field's own textarea
   * @blur, never @input, so typing into one leaves every field exactly where it started, and only
   * leaving the field re-sorts the list around whatever just changed. */
  _reorderExtraFieldsOnBlur() {
    this._extraFieldsOrder = this._computeExtraFieldsOrder();
  }

  /** "Campos extra" itself, right after the primary fields in .peart-finding-main. Absent once
   * nothing is left to reveal -- every field already filled -- rather than a toggle that opens onto
   * nothing. A click here toggles the very same _showExtraFields _renderExtraFieldsContent reads. */
  _renderExtraFieldsToggleButton() {
    const { emptyKeys, showExtra } = this._extraFieldsState;
    if (emptyKeys.length === 0) return "";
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

  /** Filled fields render unconditionally, in _extraFieldKeys' own declared order, each its own
   * full-width row; empty fields render the same way, just behind the toggle
   * _renderExtraFieldsToggleButton (above, same place) controls. .peart-extra-fields is a plain flex
   * column (its own copy of .peart-finding-main's own display:flex/gap, not a grid) rather than
   * spreading these as .peart-finding-main's own direct children: a stable class a test can scope a
   * selector to, and the one place gap between each field lives now that there is no grid to space
   * them for it. */
  _renderExtraFieldsContent(fields) {
    const { filledKeys, emptyKeys, showExtra } = this._extraFieldsState;
    // A key snapshot still counts as empty (task EDITOR-ADJUST-7: the split only updates on blur)
    // can still have live content -- typed in but not yet blurred. ADJUST-6's own "recém-preenchido
    // sobrevive ao colapso" must hold regardless: this reads this._form directly, live, only to
    // decide whether such a key is VISIBLE with the toggle closed, never to decide its POSITION,
    // which stays exactly where the frozen snapshot put it -- the one thing that must not move while
    // a field is still being typed into.
    const liveFilled = (key) => Boolean(this._form[key]);
    const visibleEmptyKeys = emptyKeys.filter((key) => showExtra || liveFilled(key));
    if (filledKeys.length === 0 && visibleEmptyKeys.length === 0) return "";
    const onBlur = () => this._reorderExtraFieldsOnBlur();
    return html`
      <div class="peart-extra-fields">
        ${filledKeys.map((key) => this._renderField(key, fields[key] ?? key, this._renderTextareaControl(key, { onBlur })))}
        ${visibleEmptyKeys.map((key) => this._renderField(key, fields[key] ?? key, this._renderTextareaControl(key, { onBlur })))}
      </div>
    `;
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
