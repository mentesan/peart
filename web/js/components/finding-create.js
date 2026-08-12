// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { assetKindLabels, classLabels, severityLabels, testTypeLabels } from "../labels.js";

/**
 * PeartFindingCreate is task 11.1's own "criar um achado pela interface": POST
 * /engagements/{id}/findings has existed, tested, since the earliest engagement-level routes, but
 * web/js/components/finding-editor.js only ever edits a finding that already exists -- it requires
 * `?id=` in the URL and has no code path that omits it. Nothing anywhere could create the first
 * finding of an engagement except a direct API call.
 *
 * FindingInput.asset_id is required, and the same investigation found the identical gap one level
 * down: POST /engagements/{id}/assets existed with no interface either. Rather than build a second,
 * separate page for that, this element folds asset creation in as a small inline step -- forced open
 * when the engagement has no asset yet (there is nothing else to pick), otherwise reachable through
 * its own toggle so a second or third asset does not need a different screen either.
 *
 * On success this redirects straight to finding.html?id=<new id>: finding-editor.js already owns
 * every content field (executive summary, technical description, and so on) a newly created finding
 * still needs filled in, so this element's own form only asks for what createFinding actually
 * requires plus the optional library_item_id -- task 11.4's own library screen is what populates the
 * list this renders, which can be empty today without this element needing to know or care.
 *
 * Task 13.3 removed the toggle that used to hide this form behind a "Create finding" button: the
 * form is now always visible below findings-list.js on findings.html, since the request that drives
 * the pentester here is usually "record what I just found," not a separate navigation step.
 *
 * Task 14.8 adds an optional origin test case picker: FindingInput.origin_test_case_id existed
 * end to end (store, API, and already excluded from the portal response, internal/portal/read.go's
 * own comment) with nothing in the interface ever setting it. Options are drawn from the
 * engagement's own adopted frameworks (api.listEngagementFrameworks + api.listTestCases, the same
 * pair coverage-matrix.js already uses), never the installation's full catalogue, since a test case
 * from a framework this engagement never adopted would have nothing behind it on the coverage
 * screen. `?asset=` and `?test_case=` in the URL pre-select both fields -- coverage-matrix.js's own
 * "create a finding from this test case" action (also task 14.8) links here with both set, so the
 * pentester lands with the right context already chosen instead of picking it twice.
 */
export class PeartFindingCreate extends BaseElement {
  static properties = {
    engagementId: { type: String, attribute: "engagement-id" },
    _assets: { state: true },
    _libraryItems: { state: true },
    _showAssetForm: { state: true },
    _assetId: { state: true },
    _title: { state: true },
    _severity: { state: true },
    _findingClass: { state: true },
    _libraryItemId: { state: true },
    _testCases: { state: true },
    _originTestCaseId: { state: true },
    _assetName: { state: true },
    _assetKind: { state: true },
    _assetKindOther: { state: true },
    _assetTestType: { state: true },
    _creatingAsset: { state: true },
    _creating: { state: true },
    _error: { state: true },
  };

  constructor() {
    super();
    this.engagementId = "";
    /** @type {import("../api.js").Asset[]} */
    this._assets = [];
    /** @type {import("../api.js").LibraryItem[]} */
    this._libraryItems = [];
    this._showAssetForm = false;
    this._assetId = "";
    this._title = "";
    /** @type {import("../api.js").Severity} */
    this._severity = "medium";
    /** @type {import("../api.js").FindingClass} */
    this._findingClass = "vulnerability";
    this._libraryItemId = "";
    /** @type {Array<import("../api.js").TestCase & {frameworkName: string}>} */
    this._testCases = [];
    this._originTestCaseId = "";
    this._assetName = "";
    /** @type {import("../api.js").AssetKind} */
    this._assetKind = "web_app";
    this._assetKindOther = "";
    this._assetTestType = "";
    this._creatingAsset = false;
    this._creating = false;
    this._error = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    const params = new URLSearchParams(location.search);
    if (!this.engagementId) {
      this.engagementId = params.get("engagement") || "";
    }
    await this._loadFormData(params.get("asset") || "", params.get("test_case") || "");
  }

