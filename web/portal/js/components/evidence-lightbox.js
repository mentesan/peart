// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "/js/base.js";

// ZOOM_LEVELS mirrors web/js/components/evidence-annotator.js's own constant of the same name --
// replicated, not imported: ADR 0007, the portal shares no code with the internal surface, only the
// same locales/*.json catalogue files and tokens.css. Fixed steps, not a free-form slider, so every
// level is a static CSS class (.peart-evidence-lightbox-image--zoom-N) rather than a value computed
// into an inline style attribute, which CLAUDE.md's own CSP invariant (no style generated from data)
// rules out regardless of whether the value itself is trusted.
const ZOOM_LEVELS = [50, 75, 100, 150, 200];

/**
 * PeartEvidenceLightbox is a read-only, full-resolution viewer for the image evidence of one
 * finding, task U-11: the portal's own thumbnails (finding-detail.js's own _renderEvidence) render
 * encolhida and had no way to zoom into a dense screenshot. A rendition is already the client-facing version
 * with any redaction flattened destructively into the pixels (internal/report's own
 * GenerateRenditions); zooming in reveals no more than the thumbnail already shows at a larger size,
 * and this reads the exact same api.renditionURL(id) the thumbnail's own <img src> already uses.
 *
 * One instance is mounted once per page (finding-detail.js's own render()), reused for every
 * evidence block on it -- open() replaces the whole collection it is showing, the same shape
 * library-item-dialog.js's own open(source) already establishes for a single reusable native
 * <dialog>. It walks that collection without closing (task
 * THE-LIGHTBOX-WALKS-THE-EVIDENCE-OF-THE-FINDING), which is what a finding with five screenshots
 * needs and what reopening the dialog five times, losing the zoom each time, was costing. showModal() gives focus trapping, Escape-to-close and focus return to the trigger for
 * free; only the backdrop click (dialog's own click handler, closing when event.target is the
 * <dialog> element itself rather than something inside it, since a real backdrop click never
 * targets a descendant) is this component's own responsibility.
 *
 * @element peart-evidence-lightbox
 */
export class PeartEvidenceLightbox extends BaseElement {
  static properties = {
    _items: { state: true },
    _index: { state: true },
    _zoom: { state: true },
  };

  constructor() {
    super();
    /**
     * The image evidence of the finding on screen, and which one is showing. The caller owns this
     * list: the finding screen already has it and already knows which thumbnail was activated, so
     * the lightbox receives the collection and the position and fetches nothing. It stays a viewer
     * and does not learn the API (task THE-LIGHTBOX-WALKS-THE-EVIDENCE-OF-THE-FINDING).
     * @type {{src: string, alt: string, label: string}[]}
     */
    this._items = [];
    this._index = 0;
    this._zoom = 100;
  }

  /** The item on screen, or an empty one before the first open. */
  get _current() {
    return this._items[this._index] ?? { src: "", alt: "", label: "" };
  }

  /**
   * Opens the lightbox on one image of a collection. src and alt come straight from the triggers'
   * own thumbnails (finding-detail.js), so the lightbox always shows the same images, described the
   * same way, only larger. label is the dialog's own aria-label -- the evidence's caption, or a
   * generic fallback the caller already resolved (findingDetail.evidenceAlt), never computed here.
   *
   * The whole collection arrives so that a reader with five pieces of evidence can walk them without
   * closing the dialog five times and losing the zoom on every return. On a screen whose entire
   * purpose is looking at proof, that was friction in the most expensive place.
   * @param {{items: {src: string, alt: string, label: string}[], index?: number}} args
   */
  async open({ items, index = 0 }) {
    this._items = items;
    this._index = Math.min(Math.max(index, 0), Math.max(items.length - 1, 0));
    this._zoom = 100;
    // The image's own src must already be in the DOM before showModal opens the dialog, or the
    // previous image (or nothing at all, on first open) would flash briefly.
    await this.updateComplete;
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-evidence-lightbox");
    dialog?.showModal();
  }

