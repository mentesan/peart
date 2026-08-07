// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";

/**
 * SEVERITY_LABELS is the one place a Severity enum value (api/openapi.yaml, internal/domain's
 * Severity) becomes the Portuguese word a pentester reads. Every consumer of this component gets
 * the label for free instead of re-deriving it, which is what keeps every severity display in the
 * interface using the same five words.
 * @type {Record<string, string>}
 */
const SEVERITY_LABELS = {
  critical: "Crítica",
  high: "Alta",
  medium: "Média",
  low: "Baixa",
  info: "Informativa",
};

/**
 * PeartSeverityBadge renders one Severity value as a colored pill carrying its own text label, never
 * color alone (docs/ux-flows.md section 1: "cor nunca é o único portador de informação"). That single
 * decision is what survives daltonism, black-and-white printing and a screen reader in the same
 * stroke -- removing the label would quietly break the report's own print path along with this page.
 *
 * Visuals live in web/components.css as plain classes (`.peart-severity-badge--<severity>`), not in a
 * Lit `static styles` block: web/js/base.js's light DOM override means a style block would never be
 * adopted, and CLAUDE.md's own rationale for light DOM is exactly that global CSS should carry this
 * kind of visual, not a scoped stylesheet per component.
 *
 * @element peart-severity-badge
 * @attr {string} severity One of Severity's five values. An unrecognised value is still rendered,
 *   as its own literal text, rather than silently hidden -- an unmapped value is a bug to notice on
 *   screen, not to swallow.
 */
export class PeartSeverityBadge extends BaseElement {
  static properties = {
    severity: { type: String },
  };

  constructor() {
    super();
    /** @type {string} */
    this.severity = "info";
  }

  render() {
    const label = SEVERITY_LABELS[this.severity] ?? this.severity;
    return html`<span class="peart-severity-badge peart-severity-badge--${this.severity}">${label}</span>`;
  }
}

customElements.define("peart-severity-badge", PeartSeverityBadge);
