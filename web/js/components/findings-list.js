// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, nothing } from "lit";
import { render } from "lit-html";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { applySeverityBarWidths, renderMetric, renderSeverityBar } from "./severity-rollup.js";
import { markDeclarationsSeen, newestDeclaration } from "../declaration-watermark.js";
import { classLabels, clientFixStateLabels, dispositionLabels, publicationLabels, severityLabels, verificationLabels } from "../labels.js";
import "./severity-badge.js";
import "./list-state.js";
import "./finding-editor.js";
import "./finding-create.js";
import "./finding-publish.js";
import "./evidence-annotator.js";

const SEVERITIES = ["critical", "high", "medium", "low", "info"];

// SCROLL_NEAR_END_PX is how close to the bottom of the list pane triggers the next page (item 2's
// own "carregamento ao rolar"): far enough ahead that the next page has time to arrive before the
// pentester's own scroll catches up to the end of what is loaded, never a bare "scrolled to the
// literal last pixel" check that would show a blank gap for a moment on a fast scroll.
const SCROLL_NEAR_END_PX = 300;

/**
 * The four columns the server can order the whole list by, and the one direction each is ordered in.
 *
 * Four and not eleven: internal/store's findingSortExprs implements exactly these, each with a fixed
 * direction and a keyset cursor that honours it. A header offering an order the allowlist does not
 * have would be a screen promising what the server refuses, and adding one is not a front-end change,
 * it is a new expression plus a new cursor tie-break on the server.
 *
 * `aria` is what the column's own data does, which is not always what the SQL does, and the gap is
 * deliberate. Severity sorts by rank ascending, critical being rank zero, and announcing "ascending"
 * would be announcing an implementation detail nobody can see: what the reader sees is the worst at
 * the top, which is descending gravity. Overdue sorts by date ascending, earliest first, which is
 * what "most overdue first" means once read off the column. Updated sorts by date descending.
 *
 * No direction toggle, by contract: the cursor would have to carry the direction and both places
 * that consume it would have to honour the one asked for, and getting that wrong repeats or skips a
 * row between pages with nothing on screen saying so.
 */
const SORTABLE_COLUMNS = {
  display_id: { aria: "ascending" },
  severity: { aria: "descending" },
  remediation_due_on: { aria: "ascending" },
  updated_at: { aria: "descending" },
};

/**
 * PeartFindingsList is task FINDINGS-REDESIGN's master-detail rebuild of the findings screen
 * (mockups/peart-findings.html), replacing the table-that-opened-a-drawer-over-itself this file
 * used to be: a list column, always visible, and a detail column beside it, both scrolling on their
 * own (findings.html's own app-page--fixed/app-content--findings, shell.css, mirrors task FINAL-5a's
 * cockpit frame exactly). Selecting a row loads that finding into the detail column; the list is
 * never covered, and clicking another row never requires closing anything first.
 *
 * The detail column docks the same three elements finding-drawer.js already mounts for the Cockpit
 * and for finding.html's own deep link -- peart-finding-editor, peart-evidence-annotator,
 * peart-finding-publish -- directly, not through that drawer: this screen's own chrome (nav arrows,
 * a position counter, Publish flushing pending edits first) is what changed, never the shared editor
 * itself, which finding-drawer.js keeps mounting exactly as before for its own two callers.
 *
 * Unlike finding-drawer.js's own callers, this element reuses ONE <peart-finding-editor> instance
 * across every selected finding rather than mounting a fresh one per open -- selecting a different
 * row just changes its finding-id attribute. finding-editor.js's own willUpdate (task
 * FINDINGS-REDESIGN) is what makes that safe: it reloads itself whenever finding-id changes to a
 * new value on an already-connected instance, which no other caller of that element has ever needed
 * before this screen.
 *
 * Task FINAL-3b's own "recent, then load more" default and the row-level expand/collapse preview
 * (task 13.2) are both superseded here, not carried forward: infinite scroll already shows the whole
 * filtered list without dumping it in one page, which is the entire reason task 16.4's own
 * RECENT_LIMIT default existed, and the detail column already shows the full read-only preview for
 * whichever one row is selected, which is what the accordion existed to approximate for more than
 * one row before a real detail pane exchanged multiple expanded rows for one always-visible one.
 * Neither gap is a regression this task owes back; both are the redesign doing what it was for.
 *
 * Reads engagement-id off itself, falling back to the engagement query string parameter -- this
 * page has no client-side router (ADR 0014) to pass it any other way, exactly as before.
 *
 * Task FINDINGS-LAYOUT-OVERVIEW adds a second layout mode in front of the master-detail one: arriving
 * with nothing selected now shows a single, full-width, fully-detailed table (_renderOverviewTable)
 * instead of the narrow list beside an empty "select a finding" pane -- the same _selectedId/_creating
 * state that already decided what the detail column shows now also decides which of the two modes
 * render() produces, with no state of its own to add or keep in sync. First-page auto-selection is
 * retired along with it (see _loadNextPage's own doc comment): the overview table is the entry point
 * now, not a placeholder to skip past on the way into master-detail. "Novo achado" moves out of the
 * former .peart-list-toolbar strip (removed along with the row count it also carried) and into the
 * topbar's own #findings-header-actions, portalled the same way the filter row already is, so it
 * stays reachable in both modes without render() repeating it.
 *
 * @element peart-findings-list
 * @attr {string} engagement-id
 */
