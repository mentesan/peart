// @ts-check
import { html, LitElement } from "lit";
import { ensureCatalogLoaded, t } from "./i18n.js";

/**
 * BaseElement is the base class every PEART component extends instead of LitElement directly. It
 * overrides createRenderRoot to render into light DOM -- the element itself -- instead of Lit's own
 * default of attaching a shadow root.
 *
 * This contradicts Lit's own recommended default, on purpose, for two reasons named in
 * docs/adr/0014-frontend-lit-sem-build.md. Do not "fix" it by deleting the override.
 *
 * 1. web/tokens.css declares PEART's shared design tokens as global custom properties. They do
 *    cross a shadow boundary through ordinary CSS inheritance, but *authoring* against a shared
 *    visual language stays far simpler when a component's own markup sits in the same DOM tree as
 *    the stylesheet that styles it, with no ::part()/::theme() plumbing for anything a shadow root
 *    would otherwise hide.
 * 2. A native <form> only associates the <input>, <select> and <textarea> descendants it can
 *    actually see. An element inside another element's shadow root is invisible to an ancestor
 *    form's FormData, validation and submit handling. PEART's own interface is, structurally, forms
 *    and tables (docs/adr/0014's own framing); paying that friction per component is a cost this
 *    codebase does not accept.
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
   * Awaits the interface string catalogue (web/js/i18n.js) before calling super.connectedCallback,
   * which is what actually starts Lit's own reactive update cycle -- so the very first render()
   * this element ever runs already has every t() call answered from the right locale, instead of
   * painting an empty string and re-rendering a moment later. A subclass overriding
   * connectedCallback must still call super.connectedCallback() the way any LitElement subclass
   * already has to; it does not need to await it itself; the delay is transparent to a caller that
   * only calls it, not one that also awaits it for its own synchronous-looking code to depend on.
   */
  async connectedCallback() {
    await ensureCatalogLoaded();
    super.connectedCallback();
  }

  /**
   * t looks up key in the interface catalogue loaded for the current session's locale, falling
   * back to English (docs/prd.md section 16). Exposed as a method, not just the module export,
   * so a subclass's own render() reads `this.t(key)` the same way it reads any other inherited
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
