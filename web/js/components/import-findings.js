// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./severity-badge.js";
import "./list-state.js";

// The two skip reasons store.ImportFindingsForRetest actually produces (internal/store/finding.go's
// own ImportFindingsForRetest), matched by prefix rather than a full pattern: the quoted asset name
// in the middle varies, the prefix is the only part this component needs to tell the two cases
// apart. Anything else -- there is no third case today, but a future one is exactly the kind of
// change this component must not silently mistranslate -- falls back to the raw reason text
// unchanged, task CLONE-B2a's own explicit requirement.
const NO_ASSET_MATCH_PREFIX = "no asset named ";
const AMBIGUOUS_ASSET_PREFIX = "more than one asset named ";

/**
 * PeartImportFindings is task CLONE-B2a's own interface for POST .../import-findings (task CLONE-B1,
 * internal/httpapi/finding.go's own importFindingsHandler): copy findings from another engagement of
 * the same client into this one, as fresh retest stubs. engagement-detail.js mounts one only for an
 * admin -- the same gate as Editar/Duplicar and the danger zone below it -- even though the route
 * itself is Authenticated(), not AdminOnly(): a deliberate, narrower choice for this one button, not
 * a mirror of the route's own authorization, since importFindingsHandler's own doc comment already
 * explains why the route stays open to any pentester who can already see both engagements.
 *
 * The source picker only ever lists engagements sharing clientId (this._loadSourceEngagements):
 * ImportFindingsForRetest's own same-client rule (ErrImportFindingsDifferentClient) would refuse
 * anything else, so a wider list would just be a picker full of options that always fail. Choosing a
 * source loads its findings (api.listFindings) as a checkbox list, "select all" checked by default
 * -- the common case is importing everything for a fresh retest cycle, not hand-picking a few.
 *
 * Task CLONE-B2b's own preselectedSource: engagement-detail.js sets it to the source engagement a
 * fresh clone was just duplicated from (its own ?clonedFrom= URL param), so the invitation to bring
 * findings over does not also make the pentester re-pick, from a list, the one engagement they just
 * came from. Applied once, in _loadSourceEngagements, and only if the id actually names an
 * engagement in the loaded list -- a stale or tampered id is ignored in silence, the same as any
 * other id this component never trusts blindly (it still has to belong to the same client, the
 * ordinary listEngagements filter already guarantees that of everything in _sourceEngagements).
 *
 * @element peart-import-findings
 * @attr {string} engagement-id The target engagement -- findings land here.
 * @attr {string} client-id The target's own client_id, for filtering the source picker to
 *   engagements that could actually succeed.
 * @attr {string} preselected-source A source engagement id to select automatically, once, if it
 *   turns out to be in the loaded list.
 */