  /** @param {string} preselectAssetId @param {string} preselectTestCaseId */
  async _loadFormData(preselectAssetId, preselectTestCaseId) {
    if (!this.engagementId) return;
    try {
      this._assets = await api.listAssets(this.engagementId);
      this._assetId = (preselectAssetId && this._assets.some((a) => a.id === preselectAssetId))
        ? preselectAssetId
        : (this._assets[0]?.id ?? "");
      this._showAssetForm = this._assets.length === 0;
    } catch {
      this._assets = [];
    }
    try {
      this._libraryItems = await api.collectAllPages(api.searchLibraryItems());
    } catch {
      this._libraryItems = [];
    }
    try {
      const frameworks = await api.listEngagementFrameworks(this.engagementId);
      /** @type {Array<import("../api.js").TestCase & {frameworkName: string}>} */
      const cases = [];
      for (const framework of frameworks) {
        const frameworkCases = await api.collectAllPages(api.listTestCases(framework.id));
        for (const testCase of frameworkCases) {
          cases.push({ ...testCase, frameworkName: framework.name });
        }
      }
      this._testCases = cases;
      if (preselectTestCaseId && cases.some((c) => c.id === preselectTestCaseId)) {
        this._originTestCaseId = preselectTestCaseId;
      }
    } catch {
      this._testCases = [];
    }
  }

  /** @param {SubmitEvent} event */
  async _submitAsset(event) {
    event.preventDefault();
    this._error = "";
    this._creatingAsset = true;
    try {
      const asset = await api.createAsset(this.engagementId, {
        name: this._assetName,
        kind: this._assetKind,
        kind_other: this._assetKind === "other" ? this._assetKindOther : undefined,
        test_type: this._assetTestType || undefined,
      });
      this._assets = [...this._assets, asset];
      this._assetId = asset.id;
      this._assetName = "";
      this._assetKindOther = "";
      this._showAssetForm = false;
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._creatingAsset = false;
    }
  }

  /** @param {SubmitEvent} event */
  async _submitFinding(event) {
    event.preventDefault();
    this._error = "";
    this._creating = true;
    try {
      const finding = await api.createFinding(
        this.engagementId,
        {
          asset_id: this._assetId, title: this._title, severity: this._severity, class: this._findingClass,
          origin_test_case_id: this._originTestCaseId || undefined,
        },
        this._libraryItemId || undefined,
      );
      window.location.href = `/finding.html?id=${encodeURIComponent(finding.id)}`;
    } catch (err) {
      this._error = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
      this._creating = false;
    }
  }

  render() {
    if (!this.engagementId) return "";
    return html`
      <div>
        <h3>${this.t("findingCreate.heading")}</h3>
        ${this._error ? html`<p class="peart-setup-error">${this._error}</p>` : ""}
        ${this._showAssetForm ? this._renderAssetForm() : this._renderFindingForm()}
      </div>
    `;
  }

  /** @param {string} value @param {string} label @param {string} selectedValue */
  _renderEnumOption(value, label, selectedValue) {
    return html`<option value=${value} ?selected=${value === selectedValue}>${label}</option>`;
  }

  /** @param {import("../api.js").LibraryItem} item @param {string} selectedId */
  _renderLibraryItemOption(item, selectedId) {
    return html`<option value=${item.id} ?selected=${item.id === selectedId}>${item.title}</option>`;
  }

  /** @param {import("../api.js").TestCase & {frameworkName: string}} testCase @param {string} selectedId */
  _renderTestCaseOption(testCase, selectedId) {
    return html`
      <option value=${testCase.id} ?selected=${testCase.id === selectedId}>
        ${testCase.frameworkName} — ${testCase.code} — ${testCase.title}
      </option>
    `;
  }

  _renderAssetForm() {
    const kinds = assetKindLabels();
    const testTypes = testTypeLabels();
    return html`
      <form @submit=${this._submitAsset}>
        <h4>${this.t("findingCreate.newAssetHeading")}</h4>
        <div class="peart-field">
          <label for="asset-name">${this.t("findingCreate.assetNameLabel")}</label>
          <input
            id="asset-name" name="name" type="text" required
            .value=${this._assetName}
            @input=${(/** @type {InputEvent} */ e) => { this._assetName = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="asset-kind">${this.t("findingCreate.assetKindLabel")}</label>
          <select
            id="asset-kind" name="kind"
            @change=${(/** @type {Event} */ e) => {
              this._assetKind = /** @type {HTMLSelectElement} */ (e.target).value;
            }}
          >
            ${Object.entries(kinds).map(([value, label]) => this._renderEnumOption(value, label, this._assetKind))}
          </select>
        </div>
        ${this._assetKind === "other"
          ? html`
              <div class="peart-field">
                <label for="asset-kind-other">${this.t("findingCreate.assetKindOtherLabel")}</label>
                <input
                  id="asset-kind-other" name="kind_other" type="text" required
                  .value=${this._assetKindOther}
                  @input=${(/** @type {InputEvent} */ e) => {
                    this._assetKindOther = /** @type {HTMLInputElement} */ (e.target).value;
                  }}
                >
              </div>
            `
          : ""}
        <div class="peart-field">
          <label for="asset-test-type">${this.t("field.testType")}</label>
          <select
            id="asset-test-type" name="test_type"
            @change=${(/** @type {Event} */ e) => {
              this._assetTestType = /** @type {HTMLSelectElement} */ (e.target).value;
            }}
          >
            <option value="" ?selected=${this._assetTestType === ""}>${this.t("common.allMasculine")}</option>
            ${Object.entries(testTypes).map(
              ([value, label]) => this._renderEnumOption(value, label, this._assetTestType),
            )}
          </select>
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creatingAsset}>
          ${this.t("findingCreate.createAssetButton")}
        </button>
        ${this._assets.length > 0
          ? html`
              <button
                class="peart-button peart-button--secondary" type="button"
                @click=${() => { this._showAssetForm = false; }}
              >
                ${this.t("common.dismiss")}
              </button>
            `
          : ""}
      </form>
    `;
  }

