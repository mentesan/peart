// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { countDeclarationsSince, lastSeenDeclaration } from "../declaration-watermark.js";
import { renderCrumbs } from "../crumbs.js";
import { engagementStatusLabels, severityLabels } from "../labels.js";
import "./list-state.js";
import "./engagement-detail.js";

/** SEVERITIES is the fixed order docs/security.md and tokens.css both already commit to. */
const SEVERITIES = ["critical", "high", "medium", "low", "info"];

/**
 * pending says that a panel read has not answered yet.
 *
 * undefined is the one value no answer can produce: a list comes back as an array, an object as an
 * object, and the methodology's own 404 as null. So the absence lives in the field itself instead of
 * in a parallel flag that could disagree with the data, and [] and null keep meaning exactly what
 * they meant before, "answered, and there is nothing".
 *
 * What this buys is the difference between not knowing and knowing there is nothing. Before it, the
 * constructor's [] was indistinguishable from an answered empty list, so every card claimed its own
 * emptiness from the first paint onwards and corrected itself when the read landed.
 * @param {unknown} value
 */
function pending(value) {
  return value === undefined;
}

/**
 * coverageTrackReserve holds the place of .peart-progress-track in the two coverage-tile states that
 * do not draw it: the pending one, and the resolved one of an engagement with no methodology bound.
 *
 * Task THE-COVERAGE-TILE-RESERVES-THE-BAR-IT-WILL-DRAW. .peart-kpis is a grid whose row is as tall
 * as its tallest tile, so the track appearing when the coverage reads answered grew the whole row and
 * moved every card below it. It says nothing on purpose: no text, no bar at zero per cent, and no
 * role, because a progressbar at zero asserts a measured coverage of zero, which is the lie the
 * previous chain removed. An empty div with no role contributes nothing to the accessibility tree;
 * aria-hidden is there to say that out loud to the next reader.
 */
function coverageTrackReserve() {
  return html`<div class="peart-progress-reserve" aria-hidden="true"></div>`;
}

/**
 * PENDING_MARK is what a figure shows while its own read is in flight. Not a zero, which reads as a
 * count, and not the dash the coverage KPI uses for "nothing bound", which is a measured absence.
 */
const PENDING_MARK = "…";

/**
 * PeartEngagementDashboard is what /engagement.html shows: an overview of one engagement, read-only,
 * that aggregates what the other screens own and links into them.
 *
 * The page used to be the editing surface itself (peart-engagement-detail: metadata, narrative
 * fields, report images, the asset table with its own CRUD, finding import, the danger zone). That
 * surface is not gone and did not change -- it is rendered, whole and untouched, inside this
 * element's own Settings drawer (task ENGAGEMENT-DASH-1, first of DASH-1..4, which will later split
 * that one drawer into focused ones). Hosting it rather than absorbing it is what makes this task
 * additive: 1162 lines of working editing behaviour keep working, and the dashboard arrives beside
 * them instead of through them.
 *
 * Every number here is read from an endpoint that already exists, and every number that cannot be
 * read is absent rather than estimated:
 *
 *   - Coverage counts execution-coverage rows in a tested status against the full grid the bound
 *     methodology implies -- every asset times every technique of every step, which is what "could
 *     have been tested" actually means for an engagement. Coverage is per (asset, step, technique)
 *     and GET .../execution-coverage takes one asset at a time, so this asks once per asset, which
 *     is also what gives the per-asset bars their own honest numerators.
 *   - Findings by severity aggregate GET .../findings, counting each finding once, with
 *     severity_adjusted taking precedence over severity -- the same effective severity every other
 *     rollup in this codebase uses. Deliberately not the execution rollup's by_technique severity
 *     counts: a finding linked to several techniques appears in several of those buckets, and
 *     summing them would double-count it into a number nobody can reconcile with the findings list.
 *   - Reports count versions and, separately, delivered ones, where delivered means released
 *     (released_at), the same meaning task REPORTS-POLISH settled on. No release means "none
 *     delivered yet", not a date.
 *   - Team is GET .../members, read-only. EngagementMember carries no role, so none is shown; there
 *     is no member-management screen in this product yet either, so "manage" opens Settings rather
 *     than pretending to an editor that does not exist.
 *
 * A methodology is optional (GET .../methodology answers 404 until one is bound), so everything
 * derived from it degrades to "no methodology bound" instead of to zero, which would read as "you
 * have tested nothing" rather than "there is nothing to test yet".
 *
 * Progress bar widths are data, so they are applied through the CSSOM in updated(), never as a
 * `style=` binding -- the CSP forbids inline style outright, and cockpit.js's own doc comment
 * explains the same mechanism it uses for the same reason.
 */
export class PeartEngagementDashboard extends BaseElement {
  static properties = {
    _status: { state: true },
    _errorMessage: { state: true },
    _engagement: { state: true },
    _client: { state: true },
    _assets: { state: true },
    _methodology: { state: true },
    _coverageByAsset: { state: true },
    _findings: { state: true },
    _reports: { state: true },
    _members: { state: true },
    _mountedSections: { state: true },
  };

