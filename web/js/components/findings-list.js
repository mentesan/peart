// @ts-check
import { html } from "lit";
import { render } from "lit-html";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { classLabels, publicationLabels, severityLabels, verificationLabels } from "../labels.js";
import { renderFindingContentSections, renderFindingPentesterOnlySection } from "./finding-content-preview.js";
import "./severity-badge.js";
import "./list-state.js";
import "./finding-drawer.js";
import "./evidence-annotator.js";
import "./finding-publish.js";

const SEVERITIES = ["critical", "high", "medium", "low", "info"];

// PUBLISHABLE_STATES: which publication_state values make the "State" cell itself the publish
// trigger (see render()'s own State cell). "Publicar" is what clears published_with_pending_changes
// server-side too (api.publishFinding always creates a fresh revision from the current working
// copy), so the reported "não tem como tirá-lo do estado Pendências" gap is this same trigger, not a
// missing action -- draft was the only member of this set before the report.
const PUBLISHABLE_STATES = new Set(["draft", "published_with_pending_changes"]);

// formatUpdatedAt condenses an RFC3339 instant ("2026-08-13T14:20:28Z") down to "2026-08-13 14:20":
// task 17.7's own column-width pass only works if the longest cell in the "Updated at" column
// actually is short. A plain slice, not Intl.DateTimeFormat: web/js/i18n.js exposes no raw locale
// code today, only already-translated strings through t(), so there is nothing to format against
// locale-aware -- and the ISO order reads unambiguously either way.
function formatUpdatedAt(iso) {
  return iso.slice(0, 16).replace("T", " ");
}

// Task 16.4: by default the table shows only the RECENT_LIMIT most recently updated findings, not
// the whole (possibly long) list, with a button to expand into the ordinary cursor-paginated view.
const RECENT_LIMIT = 4;

/**
 * PeartFindingsList is task 8.6's page component (docs/ux-flows.md section 2's list-state
 * convention, applied to `GET /engagements/{id}/findings`). It owns three things together because
 * they are one concern, not three: the filter controls (severity, class, publication state -- the
 * plan's own acceptance line), the api.js cursor pager (kept as `this._pager`, an async generator
 * instance held across "carregar mais" clicks so the page component itself never reads or
 * constructs a cursor, per task 8.3's own encapsulation), and which of loading/error/empty/ready to
 * show via `<peart-list-state>` (task 8.4).
 *
 * Reads `engagement-id` off itself, falling back to the `engagement` query string parameter -- this
 * page has no client-side router (ADR 0014) to pass it any other way.
 *
 * Task 13.2 adds per-row expand/collapse, a real-time-ish "live report" preview a pentester keeps
 * open while working a chain of findings on a tall monitor -- so `_expandedIds` is a Set, not a
 * single id: more than one row can stay expanded at once, an accordion that closed the previous row
 * on opening a new one would not serve that. `GET /engagements/{id}/findings` (FindingSummary)
 * carries none of the content fields, so the first expand of a given row fetches the full finding
 * (`GET /findings/{id}`) and caches it in `_expandedContent`, keyed by id -- collapsing and
 * reopening the same row never refetches. Every content field shows, including the ones the portal
 * never sees (`exploitation_steps`, `objection_draft`, ...): this is the pentester's own screen, not
 * the client's, so CLAUDE.md invariant 6 does not apply here.
 *
 * @element peart-findings-list
 * @attr {string} engagement-id
 */
