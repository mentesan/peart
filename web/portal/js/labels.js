// @ts-check

/**
 * Portuguese display labels for api.js's enum typedefs, the portal's own copy: nothing here is
 * imported from web/js/labels.js (task 8.14's own acceptance line), even where a label happens to
 * read the same word for word.
 */

/** @type {Record<string, string>} */
export const SEVERITY_LABELS = {
  critical: "Crítica",
  high: "Alta",
  medium: "Média",
  low: "Baixa",
  info: "Informativa",
};

/** @type {Record<string, string>} */
export const CLASS_LABELS = {
  vulnerability: "Vulnerabilidade",
  observation: "Observação",
  defect: "Defeito",
};

/** @type {Record<string, string>} */
export const VERIFICATION_LABELS = {
  open: "Aberto",
  partially_fixed: "Parcialmente corrigido",
  fixed: "Corrigido",
  reopened: "Reaberto",
};

/** @type {Record<string, string>} */
export const DISPOSITION_LABELS = {
  none: "Nenhuma",
  risk_accepted: "Risco aceito",
  false_positive: "Falso positivo",
  out_of_scope: "Fora de escopo",
};

/** @type {Record<string, string>} */
export const RETEST_RESULT_LABELS = {
  effective: "Efetivo",
  partially_effective: "Parcialmente efetivo",
  ineffective: "Inefetivo",
};

/** @type {Record<string, string>} */
export const REPORT_FORMAT_LABELS = {
  pdf: "PDF",
  markdown: "Markdown",
  xlsx: "Planilha (XLSX)",
};
