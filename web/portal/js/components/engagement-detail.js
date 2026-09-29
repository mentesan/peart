// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import {
  severityLabels, classLabels, verificationLabels, reportFormatLabels, reportDocumentKindLabels,
} from "/js/labels.js";

/** Fase 23's own "o timezone do portal deve acompanhar o mesmo do browser": generated_at
 * (api/openapi-portal.yaml: format date-time) used to render as the raw RFC3339 string GET
 * /engagements/{id}/reports returns. Intl.DateTimeFormat with no explicit timeZone option already
 * resolves to the browser's own local time zone on its own -- but navigator.language, not undefined
 * (which resolves against the underlying OS/ICU default locale instead), is what has to be passed
 * explicitly for the date's own formatting to track the same signal i18n.js's own detectLocale
 * already reads for the interface text, since the two are not guaranteed to agree (found by actually
 * looking at a screenshot with the interface in Portuguese and this date still in English).
 * starts_on/ends_on/remediation_due_on/performed_on elsewhere in this element are format: date, a
 * plain calendar date with no time-of-day or time zone component to begin with, so none of them need
 * this same treatment.
 * @param {string} iso @returns {string} */
function formatGeneratedAt(iso) {
  try {
    return new Intl.DateTimeFormat(navigator.language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
  } catch {
    return iso;
  }
}

/**
 * PeartEngagementDetail is docs/ux-flows.md section 9 steps 3 and 6, one component since both tabs
 * share the same engagementId and the same "not found" failure mode: identification, scope,
 * assets, the published-findings list with its filters, and the reports tab with download and
 * hash. The engagement id comes from this page's own URL query string (?id=...), never embedded in
 * the page (CLAUDE.md invariant 16): a static shell carries no data of its own.
 *
 * A cross-client engagement id -- reaching another client's engagement directly by URL -- answers
 * not found from the API, rendered here as the same "not found" state a genuinely unknown id would
 * produce, docs/ux-flows.md section 9's own error rule.
 */
export class PeartEngagementDetail extends BaseElement {
  static properties = {
    _state: { state: true },
    _engagement: { state: true },
    _tab: { state: true },
    _findings: { state: true },
    _findingsState: { state: true },
    _findingsError: { state: true },
    _severityFilter: { state: true },
    _classFilter: { state: true },
    _verificationFilter: { state: true },
    _sortColumn: { state: true },
    _sortDescending: { state: true },
    _reports: { state: true },
    _reportsState: { state: true },
  };

  constructor() {
    super();
    /** @type {"loading"|"loaded"|"not-found"|"error"} */
    this._state = "loading";
    /** @type {import("/js/api.js").PortalEngagement | null} */
    this._engagement = null;
    /** @type {"findings"|"reports"} */
    this._tab = "findings";
    /** @type {import("/js/api.js").PortalFindingSummary[]} */
    this._findings = [];
    /** @type {"loading"|"loaded"|"error"} */
    this._findingsState = "loading";
    /** Catalogue key of whichever failure the findings list hit, empty until one does. */
    this._findingsError = "";
    this._severityFilter = "";
    this._classFilter = "";
    this._verificationFilter = "";
    /**
     * Which column orders the table, and in which direction.
     *
     * It starts on severity because that is what is already on the screen: the route returns the
     * list ordered worst-first (sortBySeverityThenDisplayID, in Go) and the table renders it in the
     * order it arrived. This used to start empty, meaning "whatever the server sent", and the
     * component was then describing a state the screen did not have -- no column marked, no
     * indicator, while severity was plainly doing the ordering. The first click on Severity set
     * that same order again and nothing moved, which is what a reader reported as the header not
     * working (task NOTHING-MOVES-THAT-THE-READER-DID-NOT-MOVE).
     *
     * Declaring it makes the first click on Severity invert, which is what a reader expects from a
     * column that is already sorting.
     * @type {"display_id"|"title"|"severity"|"class"|"verification_status"}
     */
    this._sortColumn = "severity";
    this._sortDescending = false;
    /** @type {import("/js/api.js").PortalReport[]} */
    this._reports = [];
    /** @type {"loading"|"loaded"|"error"} */
    this._reportsState = "loading";
  }

  get _engagementId() {
    return new URLSearchParams(window.location.search).get("id") ?? "";
  }

  connectedCallback() {
    super.connectedCallback();
    this._loadEngagement();
  }

  async _loadEngagement() {
    if (!this._engagementId) {
      this._state = "not-found";
      return;
    }
    try {
      this._engagement = await api.getEngagement(this._engagementId);
      this._state = "loaded";
      this._loadFindings();
    } catch (err) {
      this._state = err instanceof api.ApiError && err.status === 404 ? "not-found" : "error";
    }
  }

  async _loadFindings() {
    this._findingsState = "loading";
    this._findingsError = "";
    try {
      const pager = api.listFindings(this._engagementId, {
        severity: this._severityFilter ? [this._severityFilter] : undefined,
        class: this._classFilter || undefined,
        verification_status: this._verificationFilter || undefined,
      });
      // The whole list, every page of it, before anything is rendered. Sorting in the browser is
      // only honest because of this line: it sorts everything the reader can see, not the page that
      // happened to arrive (task THE-CLIENT-SEES-THE-WORST-FIRST-AND-CAN-REORDER).
      //
      // The server pages for real now (task WHAT-THE-LIST-LEAVES-OUT-IT-ANNOUNCES), which is what
      // makes this line load-bearing rather than decorative: it used to fetch one page from a
      // server that always said there were no more, and it now follows the cursor to the end. If a
      // screen ever renders incrementally instead of collecting first, the client-side sort starts
      // lying about a list it has only part of, and has to go with it.
      this._findings = await api.collectAllPages(pager);
      this._findingsState = "loaded";
    } catch (err) {
      // A 400 from this route is the server refusing a continuation token, for one of exactly two
      // reasons: the token did not survive its own checksum, or it was issued under different
      // filters. Neither is the list having changed -- publishing or withdrawing a finding changes
      // no filter, and since the cursor names a place rather than a count, a list that changes does
      // not disturb the walk at all (task THE-CURSOR-NAMES-A-PLACE-NOT-A-COUNT).
      //
      // So the message says what is true and invents no cause. It still gets its own sentence,
      // because the generic failure sends the reader looking for an outage when what this needs is
      // loading the list again.
      this._findingsError = err instanceof api.ApiError && err.status === 400
        ? "engagementDetail.findingsCouldNotContinue"
        : "engagementDetail.findingsLoadError";
      this._findingsState = "error";
    }
  }

  async _loadReports() {
    this._reportsState = "loading";
    try {
      this._reports = await api.listReports(this._engagementId);
      this._reportsState = "loaded";
    } catch {
      this._reportsState = "error";
    }
  }

  /** @param {"findings"|"reports"} tab */
  _selectTab(tab) {
    this._tab = tab;
    if (tab === "reports" && this._reportsState === "loading" && this._reports.length === 0) {
      this._loadReports();
    }
  }

  /** Automatic activation: an arrow key both moves focus and selects the tab it lands on, the WAI-ARIA
   * tabs pattern's own recommended behavior for a short, fixed set of tabs like this one (as opposed
   * to manual activation, where arrows only move focus and Enter/Space still selects). Enter/Space are
   * left alone here since the focused <button role="tab"> already activates on click for those.
   * @param {KeyboardEvent} event */
  async _onTabKeydown(event) {
    const order = /** @type {const} */ (["findings", "reports"]);
    const idx = order.indexOf(this._tab);
    /** @type {"findings"|"reports"|null} */
    let target = null;
    switch (event.key) {
      case "ArrowRight":
      case "ArrowDown":
        target = order[(idx + 1) % order.length];
        break;
      case "ArrowLeft":
      case "ArrowUp":
        target = order[(idx - 1 + order.length) % order.length];
        break;
      case "Home":
        target = order[0];
        break;
      case "End":
        target = order[order.length - 1];
        break;
      default:
        return;
    }
    event.preventDefault();
    this._selectTab(target);
    await this.updateComplete;
    /** @type {HTMLElement | null} */
    (this.querySelector("#tab-" + target))?.focus();
  }

  render() {
    if (this._state === "loading") {
      return html`<div class="peart-list-state">${this.t("engagementDetail.loading")}</div>`;
    }
    if (this._state === "not-found") {
      return html`<div class="peart-list-state peart-list-state--error">${this.t("engagementDetail.notFound")}</div>`;
    }
    if (this._state === "error") {
      return html`<div class="peart-list-state peart-list-state--error">${this.t("engagementDetail.loadError")}</div>`;
    }
    const e = /** @type {import("/js/api.js").PortalEngagement} */ (this._engagement);
    return html`
      <div class="peart-engagement-header">
        <h2>${e.code} — ${e.title}</h2>
        <div class="peart-engagement-meta">
          ${e.starts_on
            ? html`<span>${e.starts_on} ${this.t("engagementList.dateRangeSeparator")} ${e.ends_on ?? "—"}</span>`
            : ""}
          <span>${e.timezone}</span>
        </div>
        <p>${e.scope_text}</p>
        <ul class="peart-asset-list">
          ${e.assets.map((a) => html`<li>${a.name}</li>`)}
        </ul>
      </div>

      <div class="peart-tabs" role="tablist" @keydown=${this._onTabKeydown}>
        <button id="tab-findings" class="peart-tab" role="tab" aria-selected=${this._tab === "findings"}
          aria-controls="panel-findings" tabindex=${this._tab === "findings" ? "0" : "-1"}
          @click=${() => this._selectTab("findings")}>${this.t("common.findings")}</button>
        <button id="tab-reports" class="peart-tab" role="tab" aria-selected=${this._tab === "reports"}
          aria-controls="panel-reports" tabindex=${this._tab === "reports" ? "0" : "-1"}
          @click=${() => this._selectTab("reports")}>${this.t("common.reports")}</button>
      </div>

      ${this._tab === "findings"
        ? html`<div role="tabpanel" id="panel-findings" aria-labelledby="tab-findings">
            ${this._renderFindingsTab()}</div>`
        : html`<div role="tabpanel" id="panel-reports" aria-labelledby="tab-reports">
            ${this._renderReportsTab()}</div>`}
    `;
  }

  _renderFindingsTab() {
    const severities = severityLabels();
    const classes = classLabels();
    const verifications = verificationLabels();
    return html`
      <div class="peart-filter-bar">
        <label>
          ${this.t("field.severity")}
          <select @change=${(/** @type {Event} */ e) => {
            this._severityFilter = /** @type {HTMLSelectElement} */ (e.target).value;
            this._loadFindings();
          }}>
            <option value="">${this.t("common.allFeminine")}</option>
            ${Object.entries(severities).map(([v, l]) => html`<option value=${v}>${l}</option>`)}
          </select>
        </label>
        <label>
          ${this.t("field.class")}
          <select @change=${(/** @type {Event} */ e) => {
            this._classFilter = /** @type {HTMLSelectElement} */ (e.target).value;
            this._loadFindings();
          }}>
            <option value="">${this.t("common.allFeminine")}</option>
            ${Object.entries(classes).map(([v, l]) => html`<option value=${v}>${l}</option>`)}
          </select>
        </label>
        <label>
          ${this.t("engagementDetail.verificationStateLabel")}
          <select @change=${(/** @type {Event} */ e) => {
            this._verificationFilter = /** @type {HTMLSelectElement} */ (e.target).value;
            this._loadFindings();
          }}>
            <option value="">${this.t("common.allMasculine")}</option>
            ${Object.entries(verifications).map(([v, l]) => html`<option value=${v}>${l}</option>`)}
          </select>
        </label>
      </div>

      ${this._findingsState === "loading"
        ? html`<div class="peart-list-state">${this.t("engagementDetail.loadingFindings")}</div>`
        : this._findingsState === "error"
          ? html`<div class="peart-list-state peart-list-state--error">
              ${this.t(this._findingsError || "engagementDetail.findingsLoadError")}
            </div>`
          : this._findings.length === 0
            ? html`<div class="peart-list-state">${this.t("engagementDetail.findingsEmpty")}</div>`
            : html`
              <div class="peart-table-scroll">
              <table class="peart-table">
                <thead>
                  <tr>
                    ${this._sortableHeader("display_id", this.t("common.id"))}
                    ${this._sortableHeader("title", this.t("field.title"))}
                    ${this._sortableHeader("severity", this.t("field.severity"))}
                    ${this._sortableHeader("class", this.t("field.class"))}
                    ${this._sortableHeader("verification_status", this.t("common.verificationLabel"))}
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  ${this._sortedFindings().map((f) => html`
                    <tr>
                      <td>${f.display_id}</td>
                      <td>
                        <a href="/finding.html?id=${encodeURIComponent(f.id)}">${f.title}</a>
                        ${f.under_revision
                          ? html`<span class="peart-under-revision-badge">${this.t("engagementDetail.underRevision")}</span>`
                          : ""}
                      </td>
                      <td>
                        <span class="peart-severity-badge peart-severity-badge--${f.severity_adjusted ?? f.severity}">
                          ${severities[f.severity_adjusted ?? f.severity] ?? f.severity}
                        </span>
                      </td>
                      <td>${classes[f.class] ?? f.class}</td>
                      <td>${verifications[f.verification_status] ?? f.verification_status}</td>
                      <td><a href="/finding.html?id=${encodeURIComponent(f.id)}">${this.t("common.view")}</a></td>
                    </tr>
                  `)}
                </tbody>
              </table>
              </div>
            `}
    `;
  }

  /**
   * How bad each severity is, which is the order a reader needs and is not the order the labels sort
   * in. Built from the values the API sends, and kept next to the sort that uses it: sorting the
   * visible label as text would put "info" between "high" and "low" and read plausibly enough in a
   * quick visual check to survive one.
   */
  static SEVERITY_RANK = { critical: 0, high: 1, medium: 2, low: 3, info: 4 };

  /**
   * Sorts on the column the table is ordered by, over the whole list.
   *
   * There is no "unsorted" branch any more, and there is no path back to one: _sortColumn starts on
   * severity and _sortBy only ever assigns one of the five column names, so the empty case it used
   * to test for is unreachable. Its first pass reproduces the order the server already sent, which
   * is why nothing jumps on load.
   *
   * Severity compares by rank and everything else by its visible text, because what a reader sorting
   * "Class" means is the words they can see. The comparison is locale-aware for the same reason.
   *
   * Sorted on a copy: _findings is what the loader owns, and sorting it in place would make the
   * order depend on how many times this has run.
   * @returns {import("/js/api.js").PortalFindingSummary[]}
   */
  _sortedFindings() {
    const severities = severityLabels();
    const classes = classLabels();
    const verifications = verificationLabels();
    const rank = (/** @type {import("/js/api.js").PortalFindingSummary} */ f) => {
      const sev = f.severity_adjusted ?? f.severity;
      const r = PeartEngagementDetail.SEVERITY_RANK[sev];
      return r === undefined ? Object.keys(PeartEngagementDetail.SEVERITY_RANK).length : r;
    };
    const text = (/** @type {import("/js/api.js").PortalFindingSummary} */ f) => {
      switch (this._sortColumn) {
        case "display_id": return f.display_id ?? "";
        case "title": return f.title ?? "";
        case "class": return classes[f.class] ?? f.class ?? "";
        case "verification_status":
          return verifications[f.verification_status] ?? f.verification_status ?? "";
        default: return severities[f.severity_adjusted ?? f.severity] ?? "";
      }
    };
    const sorted = [...this._findings].sort((a, b) => {
      const cmp = this._sortColumn === "severity"
        ? rank(a) - rank(b)
        : text(a).localeCompare(text(b));
      // display_id breaks every tie, so two sorts of the same list agree with each other.
      return cmp !== 0 ? cmp : (a.display_id ?? "").localeCompare(b.display_id ?? "");
    });
    return this._sortDescending ? sorted.reverse() : sorted;
  }

  /** @param {"display_id"|"title"|"severity"|"class"|"verification_status"} column */
  _sortBy(column) {
    if (this._sortColumn === column) {
      this._sortDescending = !this._sortDescending;
      return;
    }
    this._sortColumn = column;
    this._sortDescending = false;
  }

  /**
   * One sortable column header. The header is a button rather than a cell with a click handler, so
   * it is reachable by keyboard and announced as the control it is, and aria-sort tells a screen
   * reader which column is ordering the table and in which direction.
   * @param {"display_id"|"title"|"severity"|"class"|"verification_status"} column
   * @param {string} label
   */
  _sortableHeader(column, label) {
    const active = this._sortColumn === column;
    const ariaSort = active ? (this._sortDescending ? "descending" : "ascending") : "none";
    return html`
      <th aria-sort=${ariaSort}>
        <button type="button" class="peart-sort-header ${active ? "peart-sort-header--active" : ""}"
          data-sort-column=${column} @click=${() => this._sortBy(column)}>
          ${label}
          <span class="peart-sort-indicator" aria-hidden="true">
            ${active ? (this._sortDescending ? "\u25BE" : "\u25B4") : ""}
          </span>
        </button>
      </th>
    `;
  }

  _renderReportsTab() {
    if (this._reportsState === "loading") {
      return html`<div class="peart-list-state">${this.t("engagementDetail.loadingReports")}</div>`;
    }
    if (this._reportsState === "error") {
      return html`<div class="peart-list-state peart-list-state--error">${this.t("engagementDetail.reportsLoadError")}</div>`;
    }
    if (this._reports.length === 0) {
      return html`<div class="peart-list-state">${this.t("engagementDetail.reportsEmpty")}</div>`;
    }
    const formats = reportFormatLabels();
    const kinds = reportDocumentKindLabels();
    return html`
      <div class="peart-table-scroll">
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("engagementDetail.documentHeader")}</th>
            <th>${this.t("engagementDetail.formatHeader")}</th><th>${this.t("engagementDetail.generatedAtHeader")}</th>
            <th>${this.t("engagementDetail.sizeHeader")}</th><th>SHA-256</th>
            <th>${this.t("engagementDetail.signedHeader")}</th><th></th>
          </tr>
        </thead>
        <tbody>
          ${this._reports.map((r) => html`
            <tr>
              <td>${kinds[r.document_kind] ?? r.document_kind}</td>
              <td>${formats[r.format] ?? r.format}</td>
              <td>${formatGeneratedAt(r.generated_at)}</td>
              <td>${r.size_bytes.toLocaleString()} ${this.t("engagementDetail.bytesSuffix")}</td>
              <td class="peart-report-hash">${r.sha256}</td>
              <td>${r.signed
                ? html`<span class="peart-signed-badge">
                    ${this.t("engagementDetail.signedBadge")} — ${r.signed_provider}, ${r.signed_at}
                  </span>`
                : ""}</td>
              <td><a href=${api.reportDownloadURL(r.id)}>${this.t("common.download")}</a></td>
            </tr>
          `)}
        </tbody>
      </table>
      </div>
    `;
  }
}
customElements.define("peart-engagement-detail", PeartEngagementDetail);
