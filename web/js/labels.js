// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { t } from "./i18n.js";

/**
 * Display labels for api.js's enum typedefs, shared by every page that shows one of these values so
 * the same value never gets a second, slightly different translation somewhere else. Pulled out
 * once web/js/components/finding-editor.js needed the same maps web/js/components/findings-list.js
 * already had -- the second real use is what earns a shared module, not the first.
 *
 * Each is a function, not a top-level constant, and reads the interface catalogue (web/js/i18n.js,
 * docs/prd.md section 16) at call time rather than at module load time: a top-level `const X = {
 * critical: t("severity.critical"), ... }` would evaluate before the catalogue has necessarily
 * finished loading, since ES module top-level code runs synchronously on import while the catalogue
 * fetch is asynchronous. Calling one of these from inside a component's own render() is always safe
 * -- web/js/base.js's BaseElement guarantees the catalogue is loaded before any component's first
 * render runs at all.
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
export function publicationLabels() {
  return {
    draft: t("publication.draft"),
    published: t("publication.published"),
    published_with_pending_changes: t("publication.publishedWithPendingChanges"),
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

/** @returns {Record<string, string>} */
export function coverageStatusLabels() {
  return {
    tested_no_finding: t("coverageStatus.testedNoFinding"),
    tested_with_finding: t("coverageStatus.testedWithFinding"),
    not_tested: t("coverageStatus.notTested"),
    not_applicable: t("coverageStatus.notApplicable"),
  };
}

/** @returns {Record<string, string>} */
export function assetKindLabels() {
  return {
    web_app: t("assetKind.webApp"),
    api: t("assetKind.api"),
    mobile_app: t("assetKind.mobileApp"),
    network: t("assetKind.network"),
    cloud: t("assetKind.cloud"),
    desktop_app: t("assetKind.desktopApp"),
    iot: t("assetKind.iot"),
    other: t("assetKind.other"),
  };
}

/** @returns {Record<string, string>} */
export function testTypeLabels() {
  return {
    black_box: t("testType.blackBox"),
    gray_box: t("testType.grayBox"),
    white_box: t("testType.whiteBox"),
  };
}

/** @returns {Record<string, string>} */
export function engagementStatusLabels() {
  return {
    planning: t("engagementStatus.planning"),
    in_progress: t("engagementStatus.inProgress"),
    reporting: t("engagementStatus.reporting"),
    closed: t("engagementStatus.closed"),
  };
}

/** @returns {Record<string, string>} */
export function reportStatusLabels() {
  return {
    pending: t("reportStatus.pending"),
    ready: t("reportStatus.ready"),
    failed: t("reportStatus.failed"),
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

/** What a generated document is, as opposed to how it is encoded (ADR 0018).
 * @returns {Record<string, string>} */
export function reportDocumentKindLabels() {
  return {
    full: t("reportDocumentKind.full"),
    retest_summary: t("reportDocumentKind.retestSummary"),
  };
}

/**
 * COVERAGE_STATUSES_REQUIRING_REASON are CoverageStatus values docs/ux-flows.md section 7 requires
 * a reason for -- both here and, authoritatively, server-side; this list only lets the coverage
 * page ask for one before making a request that would otherwise be refused for missing it. Not a
 * label, so not a function reading the catalogue: these are the enum's own wire values, the same
 * in every locale.
 * @type {string[]}
 */
export const COVERAGE_STATUSES_REQUIRING_REASON = ["not_tested", "not_applicable"];

/**
 * REPORT_LOCALE_LABELS names every locale internal/report ships a full Labels catalogue for
 * (internal/report/labels.go's own reportCatalogues), in the locale's own language rather than run
 * through t(): a language picker names each option the way a reader of that language recognizes it,
 * whichever catalogue is active right now.
 *
 * This is the *report's* locale set, not the interface's. internal/report deliberately does not
 * import internal/i18n -- "the two must never be confused" -- and the two lists being identical
 * today is a coincidence, not a coupling; web/js/components/profile.js keeps its own LOCALE_LABELS
 * for the interface picker for that exact reason. What earns a shared constant here is the second
 * *report* locale picker: reports-list.js's generate form and engagement-detail.js's own
 * report_locale field would otherwise be two copies of one list, which is the duplication this
 * module exists to prevent.
 *
 * A free-text field here is a silent English report: ResolveLabels falls back to English for any
 * locale outside this set, so "pt-br" or "portugues" typed by hand used to render an English
 * report with no error anywhere. The server refuses an unsupported value now (task LOCALE-PICKER);
 * this is the half that keeps it from being typed in the first place.
 * @type {Record<string, string>}
 */
export const REPORT_LOCALE_LABELS = {
  en: "English",
  "pt-BR": "Português (Brasil)",
};

/**
 * fieldLabels names every field a finding's editable content can be known by, keyed exactly as
 * internal/domain/revision.go's FindingSnapshot json tags name them -- the same strings
 * POST /findings/{id}/publish's changed_fields lists (domain.Diff's own doc comment: "the sorted
 * API field names, per the Finding schema"). web/js/components/finding-editor.js's edit form and
 * finding-publish.js's changed-fields list both read labels from here, so the same field is never
 * worded two different ways depending which component happens to be showing it.
 *
 * A few keys never appear in changed_fields at all (FindingSnapshot's own doc comment excludes
 * exploitation_steps, reproduction_checklist, objection_draft and presentation_notes as
 * internal_only) but are still edited in the working copy, so the editor's own form needs a label
 * for them too; kept in the same map rather than a second one for exactly one caller to maintain.
 * @returns {Record<string, string>}
 */
export function fieldLabels() {
  return {
    display_id: t("field.displayId"),
    asset_id: t("field.assetId"),
    title: t("field.title"),
    class: t("field.class"),
    severity: t("field.severity"),
    severity_adjusted: t("field.severityAdjusted"),
    severity_adjust_reason: t("field.severityAdjustReason"),
    cvss_vector: t("field.cvssVector"),
    cvss_score: t("field.cvssScore"),
    remediation_due_days: t("field.remediationDueDays"),
    remediation_due_on: t("field.remediationDueOn"),
    executive_summary: t("field.executiveSummary"),
    technical_description: t("field.technicalDescription"),
    risk: t("field.risk"),
    recommendation: t("field.recommendation"),
    references_note: t("field.referencesNote"),
    defense_note: t("field.defenseNote"),
    deepening_impact: t("field.deepeningImpact"),
    chain_note: t("field.chainNote"),
    mappings: t("field.mappings"),
    exploitation_steps: t("field.exploitationSteps"),
    reproduction_checklist: t("field.reproductionChecklist"),
    objection_draft: t("field.objectionDraft"),
    presentation_notes: t("field.presentationNotes"),
  };
}
