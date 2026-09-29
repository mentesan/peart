// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, svg } from "lit";
import { BaseElement } from "../base.js";
import { OPEN_CLASS } from "../nav-state.js";

/**
 * PeartNavBurger opens the navigation drawer on a narrow screen (task REDESIGN-NAV).
 *
 * Its own element rather than part of peart-nav, for a structural reason and not a stylistic one:
 * below the breakpoint the sidebar is a fixed panel translated off screen, and anything rendered
 * inside it travels with it -- a control that opens the drawer cannot live in the drawer. So it sits
 * in the top bar, where the mockup draws it, and the two elements coordinate through the class they
 * both write on the document element instead of through each other.
 *
 * It does nothing at all on a wide screen: CSS hides it above the breakpoint, where the sidebar is
 * always there to click.
 */
export class PeartNavBurger extends BaseElement {
  static properties = {
    _open: { state: true },
  };

  constructor() {
    super();
    this._open = false;
    this._onKeydown = (/** @type {KeyboardEvent} */ e) => {
      // Mirrors peart-nav's own Escape handler so this button's aria-expanded follows the drawer even
      // when something else closed it; both read the same class rather than a shared variable.
      if (e.key === "Escape" && this._open) this._sync();
    };
  }

  async connectedCallback() {
    await super.connectedCallback();
    document.addEventListener("keydown", this._onKeydown);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener("keydown", this._onKeydown);
  }

  _sync() {
    this._open = document.documentElement.classList.contains(OPEN_CLASS);
  }

  _toggle() {
    const root = document.documentElement;
    root.classList.toggle(OPEN_CLASS);
    this._open = root.classList.contains(OPEN_CLASS);
    if (this._open) {
      /** @type {HTMLElement | null} */ (document.querySelector(".app-nav-item"))?.focus();
    }
  }

  _close() {
    document.documentElement.classList.remove(OPEN_CLASS);
    this._open = false;
    /** @type {HTMLElement | null} */ (this.querySelector(".app-burger"))?.focus();
  }

  render() {
    return html`
      <button
        type="button" class="app-burger"
        aria-expanded=${this._open ? "true" : "false"}
        aria-label=${this.t("nav.toggleLabel")}
        @click=${this._toggle}
      >
        ${svg`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"
          stroke-linecap="round" aria-hidden="true"><path d="M3 6h18M3 12h18M3 18h18"/></svg>`}
      </button>
      ${this._open ? html`<div class="app-nav-scrim" @click=${this._close}></div>` : ""}
    `;
  }
}
customElements.define("peart-nav-burger", PeartNavBurger);