export class PeartImportFindings extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    clientId: { type: String, attribute: "client-id" },
    preselectedSource: { type: String, attribute: "preselected-source" },
    _status: { state: true },
    _sourceEngagements: { state: true },
    _sourceEngagementId: { state: true },
    _findingsStatus: { state: true },
    _findings: { state: true },
    _selectedIds: { state: true },
    _importing: { state: true },
    _error: { state: true },
    _result: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    this.clientId = "";
    this.preselectedSource = "";
    this._autoSelected = false;
    this._status = "loading";
    /** @type {import("../api.js").Engagement[]} */
    this._sourceEngagements = [];
    this._sourceEngagementId = "";
    this._findingsStatus = "idle";
    /** @type {import("../api.js").FindingSummary[]} */
    this._findings = [];
    /** @type {Set<string>} */
    this._selectedIds = new Set();
    this._importing = false;
    this._error = "";
    /** @type {{importedCount: number, skipped: {findingId: string, reason: string}[]} | null} */
    this._result = null;
  }

  async connectedCallback() {
    await super.connectedCallback();
    await this._loadSourceEngagements();
  }

  async _loadSourceEngagements() {
    this._status = "loading";
    this._error = "";
    try {
      const all = await api.collectAllPages(api.listEngagements({ client_id: this.clientId }));
      this._sourceEngagements = all.filter((e) => e.id !== this.engagementId);
      this._status = this._sourceEngagements.length === 0 ? "empty" : "ready";
    } catch (err) {
      this._status = "error";
      this._error = api.apiErrorMessage(err, this.t("importFindings.loadError"));
      return;
    }
    if (!this._autoSelected && this.preselectedSource && this._sourceEngagements.some((e) => e.id === this.preselectedSource)) {
      this._autoSelected = true;
      await this._selectSource(this.preselectedSource);
    }
  }

  /**
   * Loads sourceEngagementId's own findings as the checkbox list, resetting whatever the previous
   * source (or import result) had. Shared by _onSourceChange (a real <select>'s own change event)
   * and _loadSourceEngagements' own preselectedSource path -- an id known ahead of time, not read
   * from any event, so it never had a `.target` to read a value from.
   * @param {string} sourceEngagementId
   */
  async _selectSource(sourceEngagementId) {
    this._sourceEngagementId = sourceEngagementId;
    this._result = null;
    this._error = "";
    this._selectedIds = new Set();
    this._findings = [];
    if (!sourceEngagementId) {
      this._findingsStatus = "idle";
      return;
    }
    this._findingsStatus = "loading";
    try {
      const findings = await api.collectAllPages(api.listFindings(sourceEngagementId));
      // _sourceEngagementId is this read's own freshness key, written above before the fetch and
      // moved by every later pick. A list that arrives for a source no longer chosen must not land:
      // _selectedIds is seeded from it and is exactly what the import button sends, so the late
      // answer would offer the wrong engagement's findings already ticked
      // (task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE).
      if (sourceEngagementId !== this._sourceEngagementId) return;
      this._findings = findings;
      this._selectedIds = new Set(findings.map((f) => f.id));
      this._findingsStatus = findings.length === 0 ? "empty" : "ready";
    } catch (err) {
      if (sourceEngagementId !== this._sourceEngagementId) return;
      this._findingsStatus = "error";
      this._error = api.apiErrorMessage(err, this.t("importFindings.findingsLoadError"));
    }
  }

  /** @param {Event} event */
  async _onSourceChange(event) {
    await this._selectSource(/** @type {HTMLSelectElement} */ (event.target).value);
  }

  /** @param {Event} event */
  _toggleSelectAll(event) {
    const checked = /** @type {HTMLInputElement} */ (event.target).checked;
    this._selectedIds = checked ? new Set(this._findings.map((f) => f.id)) : new Set();
  }

  /** @param {string} findingId @param {Event} event */
  _toggleFinding(findingId, event) {
    const checked = /** @type {HTMLInputElement} */ (event.target).checked;
    const next = new Set(this._selectedIds);
    if (checked) next.add(findingId);
    else next.delete(findingId);
    this._selectedIds = next;
  }

  async _import() {
    this._importing = true;
    this._error = "";
    try {
      const response = await api.importFindingsForRetest(this.engagementId, {
        source_engagement_id: this._sourceEngagementId,
        finding_ids: [...this._selectedIds],
      });
      this._result = {
        importedCount: response.imported.length,
        skipped: response.skipped.map((s) => ({ findingId: s.finding_id, reason: s.reason })),
      };
      this.notify(this.t("importFindings.importedToast"));
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("importFindings.importError"));
      this.notify(this._error, "error");
    } finally {
      this._importing = false;
    }
  }

  /** @param {string} reason */
  _localizedSkipReason(reason) {
    if (reason.startsWith(NO_ASSET_MATCH_PREFIX)) return this.t("importFindings.skipNoAssetMatch");
    if (reason.startsWith(AMBIGUOUS_ASSET_PREFIX)) return this.t("importFindings.skipAmbiguousAsset");
    return reason;
  }

  /** @param {string} key @param {number} count */
  _tCount(key, count) {
    return this.t(key).replace("{count}", String(count));
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("importFindings.loading")}></peart-list-state>`;
    }
    if (this._status === "error") {
      return html`<peart-list-state
        state="error"
        message=${this._error}
        @peart-retry=${this._loadSourceEngagements}
      ></peart-list-state>`;
    }
    if (this._status === "empty") {
      return html`<p>${this.t("importFindings.noOtherEngagements")}</p>`;
    }
    return html`
      <div class="peart-field">
        <label for="import-findings-source">${this.t("importFindings.sourceLabel")}</label>
        <select id="import-findings-source" @change=${this._onSourceChange}>
          <option value="" ?selected=${this._sourceEngagementId === ""}></option>
          ${this._sourceEngagements.map(
            (e) => html`<option value=${e.id} ?selected=${e.id === this._sourceEngagementId}>${e.code} — ${e.title}</option>`,
          )}
        </select>
      </div>
      ${this._sourceEngagementId ? this._renderFindingsPicker() : ""}
    `;
  }

  _renderFindingsPicker() {
    if (this._findingsStatus === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("importFindings.loadingFindings")}></peart-list-state>`;
    }
    if (this._findingsStatus === "error") {
      return html`<peart-list-state
        state="error"
        message=${this._error}
        @peart-retry=${() => this._selectSource(this._sourceEngagementId)}
      ></peart-list-state>`;
    }
    if (this._findingsStatus === "empty") {
      return html`<p>${this.t("importFindings.sourceHasNoFindings")}</p>`;
    }
    if (this._findingsStatus !== "ready") return "";
    const allChecked = this._selectedIds.size === this._findings.length;
    return html`
      <fieldset class="peart-import-findings-fieldset">
        <legend>${this.t("importFindings.findingsLegend")}</legend>
        <label class="peart-import-findings-select-all">
          <input type="checkbox" .checked=${allChecked} @change=${this._toggleSelectAll} />
          ${this.t("importFindings.selectAllLabel")}
        </label>
        <ul class="peart-import-findings-list">
          ${this._findings.map(
            (f) => html`
              <li>
                <label>
                  <input
                    type="checkbox"
                    .checked=${this._selectedIds.has(f.id)}
                    @change=${(/** @type {Event} */ ev) => this._toggleFinding(f.id, ev)}
                  />
                  ${f.display_id} — ${f.title}
                  <peart-severity-badge severity=${f.severity_adjusted ?? f.severity}></peart-severity-badge>
                </label>
              </li>
            `,
          )}
        </ul>
        ${this.formError(this._error)}
        <button
          type="button"
          class="peart-button peart-button--primary"
          ?disabled=${this._selectedIds.size === 0 || this._importing}
          @click=${this._import}
        >
          ${this._importing ? this.t("importFindings.importing") : this._tCount("importFindings.importButton", this._selectedIds.size)}
        </button>
      </fieldset>
      ${this._result ? this._renderResult() : ""}
    `;
  }

  _renderResult() {
    const result = /** @type {{importedCount: number, skipped: {findingId: string, reason: string}[]}} */ (this._result);
    return html`
      <div class="peart-import-findings-result" role="status">
        <p>${this._tCount("importFindings.importedCount", result.importedCount)}</p>
        ${result.skipped.length > 0
          ? html`
              <p>${this.t("importFindings.skippedHeading")}</p>
              <ul>
                ${result.skipped.map((s) => {
                  const source = this._findings.find((f) => f.id === s.findingId);
                  const label = source ? `${source.display_id} — ${source.title}` : s.findingId;
                  return html`<li>${label}: ${this._localizedSkipReason(s.reason)}</li>`;
                })}
              </ul>
            `
          : ""}
      </div>
    `;
  }
}

customElements.define("peart-import-findings", PeartImportFindings);
