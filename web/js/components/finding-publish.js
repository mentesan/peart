// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, nothing } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { fieldLabels } from "../labels.js";

/**
 * PeartFindingPublish is task 8.8's own component: the one action docs/ux-flows.md section 5 keeps
 * separate from editing (steps 5-7), on purpose -- "a validação roda antes de qualquer escrita,"
 * server side, against whatever the working copy currently has saved, never against an unsaved
 * draft still sitting in a browser tab. It is a sibling of, not a part of,
 * web/js/components/finding-editor.js: the two never call each other directly, only communicate
 * through the `peart-published` event this element dispatches on success, so either can be reused
 * without the other.
 *
 * The plan's own acceptance line -- "campos alterados exibidos após publicar" -- is
 * changed_fields, computed server-side (internal/domain.Diff) and never typed by anyone
 * (docs/prd.md section 5.2's own reason: a hand-written summary degrades under deadline pressure).
 * The result stays visible until dismissed or replaced by the next publish (docs/ux-flows.md
 * section 5, step 7), never on a timer.
 *
 * Fase 23's own rework: the button used to sit directly beside an inline result panel, both wrapped
 * in a plain div -- findings-list.js's own "Rascunho" state cell mounted the whole thing inside a
 * colspan="9" table row, which read as "a button shoved into the far-left corner of an otherwise
 * empty wide row" (reported directly). Both now live inside a native <dialog>, the same sizing and
 * ::backdrop shape as finding-editor.js's own CVSS picker and library-item-dialog.js.
 *
 * Renders its own always-visible trigger button by default -- finding.html and finding-create.js's
 * own post-creation view both mount this standalone, with nothing else on the page to open it any
 * other way -- but findings-list.js's own "Rascunho" state cell IS already its own trigger for the
 * exact same action, so a second "Publish" button right next to it would be a redundant control
 * doing the same thing. The `no-trigger` attribute suppresses this element's own button for exactly
 * that caller; `open()` is what it calls directly on the element once it decides to mount one.
 *
 * DELETE /findings/{id} (internal/store's own ErrFindingPublished) refuses once
 * published_revision_id is set, permanently -- the one-way door this dialog's own warning names
 * before the pentester crosses it, since nothing else in the interface said so before this.
 *
 * @element peart-finding-publish
 * @attr {string} finding-id
 * @attr {boolean} no-trigger
 * @fires peart-published When a publish succeeds, whether or not it actually created a revision.
 *   detail: {findingId: string, revisionNumber: number, unchanged: boolean}.
 * @fires peart-finding-publish-dismissed When the dialog closes, for any reason (explicit dismiss,
 *   Escape). detail: {findingId: string}.
 * @fires peart-publish-incomplete When a publish is refused for a missing required field (422,
 *   domain.ErrIncompleteSnapshot). detail: {findingId: string, missingFields: string[]}. Reported
 *   directly: reading one error sentence, dismissing the dialog, then finding the row's own "Edit"
 *   button left the pentester with no direct path to the field that actually needed fixing.
 *   finding-editor.js listens for this to open edit mode and highlight exactly those fields;
 *   this._errorMessage below still renders too, so a context with no such listener (finding-
 *   create.js's own post-creation view) still shows something.
 */