  _close() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-evidence-lightbox");
    dialog?.close();
  }

  /**
   * Moves to the neighbouring image. Stops at the ends rather than wrapping, and the control that
   * would do nothing is disabled -- the same end-of-travel convention the zoom buttons beside it
   * already use. Two different conventions inside one box would be worse than either.
   *
   * The zoom returns to 100%. Two pieces of evidence rarely share dimensions, and keeping the
   * previous level makes the next one open cropped without anyone having asked for that.
   * @param {number} direction 1 for the next image, -1 for the previous.
   */
  async _step(direction) {
    const next = this._index + direction;
    if (next < 0 || next >= this._items.length) return;
    this._index = next;
    this._zoom = 100;
    await this.updateComplete;
    this._keepFocusReachable();
  }

  /**
   * Moves focus off a control that has just disabled itself under it.
   *
   * A disabled button keeps the focus in Chrome and stops receiving events altogether, so a reader
   * who reached the last image with the keyboard would find the arrows, and Escape, dead: the keys
   * are dispatched to the focused node, and that node no longer listens. Stepping to an end is the
   * ordinary way to finish reading a series, which makes this the ordinary way to get stuck.
   *
   * The dialog itself takes the focus, so the keydown handler is reachable again and the native
   * Escape behaviour is intact; it carries tabindex="-1" because a <dialog> is not focusable on its
   * own. The other direction's button is deliberately not chosen instead: moving focus to a control
   * the reader did not ask for would have the next Enter press walk them backwards.
   */
  _keepFocusReachable() {
    const active = document.activeElement;
    if (!(active instanceof HTMLButtonElement) || !active.disabled) return;
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-evidence-lightbox");
    dialog?.focus();
  }

  /** @param {KeyboardEvent} event */
  _onKeyDown(event) {
    if (event.key === "ArrowRight") {
      this._step(1);
    } else if (event.key === "ArrowLeft") {
      this._step(-1);
    } else {
      return;
    }
    // Escape stays the dialog's own, which closes and returns focus to the trigger; only the arrows
    // are handled here, and only when they did something.
    event.preventDefault();
  }

  /** @param {number} direction 1 to zoom in, -1 to zoom out, clamped at ZOOM_LEVELS's own ends. */
  _stepZoom(direction) {
    const index = ZOOM_LEVELS.indexOf(this._zoom);
    const next = ZOOM_LEVELS[index + direction];
    if (next !== undefined) this._zoom = next;
  }

  render() {
    return html`
      <dialog
        class="peart-evidence-lightbox"
        tabindex="-1"
        aria-label=${this._current.label}
        @keydown=${this._onKeyDown}
        @click=${(/** @type {MouseEvent} */ e) => {
          if (e.target === e.currentTarget) this._close();
        }}
      >
        <div class="peart-evidence-lightbox-toolbar">
          ${this._items.length > 1 ? html`
            <span class="peart-evidence-walk">
              <button
                type="button"
                class="peart-button peart-button--secondary peart-evidence-previous"
                aria-label=${this.t("findingDetail.evidencePrevious")}
                ?disabled=${this._index === 0}
                @click=${() => this._step(-1)}
              >
                ‹
              </button>
              <span class="peart-evidence-position">
                ${this.t("findingDetail.evidencePosition")
                  .replace("{n}", String(this._index + 1))
                  .replace("{total}", String(this._items.length))}
              </span>
              <button
                type="button"
                class="peart-button peart-button--secondary peart-evidence-next"
                aria-label=${this.t("findingDetail.evidenceNext")}
                ?disabled=${this._index === this._items.length - 1}
                @click=${() => this._step(1)}
              >
                ›
              </button>
            </span>
          ` : ""}
          <span class="peart-evidence-zoom">
            <button
              type="button"
              class="peart-button peart-button--secondary peart-evidence-zoom-out"
              aria-label=${this.t("evidenceAnnotator.zoomOutButton")}
              ?disabled=${this._zoom === ZOOM_LEVELS[0]}
              @click=${() => this._stepZoom(-1)}
            >
              −
            </button>
            <span class="peart-evidence-zoom-level">${this._zoom}%</span>
            <button
              type="button"
              class="peart-button peart-button--secondary peart-evidence-zoom-in"
              aria-label=${this.t("evidenceAnnotator.zoomInButton")}
              ?disabled=${this._zoom === ZOOM_LEVELS[ZOOM_LEVELS.length - 1]}
              @click=${() => this._stepZoom(1)}
            >
              +
            </button>
          </span>
          <button type="button" class="peart-button peart-button--secondary" @click=${this._close}>
            ${this.t("common.close")}
          </button>
        </div>
        <div class="peart-evidence-lightbox-viewport">
          <img
            class="peart-evidence-lightbox-image peart-evidence-lightbox-image--zoom-${this._zoom}"
            src=${this._current.src}
            alt=${this._current.alt}
          >
        </div>
      </dialog>
    `;
  }
}
customElements.define("peart-evidence-lightbox", PeartEvidenceLightbox);
