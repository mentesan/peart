// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";

/**
 * PeartListState is the one component every future list page (docs/ux-flows.md section 2, "toda
 * listagem tem três estados desenhados") renders instead of its own table or list whenever it is not
 * showing real rows: loading, empty, or error. A page that has data never uses this element at all;
 * it renders its own content instead.
 *
 * - `loading` shows a status region a page needs no further wiring for.
 * - `empty` needs a contextual exit action ("crie o primeiro X", "ajuste os filtros") that differs
 *   per page, so it is a caller-supplied `slot="action"` rather than anything this component invents.
 * - `error` needs a retry, and retry always means the same thing regardless of the page -- run the
 *   same fetch again -- so this component supplies the button itself and dispatches a bubbling
 *   `peart-retry` event; the host page's only job is to listen for it and call its own loader again.
 *
 * @element peart-list-state
 * @attr {string} state One of "loading", "empty" or "error". Anything else renders as "empty",
 *   the safest default: an unrecognised state should look like nothing was found, not hang silently
 *   on a spinner or claim a failure that did not happen.
 * @attr {string} message Shown under the state's own icon. Falls back to a generic sentence per
 *   state (interface catalogue, docs/prd.md section 16) when omitted, so a caller in a hurry still
 *   gets a usable screen.
 * @fires peart-retry When the error state's retry button is activated. Bubbles and crosses shadow
 *   boundaries (composed: true) even though this element itself renders into light DOM, so a page
 *   that wraps this element inside another custom element still observes the event at the document.
 * @slot action Only read in the `empty` state: the page's own contextual exit action.
 */
export class PeartListState extends BaseElement {
  static properties = {
    state: { type: String },
    message: { type: String },
  };

  constructor() {
    super();
    /** @type {string} */
    this.state = "loading";
    /** @type {string} */
    this.message = "";
  }

  /** @param {Event} event */
  _handleRetry(event) {
    event.preventDefault();
    this.dispatchEvent(new CustomEvent("peart-retry", { bubbles: true, composed: true }));
  }

  render() {
    if (this.state === "loading") {
      return html`
        <div class="peart-list-state peart-list-state--loading" role="status" aria-live="polite">
          <span class="peart-list-state__spinner" aria-hidden="true"></span>
          <p>${this.message || this.t("listState.loading")}</p>
        </div>
      `;
    }
    if (this.state === "error") {
      return html`
        <div class="peart-list-state peart-list-state--error" role="alert">
          <p>${this.message || this.t("listState.error")}</p>
          <button type="button" class="peart-button peart-button--secondary" @click=${this._handleRetry}>
            ${this.t("listState.retry")}
          </button>
        </div>
      `;
    }
    return html`
      <div class="peart-list-state peart-list-state--empty">
        <p>${this.message || this.t("listState.empty")}</p>
        <slot name="action"></slot>
      </div>
    `;
  }
}

customElements.define("peart-list-state", PeartListState);
