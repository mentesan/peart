// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { t } from "./i18n.js";

/**
 * CVSS v3.1 base-metric definitions, parsing, vector assembly and scoring -- Fase 22's own "criar
 * um esquema listando as possibilidades de cada vetor para escolha". Base metrics only (no
 * Temporal/Environmental, no v4.0): api/openapi.yaml puts no format constraint on cvss_vector and
 * this codebase's own test fixtures already assume "CVSS:3.1/..." as the de facto version, so this
 * is the smallest scope that actually replaces free-text entry for the common case.
 *
 * No backend involvement: internal/httpapi/finding.go only ever range-checks cvss_score (0-10) and
 * gates both fields on class=vulnerability (docs/prd.md: "CVSS é documental: ele nunca sobrescreve
 * [a severidade]") -- the vector stays exactly what it always was, an opaque string PATCHed through
 * unchanged, and the score computed here is just a client-side convenience filled into that same
 * existing field.
 */

/** @typedef {"AV"|"AC"|"PR"|"UI"|"S"|"C"|"I"|"A"} CvssMetricKey */
/** @typedef {Record<CvssMetricKey, string>} CvssMetrics */

// The CVSS v3.1 base-metric weight tables (FIRST.org's own published constants). PR's own weight
// depends on Scope, since a scope-changing exploit that also needed privileges is weighted
// differently -- the one place a metric's own numeric contribution depends on another metric.
const AV_WEIGHT = { N: 0.85, A: 0.62, L: 0.55, P: 0.2 };
const AC_WEIGHT = { L: 0.77, H: 0.44 };
const PR_WEIGHT_UNCHANGED = { N: 0.85, L: 0.62, H: 0.27 };
const PR_WEIGHT_CHANGED = { N: 0.85, L: 0.68, H: 0.5 };
const UI_WEIGHT = { N: 0.85, R: 0.62 };
const CIA_WEIGHT = { H: 0.56, L: 0.22, N: 0 };

/**
 * CVSS_V31_METRICS is the ordered list the vector string itself follows (AV/AC/PR/UI/S/C/I/A), each
 * with its own values in the order they should render as options. labelKey is the short option text
 * (a <select>'s own visible option, e.g. "Network"); descKey is the fuller sentence shown as that
 * <select>'s own `title` tooltip once the value is chosen -- see cvssMetricTooltip below.
 * @type {Array<{key: CvssMetricKey, nameKey: string, values: Array<{value: string, labelKey: string, descKey: string}>}>}
 */
export const CVSS_V31_METRICS = [
  {
    key: "AV", nameKey: "cvss.metricAV",
    values: [
      { value: "N", labelKey: "cvss.avNetwork", descKey: "cvss.avNetworkDesc" },
      { value: "A", labelKey: "cvss.avAdjacent", descKey: "cvss.avAdjacentDesc" },
      { value: "L", labelKey: "cvss.avLocal", descKey: "cvss.avLocalDesc" },
      { value: "P", labelKey: "cvss.avPhysical", descKey: "cvss.avPhysicalDesc" },
    ],
  },
  {
    key: "AC", nameKey: "cvss.metricAC",
    values: [
      { value: "L", labelKey: "cvss.acLow", descKey: "cvss.acLowDesc" },
      { value: "H", labelKey: "cvss.acHigh", descKey: "cvss.acHighDesc" },
    ],
  },
  {
    key: "PR", nameKey: "cvss.metricPR",
    values: [
      { value: "N", labelKey: "cvss.prNone", descKey: "cvss.prNoneDesc" },
      { value: "L", labelKey: "cvss.prLow", descKey: "cvss.prLowDesc" },
      { value: "H", labelKey: "cvss.prHigh", descKey: "cvss.prHighDesc" },
    ],
  },
  {
    key: "UI", nameKey: "cvss.metricUI",
    values: [
      { value: "N", labelKey: "cvss.uiNone", descKey: "cvss.uiNoneDesc" },
      { value: "R", labelKey: "cvss.uiRequired", descKey: "cvss.uiRequiredDesc" },
    ],
  },
  {
    key: "S", nameKey: "cvss.metricS",
    values: [
      { value: "U", labelKey: "cvss.scopeUnchanged", descKey: "cvss.scopeUnchangedDesc" },
      { value: "C", labelKey: "cvss.scopeChanged", descKey: "cvss.scopeChangedDesc" },
    ],
  },
  {
    key: "C", nameKey: "cvss.metricC",
    values: [
      { value: "H", labelKey: "cvss.impactHigh", descKey: "cvss.confidentialityHighDesc" },
      { value: "L", labelKey: "cvss.impactLow", descKey: "cvss.confidentialityLowDesc" },
      { value: "N", labelKey: "cvss.impactNone", descKey: "cvss.confidentialityNoneDesc" },
    ],
  },
  {
    key: "I", nameKey: "cvss.metricI",
    values: [
      { value: "H", labelKey: "cvss.impactHigh", descKey: "cvss.integrityHighDesc" },
      { value: "L", labelKey: "cvss.impactLow", descKey: "cvss.integrityLowDesc" },
      { value: "N", labelKey: "cvss.impactNone", descKey: "cvss.integrityNoneDesc" },
    ],
  },
  {
    key: "A", nameKey: "cvss.metricA",
    values: [
      { value: "H", labelKey: "cvss.impactHigh", descKey: "cvss.availabilityHighDesc" },
      { value: "L", labelKey: "cvss.impactLow", descKey: "cvss.availabilityLowDesc" },
      { value: "N", labelKey: "cvss.impactNone", descKey: "cvss.availabilityNoneDesc" },
    ],
  },
];

