// @ts-check
import { html } from "lit";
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
 * @element peart-finding-publish
 * @attr {string} finding-id
 * @fires peart-published When a publish succeeds, whether or not it actually created a revision.
 *   detail: {findingId: string, revisionNumber: number, unchanged: boolean}.
 */
export class PeartFindingPublish extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    _publishing: { state: true },
    _errorMessage: { state: true },
    _result: { state: true },
  };

  constructor() {
    super();
    this.findingId = "";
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
      // A 422 here is domain.ErrIncompleteSnapshot: err.detail already names which required field
      // is missing (title, executive_summary, technical_description or recommendation),
      // docs/ux-flows.md section 5's own "indica o que falta." No revision was created; the
      // previous one, if any, is untouched.
      this._errorMessage = api.apiErrorMessage(err, this.t("findingPublish.error"));
    } finally {
      this._publishing = false;
    }
  }

  _dismiss() {
    this._result = null;
  }

  render() {
    return html`
      <div class="peart-finding-publish">
        <button
          type="button"
          class="peart-button peart-button--primary peart-finding-publish-button"
          ?disabled=${this._publishing}
          @click=${this._publish}
        >
          ${this._publishing ? this.t("findingPublish.publishing") : this.t("common.publish")}
        </button>

        ${this._errorMessage
          ? html`<p class="peart-finding-lock-conflict peart-finding-publish-error">${this._errorMessage}</p>`
          : ""}
        ${this._result ? this._renderResult() : ""}
      </div>
    `;
  }

  _renderResult() {
    const result = this._result;
    const fields = fieldLabels();
    if (result.unchanged) {
      return html`
        <div class="peart-finding-publish-result">
          <p>${this.t("findingPublish.unchanged")}</p>
          <button type="button" class="peart-button peart-button--secondary" @click=${this._dismiss}>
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
        <button type="button" class="peart-button peart-button--secondary" @click=${this._dismiss}>
          ${this.t("common.dismiss")}
        </button>
      </div>
    `;
  }
}

customElements.define("peart-finding-publish", PeartFindingPublish);
