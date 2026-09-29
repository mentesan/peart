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
 * PeartEvidenceLightbox is a read-only, full-resolution viewer for one piece of image evidence,
 * task U-11: the portal's own thumbnails (finding-detail.js's own _renderEvidence) render encolhida
 * and had no way to zoom into a dense screenshot. A rendition is already the client-facing version
 * with any redaction flattened destructively into the pixels (internal/report's own
 * GenerateRenditions); zooming in reveals no more than the thumbnail already shows at a larger size,
 * and this reads the exact same api.renditionURL(id) the thumbnail's own <img src> already uses.
 *
 * One instance is mounted once per page (finding-detail.js's own render()), reused for every
 * evidence item on it -- open() replaces whichever image was showing, the same shape
 * library-item-dialog.js's own open(source) already establishes for a single reusable native
 * <dialog>. showModal() gives focus trapping, Escape-to-close and focus return to the trigger for
 * free; only the backdrop click (dialog's own click handler, closing when event.target is the
 * <dialog> element itself rather than something inside it, since a real backdrop click never
 * targets a descendant) is this component's own responsibility.
 *
 * @element peart-evidence-lightbox
 */
export class PeartEvidenceLightbox extends BaseElement {
  static properties = {
    _src: { state: true },
    _alt: { state: true },
    _label: { state: true },
    _zoom: { state: true },
  };

  constructor() {
    super();
    this._src = "";
    this._alt = "";
    this._label = "";
    this._zoom = 100;
  }

  /**
   * Opens the lightbox on one image: src and alt come straight from the trigger's own thumbnail
   * (finding-detail.js), so the lightbox always shows the same image, described the same way, only
   * larger. label is the dialog's own aria-label -- the evidence's caption, or a generic fallback
   * the caller already resolved (findingDetail.evidenceAlt), never computed here.
   * @param {{src: string, alt: string, label: string}} args
   */
  async open({ src, alt, label }) {
    this._src = src;
    this._alt = alt;
    this._label = label;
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
        aria-label=${this._label}
        @click=${(/** @type {MouseEvent} */ e) => {
          if (e.target === e.currentTarget) this._close();
        }}
      >
        <div class="peart-evidence-lightbox-toolbar">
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
            src=${this._src}
            alt=${this._alt}
          >
        </div>
      </dialog>
    `;
  }
}
customElements.define("peart-evidence-lightbox", PeartEvidenceLightbox);
