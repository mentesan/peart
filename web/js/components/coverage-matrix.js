// @ts-check
import { html } from "lit";
import { repeat } from "lit/directives/repeat.js";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { coverageStatusLabels, COVERAGE_STATUSES_REQUIRING_REASON } from "../labels.js";
import "./list-state.js";

/**
 * PeartCoverageMatrix is task 8.9's page component: docs/ux-flows.md section 7's coverage screen
 * for one asset, grouped by framework and category, with a per-category bulk action and per-item
 * adjustment. It is the one screen ADR 0014's own text singles out for update performance --
 * hundreds to over a thousand rows -- so every list here renders through lit/directives/repeat.js
 * with a stable key (a row's own coverage id, or its test case id when no coverage row exists yet),
 * never a bare array map: changing one row's status only ever patches that row's own DOM subtree,
 * not the whole matrix.
 *
 * A test case with no coverage row at all is real, expected state, not an error: nothing in this
 * codebase auto-creates a coverage row when a framework is adopted (there is no adoption route
 * either, yet), so a just-started asset's test cases start with none. Such a row is synthesized
 * locally as {id: null, status: "not_tested", origin: "default"} for display, matching what the
 * schema's own DEFAULT would produce if a row existed -- and its per-row Salvar action is disabled,
 * because there is no coverage id yet to PATCH. The bulk action is the only way to cover it for the
 * first time, which is also true of the real API: POST .../coverage/bulk upserts, PATCH
 * /coverage/{id} does not.
 *
 * Task 14.8 adds a "Create finding" link per row, to findings.html with `?asset=` and `?test_case=`
 * already set: finding-create.js (also task 14.8) reads both to pre-select the asset and the origin
 * test case, so a pentester walking this matrix while testing does not have to pick either again on
 * the other screen. A plain <a>, not a click handler: this is ordinary navigation to another page,
 * not an action this element itself performs.
 *
 * Task TABLE-POLISH adds peart-table--zebra (web/components.css): the "hundreds to over a thousand
 * rows" this file's own doc comment already names above is exactly the long-table case that
 * modifier exists for -- every other .peart-table in this codebase is short enough to gain nothing
 * from alternating rows.
 *
 * @element peart-coverage-matrix
 * @attr {string} engagement-id
 * @attr {string} asset-id
 */
