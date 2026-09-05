// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { engagementStatusLabels, severityLabels } from "../labels.js";
import { lastEngagementId } from "../nav-state.js";
import { formatRelativeTime } from "./reports-list.js";
import "./list-state.js";

/** @typedef {import("../api.js").SeverityCounts} SeverityCounts */
const SEVERITIES = /** @type {const} */ (["critical", "high", "medium", "low", "info"]);

/** @param {SeverityCounts} counts @returns {number} */
function severityTotal(counts) {
  return SEVERITIES.reduce((sum, sev) => sum + (counts[sev] ?? 0), 0);
}

/** Compacts an embedded methodology's own title for the portfolio row (task PAINEL-METHODOLOGY):
 * every bundled methodology's title ends in " Methodology" ("PEART Web Baseline Methodology",
 * "OWASP WSTG Methodology", "PEART API Methodology"), which the row's own limited width has no room
 * to spare on top of client name, coverage, findings and actions -- the suffix says nothing a
 * pentester scanning the list needs, since every row on this screen is itself already a methodology
 * name. Falls back to the whole title unchanged when it does not end that way (a user-authored
 * methodology's own title, free-form): the compaction is a display nicety, never a mutation of
 * data this element does not own, and the row's own title="" tooltip always carries the real,
 * uncompacted title regardless.
 * @param {string} title @returns {string} */
function compactMethodology(title) {
  const suffix = " Methodology";
  return title.endsWith(suffix) ? title.slice(0, -suffix.length) : title;
}

/**
 * PeartPortfolioDashboard is task PAINEL's own home for the portfolio: "o que pede minha atenção e
 * onde eu retomo," aggregated across every engagement scope allows, following
 * mockups/peart-painel.html's own layout (resume strip, KPI row, engagements left, attention plus
 * activity right). Every widget is exactly one GET /portfolio/dashboard response -- nothing here
 * computes or re-derives anything itself, including scope: the server-side handler already refuses
 * to widen a pentester's own view no matter what ?scope= this element sends.
 *
 * Mounted at "/" by web/js/pages/index.js, replacing <peart-engagement-panel> (task PAINEL): that
 * element's own lead-assignment and framework-adoption UI, its only capabilities this dashboard
 * does not also cover, moved to engagement.html instead, so nothing the interface offered before is
 * lost, only relocated.
 *
 * The resume strip reads nav-state.js's own lastEngagementId() -- the identical mechanism the
 * Cockpit nav item already uses to reopen a user's last engagement -- and sends it as
 * ?last_engagement=, letting the server hydrate it into a real title/client/coverage or omit it
 * entirely when it names nothing currently in scope; this element never decides "which engagement
 * was last" on its own.
 */
export class PeartPortfolioDashboard extends BaseElement {
  static properties = {
    _status: { state: true },
    /** @type {import("../api.js").PortfolioDashboard | null} */
    _dashboard: { state: true },
    _scope: { state: true },
    _isAdmin: { state: true },
    _clients: { state: true },
    _clientId: { state: true },
    _title: { state: true },
    _creating: { state: true },
    _createError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {import("../api.js").PortfolioDashboard | null} */
    this._dashboard = null;
    /** @type {"all"|"mine"} */
    this._scope = "all";
    this._isAdmin = false;
    /** @type {import("../api.js").Client[]} */
    this._clients = [];
    this._clientId = "";
    this._title = "";
    this._creating = false;
    this._createError = "";
  }

