// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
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
 */
export class PeartInstallationSettings extends BaseElement {
  static properties = {
    _settings: { state: true },
    _status: { state: true },
    _coverBust: { state: true },
    _coverError: { state: true },
    _headerBust: { state: true },
    _headerError: { state: true },
    _positionSaving: { state: true },
    _positionError: { state: true },
  };

  constructor() {
    super();
    /** @type {import("../api.js").InstallationSettings | null} */
    this._settings = null;
    this._status = "loading";
    this._coverBust = 0;
    this._coverError = "";
    this._headerBust = 0;
    this._headerError = "";
    this._positionSaving = false;
    this._positionError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    await this._load();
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

    this._coverError = "";
    try {
      this._settings = await api.uploadCoverImage(file);
      this._coverBust += 1;
    } catch (err) {
      this._coverError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
  }

  async _removeCover() {
    this._coverError = "";
    try {
      await api.deleteCoverImage();
      this._coverBust += 1;
      await this._load();
    } catch (err) {
      this._coverError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
  }

  /** @param {Event} event */
  async _uploadHeader(event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    this._headerError = "";
    try {
      this._settings = await api.uploadHeaderImage(file);
      this._headerBust += 1;
    } catch (err) {
      this._headerError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
  }

  async _removeHeader() {
    this._headerError = "";
    try {
      await api.deleteHeaderImage();
      this._headerBust += 1;
      await this._load();
    } catch (err) {
      this._headerError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
  }

  /** @param {Event} event */
  async _changePosition(event) {
    const position = /** @type {"left"|"right"} */ (/** @type {HTMLSelectElement} */ (event.target).value);
    this._positionError = "";
    this._positionSaving = true;
    try {
      this._settings = await api.setHeaderImagePosition(position);
    } catch (err) {
      this._positionError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._positionSaving = false;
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
      <h2>${this.t("installationSettings.heading")}</h2>

      <div class="peart-report-images-row">
        <div class="peart-report-image-block">
          <h3>${this.t("installationSettings.coverImageHeading")}</h3>
          <p>${this.t("installationSettings.coverImageHint")}</p>
          ${this._coverError ? html`<p class="peart-setup-error">${this._coverError}</p>` : ""}
          <div class="installation-settings-image">
            ${s.has_cover_image
              ? html`<img class="installation-settings-preview" src="${api.coverImageURL()}?v=${this._coverBust}" alt="">`
              : ""}
            <input id="cover-image-upload" type="file" accept="image/*" hidden @change=${this._uploadCover}>
            <label class="peart-button peart-button--secondary" for="cover-image-upload">
              ${this.t("installationSettings.uploadButton")}
            </label>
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
          <h3>${this.t("installationSettings.headerImageHeading")}</h3>
          <p>${this.t("installationSettings.headerImageHint")}</p>
          ${this._headerError ? html`<p class="peart-setup-error">${this._headerError}</p>` : ""}
          <div class="installation-settings-image">
            ${s.has_header_image
              ? html`<img class="installation-settings-preview" src="${api.headerImageURL()}?v=${this._headerBust}" alt="">`
              : ""}
            <input id="header-image-upload" type="file" accept="image/*" hidden @change=${this._uploadHeader}>
            <label class="peart-button peart-button--secondary" for="header-image-upload">
              ${this.t("installationSettings.uploadButton")}
            </label>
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
          ${this._positionError ? html`<p class="peart-setup-error">${this._positionError}</p>` : ""}
        </div>
      </div>
    `;
  }
}
customElements.define("peart-installation-settings", PeartInstallationSettings);