export const CVSS_V31_PREFIX = "CVSS:3.1";

/** @param {string} vector @returns {CvssMetrics | null} null when the vector is not a
 * well-formed, complete CVSS v3.1 base vector -- every one of the 8 metrics present, exactly once,
 * with a value CVSS_V31_METRICS actually recognizes. A partial or foreign-version vector (v4.0, a
 * vector with Temporal/Environmental metrics appended, or hand-typed noise) deliberately does not
 * partially populate the picker: see finding-editor.js's own doc comment on why that would risk
 * silently discarding whatever the pentester had actually typed the moment any dropdown changed. */
export function parseCvssV31Vector(vector) {
  if (!vector || !vector.startsWith(CVSS_V31_PREFIX + "/")) return null;
  const parts = vector.slice(CVSS_V31_PREFIX.length + 1).split("/");
  /** @type {Partial<CvssMetrics>} */
  const found = {};
  for (const part of parts) {
    const [key, value] = part.split(":");
    if (!key || !value) return null;
    found[/** @type {CvssMetricKey} */ (key)] = value;
  }
  /** @type {Partial<CvssMetrics>} */
  const result = {};
  for (const metric of CVSS_V31_METRICS) {
    const value = found[metric.key];
    if (!value || !metric.values.some((v) => v.value === value)) return null;
    result[metric.key] = value;
  }
  if (Object.keys(found).length !== CVSS_V31_METRICS.length) return null;
  return /** @type {CvssMetrics} */ (result);
}

/** @param {Partial<CvssMetrics>} metrics @returns {boolean} true once every one of the 8 base
 * metrics has a value -- the point at which buildCvssV31Vector/calculateCvssV31Score both stop
 * returning null. */
export function isCvssV31Complete(metrics) {
  return CVSS_V31_METRICS.every((m) => Boolean(metrics[m.key]));
}

/** @param {Partial<CvssMetrics>} metrics @returns {string | null} */
export function buildCvssV31Vector(metrics) {
  if (!isCvssV31Complete(metrics)) return null;
  return CVSS_V31_PREFIX + "/" + CVSS_V31_METRICS.map((m) => `${m.key}:${metrics[m.key]}`).join("/");
}

// roundup is CVSS v3.1's own specified rounding function (section 8.3 of the spec, not ordinary
// rounding): "round up to the nearest 0.1", computed in integer space to avoid the false 4.34999...
// vs 4.35 kind of binary floating-point error a naive Math.ceil(x*10)/10 is exposed to.
function roundup(input) {
  const intInput = Math.round(input * 100000);
  if (intInput % 10000 === 0) return intInput / 100000;
  return (Math.floor(intInput / 10000) + 1) / 10;
}

/** @param {Partial<CvssMetrics>} metrics @returns {number | null} the base score, 0.0-10.0 rounded
 * to one decimal, or null until every metric is set. Implements CVSS v3.1's own published base
 * score formula (FIRST.org section 7.1/7.4) exactly -- verified against the spec's own worked
 * examples before this was wired into any UI. */
export function calculateCvssV31Score(metrics) {
  if (!isCvssV31Complete(metrics)) return null;
  const m = /** @type {CvssMetrics} */ (metrics);
  const iss = 1 - (1 - CIA_WEIGHT[m.C]) * (1 - CIA_WEIGHT[m.I]) * (1 - CIA_WEIGHT[m.A]);
  const scopeChanged = m.S === "C";
  const impact = scopeChanged
    ? 7.52 * (iss - 0.029) - 3.25 * Math.pow(iss - 0.02, 15)
    : 6.42 * iss;
  if (impact <= 0) return 0;
  const prWeight = (scopeChanged ? PR_WEIGHT_CHANGED : PR_WEIGHT_UNCHANGED)[m.PR];
  const exploitability = 8.22 * AV_WEIGHT[m.AV] * AC_WEIGHT[m.AC] * prWeight * UI_WEIGHT[m.UI];
  return scopeChanged
    ? roundup(Math.min(1.08 * (impact + exploitability), 10))
    : roundup(Math.min(impact + exploitability, 10));
}

/** The chosen option's own sentence -- "coloque também as descrições dos campos": the picker's own
 * popup dialog shows a metric's full name as its own label already (finding-editor.js's own
 * _renderCvssField), so this is just the description text underneath it, not a combined
 * "name: label — description" string built for a hover tooltip that no longer exists here.
 * @param {CvssMetricKey} key @param {string} value @returns {string} */
export function cvssOptionDescription(key, value) {
  const metric = CVSS_V31_METRICS.find((m) => m.key === key);
  const option = metric?.values.find((v) => v.value === value);
  return option ? t(option.descKey) : "";
}

/** FIRST.org's own published CVSS v3.1 qualitative severity rating (section 5), mapped onto this
 * codebase's five severity levels -- "None" (0.0) becomes "info", the closest analog docs/prd.md
 * section 4.1 has to a CVSS score of zero. Used only as an initial suggestion on the new-finding
 * screen (finding-create.js's own doc comment on _setCvssMetric explains the scoping): docs/prd.md
 * is explicit that "CVSS é documental... nunca sobrescreve a severidade automaticamente," which a
 * suggestion that never touches a value the pentester already chose respects, but re-deriving a
 * severity already stored on an existing finding (finding-editor.js) would not.
 * @param {number} score @returns {import("./api.js").Severity} */
export function severityFromCvssScore(score) {
  if (score >= 9.0) return "critical";
  if (score >= 7.0) return "high";
  if (score >= 4.0) return "medium";
  if (score >= 0.1) return "low";
  return "info";
}
