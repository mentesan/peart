// @ts-check
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { SEVERITY_LABELS } from "/js/labels.js";

/**
 * PeartEngagementList is docs/ux-flows.md section 9 step 2: every engagement of the signed in
 * client, with period and a count of published findings per severity. GET /engagements already
 * scopes to the caller's own client from the session; there is no filter or parameter here that
 * could reach another client's data.
 */
export class PeartEngagementList extends BaseElement {
  static properties = {
    _state: { state: true },
    _engagements: { state: true },
    _error: { state: true },
  };

  constructor() {
    super();
    /** @type {"loading"|"loaded"|"error"} */
    this._state = "loading";
    /** @type {import("/js/api.js").PortalEngagement[]} */
    this._engagements = [];
    this._error = "";
  }

  connectedCallback() {
    super.connectedCallback();
    this._load();
  }

  async _load() {
    this._state = "loading";
    try {
      this._engagements = await api.listEngagements();
      this._state = "loaded";
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : "Falha inesperada.";
      this._state = "error";
    }
  }

  render() {
    if (this._state === "loading") {
      return html`<div class="peart-list-state">Carregando engajamentos…</div>`;
    }
    if (this._state === "error") {
      return html`<div class="peart-list-state peart-list-state--error">${this._error}</div>`;
    }
    if (this._engagements.length === 0) {
      return html`<div class="peart-list-state">Nenhum engajamento encontrado.</div>`;
    }
    return html`${this._engagements.map((e) => this._renderCard(e))}`;
  }

  /** @param {import("/js/api.js").PortalEngagement} e */
  _renderCard(e) {
    return html`
      <a class="peart-engagement-card" href="/engagement.html?id=${encodeURIComponent(e.id)}">
        <h3>${e.code} — ${e.title}</h3>
        ${e.starts_on ? html`<div>${e.starts_on} a ${e.ends_on ?? "—"}</div>` : ""}
        <div class="peart-engagement-counts">
          ${Object.entries(e.finding_counts ?? {}).map(
            ([severity, count]) => html`
              <span class="peart-severity-badge peart-severity-badge--${severity}">
                ${SEVERITY_LABELS[severity] ?? severity}: ${count}
              </span>
            `
          )}
        </div>
      </a>
    `;
  }
}
customElements.define("peart-engagement-list", PeartEngagementList);
