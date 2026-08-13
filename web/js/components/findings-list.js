// @ts-check
import { html } from "lit";
import { render } from "lit-html";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { classLabels, fieldLabels, publicationLabels, verificationLabels } from "../labels.js";
import { CONTENT_FIELD_KEYS } from "./finding-editor.js";
import "./severity-badge.js";
import "./list-state.js";
import "./evidence-annotator.js";
import "./finding-publish.js";

const SEVERITIES = ["critical", "high", "medium", "low", "info"];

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
const RECENT_LIMIT = 5;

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
    _editingIds: { state: true },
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
    this._editingIds = new Set();
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _reload's own "no engagement" branch calls this.t() straight
    // away, outside render(), so it needs the same catalog-ready guarantee BaseElement gives
    // render() itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    if (!this.engagementId) {
      this.engagementId = new URLSearchParams(location.search).get("engagement") || "";
    }
    this._reload();
    // finding-create.js dispatches this at document level (composed: true) once its own embedded
    // editor for a newly created finding is dismissed (task 15.6's follow-up): a reload is what
    // picks up the new row, wherever the default sort (display_id) happens to place it.
    this._onFindingCreated = () => this._reload();
    document.addEventListener("peart-finding-created", this._onFindingCreated);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener("peart-finding-created", this._onFindingCreated);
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

  /** @param {string} id */
  async _toggleExpand(id) {
    if (this._expandedIds.has(id)) {
      this._expandedIds = new Set([...this._expandedIds].filter((x) => x !== id));
      return;
    }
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

  /** Opens or closes an inline <peart-finding-editor> in place of id's own row, task 15.6's own
   * fix for a finding edit that used to always navigate to finding.html: the editor manages its
   * own read-only view, lock acquisition, saving and dirty tracking entirely by itself (it is the
   * exact same element finding.html mounts standalone), so embedding it here needs nothing new from
   * it. Closing reloads the whole list -- the one thing this wrapper does own -- since the outer
   * table row's own title/severity/state cells are FindingSummary fields the embedded editor's own
   * internal state never updates, and a stale row after a real edit would be a worse bug than the
   * navigation this task exists to remove.
   * @param {string} id */
  _toggleEditRow(id) {
    if (this._editingIds.has(id)) {
      this._editingIds = new Set([...this._editingIds].filter((x) => x !== id));
      this._reload();
      return;
    }
    this._editingIds = new Set([...this._editingIds, id]);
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
    `;
  }

  _renderTable() {
    const classes = classLabels();
    const publications = publicationLabels();
    const verifications = verificationLabels();
    return html`
      <table class="peart-table peart-findings-table">
        <colgroup>
          <col class="peart-findings-col-actions">
          <col class="peart-findings-col-id">
          <col>
          <col class="peart-findings-col-class">
          <col class="peart-findings-col-severity">
          <col class="peart-findings-col-state">
          <col class="peart-findings-col-verification">
          <col class="peart-findings-col-updated">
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
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (f) => html`
              <tr class=${f.is_overdue ? "peart-row--overdue" : ""}>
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
                    aria-expanded=${this._editingIds.has(f.id)}
                    @click=${() => this._toggleEditRow(f.id)}
                  >
                    ${this._editingIds.has(f.id) ? this.t("common.close") : this.t("common.edit")}
                  </button>
                </td>
                <td>${f.display_id}</td>
                <td>${f.title}</td>
                <td>${classes[f.class] ?? f.class}</td>
                <td><peart-severity-badge severity=${f.severity_adjusted ?? f.severity}></peart-severity-badge></td>
                <td>${publications[f.publication_state] ?? f.publication_state}</td>
                <td>${verifications[f.verification_status] ?? f.verification_status}</td>
                <td>${formatUpdatedAt(f.updated_at)}</td>
              </tr>
              ${this._editingIds.has(f.id)
                ? html`
                    <tr class="peart-findings-expanded-row">
                      <td colspan="8">
                        <peart-finding-editor finding-id=${f.id}></peart-finding-editor>
                        <peart-finding-publish finding-id=${f.id}></peart-finding-publish>
                        <h4>${this.t("common.evidence")}</h4>
                        <peart-evidence-annotator finding-id=${f.id}></peart-evidence-annotator>
                      </td>
                    </tr>
                  `
                : this._expandedIds.has(f.id)
                ? this._renderExpandedRow(f.id)
                : ""}
            `,
          )}
        </tbody>
      </table>
      ${this._view === "recent" && this._items.length >= RECENT_LIMIT
        ? html`<button
            type="button"
            class="peart-button peart-button--secondary peart-findings-show-full-list"
            @click=${this._showFullList}
          >
            ${this.t("findingsList.showFullListButton")}
          </button>`
        : ""}
      ${this._view === "full"
        ? html`<button
            type="button"
            class="peart-button peart-button--secondary peart-findings-show-recent-only"
            @click=${this._showRecentOnly}
          >
            ${this.t("findingsList.showRecentOnlyButton")}
          </button>`
        : ""}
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
        <td colspan="8">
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

  /** @param {import("../api.js").Finding} f */
  _renderExpandedContent(f) {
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
      <h4>${this.t("common.evidence")}</h4>
      <peart-evidence-annotator finding-id=${f.id}></peart-evidence-annotator>
    `;
  }
}

customElements.define("peart-findings-list", PeartFindingsList);
