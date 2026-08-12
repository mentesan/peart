// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/**
 * PeartFrameworkList is task 11.3's own catalogue half: GET /frameworks and POST /frameworks/import
 * (framework adopted through a real route stays immutable, task 9.15) have existed, tested, since
 * Fase 9, but nothing anywhere called either from the interface. This lists the installation's own
 * catalogue and, for an admin session, imports a new one from a file. Linking a framework to a
 * specific engagement is PeartEngagementPanel's own job (task 11.3's other half); this element only
 * ever shows the installation-wide list a caller picks from there.
 *
 * Task 12.2 adds the bundled-catalogue section: catalogs/ ships a hand-written baseline plus
 * derived OWASP WSTG and ASVS catalogues (docs/framework-format.md sections 7-8), embedded into the
 * binary itself, but the file upload form above is the only way this page ever reached
 * POST /frameworks/import -- a real installation, running from the distroless image the Dockerfile
 * builds, has no shell and no copy of catalogs/ to read one of those files back out of before it
 * could upload it. GET/POST /frameworks/bundled read the same embedded files server-side, so
 * importing one is a single click, no file to find first.
 *
 * Task 14.5 adds consulting a framework's own test cases: GET /frameworks/{id}/test-cases existed,
 * tested, since the same task that built listFrameworksHandler, with nothing anywhere calling it.
 * Each row expands in place -- the same Set<string>-of-expanded-ids, lazy-fetch-and-cache shape
 * findings-list.js's own expand/collapse (task 13.2) already uses, reused here rather than a fourth
 * variant of the same gesture.
 *
 * Task 14.6 removes this element's own `<h2>` heading: `web/methodologies.html` now shows the same
 * text condensed into the page's own header, alongside "PEART".
 *
 * Task 14.7 adds editing and deriving: `PATCH /frameworks/{id}` and `POST /frameworks/{id}/derive`
 * both existed at the store layer, tested, with no route reaching either before this task.
 * docs/framework-format.md section 4 governs both: a framework "pode ser corrigido... à vontade"
 * (the inline Edit row, `_editingId`, the same shape client-list.js already uses) only while
 * `is_adopted` is false -- the button itself is hidden once adopted, the server's own refusal is
 * what actually matters. "Customização é derivação": Derive is offered on every row regardless of
 * `is_adopted` (deriving reads the source, never writes to it) and always asks for a brand new
 * family, version and locale, since `idx_framework_identity` requires all three to be unique.
 */
