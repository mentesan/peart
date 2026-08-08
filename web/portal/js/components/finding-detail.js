// @ts-check
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { SEVERITY_LABELS, CLASS_LABELS, VERIFICATION_LABELS, DISPOSITION_LABELS, RETEST_RESULT_LABELS } from "/js/labels.js";

/**
 * PeartFindingDetail is docs/ux-flows.md section 9 step 4: the fields destined for the client,
 * evidence renditions and the retest history. The finding id comes from this page's own URL query
 * string (?id=...), never embedded in the page.
 *
 * What does not render here, by construction, because GET /findings/{id} never returns it: any
 * internal_only field, who is editing, or which fields are changing (docs/ux-flows.md section 9's
 * own "o que não acontece"). under_revision is the only signal shown while an edit is in progress,
 * with no further detail -- the neutral indicator step 5 asks for.
 */
export class PeartFindingDetail extends BaseElement {
  static properties = {
    _state: { state: true },
    _finding: { state: true },
  };

  constructor() {
    super();
    /** @type {"loading"|"loaded"|"not-found"|"error"} */
    this._state = "loading";
    /** @type {import("/js/api.js").PortalFinding | null} */
    this._finding = null;
  }

  get _findingId() {
    return new URLSearchParams(window.location.search).get("id") ?? "";
  }

  connectedCallback() {
    super.connectedCallback();
    this._load();
  }

  async _load() {
    if (!this._findingId) {
      this._state = "not-found";
      return;
    }
    try {
      this._finding = await api.getFinding(this._findingId);
      this._state = "loaded";
    } catch (err) {
      this._state = err instanceof api.ApiError && err.status === 404 ? "not-found" : "error";
    }
  }

  render() {
    if (this._state === "loading") {
      return html`<div class="peart-list-state">Carregando achado…</div>`;
    }
    if (this._state === "not-found") {
      return html`<div class="peart-list-state peart-list-state--error">Achado não encontrado.</div>`;
    }
    if (this._state === "error") {
      return html`<div class="peart-list-state peart-list-state--error">Falha ao carregar o achado.</div>`;
    }
    const f = /** @type {import("/js/api.js").PortalFinding} */ (this._finding);
    const severity = f.severity_adjusted ?? f.severity;
    return html`
      <div class="peart-finding-header">
        <h2>${f.display_id} — ${f.title}</h2>
        <span class="peart-severity-badge peart-severity-badge--${severity}">
          ${SEVERITY_LABELS[severity] ?? severity}
        </span>
        ${f.under_revision ? html`<span class="peart-under-revision-badge">Em revisão</span>` : ""}
      </div>

      <dl class="peart-finding-content">
        <dt>Classe</dt><dd>${CLASS_LABELS[f.class] ?? f.class}</dd>
        <dt>Estado de verificação</dt><dd>${VERIFICATION_LABELS[f.verification_status] ?? f.verification_status}</dd>
        ${f.disposition !== "none"
          ? html`<dt>Disposição</dt><dd>${DISPOSITION_LABELS[f.disposition] ?? f.disposition}${
              f.disposition_reason ? html` — ${f.disposition_reason}` : ""
            }</dd>`
          : ""}
        ${f.remediation_due_on ? html`<dt>Prazo de remediação</dt><dd>${f.remediation_due_on}</dd>` : ""}
        ${f.executive_summary ? html`<dt>Resumo executivo</dt><dd>${f.executive_summary}</dd>` : ""}
        ${f.technical_description ? html`<dt>Descrição técnica</dt><dd>${f.technical_description}</dd>` : ""}
        ${f.recommendation ? html`<dt>Recomendação</dt><dd>${f.recommendation}</dd>` : ""}
        ${f.cvss_vector ? html`<dt>Vetor CVSS</dt><dd>${f.cvss_vector} (${f.cvss_score ?? "—"})</dd>` : ""}
        ${f.defense_note ? html`<dt>Nota de defesa</dt><dd>${f.defense_note}</dd>` : ""}
        ${f.deepening_impact ? html`<dt>Aprofundamento de impacto</dt><dd>${f.deepening_impact}</dd>` : ""}
        ${f.chain_note ? html`<dt>Nota de encadeamento</dt><dd>${f.chain_note}</dd>` : ""}
        ${f.mappings.length > 0
          ? html`<dt>Mapeamentos</dt><dd>${f.mappings.map((m) => `${m.taxonomy.toUpperCase()} ${m.code}`).join(", ")}</dd>`
          : ""}
      </dl>

      ${f.evidence.length > 0 ? this._renderEvidence(f.evidence) : ""}
      ${f.retests.length > 0 ? this._renderRetests(f.retests) : ""}
    `;
  }

  /** @param {import("/js/api.js").PortalEvidenceRef[]} evidence */
  _renderEvidence(evidence) {
    return html`
      <h3>Evidências</h3>
      <ul class="peart-evidence-list">
        ${evidence.map((e) => html`
          <li>
            ${e.kind === "image"
              ? html`<img src=${api.renditionURL(e.rendition_id)} alt=${e.caption || "Evidência"}>`
              : html`<a href=${api.renditionURL(e.rendition_id)}>${e.caption || e.kind}</a>`}
            ${e.caption ? html`<div class="peart-evidence-caption">${e.caption}</div>` : ""}
          </li>
        `)}
      </ul>
    `;
  }

  /** @param {import("/js/api.js").PortalRetest[]} retests */
  _renderRetests(retests) {
    return html`
      <h3>Histórico de retestes</h3>
      <ul class="peart-retest-list">
        ${retests.map((r) => html`
          <li class="peart-retest-item">
            <div>
              <span>${r.performed_on}</span> —
              <span class="peart-retest-result">${RETEST_RESULT_LABELS[r.result] ?? r.result}</span>
            </div>
            ${r.notes ? html`<div>${r.notes}</div>` : ""}
            ${r.evidence.length > 0 ? this._renderEvidence(r.evidence) : ""}
          </li>
        `)}
      </ul>
    `;
  }
}
customElements.define("peart-finding-detail", PeartFindingDetail);
