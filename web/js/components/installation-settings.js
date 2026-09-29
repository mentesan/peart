// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { DEFAULT_TEXTAREA_SIZE_CLASS, applyRememberedHeights, rememberHeightOnResize } from "../textarea-size.js";
import "./list-state.js";

/**
 * PeartInstallationSettings is Part C1's own admin-only page: the consultancy's own report
 * branding, installation-wide (internal/store/installation.go, migrations/0013) -- a cover image
 * shown on every report's cover page unless an engagement overrides it (a later task), a header
 * image shown on every following page, and which side that header image sits on. Upload/remove for
 * each image mirrors profile.js's own self-service avatar section exactly (same ingest pipeline,
 * same cache-busting query parameter forcing the browser to refetch a same-URL image after a
 * change), the only real difference being that here there are two independent images instead of
 * one, and a position picker with no equivalent in that file.
 *
 * Reached from PeartNav's own new "Configurações" item, shown only for an admin session -- the
 * exact same admin-probe-and-hide reasoning that element's own doc comment already gives for
 * "Usuários" (web/users.html): GET /installation-settings itself is Authenticated(), not
 * AdminOnly(), so a pentester who navigates here directly still sees the current branding read-only,
 * this element's own upload/remove/position controls simply produce a 403 Problem on click rather
 * than reaching a route that would refuse them.
 *
 * Task 2b adds a "Padrões de narrativa do relatório" section: the nine installation-wide fallback
 * fields task 2a gave the report resolver, editable here through PUT .../report-defaults (a route of
 * its own, same as the images above -- header_image_position is the only field the plain PATCH ever
 * touches). Labels are field.reportOpeningTitle and its eight siblings, the same keys
 * engagement-detail.js's own narrative-fields form already uses for the engagement-side counterpart
 * of each field, so the same field is never worded two different ways depending which screen edits
 * it; only the section heading, hint and save button are new keys. Task SETTINGS-RESTYLE-1 makes it
 * a plain, always-open section rather than the collapsed <details> it started as: the screen has
 * room to spare, and collapsing it by default only cost an extra click to reach content every visit
 * here actually wants.
 *
 * Task SETTINGS-RESTYLE-1 also frames the whole screen in the same .peart-card/.peart-card-head/
 * .peart-card-body shape the dashboard's own Achados/Execução/Relatórios cards already use, inside a
 * readable max-width column -- .app-content itself has no width cap, and this screen's own narrow,
 * form-shaped content (unlike Frameworks/Metodologias's own full-width tables) floated top-left
 * against a large empty ground without one. Two cards, not one: branding (installationSettings.heading,
 * repurposed as this card's own title now that the page no longer repeats it as a bare <h2> the
 * topbar's own title already carries) and narrative defaults, each its own section rather than one
 * undifferentiated block.
 *
 * Task TOAST-1's own end-to-end proof of the shared toast singleton (web/js/components/toaster.js):
 * a successful narrative-defaults save now calls this.notify(...) instead of the inline "Saved."
 * paragraph the form used to render next to its own submit button -- one shared, accessible signal
 * in place of a page-local one, not a second copy of it. The narrative form's own error still uses
 * formError (this._narrativeError): a submit failure is exactly the case docs/security.md's own
 * error-recovery guidance already covers -- the caller is still looking at the form, mid-edit, and
 * needs the message right there to fix it, not floating in a corner of the screen.
 *
 * Task TOAST-2 extends the same rule to the image and position controls above the narrative form:
 * none of the three (upload, remove, change position) is a <form> submit, so both directions move
 * to the toast now -- success, previously silent, and failure, previously an inline paragraph next
 * to each control. this._coverError/_headerError/_positionError are gone; nothing here needs them
 * once the toast carries both outcomes.
 */
export class PeartInstallationSettings extends BaseElement {
  static properties = {
    _settings: { state: true },
    _status: { state: true },
    _coverBust: { state: true },
    _headerBust: { state: true },
    _positionSaving: { state: true },
    _narrativeSaving: { state: true },
    _narrativeError: { state: true },
  };

  constructor() {
    super();
    /** @type {import("../api.js").InstallationSettings | null} */
    this._settings = null;
    this._status = "loading";
    this._coverBust = 0;
    this._headerBust = 0;
    this._positionSaving = false;
    this._narrativeSaving = false;
    this._narrativeError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    await this._load();
  }

  /** Task SIZE-MEM-2's own applyRememberedHeights (web/js/textarea-size.js): this page has no
   * per-row or per-draft id to key by (it edits one singleton row, installation_settings), so
   * "settings-narrative:<field>" alone is the whole key. Idempotent per element/key pair, so calling
   * it on every render is cheap. Task SETTINGS-RESTYLE-1 makes the narrative section a plain,
   * always-open one (it used to be a collapsed <details>) -- the nine textareas were already in the
   * DOM even collapsed, so this needed no change of its own, but they are now visible from the very
   * first render too, not only once a pentester expanded the section by hand. */
  updated() {
    applyRememberedHeights(this);
  }

