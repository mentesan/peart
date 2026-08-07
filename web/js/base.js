// @ts-check
import { LitElement } from "lit";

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
}
