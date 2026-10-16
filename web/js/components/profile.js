// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./attribution-record.js";

/**
 * Display name for each locale this installation ships a catalogue for, shown in the locale's own
 * language rather than run through t(): a language picker names each option the way a reader of
 * that language recognizes it, regardless of which catalogue is active right now. Hardcoded rather
 * than fetched from a list-locales endpoint, the same convention every other enum picker in this
 * codebase already follows (web/js/labels.js) -- the two shipped catalogues (locales/en.json,
 * locales/pt-BR.json) change rarely enough that a third one arriving is a code change anyway.
 * @type {Record<string, string>}
 */
const LOCALE_LABELS = {
  en: "English",
  "pt-BR": "Português (Brasil)",
};

/**
 * PeartProfile is task 11.2's own other small piece: POST /auth/password (task 9.17) requires the
 * current password and revokes every other session on success, but nothing anywhere called it from
 * the interface. Reached by clicking the caller's own name in PeartHeaderIdentity -- the header
 * already knows who is signed in, so this element re-fetches GET /auth/session itself rather than
 * have that identity passed to it some other way, the same self-contained-page pattern every other
 * page under web/ already follows (ADR 0014, no client-side router to hand state through instead).
 *
 * Task 14.6 removes this element's own `<h2>` heading: `web/profile.html` now shows the same text
 * condensed into the page's own header, alongside "PEART".
 *
 * The language picker below the password form is this session's own fix for a gap that had existed
 * since migration 0001: user_account.locale defaults to 'en' and no route anywhere -- invite, admin
 * edit, self-service -- had ever set it to anything else, so the pt-BR catalogue, complete and
 * tested, was unreachable by any real account. Changing it reloads the page: web/js/i18n.js's own
 * ensureCatalogLoaded() fetches the catalogue exactly once per page load, so nothing short of a
 * fresh navigation makes the new locale actually render.
 *
 * Task TOAST-2: password change now calls this.notify(...) on success instead of the inline
 * "Password changed." paragraph the form used to render next to its own button -- migrated, not
 * duplicated, the same move TOAST-1 already made for installation-settings' own narrative save.
 * Avatar upload/remove (no <form>, a file input and a plain button) move both directions to the
 * toast: success, previously silent, and failure, previously an inline paragraph. Locale change's
 * own success never toasts -- the page reload it triggers is already the feedback -- but its
 * failure still moves to the toast, the same "sem formulário" rule as the avatar controls.
 */
export class PeartProfile extends BaseElement {
  static properties = {
    _session: { state: true },
    _currentPassword: { state: true },
    _newPassword: { state: true },
    _confirmPassword: { state: true },
    _saving: { state: true },
    _error: { state: true },
    _localeSaving: { state: true },
    _hasAvatar: { state: true },
    _avatarBust: { state: true },
    _attribution: { state: true },
  };

