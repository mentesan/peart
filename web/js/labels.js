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