  constructor() {
    super();
    this._engagementId = new URLSearchParams(window.location.search).get("id") ?? "";
    this._status = "loading";
    this._errorMessage = "";
    /** @type {import("../api.js").Engagement | null} */
    this._engagement = null;
    // Every panel field starts undefined, which is this component's word for "the read has not
    // answered": see pending's own comment. The cards read it to show a loading body instead of the
    // empty state they used to claim from the first paint onwards.
    /** @type {import("../api.js").Client | null | undefined} */
    this._client = undefined;
    /** @type {import("../api.js").Asset[] | undefined} */
    this._assets = undefined;
    /** @type {import("../api.js").MethodologyDetail | null | undefined} */
    this._methodology = undefined;
    /** @type {Map<string, import("../api.js").ExecutionCoverage[]> | undefined} asset id -> rows. */
    this._coverageByAsset = undefined;
    /** @type {import("../api.js").Finding[] | undefined} */
    this._findings = undefined;
    /** @type {import("../api.js").GeneratedReport[] | undefined} */
    this._reports = undefined;
    /** @type {import("../api.js").EngagementMember[] | undefined} */
    this._members = undefined;
    /**
     * Which drawers have been opened at least once. Each mounts its own peart-engagement-detail on
     * first open, never on page load: that element fetches its engagement, assets, installation
     * defaults and clone candidates the moment it connects, and most visits here are someone
     * reading the overview and leaving. Once mounted it stays mounted, so reopening is instant and
     * anything typed and not saved is still there.
     * @type {Set<string>}
     */
    this._mountedSections = new Set();
  }

  async connectedCallback() {
    await super.connectedCallback();
    this._load();
  }

  /** Applies every progress bar's own width through the CSSOM, cockpit.js's own approach. */
  updated() {
    for (const el of /** @type {NodeListOf<HTMLElement>} */ (this.querySelectorAll("[data-progress-pct]"))) {
      const pct = el.dataset.progressPct ?? "0";
      if (el.dataset.progressApplied === pct) continue;
      el.dataset.progressApplied = pct;
      el.style.setProperty("width", `${pct}%`);
    }
  }

  /**
   * The engagement itself has to load for this screen to mean anything; everything else is a panel
   * that can be missing. So the first call decides the page's own state and the rest settle
   * independently, each leaving its own card empty rather than failing the whole overview.
   */
  async _load() {
    if (!this._engagementId) {
      this._status = "error";
      this._errorMessage = this.t("dashboard.noEngagementSelected");
      return;
    }
    try {
      this._engagement = await api.getEngagement(this._engagementId);
      this._status = "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("dashboard.loadError"));
      return;
    }

    this._loadPanels();
    await this._openDrawerFromURL();
  }

  /** Every panel's own fetch. Separate from _load so a refresh can leave the page's own state, and
   * the URL-driven auto-open, alone -- see _onDrawerClosed for why that separation is load-bearing. */
  _loadPanels() {
    this._loadClient();
    this._loadFindings();
    this._loadReports();
    this._loadMembers();
    this._loadCoverage();
  }

  /**
   * Restores the clone flow's own promise (task CLONE-EDIT-AUTOOPEN, fixing a regression task
   * ENGAGEMENT-DASH-2 introduced): _cloneEngagement (engagement-detail.js) still navigates a fresh
   * clone to ?edit=1&clonedFrom=<source id>, but once this element replaced peart-engagement-detail
   * as what /engagement.html mounts directly, nobody read those params any more -- the detail
   * element they used to drive only mounts lazily, inside a drawer, on a click nothing here was
   * clicking. A person duplicating an engagement landed on the plain overview instead of task
   * CLONE-B2b's own promised edit form, with no error and nothing broken loudly enough to notice.
   *
   * Opens "edit" specifically, not "settings" (where the import picker CLONE-B2b also preselects
   * now lives, since ENGAGEMENT-DASH-2 split one surface into three): CLONE-B2b's own commit message
   * is explicit that edit=1's whole point was the title and dates fixed "before anything else", and
   * that section is also where the clone notice itself renders
   * (peart-engagement-detail#_renderEditSection). The import preselection was never about being the
   * first pixel on screen -- peart-engagement-detail reads the same clonedFrom out of the same URL
   * whenever it mounts (openInEditOnLoad/_clonedFromId, that element's own constructor), drawer
   * auto-opened or not, so it is already correctly primed by the time a person opens "settings" next;
   * nothing here duplicates that read.
   *
   * A bare edit=1 with no clonedFrom (a direct link, not a clone) opens the same drawer on its own
   * terms -- the param says what it says, with no clone-specific gate re-litigating it. Whether the
   * form inside is actually usable stays peart-engagement-detail's own call: this only opens the
   * drawer, the same one its own "Edit" button already opens by hand, so the edit permission gate
   * already proven there (TestEngagementDetailCloneButtonAdminOnlyOverBrowser, and PATCH
   * /engagements' own AdminOnly() server-side) is exactly as in effect here as it always was.
   *
   * Runs once, from _load, itself only ever called once per connectedCallback -- there is no
   * re-entry to guard against on a page with no client-side router (ADR 0014) to change this
   * element's own URL out from under it.
   */
  async _openDrawerFromURL() {
    const params = new URLSearchParams(window.location.search);
    if (params.get("edit") !== "1" && !params.get("clonedFrom")) return;
    await this.updateComplete;
    await this._openDrawer("edit");
  }

