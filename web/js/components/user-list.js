// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./attribution-record.js";
import "./list-state.js";

/**
 * PeartUserList is task 10.2's own "gestão de usuários": GET /users, POST /users,
 * POST /users/{userId}/password-reset and DELETE /users/{userId}/totp all existed, tested, since
 * task 5.12/9.17, but nothing anywhere called any of them from the interface -- an administrator's
 * only way to invite a second account, or hand a locked-out one a way back in, was a direct API
 * call. Every one of those three routes hands back a single-use token and, when the right surface
 * has a public_url configured (task PUBLIC-URL, config.SurfaceConfig.EnrollURL), the real absolute
 * link built from it server-side -- never guessed here from window.location.origin, which cannot
 * know the portal's own address at all, and is not even guaranteed to match the internal surface's
 * own externally reachable one. _setPendingLinkOrToken is where that choice is made: a link when
 * the server sent one, the raw token with an explanatory note when it did not. This element renders
 * whichever one was most recently issued in a single dismissible banner, since only one action ever
 * happens at a time and the token is never retrievable again once that banner is gone.
 *
 * Every route this element calls is AdminOnly() on the server; there is no separate client-side
 * role check before attempting to load, since a pentester session would simply see the load fail
 * (peart-list-state's own error state), the same degrade every other 403 in this codebase gets.
 *
 * Task 11.6 adds per-row avatar upload/removal (PUT/DELETE /users/{userId}/avatar).
 *
 * This screen is internal accounts from end to end, which is what ListAccounts always was. Inviting
 * and administering a client's portal account happen on that client, in client-list.js (task
 * CLIENT-PORTAL-ACCESS-HAS-A-LIFECYCLE): an account that only exists with a client_id belongs on
 * the client, and creating it here while administering it there would have been the same confusion
 * one screen further along.
 *
 * Task 14.3 adds a per-row deactivate button, calling PATCH /users/{id} with is_active: false
 * (existing, tested, since task 5.12). The real protection against locking the installation out by
 * deactivating its last administrator lives on the server (store.DeactivateAccount's own
 * transaction, task 14.3); this element shows the button on every row whose access has not already
 * been withdrawn and surfaces whatever error the server returns rather than trying to predict the
 * answer itself, which would need this element to know the full roster's live active-admin count,
 * information it does not otherwise need to hold.
 *
 * Task THE-ROSTER-SCREEN-ASKS-THE-SAME-QUESTION-THREE-TIMES: this screen reads the roster for three
 * different questions and two of them were asking the wrong column. is_active = 0 has three
 * producers (ADR 0025 measures them: a fresh invite, a lost-device reset, a withdrawal), so only
 * the status dot -- which asks "can this account open a session right now" -- belongs on it. The
 * deactivate button and the attribution note ask "did an administrator withdraw this access", and
 * that is deactivated_at. On is_active the button was missing from exactly the two rows where
 * withdrawal is most urgent, the invite in the wrong inbox and the device that may have been taken,
 * and the note called every new hire deactivated. The store never required is_active to deactivate;
 * only this screen did.
 *
 * Task THE-ROSTER-SCREEN-ASKS-THE-SAME-QUESTION-THREE-TIMES (adendo) names the three states the
 * two columns already describe, in _rowState. Nothing new is read and no action changes: what
 * changes is that "Inactive" stops covering both the person who has not enrolled yet and the person
 * whose access was withdrawn, and that the button issuing the enrolment token stops calling itself
 * "reset password" in the two rows where that is not what redeeming it does.
 *
 * The confirmation arrives with that change and not later: the button now appears on rows carrying
 * a pending invite, and since THE-INVITE-DIES-WITH-THE-WITHDRAWAL a withdrawal cancels that invite,
 * so a stray click costs a re-invitation. Native window.confirm(), the same gate _delete already
 * uses.
 *
 * Task 14.4 adds a per-row delete button (DELETE /users/{id}, new), the same "show it, let the
 * server decide" shape as deactivate: this element does not try to guess whether an account has
 * history (a lead assignment, finding authorship, and the rest) before offering the button, since
 * store.DeleteAccount already refuses cleanly when it does. A native window.confirm() gates the
 * click, the same pattern engagement-detail.js's own _deleteAsset already uses for a destructive
 * action with no undo.
 *
 * Task 14.6 removes this element's own `<h2>` heading: `web/users.html` now shows the same text
 * condensed into the page's own header, alongside "PEART".
 *
 * Task TOAST-2: invite keeps its own inline formError on failure and adds a success toast. Delete
 * and avatar upload/remove (none of them a <form> submit) move both directions to the toast --
 * success, previously silent, and failure, previously _rowActionError (delete) or _avatarError
 * (avatar), both gone now. _rowActionError itself is not removed: _deactivate, not one of this
 * task's named actions, still writes to it, so only _delete stops. Reset-password and reset-totp are
 * deliberately untouched -- both already show the resulting link/token in _renderPendingLink, and a
 * toast on top of that banner would say nothing the banner does not already say more usefully.
 */
