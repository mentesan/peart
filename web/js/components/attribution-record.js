// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import { severityLabels, classLabels } from "../labels.js";

/** The fixed order api/openapi.yaml declares for severity, never alphabetical. */
const SEVERITIES = ["critical", "high", "medium", "low", "info"];

/** The fixed order the schema's own CHECK declares for class. */
const CLASSES = ["vulnerability", "observation", "defect"];

/**
 * PeartAttributionRecord renders one account's finding attribution record, and is shared by the
 * profile (the caller's own) and the user list (one per account) so the two cannot drift into
 * saying different things about the same numbers.
 *
 * What it deliberately does not render, and why it is a restriction rather than a preference: no
 * total, no position, no highlight for the largest, nothing sortable. The admin sees every
 * account because that was the decision, and the comparison is in the data; what this element
 * refuses to do is turn it into a scoreboard. A single number per person is what rewards splitting
 * one finding into three, and a profile across classes and severities describes instead of scoring.
 *
 * Classes are never summed together. An observation is not a vulnerability, and a count that added
 * them would be a different and worse number than either.
 *
 * The empty state says what was counted rather than showing an empty table. Zero here is neither a
 * failure nor a merit: it means nothing of this account's has reached a released report yet, and a
 * reader who is not told what the filter was will invent one.
 *
 * @element peart-attribution-record
 */
export class PeartAttributionRecord extends BaseElement {
  static properties = {
    /** @type {{class: string, severity: string, count: number}[]} */
    counts: { attribute: false },
  };

  constructor() {
    super();
    /** @type {{class: string, severity: string, count: number}[]} */
    this.counts = [];
  }

  render() {
    const counts = Array.isArray(this.counts) ? this.counts : [];
    if (counts.length === 0) {
      return html`<p class="peart-attribution-empty">${this.t("attribution.emptyExplanation")}</p>`;
    }

    const severities = severityLabels();
    const classes = classLabels();
    /** @type {Record<string, Record<string, number>>} */
    const byClass = {};
    for (const entry of counts) {
      byClass[entry.class] = byClass[entry.class] || {};
      byClass[entry.class][entry.severity] = entry.count;
    }

    return html`
      <ul class="peart-attribution-record">
        ${CLASSES.filter((cls) => byClass[cls]).map(
          (cls) => html`
            <li class="peart-attribution-class">
              <span class="peart-attribution-class-name">${classes[cls]}</span>
              ${SEVERITIES.filter((sev) => byClass[cls][sev]).map(
                (sev) => html`<span class="peart-severity-badge peart-severity-badge--${sev}"
                  >${severities[sev]}: ${byClass[cls][sev]}</span
                >`,
              )}
            </li>
          `,
        )}
      </ul>
    `;
  }
}
customElements.define("peart-attribution-record", PeartAttributionRecord);
