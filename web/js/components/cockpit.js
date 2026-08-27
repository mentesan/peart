// @ts-check
import { html } from "lit";
import { repeat } from "lit/directives/repeat.js";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { coverageStatusLabels } from "../labels.js";
import "./list-state.js";

/** @param {string} stepId @param {string} techniqueId @returns {string} */
function coverageKey(stepId, techniqueId) {
  return `${stepId}:${techniqueId}`;
}

/**
 * PeartCockpit is task UI-1's page component: the three-panel execution cockpit's shell and its
 * left panel, the methodology navigator. The center panel (technique detail) and right panel
 * (execution actions) are placeholders here -- UI-2 and UI-3 fill them in -- this task only wires the
 * shell's grid and the URL-carried selection (`?step=&technique=`) both later tasks read.
 *
 * Reads `engagement`/`asset` from the URL the same way coverage-matrix.js does, and follows its own
 * "no asset yet" handling with one difference: rather than a picker page a pentester clicks through,
 * this auto-selects the engagement's own first asset and reflects that choice into the URL with
 * history.replaceState (never pushState -- this is a default being filled in, not a navigation the
 * back button should undo) so a reload or a bookmark keeps showing the same asset. Most engagements
 * carry only a handful of assets, and the cockpit's whole point is getting a pentester into the
 * navigator quickly; an engagement with none at all still gets an explicit empty state, never a
 * silent blank screen.
 *
 * A technique's status is never stored on this element; it is derived, every render, from
 * _coverageByKey (methodology_step_id:technique_id -> the one execution_coverage row for it, or
 * absent for not_tested, execution-coverage.go's own contract). GET .../methodology returns each
 * step's own technique links (StepTechnique: technique_id, external_id, position) but no technique
 * title -- the methodology's own content has no locale of its own, unlike a technique's, so this
 * loads GET /techniques once (api.listTechniques, in the interface's own resolved locale,
 * document.documentElement.lang -- already set by the time connectedCallback's own body runs,
 * web/js/i18n.js's own load()) and joins by id, the same "load the small global catalogue once, join
 * client-side" approach coverage-matrix.js already takes for test case titles. The per-technique
 * finding-count badge has the same shape problem: ExecutionCoverage itself carries no count, only a
 * status, so GET .../execution-rollup's own by_technique map (api.getExecutionRollup) is the actual
 * source, exactly the count it exists to answer.
 *
 * Every step's progress bar is a data-driven width, so it is never a `style="width:...%"` binding:
 * docs/security.md section 11's own CSP (`style-src 'self'`, no `unsafe-inline`) blocks a literal
 * inline style attribute the same way it blocks an inline `<style>` block. Lit's own plain
 * `style=${...}` binding writes exactly that attribute -- it would render fine in a test with no CSP
 * enforced but be silently dropped in a real browser. This applies the width through the CSSOM
 * instead (`updated()`, `element.style.setProperty`), the same pattern web/js/textarea-size.js's own
 * applyRememberedHeights already established for the same reason -- see that module's own doc
 * comment for the full reasoning. `data-progress-applied` is what makes re-running this on every
 * render idempotent: a bar whose own percentage has not changed since the last render is never
 * touched again.
 *
 * @element peart-cockpit
 * @attr {string} engagement-id
 * @attr {string} asset-id
 */