export class PeartFindingPublish extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    noTrigger: { type: Boolean, attribute: "no-trigger" },
    publicationState: { type: String, attribute: "publication-state" },
    _publishing: { state: true },
    _errorMessage: { state: true },
    _result: { state: true },
  };

  constructor() {
    super();
    this.findingId = "";
    this.noTrigger = false;
    this.publicationState = "";
    this._publishing = false;
    this._errorMessage = "";
    /** @type {{revisionNumber: number, changedFields: string[], unchanged: boolean} | null} */
    this._result = null;
  }

  connectedCallback() {
    super.connectedCallback();
    if (!this.findingId) {
      this.findingId = new URLSearchParams(location.search).get("id") || "";
    }
  }

  /** Opens the dialog. findings-list.js's own trigger mounts a fresh element instance lazily, on
   * click, and unmounts it again once peart-finding-publish-dismissed fires, so its own defaults are
   * already clean every time -- but finding.html and finding-create.js's own post-creation view both
   * mount this once and may call `open()` again later, after an earlier publish's own result was
   * already dismissed, so the reset here (mirroring library-item-dialog.js's own `open()`) is what
   * keeps that second open from showing the first publish's stale result or error. */
  async open() {
    // The one place the rule lives, so both hosts get it: findings-list.js calls open() from its
    // own footer button and the drawer uses the trigger below, and neither should have to repeat
    // the decision. A finding the client already has, byte for byte, has nothing to publish, and
    // walking someone through an irreversible-action warning to tell them that at the end is the
    // defect this guards.
    //
    // Empty publicationState means the host did not say, and then this behaves as it always did:
    // offering the dialog is the safe default for a caller that has no state to offer.
    if (!this.hasReasonToPublish) return;
    this._result = null;
    this._errorMessage = "";
    await this.updateComplete;
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-finding-publish-dialog");
    dialog?.showModal();
  }

  _close() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-finding-publish-dialog");
    dialog?.close();
  }

  /** The native <dialog> `close` event does not bubble (unlike this element's own custom events),
   * so a caller outside this element's own light DOM has no way to hear it directly -- this listener
   * re-announces it as a bubbling, composed event, the same document-level bus peart-published and
   * peart-finding-created already use. Fires whichever way the dialog actually closed: this._close,
   * a `close()` call from outside, or the browser's own Escape handling. */
  _onDialogClose() {
    this.dispatchEvent(
      new CustomEvent("peart-finding-publish-dismissed", { bubbles: true, composed: true, detail: { findingId: this.findingId } }),
    );
  }

  async _publish() {
    this._publishing = true;
    this._errorMessage = "";
    try {
      const response = await api.publishFinding(this.findingId);
      this._result = {
        revisionNumber: response.revision.number,
        changedFields: response.changed_fields,
        unchanged: response.unchanged,
      };
      this.dispatchEvent(
        new CustomEvent("peart-published", {
          bubbles: true,
          composed: true,
          // findingId (Fase 21): findings-list.js's own listener needs to know which one row
          // changed, so it can patch just that row's own publication_state locally instead of
          // reloading the whole list -- a reload in the "recent" (updated_at-sorted) view moves the
          // just-published row to the top, which tears down and rebuilds this very element before
          // its own result panel below ever gets seen.
          detail: { findingId: this.findingId, revisionNumber: this._result.revisionNumber, unchanged: this._result.unchanged },
        }),
      );
    } catch (err) {
      // A 422 here is domain.ErrIncompleteSnapshot: err.errors names which required fields are
      // missing (title, executive_summary, technical_description or recommendation),
      // docs/ux-flows.md section 5's own "indica o que falta." No revision was created; the
      // previous one, if any, is untouched.
      this._errorMessage = api.apiErrorMessage(err, this.t("findingPublish.error"));
      if (err instanceof api.ApiError && err.errors.length > 0) {
        const missingFields = err.errors.map((fieldError) => fieldError.field).filter(Boolean);
        if (missingFields.length > 0) {
          this.dispatchEvent(
            new CustomEvent("peart-publish-incomplete", {
              bubbles: true,
              composed: true,
              detail: { findingId: this.findingId, missingFields },
            }),
          );
        }
      }
    } finally {
      this._publishing = false;
    }
  }

  /** Whether publishing would carry anything to the client. Draft and pending both would; a
   * finding published with nothing pending would not. Read from the state the server derives, never
   * from a comparison made here: the client has no copy of the published revision to compare
   * against, and guessing would be the kind of second source this codebase keeps refusing. */
  get hasReasonToPublish() {
    return this.publicationState !== "published";
  }

  /** The trigger's own words, which differ for the two actionable cases: a finding the client has
   * never seen is not the same act as changes on top of one they have. */
  get triggerLabel() {
    if (!this.hasReasonToPublish) return this.t("findingPublish.nothingToPublish");
    if (this.publicationState === "published_with_pending_changes") {
      return this.t("findingPublish.publishChanges");
    }
    return this.t("common.publish");
  }

  render() {
    return html`
      ${this.noTrigger
        ? ""
        : html`
            <button
              type="button"
              class="peart-button peart-button--secondary peart-finding-publish-trigger"
              ?disabled=${!this.hasReasonToPublish}
              aria-describedby=${this.hasReasonToPublish ? nothing : "finding-publish-reason"}
              @click=${this.open}
            >
              ${this.triggerLabel}
            </button>
            ${this.hasReasonToPublish
              ? ""
              : html`<span class="peart-finding-publish-reason" id="finding-publish-reason"
                  >${this.t("findingPublish.alreadyDelivered")}</span
                >`}
          `}
      <dialog class="peart-finding-publish-dialog" @close=${this._onDialogClose}>
        <h3>${this.t("common.publish")}</h3>
        ${this._result
          ? this._renderResult()
          : html`
              <p class="peart-finding-publish-warning">${this.t("findingPublish.irreversibleWarning")}</p>
              ${this._errorMessage
                ? html`<p class="peart-finding-lock-conflict peart-finding-publish-error">${this._errorMessage}</p>`
                : ""}
              <div class="peart-finding-publish-dialog-actions">
                <button
                  type="button"
                  class="peart-button peart-button--primary peart-finding-publish-button"
                  ?disabled=${this._publishing}
                  @click=${this._publish}
                >
                  ${this._publishing ? this.t("findingPublish.publishing") : this.t("common.publish")}
                </button>
                <button type="button" class="peart-button peart-button--secondary" @click=${this._close}>
                  ${this.t("common.dismiss")}
                </button>
              </div>
            `}
      </dialog>
    `;
  }

  _renderResult() {
    const result = this._result;
    const fields = fieldLabels();
    if (result.unchanged) {
      return html`
        <div class="peart-finding-publish-result">
          <p>${this.t("findingPublish.unchanged")}</p>
          <button type="button" class="peart-button peart-button--secondary" @click=${this._close}>
            ${this.t("common.dismiss")}
          </button>
        </div>
      `;
    }
    return html`
      <div class="peart-finding-publish-result">
        <p>${this.t("findingEditor.revisionPrefix")} ${result.revisionNumber} ${this.t("findingPublish.published")}</p>
        ${result.changedFields.length > 0
          ? html`
              <p>${this.t("findingPublish.changedFieldsLabel")}</p>
              <ul class="peart-finding-publish-changed-fields">
                ${result.changedFields.map((field) => html`<li>${fields[field] ?? field}</li>`)}
              </ul>
            `
          : ""}
        <button type="button" class="peart-button peart-button--secondary" @click=${this._close}>
          ${this.t("common.dismiss")}
        </button>
      </div>
    `;
  }
}

customElements.define("peart-finding-publish", PeartFindingPublish);