  async _loadClient() {
    try {
      const engagement = /** @type {import("../api.js").Engagement} */ (this._engagement);
      this._client = await api.getClient(engagement.client_id);
    } catch {
      this._client = null;
    }
  }

  async _loadFindings() {
    try {
      this._findings = await api.collectAllPages(api.listFindings(this._engagementId));
    } catch {
      this._findings = [];
    }
  }

  async _loadReports() {
    try {
      this._reports = await api.listGeneratedReports(this._engagementId);
    } catch {
      this._reports = [];
    }
  }

  async _loadMembers() {
    try {
      this._members = await api.listEngagementMembers(this._engagementId);
    } catch {
      this._members = [];
    }
  }

  /**
   * Assets, the bound methodology and one coverage read per asset. The methodology answering 404 is
   * the ordinary "nothing bound yet" state, not an error, and leaves the coverage panels saying so.
   */
  async _loadCoverage() {
    try {
      this._assets = await api.listAssets(this._engagementId);
    } catch {
      this._assets = [];
    }
    try {
      this._methodology = await api.getEngagementMethodology(this._engagementId);
    } catch {
      this._methodology = null;
      // The per-asset coverage reads below are never made on this path, so the map is answered and
      // empty rather than outstanding: a card left waiting on a read nobody will make waits forever.
      this._coverageByAsset = new Map();
      return;
    }

    const pairs = await Promise.all(
      this._assets.map(async (asset) => {
        try {
          return /** @type {const} */ ([asset.id, await api.listExecutionCoverage(this._engagementId, {
            asset_id: asset.id,
          })]);
        } catch {
          return /** @type {const} */ ([asset.id, []]);
        }
      }),
    );
    this._coverageByAsset = new Map(pairs);
  }

  // -------------------------------------------------------------------------------------------
  // Derived counts. Each returns null where the underlying data does not exist, so a caller renders
  // "not bound yet" instead of a zero that would read as a measurement.
  // -------------------------------------------------------------------------------------------

  /**
   * _techniquesPerAsset is how many techniques one pass over the methodology covers.
   *
   * Its two callers return null before reaching it when the methodology read has not answered, which
   * is why this one may read _methodology without a pending check of its own: the 0 it returns means
   * "answered, nothing bound", never "not measured yet".
   * @returns {number}
   */
  _techniquesPerAsset() {
    if (!this._methodology) return 0;
    return this._methodology.steps.reduce((total, step) => total + step.techniques.length, 0);
  }

  /** @param {import("../api.js").ExecutionCoverage[]} rows @returns {number} */
  _testedIn(rows) {
    return rows.filter((r) => r.status === "tested_no_finding" || r.status === "tested_with_finding").length;
  }

  /** @returns {{tested: number, total: number} | null} */
  _coverage() {
    if (pending(this._methodology) || pending(this._assets) || pending(this._coverageByAsset)) return null;
    const perAsset = this._techniquesPerAsset();
    if (!this._methodology || perAsset === 0 || this._assets.length === 0) return null;
    let tested = 0;
    for (const asset of this._assets) tested += this._testedIn(this._coverageByAsset.get(asset.id) ?? []);
    return { tested, total: perAsset * this._assets.length };
  }

  /** @param {import("../api.js").Asset} asset @returns {{tested: number, total: number} | null} */
  _assetCoverage(asset) {
    if (pending(this._methodology) || pending(this._coverageByAsset)) return null;
    const perAsset = this._techniquesPerAsset();
    if (perAsset === 0) return null;
    return { tested: this._testedIn(this._coverageByAsset.get(asset.id) ?? []), total: perAsset };
  }

  /**
   * _severityCounts counts each finding once, at its effective severity, or returns null while the
   * findings read has not answered: five zeros would read as a measured "no findings of any kind".
   * @returns {Record<string, number> | null}
   */
  _severityCounts() {
    if (pending(this._findings)) return null;
    /** @type {Record<string, number>} */
    const counts = { critical: 0, high: 0, medium: 0, low: 0, info: 0 };
    for (const f of this._findings) {
      const severity = f.severity_adjusted ?? f.severity;
      if (counts[severity] !== undefined) counts[severity] += 1;
    }
    return counts;
  }

  /** @param {number} tested @param {number} total @returns {number} */
  _pct(tested, total) {
    return total === 0 ? 0 : Math.round((tested / total) * 100);
  }