/**
 * initials is the roster's own stand-in for an account with no uploaded avatar: at most two letters,
 * from the first and last word of the name as written. aria-hidden where it renders -- the row
 * already carries the full name in the next cell, and "AD" read aloud before "Administradora" is
 * noise, not information.
 * @param {string} name
 * @returns {string}
 */
function initials(name) {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "";
  const letters = words.length === 1 ? [words[0][0]] : [words[0][0], words[words.length - 1][0]];
  return letters.join("").toUpperCase();
}

export class PeartUserList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _email: { state: true },
    _displayName: { state: true },
    _role: { state: true },
    _inviting: { state: true },
    _inviteError: { state: true },
    _pendingLink: { state: true },
    _copied: { state: true },
    _avatarBust: { state: true },
    _rowActionError: { state: true },
    _attribution: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").User>} */
    this._items = [];
    this._email = "";
    this._displayName = "";
    this._role = "pentester";
    /** One account's record by id. Built from GET /finding-stats, which omits an account with
     * nothing counted, so a missing key is an empty record and not an error.
     * @type {Record<string, import("../api.js").FindingAttributionCount[]>} */
    this._attribution = {};
    this._inviting = false;
    this._inviteError = "";
    /** @type {{label: string, url: string, note?: string} | null} */
    this._pendingLink = null;
    this._copied = false;
    // Bumped after every successful upload or removal, appended to the avatar <img>'s own src as a
    // query parameter: userAvatarURL(userId) never changes for a given account, so the browser
    // would otherwise keep painting its cached copy of the old file after a re-upload.
    this._avatarBust = 0;
    this._rowActionError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listUsers());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
      return;
    }
    await this._loadAttribution();
  }

  /** The record is informational and loaded separately: a roster that refused to render because a
   * statistic failed would be a worse page than one that renders the roster without it. Every
   * account the roster shows gets a record, deactivated ones included, which is the point of the
   * whole idea: an account is deactivated and never deleted, and the record does not go with it. */
  async _loadAttribution() {
    try {
      const { accounts } = await api.allFindingStats();
      /** @type {Record<string, import("../api.js").FindingAttributionCount[]>} */
      const byUser = {};
      for (const account of accounts) {
        byUser[account.user_id] = account.counts;
      }
      this._attribution = byUser;
    } catch {
      this._attribution = {};
    }
  }

  /** @param {SubmitEvent} event */
  async _submitInvite(event) {
    event.preventDefault();
    this._inviteError = "";
    this._inviting = true;
    try {
      const result = await api.createUser({
        kind: "internal", email: this._email, display_name: this._displayName, role: this._role,
      });
      this._email = "";
      this._displayName = "";
      this._setPendingLinkOrToken(
        this.t("userList.enrolmentLinkLabel"), result.enrolment_token, result.enrolment_url,
      );
      // The drawer closes before the roster is reloaded, not after. It used to cover the token
      // banner for as long as the reload took, which is the one thing the administrator came here
      // to copy, and the reload grew a second request the day this screen started showing each
      // account's attribution record. close() on a <dialog> is synchronous and touches no reactive
      // state, so the banner _setPendingLinkOrToken just registered is unaffected and renders on
      // the next microtask, after the drawer is already gone.
      this._closeInviteDrawer();
      await this._load();
      this.notify(this.t("common.createdToast"));
    } catch (err) {
      this._inviteError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._inviting = false;
    }
  }

  /** @returns {HTMLDialogElement | null} */
  _inviteDrawer() {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-drawer"));
  }

  /**
   * Task REDESIGN-USERS: the invite form used to sit open on the page at all times, above a roster
   * an administrator comes here to read far more often than to add to it. It now lives in a side
   * drawer -- a native <dialog> opened modally, so the focus trap, Esc, and focus returning to this
   * button are the browser's job rather than this element's (.peart-drawer's own comment in
   * components.css explains the pattern). A stale error from a previous attempt is cleared on the
   * way in: it belongs to the submission that failed, not to the form being opened again.
   */
  _openInviteDrawer() {
    this._inviteError = "";
    this._inviteDrawer()?.showModal();
  }

  _closeInviteDrawer() {
    this._inviteDrawer()?.close();
  }

  /** _setPendingLinkOrToken is every one of this element's token-issuing actions' shared landing
   * point (task PUBLIC-URL): url, when the server provided one (config.SurfaceConfig.EnrollURL,
   * built from the right surface's own public_url), is shown as a real, clickable link; url absent
   * -- that surface has no public_url configured -- falls back to the raw token alone, with a note
   * explaining why. This element never builds a link itself from window.location.origin: it cannot
   * know the portal's own address at all, and even for an internal link, this admin UI's own
   * origin is not guaranteed to be the internal surface's externally reachable one (a reverse
   * proxy, a different port) -- the server is the only source of truth for its own public address.
   * @param {string} label @param {string} token @param {string} [url] @param {string} [fallbackNote] */
  _setPendingLinkOrToken(label, token, url, fallbackNote) {
    this._pendingLink = url
      ? { label, url }
      : { label, url: token, note: fallbackNote ?? this.t("userList.noPublicURLNote") };
    this._copied = false;
  }

  /** Which of the three states this account is in. The order is the contract and not a style: a
   * withdrawn account also has is_active false, so asking that column first would file it under
   * awaiting enrolment, which is the conflation this whole pair of tasks exists to end.
   *
   * There is no fourth state to find. ResetSecondFactor zeroes is_active, totp_enabled and the
   * secret, leaving a lost-device account byte for byte like one that never enrolled -- which is
   * why the label is "awaiting enrolment" and not "invitation pending", true of the first and false
   * of the second.
   * @param {import("../api.js").User} u
   * @returns {"deactivated" | "active" | "awaiting"} */
  _rowState(u) {
    if (u.deactivated_at !== null) return "deactivated";
    return u.is_active ? "active" : "awaiting";
  }

  /** @param {import("../api.js").User} u */
  _statusLabel(u) {
    switch (this._rowState(u)) {
      case "deactivated":
        return this.t("userList.statusDeactivated");
      case "active":
        return this.t("clientList.activeLabel");
      default:
        return this.t("userList.statusAwaitingEnrolment");
    }
  }

  /** The name of the button that issues an enrolment token. One action, one route, three names,
   * because what redeeming that token does depends on the state it is redeemed from: an active
   * account changes its password (CompletePasswordReset), an inactive one enrols afresh with a new
   * second factor (CompleteEnrollment), and for a withdrawn account that enrolment is the only way
   * back in there is (ADR 0025). Calling all three "reset password" was true of one.
   * @param {import("../api.js").User} u */
  _tokenButtonLabel(u) {
    switch (this._rowState(u)) {
      case "deactivated":
        return this.t("userList.reactivateButton");
      case "active":
        return this.t("userList.resetPasswordButton");
      default:
        return this.t("userList.resendInviteButton");
    }
  }

  /** @param {string} userId */
  async _resetPassword(userId) {
    try {
      const result = await api.issuePasswordReset(userId);
      this._setPendingLinkOrToken(this.t("userList.resetLinkLabel"), result.reset_token, result.reset_url);
    } catch {
      this._pendingLink = null;
    }
  }

  /** @param {string} userId */
  async _resetTotp(userId) {
    try {
      const result = await api.resetUserTotp(userId);
      this._setPendingLinkOrToken(this.t("userList.totpResetLinkLabel"), result.enrolment_token, result.enrolment_url);
      await this._load();
    } catch {
      this._pendingLink = null;
    }
  }

  /** @param {string} userId */
  async _deactivate(userId) {
    if (!window.confirm(this.t("userList.deactivateConfirm"))) return;
    this._rowActionError = "";
    try {
      await api.updateUser(userId, { is_active: false });
      await this._load();
    } catch (err) {
      this._rowActionError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
  }

  /** @param {string} userId */
  async _delete(userId) {
    if (!window.confirm(this.t("userList.deleteConfirm"))) return;
    try {
      await api.deleteUser(userId);
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {string} userId @param {Event} event */
  async _uploadAvatar(userId, event) {
    const input = /** @type {HTMLInputElement} */ (event.target);
    const file = input.files && input.files[0];
    input.value = "";
    if (!file) return;

    try {
      await api.uploadUserAvatar(userId, file);
      this._avatarBust += 1;
      await this._load();
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {string} userId */
  async _removeAvatar(userId) {
    try {
      await api.deleteUserAvatar(userId);
      this._avatarBust += 1;
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** Copies the pending link's full text via the Clipboard API instead of relying on the caller to
   * manually select a long token out of a readonly <input> -- a partial manual selection copies a
   * truncated token that redeems as "invalid or expired," indistinguishable in enroll.html's own
   * generic error from a link that really did expire. */
  async _copyPendingLink() {
    if (!this._pendingLink) return;
    try {
      await navigator.clipboard.writeText(this._pendingLink.url);
      this._copied = true;
    } catch {
      // Clipboard access can be refused by the browser (no user gesture context, or the permission
      // itself denied); the input field's own click-to-select stays available either way.
    }
  }

  render() {
    return html`
      ${this._pendingLink ? this._renderPendingLink() : ""}
      <div class="peart-list-toolbar">
        <button class="peart-button peart-button--primary" type="button" @click=${this._openInviteDrawer}>
          ${this.t("userList.addUserButton")}
        </button>
      </div>
      ${this._renderInviteDrawer()}
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("userList.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("userList.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("userList.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderPendingLink() {
    const link = this._pendingLink;
    if (!link) return "";
    return html`
      <div class="peart-pending-link">
        <p><strong>${link.label}</strong></p>
        <p>${this.t("userList.linkShownOnce")}</p>
        ${link.note ? html`<p>${link.note}</p>` : ""}
        <input type="text" readonly .value=${link.url} @click=${(/** @type {Event} */ e) => {
          /** @type {HTMLInputElement} */ (e.target).select();
        }}>
        <div class="peart-pending-link-actions">
          <button class="peart-button peart-button--primary" type="button" @click=${this._copyPendingLink}>
            ${this._copied ? this.t("userList.copied") : this.t("userList.copyButton")}
          </button>
          <button
            class="peart-button peart-button--secondary" type="button"
            @click=${() => { this._pendingLink = null; }}
          >
            ${this.t("common.dismiss")}
          </button>
        </div>
      </div>
    `;
  }

  _renderInviteDrawer() {
    const pentesterLabel = this.t("userList.rolePentester");
    const adminLabel = this.t("userList.roleAdmin");
    return html`
      <dialog class="peart-drawer" aria-labelledby="user-invite-drawer-title">
        <header class="peart-drawer-head">
          <h2 id="user-invite-drawer-title">${this.t("userList.inviteHeading")}</h2>
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${this._closeInviteDrawer}
          >&times;</button>
        </header>
        <form class="peart-drawer-form" @submit=${this._submitInvite}>
          <div class="peart-drawer-body">
        ${this.formError(this._inviteError)}
        <div class="peart-field">
          <label for="user-email">${this.t("common.email")}</label>
          <input
            id="user-email" name="email" type="email" required autofocus
            .value=${this._email}
            @input=${(/** @type {InputEvent} */ e) => {
              this._email = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="user-display-name">${this.t("common.displayName")}</label>
          <input
            id="user-display-name" name="display_name" type="text" required
            .value=${this._displayName}
            @input=${(/** @type {InputEvent} */ e) => {
              this._displayName = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        ${this._renderRolePicker(pentesterLabel, adminLabel)}
          </div>
          <footer class="peart-drawer-foot">
            <button class="peart-button peart-button--secondary" type="button" @click=${this._closeInviteDrawer}>
              ${this.t("common.cancel")}
            </button>
            <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._inviting}>
              ${this.t("userList.inviteButton")}
            </button>
          </footer>
        </form>
      </dialog>
    `;
  }

  /** @param {string} pentesterLabel @param {string} adminLabel */
  _renderRolePicker(pentesterLabel, adminLabel) {
    return html`
      <div class="peart-field">
        <label for="user-role">${this.t("userList.roleLabel")}</label>
        <select
          id="user-role" name="role"
          @change=${(/** @type {Event} */ e) => { this._role = /** @type {HTMLSelectElement} */ (e.target).value; }}
        >
          <option value="pentester" ?selected=${this._role === "pentester"}>${pentesterLabel}</option>
          <option value="admin" ?selected=${this._role === "admin"}>${adminLabel}</option>
        </select>
      </div>
    `;
  }

  _renderTable() {
    return html`
      ${this.formError(this._rowActionError)}
      <table class="peart-table peart-table--card">
        <thead>
          <tr>
            <th></th>
            <th>${this.t("common.displayName")}</th>
            <th>${this.t("common.email")}</th>
            <th>${this.t("userList.roleLabel")}</th>
            <th>${this.t("common.status")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map(
            (u) => html`
              <tr>
                <td>${this._renderAvatarCell(u)}</td>
                <td>${u.display_name}</td>
                <td>${u.email}</td>
                <td>
                  <span class="peart-role-badge ${u.role === "admin" ? "" : "peart-role-badge--muted"}">
                    ${u.role === "admin" ? this.t("userList.roleAdmin") : this.t("userList.rolePentester")}
                  </span>
                </td>
                <td>
                  <!-- The class stays on is_active because it carries the two-valued fact (can this
                       account open a session) and nothing else; the word is where the three states
                       are told apart. -->
                  <span
                    class="peart-status-dot ${u.is_active ? "peart-status-dot--active" : "peart-status-dot--inactive"}"
                  >
                    ${this._statusLabel(u)}
                  </span>
                </td>
                <td>
                  <div class="peart-user-row-actions">
                    <button
                      class="peart-button peart-button--secondary" type="button"
                      title=${this._rowState(u) === "deactivated" ? this.t("userList.reactivateHint") : ""}
                      @click=${() => this._resetPassword(u.id)}
                    >
                      ${this._tokenButtonLabel(u)}
                    </button>
                    <button
                      class="peart-button peart-button--secondary" type="button"
                      @click=${() => this._resetTotp(u.id)}
                    >
                      ${this.t("userList.resetTotpButton")}
                    </button>
                    ${u.deactivated_at === null
                      ? html`
                          <button
                            class="peart-button peart-button--secondary" type="button"
                            @click=${() => this._deactivate(u.id)}
                          >
                            ${this.t("userList.deactivateButton")}
                          </button>
                        `
                      : ""}
                    <span class="peart-user-row-actions-sep" aria-hidden="true"></span>
                    <button
                      class="peart-button peart-button--danger" type="button"
                      @click=${() => this._delete(u.id)}
                    >
                      ${this.t("userList.deleteButton")}
                    </button>
                  </div>
                </td>
              </tr>
              <tr class="peart-user-attribution-row">
                <td colspan="6">
                  <span class="peart-attribution-caption">
                    ${this.t("attribution.createdByCaption")}
                    ${u.deactivated_at === null
                      ? ""
                      : html`<em>${this.t("attribution.deactivatedNote")}</em>`}
                  </span>
                  <peart-attribution-record
                    .counts=${this._attribution[u.id] || []}
                  ></peart-attribution-record>
                </td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }

  /** Avatar upload/remove for one roster row -- PUT/DELETE /users/{userId}/avatar (task 11.6),
   * kind: "client" accounts never carry one (the route is internal-only, RegisterUserAvatarRoutes'
   * own doc comment), so this renders nothing for those rows.
   * @param {import("../api.js").User} u */
  _renderAvatarCell(u) {
    if (u.kind !== "internal") return "";
    const inputId = `avatar-upload-${u.id}`;
    return html`
      ${u.has_avatar
        ? html`<img
            class="peart-avatar-thumb"
            src="${api.userAvatarURL(u.id)}?v=${this._avatarBust}"
            alt=""
          >`
        : html`<span class="peart-avatar-initials" aria-hidden="true">${initials(u.display_name)}</span>`}
      <input
        id=${inputId} type="file" accept="image/*" hidden
        @change=${(/** @type {Event} */ e) => this._uploadAvatar(u.id, e)}
      >
      <button type="button" class="peart-button peart-button--secondary"
        @click=${() => this.querySelector("#" + CSS.escape(inputId))?.click()}>
        ${this.t("userList.avatarUploadButton")}
      </button>
      ${u.has_avatar
        ? html`
            <button
              class="peart-button peart-button--secondary" type="button"
              @click=${() => this._removeAvatar(u.id)}
            >
              ${this.t("userList.avatarRemoveButton")}
            </button>
          `
        : ""}
    `;
  }
}
customElements.define("peart-user-list", PeartUserList);