  async _load() {
    this._status = "loading";
    try {
      this._settings = await api.getInstallationSettings();
      this._status = "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {Event} event */
  async _uploadCover(event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    try {
      this._settings = await api.uploadCoverImage(file);
      this._coverBust += 1;
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  async _removeCover() {
    try {
      await api.deleteCoverImage();
      this._coverBust += 1;
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {Event} event */
  async _uploadHeader(event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    try {
      this._settings = await api.uploadHeaderImage(file);
      this._headerBust += 1;
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  async _removeHeader() {
    try {
      await api.deleteHeaderImage();
      this._headerBust += 1;
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {Event} event */
  async _changePosition(event) {
    const position = /** @type {"left"|"right"} */ (/** @type {HTMLSelectElement} */ (event.target).value);
    this._positionSaving = true;
    try {
      this._settings = await api.setHeaderImagePosition(position);
      this.notify(this.t("common.updatedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    } finally {
      this._positionSaving = false;
    }
  }

  /** @param {SubmitEvent} event */
  async _saveNarrativeDefaults(event) {
    event.preventDefault();
    const form = /** @type {HTMLFormElement} */ (event.target);
    const data = new FormData(form);
    this._narrativeError = "";
    this._narrativeSaving = true;
    try {
      this._settings = await api.setReportNarrativeDefaults({
        default_report_opening_title: /** @type {string} */ (data.get("default_report_opening_title") ?? ""),
        default_report_opening_text: /** @type {string} */ (data.get("default_report_opening_text") ?? ""),
        default_confidentiality_text: /** @type {string} */ (data.get("default_confidentiality_text") ?? ""),
        default_scope_limitations_text: /** @type {string} */ (data.get("default_scope_limitations_text") ?? ""),
        default_test_type_notes: /** @type {string} */ (data.get("default_test_type_notes") ?? ""),
        default_objective_text: /** @type {string} */ (data.get("default_objective_text") ?? ""),
        default_legal_notes_text: /** @type {string} */ (data.get("default_legal_notes_text") ?? ""),
        default_contact_info_text: /** @type {string} */ (data.get("default_contact_info_text") ?? ""),
        default_conclusion_text: /** @type {string} */ (data.get("default_conclusion_text") ?? ""),
      });
      this.notify(this.t("installationSettings.narrativeDefaultsSavedToast"));
    } catch (err) {
      this._narrativeError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._narrativeSaving = false;
    }
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("installationSettings.loading")}></peart-list-state>`;
    }
    if (this._status === "error" || !this._settings) {
      return html`<peart-list-state
        state="error" message=${this.t("installationSettings.loadError")}
        @peart-retry=${this._load}
      ></peart-list-state>`;
    }

    const s = this._settings;
    return html`
      <div class="installation-settings-page">
        <section class="peart-card">
          <div class="peart-card-head">
            <h3>${this.t("installationSettings.heading")}</h3>
          </div>
          <div class="peart-card-body">
            <div class="peart-report-images-row">
              <div class="peart-report-image-block">
                <h4>${this.t("installationSettings.coverImageHeading")}</h4>
                <p>${this.t("installationSettings.coverImageHint")}</p>
                <div class="installation-settings-image">
                  ${s.has_cover_image
                    ? html`<img class="installation-settings-preview" src="${api.coverImageURL()}?v=${this._coverBust}" alt="">`
                    : ""}
                  <input id="cover-image-upload" type="file" accept="image/*" hidden @change=${this._uploadCover}>
                  <button type="button" class="peart-button peart-button--secondary"
                    @click=${() => this.querySelector("#cover-image-upload")?.click()}>
                    ${this.t("installationSettings.uploadButton")}
                  </button>
                  ${s.has_cover_image
                    ? html`
                        <button class="peart-button peart-button--secondary" type="button" @click=${this._removeCover}>
                          ${this.t("installationSettings.removeButton")}
                        </button>
                      `
                    : ""}
                </div>
              </div>

              <div class="peart-report-image-block">
                <h4>${this.t("installationSettings.headerImageHeading")}</h4>
                <p>${this.t("installationSettings.headerImageHint")}</p>
                <div class="installation-settings-image">
                  ${s.has_header_image
                    ? html`<img class="installation-settings-preview" src="${api.headerImageURL()}?v=${this._headerBust}" alt="">`
                    : ""}
                  <input id="header-image-upload" type="file" accept="image/*" hidden @change=${this._uploadHeader}>
                  <button type="button" class="peart-button peart-button--secondary"
                    @click=${() => this.querySelector("#header-image-upload")?.click()}>
                    ${this.t("installationSettings.uploadButton")}
                  </button>
                  ${s.has_header_image
                    ? html`
                        <button class="peart-button peart-button--secondary" type="button" @click=${this._removeHeader}>
                          ${this.t("installationSettings.removeButton")}
                        </button>
                      `
                    : ""}
                </div>
              </div>

              <div class="peart-field">
                <label for="header-image-position">${this.t("installationSettings.headerPositionLabel")}</label>
                <select id="header-image-position" ?disabled=${this._positionSaving} @change=${this._changePosition}>
                  <option value="left" ?selected=${s.header_image_position === "left"}>${this.t("installationSettings.positionLeft")}</option>
                  <option value="right" ?selected=${s.header_image_position === "right"}>${this.t("installationSettings.positionRight")}</option>
                </select>
              </div>
            </div>
          </div>
        </section>

        <section class="peart-card">
          <div class="peart-card-head">
            <h3>${this.t("installationSettings.narrativeDefaultsHeading")}</h3>
          </div>
          <div class="peart-card-body">
            <p>${this.t("installationSettings.narrativeDefaultsHint")}</p>
            <form @submit=${this._saveNarrativeDefaults}>
              ${this.formError(this._narrativeError)}
              <div class="peart-form-section peart-narrative-fields-flex">
                <div class="peart-narrative-col">
                  <div class="peart-field">
                    <label for="default-report-opening-title">${this.t("field.reportOpeningTitle")}</label>
                    <input
                      id="default-report-opening-title" name="default_report_opening_title" type="text"
                      .value=${s.default_report_opening_title}
                    >
                  </div>
                  <div class="peart-field">
                    <label for="default-report-opening-text">${this.t("field.reportOpeningText")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:report_opening_text"
                      id="default-report-opening-text" name="default_report_opening_text"
                      .value=${s.default_report_opening_text}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:report_opening_text")}
                    ></textarea>
                  </div>
                  <div class="peart-field">
                    <label for="default-confidentiality-text">${this.t("field.confidentialityText")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:confidentiality_text"
                      id="default-confidentiality-text" name="default_confidentiality_text"
                      .value=${s.default_confidentiality_text}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:confidentiality_text")}
                    ></textarea>
                  </div>
                  <div class="peart-field">
                    <label for="default-scope-limitations-text">${this.t("field.scopeLimitationsText")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:scope_limitations_text"
                      id="default-scope-limitations-text" name="default_scope_limitations_text"
                      .value=${s.default_scope_limitations_text}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:scope_limitations_text")}
                    ></textarea>
                  </div>
                  <div class="peart-field">
                    <label for="default-test-type-notes">${this.t("field.testTypeNotes")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:test_type_notes"
                      id="default-test-type-notes" name="default_test_type_notes"
                      .value=${s.default_test_type_notes}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:test_type_notes")}
                    ></textarea>
                  </div>
                </div>
                <div class="peart-narrative-col">
                  <div class="peart-field">
                    <label for="default-objective-text">${this.t("field.objectiveText")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:objective_text"
                      id="default-objective-text" name="default_objective_text"
                      .value=${s.default_objective_text}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:objective_text")}
                    ></textarea>
                  </div>
                  <div class="peart-field">
                    <label for="default-legal-notes-text">${this.t("field.legalNotesText")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:legal_notes_text"
                      id="default-legal-notes-text" name="default_legal_notes_text"
                      .value=${s.default_legal_notes_text}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:legal_notes_text")}
                    ></textarea>
                  </div>
                  <div class="peart-field">
                    <label for="default-contact-info-text">${this.t("field.contactInfoText")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:contact_info_text"
                      id="default-contact-info-text" name="default_contact_info_text"
                      .value=${s.default_contact_info_text}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:contact_info_text")}
                    ></textarea>
                  </div>
                  <div class="peart-field">
                    <label for="default-conclusion-text">${this.t("field.conclusionText")}</label>
                    <textarea
                      class=${DEFAULT_TEXTAREA_SIZE_CLASS}
                      data-size-key="settings-narrative:conclusion_text"
                      id="default-conclusion-text" name="default_conclusion_text"
                      .value=${s.default_conclusion_text}
                      @mouseup=${(/** @type {MouseEvent} */ e) => rememberHeightOnResize(e, "settings-narrative:conclusion_text")}
                    ></textarea>
                  </div>
                </div>
              </div>
              <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._narrativeSaving}>
                ${this.t("installationSettings.narrativeDefaultsSaveButton")}
              </button>
            </form>
          </div>
        </section>
      </div>
    `;
  }
}
customElements.define("peart-installation-settings", PeartInstallationSettings);
