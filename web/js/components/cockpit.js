// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, nothing } from "lit";
import { repeat } from "lit/directives/repeat.js";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { coverageStatusLabels, engagementStatusLabels, REPORT_LOCALE_LABELS, severityLabels } from "../labels.js";
import { renderCrumbs } from "../crumbs.js";
import { applySeverityBarWidths, renderMetric, renderSeverityBar } from "./severity-rollup.js";
import "./finding-drawer.js";
import "./list-state.js";
import "./severity-badge.js";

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
 * Task UI-4 closed the cycle the execution panel opened: "Criar achado desta técnica". It was a
 * quick-capture form embedded in the right panel -- title, severity and three content fields, half
 * of a finding on half a screen. Task FINAL-4 replaced it with the drawer every other screen creates
 * and edits findings in: this element mounts peart-finding-drawer in creation, seeded with the
 * selected technique, the step it runs in and the cockpit's own asset, and the full editor's form is
 * what opens. Nothing about a finding is written here any more -- peart-finding-create owns that,
 * through api.createFindingFromTechnique, which links the finding to the technique as its default
 * and turns the coverage row tested_with_finding in one transaction.
 *
 * What this element still owns is the consequence: peart-finding-created (dispatched at document
 * level by the create form) triggers _reloadCoverageAndRollup, which refetches coverage and the
 * rollup wholesale and rebuilds _coverageByKey and _findingCountByTechniqueId from scratch -- unlike
 * _commitCoverage's own single-row merge -- so the navigator's dot and badge catch up with no
 * reload, exactly as they did when the form lived here.
 *
 * Task COCKPIT-TECHNIQUE-FINDINGS closes a gap FINAL-4 left open: the findings card showed only a
 * count and severity tags, sourced from execution-rollup's own by_technique entry, with no way back
 * to an existing finding once the session's own ephemeral "open in editor" link (_createdFindingId,
 * shown only right after creating one, gone on reload) was gone. That count also duplicated the step
 * rollup's own "N ACHADOS" beside it -- the same number, two places, for a step with one technique.
 *
 * The fix is a real list, from api.listFindings' own new technique_id filter
 * (internal/store.FindingFilter.TechniqueID), never origin_technique_id: it reads finding_technique,
 * the identical table by_technique's own count is built from, so the list's own length and the
 * rollup's own number agree by construction -- which is what makes dropping the duplicate count
 * safe rather than merely cosmetic. _findingsByTechnique loads alongside the technique detail in
 * _loadTechniqueDetail, under the same _detailSeq staleness guard, and each row opens
 * peart-finding-drawer in edit mode (_editingFindingId, finding-id set, no `creating`) rather than
 * navigating to /finding.html -- the whole point is never leaving the cockpit to revisit a finding.
 * Closing either drawer (_onFindingDrawerClosed) reloads the list, so a created, edited or deleted
 * finding is reflected with no manual reload; a delete additionally reaches _onFindingDeleted, which
 * suppresses finding-editor.js's own default navigate-away (the same suppression findings-list.js
 * already applies to its own docked editor) and refreshes coverage/rollup too, since finding_technique's
 * own ON DELETE CASCADE (migrations/0021) drops the link a deleted finding held, which is what the
 * badge counts -- the coverage cell's own status is not reverted by a delete the way UnlinkTechnique's
 * own revertCoverageIfLastFinding reverts it, a separate, pre-existing gap this task does not close.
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
    _editingFindingId: { state: true },
    _findingsByTechnique: { state: true },
    _findingsByTechniqueStatus: { state: true },
    _findingsByTechniqueError: { state: true },
    _engagement: { state: true },
    _client: { state: true },
    _severityCounts: { state: true },
    _headFindings: { state: true },
    _techniqueFilter: { state: true },
    // The four maps the navigator and the execution panel read on every render. Declared like every
    // other field here, so reassigning one schedules the render itself (task
    // STATE-THAT-RENDERS-IS-DECLARED). They were not, and the screen only kept up because all three
    // callers of _reloadCoverageAndRollup happened to change something else declared, or to ask for a
    // render by hand: a fourth caller that knew neither rule would have left the badge and the
    // navigator's dot showing the previous numbers, with nothing to say so.
    _coverageByKey: { state: true },
    _findingCountByTechniqueId: { state: true },
    _rollupByTechniqueId: { state: true },
    _rollupByStepId: { state: true },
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
    // Whether the finding drawer is open on the selected technique (task FINAL-4). The form itself,
    // its defaults fetch and its validation all live in peart-finding-create now.
    this._creatingFinding = false;
    // Non-empty while the finding drawer is open in edit mode on one of _findingsByTechnique's own
    // rows (task COCKPIT-TECHNIQUE-FINDINGS) -- mutually exclusive with _creatingFinding, reset by
    // the same _loadTechniqueDetail reset every other draft field is, so it never survives a
    // technique switch and points at the wrong finding.
    this._editingFindingId = "";
    // The selected technique's own findings, via finding_technique (task COCKPIT-TECHNIQUE-
    // FINDINGS) -- the same source execution-rollup's own by_technique count is built from, so the
    // list and the badge agree by construction. See _loadFindingsForTechnique.
    /** @type {import("../api.js").FindingSummary[]} */
    this._findingsByTechnique = [];
    this._findingsByTechniqueStatus = "idle";
    this._findingsByTechniqueError = "";
    this._onPopState = this._onPopState.bind(this);
    // The head's own trail and identity line (task FINAL-5b). Both are labels, not data the cockpit
    // works on: a failure to read either leaves the head reading "Cockpit" and changes nothing else.
    /** @type {import("../api.js").Engagement | null} */
    this._engagement = null;
    /** @type {import("../api.js").Client | null} */
    this._client = null;
    /** Each finding counted once, at its effective severity -- see _loadFindingSeverities.
     * @type {Record<string, number>} */
    this._severityCounts = {};
    /** The head's findings rail, the same list _severityCounts is counted from -- see
     * _loadFindingSeverities.
     * @type {import("../api.js").FindingSummary[]} */
    this._headFindings = [];
    /** @type {Map<string, import("../api.js").ExecutionRollupEntry>} */
    this._rollupByStepId = new Map();
    /** @type {Map<string, import("../api.js").ExecutionRollupEntry>} */
    this._rollupByTechniqueId = new Map();
    /** @type {Map<string, import("../api.js").ExecutionCoverage>} */
    this._coverageByKey = new Map();
    /** @type {Map<string, number>} */
    this._findingCountByTechniqueId = new Map();
    /** @type {Map<string, string>} */
    this._techniqueTitleById = new Map();
    // COCKPIT-TECHNIQUE-FILTER's own search index, one lowercase haystack per technique -- built
    // alongside _techniqueTitleById in _load(), never reactive on its own for the same reason that
    // Map is not (every write to it happens alongside a reactive property write that already
    // triggers the re-render this filter's own matches need).
    /** @type {Map<string, string>} */
    this._techniqueSearchById = new Map();
    // "" means no filter: the navigator renders every step, untouched, exactly as it did before this
    // task. Trimmed and lowercased for comparison only, never for what the input itself displays.
    this._techniqueFilter = "";
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _load's own early-return branches call this.t() straight away,
    // outside render(), so it needs the same catalog-ready guarantee BaseElement gives render()
    // itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    window.addEventListener("popstate", this._onPopState);
    // Document level, the same custom-event bus findings-list.js already listens on: the create form
    // that dispatches this is inside the drawer this element mounts, but the event is what every
    // other screen already reacts to, and reacting to it the same way keeps one contract.
    this._onFindingCreated = this._onFindingCreated.bind(this);
    document.addEventListener("peart-finding-created", this._onFindingCreated);
    // finding-editor.js's own peart-finding-deleted (cancelable): its default action navigates away
    // to /findings.html, which would abandon the cockpit entirely for a delete performed through
    // this element's own in-place edit drawer (task COCKPIT-TECHNIQUE-FINDINGS). Suppressed the same
    // way findings-list.js already suppresses it for its own docked editor -- see _onFindingDeleted.
    this._onFindingDeleted = this._onFindingDeleted.bind(this);
    this.addEventListener("peart-finding-deleted", this._onFindingDeleted);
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
    document.removeEventListener("peart-finding-created", this._onFindingCreated);
    this.removeEventListener("peart-finding-deleted", this._onFindingDeleted);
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
  // Every width on this screen that is data -- the navigator's own progress bars as much as the
  // severity bar -- carries its percentage in data-progress-pct and is written through the CSSOM
  // here, because the product's CSP drops an inline style attribute. One implementation, in
  // severity-rollup.js, shared with the findings header that renders the same bar.
  updated() {
    applySeverityBarWidths(this);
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
    // The head's own trail, identity line and severity bar (task FINAL-5b). Fired here with the
    // rest, and never awaited by anything that matters: each one resolves into a label, and the
    // screen is fully usable while they are still in flight or if they never arrive at all.
    const headPromise = this._loadHead();

    headPromise.catch(() => {});

    /** @type {import("../api.js").MethodologyDetail} */
    let methodology;
    try {
      methodology = await methodologyPromise;
    } catch (err) {
      // Drains the other two so a genuinely unrelated rejection among them never surfaces as an
      // unhandled promise rejection just because nothing else was ever going to await it.
      await Promise.allSettled([coverageAndRollupPromise, techniquesPromise]);
      if (err instanceof api.ApiError && err.status === 404) {
        this._bindSelection = "";
        this._bindError = "";
        try {
          // The status moves only once there is something to offer (task
          // TITLES-AND-OPTIONS-RENDER-WHEN-THEY-ARRIVE). Setting it first drew the bind screen around
          // an empty <select>, which reads as "there is nothing to bind" while it is still
          // "I do not know yet" -- the same mistake COMPLIANCE-CHECKLIST-DOES-NOT-CLAIM-COMPLETENESS
          // corrected on the compliance card. Until then the screen stays in its own loading state,
          // which it already has and which a reader and a test both tell from an empty list.
          this._methodologyOptions = await api.listMethodologies();
          this._status = "no-methodology";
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
      // COCKPIT-TECHNIQUE-FILTER: reuses the same techniques array _techniqueTitleById is built
      // from, no second fetch. Matches on external_id, title, applies_to and keywords (task
      // TECHNIQUE-KEYWORDS) -- the catalogue-authored acronyms/synonyms a technique is also known
      // by, absent from both id and title (XSS, SQLi, IDOR), which no plain id/title/applies_to
      // match would ever catch.
      this._techniqueSearchById = new Map(
        techniques.map((technique) => {
          const haystack = [
            technique.external_id,
            technique.title,
            (technique.applies_to || []).join(" "),
            (technique.keywords || []).join(" "),
          ].join(" ");
          return [technique.id, haystack.toLowerCase()];
        }),
      );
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
   * row merge, so this is a wholesale rebuild rather than a Map.set of one entry.
   *
   * Reassigning the four maps is what schedules the render: they are declared state (see
   * static properties). Callers owe nothing -- this used to depend on each of them changing some
   * other declared field or calling requestUpdate() by hand, which is a rule the next caller had no
   * way to learn from here.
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
    // The entries themselves, kept since task FINAL-5b for the execution panel's own two rollup
    // cards: within one technique (or one step) the server counts each finding once, which is what
    // makes these numbers safe to show -- see _loadFindingSeverities for why the head's own severity
    // bar cannot be a sum of them.
    this._rollupByTechniqueId = new Map(Object.entries(rollup.by_technique ?? {}));
    this._rollupByStepId = new Map(Object.entries(rollup.by_step ?? {}));
  }

  /** The head's labels: the engagement (its title, state and report locale), its client (the first
   * crumb) and the severity bar. Every one of them is decoration around the cockpit's own work, so a
   * failure anywhere here is swallowed on purpose -- the head degrades to what it does know. */
  async _loadHead() {
    // _load only lists assets when it has to pick one itself; the head names the asset it is scoped
    // to, so the list is needed either way. Cheap, and never blocking: this whole method is labels.
    if (this._assets.length === 0) {
      try {
        this._assets = await api.listAssets(this.engagementId);
      } catch {
        // The execution head reads "Execution" alone.
      }
    }
    try {
      this._engagement = await api.getEngagement(this.engagementId);
      this._client = await api.getClient(this._engagement.client_id);
    } catch {
      // Crumb falls back to the cockpit's own label alone; see _renderCrumbs.
    }
    await this._loadFindingSeverities();
  }

  /** The head's own findings: the complete list for this cockpit's asset, most recently changed
   * first, which is both what the rail renders and what the severity bar is counted from. One list,
   * one fetch, so the rail and the count beside it can never disagree.
   *
   * sort=updated_at is resolved by the server (store.FindingSortUpdatedAt), never by sorting the
   * array here: the same keyset order the endpoint pages by is the order the rail shows, so a future
   * paged version of this rail cannot silently reorder itself.
   *
   * Counting is the way engagement-dashboard.js counts, for the reason its own doc comment gives:
   * each finding once, at its effective severity. Never a sum of the execution rollup's by_severity
   * buckets -- a finding linked to several techniques sits in several of those, and adding them up
   * produces a number nobody can reconcile with the findings list itself. */
  async _loadFindingSeverities() {
    /** @type {Record<string, number>} */
    const counts = { critical: 0, high: 0, medium: 0, low: 0, info: 0 };
    /** @type {import("../api.js").FindingSummary[]} */
    let findings = [];
    try {
      findings = await api.collectAllPages(
        api.listFindings(this.engagementId, { asset_id: this.assetId, sort: "updated_at" }),
      );
      for (const finding of findings) {
        const severity = finding.severity_adjusted ?? finding.severity;
        if (counts[severity] !== undefined) counts[severity] += 1;
      }
    } catch {
      // A head that cannot list findings shows its empty state, which is also what zero findings
      // looks like. Nothing else on the screen depends on this.
    }
    this._headFindings = findings;
    this._severityCounts = counts;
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

  /** event.target.value, trimmed and lowercased, is the comparison term every match below runs
   * against; _techniqueFilter itself keeps the raw value, so the input always echoes back exactly
   * what was typed. @returns {string} */
  _normalizedFilter() {
    return this._techniqueFilter.trim().toLowerCase();
  }

  /** @param {InputEvent} event */
  _onTechniqueFilterInput(event) {
    this._techniqueFilter = /** @type {HTMLInputElement} */ (event.target).value;
  }

  /** Whether technique's own search haystack (_techniqueSearchById) contains term -- term is
   * assumed already normalized (_normalizedFilter), never re-trimmed or re-lowercased here, so a
   * caller filtering many techniques against the same term does that work once, not per technique.
   * @param {string} techniqueId @param {string} term @returns {boolean} */
  _techniqueMatchesFilter(techniqueId, term) {
    return (this._techniqueSearchById.get(techniqueId) || "").includes(term);
  }

  /** @param {import("../api.js").MethodologyStep} step @param {string} term @returns {boolean} */
  _stepMatchesFilter(step, term) {
    return step.techniques.some((technique) => this._techniqueMatchesFilter(technique.technique_id, term));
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
    this._editingFindingId = "";
    if (!this._selectedTechniqueId) {
      this._detailStatus = "idle";
      this._findingsByTechnique = [];
      this._findingsByTechniqueStatus = "idle";
      return;
    }
    const seq = ++this._detailSeq;
    this._detailStatus = "loading";
    // Fired alongside the technique detail fetch below, not awaited before it: both are selection-
    // scoped reads that share _detailSeq as their staleness guard, the same "two GETs in flight
    // together" shape _load's own methodology/coverage/techniques fetches already use.
    this._loadFindingsForTechnique();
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

  /**
   * Fetches _selectedTechniqueId's own findings via technique_id (task COCKPIT-TECHNIQUE-FINDINGS):
   * finding_technique links, the same source execution-rollup's own by_technique count derives from
   * -- never origin_technique_id, which would drift from that count for a finding that satisfies this
   * technique without having been born from it. Guarded by _detailSeq exactly like
   * _loadTechniqueDetail's own technique-detail fetch: a response for a technique the pentester has
   * since clicked away from is discarded, never applied over a newer selection's own state.
   *
   * Also the "keep the list live" refresh: called again, with _detailSeq unchanged, from
   * _onFindingDrawerClosed and from _onFindingCreated's own existing refetch point, so a finding
   * created, edited or deleted through the drawer appears or disappears here without a manual
   * reload.
   */
  async _loadFindingsForTechnique() {
    const seq = this._detailSeq;
    this._findingsByTechniqueStatus = "loading";
    try {
      const findings = await api.collectAllPages(
        api.listFindings(this.engagementId, { asset_id: this.assetId, technique_id: this._selectedTechniqueId }),
      );
      if (seq !== this._detailSeq) return;
      this._findingsByTechnique = findings;
      this._findingsByTechniqueStatus = "ready";
    } catch (err) {
      if (seq !== this._detailSeq) return;
      this._findingsByTechniqueStatus = "error";
      this._findingsByTechniqueError = api.apiErrorMessage(err, this.t("cockpit.finding.listError"));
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
    const filterTerm = this._normalizedFilter();
    const visibleSteps = filterTerm
      ? methodology.steps.filter((step) => this._stepMatchesFilter(step, filterTerm))
      : methodology.steps;
    return html`
      ${this._renderHead()}
      <div class="peart-cockpit">
        <nav class="peart-cockpit-navigator" aria-label=${this.t("cockpit.navigatorTitle")}>
          <div class="peart-cockpit-pane-head">
            <h2>${this.t("cockpit.navigatorTitle")} · ${this.t("cockpit.navigatorOrder")}</h2>
            ${methodology.steps.length === 0
              ? ""
              : html`
                  <input
                    class="peart-list-toolbar-search"
                    type="search"
                    placeholder=${this.t("cockpit.navigatorFilterPlaceholder")}
                    aria-label=${this.t("cockpit.navigatorFilterAriaLabel")}
                    .value=${this._techniqueFilter}
                    @input=${this._onTechniqueFilterInput}
                  />
                `}
          </div>
          <div class="peart-cockpit-pane-body">
            ${methodology.steps.length === 0
              ? html`<p class="peart-cockpit-placeholder">${this.t("cockpit.methodologyEmpty")}</p>`
              : visibleSteps.length === 0
                ? html`<p class="peart-cockpit-placeholder">${this.t("cockpit.navigatorFilterEmpty")}</p>`
                : repeat(visibleSteps, (step) => step.id, (step) => this._renderStep(step, filterTerm))}
          </div>
        </nav>
        <section class="peart-cockpit-detail" aria-label=${this.t("cockpit.detailTitle")}>
          <div class="peart-cockpit-pane-head">
            <h2>${this.t("cockpit.detailTitle")}</h2>
            ${this._detailStatus === "ready" && this._detail
              ? html`<span class="peart-cockpit-locale-tag">
                  ${this.t("cockpit.servedLocale")} <code>${this._detail.served_locale}</code>
                </span>`
              : ""}
          </div>
          <div class="peart-cockpit-pane-body">${this._renderDetail()}</div>
        </section>
        <aside class="peart-cockpit-execution" aria-label=${this.t("cockpit.executionTitle")}>
          <div class="peart-cockpit-pane-head">
            <h2>${this.t("cockpit.executionTitle")}${this._assetName() ? html` · ${this._assetName()}` : ""}</h2>
          </div>
          <div class="peart-cockpit-pane-body">${this._renderExecution()}</div>
        </aside>
      </div>
      ${this._renderEditFindingDrawer()}
    `;
  }

  /** @returns {string} the selected asset's own name, or "" while the list has not arrived. */
  _assetName() {
    return this._assets.find((asset) => asset.id === this.assetId)?.name ?? "";
  }

  /** Whether methodology's own name should carry the "Custom" badge next to it in the navigator's
   * pane head (task COCKPIT-METHODOLOGY-NAME): a locally-authored methodology (origin "user") or a
   * system one an installation has since modified in place (edited), the same distinction
   * methodology-list.js's own origin badge draws, but true for either condition rather than origin
   * alone -- a bench running an edited copy of the stock baseline is not running the stock baseline
   * any more, and the cockpit conducting execution against it should say so.
   * @param {import("../api.js").MethodologyDetail} methodology @returns {boolean} */
  _methodologyIsCustom(methodology) {
    return methodology.origin === "user" || methodology.edited === true;
  }

  /** The command bar above the three panes: where this is (the trail, the engagement's own identity
   * line, and the methodology it is being conducted against -- task COCKPIT-METHODOLOGY-NAME, so the
   * screen that drives execution always names what it drives it against, not only the bind picker
   * that disappears the moment binding succeeds) and where the engagement stands (how much of the
   * methodology has been executed on this asset, and what has been found on it). Everything in it is
   * measured, never illustrative -- see severity-rollup.js's own renderSeverityBar for the one
   * number that could have been faked and is not.
   *
   * The methodology segment reads straight off this._methodology, never off the engagement fetch:
   * _renderHead only ever runs from _renderShell, itself only reached once _load has already set
   * this._methodology (the "ready" precondition), so it is always present here regardless of whether
   * the separate, best-effort this._engagement fetch above it has resolved, is still in flight, or
   * failed -- the two segments share one line (task COCKPIT-HEAD-COMPACT) but must not share a
   * single point of failure just because they sit next to each other: each is guarded by its own
   * source, so a failed engagement fetch blanks only its own segment and the methodology one still
   * renders, and vice versa. */
  _renderHead() {
    const engagement = this._engagement;
    return html`
      <header class="peart-cockpit-head">
        ${this._renderCrumbs()}
        <div class="peart-cockpit-head-main">
          <div class="peart-cockpit-head-identity">
            <h2>${engagement ? engagement.title : this.t("pageTitle.cockpit")}</h2>
            <p class="peart-cockpit-head-sub">
              ${engagement
                ? html`${engagementStatusLabels()[engagement.status] ?? engagement.status} ·
                  ${this.t("cockpit.reportLocale")}
                  ${REPORT_LOCALE_LABELS[engagement.report_locale] ?? engagement.report_locale}`
                : ""}
              ${engagement && this._methodology ? " · " : ""}
              ${this._methodology
                ? html`<span class="peart-cockpit-head-methodology"
                    >${this._methodology.title}${this._methodologyIsCustom(this._methodology)
                      ? html` <span class="peart-role-badge">${this.t("cockpit.methodologyCustomBadge")}</span>`
                      : ""}</span
                  >`
                : ""}
            </p>
          </div>
          ${this._renderHeadFindings()}
          ${this._renderHeadRollup()}
        </div>
      </header>
    `;
  }

  _renderCrumbs() {
    const segments = [];
    if (this._client && this._engagement) {
      const href = `/engagement.html?id=${encodeURIComponent(this._engagement.id)}`;
      segments.push({ label: this._client.display_name, href });
      segments.push({ label: this._engagement.title, href, sep: "—" });
    }
    segments.push({ label: this.t("pageTitle.cockpit"), sep: "/" });
    return renderCrumbs(segments, this.t("crumbs.label"));
  }

  /** Tested-of-total across the whole bound methodology on this asset, the finding count, and the
   * severity bar. The first two are counted here from what the screen already holds -- the same
   * _stepProgress every step header in the navigator uses, summed -- so the head can never disagree
   * with the panel below it. */
  /** Where the head's findings count leads: this engagement's findings, scoped to this asset.
   *
   * Empty while the asset is not resolved yet -- the cockpit picks a default asset of its own when
   * the URL names none -- and renderMetric draws a plain number for an empty href rather than a link
   * to a filter that would not apply. */
  _findingsHref() {
    if (!this.engagementId || !this.assetId) return "";
    return `/findings.html?engagement=${encodeURIComponent(this.engagementId)}` +
      `&asset=${encodeURIComponent(this.assetId)}`;
  }

  _renderHeadRollup() {
    const methodology = this._methodology;
    let tested = 0;
    let total = 0;
    for (const step of methodology?.steps ?? []) {
      const progress = this._stepProgress(step);
      tested += progress.tested;
      total += progress.total;
    }
    const findings = Object.values(this._severityCounts).reduce((sum, n) => sum + n, 0);
    return html`
      <div class="peart-cockpit-head-rollup">
        ${renderMetric({ value: tested, total, label: this.t("cockpit.metric.tested") })}
        <!-- The findings count leads to those findings. Same number on both sides: the findings
             header's own rollup follows its asset filter, so arriving here lands on a screen showing
             exactly what this number counted. -->
        ${renderMetric({
          value: findings,
          label: this.t("cockpit.metric.findings"),
          href: this._findingsHref(),
          linkTitle: this.t("cockpit.metric.findingsLink"),
        })}
        ${renderSeverityBar(this._severityCounts, {
          emptyLabel: this.t("cockpit.noFindingsYet"),
          severityLabels: severityLabels(),
        })}
      </div>
    `;
  }

  /** The asset's findings on the one strip of the command bar that was empty: one chip each, opening
   * the same edit drawer the technique card's own rows open (_openFinding), so revisiting a finding
   * never costs leaving the cockpit. Renders nothing at all when there are none -- the rollup beside
   * it already says so once. */
  _renderHeadFindings() {
    if (this._headFindings.length === 0) return nothing;
    return html`
      <div
        class="peart-cockpit-head-findings" role="group" aria-label=${this.t("cockpit.headFindings.label")}
      >
        ${repeat(
          this._headFindings,
          (finding) => finding.id,
          (finding) => html`
            <button
              type="button" class="peart-cockpit-head-finding" title=${finding.title}
              @click=${() => this._openFinding(finding)}
            >
              <peart-severity-badge
                severity=${finding.severity_adjusted ?? finding.severity}
              ></peart-severity-badge>
              <span class="peart-cockpit-head-finding-title">${finding.title}</span>
            </button>
          `,
        )}
      </div>
    `;
  }

  /** Rollup ("x/y") and the progress bar are always computed from step's own full technique list,
   * never from the filtered subset below: the filter is a navigation lens, not a recount -- a
   * pentester typing "cross" mid-step must not see that step's own total silently shrink. See this
   * class's own top doc comment for _stepProgress; filterTerm only decides which <li> rows render.
   * @param {import("../api.js").MethodologyStep} step @param {string} [filterTerm] */
  _renderStep(step, filterTerm = "") {
    const { tested, total } = this._stepProgress(step);
    const pct = total === 0 ? 0 : Math.round((tested / total) * 100);
    const techniques = filterTerm
      ? step.techniques.filter((technique) => this._techniqueMatchesFilter(technique.technique_id, filterTerm))
      : step.techniques;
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
            techniques,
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
    // No served-locale line here since task FINAL-5b: the pane head above carries it as a tag, on
    // every technique rather than only on a mismatch, which is the honest version of the same fact --
    // what the reader is looking at is always served in some locale.
    return html`
      <header class="peart-cockpit-detail-header">
        <code class="peart-cockpit-technique-id">${detail.external_id}</code>
        <h3 class="peart-cockpit-detail-title">${detail.title}</h3>
        ${detail.applies_to.length > 0
          ? html`
              <div class="peart-cockpit-detail-chips">
                ${detail.applies_to.map((tag) => html`<span class="peart-cockpit-detail-chip">${tag}</span>`)}
              </div>
            `
          : ""}
        <p class="peart-cockpit-detail-meta">${this.t("cockpit.detail.origin")}: ${detail.origin}</p>
      </header>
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
   *
   * peart-content-link (task LINK-CONSISTENCY): a real citation, not a navigation or row action --
   * knowing you already opened this exact reference is useful, unlike a breadcrumb or "Abrir
   * cockpit," so it is this codebase's first real consumer of the visited-purple color the class
   * opts into, shell.css' own .peart-content-link:visited.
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
    return html`<li><a class="peart-content-link" href=${href} target="_blank" rel="noopener noreferrer">${label}</a></li>`;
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
      <section class="peart-card peart-cockpit-card">
        <div class="peart-card-head"><h3>${this.t("cockpit.execution.coverageCard")}</h3></div>
        <div class="peart-card-body">
      <div class="peart-cockpit-status-control" role="radiogroup" aria-label=${this.t("cockpit.executionTitle")}>
        ${Object.entries(statuses).map(
          ([status, label]) => html`
            <button
              type="button"
              role="radio"
              data-status=${status}
              aria-checked=${activeStatus === status ? "true" : "false"}
              class="peart-cockpit-status-option peart-cockpit-status-option--${status} ${
                activeStatus === status ? "peart-cockpit-status-option--active" : ""
              }"
              ?disabled=${this._coverageSaving}
              @click=${() => this._onStatusClick(status)}
            >
              <span class="peart-cockpit-status-dot peart-cockpit-status-dot--${status}" aria-hidden="true"></span>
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
        </div>
      </section>
      ${this._renderFindingCreate()}
      ${this._renderStepRollup()}
    `;
  }

  /** The step this technique runs in, counted the way the navigator counts it (tested of total) plus
   * the findings the server rolled up for the step itself. Not a sum of its techniques: within one
   * step the server counts each finding once, and adding technique buckets up would count a finding
   * that covers two of them twice. */
  _renderStepRollup() {
    const step = this._methodology?.steps.find((candidate) => candidate.id === this._selectedStepId);
    if (!step) return "";
    const { tested, total } = this._stepProgress(step);
    const withFinding = step.techniques.filter(
      (technique) => this._statusFor(step.id, technique.technique_id) === "tested_with_finding",
    ).length;
    const findings = this._rollupByStepId.get(step.id)?.total ?? 0;
    return html`
      <section class="peart-card peart-cockpit-card">
        <div class="peart-card-head"><h3>${this.t("cockpit.execution.stepRollupCard")}</h3></div>
        <div class="peart-card-body">
          <div class="peart-cockpit-metrics">
            ${renderMetric({ value: tested, total, label: this.t("cockpit.metric.tested") })}
            ${renderMetric({
              value: withFinding,
              label: this.t("cockpit.metric.withFinding"),
              valueClass: "peart-rollup-metric-value--finding",
            })}
            ${renderMetric({ value: findings, label: this.t("cockpit.metric.findings") })}
          </div>
        </div>
      </section>
    `;
  }

  /** The findings card: what this technique has already produced on this asset, listed by
   * severity and title (task COCKPIT-TECHNIQUE-FINDINGS), and the gesture that adds another. The
   * list is _findingsByTechnique, loaded via technique_id (the same finding_technique source
   * execution-rollup's own by_technique count is built from) rather than the rollup entry's own
   * count -- there is no separate "N findings" figure here any more, deliberately: the list's own
   * length already says that, and repeating it as a number beside "N ACHADOS" in the step rollup
   * below is exactly the duplication this task removes at the root, not just hides.
   *
   * Each row opens the shared drawer in edit mode (_openFinding, _editingFindingId) rather than
   * navigating to /finding.html: the whole point is coming back to a technique's own findings without
   * leaving the cockpit. */
  _renderFindingCreate() {
    return html`
      <section class="peart-card peart-cockpit-card">
        <div class="peart-card-head"><h3>${this.t("cockpit.execution.findingsCard")}</h3></div>
        <div class="peart-card-body">
          ${this._renderFindingsByTechnique()}
          <button
            type="button"
            class="peart-button peart-button--primary peart-cockpit-finding-open"
            @click=${this._openCreateFinding}
          >
            ${this.t("cockpit.finding.create")}
          </button>
          <p class="peart-cockpit-hint">${this.t("cockpit.finding.createHint")}</p>
        </div>
      </section>
      ${this._creatingFinding
        ? html`
            <peart-finding-drawer
              creating open-on-load
              engagement-id=${this.engagementId}
              asset-id=${this.assetId}
              technique-id=${this._selectedTechniqueId}
              methodology-step-id=${this._selectedStepId}
              @peart-finding-drawer-closed=${this._onFindingDrawerClosed}
            ></peart-finding-drawer>
          `
        : ""}
    `;
  }

  /** The edit drawer, mounted from _renderShell rather than from the execution panel: it has two
   * openers now, the technique card's rows and the head's rail (task COCKPIT-HEAD-FINDINGS), and the
   * rail is on screen with no technique selected, when the execution panel renders only its
   * placeholder -- mounted there, a rail click would set _editingFindingId and open nothing. Still one
   * drawer, reached through one path (_openFinding). The create drawer stays in _renderFindingCreate:
   * creating is always on a technique. */
  _renderEditFindingDrawer() {
    if (!this._editingFindingId) return nothing;
    return html`
      <peart-finding-drawer
        open-on-load
        finding-id=${this._editingFindingId}
        engagement-id=${this.engagementId}
        @peart-finding-drawer-closed=${this._onFindingDrawerClosed}
      ></peart-finding-drawer>
    `;
  }

  /** Dispatches the findings list by _findingsByTechniqueStatus, the same loading/error/ready shape
   * every other selection-scoped fetch in this element already follows (_renderDetail). */
  _renderFindingsByTechnique() {
    if (this._findingsByTechniqueStatus === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("cockpit.finding.listLoading")}></peart-list-state>`;
    }
    if (this._findingsByTechniqueStatus === "error") {
      return html`
        <peart-list-state
          state="error" message=${this._findingsByTechniqueError} @peart-retry=${this._loadFindingsForTechnique}
        ></peart-list-state>
      `;
    }
    if (this._findingsByTechnique.length === 0) {
      return html`<p class="peart-card-empty">${this.t("cockpit.noFindingsForTechnique")}</p>`;
    }
    return html`
      <ul class="peart-cockpit-technique-findings-list">
        ${repeat(
          this._findingsByTechnique,
          (finding) => finding.id,
          (finding) => html`
            <li class="peart-cockpit-technique-finding-item">
              <button
                type="button" class="peart-cockpit-technique-finding"
                @click=${() => this._openFinding(finding)}
              >
                <peart-severity-badge severity=${finding.severity_adjusted ?? finding.severity}></peart-severity-badge>
                <span class="peart-cockpit-technique-finding-title">${finding.title}</span>
              </button>
            </li>
          `,
        )}
      </ul>
    `;
  }

  /** Opens the shared drawer in edit mode on finding -- one of _findingsByTechnique's own rows, or a
   * chip on the head's rail (_renderHeadFindings); see _renderEditFindingDrawer. Mutually exclusive
   * with the create drawer: clicking a row while creation is somehow still open closes that one out
   * first, so the two never both mount at once.
   * @param {import("../api.js").FindingSummary} finding */
  _openFinding(finding) {
    this._creatingFinding = false;
    this._editingFindingId = finding.id;
  }

  /** Opens the shared drawer in creation on the selected technique. Everything the form needs is an
   * attribute rather than a URL parameter: the drawer opens over the cockpit without navigating, so
   * the technique the pentester is standing on is still selected behind it when it closes. */
  async _openCreateFinding() {
    this._editingFindingId = "";
    this._creatingFinding = true;
    await this.updateComplete;
    /** @type {import("./finding-drawer.js").PeartFindingDrawer | null} */
    const drawer = this.querySelector("peart-finding-drawer");
    await drawer?.open();
  }

  /** Closing either drawer (creation or edit) unmounts it and refreshes this technique's own findings
   * list (task COCKPIT-TECHNIQUE-FINDINGS), so a finding created, edited or deleted through it
   * appears or disappears here without a manual reload. Coverage and the rollup are not refetched
   * here: a plain close changes neither (only a create, already handled by _onFindingCreated, or a
   * delete, by _onFindingDeleted, can) -- doing it unconditionally here would cost two extra GETs on
   * the far more common "opened it, looked, closed it" path.
   *
   * The technique list is skipped when no technique is selected, which only the head's rail can
   * reach: with an empty technique_id, buildQuery drops the filter and the call would fetch every
   * finding on the asset into a list nothing renders. */
  async _onFindingDrawerClosed() {
    this._creatingFinding = false;
    this._editingFindingId = "";
    if (this._selectedTechniqueId) await this._loadFindingsForTechnique();
    // The head's rail is on screen the whole time now, so a title or severity edited in the drawer
    // would otherwise stay stale in plain sight -- unlike the pre-rail head, where only the severity
    // bar could drift. One extra list call per drawer close, deliberately, for that.
    await this._loadFindingSeverities();
  }

  /**
   * finding-editor.js's own peart-finding-deleted (cancelable), reached only through the edit drawer
   * this task adds: prevented so the cockpit is never abandoned for a delete performed in place (see
   * this class's own connectedCallback for why). A deleted finding's own finding_technique rows are
   * cascade-deleted with it (migrations/0021), which is what the badge and by_technique's own count
   * actually track, so unlike an ordinary close this also refreshes coverage and the rollup, not only
   * the findings list -- closing the drawer through its own close() is what then triggers
   * _onFindingDrawerClosed's own list reload, the same single unmount path every other close already
   * goes through.
   * @param {CustomEvent<{findingId?: string}>} event
   */
  async _onFindingDeleted(event) {
    event.preventDefault();
    try {
      await this._reloadCoverageAndRollup();
    } catch (err) {
      this._coverageError = api.apiErrorMessage(err, this.t("cockpit.loadError"));
    }
    /** @type {import("./finding-drawer.js").PeartFindingDrawer | null} */
    const drawer = this.querySelector("peart-finding-drawer");
    drawer?.close();
  }

  /**
   * peart-finding-created, dispatched at document level by the create form inside the drawer. The
   * finding was written by api.createFindingFromTechnique, which also turned the (asset, step,
   * technique) coverage row tested_with_finding, so what has to catch up here is coverage and the
   * rollup -- refetched wholesale by _reloadCoverageAndRollup, see its own doc comment for why this
   * is never a single-row merge -- and the technique's own findings list (task COCKPIT-TECHNIQUE-
   * FINDINGS), so the new finding appears in the card without a manual reload. No page reload: the
   * navigator's own dot and badge simply re-render.
   *
   * The drawer closes on success. The finding exists and is linked, and now shows in the list this
   * card renders, so there is no separate "open in editor" link to leave behind any more -- the same
   * row-click path every other finding in the list already opens through.
   */
  async _onFindingCreated() {
    this._creatingFinding = false;
    try {
      await this._reloadCoverageAndRollup();
    } catch (err) {
      this._coverageError = api.apiErrorMessage(err, this.t("cockpit.loadError"));
    }
    await this._loadFindingsForTechnique();
    // The head's own severity bar counts the same finding that just changed the coverage, and it is
    // counted from the findings list rather than from the rollup, so it needs its own refresh.
    await this._loadFindingSeverities();
    this.notify(this.t("cockpit.finding.created"));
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
   * requestUpdate() called explicitly, and still needed now that the map is declared state: Lit
   * compares identity, and a Map's own identity does not change when mutated --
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
