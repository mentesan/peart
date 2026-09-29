// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";

/**
 * Breadcrumb, shared by every engagement-scoped screen.
 *
 * Introduced on reports (task REPORTS-POLISH) and pulled out here the moment the engagement
 * dashboard needed the same trail (task ENGAGEMENT-DASH-1) -- the second real use is what earns a
 * shared module, the same rule web/js/labels.js states for itself.
 *
 * A segment is a label plus, unless it is the current page, an href; and plus, unless the default
 * reads right, the separator that precedes it. Separators belong to segments rather than to the
 * list because a trail is not always uniform: "Acme -- Web App Pentest / Reports" says that the
 * client and the engagement are two halves of one place, and that the slash is the step down into a
 * page inside it.
 *
 * The last segment is rendered as text with aria-current="page", never as a link: a breadcrumb's
 * final entry is where you already are, and linking it would both invite a pointless reload and
 * misreport the page to a screen reader.
 *
 * Task LINK-CONSISTENCY: a clickable segment carries peart-action-link (shell.css), so it never
 * reads in the browser's visited-link color -- a breadcrumb you have followed a hundred times is not
 * information a purple "Achados" is worth carrying.
 *
 * @typedef {{label: string, href?: string, sep?: string}} CrumbSegment
 * @param {CrumbSegment[]} segments
 * @param {string} navLabel Accessible name for the <nav>, from the caller's own catalogue.
 */
export function renderCrumbs(segments, navLabel) {
  return html`
    <nav class="peart-crumbs" aria-label=${navLabel}>
      ${segments.map(
        (segment, i) => html`
          ${i > 0 ? html`<span class="peart-crumbs-sep" aria-hidden="true">${segment.sep ?? "/"}</span>` : ""}
          ${segment.href
            ? html`<a class="peart-action-link" href=${segment.href}>${segment.label}</a>`
            : html`<span aria-current="page">${segment.label}</span>`}
        `,
      )}
    </nav>
  `;
}