  /** Applies every coverage bar's own width and every severity segment's own flex through the
   * CSSOM, never a `style=` binding: the CSP forbids inline style outright, the same mechanism
   * engagement-dashboard.js's own updated() already uses for its per-asset coverage bars
   * (data-progress-pct), extended here to data-flex for the severity mini-bars' own segments. */
  updated() {
    for (const el of /** @type {NodeListOf<HTMLElement>} */ (this.querySelectorAll("[data-progress-pct]"))) {
      const pct = el.dataset.progressPct ?? "0";
      if (el.dataset.progressApplied === pct) continue;
      el.dataset.progressApplied = pct;
      el.style.setProperty("width", `${pct}%`);
    }
    for (const el of /** @type {NodeListOf<HTMLElement>} */ (this.querySelectorAll("[data-flex]"))) {
      const flex = el.dataset.flex ?? "0";
      if (el.dataset.flexApplied === flex) continue;
      el.dataset.flexApplied = flex;
      el.style.setProperty("flex", flex);
    }
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
      if (this._isAdmin) {
        this._clients = await api.collectAllPages(api.listClients());
        this._clientId = this._clients[0]?.id ?? "";
      }
    } catch {
      // No session at all: PeartHeaderIdentity's own guard redirects to /login.html; this element
      // just leaves the create button hidden, the same as a pentester session would.
    }
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._dashboard = await api.getPortfolioDashboard({
        scope: this._scope, last_engagement: lastEngagementId() ?? undefined,
      });
      this._status = "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {Event} event */
  _changeScope(event) {
    this._scope = /** @type {HTMLSelectElement} */ (event.target).value === "mine" ? "mine" : "all";
    this._load();
  }

  _openCreateDialog() {
    this._createError = "";
    this._title = "";
    /** @type {HTMLDialogElement | null} */
    (this.querySelector(".peart-portfolio-create-dialog"))?.showModal();
  }

  _closeCreateDialog() {
    /** @type {HTMLDialogElement | null} */
    (this.querySelector(".peart-portfolio-create-dialog"))?.close();
  }

  /** @param {SubmitEvent} event */
  async _submitCreate(event) {
    event.preventDefault();
    this._createError = "";
    this._creating = true;
    try {
      const created = await api.createEngagement({ client_id: this._clientId, title: this._title });
      this._closeCreateDialog();
      // No notify() here (task BROWSER-SUITE-GREEN): the redirect right after is immediate, and even
      // awaiting notify()'s own full commit to the DOM first still left no real window for a person
      // -- or chromedp -- to ever see the toast before the whole page it was on is gone. The
      // destination itself, the new engagement's own detail page, is the confirmation, the same
      // "navigates away immediately, nothing left to notify about" reasoning _cloneEngagement,
      // _purgeEngagement and _discardDuplicate (engagement-detail.js) already apply.
      window.location.href = `/engagement.html?id=${encodeURIComponent(created.id)}`;
    } catch (err) {
      this._createError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creating = false;
    }
  }

  render() {
    return html`
      <div class="peart-portfolio-resume-row">
        ${this._status === "ready" && this._dashboard?.resume ? this._renderResume(this._dashboard.resume) : ""}
        ${this._renderActions()}
      </div>
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("portfolio.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error" message=${this.t("portfolio.loadError")} @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "ready" && this._dashboard ? this._renderReady(this._dashboard) : ""}
      ${this._isAdmin ? this._renderCreateDialog() : ""}
    `;
  }

  /** The scope filter and "+ Novo engajamento" -- task PAINEL-ADJUST-1 moves these beside the resume
   * card instead of a page head above it, which is what made "Painel" read twice on screen (the
   * shell's own topbar label, then this section's own heading, task PAINEL-ADJUST-1 removes). Kept
   * unconditional of _status, same as before this task: an operator can still filter or start a new
   * engagement while the rest of the dashboard is loading or has failed to. */
  _renderActions() {
    return html`
      <div class="peart-portfolio-actions">
        <select class="peart-portfolio-scope" aria-label=${this.t("portfolio.scopeLabel")} @change=${this._changeScope}>
          <option value="all" ?selected=${this._scope === "all"}>${this.t("portfolio.scopeAll")}</option>
          <option value="mine" ?selected=${this._scope === "mine"}>${this.t("portfolio.scopeMine")}</option>
        </select>
        ${this._isAdmin
          ? html`
              <button class="peart-button peart-button--primary" type="button" @click=${this._openCreateDialog}>
                ${this.t("portfolio.newEngagementButton")}
              </button>
            `
          : ""}
      </div>
    `;
  }

  /** @param {import("../api.js").PortfolioDashboard} d */
  _renderReady(d) {
    return html`
      ${this._renderKPIs(d.kpis)}
      <div class="peart-portfolio-cols">
        <div class="peart-portfolio-col">${this._renderEngagements(d.engagements)}</div>
        <div class="peart-portfolio-col">
          ${this._renderAttention(d.attention)}
          ${this._renderActivity(d.activity)}
        </div>
      </div>
    `;
  }