  _renderFindingForm() {
    const severities = severityLabels();
    const classes = classLabels();
    return html`
      <form @submit=${this._submitFinding}>
        <div class="peart-field">
          <label for="finding-asset">${this.t("field.assetId")}</label>
          <select
            id="finding-asset" name="asset_id" required
            @change=${(/** @type {Event} */ e) => { this._assetId = /** @type {HTMLSelectElement} */ (e.target).value; }}
          >
            ${this._assets.map(
              (a) => html`<option value=${a.id} ?selected=${a.id === this._assetId}>${a.name}</option>`,
            )}
          </select>
          <button
            class="peart-button peart-button--secondary" type="button"
            @click=${() => { this._showAssetForm = true; }}
          >
            ${this.t("findingCreate.newAssetButton")}
          </button>
        </div>
        <div class="peart-field">
          <label for="finding-title">${this.t("field.title")}</label>
          <input
            id="finding-title" name="title" type="text" required
            .value=${this._title}
            @input=${(/** @type {InputEvent} */ e) => { this._title = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="finding-severity">${this.t("field.severity")}</label>
          <select
            id="finding-severity" name="severity"
            @change=${(/** @type {Event} */ e) => {
              this._severity = /** @type {HTMLSelectElement} */ (e.target).value;
            }}
          >
            ${Object.entries(severities).map(([value, label]) => this._renderEnumOption(value, label, this._severity))}
          </select>
        </div>
        <div class="peart-field">
          <label for="finding-class">${this.t("field.class")}</label>
          <select
            id="finding-class" name="class"
            @change=${(/** @type {Event} */ e) => {
              this._findingClass = /** @type {HTMLSelectElement} */ (e.target).value;
            }}
          >
            ${Object.entries(classes).map(
              ([value, label]) => this._renderEnumOption(value, label, this._findingClass),
            )}
          </select>
        </div>
        <div class="peart-field">
          <label for="finding-library-item">${this.t("findingCreate.libraryItemLabel")}</label>
          <select
            id="finding-library-item" name="library_item_id"
            @change=${(/** @type {Event} */ e) => {
              this._libraryItemId = /** @type {HTMLSelectElement} */ (e.target).value;
            }}
          >
            <option value="" ?selected=${this._libraryItemId === ""}>${this.t("findingCreate.noLibraryItem")}</option>
            ${this._libraryItems.map((item) => this._renderLibraryItemOption(item, this._libraryItemId))}
          </select>
        </div>
        ${this._testCases.length > 0
          ? html`
              <div class="peart-field">
                <label for="finding-origin-test-case">${this.t("findingCreate.originTestCaseLabel")}</label>
                <select
                  id="finding-origin-test-case" name="origin_test_case_id"
                  @change=${(/** @type {Event} */ e) => {
                    this._originTestCaseId = /** @type {HTMLSelectElement} */ (e.target).value;
                  }}
                >
                  <option value="" ?selected=${this._originTestCaseId === ""}>
                    ${this.t("findingCreate.noOriginTestCase")}
                  </option>
                  ${this._testCases.map((c) => this._renderTestCaseOption(c, this._originTestCaseId))}
                </select>
              </div>
            `
          : ""}
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
          ${this.t("findingCreate.createButton")}
        </button>
      </form>
    `;
  }
}
customElements.define("peart-finding-create", PeartFindingCreate);
