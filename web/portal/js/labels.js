// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { t } from "./i18n.js";

/**
 * Display labels for api.js's enum typedefs, the portal's own copy: nothing here is imported from
 * web/js/labels.js (task 8.14's own acceptance line), even where a label happens to read the same
 * word for word.
 *
 * Each is a function, not a top-level constant, and reads the portal's own interface catalogue
 * (web/portal/js/i18n.js, docs/prd.md section 16) at call time rather than at module load time: a
 * top-level `const X = { critical: t("severity.critical"), ... }` would evaluate before the
 * catalogue has necessarily finished loading, since ES module top-level code runs synchronously on
 * import while the catalogue fetch is asynchronous. Calling one of these from inside a component's
 * own render() is always safe -- web/portal/js/base.js's BaseElement guarantees the catalogue is
 * loaded before any component's first render runs at all.
 */

/** @returns {Record<string, string>} */
export function severityLabels() {
  return {
    critical: t("severity.critical"),
    high: t("severity.high"),
    medium: t("severity.medium"),
    low: t("severity.low"),
    info: t("severity.info"),
  };
}

/** @returns {Record<string, string>} */
export function classLabels() {
  return {
    vulnerability: t("class.vulnerability"),
    observation: t("class.observation"),
    defect: t("class.defect"),
  };
}

/** @returns {Record<string, string>} */
export function verificationLabels() {
  return {
    open: t("verification.open"),
    partially_fixed: t("verification.partiallyFixed"),
    fixed: t("verification.fixed"),
    reopened: t("verification.reopened"),
  };
}

/** @returns {Record<string, string>} */
export function dispositionLabels() {
  return {
    none: t("disposition.none"),
    risk_accepted: t("disposition.riskAccepted"),
    false_positive: t("disposition.falsePositive"),
    out_of_scope: t("disposition.outOfScope"),
  };
}

/**
 * clientFixStateLabels is the client's own vocabulary (ADR 0021), kept apart from
 * verificationLabels and dispositionLabels on purpose: those two are the consultancy's axes, and a
 * shared label is how a reader would start reading one statement as the other.
 * @returns {Record<string, string>}
 */
export function clientFixStateLabels() {
  return {
    fixed: t("clientFixState.fixed"),
    mitigated: t("clientFixState.mitigated"),
    withdrawn: t("clientFixState.withdrawn"),
  };
}

/** @returns {Record<string, string>} */
export function retestResultLabels() {
  return {
    effective: t("retestResult.effective"),
    partially_effective: t("retestResult.partiallyEffective"),
    ineffective: t("retestResult.ineffective"),
  };
}

/** @returns {Record<string, string>} */
export function reportFormatLabels() {
  return {
    pdf: t("reportFormat.pdf"),
    markdown: t("reportFormat.markdown"),
    xlsx: t("reportFormat.xlsx"),
    kit: t("reportFormat.kit"),
  };
}

/** What a delivered document is, as opposed to how it is encoded (ADR 0018). Both the report and the
 * retest summary arrive as PDFs, so this is what tells a client which one they are looking at.
 * @returns {Record<string, string>} */
export function reportDocumentKindLabels() {
  return {
    full: t("reportDocumentKind.full"),
    retest_summary: t("reportDocumentKind.retestSummary"),
  };
}
