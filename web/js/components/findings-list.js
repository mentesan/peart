// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./severity-badge.js";
import "./list-state.js";

const SEVERITIES = ["critical", "high", "medium", "low", "info"];

const CLASS_LABELS = {
  vulnerability: "Vulnerabilidade",
  observation: "Observação",
  defect: "Defeito",
};

const PUBLICATION_LABELS = {
  draft: "Rascunho",
  published: "Publicado",
  published_with_pending_changes: "Publicado, com pendência",
};

const VERIFICATION_LABELS = {
  open: "Aberto",
  partially_fixed: "Parcialmente corrigido",
  fixed: "Corrigido",
  reopened: "Reaberto",
};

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
 * @element peart-findings-list
 * @attr {string} engagement-id
 */
export class PeartFindingsList extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    severity: { state: true },
    findingClass: { state: true },
    publicationState: { state: true },
    _status: { state: true },
    _items: { state: true },
    _hasMore: { state: true },
    _errorMessage: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    /** @type {string[]} */
    this.severity = [];
    this.findingClass = "";
    this.publicationState = "";
    this._status = "loading";
    /** @type {Array<import("../api.js").FindingSummary>} */
    this._items = [];
    this._hasMore = false;
    this._errorMessage = "";
    /** @type {AsyncGenerator<import("../api.js").FindingSummary[], void, void> | null} */
    this._pager = null;
  }

  connectedCallback() {
    super.connectedCallback();
    if (!this.engagementId) {
      this.engagementId = new URLSearchParams(location.search).get("engagement") || "";
    }
    this._reload();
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

  // _reload starts a brand new pager from scratch: every filter change (docs/ux-flows.md section 2's
  // list states apply to any change of what is being listed, not only the first load) and the error
  // state's own retry both call this, never api.listFindings directly.
  _reload() {
    if (!this.engagementId) {
      this._status = "error";
      this._errorMessage = "Nenhum engajamento selecionado.";
      return;
    }
    this._items = [];
    this._hasMore = false;
    this._status = "loading";
    this._pager = api.listFindings(this.engagementId, this._currentFilters());
    this._loadNextPage();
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
      this._errorMessage = err && err.detail ? err.detail : "Não foi possível carregar os achados.";
    }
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

  render() {
    return html`
      <form class="peart-filter-bar" @submit=${(/** @type {Event} */ e) => e.preventDefault()}>
        <fieldset>
          <legend>Severidade</legend>
          ${SEVERITIES.map(
            (sev) => html`
              <label class="peart-filter-check">
                <input
                  type="checkbox"
                  name="severity"
                  value=${sev}
                  .checked=${this.severity.includes(sev)}
                  @change=${(/** @type {Event} */ e) =>
                    this._toggleSeverity(sev, /** @type {HTMLInputElement} */ (e.target).checked)}
                />
                <peart-severity-badge severity=${sev}></peart-severity-badge>
              </label>
            `,
          )}
        </fieldset>
        <label>
          Classe
          <select name="class" @change=${this._setClass}>
            <option value="" ?selected=${this.findingClass === ""}>Todas</option>
            ${Object.entries(CLASS_LABELS).map(
              ([value, label]) => html`<option value=${value} ?selected=${this.findingClass === value}>${label}</option>`,
            )}
          </select>
        </label>
        <label>
          Estado
          <select name="publicationState" @change=${this._setPublicationState}>
            <option value="" ?selected=${this.publicationState === ""}>Todos</option>
            ${Object.entries(PUBLICATION_LABELS).map(
              ([value, label]) => html`<option value=${value} ?selected=${this.publicationState === value}>${label}</option>`,
            )}
          </select>
        </label>
      </form>

      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message="Carregando achados..."></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this._errorMessage}
            @peart-retry=${this._reload}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message="Nenhum achado encontrado para os filtros atuais.">
            ${this._hasActiveFilters
              ? html`<button
                  slot="action"
                  type="button"
                  class="peart-button peart-button--secondary peart-findings-clear-filters"
                  @click=${this._clearFilters}
                >
                  Limpar filtros
                </button>`
              : ""}
          </peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderTable() {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>ID</th>
            <th>Título</th>
            <th>Classe</th>
            <th>Severidade</th>
            <th>Estado</th>
            <th>Verificação</th>
            <th>Atualizado em</th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (f) => html`
              <tr class=${f.is_overdue ? "peart-row--overdue" : ""}>
                <td><a href="/finding.html?id=${encodeURIComponent(f.id)}">${f.display_id}</a></td>
                <td>${f.title}</td>
                <td>${CLASS_LABELS[f.class] ?? f.class}</td>
                <td><peart-severity-badge severity=${f.severity_adjusted ?? f.severity}></peart-severity-badge></td>
                <td>${PUBLICATION_LABELS[f.publication_state] ?? f.publication_state}</td>
                <td>${VERIFICATION_LABELS[f.verification_status] ?? f.verification_status}</td>
                <td>${f.updated_at}</td>
              </tr>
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
            Carregar mais
          </button>`
        : ""}
    `;
  }
}

customElements.define("peart-findings-list", PeartFindingsList);