  /** @param {import("../api.js").PortfolioResume} r */
  _renderResume(r) {
    return html`
      <div class="peart-portfolio-resume">
        <div>
          <div class="peart-portfolio-resume-kicker">${this.t("portfolio.resumeHeading")}</div>
          <div class="peart-portfolio-resume-title">${r.engagement_title}</div>
          <div class="peart-portfolio-resume-caption">
            ${r.client_name} · ${formatRelativeTime(r.last_activity_at)}
            ${r.coverage_total > 0 ? html` · ${r.coverage_tested}/${r.coverage_total}` : ""}
          </div>
        </div>
        <span class="peart-portfolio-resume-grow"></span>
        <a class="peart-button peart-button--primary" href="/cockpit.html?engagement=${encodeURIComponent(r.engagement_id)}">
          ${this.t("portfolio.resumeOpenButton")}
        </a>
      </div>
    `;
  }

  /** @param {import("../api.js").PortfolioKPIs} kpis */
  _renderKPIs(kpis) {
    const byStatus = kpis.engagements_by_status;
    const planning = byStatus.planning ?? 0;
    const inProgress = byStatus.in_progress ?? 0;
    const reporting = byStatus.reporting ?? 0;
    const reviewing = Math.max(0, reporting - kpis.ready_to_release_engagements);
    const activeTotal = planning + inProgress + reporting;
    const statusLabels = engagementStatusLabels();
    return html`
      <div class="peart-portfolio-kpi-grid">
        <div class="peart-portfolio-kpi">
          <div class="peart-portfolio-kpi-label">${this.t("portfolio.kpiActiveEngagements")}</div>
          <div class="peart-portfolio-kpi-value">${activeTotal}</div>
          <div class="peart-portfolio-kpi-sub">
            ${inProgress} ${statusLabels.in_progress?.toLowerCase() ?? ""} ·
            ${reviewing} ${this.t("portfolio.kpiReviewingSuffix")} ·
            ${kpis.ready_to_release_engagements} ${this.t("portfolio.kpiReadyToReleaseSuffix")}
          </div>
        </div>
        <div class="peart-portfolio-kpi">
          <div class="peart-portfolio-kpi-label">${this.t("portfolio.kpiOpenFindings")}</div>
          <div class="peart-portfolio-kpi-value">${kpis.open_findings_total}</div>
          ${this._renderSeverityBar(kpis.open_findings_by_severity)}
        </div>
        <div class="peart-portfolio-kpi">
          <div class="peart-portfolio-kpi-label">${this.t("portfolio.kpiOverdueRetests")}</div>
          <div class="peart-portfolio-kpi-value">${kpis.overdue_retest_count}</div>
        </div>
        <div class="peart-portfolio-kpi">
          <div class="peart-portfolio-kpi-label">${this.t("portfolio.kpiReportsToRelease")}</div>
          <div class="peart-portfolio-kpi-value">${kpis.reports_ready_to_release}</div>
        </div>
      </div>
    `;
  }

  /** @param {SeverityCounts} counts */
  _renderSeverityBar(counts) {
    const total = severityTotal(counts);
    if (total === 0) return "";
    const labels = severityLabels();
    const title = SEVERITIES.filter((sev) => counts[sev] > 0)
      .map((sev) => `${counts[sev]} ${labels[sev]}`)
      .join(" · ");
    return html`
      <div class="peart-portfolio-sevbar" title=${title}>
        ${SEVERITIES.filter((sev) => counts[sev] > 0).map(
          (sev) => html`<span class="peart-portfolio-sevbar-${sev}" data-flex=${counts[sev]}></span>`,
        )}
      </div>
    `;
  }

  /** @param {import("../api.js").PortfolioEngagement[]} items */
  _renderEngagements(items) {
    const statusLabels = engagementStatusLabels();
    return html`
      <section class="peart-card peart-portfolio-engagements-card">
        <div class="peart-card-head"><h3>${this.t("portfolio.engagementsHeading")}</h3></div>
        <div class="peart-card-body">
          ${items.length === 0
            ? html`<p class="peart-card-empty">${this.t("portfolio.engagementsEmpty")}</p>`
            : items.map((e) => this._renderEngagementRow(e, statusLabels))}
        </div>
      </section>
    `;
  }

