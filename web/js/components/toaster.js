// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";

// A success toast disappears on its own; an error one waits for a deliberate dismissal -- a
// pentester mid-task should not have to read a failure message in the fraction of a second before
// it vanishes, and there is no harm in a success message doing the opposite.
const DISMISS_MS = 5000;

/**
 * PeartToaster is task TOAST-1's own shared feedback singleton: one <peart-toaster>, mounted once
 * per document by BaseElement.notify (web/js/base.js), never written into any page's own static
 * shell (docs/adr/0014-frontend-lit-sem-build.md's own "nenhuma página carrega conteúdo," extended
 * here to "nor a fixed piece of UI every page happens to need the same way"). Every caller reaches
 * it the same way: dispatch the window CustomEvent "peart-notify" ({message, kind}), never a direct
 * method call on the element itself -- see base.js's own notify() for why an event, not a reference,
 * is what crosses an MPA page's own component boundary.
 *
 * The outer region is aria-live="polite" (a queued, non-interrupting announcement, correct for most
 * feedback); an error toast's own role="alert" escalates just that one message to assertive,
 * overriding the region's own politeness for exactly the toast that needs to interrupt. Neither
 * state ever moves keyboard focus -- a toast a screen reader user did not ask to look at should
 * never steal the focus they were already using elsewhere on the page.
 *
 * @element peart-toaster
 */
export class PeartToaster extends BaseElement {
  static properties = {
    _toasts: { state: true },
  };

  constructor() {
    super();
    /** @type {Array<{id: string, message: string, kind: "success"|"error"}>} */
    this._toasts = [];
    // Per-toast auto-dismiss state, keyed by id, deliberately outside _toasts: a setTimeout handle
    // is not serializable reactive state, and nothing here ever needs a re-render just because a
    // timer paused or resumed.
    /** @type {Map<string, {remainingMs: number, startedAt: number, timeoutId: ReturnType<typeof setTimeout>|null}>} */
    this._timers = new Map();
    this._onNotify = this._onNotify.bind(this);
  }

  // Not async: nothing here needs the interface catalogue before the listener itself can attach,
  // and BaseElement's own connectedCallback doc comment says as much -- a subclass does not have to
  // await it, only call it.
  connectedCallback() {
    super.connectedCallback();
    window.addEventListener("peart-notify", this._onNotify);
  }

  disconnectedCallback() {
    window.removeEventListener("peart-notify", this._onNotify);
    for (const timer of this._timers.values()) {
      if (timer.timeoutId !== null) clearTimeout(timer.timeoutId);
    }
    this._timers.clear();
    super.disconnectedCallback();
  }

  /** @param {Event} event */
  _onNotify(event) {
    const detail = /** @type {CustomEvent<{message: string, kind?: string}>} */ (event).detail;
    const kind = detail.kind === "error" ? "error" : "success";
    const id = crypto.randomUUID();
    this._toasts = [...this._toasts, { id, message: detail.message, kind }];
    if (kind === "success") {
      this._startTimer(id, DISMISS_MS);
    }
  }

  /** @param {string} id @param {number} ms */
  _startTimer(id, ms) {
    const timeoutId = setTimeout(() => this._dismiss(id), ms);
    this._timers.set(id, { remainingMs: ms, startedAt: Date.now(), timeoutId });
  }

  /** @param {string} id */
  _pauseTimer(id) {
    const timer = this._timers.get(id);
    if (!timer || timer.timeoutId === null) return;
    clearTimeout(timer.timeoutId);
    timer.remainingMs -= Date.now() - timer.startedAt;
    timer.timeoutId = null;
  }

  /** @param {string} id */
  _resumeTimer(id) {
    const timer = this._timers.get(id);
    if (!timer || timer.timeoutId !== null) return;
    timer.startedAt = Date.now();
    timer.timeoutId = setTimeout(() => this._dismiss(id), Math.max(timer.remainingMs, 0));
  }

  /** @param {string} id */
  _dismiss(id) {
    const timer = this._timers.get(id);
    if (timer?.timeoutId !== null && timer?.timeoutId !== undefined) clearTimeout(timer.timeoutId);
    this._timers.delete(id);
    this._toasts = this._toasts.filter((toast) => toast.id !== id);
  }

  render() {
    return html`
      <div class="peart-toaster" aria-live="polite">
        ${this._toasts.map((toast) => this._renderToast(toast))}
      </div>
    `;
  }

  /** @param {{id: string, message: string, kind: "success"|"error"}} toast */
  _renderToast(toast) {
    return html`
      <div
        class="peart-toast peart-toast--${toast.kind}"
        role=${toast.kind === "error" ? "alert" : "status"}
        @mouseenter=${() => this._pauseTimer(toast.id)}
        @mouseleave=${() => this._resumeTimer(toast.id)}
        @focusin=${() => this._pauseTimer(toast.id)}
        @focusout=${() => this._resumeTimer(toast.id)}
      >
        <p class="peart-toast-message">${toast.message}</p>
        <button
          type="button" class="peart-toast-dismiss" aria-label=${this.t("toaster.dismissLabel")}
          @click=${() => this._dismiss(toast.id)}
        >
          <span aria-hidden="true">&times;</span>
        </button>
      </div>
    `;
  }
}
customElements.define("peart-toaster", PeartToaster);