  /** @param {string} section */
  _drawer(section) {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector(`dialog[data-section="${section}"]`));
  }

  /** @param {string} section @returns {Element | null} */
  _engagementDetail(section) {
    return this.querySelector(`dialog[data-section="${section}"] peart-engagement-detail`);
  }

  /** @param {string} section */
  async _openDrawer(section) {
    if (!this._mountedSections.has(section)) {
      this._mountedSections = new Set([...this._mountedSections, section]);
      await this.updateComplete;
    } else if (section === "edit") {
      // Task ENGAGEMENT-EDIT-DRAWER-RESET: on every open after the drawer's first, the mounted
      // peart-engagement-detail is put back to the edit form, freshly reset -- the "if" branch above
      // (a fresh mount) already lands there on its own, through that element's own connectedCallback,
      // the moment its fetch resolves, so this only runs when there is a stale previous session to
      // reset. See resetForReopen's own doc comment for the full "why now, why not just re-render".
      /** @type {any} */ (this._engagementDetail(section))?.resetForReopen();
    }
    this._drawer(section)?.showModal();
  }

  /** @param {string} section */
  _closeDrawer(section) {
    this._drawer(section)?.close();
  }

  /**
   * Reloads what the cards show once a drawer that could have changed it is closed. Nothing did
   * this before: the drawers mount their own peart-engagement-detail, which reloads its own data
   * and tells nobody, so creating an asset and closing the drawer left the scope card still saying
   * the scope was empty until the page was reloaded by hand.
   *
   * Bound to the dialog's own close event rather than to the close button, because Escape and a
   * click on the backdrop close it too and would otherwise leave the same stale card behind.
   *
   * It refetches, and deliberately does not call _load: that one ends by opening whatever drawer the
   * URL asks for, so a clone landing on ?edit=1 would have its edit drawer spring back open the
   * instant the person closed it. The browser suite caught exactly that, in the clone flow's own
   * test, as a click that landed on the reopened drawer instead of on the button behind it.
   */
  async _onDrawerClosed() {
    try {
      this._engagement = await api.getEngagement(this._engagementId);
    } catch {
      // The drawer may have deleted it, or the network may be gone. Either way the panels below
      // report their own state, and replacing a readable page with an error on a close is worse.
    }
    this._loadPanels();
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("dashboard.loading")}></peart-list-state>`;
    }
    if (this._status === "error") {
      return html`<peart-list-state state="error" message=${this._errorMessage}></peart-list-state>`;
    }
    return html`
      ${this._renderCrumbs()}
      ${this._renderHero()}
      ${this._renderKpis()}
      ${this._renderCards()}
      ${this._renderDrawers()}
    `;
  }

  /**
   * _clientName is what the trail and the meta line call this engagement's client: the display name
   * once the read answers, the pending mark while it is in flight, and null when it answered that
   * there is no name to show.
   *
   * Task THE-CLIENT-SEGMENT-SAYS-PENDING-NOT-ABSENT. The three sites that read _client used to test
   * it for truth alone, so the window of the read looked exactly like the error path: no segment, no
   * client on the meta line. They are not the same claim. _loadClient assigns null only in its catch
   * and every engagement carries a client_id, so while the read is outstanding the right hypothesis
   * is that there will be a client and what is missing is its name -- which is what the mark says,
   * the same way the methodology and asset chips already say it.
   */
  _clientName() {
    if (pending(this._client)) return PENDING_MARK;
    return this._client ? this._client.display_name : null;
  }

  _renderCrumbs() {
    const engagement = /** @type {import("../api.js").Engagement} */ (this._engagement);
    /** @type {import("../crumbs.js").CrumbSegment[]} */
    const segments = [{ label: this.t("dashboard.crumbEngagements"), href: "/" }];
    const clientName = this._clientName();
    if (clientName !== null) segments.push({ label: clientName });
    segments.push({ label: engagement.title, sep: clientName !== null ? "—" : "/" });
    return renderCrumbs(segments, this.t("crumbs.label"));
  }

  _renderHero() {
    const engagement = /** @type {import("../api.js").Engagement} */ (this._engagement);
    const statuses = engagementStatusLabels();
    const window = [engagement.starts_on, engagement.ends_on].filter(Boolean).join(" – ");
    // Both chips are figures, so while their own read is in flight they answer with the pending mark
    // rather than with an absence nobody measured: the methodology dash means "nothing bound", and a
    // count of assets with no answer behind it would mean nothing at all.
    const methodologyChip = pending(this._methodology)
      ? PENDING_MARK
      : this._methodology
        ? this._methodology.title
        : "—";
    const assetChip = pending(this._assets) ? PENDING_MARK : `${this._assets.length} ${this._assetWord()}`;
    // Task DASHBOARD-HERO-COMPACT: client and test window used to sit on their own line
    // (.peart-hero-sub) between the title and the chip row -- three lines where two say the same
    // thing. Folded into the chip row's own leading segment instead, the same "plain text, then a
    // separator, then the badge cluster" shape the cockpit head's own compaction already settled on.
    const metaParts = [];
    const clientName = this._clientName();
    if (clientName !== null) metaParts.push(`${this.t("dashboard.clientLabel")}: ${clientName}`);
    if (window) metaParts.push(`${this.t("dashboard.windowLabel")}: ${window}`);
    return html`
      <header class="peart-hero">
        <div class="peart-hero-top">
          <div>
            <h2>${engagement.title}</h2>
            <div class="peart-hero-chips">
              ${metaParts.length
                ? html`
                    <span class="peart-hero-meta">${metaParts.join(" · ")}</span>
                    <span class="peart-crumbs-sep" aria-hidden="true">·</span>
                  `
                : ""}
              <span class="peart-status-badge peart-status-badge--brand">
                ${statuses[engagement.status] ?? engagement.status}
              </span>
              <span class="peart-report-chip">
                ${this.t("dashboard.methodologyLabel")}
                <span class="peart-report-hash">${methodologyChip}</span>
              </span>
              <span class="peart-report-chip">
                ${this.t("reportGenerate.profileSummaryLocale")}
                <span class="peart-report-hash">${engagement.report_locale}</span>
              </span>
              <span class="peart-report-chip">${assetChip}</span>
              ${!pending(this._findings) && this._newDeclarations() > 0
                ? html`<span class="peart-declaration-new" role="status">
                    ${this.t("dashboard.newDeclarations")}
                    <span class="peart-report-hash">${this._newDeclarations()}</span>
                  </span>`
                : ""}
            </div>
          </div>
          <div class="peart-hero-cta">
            <a class="peart-button peart-button--primary" href=${this._cockpitHref()}>
              ${this.t("dashboard.openCockpit")}
            </a>
            <a class="peart-button peart-button--secondary" href=${this._reportsHref()}>
              ${this.t("reportGenerate.generateButton")}
            </a>
            <button
              class="peart-button peart-button--secondary" type="button" data-drawer="edit"
              @click=${() => this._openDrawer("edit")}
            >
              ${this.t("dashboard.editButton")}
            </button>
            <button
              class="peart-button peart-button--secondary" type="button" data-drawer="settings"
              @click=${() => this._openDrawer("settings")}
            >
              ${this.t("dashboard.settingsButton")}
            </button>
          </div>
        </div>
      </header>
    `;
  }

  /** @returns {string} "asset" or "assets", since this catalogue has no plural machinery. */
  /**
   * How many findings carry a client declaration this browser has not looked at yet.
   *
   * Computed from the findings this screen already loaded, so it costs no extra read: the dashboard
   * collects every finding of the engagement for its own panels, and the declaration state and instant
   * now ride along on each one.
   *
   * Different from the engagement's own client_fix_declared_findings, which the server counts and which
   * answers a different question -- how many findings stand declared, not how many arrived since the
   * last visit. The watermark behind this one is a timestamp in localStorage, with the cost that
   * declaration-watermark.js records: a pentester on another machine sees the count full again.
   */
  _newDeclarations() {
    return countDeclarationsSince(this._findings, lastSeenDeclaration(this._engagementId));
  }

  _assetWord() {
    return this._assets.length === 1 ? this.t("dashboard.assetWord") : this.t("dashboard.assetsLabel");
  }

  _cockpitHref() {
    return "/cockpit.html?engagement=" + encodeURIComponent(this._engagementId);
  }

  _findingsHref() {
    return "/findings.html?engagement=" + encodeURIComponent(this._engagementId);
  }

  _reportsHref() {
    return "/reports.html?engagement=" + encodeURIComponent(this._engagementId);
  }

  /**
   * The KPI row, one method per tile. Each tile decides for itself whether its own reads have
   * answered, because they answer independently and a row that waited for all four would be the
   * barrier this task deliberately does not introduce.
   */
  _renderKpis() {
    return html`
      <div class="peart-kpis">
        ${this._renderCoverageKpi()}
        ${this._renderFindingsKpi()}
        ${this._renderAssetsKpi()}
        ${this._renderReportsKpi()}
      </div>
    `;
  }

  /**
   * The value and sub-line of a KPI whose own read has not answered. The sub-line is kept as an empty
   * element rather than dropped, so the tile has the shape it will have once the figure arrives.
   * @param {boolean} [reserveTrack] true for the coverage tile alone, which is the only one whose
   *   answer can draw a .peart-progress-track between the value and the sub-line. Passing it from the
   *   four tiles would reserve the gap in all of them and then shrink three when they answer, which
   *   is the same movement one tile further along.
   */
  _kpiPending(reserveTrack = false) {
    return html`
      <div class="peart-kpi-value">${PENDING_MARK}</div>
      ${reserveTrack ? coverageTrackReserve() : ""}
      <div class="peart-kpi-sub"></div>
    `;
  }

  _renderCoverageKpi() {
    const waiting = pending(this._assets) || pending(this._methodology) || pending(this._coverageByAsset);
    const coverage = this._coverage();
    return html`
      <div class="peart-kpi" aria-busy=${waiting ? "true" : "false"}>
        <div class="peart-kpi-label">${this.t("dashboard.kpiCoverage")}</div>
        ${waiting
          ? this._kpiPending(true)
          : coverage
            ? html`
                <div class="peart-kpi-value">${coverage.tested}<small>/${coverage.total}</small></div>
                <div
                  class="peart-progress-track" role="progressbar"
                  aria-valuenow=${coverage.tested} aria-valuemin="0" aria-valuemax=${coverage.total}
                  aria-label=${this.t("dashboard.techniquesTested")}
                >
                  <i data-progress-pct=${this._pct(coverage.tested, coverage.total)}></i>
                </div>
                <div class="peart-kpi-sub">${this.t("dashboard.techniquesTested")}</div>
              `
            : html`<div class="peart-kpi-value">—</div>
                ${coverageTrackReserve()}
                <div class="peart-kpi-sub">${this.t("dashboard.noMethodology")}</div>`}
      </div>
    `;
  }

  _renderFindingsKpi() {
    if (pending(this._findings)) {
      return html`
        <div class="peart-kpi" aria-busy="true">
          <div class="peart-kpi-label">${this.t("dashboard.kpiFindings")}</div>
          ${this._kpiPending()}
        </div>
      `;
    }
    const counts = /** @type {Record<string, number>} */ (this._severityCounts());
    const severities = severityLabels();
    return html`
      <div class="peart-kpi" aria-busy="false">
        <div class="peart-kpi-label">${this.t("dashboard.kpiFindings")}</div>
        <div class="peart-kpi-value">${this._findings.length}</div>
        <div class="peart-kpi-sub">
          ${SEVERITIES.filter((s) => counts[s] > 0)
            .map((s) => `${counts[s]} ${severities[s]}`)
            .join(" · ") || this.t("dashboard.noFindings")}
        </div>
      </div>
    `;
  }

  _renderAssetsKpi() {
    if (pending(this._assets)) {
      return html`
        <div class="peart-kpi" aria-busy="true">
          <div class="peart-kpi-label">${this.t("dashboard.kpiAssets")}</div>
          ${this._kpiPending()}
        </div>
      `;
    }
    return html`
      <div class="peart-kpi" aria-busy="false">
        <div class="peart-kpi-label">${this.t("dashboard.kpiAssets")}</div>
        <div class="peart-kpi-value">${this._assets.length}</div>
        <div class="peart-kpi-sub">${this._assets.map((a) => a.name).join(" · ")}</div>
      </div>
    `;
  }

  _renderReportsKpi() {
    if (pending(this._reports)) {
      return html`
        <div class="peart-kpi" aria-busy="true">
          <div class="peart-kpi-label">${this.t("common.reports")}</div>
          ${this._kpiPending()}
        </div>
      `;
    }
    const delivered = this._reports.filter((r) => r.released_at).length;
    return html`
      <div class="peart-kpi" aria-busy="false">
        <div class="peart-kpi-label">${this.t("common.reports")}</div>
        <div class="peart-kpi-value">${this._reports.length}</div>
        <div class="peart-kpi-sub">
          ${delivered > 0
            ? `${delivered} ${this.t("dashboard.deliveredLabel")}`
            : this.t("dashboard.noneDelivered")}
        </div>
      </div>
    `;
  }

  _renderCards() {
    return html`
      <div class="peart-card-grid">
        <div class="peart-card-col">
          ${this._renderAssetsCard()}
          ${this._renderFindingsCard()}
          ${this._renderMethodologyCard()}
        </div>
        <div class="peart-card-col">
          ${this._renderReportsCard()}
          ${this._renderTeamCard()}
        </div>
      </div>
    `;
  }

  /** @param {string} title @param {unknown} action @param {unknown} body */
  _card(title, action, body) {
    return html`
      <section class="peart-card">
        <div class="peart-card-head">
          <h3>${title}</h3>
          ${action}
        </div>
        <div class="peart-card-body">${body}</div>
      </section>
    `;
  }

  /**
   * The body a card shows while its own read is in flight.
   *
   * Its own markup rather than peart-list-state, which is the page-level shape: that one carries
   * var(--space-8) of vertical padding and a 1.5rem spinner, so inside a card body it stands three
   * times taller than the row it is standing in for, and a loading body taller than its answer moves
   * what is below the card instead of holding its place. This one is shaped like one
   * .peart-card-row, which is what the common case resolves to.
   *
   * The card's own head, and so its action, stays on screen throughout: what is unknown is the
   * content, never whether the card exists.
   * @param {string} message
   * @param {boolean} [oneRowTall] true for the card whose answer is a single .peart-card-row, which
   *   reserves that exact height so nothing below the card moves when the answer lands. Per card and
   *   not shared, because what is being reserved is that card's own resolved height.
   */
  _loadingBody(message, oneRowTall = false) {
    const classes = oneRowTall ? "peart-card-loading peart-card-loading--row" : "peart-card-loading";
    return html`
      <div class=${classes} role="status" aria-live="polite">
        <span class="peart-card-loading-spinner" aria-hidden="true"></span>
        <span>${message}</span>
      </div>
    `;
  }

  _renderAssetsCard() {
    const action = html`
      <button
        class="peart-button--link" type="button" data-drawer="assets"
        @click=${() => this._openDrawer("assets")}
      >
        ${this.t("dashboard.manageAssets")}
      </button>
    `;
    if (pending(this._assets)) {
      return this._card(
        this.t("dashboard.cardAssets"), action,
        this._loadingBody(this.t("dashboard.loadingAssets"), true),
      );
    }
    const body = this._assets.length === 0
      ? this._renderEmptyScope()
      : this._assets.map((asset) => {
          const coverage = this._assetCoverage(asset);
          return html`
            <div class="peart-card-row">
              <div>
                <div class="peart-card-row-title">
                  ${asset.name} <span class="peart-report-chip">${asset.kind}</span>
                </div>
                ${coverage
                  ? html`
                      <div class="peart-card-row-bar">
                        <span class="peart-progress-track">
                          <i data-progress-pct=${this._pct(coverage.tested, coverage.total)}></i>
                        </span>
                        <small>${coverage.tested}/${coverage.total}</small>
                      </div>
                    `
                  : ""}
              </div>
              <a href="${this._cockpitHref()}&asset=${encodeURIComponent(asset.id)}">
                ${this.t("dashboard.openInCockpit")}
              </a>
            </div>
          `;
        });
    return this._card(this.t("dashboard.cardAssets"), action, body);
  }

  /**
   * The scope card with nothing in it. It used to state the emptiness and stop there, which is what
   * a person met right after creating their first engagement -- a correct description of a state,
   * with no door. An engagement with no asset is inert: finding references asset_id and
   * execution_coverage is keyed by asset, so nothing can be recorded and nothing can be covered.
   *
   * The offer lives here rather than only in the card's own "manage assets" link because whoever is
   * reading "there is nothing here" is exactly who needs the door, and sending them to look
   * elsewhere is the thing that was reported. It opens the drawer that already creates assets: no
   * new route, no second form.
   */
  _renderEmptyScope() {
    return html`
      <div class="peart-card-empty-state">
        <p class="peart-card-empty">
          ${this.t("dashboard.noAssets")} ${this.t("dashboard.noAssetsConsequence")}
        </p>
        <button
          class="peart-button peart-button--secondary peart-card-empty-action" type="button"
          data-drawer="assets" @click=${() => this._openDrawer("assets")}
        >${this.t("dashboard.addFirstAsset")}</button>
      </div>
    `;
  }

  /**
   * The methodology card with nothing bound. The binding itself lives in the cockpit, and the
   * cockpit answers "no asset" before it ever offers the picker (peart-cockpit's own render checks
   * _status === "no-asset" first), so an invitation to bind shown while the scope is empty would
   * lead to a dead end -- the same defect this task exists to remove, moved one screen along.
   *
   * So the empty methodology card says which of the two is actually next. With an asset in scope it
   * offers the binding; without one it names the order instead of offering a door that is shut.
   * The wording says engagement, never asset: one methodology per engagement is a model decision
   * (engagement_methodology has engagement_id as its primary key).
   */
  _renderEmptyMethodology() {
    const canBind = this._assets.length > 0;
    return html`
      <div class="peart-card-empty-state">
        <p class="peart-card-empty">
          ${this.t("dashboard.noMethodology")}. ${this.t("dashboard.noMethodologyConsequence")}
        </p>
        ${canBind
          ? html`
              <a class="peart-button peart-button--secondary peart-card-empty-action"
                href=${this._cockpitHref()}
              >${this.t("dashboard.bindMethodology")}</a>
            `
          : html`<p class="peart-card-empty">${this.t("dashboard.methodologyNeedsAsset")}</p>`}
      </div>
    `;
  }

  /**
   * IMPORT-RETEST-DISCOVERABILITY: task ENGAGEMENT-DASH-2 split the one editing surface into three
   * drawers by the action that means each (see _renderDrawers's own comment), and put finding import
   * in Settings deliberately -- that commit's own message names it explicitly, alongside report
   * images and the danger zone, as "the material that is rare, heavy or irreversible". That placement
   * stands: this is not a relocation. What DASH-2 did not carry over was a way to FIND it from here --
   * the hero's own Settings button (below) opens the same drawer, but says nothing about retest, so
   * reaching the import picker meant already knowing it lives in Settings. Retest is a core pentest
   * activity, not backstage configuration, so the findings card -- not the hero -- is where a second,
   * task-named entry point belongs: it opens the very same Settings drawer, nothing new to keep in
   * step, with a label that says exactly where it goes. */
  _renderFindingsCard() {
    const action = html`
      <a href=${this._findingsHref()}>${this.t("dashboard.viewAll")}</a>
      ·
      <button
        class="peart-button--link peart-findings-card-import-link" type="button" data-drawer="settings"
        @click=${() => this._openDrawer("settings")}
      >
        ${this.t("importFindings.heading")}
      </button>
    `;
    if (pending(this._findings)) {
      return this._card(
        this.t("dashboard.cardFindings"), action, this._loadingBody(this.t("dashboard.loadingFindings")),
      );
    }
    const counts = /** @type {Record<string, number>} */ (this._severityCounts());
    const severities = severityLabels();
    const body = html`
      <div class="peart-sevtiles">
        ${SEVERITIES.map(
          (s) => html`
            <div class="peart-sevtile peart-sevtile--${s}">
              <div class="peart-sevtile-count">${counts[s]}</div>
              <div class="peart-sevtile-label">${severities[s]}</div>
            </div>
          `,
        )}
      </div>
    `;
    return this._card(this.t("dashboard.cardFindings"), action, body);
  }

  _renderMethodologyCard() {
    const action = html`<a href=${this._cockpitHref()}>${this.t("dashboard.openCockpit")}</a>`;
    const title = this.t("dashboard.cardMethodology");
    const loading = this._loadingBody(this.t("dashboard.loadingMethodology"));
    if (pending(this._methodology) || pending(this._assets)) {
      return this._card(title, action, loading);
    }
    if (!this._methodology) {
      return this._card(title, action, this._renderEmptyMethodology());
    }
    // The resolved body counts tested techniques per step out of the per-asset coverage rows, so it
    // waits for those reads as well: a step drawn at 0/N while they are in flight makes the same
    // claim this task removes, one card further in.
    if (pending(this._coverageByAsset)) {
      return this._card(title, action, loading);
    }
    const assetCount = this._assets.length;
    const body = this._methodology.steps.map((step) => {
      const total = step.techniques.length * assetCount;
      let tested = 0;
      for (const asset of this._assets) {
        const rows = this._coverageByAsset.get(asset.id) ?? [];
        const ids = new Set(step.techniques.map((tech) => tech.technique_id));
        tested += rows.filter(
          (r) => r.methodology_step_id === step.id && ids.has(r.technique_id) &&
            (r.status === "tested_no_finding" || r.status === "tested_with_finding"),
        ).length;
      }
      return html`
        <div class="peart-card-row peart-card-row--step">
          <span class="peart-step-pos">${String(step.position).padStart(2, "0")}</span>
          <span class="peart-step-title">${step.title}</span>
          <span class="peart-progress-track"><i data-progress-pct=${this._pct(tested, total)}></i></span>
          <small>${tested}/${total}</small>
        </div>
      `;
    });
    return this._card(this.t("dashboard.cardMethodology"), action, body);
  }

  _renderReportsCard() {
    const action = html`<a href=${this._reportsHref()}>${this.t("dashboard.generateNew")}</a>`;
    if (pending(this._reports)) {
      return this._card(
        this.t("common.reports"), action, this._loadingBody(this.t("dashboard.loadingReports")),
      );
    }
    const body = this._reports.length === 0
      ? html`<p class="peart-card-empty">${this.t("reportGenerate.reportsEmpty")}</p>`
      : this._reports.slice(0, 3).map(
          (r) => html`
            <div class="peart-card-row">
              <div>
                <div class="peart-card-row-title">${r.profile_name}</div>
                <div class="peart-card-row-meta">${r.generated_at.slice(0, 10)} · ${r.locale}</div>
              </div>
              <span class="peart-status-badge ${r.released_at ? "peart-status-badge--brand" : ""}">
                ${r.released_at ? this.t("dashboard.deliveredLabel") : (r.status ?? "")}
              </span>
            </div>
          `,
        );
    return this._card(this.t("common.reports"), action, body);
  }

  // The card's own action opens the members drawer, not Settings. Until task
  // THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT there was nowhere for it to go: no screen wrote
  // engagement_member at all, so "manage" led to the drawer that came closest and did not manage
  // this. Now it opens the one form that does.
  _renderTeamCard() {
    const action = html`
      <button
        class="peart-button--link" type="button" data-drawer="members"
        @click=${() => this._openDrawer("members")}
      >
        ${this.t("dashboard.manage")}
      </button>
    `;
    if (pending(this._members)) {
      return this._card(
        this.t("dashboard.cardTeam"), action, this._loadingBody(this.t("dashboard.loadingTeam")),
      );
    }
    // The row carries data-user-id so a reader -- a person scanning the card, or a test asserting
    // the label landed on the right person -- names the member rather than counting rows. The
    // mark is the same peart-status-dot the user roster uses, and the predicate is deactivated_at
    // rather than is_active: the roster asks "can this person sign in", which an invited account
    // and a lost device also answer no to, while this card asks "did somebody take their access
    // away", which is the only one of the three that means stop assigning them work (ADR 0025).
    //
    // It sits beside the title rather than inside it, in the row's own meta slot: the title is the
    // person's name and nothing else, which is what the card has always promised and what the
    // existing browser assertions read it for.
    const body = this._members.length === 0
      ? html`<p class="peart-card-empty">${this.t("dashboard.noMembers")}</p>`
      : this._members.map(
          (m) => html`<div class="peart-card-row" data-user-id=${m.user_id}>
            <div class="peart-card-row-title">${m.display_name}</div>
            ${m.deactivated_at === null
              ? ""
              : html`<span class="peart-card-row-meta peart-status-dot peart-status-dot--inactive"
                  >${this.t("members.deactivatedLabel")}</span
                >`}
          </div>`,
        );
    return this._card(this.t("dashboard.cardTeam"), action, body);
  }

  /**
   * Three drawers over the same editing surface, each asking it for one section (task
   * ENGAGEMENT-DASH-2). The surface itself did not move or change: peart-engagement-detail renders
   * the section it is told to, and each drawer mounts its own instance on first open.
   *
   * They are separate instances rather than one instance re-pointed, because a drawer that is open
   * is the only one anyone is looking at, and each reloads its own data when it mounts -- there is
   * no shared state between them to keep in step, and nothing to invalidate when one of them saves.
   */
  _renderDrawers() {
    return html`
      ${this._renderDrawer("edit", this.t("dashboard.editDrawerTitle"), true)}
      ${this._renderDrawer("assets", this.t("dashboard.assetsDrawerTitle"), true)}
      ${this._renderDrawer("members", this.t("members.heading"), true)}
      ${this._renderDrawer("settings", this.t("dashboard.settingsButton"), true)}
    `;
  }

  /** @param {string} section @param {string} title @param {boolean} wide */
  _renderDrawer(section, title, wide) {
    const titleId = `engagement-drawer-title-${section}`;
    return html`
      <dialog
        class="peart-drawer ${wide ? "peart-drawer--wide" : ""} peart-drawer--${section}"
        data-section=${section} aria-labelledby=${titleId}
        @close=${() => this._onDrawerClosed()}
      >
        <header class="peart-drawer-head">
          <h2 id=${titleId}>${title}</h2>
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${() => this._closeDrawer(section)}
          >&times;</button>
        </header>
        <div class="peart-drawer-body">
          ${this._mountedSections.has(section)
            ? html`<peart-engagement-detail section=${section}></peart-engagement-detail>`
            : ""}
        </div>
      </dialog>
    `;
  }

}
customElements.define("peart-engagement-dashboard", PeartEngagementDashboard);
