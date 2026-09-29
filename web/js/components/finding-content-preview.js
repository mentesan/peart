// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { t } from "../i18n.js";
import { fieldLabels } from "../labels.js";
import { ALWAYS_VISIBLE_CONTENT_FIELD_COUNT, CONTENT_FIELD_KEYS } from "./finding-fields.js";

// PENTESTER_ONLY_FIELD_KEYS mirrors labels.js's own fieldLabels doc comment (itself quoting
// FindingSnapshot's doc comment, internal/domain/revision.go): these four never appear in the
// client-facing report at all, unlike the rest of CONTENT_FIELD_KEYS. renderFindingContentSections
// needs the split to keep its own report-shaped sections limited to fields the report actually
// shows, with these kept in the separate renderFindingPentesterOnlySection instead, rather than
// silently folded into a structure that would imply they are part of the client's own document.
export const PENTESTER_ONLY_FIELD_KEYS = ["exploitation_steps", "reproduction_checklist", "objection_draft", "presentation_notes"];

/**
 * renderFindingContentSections renders a finding's own client-facing content fields the way the
 * final report shapes them (internal/report/html.go's own finding block: an h5 heading per section,
 * each conditional on the field actually having something) rather than a flat one-row-per-field
 * <dl> -- "aproximado apenas", not a second implementation of the real renderer. Mappings and
 * Disposition are the two report sections this intentionally leaves out: both come from
 * retest/coverage state neither of this function's two callers loads, and neither is something
 * typed into a content field, so approximating them here would need real data this module has no
 * way to fetch on its own.
 *
 * Callers own their own title, meta line, wrapping element and evidence section -- this returns
 * only the client-facing field-by-field body, the part findings-list.js's own expanded row and
 * finding-editor.js's own read-only view both need identically. Extracted here (Fase 22's own
 * follow-up, "a tela de apresentação deve ser sempre esse novo formato") so the two can never again
 * drift into two different-looking "read this finding" screens the way finding-editor.js's own flat
 * <dl> once did, back when a pentester clicking "Concluir edição" landed on a visibly older screen
 * than the one findings-list.js's own "Expandir" already showed.
 * @param {import("../api.js").Finding} f
 */
export function renderFindingContentSections(f) {
  const fields = fieldLabels();
  // Past the first two, same order internal/report/html.go's own template renders these in: the
  // always-visible three, then severity adjustment and CVSS, then the rest of the report's own
  // content fields, then the remediation window -- Mappings and Disposition are left out (see this
  // function's own doc comment). The first two are swapped relative to that template on purpose
  // (reported directly): technical_description before executive_summary here matches the New/Edit
  // Finding screens' own column order now, while the generated report itself still leads with
  // Executive summary -- CONTENT_FIELD_KEYS stays untouched (finding-create.js and finding-editor.js
  // both still read technical_description/executive_summary out of it directly, not by position, so
  // this local swap has no effect there), a plain .sort() on a copy rather than a second, hand-edited
  // copy of the whole array that could drift from it.
  const primaryKeys = [...CONTENT_FIELD_KEYS.slice(0, ALWAYS_VISIBLE_CONTENT_FIELD_COUNT)];
  const [execSummaryIndex, techDescIndex] = [primaryKeys.indexOf("executive_summary"), primaryKeys.indexOf("technical_description")];
  [primaryKeys[execSummaryIndex], primaryKeys[techDescIndex]] = [primaryKeys[techDescIndex], primaryKeys[execSummaryIndex]];
  const secondaryReportKeys = CONTENT_FIELD_KEYS.slice(ALWAYS_VISIBLE_CONTENT_FIELD_COUNT).filter(
    (key) => !PENTESTER_ONLY_FIELD_KEYS.includes(key),
  );
  const renderSection = (key) =>
    f[key] ? html`<h5>${fields[key] ?? key}</h5><p class="peart-finding-preview-text">${f[key]}</p>` : "";
  return html`
    ${primaryKeys.map(renderSection)}
    ${f.severity_adjust_reason
      ? html`<h5>${fields.severity_adjust_reason}</h5><p class="peart-finding-preview-text">${f.severity_adjust_reason}</p>`
      : ""}
    ${f.cvss_vector || f.cvss_score != null
      ? html`
          <h5>${fields.cvss_vector}</h5>
          <p class="peart-finding-preview-text">${[f.cvss_vector, f.cvss_score].filter((v) => v != null && v !== "").join(" — ")}</p>
        `
      : ""}
    ${secondaryReportKeys.map(renderSection)}
    ${f.remediation_due_on
      ? html`<h5>${fields.remediation_due_on}</h5><p class="peart-finding-preview-text">${f.remediation_due_on}</p>`
      : ""}
  `;
}

/**
 * renderFindingPentesterOnlySection renders PENTESTER_ONLY_FIELD_KEYS's own fields (exploitation_
 * steps and the rest), which never appear in the client's report at all. Returned as its own
 * fragment, never nested inside renderFindingContentSections's own report-shaped markup nor inside
 * whatever <article> a caller wraps that in, so this preview never implies these fields are part of
 * the document the client actually receives -- the same reason findings-list.js's own expanded row
 * always rendered this block as a sibling of its <article>, not a child, before this was extracted.
 * @param {import("../api.js").Finding} f
 */
export function renderFindingPentesterOnlySection(f) {
  const fields = fieldLabels();
  const pentesterKeys = PENTESTER_ONLY_FIELD_KEYS.filter((key) => f[key]);
  if (pentesterKeys.length === 0) return "";
  return html`
    <div class="peart-finding-preview-internal">
      <h5>${t("findingsList.pentesterOnlySectionTitle")}</h5>
      <dl class="peart-finding-content">
        ${pentesterKeys.map((key) => html`<dt>${fields[key] ?? key}</dt><dd>${f[key]}</dd>`)}
      </dl>
    </div>
  `;
}