  /**
   * @param {import("../api.js").PortfolioEngagement} e
   * @param {Record<string, string>} statusLabels
   */
  _renderEngagementRow(e, statusLabels) {
    const statusText = e.ready_to_release
      ? this.t("portfolio.readyToReleaseStatus")
      : statusLabels[e.status] ?? e.status;
    const coveragePct = e.coverage_total > 0 ? Math.round((e.coverage_tested / e.coverage_total) * 100) : 0;
    return html`
      <div class="peart-portfolio-eng">
        <div class="peart-portfolio-eng-top">
          <div class="peart-portfolio-eng-top-main">
            <span class="peart-portfolio-eng-title">${e.title}</span>
            <span class="peart-portfolio-eng-client">${e.client_name}</span>
            ${e.methodology_title
              ? html`<span class="peart-portfolio-eng-methodology" title=${e.methodology_title}>
                  ${compactMethodology(e.methodology_title)}
                </span>`
              : ""}
          </div>
          <div class="peart-portfolio-eng-top-side">
            ${e.test_window_end
              ? html`<span class="peart-portfolio-eng-window">${e.test_window_end.slice(0, 10)}</span>`
              : ""}
            <div class="peart-portfolio-eng-actions">
              <a
                class="peart-action-link peart-portfolio-eng-open"
                href="/engagement.html?id=${encodeURIComponent(e.id)}"
              >${this.t("panel.detailLink")}</a>
              <a
                class="peart-action-link peart-portfolio-eng-open"
                href="/cockpit.html?engagement=${encodeURIComponent(e.id)}"
              >${this.t("panel.cockpitLink")} →</a>
            </div>
          </div>
        </div>
        <div class="peart-portfolio-eng-bottom">
          <span class="peart-status-badge ${e.ready_to_release ? "peart-status-badge--brand" : ""}">${statusText}</span>
          ${e.coverage_total > 0
            ? html`
                <span class="peart-portfolio-eng-cov">
                  <span class="peart-portfolio-eng-cov-track">
                    <i data-progress-pct=${coveragePct}></i>
                  </span>
                  <small>${e.coverage_tested}/${e.coverage_total}</small>
                </span>
              `
            : ""}
          <span class="peart-portfolio-eng-findings">
            ${this._renderSeverityBar(e.severity_counts)}
            <small>${e.findings_total} ${this.t("common.findings").toLowerCase()}</small>
          </span>
        </div>
      </div>
    `;
  }

  /** @param {import("../api.js").PortfolioAttentionItem[]} items */
  _renderAttention(items) {
    return html`
      <section class="peart-card">
        <div class="peart-card-head"><h3>${this.t("portfolio.attentionHeading")}</h3></div>
        <div class="peart-card-body">
          ${items.length === 0
            ? html`<p class="peart-card-empty">${this.t("portfolio.attentionEmpty")}</p>`
            : items.map((item) => this._renderAttentionItem(item))}
        </div>
      </section>
    `;
  }

  /** @param {import("../api.js").PortfolioAttentionItem} item */
  _renderAttentionItem(item) {
    /** @type {{iconClass: string, title: string, meta: string, href: string, linkLabel: string}} */
    let shape;
    switch (item.kind) {
      case "overdue_retest":
        shape = {
          iconClass: "crit", title: this.t("portfolio.attentionOverdueRetest"),
          meta: `${item.title} · ${item.engagement_title} — ${item.client_name}`,
          href: `/findings.html?engagement=${encodeURIComponent(item.engagement_id)}`,
          linkLabel: this.t("portfolio.attentionRetestLink"),
        };
        break;
      case "no_disposition":
        shape = {
          iconClass: "warn", title: `${item.detail} ${this.t("portfolio.attentionNoDispositionSuffix")}`,
          meta: `${item.engagement_title} — ${item.client_name}`,
          href: `/findings.html?engagement=${encodeURIComponent(item.engagement_id)}`,
          linkLabel: this.t("portfolio.attentionReviewLink"),
        };
        break;
      case "report_to_release":
        shape = {
          iconClass: "info", title: this.t("portfolio.attentionReportToRelease"),
          meta: `${item.engagement_title} — ${item.client_name}`,
          href: `/reports.html?engagement=${encodeURIComponent(item.engagement_id)}`,
          linkLabel: this.t("portfolio.attentionReleaseLink"),
        };
        break;
      case "window_ending":
      default:
        shape = {
          iconClass: "warn", title: this.t("portfolio.attentionWindowEnding"),
          meta: `${item.engagement_title} — ${item.client_name} · ${item.detail.slice(0, 10)}`,
          href: `/cockpit.html?engagement=${encodeURIComponent(item.engagement_id)}`,
          linkLabel: this.t("portfolio.attentionOpenLink"),
        };
    }
    return html`
      <div class="peart-portfolio-att">
        <span class="peart-portfolio-att-ico peart-portfolio-att-ico--${shape.iconClass}"></span>
        <div>
          <div class="peart-portfolio-att-title">${shape.title}</div>
          <div class="peart-portfolio-att-meta">${shape.meta}</div>
        </div>
        <a class="peart-action-link peart-portfolio-att-go" href=${shape.href}>${shape.linkLabel} →</a>
      </div>
    `;
  }