export class PeartFindingsList extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    severity: { state: true },
    findingClass: { state: true },
    publicationState: { state: true },
    _view: { state: true },
    _status: { state: true },
    _items: { state: true },
    _hasMore: { state: true },
    _errorMessage: { state: true },
    _expandedIds: { state: true },
    _expandedContent: { state: true },
    _expandedLoadingIds: { state: true },
    _expandedErrors: { state: true },
    _editingId: { state: true },
    _creating: { state: true },
    _publishingIds: { state: true },
    _rowActionError: { state: true },
    _deletingIds: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    /** @type {string[]} */
    this.severity = [];
    this.findingClass = "";
    this.publicationState = "";
    /** @type {"recent"|"full"} */
    this._view = "recent";
    this._status = "loading";
    /** @type {Array<import("../api.js").FindingSummary>} */
    this._items = [];
    this._hasMore = false;
    this._errorMessage = "";
    /** @type {AsyncGenerator<import("../api.js").FindingSummary[], void, void> | null} */
    this._pager = null;
    /** @type {Set<string>} */
    this._expandedIds = new Set();
    /** @type {Map<string, import("../api.js").Finding>} */
    this._expandedContent = new Map();
    /** @type {Set<string>} */
    this._expandedLoadingIds = new Set();
    /** @type {Map<string, string>} */
    this._expandedErrors = new Map();
    /** @type {Set<string>} */
    this._editingId = "";
    // Whether the drawer is open on a finding that does not exist yet (task FINAL-3b). Creating and
    // editing are the same activity in the same frame; they differ only in what the drawer mounts.
    this._creating = false;
    // Fase 21's own "coloque a funcionalidade de publicar dentro da tabela": which rows currently
    // have a <peart-finding-publish> mounted, lazily, so an idle draft row carries no dialog markup
    // at all until the "Rascunho" state cell is actually clicked. Fase 23's own follow-up turned that
    // element from an always-wide colspan="9" sub-row into a centered modal dialog (see
    // _openPublishDialog's own doc comment); this set still controls whether the element exists at
    // all, just no longer a sub-row's own visibility.
    /** @type {Set<string>} */
    this._publishingIds = new Set();
    this._rowActionError = "";
    /** @type {Set<string>} */
    this._deletingIds = new Set();
    // Fed to the fresh <peart-finding-editor highlight-fields=...> _onPublishIncomplete mounts below
    // (that element does not exist yet when the event fires, so it cannot hear it directly the way
    // finding.html's own standalone mount does -- see finding-editor.js's own highlight-fields doc
    // comment). Not reactive state of its own: whichever render reads it always follows an
    // _editingId change that already triggers one.
    /** @type {Map<string, string[]>} */
    this._highlightFieldsByFindingId = new Map();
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
    // coverage-matrix.js's own "create a finding from this test case" links here with ?asset= and
    // ?test_case= set, and the create form -- which reads both itself -- is behind a button since
    // task FINAL-3b. Arriving with that context and having to press "New finding" to see it applied
    // would make the link land one step short of what it promises, so the drawer opens on arrival.
    if (params.get("test_case") || params.get("asset")) this._creating = true;
    this._reload();
    // finding-create.js dispatches this at document level (composed: true) once its own embedded
    // editor for a newly created finding is dismissed (task 15.6's follow-up): a reload is what
    // picks up the new row, wherever the default sort (display_id) happens to place it.
    this._onFindingCreated = () => this._reload();
    document.addEventListener("peart-finding-created", this._onFindingCreated);
    // finding-publish.js dispatches this on a successful publish (composed: true, detail.findingId):
    // the row's own "State" cell must stop reading "Rascunho" once the inline publish panel this
    // Fase 21 adds actually succeeds. A local patch of just that one row, not a full _reload(): the
    // "recent" view is sorted by updated_at, and a publish bumps that column, so reloading would
    // move the row to the top and (since .map() has no explicit per-row key) rebuild the very
    // <peart-finding-publish> that just published, wiping its own result panel before anyone reads
    // it -- publishFinding's own response already carries every field this row's cells show, so
    // there is nothing a reload would add that this patch does not already have from the same
    // response finding-publish.js already awaited.
    this._onPublished = (/** @type {CustomEvent<{findingId: string}>} */ event) => {
      const findingId = event.detail?.findingId;
      if (!findingId) return;
      this._items = this._items.map((f) => (f.id === findingId ? { ...f, publication_state: "published" } : f));
    };
    document.addEventListener("peart-published", this._onPublished);
    // finding-publish.js dispatches this once its own dialog closes, however that happened (its own
    // Dismiss button, or Escape) -- this is what actually unmounts the lazily-mounted
    // <peart-finding-publish> _openPublishDialog created, the same "close tells the parent to drop
    // it" contract findings-list.js already relies on for expand/edit, now extended to the publish
    // dialog since it is no longer a sub-row that toggle handler alone controls.
    this._onPublishDismissed = (/** @type {CustomEvent<{findingId: string}>} */ event) => {
      const findingId = event.detail?.findingId;
      if (!findingId) return;
      this._publishingIds = this._without(this._publishingIds, findingId);
    };
    document.addEventListener("peart-finding-publish-dismissed", this._onPublishDismissed);
    // finding-publish.js's own doc comment on this event: a publish refused for a missing required
    // field, reported directly as leaving the pentester stuck reading one error sentence with no
    // direct path to the field itself. Drops the (now redundant) publish dialog and opens the same
    // row straight into edit -- _openEditor's own "auto-edit, no separate Editar click in
    // between" shape, just triggered here instead of a click -- with highlight-fields carrying which
    // ones to highlight to the fresh <peart-finding-editor> this mounts.
    this._onPublishIncomplete = (/** @type {CustomEvent<{findingId: string, missingFields: string[]}>} */ event) => {
      const findingId = event.detail?.findingId;
      if (!findingId || !this._items.some((f) => f.id === findingId)) return;
      this._publishingIds = this._without(this._publishingIds, findingId);
      this._highlightFieldsByFindingId.set(findingId, event.detail.missingFields ?? []);
      this._openEditor(findingId);
    };
    document.addEventListener("peart-publish-incomplete", this._onPublishIncomplete);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener("peart-finding-created", this._onFindingCreated);
    document.removeEventListener("peart-published", this._onPublished);
    document.removeEventListener("peart-finding-publish-dismissed", this._onPublishDismissed);
    document.removeEventListener("peart-publish-incomplete", this._onPublishIncomplete);
  }

  get _hasActiveFilters() {
    return this.severity.length > 0 || this.findingClass !== "" || this.publicationState !== "";
  }

  _currentFilters() {
    /** @type {Record<string, unknown>} */
    const filters = {};
    if (this.severity.length > 0) filters.severity = this.severity;
    if (this.findingClass) filters.class = this.findingClass;
    if (this.publicationState) filters.publication_state = this.publicationState;
    return filters;
  }

  // _reload starts loading from scratch, in whichever view is currently active: every filter change
  // (docs/ux-flows.md section 2's list states apply to any change of what is being listed, not only
  // the first load) and the error state's own retry both call this, never api.listFindings directly.
  _reload() {
    if (!this.engagementId) {
      this._status = "error";
      this._errorMessage = this.t("findingsList.noEngagementSelected");
      return;
    }
    this._items = [];
    this._hasMore = false;
    this._status = "loading";
    if (this._view === "recent") {
      this._loadRecent();
      return;
    }
    this._pager = api.listFindings(this.engagementId, this._currentFilters());
    this._loadNextPage();
  }

  // _loadRecent fetches exactly one page of at most RECENT_LIMIT findings, most recently updated
  // first, and never touches this._pager: "recent" view has no "load more" of its own, only the
  // button that switches to the ordinary full, cursor-paginated view.
  async _loadRecent() {
    try {
      const pager = api.listFindings(this.engagementId, { ...this._currentFilters(), sort: "updated_at", limit: RECENT_LIMIT });
      const { value } = await pager.next();
      this._items = value ?? [];
      this._hasMore = false;
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("findingsList.loadError"));
    }
  }

  // _loadNextPage asks the pager for exactly one more page. The pager's own contract (task 8.3) never
  // reports "no more pages" on the same call that hands back the last page's items -- only on the
  // following call, with an empty result -- so "carregar mais" simply tries again and hides itself
  // once that call comes back with nothing.
  async _loadNextPage() {
    if (!this._pager) return;
    try {
      const { value, done } = await this._pager.next();
      if (done) {
        this._hasMore = false;
        if (this._items.length === 0) this._status = "empty";
        return;
      }
      this._items = [...this._items, ...value];
      this._hasMore = true;
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("findingsList.loadError"));
    }
  }

  // Switches between the two views task 16.4 adds: "recent" (at most RECENT_LIMIT rows, no
  // pagination) and "full" (the pre-existing cursor-paginated view, unchanged).
  _showFullList() {
    this._view = "full";
    this._reload();
  }

  _showRecentOnly() {
    this._view = "recent";
    this._reload();
  }

  /** @param {string} value @param {boolean} checked */
  _toggleSeverity(value, checked) {
    this.severity = checked ? [...this.severity, value] : this.severity.filter((s) => s !== value);
    this._reload();
  }

  /** @param {Event} event */
  _setClass(event) {
    this.findingClass = /** @type {HTMLSelectElement} */ (event.target).value;
    this._reload();
  }

  /** @param {Event} event */
  _setPublicationState(event) {
    this.publicationState = /** @type {HTMLSelectElement} */ (event.target).value;
    this._reload();
  }

  _clearFilters() {
    this.severity = [];
    this.findingClass = "";
    this.publicationState = "";
    this._reload();
  }

  /** @param {Set<string>} set @param {string} id @returns {Set<string>} */
  _without(set, id) {
    return new Set([...set].filter((x) => x !== id));
  }

  /** @param {string} id */
  async _toggleExpand(id) {
    if (this._expandedIds.has(id)) {
      this._expandedIds = this._without(this._expandedIds, id);
      return;
    }
    // A row is either expanded or being edited, never both: opening this one drops the editor if it
    // was on this id, rather than leaving it set with nothing on screen to show for it -- Fase 21's
    // own fix for the bug that left "Recolher" stuck showing (and unable to actually collapse) after
    // editing closed with this id still silently expanded underneath. Since FINAL-3b the editor is a
    // drawer rather than a sub-row, so what this prevents is a row expanded behind the drawer, not
    // two sub-rows fighting over the same row space.
    if (this._editingId === id) this._editingId = "";
    this._expandedIds = new Set([...this._expandedIds, id]);
    if (this._expandedContent.has(id)) return;

    this._expandedLoadingIds = new Set([...this._expandedLoadingIds, id]);
    try {
      const finding = await api.getFinding(id);
      this._expandedContent = new Map(this._expandedContent).set(id, finding);
    } catch (err) {
      const message = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._expandedErrors = new Map(this._expandedErrors).set(id, message);
    } finally {
      this._expandedLoadingIds = new Set([...this._expandedLoadingIds].filter((x) => x !== id));
    }
  }

  /**
   * Opens the finding drawer on id (task FINAL-3b). This used to expand an inline sub-row holding
   * the editor; the editor now lives in the shared side drawer, which is the one frame both this
   * list and the deep link put it in -- peart-finding-drawer's own doc comment explains why there is
   * only one.
   *
   * auto-edit is passed for the same reason the sub-row passed it: someone who clicked Edit on a row
   * asked to edit, and a read-only view with its own second Edit button in between is a step nobody
   * asked for.
   *
   * Closing reloads the list. The row's own title, severity and state cells come from
   * FindingSummary, which the embedded editor never updates, and a stale row after a real edit would
   * be worse than the reload.
   * @param {string} id */
  async _openEditor(id) {
    this._expandedIds = this._without(this._expandedIds, id);
    this._creating = false;
    this._editingId = id;
    await this.updateComplete;
    /** @type {import("./finding-drawer.js").PeartFindingDrawer | null} */
    const drawer = this.querySelector("peart-finding-drawer");
    await drawer?.open();
  }

  /** The drawer closed: drop the cached expansion of the row it edited (task 13.2's own cache is
   * exactly wrong once an edit changed the row it cached) and reload, so the table shows what was
   * just saved. */
  _onEditorClosed() {
    const id = this._editingId;
    this._editingId = "";
    // Creating always reloads: the drawer may have been closed after any number of findings were
    // created in it, and _onFindingCreated's own reload for each of those raced with the drawer
    // being open over the table it was rebuilding.
    if (this._creating) {
      this._creating = false;
      this._reload();
      return;
    }
    if (!id) return;
    const content = new Map(this._expandedContent);
    content.delete(id);
    this._expandedContent = content;
    this._highlightFieldsByFindingId.delete(id);
    this._reload();
  }

  /** Fase 21's own "coloque a funcionalidade de publicar dentro da tabela no campo Rascunho": the
   * "State" cell itself is the trigger, whenever f.publication_state is in PUBLISHABLE_STATES --
   * draft at first, joined by published_with_pending_changes once the reported "não tem como tirar
   * do estado Pendências" made clear that republishing needed the same discoverable trigger, not a
   * second, separate control. Fase 23's own follow-up moved
   * <peart-finding-publish> itself from an always-wide colspan="9" sub-row (reported directly as
   * leaving its own button "deslocado totalmente para a esquerda") to a centered modal dialog,
   * matching finding-editor.js's own CVSS picker and library-item-dialog.js -- the table's own row
   * layout never changes for this anymore. _publishingIds still lazily mounts the element (so an
   * idle draft row carries no dialog markup at all until actually opened), but no longer toggles a
   * sub-row: open() itself shows the dialog, once the element backing it has actually rendered.
   * @param {string} id */
  async _openPublishDialog(id) {
    this._publishingIds = new Set([...this._publishingIds, id]);
    await this.updateComplete;
    /** @type {import("./finding-publish.js").PeartFindingPublish | null} */
    const dialog = this.querySelector(`peart-finding-publish[finding-id="${id}"]`);
    dialog?.open();
  }

  /** Fase 21's own "coloque o botão de excluir na linha (tabela)": DELETE /findings/{id} already
   * refuses a published finding with a clear 422 (task 14.9); this button only ever renders for a
   * draft row (render()'s own guard), so that refusal should never actually fire from here -- it
   * stays server side as the real guarantee regardless, the same split every other row action in
   * this codebase already accepts. @param {import("../api.js").FindingSummary} f */
  async _delete(f) {
    if (!window.confirm(this.t("findingEditor.deleteConfirm"))) return;
    this._rowActionError = "";
    this._deletingIds = new Set([...this._deletingIds, f.id]);
    try {
      await api.deleteFinding(f.id);
      await this._reload();
    } catch (err) {
      this._rowActionError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._deletingIds = this._without(this._deletingIds, f.id);
    }
  }

  // updated (Lit's own post-render lifecycle hook, called after every property change) is what
  // keeps the header's own filter controls in sync with this component's own state: they render
  // into #findings-header-filters, a plain <div> findings.html's own static header markup carries,
  // not into this element's own light DOM, so Lit's normal render() never reaches them on its own.
  // This is the one page-specific coupling in this file -- deliberately so: these filters only mean
  // anything next to a findings table, and findings.html is the one page that mounts one.
  updated() {
    const target = document.getElementById("findings-header-filters");
    if (target) render(this._renderHeaderFilters(), target);
  }

  // Severity, class and state all narrow the same list, so task 16.3 puts them in one row of the
  // header instead of splitting severity (chips) from class/state (a separate form below the
  // table) -- the split read as two unrelated filter bars rather than one filter. Every @event
  // binding below is an arrow function, never a bare method reference: this template is portalled
  // via lit-html's own standalone render() (imported at the top of this file), not LitElement's own
  // render path, so there is no eventContext binding `this` to the component inside the handler --
  // a bare `@change=${this._setClass}` would run with `this` set to the <select> itself.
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
    `;
  }

  render() {
    return html`
      <div class="peart-findings-head">
        <button
          class="peart-button peart-button--primary peart-findings-new" type="button"
          @click=${this._openCreate}
        >
          ${this.t("findingCreate.heading")}
        </button>
      </div>
      ${this._status === "loading"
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
      ${this._status === "ready" ? this._renderTable() : ""}
      ${this._editingId || this._creating
        ? html`
            <peart-finding-drawer
              finding-id=${this._editingId} engagement-id=${this.engagementId}
              ?creating=${this._creating} ?auto-edit=${!this._creating}
              ?open-on-load=${this._creating}
              highlight-fields=${(this._highlightFieldsByFindingId.get(this._editingId) ?? []).join(",")}
              @peart-finding-drawer-closed=${this._onEditorClosed}
            ></peart-finding-drawer>
          `
        : ""}
    `;
  }

  /** Opens the drawer on a finding that does not exist yet. The same drawer the rows open: what the
   * pentester is doing is writing a finding either way, and the two used to be different surfaces
   * on the same screen -- a table with an editor over it, and a permanent form below it. */
  async _openCreate() {
    this._editingId = "";
    this._creating = true;
    await this.updateComplete;
    /** @type {import("./finding-drawer.js").PeartFindingDrawer | null} */
    const drawer = this.querySelector("peart-finding-drawer");
    await drawer?.open();
  }

  _renderTable() {
    const classes = classLabels();
    const publications = publicationLabels();
    const verifications = verificationLabels();
    return html`
      ${this.formError(this._rowActionError)}
      <table class="peart-table peart-findings-table peart-table--zebra">
        <colgroup>
          <col class="peart-findings-col-actions">
          <col class="peart-findings-col-id">
          <col>
          <col class="peart-findings-col-class">
          <col class="peart-findings-col-severity">
          <col class="peart-findings-col-state">
          <col class="peart-findings-col-verification">
          <col class="peart-findings-col-updated">
          <col class="peart-findings-col-delete">
        </colgroup>
        <thead>
          <tr>
            <th></th>
            <th>${this.t("common.id")}</th>
            <th>${this.t("field.title")}</th>
            <th>${this.t("field.class")}</th>
            <th>${this.t("field.severity")}</th>
            <th>${this.t("findingsList.stateLabel")}</th>
            <th>${this.t("common.verificationLabel")}</th>
            <th>${this.t("common.updatedAt")}</th>
            <th class="peart-findings-view-toggle-cell">
              ${this._view === "recent" && this._items.length >= RECENT_LIMIT
                ? html`
                    <button type="button" class="peart-button--link peart-findings-show-full-list" @click=${this._showFullList}>
                      ${this.t("findingsList.showFullListLink")}
                    </button>
                  `
                : this._view === "full"
                ? html`
                    <button type="button" class="peart-button--link peart-findings-show-recent-only" @click=${this._showRecentOnly}>
                      ${this.t("findingsList.showRecentOnlyLink")}
                    </button>
                  `
                : ""}
            </th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (f) => html`
              <tr class="${f.is_overdue ? "peart-row--overdue" : ""} ${this._expandedIds.has(f.id) ? "peart-row--expanded" : ""}">
                <td>
                  <button
                    type="button" class="peart-button peart-button--secondary peart-findings-toggle-expand"
                    aria-expanded=${this._expandedIds.has(f.id)}
                    @click=${() => this._toggleExpand(f.id)}
                  >
                    ${this._expandedIds.has(f.id) ? this.t("findingsList.collapseButton") : this.t("findingsList.expandButton")}
                  </button>
                  <button
                    type="button" class="peart-button peart-button--secondary peart-findings-toggle-edit"
                    aria-haspopup="dialog"
                    @click=${() => this._openEditor(f.id)}
                  >
                    ${this.t("common.edit")}
                  </button>
                </td>
                <td>${f.display_id}</td>
                <td>${f.title}</td>
                <td>${classes[f.class] ?? f.class}</td>
                <td><peart-severity-badge severity=${f.severity_adjusted ?? f.severity}></peart-severity-badge></td>
                <td>
                  ${PUBLISHABLE_STATES.has(f.publication_state)
                    ? html`
                        <button
                          type="button" class="peart-button peart-button--secondary peart-findings-toggle-publish"
                          @click=${() => this._openPublishDialog(f.id)}
                        >
                          ${publications[f.publication_state]}
                        </button>
                      `
                    : publications[f.publication_state] ?? f.publication_state}
                  <!-- Mounted here, not in a colspan="9" sub-row: a <dialog> shown via showModal()
                       renders in the browser's own top layer regardless of where in the document it
                       sits, so this tiny cell is all the DOM room it ever needs. Kept mounted after
                       a successful publish flips f.publication_state (and so hides the button above)
                       until peart-finding-publish-dismissed actually closes it -- the pentester is
                       still meant to read the result panel that just appeared. -->
                  ${this._publishingIds.has(f.id)
                    ? html`<peart-finding-publish finding-id=${f.id} no-trigger></peart-finding-publish>`
                    : ""}
                </td>
                <td>${verifications[f.verification_status] ?? f.verification_status}</td>
                <td>${formatUpdatedAt(f.updated_at)}</td>
                <td>
                  ${f.publication_state === "draft"
                    ? html`
                        <button
                          type="button" class="peart-button peart-button--danger peart-findings-delete"
                          ?disabled=${this._deletingIds.has(f.id)}
                          @click=${() => this._delete(f)}
                        >
                          ${this.t("findingEditor.deleteButton")}
                        </button>
                      `
                    : ""}
                </td>
              </tr>
              ${this._expandedIds.has(f.id) ? this._renderExpandedRow(f.id) : ""}
            `,
          )}
        </tbody>
      </table>
      ${this._hasMore
        ? html`<button
            type="button"
            class="peart-button peart-button--secondary peart-findings-load-more"
            @click=${this._loadNextPage}
          >
            ${this.t("common.loadMore")}
          </button>`
        : ""}
    `;
  }

  /** @param {string} id */
  _renderExpandedRow(id) {
    return html`
      <tr class="peart-findings-expanded-row">
        <td colspan="9">
          ${this._expandedLoadingIds.has(id)
            ? html`<p>${this.t("findingsList.expandedLoading")}</p>`
            : this._expandedErrors.has(id)
            ? html`<p class="peart-field-error">${this._expandedErrors.get(id)}</p>`
            : this._expandedContent.has(id)
            ? this._renderExpandedContent(/** @type {import("../api.js").Finding} */ (this._expandedContent.get(id)))
            : ""}
        </td>
      </tr>
    `;
  }

  /** Fase 22's own "abrir do modo como ficaria no relatório final em pdf": a report-like heading
   * (h4/meta line) this method still owns directly, wrapping renderFindingContentSections's own
   * report-shaped body (see that function's own doc comment for why it looks the way it does).
   * renderFindingPentesterOnlySection deliberately renders as a sibling of the <article> below, not
   * a child of it, so this preview never implies pentester-only fields are part of the document the
   * client actually receives.
   * @param {import("../api.js").Finding} f */
  _renderExpandedContent(f) {
    const classes = classLabels();
    const severities = severityLabels();
    const verifications = verificationLabels();
    return html`
      <article class="peart-finding-preview">
        <h4>${f.display_id} — ${f.title}</h4>
        <p class="peart-finding-preview-meta">
          ${classes[f.class] ?? f.class}
          ·
          ${f.severity_adjusted
            ? html`${severities[f.severity] ?? f.severity} → ${severities[f.severity_adjusted] ?? f.severity_adjusted}`
            : severities[f.severity] ?? f.severity}
          ·
          ${verifications[f.verification_status] ?? f.verification_status}
        </p>
        ${renderFindingContentSections(f)}
      </article>
      ${renderFindingPentesterOnlySection(f)}
      <h4>${this.t("common.evidence")}</h4>
      <!-- readonly: a preview has no business offering the paste zone or the annotate/delete/redact
           controls the plain component always renders otherwise -- reporting this same "not
           editable here" inconsistency for evidence as for every field above it is what the Edit
           button (peart-finding-editor, which does carry a writable peart-evidence-annotator
           beside it) exists to resolve. -->
      <peart-evidence-annotator finding-id=${f.id} readonly></peart-evidence-annotator>
    `;
  }
}

customElements.define("peart-findings-list", PeartFindingsList);
