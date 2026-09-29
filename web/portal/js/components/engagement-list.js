// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { severityLabels } from "/js/labels.js";

// The five severities in rank order, matching the internal surface's own
// web/js/components/engagement-panel.js SEVERITIES -- finding_counts is an object, and iterating it
// with Object.entries follows key order (alphabetical here), not rank, which is what used to render
// the count pills as "High, Informational, Low, Medium" instead of by severity.
const SEVERITIES = ["critical", "high", "medium", "low", "info"];

/**
 * PeartEngagementList is docs/ux-flows.md section 9 step 2: every engagement of the signed in
 * client, with period and a count of published findings per severity. GET /engagements already
 * scopes to the caller's own client from the session; there is no filter or parameter here that
 * could reach another client's data.
 *
 * Task TONAL-SEVERITY: the per-severity count pill ("High: 1") carries the extra
 * peart-severity-badge--count modifier (web/portal/components.css), the one place across both
 * surfaces this badge renders as a tonal pill (tinted background, colored border) rather than a
 * solid fill -- a per-item severity display (finding-detail.js, engagement-detail.js's own findings
 * table) stays solid, since color there is the scannable label a reader picks a whole row out by,
 * not a summary count sitting beside several others.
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

  async connectedCallback() {
    // Awaited, not fire-and-forget: _load's own catch branch calls this.t() straight away, outside
    // render(), so it needs the same catalog-ready guarantee BaseElement gives render() itself --
    // see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    this._load();
  }

  async _load() {
    this._state = "loading";
    try {
      this._engagements = await api.listEngagements();
      this._state = "loaded";
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._state = "error";
    }
  }

  render() {
    if (this._state === "loading") {
      return html`<div class="peart-list-state">${this.t("engagementList.loading")}</div>`;
    }
    if (this._state === "error") {
      return html`<div class="peart-list-state peart-list-state--error" role="alert">${this._error}</div>`;
    }
    if (this._engagements.length === 0) {
      return html`<div class="peart-list-state">${this.t("engagementList.empty")}</div>`;
    }
    return html`${this._engagements.map((e) => this._renderCard(e))}`;
  }

  /** @param {import("/js/api.js").PortalEngagement} e */
  _renderCard(e) {
    const severities = severityLabels();
    return html`
      <a class="peart-engagement-card" href="/engagement.html?id=${encodeURIComponent(e.id)}">
        <h3>${e.code} — ${e.title}</h3>
        ${e.starts_on
          ? html`<div>${e.starts_on} ${this.t("engagementList.dateRangeSeparator")} ${e.ends_on ?? "—"}</div>`
          : ""}
        ${SEVERITIES.some((sev) => (e.finding_counts?.[sev] ?? 0) > 0)
          ? html`
              <div class="peart-engagement-counts">
                ${SEVERITIES.filter((sev) => (e.finding_counts?.[sev] ?? 0) > 0).map(
                  (sev) => html`
                    <span class="peart-severity-badge peart-severity-badge--${sev} peart-severity-badge--count">
                      ${severities[sev] ?? sev}: ${e.finding_counts[sev]}
                    </span>
                  `
                )}
              </div>
            `
          : html`<div class="peart-engagement-counts peart-engagement-counts--empty">
              ${this.t("panel.noFindingsYet")}
            </div>`}
      </a>
    `;
  }
}
customElements.define("peart-engagement-list", PeartEngagementList);
