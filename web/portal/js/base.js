// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, LitElement } from "lit";
import { ensureCatalogLoaded, t } from "./i18n.js";

/**
 * BaseElement is the base class every portal component extends instead of LitElement directly. It
 * overrides createRenderRoot to render into light DOM -- the element itself -- instead of Lit's own
 * default of attaching a shadow root.
 *
 * This is the portal's own copy of the internal surface's web/js/base.js, kept as an independent
 * file rather than an import: ADR 0007 and task 8.14's own acceptance line ("nada compartilhado
 * além dos tokens CSS") rule out sharing anything here beyond design tokens. See web/js/base.js
 * for the full reasoning; it applies identically to this surface.
 *
 * @see docs/adr/0014-frontend-lit-sem-build.md
 */
export class BaseElement extends LitElement {
  /**
   * Returns the element itself instead of attaching a shadow root, so `this.renderRoot` -- and
   * therefore everything Lit's own render() call writes into -- is light DOM. `super.render()` is
   * never called: this class supplies no template of its own, and every subclass provides its own
   * `render()` exactly as it would extending LitElement directly.
   * @returns {this}
   */
  createRenderRoot() {
    return this;
  }

  /**
   * Awaits the interface string catalogue (web/portal/js/i18n.js) before calling
   * super.connectedCallback, which is what actually starts Lit's own reactive update cycle -- so
   * the very first render() this element ever runs already has every t() call answered from the
   * right locale, instead of painting an empty string and re-rendering a moment later. A subclass
   * overriding connectedCallback must still call super.connectedCallback() the way any LitElement
   * subclass already has to; it does not need to await it itself.
   */
  async connectedCallback() {
    await ensureCatalogLoaded();
    super.connectedCallback();
  }

  /**
   * t looks up key in the interface catalogue loaded for the current session's locale, falling
   * back to English (docs/prd.md section 16). Exposed as a method, not just the module export, so
   * a subclass's own render() reads `this.t(key)` the same way it reads any other inherited
   * member.
   * @param {string} key
   * @returns {string}
   */
  t(key) {
    return t(key);
  }

  /**
   * formError renders a form's own submit-error paragraph, or nothing when message is empty: the
   * single place role="alert" is applied, so a screen reader announces a failed submission instead
   * of a message that only ever appeared silently on screen, and a future form cannot render this
   * paragraph without it by simply forgetting to type the attribute.
   * @param {string} message
   * @param {string} [extraClass]
   * @returns {unknown}
   */
  formError(message, extraClass = "") {
    if (!message) return "";
    return html`<p class="peart-setup-error ${extraClass}" role="alert">${message}</p>`;
  }
}