export class PeartCoverageMatrix extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    assetId: { type: String, attribute: "asset-id" },
    _status: { state: true },
    _errorMessage: { state: true },
    _categories: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    this.assetId = "";
    this._status = "loading";
    this._errorMessage = "";
    /** @type {Array<CategoryGroup>} */
    this._categories = [];
    /** @type {Map<string, {status: string, reason: string, applying: boolean, message: string, error: string}>} */
    this._bulkState = new Map();
    /** @type {Map<string, {status: string, reason: string}>} */
    this._localEdits = new Map();
    /** @type {Set<string>} */
    this._savingRows = new Set();
    /** @type {Map<string, string>} */
    this._rowErrors = new Map();
    /** @type {import("../api.js").Asset[]} */
    this._assets = [];
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _load's own "no asset" branch calls this.t() straight away,
    // outside render(), so it needs the same catalog-ready guarantee BaseElement gives render()
    // itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    const params = new URLSearchParams(location.search);
    if (!this.engagementId) this.engagementId = params.get("engagement") || "";
    if (!this.assetId) this.assetId = params.get("asset") || "";
    this._load();
  }

  /** Every link into this page (the panel's own "Cobertura," the engagement screen's own) only
   * ever carries `?engagement=`, since coverage is per-asset and neither one knows which asset the
   * pentester wants yet -- reported directly as a dead end: the old plain error state's own "Tentar
   * novamente" could never succeed, since nothing anywhere ever set assetId afterward. With an
   * engagement id at least, this fetches that engagement's own assets and renders a real picker
   * (_renderAssetPicker) instead of an error with no way out. No engagement id at all (a directly
   * mistyped URL, essentially) is the one case still left as a plain error -- there is nothing to
   * offer a picker over. */
  async _load() {
    if (!this.engagementId) {
      this._status = "error";
      this._errorMessage = this.t("coverageMatrix.noAssetSelected");
      return;
    }
    if (!this.assetId) {
      this._status = "loading";
      try {
        this._assets = await api.listAssets(this.engagementId);
        this._status = "no-asset";
      } catch (err) {
        this._status = "error";
        this._errorMessage = api.apiErrorMessage(err, this.t("coverageMatrix.noAssetSelected"));
      }
      return;
    }
    this._status = "loading";
    try {
      const frameworks = await api.listEngagementFrameworks(this.engagementId);

      /** @type {Map<string, import("../api.js").TestCase & {frameworkName: string}>} */
      const testCasesById = new Map();
      for (const framework of frameworks) {
        const cases = await api.collectAllPages(api.listTestCases(framework.id));
        for (const testCase of cases) {
          testCasesById.set(testCase.id, { ...testCase, frameworkName: framework.name });
        }
      }

      const coverageRows = await api.collectAllPages(
        api.listCoverage(this.engagementId, { asset_id: this.assetId }),
      );
      /** @type {Map<string, import("../api.js").Coverage>} */
      const coverageByTestCaseId = new Map();
      for (const row of coverageRows) coverageByTestCaseId.set(row.test_case_id, row);

      /** @type {Map<string, CategoryGroup>} */
      const groups = new Map();
      for (const testCase of testCasesById.values()) {
        const key = `${testCase.framework_id}:${testCase.category_id}`;
        if (!groups.has(key)) {
          groups.set(key, {
            key,
            frameworkName: testCase.frameworkName,
            categoryId: testCase.category_id,
            categoryName: testCase.category_name,
            rows: [],
          });
        }
        const coverage = coverageByTestCaseId.get(testCase.id) ?? {
          id: null,
          asset_id: this.assetId,
          test_case_id: testCase.id,
          test_case_code: testCase.code,
          category_id: testCase.category_id,
          status: "not_tested",
          reason: "",
          origin: "default",
          updated_at: "",
        };
        groups.get(key).rows.push({ testCaseId: testCase.id, code: testCase.code, title: testCase.title, coverage });
      }

      const categories = Array.from(groups.values());
      categories.sort(
        (a, b) => a.frameworkName.localeCompare(b.frameworkName) || a.categoryName.localeCompare(b.categoryName),
      );
      for (const category of categories) {
        category.rows.sort((a, b) => a.code.localeCompare(b.code));
      }

      this._categories = categories;
      this._status = categories.length === 0 ? "empty" : "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("coverageMatrix.loadError"));
    }
  }

  /** @param {string} key */
  _bulkStateFor(key) {
    let state = this._bulkState.get(key);
    if (!state) {
      state = { status: "", reason: "", applying: false, message: "", error: "" };
      this._bulkState.set(key, state);
    }
    return state;
  }

  /** @param {string} key @param {"status"|"reason"} field @param {string} value */
  _setBulkField(key, field, value) {
    const state = this._bulkStateFor(key);
    state[field] = value;
    state.error = "";
    this.requestUpdate();
  }

  /** @param {CategoryGroup} category */
  async _applyBulk(category) {
    const state = this._bulkStateFor(category.key);
    if (!state.status) {
      state.error = this.t("coverageMatrix.selectStatusRequired");
      this.requestUpdate();
      return;
    }
    if (COVERAGE_STATUSES_REQUIRING_REASON.includes(state.status) && !state.reason) {
      state.error = this.t("coverageMatrix.reasonRequired");
      this.requestUpdate();
      return;
    }
    state.error = "";
    state.applying = true;
    state.message = "";
    this.requestUpdate();

    try {
      const result = await api.applyCoverageBulk(this.engagementId, {
        asset_id: this.assetId,
        category_id: category.categoryId,
        status: state.status,
        reason: state.reason,
      });
      state.message =
        `${result.written} ${this.t("coverageMatrix.bulkResultWritten")}, ` +
        `${result.preserved_manual} ${this.t("coverageMatrix.bulkResultPreserved")}`;
      // Optimistic local update, not a re-fetch: a manually set row (origin "manual") is exactly
      // what the server itself preserved, so it is left untouched here too; every other row in the
      // category picks up the new status without this page ever re-downloading the whole matrix.
      for (const row of category.rows) {
        if (row.coverage.origin !== "manual") {
          row.coverage = { ...row.coverage, id: row.coverage.id, status: state.status, reason: state.reason, origin: "bulk" };
          this._localEdits.delete(row.testCaseId);
        }
      }
      this._categories = [...this._categories];
    } catch (err) {
      state.error = api.apiErrorMessage(err, this.t("coverageMatrix.bulkApplyError"));
    } finally {
      state.applying = false;
      this.requestUpdate();
    }
  }

  /** @param {Row} row @param {"status"|"reason"} field @param {string} value */
  _setRowField(row, field, value) {
    const current = this._localEdits.get(row.testCaseId) ?? { status: row.coverage.status, reason: row.coverage.reason };
    this._localEdits.set(row.testCaseId, { ...current, [field]: value });
    this._rowErrors.delete(row.testCaseId);
    this.requestUpdate();
  }

  /** @param {Row} row */
  async _saveRow(row) {
    const edit = this._localEdits.get(row.testCaseId);
    if (!edit || !row.coverage.id) return;
    if (COVERAGE_STATUSES_REQUIRING_REASON.includes(edit.status) && !edit.reason) {
      this._rowErrors.set(row.testCaseId, this.t("coverageMatrix.reasonRequired"));
      this.requestUpdate();
      return;
    }
    this._rowErrors.delete(row.testCaseId);
    this._savingRows.add(row.testCaseId);
    this.requestUpdate();
    try {
      row.coverage = await api.updateCoverage(row.coverage.id, { status: edit.status, reason: edit.reason });
      this._localEdits.delete(row.testCaseId);
      this._categories = [...this._categories];
    } catch (err) {
      this._rowErrors.set(row.testCaseId, api.apiErrorMessage(err, this.t("common.saveError")));
    } finally {
      this._savingRows.delete(row.testCaseId);
      this.requestUpdate();
    }
  }

  /** @param {Row[]} rows */
  _countsFor(rows) {
    /** @type {Record<string, number>} */
    const counts = {};
    for (const key of Object.keys(coverageStatusLabels())) counts[key] = 0;
    for (const row of rows) counts[row.coverage.status] = (counts[row.coverage.status] ?? 0) + 1;
    return counts;
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("coverageMatrix.loading")}></peart-list-state>`;
    }
    if (this._status === "error") {
      return html`<peart-list-state state="error" message=${this._errorMessage} @peart-retry=${this._load}></peart-list-state>`;
    }
    if (this._status === "no-asset") {
      return this._renderAssetPicker();
    }
    if (this._status === "empty") {
      return html`<peart-list-state state="empty" message=${this.t("coverageMatrix.emptyMessage")}></peart-list-state>`;
    }
    return html`${repeat(this._categories, (category) => category.key, (category) => this._renderCategory(category))}`;
  }

  /** Plain links, not a click handler that sets assetId and re-runs _load in place: a real
   * navigation keeps the URL (and so a bookmark or a reload) matching whatever asset ended up
   * selected, the same convention every other cross-page link in this codebase already follows. */
  _renderAssetPicker() {
    if (this._assets.length === 0) {
      return html`<peart-list-state state="empty" message=${this.t("coverageMatrix.noAssetsInEngagement")}></peart-list-state>`;
    }
    return html`
      <p>${this.t("coverageMatrix.pickAssetPrompt")}</p>
      <ul class="peart-coverage-asset-picker">
        ${this._assets.map(
          (asset) => html`
            <li>
              <a href="/coverage.html?engagement=${encodeURIComponent(this.engagementId)}&asset=${encodeURIComponent(asset.id)}">
                ${asset.name}
              </a>
            </li>
          `,
        )}
      </ul>
    `;
  }

  /**
   * @param {CategoryGroup} category
   *
   * The bulk-action error below (bulk.error) is not routed through BaseElement.formError: that
   * helper's own class is fixed to peart-setup-error, while this error carries peart-field-error,
   * the same class this component's own per-row error already uses. role="alert" is added directly
   * instead of forcing this one error into a shape it does not have.
   */
  _renderCategory(category) {
    const counts = this._countsFor(category.rows);
    const bulk = this._bulkStateFor(category.key);
    const statuses = coverageStatusLabels();
    return html`
      <section class="peart-coverage-category">
        <header class="peart-coverage-category-header">
          <h3>${category.frameworkName} — ${category.categoryName}</h3>
          <div class="peart-coverage-counts">
            ${Object.entries(statuses).map(([status, label]) => html`<span>${label}: ${counts[status] ?? 0}</span>`)}
          </div>
          <div class="peart-coverage-bulk">
            <select
              class="peart-coverage-bulk-status"
              @change=${(/** @type {Event} */ e) => this._setBulkField(category.key, "status", /** @type {HTMLSelectElement} */ (e.target).value)}
            >
              <option value="" ?selected=${bulk.status === ""}>${this.t("coverageMatrix.bulkPlaceholder")}</option>
              ${Object.entries(statuses).map(
                ([value, label]) => html`<option value=${value} ?selected=${bulk.status === value}>${label}</option>`,
              )}
            </select>
            ${COVERAGE_STATUSES_REQUIRING_REASON.includes(bulk.status)
              ? html`<input
                  type="text"
                  class="peart-coverage-bulk-reason"
                  placeholder=${this.t("coverageMatrix.reasonHeader")}
                  .value=${bulk.reason}
                  @input=${(/** @type {Event} */ e) => this._setBulkField(category.key, "reason", /** @type {HTMLInputElement} */ (e.target).value)}
                />`
              : ""}
            <button
              type="button"
              class="peart-button peart-button--secondary peart-coverage-bulk-apply"
              ?disabled=${bulk.applying}
              @click=${() => this._applyBulk(category)}
            >
              ${bulk.applying ? this.t("coverageMatrix.applying") : this.t("common.apply")}
            </button>
          </div>
          ${bulk.error ? html`<p class="peart-field-error peart-coverage-bulk-error" role="alert">${bulk.error}</p>` : ""}
          ${bulk.message ? html`<p class="peart-coverage-bulk-message">${bulk.message}</p>` : ""}
        </header>
        <table class="peart-table peart-table--zebra">
          <thead>
            <tr>
              <th>${this.t("coverageMatrix.codeHeader")}</th>
              <th>${this.t("coverageMatrix.testCaseHeader")}</th>
              <th>${this.t("common.status")}</th>
              <th>${this.t("coverageMatrix.reasonHeader")}</th>
              <th>${this.t("coverageMatrix.originHeader")}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            ${repeat(category.rows, (row) => row.testCaseId, (row) => this._renderRow(row))}
          </tbody>
        </table>
      </section>
    `;
  }

  /** @param {Row} row */
  _renderRow(row) {
    const edit = this._localEdits.get(row.testCaseId);
    const status = edit ? edit.status : row.coverage.status;
    const reason = edit ? edit.reason : row.coverage.reason;
    const dirty = !!edit;
    const saving = this._savingRows.has(row.testCaseId);
    const rowError = this._rowErrors.get(row.testCaseId);
    const canSaveIndividually = row.coverage.id !== null;
    const originLabel =
      row.coverage.origin === "manual"
        ? this.t("coverageMatrix.originManual")
        : row.coverage.origin === "bulk"
          ? this.t("coverageMatrix.originBulk")
          : this.t("coverageMatrix.originDefault");

    return html`
      <tr class="peart-coverage-row" data-test-case-id=${row.testCaseId}>
        <td>${row.code}</td>
        <td>${row.title}</td>
        <td>
          <select
            ?disabled=${!canSaveIndividually}
            @change=${(/** @type {Event} */ e) => this._setRowField(row, "status", /** @type {HTMLSelectElement} */ (e.target).value)}
          >
            ${Object.entries(coverageStatusLabels()).map(
              ([value, label]) => html`<option value=${value} ?selected=${status === value}>${label}</option>`,
            )}
          </select>
        </td>
        <td>
          ${COVERAGE_STATUSES_REQUIRING_REASON.includes(status)
            ? html`<input
                type="text"
                .value=${reason ?? ""}
                ?disabled=${!canSaveIndividually}
                @input=${(/** @type {Event} */ e) => this._setRowField(row, "reason", /** @type {HTMLInputElement} */ (e.target).value)}
              />`
            : ""}
        </td>
        <td>${originLabel}</td>
        <td>
          ${dirty && canSaveIndividually
            ? html`<button
                type="button"
                class="peart-button peart-button--primary peart-coverage-row-save"
                ?disabled=${saving}
                @click=${() => this._saveRow(row)}
              >
                ${saving ? this.t("common.saving") : this.t("common.save")}
              </button>`
            : ""}
          <a
            class="peart-button peart-button--secondary"
            href="/findings.html?engagement=${encodeURIComponent(this.engagementId)}&asset=${encodeURIComponent(this.assetId)}&test_case=${encodeURIComponent(row.testCaseId)}"
          >
            ${this.t("coverageMatrix.createFindingButton")}
          </a>
          ${rowError
            ? html`<span class="peart-field-error peart-coverage-row-error" role="alert">${rowError}</span>`
            : ""}
        </td>
      </tr>
    `;
  }
}

customElements.define("peart-coverage-matrix", PeartCoverageMatrix);

/**
 * @typedef {Object} Row
 * @property {string} testCaseId
 * @property {string} code
 * @property {string} title
 * @property {import("../api.js").Coverage} coverage
 */

/**
 * @typedef {Object} CategoryGroup
 * @property {string} key
 * @property {string} frameworkName
 * @property {string} categoryId
 * @property {string} categoryName
 * @property {Row[]} rows
 */
