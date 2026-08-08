// @ts-check
import { LitElement } from "lit";

/**
 * BaseElement is the base class every portal component extends instead of LitElement directly. It
 * overrides createRenderRoot to render into light DOM -- the element itself -- instead of Lit's own
 * default of attaching a shadow root.
 *
 * This is the portal's own copy of the internal surface's web/js/base.js, byte-for-byte the same
 * class, kept as an independent file rather than an import: ADR 0007 and task 8.14's own acceptance
 * line ("nada compartilhado além dos tokens CSS") rule out sharing anything here beyond design
 * tokens. See web/js/base.js for the full reasoning; it applies identically to this surface.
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
