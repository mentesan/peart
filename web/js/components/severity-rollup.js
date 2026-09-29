// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, nothing } from "lit";

/**
 * The rollup a screen shows about a set of findings: a count as a big number with a small caps
 * label, and the distribution by severity as proportional segments.
 *
 * A module of render functions rather than an element, for the reason finding-rail.js's own doc
 * comment gives after the same rail drifted three times between creation and editing: the cockpit
 * head and the findings header hold completely different state and neither can host the other, but
 * the markup is the same, and mirrored markup drifts. Pure functions, no state and no API call;
 * every label arrives as a parameter, so no screen's own i18n keys leak into the other's.
 *
 * Widths are never a `style=` binding. This product's CSP is style-src 'self' with no
 * unsafe-inline (docs/security.md section 11), which drops an inline style attribute outright: the
 * segments carry their percentage in a data attribute and applySeverityBarWidths writes it through
 * the CSSOM from the host's own updated(), the same mechanism the cockpit's progress bars use.
 */

/**
 * One metric: a number, optionally over a total, under a small-caps label.
 *
 * href is optional and turns the number into a link. Optional because only one of the two screens
 * that render this has anywhere to go: the cockpit's findings count leads to the findings list for
 * that asset, while the findings header's own count is already the screen it would link to. A real
 * <a>, not a click handler on the number, so it opens in a new tab, copies as a link and reads as one
 * to a screen reader -- all things a div listening for clicks quietly is not.
 * @param {{value: number|string, total?: number|string, label: string, valueClass?: string,
 *   href?: string, linkTitle?: string}} model
 */
export function renderMetric(model) {
  const value = html`${model.value}${model.total === undefined
    ? ""
    : html`<span class="peart-rollup-metric-total">/${model.total}</span>`}`;
  return html`
    <div class="peart-rollup-metric">
      <span class="peart-rollup-metric-value ${model.valueClass ?? ""}">
        ${model.href
          ? html`<a class="peart-rollup-metric-link" href=${model.href} title=${model.linkTitle ?? nothing}
              >${value}</a
            >`
          : value}
      </span>
      <span class="peart-rollup-metric-label">${model.label}</span>
    </div>
  `;
}

/**
 * The distribution of findings by severity, as proportional segments. Each segment's own width is a
 * real share of a real count, carried as data here and applied by applySeverityBarWidths -- never a
 * shape drawn to look busy.
 *
 * Zero findings renders emptyLabel as a sentence rather than an empty or a placeholder bar: a bar
 * with nothing behind it is the one thing a severity distribution must never be.
 *
 * @param {Record<string, number>} counts
 * @param {{emptyLabel: string, severityLabels: Record<string, string>}} model
 */
export function renderSeverityBar(counts, model) {
  const total = Object.values(counts).reduce((sum, n) => sum + n, 0);
  if (total === 0) {
    return html`<p class="peart-sevbar-empty">${model.emptyLabel}</p>`;
  }
  const present = Object.entries(counts).filter(([, n]) => n > 0);
  const label = present
    .map(([severity, n]) => `${n} ${model.severityLabels[severity] ?? severity}`)
    .join(", ");
  return html`
    <div class="peart-sevbar" role="img" aria-label=${label} title=${label}>
      ${present.map(
        ([severity, n]) => html`
          <span
            class="peart-sevbar-part peart-sevbar-part--${severity}"
            data-progress-pct=${Math.round((n / total) * 100)}
          ></span>
        `,
      )}
    </div>
  `;
}

/**
 * Writes every pending percentage inside root as a real width, through the CSSOM. Call from the
 * host's own updated(), after whatever put the markup in the DOM -- for a host that portals its
 * header elsewhere, that means after the render() into the portal target, since the bar does not
 * exist until then.
 *
 * Idempotent by data-progress-applied: updated() runs after every render, and rewriting the same
 * width on every one of them would be pointless work on a hot path.
 *
 * @param {ParentNode} root
 */
export function applySeverityBarWidths(root) {
  for (const el of /** @type {NodeListOf<HTMLElement>} */ (root.querySelectorAll("[data-progress-pct]"))) {
    const pct = el.dataset.progressPct ?? "0";
    if (el.dataset.progressApplied === pct) continue;
    el.dataset.progressApplied = pct;
    el.style.setProperty("width", `${pct}%`);
  }
}
