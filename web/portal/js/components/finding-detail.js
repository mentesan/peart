// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import {
  severityLabels, classLabels, verificationLabels, dispositionLabels, retestResultLabels,
  clientFixStateLabels,
} from "/js/labels.js";
import "./evidence-lightbox.js";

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
/** The declaration's own timestamp is format: date-time, so it needs the same treatment the
 * engagement's generated_at gets: the browser's locale and time zone, falling back to the raw string
 * when the value is not a date this browser can read.
 * @param {string} iso @returns {string} */
function formatDeclaredAt(iso) {
  try {
    return new Intl.DateTimeFormat(navigator.language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
  } catch {
    return iso;
  }
}

export class PeartFindingDetail extends BaseElement {
  static properties = {
    _state: { state: true },
    _finding: { state: true },
    _siblingIndex: { state: true },
    _siblingCount: { state: true },
    _prevId: { state: true },
    _nextId: { state: true },
    _declaring: { state: true },
    _declareError: { state: true },
    _declared: { state: true },
  };

  constructor() {
    super();
    /** @type {"loading"|"loaded"|"not-found"|"error"} */
    this._state = "loading";
    // Whether the last declaration this screen sent was stored. Local state and nothing more: the
    // portal gains no route and no response field for it (task PORTAL-ALLOWLIST), because what it
    // says is about what just happened here, not about anything the server would have to remember.
    this._declared = false;
    /** @type {import("/js/api.js").PortalFinding | null} */
    this._finding = null;
    // Position among every published finding of the same engagement, in the same order the
    // engagement's own findings table lists them (publication order) -- reported directly, the
    // browser's own back/forward being the only way to move between findings until now. A missing
    // sibling list (the fetch failed, or this finding is not in it for some reason) just means no
    // nav renders; it is never worth blocking the finding detail itself over.
    this._siblingIndex = -1;
    this._siblingCount = 0;
    /** @type {string|null} */
    this._prevId = null;
    /** @type {string|null} */
    this._nextId = null;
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
      return;
    }
    this._loadSiblingNav();
  }

  /** Best-effort: a failure here never changes _state, since the finding itself already loaded
   * fine -- Previous/Next is a convenience on top of it, not a prerequisite for it. */
  async _loadSiblingNav() {
    try {
      const siblings = await api.collectAllPages(api.listFindings(/** @type {import("/js/api.js").PortalFinding} */ (this._finding).engagement_id));
      const index = siblings.findIndex((s) => s.id === this._findingId);
      if (index === -1) return;
      this._siblingIndex = index;
      this._siblingCount = siblings.length;
      this._prevId = index > 0 ? siblings[index - 1].id : null;
      this._nextId = index < siblings.length - 1 ? siblings[index + 1].id : null;
    } catch {
      // Left at the constructor's own defaults (no nav rendered): see this method's own doc comment.
    }
  }

  /** @param {string} id */
  _navigateTo(id) {
    window.location.href = `/finding.html?id=${encodeURIComponent(id)}`;
  }

  _renderSiblingNav() {
    if (this._siblingIndex === -1) return "";
    return html`
      <div class="peart-finding-nav">
        <button
          type="button"
          class="peart-finding-nav-prev"
          ?disabled=${!this._prevId}
          @click=${() => this._prevId && this._navigateTo(this._prevId)}
        >
          ← ${this.t("findingDetail.navPrevious")}
        </button>
        <span class="peart-finding-nav-position">
          ${this._siblingIndex + 1} ${this.t("findingDetail.navPositionOf")} ${this._siblingCount}
        </span>
        <button
          type="button"
          class="peart-finding-nav-next"
          ?disabled=${!this._nextId}
          @click=${() => this._nextId && this._navigateTo(this._nextId)}
        >
          ${this.t("findingDetail.navNext")} →
        </button>
      </div>
    `;
  }

  render() {
    if (this._state === "loading") {
      return html`<div class="peart-list-state">${this.t("findingDetail.loading")}</div>`;
    }
    if (this._state === "not-found") {
      return html`<div class="peart-list-state peart-list-state--error">${this.t("findingDetail.notFound")}</div>`;
    }
    if (this._state === "error") {
      return html`<div class="peart-list-state peart-list-state--error">${this.t("findingDetail.loadError")}</div>`;
    }
    const f = /** @type {import("/js/api.js").PortalFinding} */ (this._finding);
    const severity = f.severity_adjusted ?? f.severity;
    const severities = severityLabels();
    const classes = classLabels();
    const verifications = verificationLabels();
    const dispositions = dispositionLabels();
    return html`
      ${this._renderSiblingNav()}
      <div class="peart-finding-header">
        <h2>${f.display_id} — ${f.title}</h2>
        <span class="peart-severity-badge peart-severity-badge--${severity}">
          ${severities[severity] ?? severity}
        </span>
        ${f.under_revision ? html`<span class="peart-under-revision-badge">${this.t("engagementDetail.underRevision")}</span>` : ""}
      </div>

      <dl class="peart-finding-content">
        <dt>${this.t("field.class")}</dt><dd>${classes[f.class] ?? f.class}</dd>
        <dt>${this.t("engagementDetail.verificationStateLabel")}</dt>
        <dd>${verifications[f.verification_status] ?? f.verification_status}</dd>
        ${f.disposition !== "none"
          ? html`<dt>${this.t("findingDetail.dispositionLabel")}</dt><dd>${dispositions[f.disposition] ?? f.disposition}${
              f.disposition_reason ? html` — ${f.disposition_reason}` : ""
            }</dd>`
          : ""}
        ${f.remediation_due_on ? html`<dt>${this.t("field.remediationDueOn")}</dt><dd>${f.remediation_due_on}</dd>` : ""}
        ${f.executive_summary ? html`<dt>${this.t("field.executiveSummary")}</dt><dd>${f.executive_summary}</dd>` : ""}
        ${f.technical_description
          ? html`<dt>${this.t("field.technicalDescription")}</dt><dd>${f.technical_description}</dd>`
          : ""}
        ${f.risk ? html`<dt>${this.t("field.risk")}</dt><dd>${f.risk}</dd>` : ""}
        ${f.recommendation ? html`<dt>${this.t("field.recommendation")}</dt><dd>${f.recommendation}</dd>` : ""}
        ${f.cvss_vector
          ? html`<dt>${this.t("field.cvssVector")}</dt><dd>${f.cvss_vector} (${f.cvss_score ?? "—"})</dd>`
          : ""}
        ${f.references_note ? html`<dt>${this.t("field.referencesNote")}</dt><dd>${f.references_note}</dd>` : ""}
        ${f.defense_note ? html`<dt>${this.t("field.defenseNote")}</dt><dd>${f.defense_note}</dd>` : ""}
        ${f.deepening_impact ? html`<dt>${this.t("field.deepeningImpact")}</dt><dd>${f.deepening_impact}</dd>` : ""}
        ${f.chain_note ? html`<dt>${this.t("field.chainNote")}</dt><dd>${f.chain_note}</dd>` : ""}
        ${f.mappings.length > 0
          ? html`<dt>${this.t("field.mappings")}</dt><dd>${f.mappings.map((m) => `${m.taxonomy.toUpperCase()} ${m.code}`).join(", ")}</dd>`
          : ""}
      </dl>

      ${f.evidence.length > 0 ? this._renderEvidence(f.evidence) : ""}
      ${f.retests.length > 0 ? this._renderRetests(f.retests) : ""}
      ${this._renderDeclaration(f)}
      <peart-evidence-lightbox></peart-evidence-lightbox>
    `;
  }

  /** @param {import("/js/api.js").PortalEvidenceRef[]} evidence */
  _renderEvidence(evidence) {
    return html`
      <h3>${this.t("findingDetail.evidenceHeading")}</h3>
      <ul class="peart-evidence-list">
        ${evidence.map((e) => {
          const label = e.caption || this.t("findingDetail.evidenceAlt");
          return html`
            <li>
              ${e.kind === "image"
                ? html`
                    <button
                      type="button"
                      class="peart-evidence-zoom-trigger"
                      aria-label="${this.t("findingDetail.evidenceZoomTrigger")}: ${label}"
                      @click=${() => this._openLightbox(evidence, e)}
                    >
                      <img src=${api.renditionURL(e.rendition_id)} alt=${label}>
                    </button>
                  `
                : html`<a href=${api.renditionURL(e.rendition_id)}>${e.caption || e.kind}</a>`}
              ${e.caption ? html`<div class="peart-evidence-caption">${e.caption}</div>` : ""}
            </li>
          `;
        })}
      </ul>
    `;
  }

  /**
   * Opens the lightbox on one piece of evidence, handing it the whole image collection of the block
   * that was clicked so the reader can walk it without closing the dialog. The screen owns the list
   * and the position; the lightbox is a viewer and looks nothing up.
   *
   * Only image evidence travels: the non-image branch above renders a plain link and never opens
   * this dialog, so including those would make "3 of 5" count things the reader cannot step to.
   * @param {import("/js/api.js").PortalEvidenceRef[]} evidence
   * @param {import("/js/api.js").PortalEvidenceRef} activated
   */
  _openLightbox(evidence, activated) {
    const images = evidence.filter((e) => e.kind === "image");
    const items = images.map((e) => {
      const label = e.caption || this.t("findingDetail.evidenceAlt");
      return { src: api.renditionURL(e.rendition_id), alt: label, label };
    });
    /** @type {import("./evidence-lightbox.js").PeartEvidenceLightbox | null} */
    const lightbox = this.querySelector("peart-evidence-lightbox");
    lightbox?.open({ items, index: images.indexOf(activated) });
  }

  /**
   * The client's own declaration: what they last said, and the form to say something new.
   *
   * Deliberately below the retest history and visually separate from it, because the two are
   * different kinds of statement and the whole point of ADR 0021 is that a reader never mistakes one
   * for the other. What the consultancy verified is above; what this client says is here.
   * @param {import("/js/api.js").PortalFinding} f
   */
  _renderDeclaration(f) {
    const current = f.client_fix_declaration;
    const states = clientFixStateLabels();
    return html`
      <section class="peart-declaration">
        <h3>${this.t("declaration.heading")}</h3>
        <p class="peart-declaration-scope">${this.t("declaration.scopeNote")}</p>

        ${current
          ? html`<dl class="peart-finding-content">
              <dt>${this.t("declaration.currentLabel")}</dt>
              <dd>${states[current.state] ?? current.state}</dd>
              ${current.note ? html`<dt>${this.t("declaration.noteLabel")}</dt><dd>${current.note}</dd>` : ""}
              <dt>${this.t("declaration.declaredAtLabel")}</dt>
              <dd>${formatDeclaredAt(current.declared_at)}${
                current.declared_by_label ? ` \u2014 ${current.declared_by_label}` : ""}</dd>
            </dl>`
          : html`<p class="peart-declaration-empty">${this.t("declaration.none")}</p>`}

        ${this._declareError ? this.formError(this.t(this._declareError)) : ""}
        ${this._declared
          ? html`<div class="peart-declaration-confirmed" role="status">
              <p>${this.t("declaration.confirmedRecorded")}</p>
              <p>${this.t("declaration.confirmedReverify")}</p>
              <p>${this.t("declaration.confirmedNoChange")}</p>
            </div>`
          : ""}
        <form @submit=${this._submitDeclaration} @input=${this._clearConfirmation}>
          <div class="peart-field">
            <label for="declaration-state">${this.t("declaration.stateLabel")}</label>
            <select id="declaration-state" required>
              ${Object.entries(states).map(
                ([value, label]) => html`<option value=${value}>${label}</option>`,
              )}
            </select>
          </div>
          <div class="peart-field">
            <label for="declaration-note">${this.t("declaration.noteLabel")}</label>
            <textarea id="declaration-note" rows="3" maxlength="4000"></textarea>
          </div>
          <button type="submit" class="peart-button" ?disabled=${this._declaring}>
            ${this._declaring ? this.t("declaration.submitting") : this.t("declaration.submit")}
          </button>
        </form>
      </section>
    `;
  }

  /**
   * Sends one declaration and reloads the finding, so what the screen shows afterwards is what the
   * server stored rather than what this form happened to send. A failure keeps the form as it is,
   * with a message: silently swallowing it would make the client believe they told us something.
   * @param {Event} event
   */
  async _submitDeclaration(event) {
    event.preventDefault();
    if (this._declaring) return;
    const form = /** @type {HTMLFormElement} */ (event.target);
    const state = /** @type {HTMLSelectElement} */ (form.querySelector("#declaration-state")).value;
    const note = /** @type {HTMLTextAreaElement} */ (form.querySelector("#declaration-note")).value;

    this._declaring = true;
    this._declareError = "";
    this._declared = false;
    try {
      await api.declareFix(this._findingId, { state, note });
      await this._load();
      this._declared = true;
    } catch {
      this._declareError = "declaration.failed";
    } finally {
      this._declaring = false;
    }
  }

  /**
   * Drops the confirmation the moment the client starts writing again.
   *
   * It is a receipt for the declaration that was stored, and once a new one is being typed it refers
   * to a state that is no longer the one on screen. Bound to the form rather than to the textarea so
   * that changing the state select counts as starting over too -- a select fires input on change.
   * No timer: a message that disappears while someone is still reading it is worse than one that
   * stays, and the event that makes it wrong is the one that should remove it.
   */
  _clearConfirmation() {
    this._declared = false;
  }

  /** @param {import("/js/api.js").PortalRetest[]} retests */
  _renderRetests(retests) {
    const results = retestResultLabels();
    return html`
      <h3>${this.t("findingDetail.retestHistoryHeading")}</h3>
      <ul class="peart-retest-list">
        ${retests.map((r) => html`
          <li class="peart-retest-item">
            <div>
              <span>${r.performed_on}</span> —
              <span class="peart-retest-result">${results[r.result] ?? r.result}</span>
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
