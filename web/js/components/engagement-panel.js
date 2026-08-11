// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/**
 * PeartEngagementPanel is task 9.21's own "painel lista as páginas que já existem": findings.html
 * and coverage.html both need an `?engagement=` id (findings-list.js's own doc comment -- this
 * surface has no client-side router, ADR 0014, to pass one any other way), and nothing anywhere
 * lists engagements to link to one from. This is that list, the internal surface's own counterpart
 * to web/portal/js/components/engagement-list.js, reusing that file's own loading/empty catalogue
 * keys (engagementList.loading, engagementList.empty): the same words describe the same situation
 * on either surface.
 *
 * It renders its own heading, unlike findings-list.js: that page has a fixed, single purpose its
 * static HTML already names in a hardcoded <h2>, but index.html now serves two entirely different
 * screens (the first-boot setup form, task 9.20, or this panel), so neither one can hardcode a
 * heading the static shell would show unconditionally.
 */
export class PeartEngagementPanel extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Engagement>} */
    this._items = [];
  }

  async connectedCallback() {
    await super.connectedCallback();
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listEngagements());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
  }

  render() {
    return html`
      <h2>${this.t("panel.heading")}</h2>
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("engagementList.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("engagementList.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("engagementList.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderTable() {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("common.id")}</th>
            <th>${this.t("field.title")}</th>
            <th>${this.t("common.status")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (e) => html`
              <tr>
                <td>${e.code}</td>
                <td>${e.title}</td>
                <td>${e.status}</td>
                <td>
                  <a href="/findings.html?engagement=${encodeURIComponent(e.id)}">${this.t("common.findings")}</a>
                  ·
                  <a href="/coverage.html?engagement=${encodeURIComponent(e.id)}">${this.t("panel.coverageLink")}</a>
                </td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }
}
customElements.define("peart-engagement-panel", PeartEngagementPanel);