  /** @param {import("../api.js").PortfolioActivityItem[]} items */
  _renderActivity(items) {
    return html`
      <section class="peart-card">
        <div class="peart-card-head"><h3>${this.t("portfolio.activityHeading")}</h3></div>
        <div class="peart-card-body">
          ${items.length === 0
            ? html`<p class="peart-card-empty">${this.t("portfolio.activityEmpty")}</p>`
            : items.map((item) => this._renderActivityItem(item))}
        </div>
      </section>
    `;
  }

  /** @param {import("../api.js").PortfolioActivityItem} item */
  _renderActivityItem(item) {
    const actor = item.actor_display_name || this.t("portfolio.activityUnknownActor");
    /** @type {string} */
    let verb;
    switch (item.kind) {
      case "finding_published":
        verb = this.t("portfolio.activityPublished");
        break;
      case "report_frozen":
        verb = this.t("portfolio.activityFrozeReport");
        break;
      case "retest_recorded":
        verb = this.t("portfolio.activityRecordedRetest");
        break;
      case "finding_created":
      default:
        verb = this.t("portfolio.activityCreatedFinding");
    }
    return html`
      <div class="peart-portfolio-act-item">
        <span class="peart-portfolio-act-dot"></span>
        <div>
          <div class="peart-portfolio-act-text"><b>${actor}</b> ${verb} <b>${item.subject}</b></div>
          <div class="peart-portfolio-act-who">${item.engagement_title} — ${item.client_name}</div>
        </div>
        <span class="peart-portfolio-act-when">${formatRelativeTime(item.occurred_at)}</span>
      </div>
    `;
  }

  _renderCreateDialog() {
    return html`
      <dialog class="peart-finding-publish-dialog peart-portfolio-create-dialog">
        <form @submit=${this._submitCreate}>
          <h3>${this.t("portfolio.newEngagementButton")}</h3>
          ${this.formError(this._createError)}
          <div class="peart-field">
            <label for="portfolio-create-client">${this.t("panel.clientLabel")}</label>
            <select
              id="portfolio-create-client" required
              @change=${(/** @type {Event} */ ev) => { this._clientId = /** @type {HTMLSelectElement} */ (ev.target).value; }}
            >
              ${this._clients.map(
                (c) => html`<option value=${c.id} ?selected=${c.id === this._clientId}>${c.display_name}</option>`,
              )}
            </select>
          </div>
          <div class="peart-field">
            <label for="portfolio-create-title">${this.t("field.title")}</label>
            <input
              id="portfolio-create-title" type="text" required
              .value=${this._title}
              @input=${(/** @type {InputEvent} */ ev) => { this._title = /** @type {HTMLInputElement} */ (ev.target).value; }}
            >
          </div>
          <div class="peart-finding-publish-dialog-actions">
            <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
              ${this.t("common.save")}
            </button>
            <button class="peart-button peart-button--secondary" type="button" @click=${this._closeCreateDialog}>
              ${this.t("common.dismiss")}
            </button>
          </div>
        </form>
      </dialog>
    `;
  }
}
customElements.define("peart-portfolio-dashboard", PeartPortfolioDashboard);
