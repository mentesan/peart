// @ts-check
import { html, nothing } from "lit";
import { repeat } from "lit/directives/repeat.js";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { coverageStatusLabels, fieldLabels, severityLabels } from "../labels.js";
import "./list-state.js";

/** @param {string} stepId @param {string} techniqueId @returns {string} */
function coverageKey(stepId, techniqueId) {
  return `${stepId}:${techniqueId}`;
}

/** Returns url when it is an http(s) URL, "" otherwise -- a reference with any other scheme is
 * rendered as plain text, never as a clickable href, so a catalogue entry can never smuggle a
 * javascript: or data: URL into the DOM.
 * @param {string} url @returns {string} */
function safeHref(url) {
  try {
    const u = new URL(url, location.origin);
    return u.protocol === "https:" || u.protocol === "http:" ? url : "";
  } catch {
    return "";
  }
}

/**
 * PeartCockpit is the execution cockpit's three-panel shell (task UI-1: the shell and its left
 * panel, the methodology navigator; task UI-2: the center panel, technique detail; task UI-3: the
 * right panel, the execution status control).
 *
 * The right panel is contextual to the selected technique exactly like the center one: it reads
 * _selectedStepId/_selectedTechniqueId and derives the persisted status from _statusFor, the same
 * function the navigator's own dots already read, so the two never disagree about what "current
 * status" means. Its own draft state (_pendingStatus, _pendingReason, _reasonError, _coverageError)
 * is reset in the same single place UI-2 already funnels every selection change through --
 * _loadTechniqueDetail, reached from a click, popstate, and a ready deep link -- rather than a
 * second, parallel reset path that could drift from it and leave a previous technique's draft
 * reason bleeding into the next one.
 *
 * _pendingStatus is "" until the pentester clicks a status in the segmented control that requires a
 * reason (not_tested, not_applicable); until then, the control's own active option is whatever
 * _statusFor already reports. _pendingReason is null until the pentester either clicks a
 * reason-requiring status or types into the reason field directly; until then, the field's own
 * displayed value falls back to the coverage row's own current reason, so reopening an already
 * not_tested/not_applicable technique shows its real reason immediately, with no click needed to
 * reveal it. A status that does not require a reason (tested_no_finding, tested_with_finding)
 * commits immediately, on click, via api.setExecutionCoverage -- no draft state involved at all.
 *
 * UI-2 also closes a gap UI-1 left open: clicking a technique already wrote `?step=&technique=` into
 * the URL via pushState, but nothing read it back except the very first connectedCallback. Selection
 * is now a single path -- _loadTechniqueDetail, reached from three places that can each change which
 * technique is selected: _selectTechnique (a click), a `popstate` listener (the browser's own
 * back/forward, added in connectedCallback and removed in disconnectedCallback so the MPA never
 * leaks a listener across pages), and _load itself when the shell finishes ready with a technique
 * already named in the URL (a deep link or a reload). Without the popstate handler, back/forward
 * would move the navigator's own aria-current highlight (a plain reactive property) while leaving
 * the center pane showing whatever was last fetched -- silently wrong, not just stale.
 *
 * _loadTechniqueDetail is guarded by _detailSeq, a plain (non-reactive) counter: two rapid clicks
 * fire two overlapping GET /techniques/{ref} requests, and network order does not have to match
 * click order, so a response is only ever applied if the sequence number captured when it was sent
 * still matches the counter when it resolves. A superseded response is discarded instead of
 * flashing the wrong technique's detail on screen for a moment.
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
 * Task UI-4 closes the cycle the execution panel opened: "Criar achado desta técnica" is a
 * quick-capture form, not the full editor -- title, a required severity (no server default, unlike
 * class), and the three pre-fillable content fields, nothing else. Opening it calls
 * api.getFindingFromTechniqueDefaults for the selected technique, in the interface's own locale-
 * agnostic contract (the server resolves the engagement's own report_locale, never the interface's,
 * so what the pentester edits is exactly what CreateFindingFromTechnique would freeze into
 * technique_snapshot if submitted unchanged). Its own draft state (_creatingFinding, _findingForm,
 * _findingDefaultsStatus, _findingFieldErrors) resets in the same _loadTechniqueDetail funnel every
 * other panel's draft state already resets in -- see above.
 *
 * A created finding's own response carries the Finding, not the updated coverage row or rollup
 * count -- unlike _commitCoverage's single-row merge, _reloadCoverageAndRollup (shared with _load's
 * own initial fetch) refetches both wholesale and rebuilds _coverageByKey and
 * _findingCountByTechniqueId from scratch, so the navigator's dot and badge catch up with no reload.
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
    _detailStatus: { state: true },
    _detail: { state: true },
    _detailError: { state: true },
    _pendingStatus: { state: true },
    _pendingReason: { state: true },
    _coverageSaving: { state: true },
    _coverageError: { state: true },
    _reasonError: { state: true },
    _creatingFinding: { state: true },
    _findingDefaultsStatus: { state: true },
    _findingDefaultsError: { state: true },
    _findingForm: { state: true },
    _findingSaving: { state: true },
    _findingError: { state: true },
    _findingFieldErrors: { state: true },
    _createdFindingId: { state: true },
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
    this._detailStatus = "idle";
    /** @type {import("../api.js").TechniqueDetail | null} */
    this._detail = null;
    this._detailError = "";
    // Not reactive on purpose: only ever compared inside _loadTechniqueDetail, never read by
    // render(), so bumping it must never by itself trigger a re-render -- see this class's own top
    // doc comment for what it guards against.
    this._detailSeq = 0;
    // "" means no reason-requiring status has been clicked yet for the current technique -- the
    // segmented control's own active option falls back to _statusFor's persisted status instead.
    this._pendingStatus = "";
    // null (never "") means no local edit yet -- the reason field falls back to the coverage row's
    // own current reason. A real edit, even to an empty string, sets this to "" explicitly, which is
    // how a pentester can deliberately clear a previously saved reason before typing a new one.
    /** @type {string | null} */
    this._pendingReason = null;
    this._coverageSaving = false;
    this._coverageError = "";
    this._reasonError = "";
    this._creatingFinding = false;
    // "idle" until _openCreateFinding fires; "loading" while its own GET is in flight; "ready" once
    // _findingForm is pre-filled; "error" (e.g. the technique_ref 404s) shows _findingDefaultsError
    // instead of the form.
    this._findingDefaultsStatus = "idle";
    this._findingDefaultsError = "";
    /** @type {{title: string, severity: string, technical_description: string, recommendation: string,
     *   references_note: string} | null} */
    this._findingForm = null;
    this._findingSaving = false;
    this._findingError = "";
    /** @type {import("../api.js").FieldError[]} */
    this._findingFieldErrors = [];
    // Set once _createFinding succeeds, for the optional "open in editor" link -- cleared by the
    // same _loadTechniqueDetail reset every other draft field is, so it never survives a technique
    // switch and points at the wrong finding.
    this._createdFindingId = "";
    // Same discard-superseded-response guard as _detailSeq (see this class's own top doc comment),
    // for the finding-creation defaults fetch, which can outlive the technique it was fetched for.
    this._findingDefaultsSeq = 0;
    this._onPopState = this._onPopState.bind(this);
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
    window.addEventListener("popstate", this._onPopState);
    const params = new URLSearchParams(location.search);
    if (!this.engagementId) this.engagementId = params.get("engagement") || "";
    if (!this.assetId) this.assetId = params.get("asset") || "";
    this._selectedStepId = params.get("step") || "";
    this._selectedTechniqueId = params.get("technique") || "";
    this._load();
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    window.removeEventListener("popstate", this._onPopState);
  }

  /** Re-reads step/technique from the URL and reloads the detail pane whenever the browser's own
   * back/forward navigation changes them -- _selectTechnique's own pushState is what created the
   * history entries this fires for. Never touches the navigator itself (engagement/asset/methodology
   * never move through history, only the technique selection does, the same scope _selectTechnique
   * itself writes). */
  _onPopState() {
    const params = new URLSearchParams(location.search);
    this._selectedStepId = params.get("step") || "";
    this._selectedTechniqueId = params.get("technique") || "";
    this._loadTechniqueDetail();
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
    // other two are even needed, but all three are already in flight by the time that decision is
    // made, never awaited one after another first. coverageAndRollupPromise is _reloadCoverageAndRollup
    // itself (shared with _createFinding's own post-create refetch, UI-4) -- calling it here starts
    // its own two GETs immediately, exactly like the two separate promises it replaces used to.
    const methodologyPromise = api.getEngagementMethodology(this.engagementId);
    const coverageAndRollupPromise = this._reloadCoverageAndRollup();
    const techniquesPromise = api.listTechniques(document.documentElement.lang);

    /** @type {import("../api.js").MethodologyDetail} */
    let methodology;
    try {
      methodology = await methodologyPromise;
    } catch (err) {
      // Drains the other two so a genuinely unrelated rejection among them never surfaces as an
      // unhandled promise rejection just because nothing else was ever going to await it.
      await Promise.allSettled([coverageAndRollupPromise, techniquesPromise]);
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
      const [, techniques] = await Promise.all([coverageAndRollupPromise, techniquesPromise]);
      this._methodology = methodology;
      this._techniqueTitleById = new Map(techniques.map((technique) => [technique.id, technique.title]));
      this._status = "ready";
      // A deep link or a reload with ?technique= already in the URL (connectedCallback's own read)
      // must not leave the center pane on its idle placeholder until a fresh click supplies one.
      if (this._selectedTechniqueId) this._loadTechniqueDetail();
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("cockpit.loadError"));
    }
  }

  /**
   * Refetches execution-coverage and the rollup for this.assetId and rebuilds _coverageByKey and
   * _findingCountByTechniqueId from the result -- shared by _load's own initial fetch and
   * _createFinding's own post-create refetch (task UI-4). A created finding's own response is the
   * Finding itself, never the updated coverage row or rollup count, unlike _commitCoverage's single-
   * row merge, so this is a wholesale rebuild rather than a Map.set of one entry. Never calls
   * requestUpdate() itself: _load's own "ready" status change and _createFinding's own explicit call
   * already cover every caller.
   */
  async _reloadCoverageAndRollup() {
    const [coverage, rollup] = await Promise.all([
      api.listExecutionCoverage(this.engagementId, { asset_id: this.assetId }),
      api.getExecutionRollup(this.engagementId, { asset_id: this.assetId }),
    ]);
    this._coverageByKey = new Map(
      coverage.map((row) => [coverageKey(row.methodology_step_id, row.technique_id), row]),
    );
    this._findingCountByTechniqueId = new Map(
      Object.entries(rollup.by_technique ?? {}).map(([id, entry]) => [id, entry.total]),
    );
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

  /** Writes stepId/techniqueId into the URL (`?step=&technique=`) via pushState -- a real history
   * entry, since moving between techniques is navigation a pentester expects the back button to
   * undo. Extracted from _selectTechnique so that method's own body reads as "update selection,
   * write history, load detail."
   * @param {string} stepId @param {string} techniqueId */
  _writeSelectionURL(stepId, techniqueId) {
    const url = new URL(location.href);
    url.searchParams.set("engagement", this.engagementId);
    url.searchParams.set("asset", this.assetId);
    url.searchParams.set("step", stepId);
    url.searchParams.set("technique", techniqueId);
    history.pushState({}, "", url);
  }

  /** Marks the clicked row aria-current (a plain reactive property, no DOM query needed) and loads
   * its own detail into the center pane.
   * @param {string} stepId @param {string} techniqueId */
  _selectTechnique(stepId, techniqueId) {
    this._selectedStepId = stepId;
    this._selectedTechniqueId = techniqueId;
    this._writeSelectionURL(stepId, techniqueId);
    this._loadTechniqueDetail();
  }

  /**
   * Loads _detail for _selectedTechniqueId in the interface's own resolved locale
   * (document.documentElement.lang, already set by the time this ever runs -- see this class's own
   * top doc comment). No selection at all is the idle placeholder, not an error. See this class's
   * own top doc comment for _detailSeq, the staleness guard below.
   */
  async _loadTechniqueDetail() {
    // Every path that can change which technique is selected -- a click, popstate, a ready deep
    // link -- calls this method, so this is the one place that has to reset the execution panel's
    // own draft state: without it, a reason typed for one technique but never saved would still be
    // showing, and still be editable, after switching to a completely different one.
    this._pendingStatus = "";
    this._pendingReason = null;
    this._coverageError = "";
    this._reasonError = "";
    this._creatingFinding = false;
    this._findingDefaultsStatus = "idle";
    this._findingDefaultsError = "";
    this._findingForm = null;
    this._findingSaving = false;
    this._findingError = "";
    this._findingFieldErrors = [];
    this._createdFindingId = "";
    // Discards any defaults GET still in flight for the technique being switched away from -- see
    // this class's own top doc comment and _openCreateFinding's own use of this counter.
    this._findingDefaultsSeq++;
    if (!this._selectedTechniqueId) {
      this._detailStatus = "idle";
      return;
    }
    const seq = ++this._detailSeq;
    this._detailStatus = "loading";
    try {
      const detail = await api.getTechnique(this._selectedTechniqueId, document.documentElement.lang);
      if (seq !== this._detailSeq) return; // superseded by a later selection; discard.
      this._detail = detail;
      this._detailStatus = "ready";
    } catch (err) {
      if (seq !== this._detailSeq) return;
      this._detailStatus = "error";
      this._detailError = api.apiErrorMessage(err, this.t("cockpit.detailError"));
    }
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
          ${this._renderDetail()}
        </section>
        <aside class="peart-cockpit-execution" aria-label=${this.t("cockpit.executionTitle")}>
          ${this._renderExecution()}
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

  /** Dispatches the center pane by _detailStatus. "idle" (nothing selected yet) keeps the same
   * placeholder text UI-1 shipped. */
  _renderDetail() {
    if (this._detailStatus === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("cockpit.detailLoading")}></peart-list-state>`;
    }
    if (this._detailStatus === "error") {
      return html`
        <peart-list-state state="error" message=${this._detailError} @peart-retry=${this._loadTechniqueDetail}>
        </peart-list-state>
      `;
    }
    if (this._detailStatus === "ready" && this._detail) {
      return this._renderDetailReady(this._detail);
    }
    return html`<p class="peart-cockpit-placeholder">${this.t("cockpit.detailPlaceholder")}</p>`;
  }

  /** @param {import("../api.js").TechniqueDetail} detail */
  _renderDetailReady(detail) {
    const requestedLocale = document.documentElement.lang;
    return html`
      <header class="peart-cockpit-detail-header">
        <code class="peart-cockpit-technique-id">${detail.external_id}</code>
        <h3 class="peart-cockpit-detail-title">${detail.title}</h3>
      </header>
      ${detail.applies_to.length > 0
        ? html`
            <div class="peart-cockpit-detail-chips">
              ${detail.applies_to.map((tag) => html`<span class="peart-cockpit-detail-chip">${tag}</span>`)}
            </div>
          `
        : ""}
      <p class="peart-cockpit-detail-meta">${this.t("cockpit.detail.origin")}: ${detail.origin}</p>
      ${detail.served_locale !== requestedLocale
        ? html`
            <p class="peart-cockpit-detail-meta">
              ${this.t("cockpit.detail.servedLocaleNote").replace("{locale}", detail.served_locale)}
            </p>
          `
        : ""}
      ${this._renderDetailProse("objective", this.t("cockpit.detail.objective"), detail.objective)}
      ${this._renderDetailList("requirements", this.t("cockpit.detail.requirements"), detail.requirements, false)}
      ${this._renderDetailList("procedure", this.t("cockpit.detail.procedure"), detail.procedure, true)}
      ${this._renderDetailProse("secureBehavior", this.t("cockpit.detail.secureBehavior"), detail.secure_behavior)}
      ${this._renderDetailList("evidence", this.t("cockpit.detail.evidence"), detail.evidence, false)}
      ${this._renderDetailProse("safety", this.t("cockpit.detail.safety"), detail.safety)}
      ${this._renderDetailProse("remediation", this.t("cockpit.detail.remediation"), detail.remediation)}
      ${detail.mappings.length > 0 ? this._renderMappings(detail.mappings) : ""}
      ${detail.references.length > 0 ? this._renderReferences(detail.references) : ""}
    `;
  }

  /** A prose section, skipped entirely (no orphaned heading) when value is empty -- a technique may
   * legitimately carry no safety note or no secure_behavior text.
   * @param {string} key @param {string} label @param {string} value */
  _renderDetailProse(key, label, value) {
    if (!value) return "";
    return html`
      <section class="peart-cockpit-detail-section" data-section=${key}>
        <h4>${label}</h4>
        <p>${value}</p>
      </section>
    `;
  }

  /** A list section (ul, or ol for ordered steps), skipped entirely when items is empty.
   * @param {string} key @param {string} label @param {string[]} items @param {boolean} ordered */
  _renderDetailList(key, label, items, ordered) {
    if (items.length === 0) return "";
    return ordered
      ? html`
          <section class="peart-cockpit-detail-section" data-section=${key}>
            <h4>${label}</h4>
            <ol>
              ${items.map((item) => html`<li>${item}</li>`)}
            </ol>
          </section>
        `
      : html`
          <section class="peart-cockpit-detail-section" data-section=${key}>
            <h4>${label}</h4>
            <ul>
              ${items.map((item) => html`<li>${item}</li>`)}
            </ul>
          </section>
        `;
  }

  /** mappings are chips, never severity-colored (a mapping is a framework/code reference, not a
   * severity): framework and code are the visible label, display_title is the tooltip.
   * @param {import("../api.js").TechniqueMappingView[]} mappings */
  _renderMappings(mappings) {
    return html`
      <section class="peart-cockpit-detail-section" data-section="mappings">
        <h4>${this.t("cockpit.detail.mappings")}</h4>
        <div class="peart-cockpit-detail-chips">
          ${mappings.map(
            (mapping) => html`
              <span class="peart-cockpit-detail-chip" title=${mapping.display_title}>
                ${mapping.framework} ${mapping.code}
              </span>
            `,
          )}
        </div>
      </section>
    `;
  }

  /** @param {import("../api.js").TechniqueReference[]} references */
  _renderReferences(references) {
    return html`
      <section class="peart-cockpit-detail-section" data-section="references">
        <h4>${this.t("cockpit.detail.references")}</h4>
        <ul class="peart-cockpit-detail-reference-list">
          ${references.map((reference) => this._renderReference(reference))}
        </ul>
      </section>
    `;
  }

  /** safeHref rejects any scheme but http(s): a reference whose url fails that check renders its own
   * title/publisher/type as plain text, never as an anchor, so a catalogue entry can never smuggle a
   * javascript: or data: URL into the DOM. An anchor that does render carries target="_blank" (an
   * external source) with rel="noopener noreferrer" -- CSP does not gate anchor navigation, so
   * noopener is the actual, required hygiene here.
   * @param {import("../api.js").TechniqueReference} reference */
  _renderReference(reference) {
    const meta = [reference.publisher, reference.type].filter(Boolean).join(", ");
    const label = html`${reference.title}${
      meta ? html` <span class="peart-cockpit-detail-reference-meta">(${meta})</span>` : ""
    }`;
    const href = safeHref(reference.url);
    if (!href) {
      return html`<li>${label}</li>`;
    }
    return html`<li><a href=${href} target="_blank" rel="noopener noreferrer">${label}</a></li>`;
  }

  /** Dispatches the right panel by whether a technique is selected. No separate loading/error state
   * of its own: the panel's only data source, _coverageByKey, is already loaded by the time the
   * shell itself reaches "ready" (_load's own contract), so there is nothing here to wait on. */
  _renderExecution() {
    if (!this._selectedTechniqueId) {
      return html`<p class="peart-cockpit-placeholder">${this.t("cockpit.executionPlaceholder")}</p>`;
    }
    const row = this._coverageByKey.get(coverageKey(this._selectedStepId, this._selectedTechniqueId));
    const currentStatus = row?.status ?? "not_tested";
    const activeStatus = this._pendingStatus || currentStatus;
    const needsReason = activeStatus === "not_tested" || activeStatus === "not_applicable";
    const reasonValue = this._pendingReason !== null ? this._pendingReason : (row?.reason ?? "");
    const statuses = coverageStatusLabels();
    return html`
      <div class="peart-cockpit-status-control" role="radiogroup" aria-label=${this.t("cockpit.executionTitle")}>
        ${Object.entries(statuses).map(
          ([status, label]) => html`
            <button
              type="button"
              role="radio"
              data-status=${status}
              aria-checked=${activeStatus === status ? "true" : "false"}
              class="peart-cockpit-status-option ${
                activeStatus === status ? "peart-cockpit-status-option--active" : ""
              }"
              ?disabled=${this._coverageSaving}
              @click=${() => this._onStatusClick(status)}
            >
              ${label}
            </button>
          `,
        )}
      </div>
      ${needsReason
        ? html`
            <div class="peart-cockpit-reason">
              <label for="peart-cockpit-reason-input">${this.t("cockpit.execution.reasonLabel")}</label>
              <textarea
                id="peart-cockpit-reason-input"
                aria-required="true"
                aria-invalid=${this._reasonError ? "true" : "false"}
                aria-describedby=${this._reasonError ? "peart-cockpit-reason-error" : nothing}
                .value=${reasonValue}
                @input=${this._onReasonInput}
              ></textarea>
              ${this._reasonError
                ? html`
                    <p id="peart-cockpit-reason-error" class="peart-field-error" role="alert">${this._reasonError}</p>
                  `
                : ""}
              <button
                type="button"
                class="peart-button peart-button--primary"
                ?disabled=${this._coverageSaving}
                @click=${this._onSaveReason}
              >
                ${this._coverageSaving ? this.t("cockpit.execution.saving") : this.t("cockpit.execution.save")}
              </button>
            </div>
          `
        : ""}
      ${this._coverageError ? html`<p class="peart-field-error" role="alert">${this._coverageError}</p>` : ""}
      ${this._renderFindingCreate()}
    `;
  }

  /** Renders the "create finding from this technique" gesture below the status control (task UI-4):
   * the opening button when the form is closed, the defaults fetch's own loading/error state while
   * it is opening, or the quick-capture form itself once _findingForm is pre-filled. A finding
   * created for the currently selected technique in this same session also gets an "open in editor"
   * link here, so the pentester can deepen it (risk, CVSS, evidence, the rest) without hunting for
   * it in the findings list. */
  _renderFindingCreate() {
    return html`
      ${this._creatingFinding ? this._renderFindingCreateBody() : this._renderFindingCreateButton()}
      ${this._createdFindingId
        ? html`
            <p class="peart-cockpit-finding-created-link">
              <a class="peart-button" href="/finding.html?id=${this._createdFindingId}">${this.t("common.edit")}</a>
            </p>
          `
        : ""}
    `;
  }

  _renderFindingCreateButton() {
    return html`
      <button
        type="button"
        class="peart-button peart-button--primary peart-cockpit-finding-open"
        @click=${this._openCreateFinding}
      >
        ${this.t("cockpit.finding.create")}
      </button>
    `;
  }

  _renderFindingCreateBody() {
    if (this._findingDefaultsStatus === "loading") {
      return html`<peart-list-state state="loading"></peart-list-state>`;
    }
    if (this._findingDefaultsStatus === "error") {
      return html`
        <peart-list-state state="error" message=${this._findingDefaultsError} @peart-retry=${this._openCreateFinding}>
        </peart-list-state>
      `;
    }
    return this._renderFindingForm();
  }

  /** The quick-capture form itself: title, a required severity (no server default, unlike class,
   * which stays at "vulnerability" and is not exposed here), and the three pre-filled content
   * fields. asset_id is shown as read-only context (this.assetId, the cockpit's own scope), never a
   * picker -- choosing a different asset, class, CVSS and the rest of a finding's content stay the
   * full editor's own job; see this class's own top doc comment. */
  _renderFindingForm() {
    const form = /** @type {NonNullable<typeof this._findingForm>} */ (this._findingForm);
    const fields = fieldLabels();
    const severityError = this._findingFieldError("severity");
    const severityErrorID = "peart-cockpit-finding-severity-error";
    return html`
      <div class="peart-cockpit-finding-form">
        <p class="peart-cockpit-finding-context">${fields.asset_id}: <code>${this.assetId}</code></p>
        <label class="peart-field">
          <span>${fields.title}</span>
          <input
            type="text"
            .value=${form.title}
            @input=${(/** @type {Event} */ e) =>
              this._setFindingField("title", /** @type {HTMLInputElement} */ (e.target).value)}
          />
        </label>
        <label class="peart-field">
          <span>${fields.severity} *</span>
          <select
            aria-required="true"
            aria-invalid=${severityError ? "true" : nothing}
            aria-describedby=${severityError ? severityErrorID : nothing}
            @change=${(/** @type {Event} */ e) =>
              this._setFindingField("severity", /** @type {HTMLSelectElement} */ (e.target).value)}
          >
            <option value="" ?selected=${!form.severity}>—</option>
            ${Object.entries(severityLabels()).map(
              ([value, label]) => html`<option value=${value} ?selected=${form.severity === value}>${label}</option>`,
            )}
          </select>
          ${severityError
            ? html`<p id=${severityErrorID} class="peart-field-error" role="alert">${severityError}</p>`
            : ""}
        </label>
        <label class="peart-field">
          <span>${fields.technical_description}</span>
          <textarea
            .value=${form.technical_description}
            @input=${(/** @type {Event} */ e) =>
              this._setFindingField("technical_description", /** @type {HTMLTextAreaElement} */ (e.target).value)}
          ></textarea>
        </label>
        <label class="peart-field">
          <span>${fields.recommendation}</span>
          <textarea
            .value=${form.recommendation}
            @input=${(/** @type {Event} */ e) =>
              this._setFindingField("recommendation", /** @type {HTMLTextAreaElement} */ (e.target).value)}
          ></textarea>
        </label>
        <label class="peart-field">
          <span>${fields.references_note}</span>
          <textarea
            .value=${form.references_note}
            @input=${(/** @type {Event} */ e) =>
              this._setFindingField("references_note", /** @type {HTMLTextAreaElement} */ (e.target).value)}
          ></textarea>
        </label>
        ${this._findingError ? html`<p class="peart-field-error" role="alert">${this._findingError}</p>` : ""}
        <div class="peart-cockpit-finding-actions">
          <button
            type="button"
            class="peart-button peart-button--primary peart-cockpit-finding-submit"
            ?disabled=${this._findingSaving}
            @click=${this._createFinding}
          >
            ${this._findingSaving ? this.t("cockpit.finding.creating") : this.t("cockpit.finding.create")}
          </button>
          <button
            type="button"
            class="peart-button peart-cockpit-finding-cancel"
            ?disabled=${this._findingSaving}
            @click=${this._cancelCreateFinding}
          >
            ${this.t("cockpit.finding.cancel")}
          </button>
        </div>
      </div>
    `;
  }

  /** Opens the quick-capture form and loads its own pre-fill defaults from the selected technique
   * (this._selectedTechniqueId, a valid technique_ref on its own), in the engagement's own report
   * locale -- see this class's own top doc comment. Guarded by _findingDefaultsSeq the same way
   * _loadTechniqueDetail guards _detail with _detailSeq: a switch away from this technique, or a
   * second open, must never let a stale response overwrite the form of whatever is current by then. */
  async _openCreateFinding() {
    this._creatingFinding = true;
    this._findingDefaultsStatus = "loading";
    this._findingDefaultsError = "";
    this._findingError = "";
    this._findingFieldErrors = [];
    this._createdFindingId = "";
    const seq = ++this._findingDefaultsSeq;
    try {
      const defaults = await api.getFindingFromTechniqueDefaults(this.engagementId, this._selectedTechniqueId);
      if (seq !== this._findingDefaultsSeq) return; // superseded; discard.
      this._findingForm = {
        title: defaults.title,
        severity: "",
        technical_description: defaults.technical_description,
        recommendation: defaults.recommendation,
        references_note: defaults.references_note,
      };
      this._findingDefaultsStatus = "ready";
    } catch (err) {
      if (seq !== this._findingDefaultsSeq) return;
      this._findingDefaultsStatus = "error";
      this._findingDefaultsError = api.apiErrorMessage(err, this.t("cockpit.finding.loadDefaultsError"));
    }
  }

  /** Closes the quick-capture form without creating anything -- _findingDefaultsSeq still advances
   * (via the increment below) so a defaults GET still in flight from the form just closed can never
   * land on whatever the pentester opens next. */
  _cancelCreateFinding() {
    this._findingDefaultsSeq++;
    this._creatingFinding = false;
    this._findingDefaultsStatus = "idle";
    this._findingDefaultsError = "";
    this._findingForm = null;
    this._findingError = "";
    this._findingFieldErrors = [];
  }

  /** @param {string} key @param {string} value */
  _setFindingField(key, value) {
    this._findingForm = { ...this._findingForm, [key]: value };
  }

  /** @param {string} key */
  _findingFieldError(key) {
    const found = this._findingFieldErrors.find((e) => e.field === key);
    return found ? (found.message ?? "") : "";
  }

  /**
   * Local guard: an empty severity blocks before ever calling the server, the same shape
   * _commitCoverage's own reason-required guard already takes for the same reason -- the server
   * (validateFindingInput's own required-severity check) is still the actual source of truth, so any
   * 422 it returns (methodology_step_id, technique_id or any finding field included) is mapped onto
   * its own field the same way, never a generic toast.
   *
   * On success, _reloadCoverageAndRollup refetches coverage and the rollup wholesale and rebuilds
   * both maps -- see that method's own doc comment for why this is never a single-row merge the way
   * _commitCoverage's own success path is. The form then closes and _createdFindingId is set for the
   * optional "open in editor" link, so the pentester can deepen the finding without leaving to search
   * the findings list for it.
   */
  async _createFinding() {
    if (!this._findingForm.severity) {
      this._findingFieldErrors = [
        { field: "severity", code: "required", message: this.t("cockpit.finding.severityRequired") },
      ];
      return;
    }
    this._findingFieldErrors = [];
    this._findingError = "";
    this._findingSaving = true;
    try {
      const finding = await api.createFindingFromTechnique(this.engagementId, {
        asset_id: this.assetId,
        title: this._findingForm.title,
        severity: /** @type {import("../api.js").Severity} */ (this._findingForm.severity),
        technical_description: this._findingForm.technical_description,
        recommendation: this._findingForm.recommendation,
        references_note: this._findingForm.references_note,
        methodology_step_id: this._selectedStepId,
        technique_id: this._selectedTechniqueId,
      });
      await this._reloadCoverageAndRollup();
      this._creatingFinding = false;
      this._findingDefaultsStatus = "idle";
      this._findingForm = null;
      this._createdFindingId = finding.id;
      this.notify(this.t("cockpit.finding.created"));
      this.requestUpdate();
    } catch (err) {
      this._findingFieldErrors = err instanceof api.ApiError ? err.errors : [];
      this._findingError = api.apiErrorMessage(err, this.t("cockpit.finding.createError"));
    } finally {
      this._findingSaving = false;
    }
  }

  /** A status that never requires a reason commits immediately, on click -- the fast path, one click
   * for "tested it, nothing found." A status that does requires a reason only arms the reason editor
   * (_pendingStatus, so the segmented control's own active option follows the click); the actual PUT
   * waits for _onSaveReason.
   * @param {string} status */
  _onStatusClick(status) {
    this._coverageError = "";
    if (status === "tested_no_finding" || status === "tested_with_finding") {
      this._pendingStatus = "";
      this._pendingReason = null;
      this._commitCoverage(status, "");
      return;
    }
    this._pendingStatus = status;
    this._reasonError = "";
  }

  /** @param {Event} event */
  _onReasonInput(event) {
    this._pendingReason = /** @type {HTMLTextAreaElement} */ (event.target).value;
    this._reasonError = "";
  }

  _onSaveReason() {
    const row = this._coverageByKey.get(coverageKey(this._selectedStepId, this._selectedTechniqueId));
    const status = this._pendingStatus || row?.status || "not_tested";
    const reason = this._pendingReason !== null ? this._pendingReason : (row?.reason ?? "");
    this._commitCoverage(status, reason);
  }

  /**
   * Upserts the (asset, step, technique) coverage row via api.setExecutionCoverage. The local
   * not_tested/not_applicable-requires-a-reason check below is convenience only, so a pentester
   * never round-trips to the server just to be told what the segmented control's own labels already
   * imply -- the server (store.ErrCoverageReasonRequired, mapped to a 422 with a field-level `reason`
   * error) is still the actual source of truth, and its own rejection is handled exactly like the
   * local guard's, in the field, never as a generic toast.
   *
   * On success, the returned row is merged into _coverageByKey in place (Map.set, not a new Map) and
   * requestUpdate() called explicitly, since a Map's own identity does not change when mutated --
   * this is what makes the navigator's dot and progress bar (both derived from _coverageByKey on
   * every render) reflect the change immediately, with no refetch of the coverage list. The
   * finding-count rollup is deliberately never refetched here either: setting a status never changes
   * how many findings a technique has, only execution-rollup's own by_technique map does that, and
   * that only moves through CreateFindingFromTechnique (UI-4's own concern).
   * @param {string} status @param {string} reason
   */
  async _commitCoverage(status, reason) {
    if ((status === "not_tested" || status === "not_applicable") && !reason) {
      this._reasonError = this.t("cockpit.execution.reasonRequired");
      return;
    }
    this._reasonError = "";
    this._coverageError = "";
    this._coverageSaving = true;
    try {
      const row = await api.setExecutionCoverage(this.engagementId, {
        asset_id: this.assetId,
        methodology_step_id: this._selectedStepId,
        technique_id: this._selectedTechniqueId,
        status,
        reason,
      });
      this._coverageByKey.set(coverageKey(this._selectedStepId, this._selectedTechniqueId), row);
      this._pendingStatus = "";
      this._pendingReason = null;
      this.notify(this.t("cockpit.execution.saved"));
      this.requestUpdate();
    } catch (err) {
      const fieldErr = err instanceof api.ApiError ? err.errors.find((fe) => fe.field === "reason") : undefined;
      if (fieldErr) {
        this._reasonError = fieldErr.message ?? this.t("cockpit.execution.reasonRequired");
      } else {
        this._coverageError = api.apiErrorMessage(err, this.t("cockpit.execution.saveError"));
      }
    } finally {
      this._coverageSaving = false;
    }
  }
}

customElements.define("peart-cockpit", PeartCockpit);