export class PeartCockpit extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    assetId: { type: String, attribute: "asset-id" },
    _status: { state: true },
    _errorMessage: { state: true },
    _methodology: { state: true },
    _assets: { state: true },
    _methodologyOptions: { state: true },
    _bindSelection: { state: true },
    _binding: { state: true },
    _bindError: { state: true },
    _selectedStepId: { state: true },
    _selectedTechniqueId: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    this.assetId = "";
    this._status = "loading";
    this._errorMessage = "";
    /** @type {import("../api.js").MethodologyDetail | null} */
    this._methodology = null;
    /** @type {import("../api.js").Asset[]} */
    this._assets = [];
    /** @type {import("../api.js").Methodology[]} */
    this._methodologyOptions = [];
    this._bindSelection = "";
    this._binding = false;
    this._bindError = "";
    this._selectedStepId = "";
    this._selectedTechniqueId = "";
    /** @type {Map<string, import("../api.js").ExecutionCoverage>} */
    this._coverageByKey = new Map();
    /** @type {Map<string, number>} */
    this._findingCountByTechniqueId = new Map();
    /** @type {Map<string, string>} */
    this._techniqueTitleById = new Map();
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _load's own early-return branches call this.t() straight away,
    // outside render(), so it needs the same catalog-ready guarantee BaseElement gives render()
    // itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    const params = new URLSearchParams(location.search);
    if (!this.engagementId) this.engagementId = params.get("engagement") || "";
    if (!this.assetId) this.assetId = params.get("asset") || "";
    this._selectedStepId = params.get("step") || "";
    this._selectedTechniqueId = params.get("technique") || "";
    this._load();
  }

  /** Applies every step's own progress-bar width through the CSSOM -- see this class's own top doc
   * comment for why never a `style=` binding. */
  updated() {
    for (const el of /** @type {NodeListOf<HTMLElement>} */ (this.querySelectorAll("[data-progress-pct]"))) {
      const pct = el.dataset.progressPct ?? "0";
      if (el.dataset.progressApplied === pct) continue;
      el.dataset.progressApplied = pct;
      el.style.setProperty("width", `${pct}%`);
    }
  }

  async _load() {
    if (!this.engagementId) {
      this._status = "error";
      this._errorMessage = this.t("cockpit.noEngagementSelected");
      return;
    }
    if (!this.assetId) {
      this._status = "loading";
      try {
        this._assets = await api.listAssets(this.engagementId);
      } catch (err) {
        this._status = "error";
        this._errorMessage = api.apiErrorMessage(err, this.t("cockpit.loadError"));
        return;
      }
      if (this._assets.length === 0) {
        this._status = "no-asset";
        return;
      }
      this.assetId = this._assets[0].id;
      const url = new URL(location.href);
      url.searchParams.set("engagement", this.engagementId);
      url.searchParams.set("asset", this.assetId);
      history.replaceState({}, "", url);
    }

    this._status = "loading";

    // Fired together, genuinely in parallel: methodologyPromise's own outcome decides whether the
    // other three are even needed, but all four are already in flight by the time that decision is
    // made, never awaited one after another first.
    const methodologyPromise = api.getEngagementMethodology(this.engagementId);
    const coveragePromise = api.listExecutionCoverage(this.engagementId, { asset_id: this.assetId });
    const rollupPromise = api.getExecutionRollup(this.engagementId, { asset_id: this.assetId });
    const techniquesPromise = api.listTechniques(document.documentElement.lang);

    /** @type {import("../api.js").MethodologyDetail} */
    let methodology;
    try {
      methodology = await methodologyPromise;
    } catch (err) {
      // Drains the other three so a genuinely unrelated rejection among them never surfaces as an
      // unhandled promise rejection just because nothing else was ever going to await it.
      await Promise.allSettled([coveragePromise, rollupPromise, techniquesPromise]);
      if (err instanceof api.ApiError && err.status === 404) {
        this._status = "no-methodology";
        this._bindSelection = "";
        this._bindError = "";
        try {
          this._methodologyOptions = await api.listMethodologies();
        } catch (optErr) {
          this._status = "error";
          this._errorMessage = api.apiErrorMessage(optErr, this.t("cockpit.loadError"));
        }
        return;
      }
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("cockpit.loadError"));
      return;
    }

    try {
      const [coverage, rollup, techniques] = await Promise.all([coveragePromise, rollupPromise, techniquesPromise]);
      this._methodology = methodology;
      this._coverageByKey = new Map(
        coverage.map((row) => [coverageKey(row.methodology_step_id, row.technique_id), row]),
      );
      this._findingCountByTechniqueId = new Map(
        Object.entries(rollup.by_technique ?? {}).map(([id, entry]) => [id, entry.total]),
      );
      this._techniqueTitleById = new Map(techniques.map((technique) => [technique.id, technique.title]));
      this._status = "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("cockpit.loadError"));
    }
  }

  /** @param {string} stepId @param {string} techniqueId @returns {string} */
  _statusFor(stepId, techniqueId) {
    return this._coverageByKey.get(coverageKey(stepId, techniqueId))?.status ?? "not_tested";
  }

  /** @param {import("../api.js").MethodologyStep} step
   * @returns {{tested: number, total: number}} */
  _stepProgress(step) {
    let tested = 0;
    for (const technique of step.techniques) {
      const status = this._statusFor(step.id, technique.technique_id);
      if (status === "tested_no_finding" || status === "tested_with_finding") tested++;
    }
    return { tested, total: step.techniques.length };
  }

  /** Updates the URL (`?step=&technique=`) via pushState -- a real history entry, since moving
   * between techniques is navigation a pentester expects the back button to undo -- and marks the
   * clicked row aria-current, without reloading any data. UI-2 and UI-3 are what will eventually
   * react to step/technique changing in the URL; this task only ever writes it.
   * @param {string} stepId @param {string} techniqueId */
  _selectTechnique(stepId, techniqueId) {
    this._selectedStepId = stepId;
    this._selectedTechniqueId = techniqueId;
    const url = new URL(location.href);
    url.searchParams.set("engagement", this.engagementId);
    url.searchParams.set("asset", this.assetId);
    url.searchParams.set("step", stepId);
    url.searchParams.set("technique", techniqueId);
    history.pushState({}, "", url);
  }

  /** @param {Event} event */
  _onBindSelectChange(event) {
    this._bindSelection = /** @type {HTMLSelectElement} */ (event.target).value;
  }

  async _bind() {
    if (!this._bindSelection) return;
    this._binding = true;
    this._bindError = "";
    try {
      await api.bindEngagementMethodology(this.engagementId, { methodology_id: this._bindSelection });
      this.notify(this.t("cockpit.bindSuccess"));
      await this._load();
    } catch (err) {
      this._bindError = api.apiErrorMessage(err, this.t("cockpit.bindError"));
    } finally {
      this._binding = false;
    }
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("cockpit.loading")}></peart-list-state>`;
    }
    if (this._status === "error") {
      return html`<peart-list-state state="error" message=${this._errorMessage} @peart-retry=${this._load}></peart-list-state>`;
    }
    if (this._status === "no-asset") {
      return html`<peart-list-state state="empty" message=${this.t("cockpit.noAssetsInEngagement")}></peart-list-state>`;
    }
    if (this._status === "no-methodology") {
      return this._renderBind();
    }
    return this._renderShell();
  }

  _renderBind() {
    return html`
      <peart-list-state state="empty" message=${this.t("cockpit.noMethodologyBound")}>
        <div slot="action" class="peart-cockpit-bind">
          <select class="peart-cockpit-bind-select" @change=${this._onBindSelectChange}>
            <option value="" ?selected=${!this._bindSelection}>${this.t("cockpit.bindPlaceholder")}</option>
            ${this._methodologyOptions.map(
              (methodology) => html`
                <option value=${methodology.id} ?selected=${this._bindSelection === methodology.id}>
                  ${methodology.title} (${methodology.version})
                </option>
              `,
            )}
          </select>
          <button
            type="button"
            class="peart-button peart-button--primary"
            ?disabled=${!this._bindSelection || this._binding}
            @click=${this._bind}
          >
            ${this._binding ? this.t("cockpit.binding") : this.t("cockpit.bindButton")}
          </button>
          ${this._bindError ? html`<p class="peart-field-error" role="alert">${this._bindError}</p>` : ""}
        </div>
      </peart-list-state>
    `;
  }

  _renderShell() {
    const methodology = /** @type {import("../api.js").MethodologyDetail} */ (this._methodology);
    return html`
      <div class="peart-cockpit">
        <nav class="peart-cockpit-navigator" aria-label=${this.t("cockpit.navigatorTitle")}>
          <h2 class="peart-cockpit-panel-title">${this.t("cockpit.navigatorTitle")}</h2>
          ${methodology.steps.length === 0
            ? html`<p class="peart-cockpit-placeholder">${this.t("cockpit.methodologyEmpty")}</p>`
            : repeat(methodology.steps, (step) => step.id, (step) => this._renderStep(step))}
        </nav>
        <section class="peart-cockpit-detail" aria-label=${this.t("cockpit.detailTitle")}>
          <p class="peart-cockpit-placeholder">${this.t("cockpit.detailPlaceholder")}</p>
        </section>
        <aside class="peart-cockpit-execution" aria-label=${this.t("cockpit.executionTitle")}>
          <p class="peart-cockpit-placeholder">${this.t("cockpit.executionPlaceholder")}</p>
        </aside>
      </div>
    `;
  }

  /** @param {import("../api.js").MethodologyStep} step */
  _renderStep(step) {
    const { tested, total } = this._stepProgress(step);
    const pct = total === 0 ? 0 : Math.round((tested / total) * 100);
    return html`
      <section class="peart-cockpit-step" data-step-id=${step.id}>
        <header class="peart-cockpit-step-header">
          <span class="peart-cockpit-step-position">${step.position}</span>
          <h3 class="peart-cockpit-step-title">${step.title}</h3>
          <span class="peart-cockpit-step-count">${tested}/${total}</span>
        </header>
        <div class="peart-cockpit-progress" role="img" aria-label="${tested}/${total}">
          <div class="peart-cockpit-progress-bar" data-progress-pct=${pct}></div>
        </div>
        <ul class="peart-cockpit-technique-list">
          ${repeat(
            step.techniques,
            (technique) => technique.technique_id,
            (technique) => this._renderTechnique(step, technique),
          )}
        </ul>
      </section>
    `;
  }

  /**
   * @param {import("../api.js").MethodologyStep} step
   * @param {import("../api.js").StepTechnique} technique
   */
  _renderTechnique(step, technique) {
    const status = this._statusFor(step.id, technique.technique_id);
    const title = this._techniqueTitleById.get(technique.technique_id) || technique.external_id;
    const findingCount = this._findingCountByTechniqueId.get(technique.technique_id) ?? 0;
    const selected = this._selectedStepId === step.id && this._selectedTechniqueId === technique.technique_id;
    const statusLabel = coverageStatusLabels()[status] ?? status;
    return html`
      <li class="peart-cockpit-technique-item">
        <button
          type="button"
          class="peart-cockpit-technique"
          data-technique-id=${technique.technique_id}
          aria-current=${selected ? "true" : "false"}
          @click=${() => this._selectTechnique(step.id, technique.technique_id)}
        >
          <span
            class="peart-cockpit-status-dot peart-cockpit-status-dot--${status}"
            title=${statusLabel}
            aria-hidden="true"
          ></span>
          <code class="peart-cockpit-technique-id">${technique.external_id}</code>
          <span class="peart-cockpit-technique-title">${title}</span>
          ${findingCount > 0 ? html`<span class="peart-cockpit-finding-badge">${findingCount}</span>` : ""}
        </button>
      </li>
    `;
  }
}

customElements.define("peart-cockpit", PeartCockpit);
