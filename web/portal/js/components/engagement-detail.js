// @ts-check
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { SEVERITY_LABELS, CLASS_LABELS, VERIFICATION_LABELS, REPORT_FORMAT_LABELS } from "/js/labels.js";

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
    _severityFilter: { state: true },
    _classFilter: { state: true },
    _verificationFilter: { state: true },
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
    this._severityFilter = "";
    this._classFilter = "";
    this._verificationFilter = "";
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
    try {
      const pager = api.listFindings(this._engagementId, {
        severity: this._severityFilter ? [this._severityFilter] : undefined,
        class: this._classFilter || undefined,
        verification_status: this._verificationFilter || undefined,
      });
      this._findings = await api.collectAllPages(pager);
      this._findingsState = "loaded";
    } catch {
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

  render() {
    if (this._state === "loading") {
      return html`<div class="peart-list-state">Carregando engajamento…</div>`;
    }
    if (this._state === "not-found") {
      return html`<div class="peart-list-state peart-list-state--error">Engajamento não encontrado.</div>`;
    }
    if (this._state === "error") {
      return html`<div class="peart-list-state peart-list-state--error">Falha ao carregar o engajamento.</div>`;
    }
    const e = /** @type {import("/js/api.js").PortalEngagement} */ (this._engagement);
    return html`
      <div class="peart-engagement-header">
        <h2>${e.code} — ${e.title}</h2>
        <div class="peart-engagement-meta">
          ${e.starts_on ? html`<span>${e.starts_on} a ${e.ends_on ?? "—"}</span>` : ""}
          <span>${e.timezone}</span>
        </div>
        <p>${e.scope_text}</p>
        <ul class="peart-asset-list">
          ${e.assets.map((a) => html`<li>${a.name}</li>`)}
        </ul>
      </div>

      <div class="peart-tabs" role="tablist">
        <button class="peart-tab" role="tab" aria-selected=${this._tab === "findings"}
          @click=${() => this._selectTab("findings")}>Achados</button>
        <button class="peart-tab" role="tab" aria-selected=${this._tab === "reports"}
          @click=${() => this._selectTab("reports")}>Relatórios</button>
      </div>

      ${this._tab === "findings" ? this._renderFindingsTab() : this._renderReportsTab()}
    `;
  }

  _renderFindingsTab() {
    return html`
      <div class="peart-filter-bar">
        <label>
          Severidade
          <select @change=${(/** @type {Event} */ e) => {
            this._severityFilter = /** @type {HTMLSelectElement} */ (e.target).value;
            this._loadFindings();
          }}>
            <option value="">Todas</option>
            ${Object.entries(SEVERITY_LABELS).map(([v, l]) => html`<option value=${v}>${l}</option>`)}
          </select>
        </label>
        <label>
          Classe
          <select @change=${(/** @type {Event} */ e) => {
            this._classFilter = /** @type {HTMLSelectElement} */ (e.target).value;
            this._loadFindings();
          }}>
            <option value="">Todas</option>
            ${Object.entries(CLASS_LABELS).map(([v, l]) => html`<option value=${v}>${l}</option>`)}
          </select>
        </label>
        <label>
          Estado de verificação
          <select @change=${(/** @type {Event} */ e) => {
            this._verificationFilter = /** @type {HTMLSelectElement} */ (e.target).value;
            this._loadFindings();
          }}>
            <option value="">Todos</option>
            ${Object.entries(VERIFICATION_LABELS).map(([v, l]) => html`<option value=${v}>${l}</option>`)}
          </select>
        </label>
      </div>

      ${this._findingsState === "loading"
        ? html`<div class="peart-list-state">Carregando achados…</div>`
        : this._findingsState === "error"
          ? html`<div class="peart-list-state peart-list-state--error">Falha ao carregar os achados.</div>`
          : this._findings.length === 0
            ? html`<div class="peart-list-state">Nenhum achado publicado com esses filtros.</div>`
            : html`
              <table class="peart-table">
                <thead>
                  <tr>
                    <th>ID</th><th>Título</th><th>Severidade</th><th>Classe</th>
                    <th>Verificação</th><th></th>
                  </tr>
                </thead>
                <tbody>
                  ${this._findings.map((f) => html`
                    <tr>
                      <td>${f.display_id}</td>
                      <td>
                        <a href="/finding.html?id=${encodeURIComponent(f.id)}">${f.title}</a>
                        ${f.under_revision ? html`<span class="peart-under-revision-badge">Em revisão</span>` : ""}
                      </td>
                      <td>
                        <span class="peart-severity-badge peart-severity-badge--${f.severity_adjusted ?? f.severity}">
                          ${SEVERITY_LABELS[f.severity_adjusted ?? f.severity] ?? f.severity}
                        </span>
                      </td>
                      <td>${CLASS_LABELS[f.class] ?? f.class}</td>
                      <td>${VERIFICATION_LABELS[f.verification_status] ?? f.verification_status}</td>
                      <td><a href="/finding.html?id=${encodeURIComponent(f.id)}">Ver</a></td>
                    </tr>
                  `)}
                </tbody>
              </table>
            `}
    `;
  }

  _renderReportsTab() {
    if (this._reportsState === "loading") {
      return html`<div class="peart-list-state">Carregando relatórios…</div>`;
    }
    if (this._reportsState === "error") {
      return html`<div class="peart-list-state peart-list-state--error">Falha ao carregar os relatórios.</div>`;
    }
    if (this._reports.length === 0) {
      return html`<div class="peart-list-state">Nenhum relatório liberado ainda.</div>`;
    }
    return html`
      <table class="peart-table">
        <thead>
          <tr><th>Formato</th><th>Gerado em</th><th>Tamanho</th><th>SHA-256</th><th></th></tr>
        </thead>
        <tbody>
          ${this._reports.map((r) => html`
            <tr>
              <td>${REPORT_FORMAT_LABELS[r.format] ?? r.format}</td>
              <td>${r.generated_at}</td>
              <td>${r.size_bytes.toLocaleString("pt-BR")} bytes</td>
              <td class="peart-report-hash">${r.sha256}</td>
              <td><a href=${api.reportDownloadURL(r.id)}>Baixar</a></td>
            </tr>
          `)}
        </tbody>
      </table>
    `;
  }
}
customElements.define("peart-engagement-detail", PeartEngagementDetail);