export class PeartFindingsList extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    severity: { state: true },
    assetId: { state: true },
    _assetName: { state: true },
    findingClass: { state: true },
    publicationState: { state: true },
    _status: { state: true },
    _items: { state: true },
    _hasMore: { state: true },
    _loadingMore: { state: true },
    _errorMessage: { state: true },
    _selectedId: { state: true },
    _creating: { state: true },
    _expandedTechniqueIds: { state: true },
    _techniqueLinksByFindingId: { state: true },
    _techniqueLoadingIds: { state: true },
    _headerCounts: { state: true },
    _headerRollupReady: { state: true },
    _sort: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    /** @type {string[]} */
    this.severity = [];
    this.findingClass = "";
    this.publicationState = "";
    this.assetId = "";
    this._assetName = "";
    this._status = "loading";
    /** @type {Array<import("../api.js").FindingSummary>} */
    this._items = [];
    this._hasMore = false;
    this._loadingMore = false;
    // _generation is which load the list is showing. _reload bumps it; a page that resolves holding
    // an older one is an answer to a question nobody is asking any more and is dropped. Not reactive
    // state: nothing renders from it.
    this._generation = 0;
    this._errorMessage = "";
    /** @type {AsyncGenerator<{items: import("../api.js").FindingSummary[], hasMore: boolean}, void, void> | null} */
    this._pager = null;
    // The server's own default, stated rather than left implicit: sending it from the first paint is
    // what lets the active column be marked honestly before anybody clicks anything. The four values
    // this can ever hold are the four keys of SORTABLE_COLUMNS, so the screen cannot ask for a sort
    // the allowlist does not implement; the server's validation stays the safety net, not the
    // mechanism (contract 7).
    this._sort = "display_id";
    this._selectedId = "";
    // Creating and viewing an existing finding are mutually exclusive, the same one-detail-pane-at-
    // a-time shape _selectedId already gives selection: this._creating true means the detail column
    // docks peart-finding-create instead of peart-finding-editor.
    this._creating = false;
    /** @type {Set<string>} */
    this._expandedTechniqueIds = new Set();
    /** @type {Map<string, import("../api.js").FindingTechnique[]>} */
    this._techniqueLinksByFindingId = new Map();
    /** @type {Set<string>} */
    this._techniqueLoadingIds = new Set();
    /** Every finding of this engagement, counted once at its effective severity -- never the
     * filtered subset. See _loadHeaderRollup.
     * @type {Record<string, number>} */
    this._headerCounts = { critical: 0, high: 0, medium: 0, low: 0, info: 0 };
    this._headerRollupReady = false;
    // The unsaved-changes confirm dialog (item 5) resolves this the same way a native confirm()
    // would, if confirm() offered three answers instead of two -- see _confirmUnsavedChanges.
    /** @type {((choice: "save"|"discard"|"cancel") => void) | null} */
    this._confirmResolve = null;
    // Set by _resolveConfirm and consumed by the close event it causes; see both.
    this._confirmClosedByButton = false;
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _reload's own "no engagement" branch calls this.t() straight
    // away, outside render(), so it needs the same catalog-ready guarantee BaseElement gives
    // render() itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    const params = new URLSearchParams(location.search);
    if (!this.engagementId) {
      this.engagementId = params.get("engagement") || "";
    }
    // Two parameters, two meanings, each the one its name states.
    //
    // ?test_case= is what means "I came here to write a finding about this test case", and it alone
    // opens the creation pane. ?asset= means scope, and filters the list. coverage-matrix.js's own
    // "create a finding from this test case" link carries both and now gets both: the creation pane
    // opens with the asset preselected (peart-finding-create reads the parameter itself) and the
    // list behind it is scoped to that asset.
    //
    // ?asset= used to open creation too, which is why a bookmark of findings.html?asset=X alone now
    // filters instead of opening a blank form. Nothing in this codebase generates that link, and the
    // new behaviour is what the parameter's own name promises.
    if (params.get("test_case")) this._creating = true;
    this.assetId = params.get("asset") || "";
    if (this.assetId) this._loadAssetName();
    this._reload();
    // Not part of _reload: that runs again on every filter change, and this count deliberately
    // ignores filters, so recomputing it there would be work with no possible effect.
    this._loadHeaderRollup();

    // Fase 23's own deliberate decision (finding-create.js's own doc comment on this event): a
    // successful create resets peart-finding-create's own form straight back to blank and stays in
    // creation, not an intermediate "here is what you just made" screen that used to cost an extra
    // click to leave for the common case of documenting several findings in a row. This redesign
    // keeps that: _creating and _selectedId are deliberately untouched here, only the list itself
    // reloads (so the new row is there once the pentester does go looking for it), the create pane
    // stays exactly as finding-create.js's own _resetForm already left it.
    this._onFindingCreated = () => {
      this._reload();
      this._loadHeaderRollup();
    };
    document.addEventListener("peart-finding-created", this._onFindingCreated);

    // finding-publish.js dispatches this on a successful publish (composed: true, detail.findingId):
    // the row's own state pill must stop reading "Rascunho" once Publish actually succeeds. A local
    // patch of just that row, not a full _reload(): reloading would rebuild peart-finding-publish's
    // own instance mid-display of the result it just showed.
    this._onPublished = (/** @type {CustomEvent<{findingId: string}>} */ event) => {
      const findingId = event.detail?.findingId;
      if (!findingId) return;
      this._items = this._items.map((f) => (f.id === findingId ? { ...f, publication_state: "published" } : f));
    };
    document.addEventListener("peart-published", this._onPublished);

    // finding-editor.js's own peart-finding-deleted (task FINDINGS-REDESIGN, cancelable): its own
    // default action is navigating to this exact page, which would hard-reload the whole
    // master-detail screen for no reason a page that never left needs. Suppressing it and clearing
    // the selection plus reloading the list in place is the in-page equivalent.
    this._onFindingDeleted = (/** @type {CustomEvent<{findingId: string}>} */ event) => {
      event.preventDefault();
      if (this._selectedId === event.detail?.findingId) this._selectedId = "";
      this._reload();
      this._loadHeaderRollup();
    };
    this.addEventListener("peart-finding-deleted", this._onFindingDeleted);

    // Re-renders this element so _renderDetailActions/_renderDetailHeaderExtra pick up whatever
    // changed in whichever panel is docked -- see finding-editor.js's and finding-create.js's own
    // updated() for why both fire this after every one of their own renders, and finding-drawer.js's
    // own identical listener for the same reasoning applied to a dialog instead of a docked pane.
    //
    // Also the general-purpose path that keeps a selected row in sync with what its own editor just
    // saved: clicking the editor's own "Concluir edição" button calls its stopEditing() directly,
    // never through this host's own _resolveEditorBeforeLeaving (that one only runs when this host
    // itself is switching or closing something), so patching only there would leave the row stale
    // for the single most common way an edit actually ends -- staying put and finishing it.
    // _patchRowFromEditor's own early-return once nothing actually differs is what keeps this cheap
    // on every keystroke, since typing itself also re-renders the editor and fires this event.
    this._onPanelChanged = () => {
      this.requestUpdate();
      this._patchRowFromEditor(this._detailEditorEl());
    };
    this.addEventListener("peart-finding-panel-changed", this._onPanelChanged);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener("peart-finding-created", this._onFindingCreated);
    document.removeEventListener("peart-published", this._onPublished);
    this.removeEventListener("peart-finding-deleted", this._onFindingDeleted);
    this.removeEventListener("peart-finding-panel-changed", this._onPanelChanged);
  }

  /** The header's own count and severity bar: every finding of this engagement, not the filtered
   * subset, so the number is stable context rather than a readout of the current filter -- and the
   * bar keeps meaning something when the filter is itself a severity, where a filtered bar would be
   * one solid block saying nothing.
   *
   * Counted from the findings list, each finding once at its effective severity, never from the
   * execution rollup's by_severity buckets: a finding linked to several techniques sits in several
   * of those, and summing them gives a number nobody can reconcile with the list beside it. Same
   * reasoning, and the same shape, as cockpit.js's own _loadFindingSeverities.
   *
   * A scan that fails leaves _headerRollupReady false and the header simply shows no count, the way
   * the cockpit's own head falls back: nothing else on this screen depends on it.
   *
   * It follows the asset filter and ignores every other one, and the difference is not arbitrary.
   * Severity, class and state are cuts WITHIN a scope, and the count beside them is the context that
   * scope has -- moving it as they are toggled would make it another readout of the same list rather
   * than the thing the list is being read against. An asset is not a cut, it replaces the scope: with
   * one filtered and a chip saying so, an engagement-wide "6 findings" next to it is a visible
   * contradiction. It also lines the two screens up, since the cockpit's own rollup is already
   * per-asset -- arriving from there by the findings counter, the number is the same on both sides.
   *
   * Second-order cost, stated rather than discovered later: this walks every page of the
   * engagement's findings (50 per request) on load. One or two requests at today's sizes, and this
   * screen already pages through the whole list as the pentester scrolls. Past a few thousand
   * findings the right answer stops being a scan and becomes a count endpoint on the server; that is
   * its own ticket, not this one. */
  async _loadHeaderRollup() {
    if (!this.engagementId) return;
    /** @type {Record<string, number>} */
    const counts = { critical: 0, high: 0, medium: 0, low: 0, info: 0 };
    // What this count is of, read before the await and compared after it. Clearing the asset chip
    // calls this method again (_forgetAssetFilter), so the scoped scan and the engagement-wide one
    // are in flight together and either can win. Not _generation: that counter follows the filters,
    // and this number must survive them (task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE,
    // step 2c).
    const scopeKey = `${this.engagementId}|${this.assetId}`;
    try {
      // The asset, and only the asset: see this method's own doc comment.
      const scope = this.assetId ? { asset_id: this.assetId } : {};
      const findings = await api.collectAllPages(api.listFindings(this.engagementId, scope));
      if (scopeKey !== `${this.engagementId}|${this.assetId}`) return;
      for (const finding of findings) {
        const severity = finding.severity_adjusted ?? finding.severity;
        if (counts[severity] !== undefined) counts[severity] += 1;
      }
      // Opening this list is what counts as having looked. The mark goes to the newest declaration
      // seen rather than to the clock: a stamp slightly ahead of this machine's own time would be
      // skipped forever by a "now" mark, and the declaration is the thing being acknowledged.
      markDeclarationsSeen(this.engagementId, newestDeclaration(findings));
    } catch {
      if (scopeKey !== `${this.engagementId}|${this.assetId}`) return;
      this._headerRollupReady = false;
      return;
    }
    this._headerCounts = counts;
    this._headerRollupReady = true;
  }

  get _hasActiveFilters() {
    return this.severity.length > 0 || this.findingClass !== "" || this.publicationState !== "" ||
      this.assetId !== "";
  }

  _currentFilters() {
    /** @type {Record<string, unknown>} */
    const filters = {};
    // asset_id is the API's own name for it; ?asset= is the page's. The two layers are addressed
    // differently on purpose and neither is renamed to match the other.
    if (this.assetId) filters.asset_id = this.assetId;
    if (this.severity.length > 0) filters.severity = this.severity;
    if (this.findingClass) filters.class = this.findingClass;
    if (this.publicationState) filters.publication_state = this.publicationState;
    // api.js hands this whole object to paginate, so the key reaches the query string with no change
    // on the client side. Guarded against the allowlist rather than trusted: _sort is only ever set
    // from a SORTABLE_COLUMNS key, and this is the second place that says so.
    if (SORTABLE_COLUMNS[this._sort]) filters.sort = this._sort;
    return filters;
  }

  /**
   * Orders the whole list by a column, from the server, restarting the paging.
   *
   * Through _reload() and not by sorting what is on screen: this table is infinite scroll over a
   * keyset cursor, so sorting in the browser would order the pages already loaded and leave the
   * reader looking at a table that appears sorted and is not. The portal sorts in the browser and is
   * right to, because it fetches every page before rendering; this screen does not.
   *
   * The restart is the whole point rather than a side effect. A cursor is a position in an order, so
   * changing the order invalidates the position: reusing it repeats rows or leaves a hole, and
   * neither announces itself. _reload() rebuilds the pager from scratch, which is exactly that.
   *
   * _loadHeaderRollup is deliberately not called. Those counts are per severity over the whole
   * engagement and do not depend on order, and redoing a collectAllPages on every header click is
   * waste that grows with the engagement.
   *
   * The selection is left alone, which _reload()'s own contract already guarantees: it never touches
   * _selectedId, and a caller that wants it changed says so itself.
   */
  /**
   * One of the four headers the whole list can be ordered by.
   *
   * A real button inside the th, rather than a click handler on the th itself: that is what makes it
   * reachable and operable from the keyboard without this file reimplementing focus and Enter and
   * Space, and what tells assistive technology it does something rather than merely labels a column.
   * aria-sort goes on the th, which is where the attribute belongs, and only on the active one;
   * absent elsewhere is what "not sorted by this" means.
   *
   * The visible marker says the direction too, because there is no toggle: a reader who sees a
   * column marked active and no direction would reasonably assume clicking again reverses it.
   *
   * The seven remaining headers stay plain text and get no button and no aria-sort. Three of the
   * categorical ones (class, state, severity) already have a filter of their own on this screen,
   * which answers better than an ordering by them would.
   */
  _renderSortableHeader(column, label) {
    const active = this._sort === column;
    const direction = SORTABLE_COLUMNS[column].aria;
    const marker = direction === "ascending" ? "\u2191" : "\u2193";
    return html`<th aria-sort=${active ? direction : nothing} class="peart-sortable-header">
      <button
        type="button"
        class="peart-sort-button${active ? " peart-sort-button--active" : ""}"
        data-sort=${column}
        aria-label=${this.t("findingsList.sortBy") + ": " + label}
        @click=${() => this._sortBy(column)}
      >
        ${label}<span class="peart-sort-marker" aria-hidden="true">${active ? marker : ""}</span>
      </button>
    </th>`;
  }

  _sortBy(column) {
    if (!SORTABLE_COLUMNS[column] || this._sort === column) return;
    this._sort = column;
    this._reload();
  }

  // _reload starts loading the filtered list from scratch. It never touches _selectedId itself --
  // a caller that needs a particular selection (a filter change clearing it, a successful creation
  // leaving it alone) sets it explicitly around its own _reload() call instead, so this one method
  // does not have to guess which behavior the caller wants.
  _reload() {
    if (!this.engagementId) {
      this._status = "error";
      this._errorMessage = this.t("findingsList.noEngagementSelected");
      return;
    }
    this._items = [];
    this._hasMore = false;
    this._status = "loading";
    this._expandedTechniqueIds = new Set();
    this._techniqueLinksByFindingId = new Map();
    // Everything in flight belongs to the previous generation from here on, and _loadNextPage's own
    // finally leaves _loadingMore alone once it sees that, so clearing it here is what lets the new
    // load start at all. Without this line the call below returns at its first line, the new filter
    // is never requested, and the older response paints its rows into the list just emptied above --
    // the screen then shows every finding under a filter it draws as pressed, and nothing fetches
    // again (task THE-FILTER-SURVIVES-THE-LOAD-IN-FLIGHT).
    this._generation += 1;
    this._loadingMore = false;
    this._pager = api.listFindings(this.engagementId, this._currentFilters());
    this._loadNextPage();
  }

  /** Asks the pager for one more page (item 2's own infinite scroll, replacing the old "carregar
   * mais" button): the pager's own contract (api.js's paginate()) hands back each page's own items
   * alongside hasMore, read straight off that page's own next_cursor -- task
   * FINDINGS-NEXT-ARROW-EOF's own fix, replacing an earlier version that assumed hasMore=true after
   * any non-empty page and only found out otherwise on a following, possibly-empty call. That earlier
   * assumption was optimistic exactly on the last page: with a single filtered finding, _hasMore
   * stayed true until scrolled again, which is what left the "next" arrow's own disabled expression
   * (i + 1 >= total && !this._hasMore) enabled with nothing left to page to.
   *
   * Task FINDINGS-LAYOUT-OVERVIEW retires the first-page auto-selection this used to do: the wide
   * overview table (_renderOverviewTable) is now the entry state, and auto-selecting the first row
   * would have skipped straight past it into master-detail on every load, never showing the overview
   * at all. A deep link's own ?id= is unaffected -- connectedCallback sets _selectedId from the URL
   * before this ever runs, and this method never overwrites a selection it did not itself make. */
  async _loadNextPage() {
    if (!this._pager || this._loadingMore) return;
    this._loadingMore = true;
    // Read before the await and compared after it: between the two, a filter change may have
    // replaced the pager, and every write below would then be the old list overwriting the new one.
    const generation = this._generation;
    try {
      const { value, done } = await this._pager.next();
      if (generation !== this._generation) return;
      if (done) {
        this._hasMore = false;
        if (this._items.length === 0) this._status = "empty";
        return;
      }
      this._items = [...this._items, ...value.items];
      this._hasMore = value.hasMore;
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch (err) {
      if (generation !== this._generation) return;
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("findingsList.loadError"));
    } finally {
      // Only the current generation owns the flag: an overtaken load clearing it would let a stray
      // scroll start a second page while the load that replaced it is still running.
      if (generation === this._generation) this._loadingMore = false;
    }
  }

  /** @param {Event} event */
  _onListScroll(event) {
    const el = /** @type {HTMLElement} */ (event.currentTarget);
    const nearEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - SCROLL_NEAR_END_PX;
    if (nearEnd && this._hasMore && !this._loadingMore) this._loadNextPage();
  }

  /**
   * Writes what was typed into the creation pane, then takes the draft with it if it is empty, when
   * this host stops showing that pane.
   *
   * The discard half is the older one. Reported from real use: the list filled up with rows reading
   * "Achado sem título", left behind by _ensureDraftFinding, which has to create the finding on the
   * first blur or paste so evidence has somewhere to attach. The cancel button already cleaned up
   * after itself; every other way out of the pane did not.
   *
   * The save half is task THE-ESCAPE-DOES-NOT-TAKE-THE-TITLE-WITH-IT's own stage 2b, and it is the
   * question this host was not asking at all. finding-drawer.js's own _onClose asks whichever panel
   * is mounted to save on the way out; here the only saveIfDirty calls were the editor's, one on
   * publication and one on leaving an edit, so text typed into the creation pane was dropped on
   * every exit rather than only sometimes. Measured on the other mount's own close, which is the
   * same element behind the same gestures.
   *
   * Called from the six places this element stops creating -- the four filter changes, selecting a
   * finding, and closing the detail pane. Deliberately NOT from _onFindingCreated, where a successful
   * creation would be the thing on offer to delete.
   *
   * Checked rather than assumed, because the obvious reason is not the true one: finding-create.js
   * dispatches peart-finding-created BEFORE _resetForm runs, so the draft id is still held while that
   * listener is on the stack. What makes a stray call there harmless is the content rule instead --
   * a finding cannot be submitted without a title, so anything successfully created always has
   * content and is never deleted. That is a thin guarantee to lean on, which is why this is not wired
   * there at all.
   *
   * The discard runs after the save and never before: saveIfDirty is what turns typed text into
   * content the emptiness rule can see, and judging first would weigh the draft on a state the
   * server does not have yet. Silent in both directions, and never a dialog: see finding-create.js's
   * own discardEmptyDraft.
   *
   * @returns {Promise<boolean>} false when the save failed, so the caller stays where it is rather
   * than leaving over the work. The pane keeps its own message on screen, the same contract
   * _resolveEditorBeforeLeaving already answers with.
   */
  async _resolveCreateBeforeLeaving() {
    if (!this._creating) return true;
    const createEl = this._detailCreateEl();
    try {
      await createEl?.saveIfDirty();
    } catch {
      // The pane has already put its own message on screen; the error itself says nothing more, and
      // staying put over that message is the whole response to it.
      return false;
    }
    await createEl?.discardEmptyDraft();
    return true;
  }

  /** @param {string} value @param {boolean} checked */
  async _toggleSeverity(value, checked) {
    if (!(await this._resolveEditorBeforeLeaving())) return;
    if (!(await this._resolveCreateBeforeLeaving())) return;
    this.severity = checked ? [...this.severity, value] : this.severity.filter((s) => s !== value);
    this._selectedId = "";
    this._creating = false;
    this._reload();
  }

  /** @param {Event} event */
  async _setClass(event) {
    const value = /** @type {HTMLSelectElement} */ (event.target).value;
    if (!(await this._resolveEditorBeforeLeaving())) return;
    if (!(await this._resolveCreateBeforeLeaving())) return;
    this.findingClass = value;
    this._selectedId = "";
    this._creating = false;
    this._reload();
  }

  /** @param {Event} event */
  async _setPublicationState(event) {
    const value = /** @type {HTMLSelectElement} */ (event.target).value;
    if (!(await this._resolveEditorBeforeLeaving())) return;
    if (!(await this._resolveCreateBeforeLeaving())) return;
    this.publicationState = value;
    this._selectedId = "";
    this._creating = false;
    this._reload();
  }

  async _clearFilters() {
    if (!(await this._resolveEditorBeforeLeaving())) return;
    if (!(await this._resolveCreateBeforeLeaving())) return;
    this.severity = [];
    this.findingClass = "";
    this.publicationState = "";
    this._selectedId = "";
    this._creating = false;
    // The asset goes too, and its parameter with it: this button says every filter is cleared, and
    // leaving the scope standing would leave the chip contradicting it.
    this._forgetAssetFilter();
    this._reload();
  }

  /**
   * The name of the asset the list is scoped to, for the chip. Fetched only while the filter is on,
   * which is why it is not part of the screen's own load: this screen has no other reason to know
   * about assets.
   *
   * There is no read for one asset by id, so this asks for the engagement's own list and finds it --
   * one request, and the same one the asset picker elsewhere already makes.
   *
   * A failure leaves _assetName empty and nothing else happens. The chip falls back to the id, which
   * still identifies the asset, and the list stays filtered: the name is how the scope reads, never
   * whether it applies.
   */
  async _loadAssetName() {
    if (!this.engagementId || !this.assetId) return;
    try {
      const assets = await api.listAssets(this.engagementId);
      this._assetName = assets.find((asset) => asset.id === this.assetId)?.name ?? "";
    } catch {
      this._assetName = "";
    }
  }

  /** Drops the asset scope and takes its parameter out of the address.
   *
   * replaceState, not pushState: whoever arrived from the cockpit's own findings counter expects the
   * back button to return to the cockpit, not to an intermediate state of the screen they are already
   * looking at. */
  _forgetAssetFilter() {
    if (!this.assetId) return;
    this.assetId = "";
    this._assetName = "";
    // The rollup is scoped to the asset, so widening the list widens the count with it. Not part of
    // _reload, which runs for every filter change and must not move this number.
    this._loadHeaderRollup();
    const url = new URL(window.location.href);
    url.searchParams.delete("asset");
    window.history.replaceState(window.history.state, "", url.toString());
  }

  async _clearAssetFilter() {
    if (!(await this._resolveEditorBeforeLeaving())) return;
    this._forgetAssetFilter();
    this._selectedId = "";
    this._reload();
  }

  // ---------------------------------------------------------------------------------------------
  // Selection, navigation and the lock/unsaved-changes discipline item 5 requires
  // ---------------------------------------------------------------------------------------------

  /** @returns {import("./finding-editor.js").PeartFindingEditor | null} */
  _detailEditorEl() {
    return /** @type {import("./finding-editor.js").PeartFindingEditor | null} */ (this.querySelector("peart-finding-editor"));
  }

  /** @returns {import("./finding-create.js").PeartFindingCreate | null} */
  _detailCreateEl() {
    return /** @type {import("./finding-create.js").PeartFindingCreate | null} */ (this.querySelector("peart-finding-create"));
  }

  /** @returns {import("./finding-publish.js").PeartFindingPublish | null} */
  _detailPublishEl() {
    return /** @type {import("./finding-publish.js").PeartFindingPublish | null} */ (this.querySelector("peart-finding-publish"));
  }

  /**
   * Resolves whatever the docked editor is currently doing before this element may switch which
   * finding is shown, close the detail pane, or reload the list under a new filter (item 5, the
   * central safety requirement of this whole redesign): a finding_lock held by an active edit must
   * never simply vanish, and an unsaved draft must never be thrown away without the pentester saying
   * so first.
   *
   * Not dirty but still editing (the lock is held, nothing has changed yet) still calls
   * stopEditing() unconditionally: item 5 says every switch releases the current finding's own lock,
   * not only a switch away from an actual unsaved change.
   * @returns {Promise<boolean>} true once it is safe to proceed -- nothing was being edited, or the
   *   pentester chose to save/discard and that succeeded. false if the pentester chose to stay, or
   *   chose to save and the save failed; the caller must not switch, close or reload in that case.
   */
  async _resolveEditorBeforeLeaving() {
    const editorEl = this._detailEditorEl();
    if (!editorEl?.isEditing) return true;
    let ok;
    if (editorEl.isDirty) {
      const choice = await this._confirmUnsavedChanges();
      if (choice === "cancel") return false;
      ok = await editorEl.stopEditing({ discard: choice === "discard" });
    } else {
      ok = await editorEl.stopEditing();
    }
    // A save just landed (or, on discard, _finding already reflects the untouched saved row either
    // way): the row this finding shows in the list is otherwise stale until the next full _reload(),
    // which a plain "stop editing" never triggers on its own -- the same "patch just this row, since
    // reloading the whole list would be worse" reasoning _onPublished already applies for a publish.
    if (ok) this._patchRowFromEditor(editorEl);
    return ok;
  }

  /** Called both right after a successful stopEditing() and on every peart-finding-panel-changed
   * (which also fires on every keystroke while typing, since that re-renders the editor too) --
   * the early return once nothing this row shows actually differs is what keeps the second, far more
   * frequent path cheap: _finding (and so editorEl.finding) only changes on a real load or save, not
   * on every keystroke into _form, so a mid-typing call here is a no-op almost every time it runs.
   * @param {import("./finding-editor.js").PeartFindingEditor | null} editorEl */
  _patchRowFromEditor(editorEl) {
    const f = editorEl?.finding;
    if (!f) return;
    const current = this._items.find((item) => item.id === f.id);
    if (
      !current ||
      (current.title === f.title &&
        current.class === f.class &&
        current.severity === f.severity &&
        current.severity_adjusted === f.severity_adjusted &&
        current.publication_state === f.publication_state &&
        current.updated_at === f.updated_at)
    ) {
      return;
    }
    const severityMoved =
      (current.severity_adjusted ?? current.severity) !== (f.severity_adjusted ?? f.severity);
    this._items = this._items.map((item) =>
      item.id === f.id
        ? {
            ...item, title: f.title, class: f.class, severity: f.severity,
            severity_adjusted: f.severity_adjusted, publication_state: f.publication_state,
            updated_at: f.updated_at,
          }
        : item,
    );
    // Only when the effective severity actually moved: the header's count cannot change from an edit,
    // and its bar cannot change from a title or a state. Rescanning on every save would be a full
    // walk of the engagement for a picture that is already correct.
    if (severityMoved) this._loadHeaderRollup();
  }

  /** @param {string} id */
  async _selectFinding(id) {
    if (id === this._selectedId && !this._creating) return;
    if (!(await this._resolveEditorBeforeLeaving())) return;
    if (!(await this._resolveCreateBeforeLeaving())) return;
    this._creating = false;
    this._selectedId = id;
  }

  async _openCreate() {
    if (!(await this._resolveEditorBeforeLeaving())) return;
    this._selectedId = "";
    this._creating = true;
  }

  /** The detail pane's own close/collapse control (item 5's last requirement): drops the current
   * selection, releasing whatever lock it held first, and leaves the list at full width -- narrow
   * viewports reach the same method from their own "back to list" control. */
  async _closeDetail() {
    if (!(await this._resolveEditorBeforeLeaving())) return;
    if (!(await this._resolveCreateBeforeLeaving())) return;
    this._selectedId = "";
    this._creating = false;
  }

  _currentIndex() {
    return this._items.findIndex((f) => f.id === this._selectedId);
  }

  async _selectPrevious() {
    const i = this._currentIndex();
    if (i <= 0) return;
    await this._selectFinding(this._items[i - 1].id);
  }

  /** Unlike _selectPrevious, this may need a page nobody has scrolled to yet: item 4's own "segue a
   * ordem da lista filtrada atual" still has to work from the very first click, not only once the
   * pentester has manually scrolled the list far enough to have loaded the next finding themselves. */
  async _selectNext() {
    const i = this._currentIndex();
    if (i === -1) return;
    if (i + 1 >= this._items.length && this._hasMore) {
      await this._loadNextPage();
    }
    if (i + 1 < this._items.length) await this._selectFinding(this._items[i + 1].id);
  }

  /** @returns {Promise<"save"|"discard"|"cancel">} */
  _confirmUnsavedChanges() {
    return new Promise((resolve) => {
      this._confirmResolve = resolve;
      /** @type {HTMLDialogElement | null} */ (this.querySelector(".peart-findings-confirm-switch"))?.showModal();
    });
  }

  /** @param {"save"|"discard"|"cancel"} choice */
  _resolveConfirm(choice) {
    // Flagged before close(): the close event this produces is this round's own, and must not be read
    // as an Escape. It is consumed by _onConfirmDialogClose whenever it lands -- see there for why
    // "whenever" is the word that matters.
    this._confirmClosedByButton = true;
    /** @type {HTMLDialogElement | null} */ (this.querySelector(".peart-findings-confirm-switch"))?.close();
    this._confirmResolve?.(choice);
    this._confirmResolve = null;
  }

  /** Escape closes the native <dialog> without running any of the button handlers above -- this is
   * what turns that into "cancel" rather than leaving the promise _confirmUnsavedChanges returned
   * forever unresolved.
   *
   * The flag, not a null check on _confirmResolve, is what tells the two apart. close() queues its
   * event rather than firing it inline, and this dialog is one reused element: a close from the
   * round just answered can land after the next confirmation has already opened and installed its
   * own resolver. The old null check saw that resolver, could not tell it was a different round's,
   * and answered "cancel" for a question nobody had answered -- which is a switch silently refused,
   * with the editor left on the finding the pentester was trying to leave. Measured as a 7-in-10
   * failure of TestFindingsListSwitchWithUnsavedChangesResolvesLockOverBrowser, and invisible under
   * instrumentation, which is what a queued event landing late looks like. */
  _onConfirmDialogClose() {
    if (this._confirmClosedByButton) {
      this._confirmClosedByButton = false;
      return;
    }
    if (!this._confirmResolve) return;
    this._confirmResolve("cancel");
    this._confirmResolve = null;
  }

  // ---------------------------------------------------------------------------------------------
  // Publish (item 6): flush pending edits, then validate, then publish -- never the other order.
  // ---------------------------------------------------------------------------------------------

  /** Unlike _resolveEditorBeforeLeaving, this never stops editing or releases the lock: publishing
   * does not mean the pentester is done working on this finding, only that whatever they have typed
   * so far should count when the server validates. saveIfDirty() (finding-editor.js, task
   * FINDINGS-REDESIGN) is exactly that -- a save with no side effect on _editing or the lock -- so a
   * publish that fails validation leaves the pentester exactly where they were, mid-edit, free to
   * fix the field the dialog names and try again. */
  /** The selected finding's own publication state, read from the row this list already holds.
   * _patchRowFromEditor keeps that row current on every peart-finding-panel-changed, so the answer
   * here follows an edit without the page being reloaded, which is what keeps the control from
   * going inert on stale state. */
  _selectedPublicationState() {
    return this._items.find((item) => item.id === this._selectedId)?.publication_state ?? "";
  }

  _canPublishSelected() {
    return this._selectedPublicationState() !== "published";
  }

  /** The same three words the mounted peart-finding-publish uses, because contract 6 of task
   * THE-PUBLISH-CONTROL-KNOWS-THE-STATE is that both hosts show one criterion, not two that happen
   * to agree today. */
  _publishTriggerLabel() {
    const state = this._selectedPublicationState();
    if (state === "published") return this.t("findingPublish.nothingToPublish");
    if (state === "published_with_pending_changes") return this.t("findingPublish.publishChanges");
    return this.t("common.publish");
  }

  async _publish() {
    const editorEl = this._detailEditorEl();
    if (editorEl?.isEditing) {
      try {
        await editorEl.saveIfDirty();
      } catch {
        // finding-editor.js's own _saveError is already on screen, and there is nothing to publish
        // yet: validating content the server does not have would judge the wrong draft.
        return;
      }
    }
    this._detailPublishEl()?.open();
  }

  // ---------------------------------------------------------------------------------------------
  // Technique badge (item 3): count comes free with the list (store.TechniqueCountsByFinding); the
  // codes behind a click are fetched on demand from the existing per-finding techniques route, then
  // cached, so an unopened badge never costs more than the one number the list already carries.
  // ---------------------------------------------------------------------------------------------

  /** @param {Set<string>} set @param {string} id @returns {Set<string>} */
  _without(set, id) {
    return new Set([...set].filter((x) => x !== id));
  }

  /** @param {string} id @param {Event} event */
  async _toggleTechniqueCodes(id, event) {
    event.stopPropagation(); // the row itself is also a click target (selection); the badge is not that.
    if (this._expandedTechniqueIds.has(id)) {
      this._expandedTechniqueIds = this._without(this._expandedTechniqueIds, id);
      return;
    }
    this._expandedTechniqueIds = new Set([...this._expandedTechniqueIds, id]);
    if (this._techniqueLinksByFindingId.has(id)) return;
    this._techniqueLoadingIds = new Set([...this._techniqueLoadingIds, id]);
    try {
      const links = await api.listFindingTechniques(id);
      this._techniqueLinksByFindingId = new Map(this._techniqueLinksByFindingId).set(id, links);
    } catch {
      // Silent: a decorative reveal failing is not worth a page-level error banner. The badge simply
      // stays open with nothing under it; clicking it again retries, since the id was never cached.
    } finally {
      this._techniqueLoadingIds = this._without(this._techniqueLoadingIds, id);
    }
  }

  // ---------------------------------------------------------------------------------------------

  /** @param {string} key @param {number} count */
  _tCount(key, count) {
    return this.t(key).replace("{count}", String(count));
  }

  /** @param {number} n @param {number} m */
  _tPosition(n, m) {
    return this.t("findingsList.positionLabel").replace("{n}", String(n)).replace("{m}", String(m));
  }

  // updated is what keeps the header's own filter controls in sync with this component's own state
  // (portalled into #findings-header-filters, findings.html's own static header markup, since those
  // filters only mean anything next to a findings list and findings.html is the one page that mounts
  // one -- unchanged from before this redesign), portals "Novo achado" into #findings-header-actions
  // the same way (task FINDINGS-LAYOUT-OVERVIEW: it used to live in the now-retired toolbar strip
  // below the header, and stays reachable in both layout modes by living in the header itself, which
  // render() always keeps mounted regardless of which mode is showing), and toggles two host
  // classList markers: peart-findings-detail-open, the narrow-viewport switch between the list and
  // the detail pane (components.css' own media query, unchanged), and peart-findings-overview, the
  // wide-table entry state this task adds -- render() has no wrapping div of its own to carry either
  // class on instead, so the host element carries them directly, the same way a page-level body
  // class would.
  updated() {
    const filtersTarget = document.getElementById("findings-header-filters");
    if (filtersTarget) {
      render(this._renderHeaderFilters(), filtersTarget);
      // After the portal render, never before: the bar does not exist in that target until this call
      // has written it there, and the widths are data the CSP forbids as a style attribute.
      applySeverityBarWidths(filtersTarget);
    }
    const actionsTarget = document.getElementById("findings-header-actions");
    if (actionsTarget) render(this._renderHeaderActions(), actionsTarget);
    this.classList.toggle("peart-findings-detail-open", !!this._selectedId || this._creating);
    this.classList.toggle("peart-findings-overview", !this._selectedId && !this._creating);
  }

  _renderHeaderFilters() {
    return html`
      ${SEVERITIES.map((sev) => {
        const pressed = this.severity.length === 0 || this.severity.includes(sev);
        return html`
          <button
            type="button" aria-pressed=${pressed}
            aria-label="${this.t("field.severity")}: ${this.t("severity." + sev)}"
            @click=${() => this._toggleSeverity(sev, !this.severity.includes(sev))}
          >
            <peart-severity-badge severity=${sev}></peart-severity-badge>
          </button>
        `;
      })}
      <select
        class="app-header-filter-select" name="class" aria-label=${this.t("field.class")}
        @change=${(/** @type {Event} */ e) => this._setClass(e)}
      >
        <option value="" ?selected=${this.findingClass === ""}>${this.t("field.class")}: ${this.t("common.allFeminine")}</option>
        ${Object.entries(classLabels()).map(
          ([value, label]) => html`<option value=${value} ?selected=${this.findingClass === value}>${label}</option>`,
        )}
      </select>
      <select
        class="app-header-filter-select" name="publicationState" aria-label=${this.t("findingsList.stateLabel")}
        @change=${(/** @type {Event} */ e) => this._setPublicationState(e)}
      >
        <option value="" ?selected=${this.publicationState === ""}>${this.t("findingsList.stateLabel")}: ${this.t("common.allMasculine")}</option>
        ${Object.entries(publicationLabels()).map(
          ([value, label]) => html`<option value=${value} ?selected=${this.publicationState === value}>${label}</option>`,
        )}
      </select>
      ${this._renderAssetChip()}
      ${this._renderHeaderRollup()}
    `;
  }

  /** The asset the list is scoped to, said in words and removable.
   *
   * A chip rather than another select: the scope arrives from somewhere else (the cockpit's own
   * findings counter, the coverage matrix) and is one thing at a time, which is a different kind of
   * control from the severity/class/state filters chosen here and combined freely.
   *
   * Falls back to the id while the name is still loading or could not be read -- an opaque id is a
   * poor label but an honest one, and far better than a chip that says nothing about a filter that
   * is applied. */
  _renderAssetChip() {
    if (!this.assetId) return nothing;
    return html`
      <span class="peart-findings-asset-chip">
        <span class="peart-findings-asset-chip-name">${this._assetName || this.assetId}</span>
        <button
          type="button"
          class="peart-link-btn peart-findings-asset-chip-clear"
          aria-label="${this.t("findingsList.clearAssetFilter")}"
          title=${this.t("findingsList.clearAssetFilter")}
          @click=${() => this._clearAssetFilter()}
        >&times;</button>
      </span>
    `;
  }

  /** The findings count and severity distribution of whatever the list is scoped to, beside the
   * filters rather than among them: it is context for the list, not another control, and it
   * deliberately does not move when severity, class or state is toggled (see _loadHeaderRollup for
   * why the asset is the one filter it does follow).
   *
   * Rendered through severity-rollup.js, the same functions the cockpit head uses, so the two
   * screens cannot drift into showing the same thing two ways. Nothing at all until the scan has
   * landed -- a zero that is really "not loaded yet" would be a lie for as long as the request takes.
   */
  _renderHeaderRollup() {
    if (!this._headerRollupReady) return nothing;
    const total = Object.values(this._headerCounts).reduce((sum, n) => sum + n, 0);
    return html`
      <div class="peart-findings-header-rollup">
        ${renderMetric({ value: total, label: this.t("common.findings") })}
        ${renderSeverityBar(this._headerCounts, {
          emptyLabel: this.t("findingsList.noFindingsYet"),
          severityLabels: severityLabels(),
        })}
      </div>
    `;
  }

  /** "Novo achado" (task FINDINGS-LAYOUT-OVERVIEW): portalled into the topbar's own
   * #findings-header-actions rather than rendered inline, so it stays visible in both layout modes
   * without render() having to repeat it in each branch below. */
  _renderHeaderActions() {
    return html`
      <button
        class="peart-button peart-button--primary peart-findings-new"
        type="button"
        @click=${() => this._openCreate()}
      >
        ${this.t("findingCreate.heading")}
      </button>
    `;
  }

  /** Two layout modes, both governed by the selection state that already existed
   * (task FINDINGS-LAYOUT-OVERVIEW): overview (!_selectedId && !_creating) is a single full-width
   * column with the wide, fully-detailed table (_renderOverviewTable) and no detail pane at all;
   * master-detail (_selectedId or _creating) is the narrow list beside the detail pane, unchanged
   * from before this task. The confirm-switch dialog is rendered in both, cheap and inert until
   * showModal() -- _resolveEditorBeforeLeaving only ever needs it while an editor is actually
   * docked, which only happens in master-detail, but keeping it unconditional avoids any ordering
   * question about whether it exists yet at the moment a mode switch reaches for it. */
  render() {
    return html`
      ${!this._selectedId && !this._creating ? this._renderOverviewTable() : this._renderMasterDetail()}
      <dialog class="peart-drawer peart-findings-confirm-switch" @close=${this._onConfirmDialogClose}>
        <div class="peart-drawer-body">
          <p>${this.t("findingsList.unsavedChangesPrompt")}</p>
        </div>
        <footer class="peart-drawer-foot">
          <button type="button" class="peart-button peart-button--secondary" @click=${() => this._resolveConfirm("cancel")}>
            ${this.t("common.cancel")}
          </button>
          <button type="button" class="peart-button peart-button--danger" @click=${() => this._resolveConfirm("discard")}>
            ${this.t("findingsList.discardButton")}
          </button>
          <button type="button" class="peart-button peart-button--primary" @click=${() => this._resolveConfirm("save")}>
            ${this.t("findingsList.saveAndContinueButton")}
          </button>
        </footer>
      </dialog>
    `;
  }

  _renderMasterDetail() {
    return html`
      <div class="peart-findings-md">
        <div class="peart-findings-list-pane" @scroll=${this._onListScroll}>
          ${this._status === "loading" && this._items.length === 0
            ? html`<peart-list-state state="loading" message=${this.t("findingsList.loadingFindings")}></peart-list-state>`
            : ""}
          ${this._status === "error"
            ? html`<peart-list-state
                state="error"
                message=${this._errorMessage}
                @peart-retry=${this._reload}
              ></peart-list-state>`
            : ""}
          ${this._status === "empty"
            ? html`<peart-list-state state="empty" message=${this.t("findingsList.emptyFiltered")}>
                ${this._hasActiveFilters
                  ? html`<button
                      slot="action"
                      type="button"
                      class="peart-button peart-button--secondary peart-findings-clear-filters"
                      @click=${this._clearFilters}
                    >
                      ${this.t("common.clearFilters")}
                    </button>`
                  : ""}
              </peart-list-state>`
            : ""}
          ${this._items.map((f) => this._renderRow(f))}
        </div>
        <div class="peart-findings-detail-pane">${this._renderDetail()}</div>
      </div>
    `;
  }

  /** @param {import("../api.js").FindingSummary} f */
  _renderRow(f) {
    const severity = f.severity_adjusted ?? f.severity;
    const codesOpen = this._expandedTechniqueIds.has(f.id);
    return html`
      <div
        class="peart-findings-row peart-findings-row--${severity} ${this._selectedId === f.id ? "peart-findings-row--selected" : ""}"
        role="button" tabindex="0" aria-current=${this._selectedId === f.id}
        @click=${() => this._selectFinding(f.id)}
        @keydown=${(/** @type {KeyboardEvent} */ e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            this._selectFinding(f.id);
          }
        }}
      >
        <span class="peart-findings-row-stripe"></span>
        <div class="peart-findings-row-mid">
          <div class="peart-findings-row-id">${f.display_id}</div>
          <div class="peart-findings-row-title">${f.title}</div>
        </div>
        <div class="peart-findings-row-right">
          ${this._renderDeclarationBadge(f)}
          <peart-severity-badge severity=${severity}></peart-severity-badge>
          ${this._renderTechniqueBadge(f)}
        </div>
      </div>
      ${codesOpen ? this._renderTechniqueCodes(f.id) : ""}
    `;
  }

  /**
   * The mark that says a client has declared something about this finding.
   *
   * Three states and three marks, not one: "the client withdrew what they said" is not the same news
   * as "the client says they fixed it", and a single dot would make the pentester open the finding to
   * find out which -- which is the work this mark exists to remove. The letter is the first of the
   * translated state name, so it follows the language without a second string to keep in step, and
   * the full name is in the title for a reader who needs it.
   *
   * No text the client wrote appears here. The state comes from a closed vocabulary and the instant
   * is a server stamp; the note stays on the finding, where its escape context is decided and tested.
   * @param {import("../api.js").FindingSummary} f
   */
  _renderDeclarationBadge(f) {
    const state = f.client_declaration_state;
    if (!state) return "";
    const label = clientFixStateLabels()[state] ?? state;
    return html`<span
      class="peart-declaration-mark peart-declaration-mark--${state}"
      title="${this.t("findingsList.declarationMark")}: ${label}"
    >${label.slice(0, 1)}</span>`;
  }

  /** @param {import("../api.js").FindingSummary} f */
  _renderTechniqueBadge(f) {
    const count = f.technique_count ?? 0;
    if (count === 0) {
      return html`<span class="peart-findings-techchip peart-findings-techchip--none">${this.t("findingsList.noTechniqueBadge")}</span>`;
    }
    return html`
      <button
        type="button" class="peart-findings-techchip"
        aria-label=${this._tCount("findingsList.techniqueCountLabel", count)}
        aria-expanded=${this._expandedTechniqueIds.has(f.id)}
        @click=${(/** @type {Event} */ e) => this._toggleTechniqueCodes(f.id, e)}
      >
        ◈ ${count}
      </button>
    `;
  }

  /** The overview table's own Techniques cell (task FINDINGS-LAYOUT-OVERVIEW): the same chip and
   * count as _renderTechniqueBadge, but never a button -- the overview table has nowhere to render
   * the expanded codes underneath it (_renderTechniqueCodes assumes a sibling row in the narrow
   * master-detail list it is never part of here), so wiring the identical click handler in without
   * that home would be a dead click, not a smaller version of the real feature. The drill-down stays
   * where it already lives, on a finding actually being worked in master-detail.
   * @param {import("../api.js").FindingSummary} f */
  _renderTechniqueCountCell(f) {
    const count = f.technique_count ?? 0;
    if (count === 0) {
      return html`<span class="peart-findings-techchip peart-findings-techchip--none">${this.t("findingsList.noTechniqueBadge")}</span>`;
    }
    return html`
      <span class="peart-findings-techchip" aria-label=${this._tCount("findingsList.techniqueCountLabel", count)}>
        ◈ ${count}
      </span>
    `;
  }

  /** @param {string} id */
  _renderTechniqueCodes(id) {
    if (this._techniqueLoadingIds.has(id)) {
      return html`<div class="peart-findings-techcodes">${this.t("findingsList.techniqueCodesLoading")}</div>`;
    }
    const links = this._techniqueLinksByFindingId.get(id) ?? [];
    return html`
      <div class="peart-findings-techcodes">
        ${links.map((link) => html`<code>${link.technique_external_id}</code>`)}
      </div>
    `;
  }

  /**
   * The overview table (task FINDINGS-LAYOUT-OVERVIEW): a full-width, fully-detailed alternative to
   * the narrow master-detail list, shown whenever nothing is selected and nothing is being created.
   * Every column comes straight off FindingSummary, the same shape the narrow list's own _renderRow
   * already reads -- no second fetch, no backend change. Loading/error/empty states mirror
   * _renderMasterDetail's own list pane exactly, just inside this table's own scroll container
   * instead of .peart-findings-list-pane.
   */
  _renderOverviewTable() {
    return html`
      <div class="peart-findings-overview-scroll" @scroll=${this._onListScroll}>
        ${this._status === "loading" && this._items.length === 0
          ? html`<peart-list-state state="loading" message=${this.t("findingsList.loadingFindings")}></peart-list-state>`
          : ""}
        ${this._status === "error"
          ? html`<peart-list-state
              state="error"
              message=${this._errorMessage}
              @peart-retry=${this._reload}
            ></peart-list-state>`
          : ""}
        ${this._status === "empty"
          ? html`<peart-list-state state="empty" message=${this.t("findingsList.emptyFiltered")}>
              ${this._hasActiveFilters
                ? html`<button
                    slot="action"
                    type="button"
                    class="peart-button peart-button--secondary peart-findings-clear-filters"
                    @click=${this._clearFilters}
                  >
                    ${this.t("common.clearFilters")}
                  </button>`
                : ""}
            </peart-list-state>`
          : ""}
        ${this._items.length > 0
          ? html`
              <table class="peart-table peart-findings-overview-table">
                <thead>
                  <tr>
                    ${this._renderSortableHeader("display_id", this.t("field.displayId"))}
                    <th>${this.t("field.title")}</th>
                    ${this._renderSortableHeader("severity", this.t("field.severity"))}
                    <th>${this.t("field.class")}</th>
                    <th>${this.t("findingsList.declarationMark")}</th>
                    <th>${this.t("field.verificationStatus")}</th>
                    <th>${this.t("field.disposition")}</th>
                    <th>${this.t("findingsList.stateLabel")}</th>
                    <th>${this.t("findingsList.techniquesHeader")}</th>
                    ${this._renderSortableHeader("remediation_due_on", this.t("findingsList.overdueHeader"))}
                    ${this._renderSortableHeader("updated_at", this.t("field.updatedAt"))}
                  </tr>
                </thead>
                <tbody>
                  ${this._items.map((f) => this._renderOverviewRow(f))}
                </tbody>
              </table>
            `
          : ""}
      </div>
    `;
  }

  /** @param {import("../api.js").FindingSummary} f */
  _renderOverviewRow(f) {
    const severity = f.severity_adjusted ?? f.severity;
    /** @param {KeyboardEvent} e */
    const onKeydown = (e) => {
      if (e.key !== "Enter" && e.key !== " ") return;
      e.preventDefault();
      this._selectFinding(f.id);
    };
    return html`
      <tr class="peart-findings-overview-row" tabindex="0" @click=${() => this._selectFinding(f.id)} @keydown=${onKeydown}>
        <td>${f.display_id}</td>
        <td>${f.title}</td>
        <td><peart-severity-badge severity=${severity}></peart-severity-badge></td>
        <td>${classLabels()[f.class] ?? f.class}</td>
        <td>${this._renderDeclarationBadge(f)}</td>
        <td>${verificationLabels()[f.verification_status] ?? f.verification_status}</td>
        <td>${dispositionLabels()[f.disposition] ?? f.disposition}</td>
        <td>${publicationLabels()[f.publication_state] ?? f.publication_state}</td>
        <td>${this._renderTechniqueCountCell(f)}</td>
        <td>
          ${f.remediation_due_on
            ? html`<span class=${f.is_overdue ? "peart-finding-overdue-notice" : ""}>${f.remediation_due_on}</span>`
            : "—"}
        </td>
        <td>${f.updated_at ? f.updated_at.slice(0, 10) : ""}</td>
      </tr>
    `;
  }

  _renderDetail() {
    if (this._creating) return this._renderCreatePane();
    if (!this._selectedId) {
      return html`<p class="peart-findings-empty-detail">${this.t("findingsList.selectFindingPrompt")}</p>`;
    }
    return this._renderEditorPane();
  }

  _renderCreatePane() {
    return html`
      <div class="peart-findings-detail-head">
        <button
          type="button" class="peart-button peart-button--secondary peart-findings-detail-back peart-findings-detail-arrow"
          aria-label=${this.t("findingsList.backToOverviewButton")}
          @click=${this._closeDetail}
        >‹<span class="peart-findings-detail-back-label">${this.t("findingsList.backToOverviewButton")}</span></button>
        ${this._detailCreateEl()?.renderAssetHeader() ?? ""}
        <span class="peart-findings-detail-grow"></span>
        <button
          type="button" class="peart-button peart-button--secondary peart-findings-detail-close"
          aria-label=${this.t("findingsList.collapseButton")}
          @click=${this._closeDetail}
        >×</button>
      </div>
      <div class="peart-findings-detail-body">
        <peart-finding-create engagement-id=${this.engagementId}></peart-finding-create>
      </div>
      <div class="peart-findings-detail-actions">${this._detailCreateEl()?.renderFooterActions() ?? ""}</div>
    `;
  }

  _renderEditorPane() {
    const i = this._currentIndex();
    const total = this._items.length;
    return html`
      <div class="peart-findings-detail-head">
        <button
          type="button" class="peart-button peart-button--secondary peart-findings-detail-back peart-findings-detail-arrow"
          aria-label=${this.t("findingsList.backToOverviewButton")}
          @click=${this._closeDetail}
        >‹<span class="peart-findings-detail-back-label">${this.t("findingsList.backToOverviewButton")}</span></button>
        <div class="peart-findings-detail-nav">
          <button
            type="button" class="peart-button peart-button--secondary peart-findings-detail-arrow"
            aria-label=${this.t("findingsList.previousFindingButton")}
            ?disabled=${i <= 0}
            @click=${this._selectPrevious}
          >‹</button>
          <button
            type="button" class="peart-button peart-button--secondary peart-findings-detail-arrow"
            aria-label=${this.t("findingsList.nextFindingButton")}
            ?disabled=${i === -1 || (i + 1 >= total && !this._hasMore)}
            @click=${this._selectNext}
          >›</button>
        </div>
        ${i !== -1 ? html`<span class="peart-findings-detail-position">${this._tPosition(i + 1, total)}</span>` : ""}
        <span class="peart-findings-detail-grow"></span>
        <button
          type="button" class="peart-button peart-button--primary peart-findings-publish-trigger"
          ?disabled=${!this._canPublishSelected()}
          aria-describedby=${this._canPublishSelected() ? nothing : "findings-publish-reason"}
          @click=${this._publish}
        >
          ${this._publishTriggerLabel()}
        </button>
        ${this._canPublishSelected()
          ? ""
          : html`<span class="peart-finding-publish-reason" id="findings-publish-reason"
              >${this.t("findingPublish.alreadyDelivered")}</span
            >`}
        <button
          type="button" class="peart-button peart-button--secondary peart-findings-detail-close"
          aria-label=${this.t("findingsList.collapseButton")}
          @click=${this._closeDetail}
        >×</button>
      </div>
      <div class="peart-findings-detail-body">
        <peart-finding-editor finding-id=${this._selectedId}></peart-finding-editor>
        <peart-evidence-annotator finding-id=${this._selectedId} collapsed></peart-evidence-annotator>
        <peart-finding-publish
          finding-id=${this._selectedId}
          publication-state=${this._selectedPublicationState()}
          no-trigger
        ></peart-finding-publish>
      </div>
      <div class="peart-findings-detail-actions">${this._detailEditorEl()?.renderFooterActions() ?? ""}</div>
    `;
  }
}

customElements.define("peart-findings-list", PeartFindingsList);
