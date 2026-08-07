// @ts-check

/**
 * Portuguese display labels for api.js's enum typedefs, shared by every page that shows one of
 * these values so the same value never gets a second, slightly different translation somewhere
 * else. Pulled out once web/js/components/finding-editor.js needed the same maps
 * web/js/components/findings-list.js already had -- the second real use is what earns a shared
 * module, not the first.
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
export const PUBLICATION_LABELS = {
  draft: "Rascunho",
  published: "Publicado",
  published_with_pending_changes: "Publicado, com pendência",
};

/** @type {Record<string, string>} */
export const VERIFICATION_LABELS = {
  open: "Aberto",
  partially_fixed: "Parcialmente corrigido",
  fixed: "Corrigido",
  reopened: "Reaberto",
};

/** @type {Record<string, string>} */
export const COVERAGE_STATUS_LABELS = {
  tested_no_finding: "Testado, sem achado",
  tested_with_finding: "Testado, com achado",
  not_tested: "Não testado",
  not_applicable: "Não aplicável",
};

/**
 * COVERAGE_STATUSES_REQUIRING_REASON are CoverageStatus values docs/ux-flows.md section 7 requires
 * a reason for -- both here and, authoritatively, server-side; this list only lets the coverage
 * page ask for one before making a request that would otherwise be refused for missing it.
 * @type {string[]}
 */
export const COVERAGE_STATUSES_REQUIRING_REASON = ["not_tested", "not_applicable"];

/**
 * FIELD_LABELS names every field a finding's editable content can be known by, keyed exactly as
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
 * @type {Record<string, string>}
 */
export const FIELD_LABELS = {
  display_id: "ID",
  asset_id: "Ativo",
  title: "Título",
  class: "Classe",
  severity: "Severidade",
  severity_adjusted: "Severidade ajustada",
  severity_adjust_reason: "Motivo do ajuste de severidade",
  cvss_vector: "Vetor CVSS",
  cvss_score: "Nota CVSS",
  remediation_due_on: "Prazo de remediação",
  executive_summary: "Resumo executivo",
  technical_description: "Descrição técnica",
  recommendation: "Recomendação",
  defense_note: "Nota de defesa",
  deepening_impact: "Aprofundamento de impacto",
  chain_note: "Nota de encadeamento",
  mappings: "Mapeamentos (CWE/OWASP)",
  exploitation_steps: "Passos de exploração (interno)",
  reproduction_checklist: "Checklist de reprodução (interno)",
  objection_draft: "Minuta de contestação (interno)",
  presentation_notes: "Notas de apresentação (interno)",
};