export class PeartFrameworkList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _isAdmin: { state: true },
    _importing: { state: true },
    _importError: { state: true },
    _bundled: { state: true },
    _bundledError: { state: true },
    _importingBundledKey: { state: true },
    _expandedIds: { state: true },
    _testCasesByFramework: { state: true },
    _testCasesLoadingIds: { state: true },
    _testCasesErrors: { state: true },
    _editingId: { state: true },
    _editName: { state: true },
    _editDescription: { state: true },
    _editSaving: { state: true },
    _editError: { state: true },
    _derivingId: { state: true },
    _deriveName: { state: true },
    _deriveFamily: { state: true },
    _deriveVersion: { state: true },
    _deriveLocale: { state: true },
    _deriveSaving: { state: true },
    _deriveError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Framework>} */
    this._items = [];
    this._isAdmin = false;
    this._importing = false;
    this._importError = "";
    /** @type {Array<import("../api.js").BundledCatalogue>} */
    this._bundled = [];
    this._bundledError = "";
    this._importingBundledKey = "";
    /** @type {Set<string>} */
    this._expandedIds = new Set();
    /** @type {Map<string, import("../api.js").TestCase[]>} */
    this._testCasesByFramework = new Map();
    /** @type {Set<string>} */
    this._testCasesLoadingIds = new Set();
    /** @type {Map<string, string>} */
    this._testCasesErrors = new Map();
    this._editingId = "";
    this._editName = "";
    this._editDescription = "";
    this._editSaving = false;
    this._editError = "";
    this._derivingId = "";
    this._deriveName = "";
    this._deriveFamily = "";
    this._deriveVersion = "";
    this._deriveLocale = "en";
    this._deriveSaving = false;
    this._deriveError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
      if (this._isAdmin) {
        this._bundled = await api.listBundledCatalogues();
      }
    } catch {
      // No session at all: PeartHeaderIdentity's own guard is what redirects to /login.html. A
      // failed GET /frameworks/bundled just leaves the bundled section empty; the file upload form
      // below still works on its own.
    }
    this._load();
  }

  /** @param {import("../api.js").BundledCatalogue} c @returns {string} */
  _bundledKey(c) {
    return `${c.family}|${c.version}|${c.locale}`;
  }

  /** @param {import("../api.js").BundledCatalogue} c */
  async _importBundled(c) {
    this._bundledError = "";
    this._importingBundledKey = this._bundledKey(c);
    try {
      await api.importBundledCatalogue({ family: c.family, version: c.version, locale: c.locale });
      await this._load();
    } catch (err) {
      this._bundledError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._importingBundledKey = "";
    }
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listFrameworks());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {SubmitEvent} event */
  async _submitImport(event) {
    event.preventDefault();
    this._importError = "";
    const form = /** @type {HTMLFormElement} */ (event.target);
    const fileInput = /** @type {HTMLInputElement} */ (form.elements.namedItem("catalogue"));
    const file = fileInput.files?.[0];
    if (!file) return;
    this._importing = true;
    try {
      const text = await file.text();
      await api.importFramework(text);
      form.reset();
      await this._load();
    } catch (err) {
      this._importError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._importing = false;
    }
  }

  /** @param {string} frameworkId */
  async _toggleTestCases(frameworkId) {
    if (this._expandedIds.has(frameworkId)) {
      this._expandedIds = new Set([...this._expandedIds].filter((id) => id !== frameworkId));
      return;
    }
    this._expandedIds = new Set([...this._expandedIds, frameworkId]);
    if (this._testCasesByFramework.has(frameworkId)) return;

    this._testCasesLoadingIds = new Set([...this._testCasesLoadingIds, frameworkId]);
    try {
      const cases = await api.collectAllPages(api.listTestCases(frameworkId));
      this._testCasesByFramework = new Map(this._testCasesByFramework).set(frameworkId, cases);
    } catch (err) {
      const message = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
      this._testCasesErrors = new Map(this._testCasesErrors).set(frameworkId, message);
    } finally {
      this._testCasesLoadingIds = new Set([...this._testCasesLoadingIds].filter((id) => id !== frameworkId));
    }
  }

  /** @param {import("../api.js").Framework} f */
  _startEdit(f) {
    this._derivingId = "";
    this._editingId = f.id;
    this._editName = f.name;
    this._editDescription = f.description ?? "";
    this._editError = "";
  }

  _cancelEdit() {
    this._editingId = "";
  }

  /** @param {SubmitEvent} event @param {string} frameworkId */
  async _submitEdit(event, frameworkId) {
    event.preventDefault();
    this._editError = "";
    this._editSaving = true;
    try {
      await api.updateFramework(frameworkId, { name: this._editName, description: this._editDescription });
      this._editingId = "";
      await this._load();
    } catch (err) {
      this._editError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._editSaving = false;
    }
  }

  /** @param {import("../api.js").Framework} f */
  _startDerive(f) {
    this._editingId = "";
    this._derivingId = f.id;
    this._deriveName = `${f.name} (${this.t("methodologies.deriveCopySuffix")})`;
    this._deriveFamily = "";
    this._deriveVersion = f.version;
    this._deriveLocale = f.locale;
    this._deriveError = "";
  }

  _cancelDerive() {
    this._derivingId = "";
  }

  /** @param {SubmitEvent} event @param {string} frameworkId */
  async _submitDerive(event, frameworkId) {
    event.preventDefault();
    this._deriveError = "";
    this._deriveSaving = true;
    try {
      await api.deriveFramework(frameworkId, {
        name: this._deriveName, family: this._deriveFamily,
        version: this._deriveVersion, locale: this._deriveLocale,
      });
      this._derivingId = "";
      await this._load();
    } catch (err) {
      this._deriveError = err instanceof api.ApiError ? err.detail || err.title : this.t("common.unexpectedFailure");
    } finally {
      this._deriveSaving = false;
    }
  }

  render() {
    return html`
      ${this._isAdmin && this._bundled.length > 0 ? this._renderBundled() : ""}
      ${this._isAdmin ? this._renderImportForm() : ""}
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("methodologies.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("methodologies.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("methodologies.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderBundled() {
    return html`
      <h3>${this.t("methodologies.bundledHeading")}</h3>
      <p>${this.t("methodologies.bundledIntro")}</p>
      ${this._bundledError ? html`<p class="peart-setup-error">${this._bundledError}</p>` : ""}
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("methodologies.nameLabel")}</th>
            <th>${this.t("methodologies.versionLabel")}</th>
            <th>${this.t("methodologies.licenseLabel")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._bundled.map(
            (c) => html`
              <tr>
                <td>${c.name}</td>
                <td>${c.version}</td>
                <td>${c.license || "—"}</td>
                <td>
                  <button
                    class="peart-button peart-button--secondary" type="button"
                    ?disabled=${this._importingBundledKey === this._bundledKey(c)}
                    @click=${() => this._importBundled(c)}
                  >
                    ${this.t("methodologies.importBundledButton")}
                  </button>
                </td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }

  _renderImportForm() {
    return html`
      <form @submit=${this._submitImport}>
        <h3>${this.t("methodologies.importHeading")}</h3>
        ${this._importError ? html`<p class="peart-setup-error">${this._importError}</p>` : ""}
        <div class="peart-field">
          <label for="framework-file">${this.t("methodologies.fileLabel")}</label>
          <input id="framework-file" name="catalogue" type="file" accept=".yaml,.yml" required>
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._importing}>
          ${this.t("methodologies.importButton")}
        </button>
      </form>
    `;
  }

  _renderTable() {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th></th>
            <th>${this.t("methodologies.nameLabel")}</th>
            <th>${this.t("methodologies.versionLabel")}</th>
            <th>${this.t("methodologies.testCaseCountLabel")}</th>
            ${this._isAdmin ? html`<th></th>` : ""}
          </tr>
        </thead>
        <tbody>
          ${this._items.map((f) => this._renderFrameworkRows(f))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderFrameworkRows(f) {
    return html`
      <tr>
        <td>
          <button
            class="peart-button peart-button--secondary" type="button"
            aria-expanded=${this._expandedIds.has(f.id)}
            @click=${() => this._toggleTestCases(f.id)}
          >
            ${this._expandedIds.has(f.id)
              ? this.t("methodologies.collapseButton")
              : this.t("methodologies.expandButton")}
          </button>
        </td>
        <td>${f.name}</td>
        <td>${f.version}</td>
        <td>${f.test_case_count}</td>
        ${this._isAdmin
          ? html`
              <td>
                ${!f.is_adopted
                  ? html`
                      <button
                        class="peart-button peart-button--secondary" type="button"
                        @click=${() => this._startEdit(f)}
                      >
                        ${this.t("common.edit")}
                      </button>
                    `
                  : ""}
                <button
                  class="peart-button peart-button--secondary" type="button"
                  @click=${() => this._startDerive(f)}
                >
                  ${this.t("methodologies.deriveButton")}
                </button>
              </td>
            `
          : ""}
      </tr>
      ${this._expandedIds.has(f.id) ? this._renderTestCasesRow(f.id) : ""}
      ${this._editingId === f.id ? this._renderEditRow(f) : ""}
      ${this._derivingId === f.id ? this._renderDeriveRow(f) : ""}
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderEditRow(f) {
    const colspan = this._isAdmin ? 5 : 4;
    return html`
      <tr class="peart-framework-edit-row">
        <td colspan=${colspan}>
          <form @submit=${(/** @type {SubmitEvent} */ e) => this._submitEdit(e, f.id)}>
            ${this._editError ? html`<p class="peart-setup-error">${this._editError}</p>` : ""}
            <div class="peart-field">
              <label for="framework-edit-name">${this.t("methodologies.nameLabel")}</label>
              <input
                id="framework-edit-name" name="name" type="text" required
                .value=${this._editName}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._editName = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <div class="peart-field">
              <label for="framework-edit-description">${this.t("field.description")}</label>
              <input
                id="framework-edit-description" name="description" type="text"
                .value=${this._editDescription}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._editDescription = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._editSaving}>
              ${this.t("common.save")}
            </button>
            <button class="peart-button peart-button--secondary" type="button" @click=${this._cancelEdit}>
              ${this.t("common.dismiss")}
            </button>
          </form>
        </td>
      </tr>
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderDeriveRow(f) {
    const colspan = this._isAdmin ? 5 : 4;
    return html`
      <tr class="peart-framework-derive-row">
        <td colspan=${colspan}>
          <form @submit=${(/** @type {SubmitEvent} */ e) => this._submitDerive(e, f.id)}>
            <p>${this.t("methodologies.deriveIntro")}</p>
            ${this._deriveError ? html`<p class="peart-setup-error">${this._deriveError}</p>` : ""}
            <div class="peart-field">
              <label for="framework-derive-name">${this.t("methodologies.nameLabel")}</label>
              <input
                id="framework-derive-name" name="name" type="text" required
                .value=${this._deriveName}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._deriveName = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <div class="peart-field">
              <label for="framework-derive-family">${this.t("methodologies.familyLabel")}</label>
              <input
                id="framework-derive-family" name="family" type="text" required
                .value=${this._deriveFamily}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._deriveFamily = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <div class="peart-field">
              <label for="framework-derive-version">${this.t("methodologies.versionLabel")}</label>
              <input
                id="framework-derive-version" name="version" type="text" required
                .value=${this._deriveVersion}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._deriveVersion = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <div class="peart-field">
              <label for="framework-derive-locale">${this.t("methodologies.localeLabel")}</label>
              <input
                id="framework-derive-locale" name="locale" type="text" required
                .value=${this._deriveLocale}
                @input=${(/** @type {InputEvent} */ e) => {
                  this._deriveLocale = /** @type {HTMLInputElement} */ (e.target).value;
                }}
              >
            </div>
            <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._deriveSaving}>
              ${this.t("methodologies.deriveButton")}
            </button>
            <button class="peart-button peart-button--secondary" type="button" @click=${this._cancelDerive}>
              ${this.t("common.dismiss")}
            </button>
          </form>
        </td>
      </tr>
    `;
  }

  /** @param {string} frameworkId */
  _renderTestCasesRow(frameworkId) {
    return html`
      <tr class="peart-framework-test-cases-row">
        <td colspan=${this._isAdmin ? 5 : 4}>
          ${this._testCasesLoadingIds.has(frameworkId)
            ? html`<p>${this.t("methodologies.testCasesLoading")}</p>`
            : this._testCasesErrors.has(frameworkId)
            ? html`<p class="peart-field-error">${this._testCasesErrors.get(frameworkId)}</p>`
            : this._renderTestCasesTable(this._testCasesByFramework.get(frameworkId) ?? [])}
        </td>
      </tr>
    `;
  }

  /** @param {import("../api.js").TestCase[]} cases */
  _renderTestCasesTable(cases) {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("methodologies.testCaseCodeLabel")}</th>
            <th>${this.t("methodologies.testCaseCategoryLabel")}</th>
            <th>${this.t("field.title")}</th>
          </tr>
        </thead>
        <tbody>
          ${cases.map(
            (c) => html`
              <tr>
                <td>${c.code}</td>
                <td>${c.category_name}</td>
                <td>${c.title}</td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }
}
customElements.define("peart-framework-list", PeartFrameworkList);
