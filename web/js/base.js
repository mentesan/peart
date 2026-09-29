// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, LitElement } from "lit";
import { ensureCatalogLoaded, t } from "./i18n.js";
import { applyStoredTheme } from "./theme.js";
import { applyStoredNavState } from "./nav-state.js";

// Applied at import time, before any component renders: every page loads at least one component,
// so this is the one place a stored theme preference (task REDESIGN-LOGIN) reaches every screen
// without each page's own <head> having to remember to ask for it. Without a stored preference it
// does nothing at all, leaving the reader's own system setting in charge, which is the default.
applyStoredTheme();

// Same reasoning, same moment: the navigation rail's own collapsed preference (task REDESIGN-NAV)
// is applied as early as this deferred module runs, ahead of every component -- close to before the
// shell paints, though not quite: a module script still runs after the browser's first frame, so a
// collapsed reader's rail briefly paints at its default width before this class narrows it.
applyStoredNavState();

// Task RAIL-DRAG-2: a single requestAnimationFrame (task RAIL-DRAG's own first attempt) does not
// guarantee the collapsed width is computed in a recalc that happens BEFORE nav-anim-ready exists --
// rAF callbacks run at the start of a frame's own pipeline, ahead of that same frame's style/layout,
// so when the collapsed class's recalc and this class landing fall in the same frame, the narrowing
// animates instead of applying instantly. Cockpit (three panels, its own fetch) is heavy enough that
// its first meaningful recalc consistently slips into the module's own frame, hitting this race every
// time; a lighter page hits it intermittently. Forcing a synchronous reflow here, immediately after
// applyStoredNavState() and before adding this class, commits the collapsed width as the transition's
// own "before" value in a recalc where nav-anim-ready still does not exist -- deterministic, not a
// frame count. document.body.offsetWidth is the layout read that forces it; void makes explicit that
// the side effect (the flush) is the point, not the value.
void document.body.offsetWidth;
document.body.classList.add("nav-anim-ready");

// toasterMountPromise is notify()'s own module-level singleton guard (task TOAST-1): every
// BaseElement subclass shares this one module, so a plain variable here -- not a class field -- is
// what makes two notify() calls from two entirely different components, possibly before either's
// own import of ./components/toaster.js has resolved, still only ever mount one <peart-toaster>.
// Never reset back to null once set: ensureToaster's own document.querySelector check is what makes
// every later call, from a page that already has the singleton, resolve instantly instead of
// importing again -- this promise only ever needs to exist for the brief window before that.
/** @type {Promise<void> | null} */
let toasterMountPromise = null;

/**
 * ensureToaster resolves once a <peart-toaster> element exists in the document, importing
 * ./components/toaster.js and appending one to <body> first if it does not yet. The dynamic import
 * defines the custom element (customElements.define, toaster.js's own last line) before this ever
 * appends one, so by the time the appended element is actually in the DOM it upgrades immediately --
 * its own connectedCallback, and therefore its "peart-notify" listener, is already attached before
 * notify() below ever dispatches that event, not sometime after.
 * @returns {Promise<void>}
 */
function ensureToaster() {
  if (document.querySelector("peart-toaster")) return Promise.resolve();
  if (!toasterMountPromise) {
    toasterMountPromise = import("./components/toaster.js").then(() => {
      if (!document.querySelector("peart-toaster")) {
        document.body.appendChild(document.createElement("peart-toaster"));
      }
    });
  }
  return toasterMountPromise;
}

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

  /**
   * notify shows message as a floating toast (web/js/components/toaster.js), "success" by default.
   * Fires a window CustomEvent rather than calling any method on the singleton element directly:
   * this MPA (docs/adr/0014-frontend-lit-sem-build.md) has no shared module registry two independent
   * LitElement instances could otherwise reach each other through, only the DOM itself, and a
   * bubbling/global event is this codebase's own established way of crossing that boundary already
   * (PeartListState's own "peart-retry"). Fire-and-forget from the caller's own point of view --
   * ensureToaster's own promise is awaited here, internally, so a caller never has to -- but the
   * event itself only ever dispatches once the singleton is mounted and upgraded, never before.
   *
   * Task BROWSER-SUITE-GREEN found the one shape this cannot help with: a caller that dispatches
   * this and then immediately navigates away (portfolio-dashboard.js's own _submitCreate used to)
   * leaves no real window for the toast to ever be seen at all, by a person or by a test, since even
   * a fully committed DOM update on a page about to be torn down is not the same as anyone getting a
   * chance to read it. That case does not call notify() at all any more -- the destination page
   * itself is the confirmation, the same reasoning _cloneEngagement, _purgeEngagement and
   * _discardDuplicate (engagement-detail.js) already apply to their own immediate redirects.
   * @param {string} message
   * @param {"success"|"error"} [kind]
   */
  notify(message, kind = "success") {
    ensureToaster().then(() => {
      window.dispatchEvent(new CustomEvent("peart-notify", { detail: { message, kind } }));
    });
  }
}