  constructor() {
    super();
    /** @type {import("../api.js").Session | null} */
    this._session = null;
    this._currentPassword = "";
    this._newPassword = "";
    this._confirmPassword = "";
    this._saving = false;
    this._error = "";
    this._localeSaving = false;
    this._hasAvatar = false;
    this._avatarBust = 0;
    /** @type {import("../api.js").FindingAttribution | null} */
    this._attribution = null;
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      this._session = await api.getSession();
    } catch {
      window.location.href = "/login.html";
      return;
    }
    await this._refreshAvatar();
    try {
      this._attribution = await api.ownFindingStats();
    } catch {
      // The record is informational; a page that refused to render its password form because a
      // statistic could not be fetched would be worse than one that renders without it.
      this._attribution = null;
    }
  }

  /** Session carries no has_avatar; the caller's own GET /users/{userId}/avatar is Authenticated(),
   * not AdminOnly(), so probing it directly is cheaper than adding a field to every session. */
  async _refreshAvatar() {
    if (!this._session) return;
    try {
      await api.getUserAvatar(this._session.user_id);
      this._hasAvatar = true;
    } catch {
      this._hasAvatar = false;
    }
  }

  /** @param {Event} event */
  async _uploadAvatar(event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    try {
      await api.uploadOwnAvatar(file);
      this._avatarBust += 1;
      await this._refreshAvatar();
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  async _removeAvatar() {
    try {
      await api.deleteOwnAvatar();
      this._avatarBust += 1;
      await this._refreshAvatar();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {SubmitEvent} event */
  async _submit(event) {
    event.preventDefault();
    this._error = "";
    if (this._newPassword !== this._confirmPassword) {
      this._error = this.t("profile.passwordMismatch");
      return;
    }
    this._saving = true;
    try {
      await api.changePassword({ current_password: this._currentPassword, new_password: this._newPassword });
      this._currentPassword = "";
      this._newPassword = "";
      this._confirmPassword = "";
      this.notify(this.t("profile.passwordChanged"));
    } catch (err) {
      this._error = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._saving = false;
    }
  }

  /** @param {Event} event */
  async _changeLocale(event) {
    const locale = /** @type {HTMLSelectElement} */ (event.target).value;
    this._localeSaving = true;
    try {
      await api.updateLocale(locale);
      window.location.reload();
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
      this._localeSaving = false;
    }
  }

  render() {
    if (!this._session) return html``;
    return html`
      <p>${this._session.display_name} — ${this._session.role}</p>

      <h3>${this.t("attribution.ownHeading")}</h3>
      <p class="peart-attribution-caption">${this.t("attribution.createdByCaption")}</p>
      ${this._attribution
        ? html`<peart-attribution-record .counts=${this._attribution.counts}></peart-attribution-record>`
        : ""}

      <h3>${this.t("profile.avatarHeading")}</h3>
      <div class="profile-avatar">
        ${this._hasAvatar
          ? html`<img
              class="peart-avatar-thumb"
              src="${api.userAvatarURL(this._session.user_id)}?v=${this._avatarBust}"
              alt=""
            >`
          : ""}
        <input id="profile-avatar-upload" type="file" accept="image/*" hidden @change=${this._uploadAvatar}>
        <button type="button" class="peart-button peart-button--secondary"
          @click=${() => this.querySelector("#profile-avatar-upload")?.click()}>
          ${this.t("profile.avatarUploadButton")}
        </button>
        ${this._hasAvatar
          ? html`
              <button class="peart-button peart-button--secondary" type="button" @click=${this._removeAvatar}>
                ${this.t("profile.avatarRemoveButton")}
              </button>
            `
          : ""}
      </div>

      <h3>${this.t("profile.languageHeading")}</h3>
      <div class="peart-field">
        <label for="profile-locale">${this.t("profile.languageLabel")}</label>
        <select id="profile-locale" ?disabled=${this._localeSaving} @change=${this._changeLocale}>
          ${Object.entries(LOCALE_LABELS).map(
            ([locale, label]) => html`<option value=${locale} ?selected=${locale === this._session?.locale}>${label}</option>`,
          )}
        </select>
      </div>

      <h3>${this.t("profile.changePasswordHeading")}</h3>
      ${this.formError(this._error)}
      <form @submit=${this._submit}>
        <div class="peart-field">
          <label for="profile-current-password">${this.t("profile.currentPasswordLabel")}</label>
          <input
            id="profile-current-password" name="current_password" type="password" required autocomplete="current-password"
            .value=${this._currentPassword}
            @input=${(/** @type {InputEvent} */ e) => {
              this._currentPassword = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="profile-new-password">${this.t("profile.newPasswordLabel")}</label>
          <input
            id="profile-new-password" name="new_password" type="password" required autocomplete="new-password"
            .value=${this._newPassword}
            @input=${(/** @type {InputEvent} */ e) => {
              this._newPassword = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="profile-confirm-password">${this.t("profile.confirmPasswordLabel")}</label>
          <input
            id="profile-confirm-password" name="confirm_password" type="password" required autocomplete="new-password"
            .value=${this._confirmPassword}
            @input=${(/** @type {InputEvent} */ e) => {
              this._confirmPassword = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._saving}>
          ${this.t("profile.changePasswordButton")}
        </button>
      </form>
    `;
  }
}
customElements.define("peart-profile", PeartProfile);
