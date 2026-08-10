// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { t } from "../i18n.js";
import "./list-state.js";

/** @typedef {import("../api.js").AnnotationShape} AnnotationShape */

/** @returns {Record<string, string>} */
function toolLabels() {
  return {
    rect: t("evidenceAnnotator.toolRect"),
    arrow: t("evidenceAnnotator.toolArrow"),
    text: t("evidenceAnnotator.toolText"),
    redaction: t("evidenceAnnotator.toolRedaction"),
  };
}

/**
 * PeartEvidenceAnnotator is task 8.10's component: docs/ux-flows.md section 4, steps 5-6 --
 * evidence attached by pasting from the clipboard ("colar é o caminho principal: o pentester tem a
 * captura de tela no clipboard"), then annotated with rectangles, arrows, text and redaction.
 *
 * The plan's own acceptance line -- "tarja marcada como redação, não como retângulo" -- is why
 * there are four distinct tool buttons, not three: a redaction is drawn exactly like a rectangle
 * (drag a box) but is created with `type: "redaction"`, never `type: "rect"`, because the two mean
 * completely different things downstream. CLAUDE.md's own "armadilhas conhecidas" names the failure
 * this guards against directly: "tarja removível... sobreposição em camada entrega a credencial sob
 * o retângulo preto." Publication flattens a redaction shape destructively into the delivered
 * rendition; a plain rect is only ever drawn on top, visible or not. Getting the type wrong here is
 * not a cosmetic bug, it is a credential leak, so this component never lets the two share a code
 * path that could blur which one a drawn box becomes.
 *
 * @element peart-evidence-annotator
 * @attr {string} finding-id
 */
export class PeartEvidenceAnnotator extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    _status: { state: true },
    _errorMessage: { state: true },
    _items: { state: true },
    _uploading: { state: true },
    _selectedId: { state: true },
    _tool: { state: true },
    _color: { state: true },
    _shapes: { state: true },
    _savedShapes: { state: true },
    _saving: { state: true },
    _saveError: { state: true },
  };

  constructor() {
    super();
    this.findingId = "";
    this._status = "loading";
    this._errorMessage = "";
    /** @type {Array<import("../api.js").Evidence>} */
    this._items = [];
    this._uploading = false;
    this._selectedId = "";
    this._tool = "rect";
    this._color = "#ff0000";
    /** @type {AnnotationShape[]} */
    this._shapes = [];
    /** @type {AnnotationShape[]} */
    this._savedShapes = [];
    this._saving = false;
    this._saveError = "";
    /** @type {HTMLImageElement | null} */
    this._image = null;
    /** @type {{x: number, y: number} | null} */
    this._dragStart = null;
    /** @type {AnnotationShape | null} */
    this._drawingShape = null;
  }

  async connectedCallback() {
    // Awaited, not fire-and-forget: _load's own "no id" branch calls this.t() straight away,
    // outside render(), so it needs the same catalog-ready guarantee BaseElement gives render()
    // itself -- see BaseElement.connectedCallback's own doc comment.
    await super.connectedCallback();
    if (!this.findingId) {
      this.findingId = new URLSearchParams(location.search).get("id") || "";
    }
    this._load();
  }

  updated() {
    this._redrawCanvas();
  }

  async _load() {
    if (!this.findingId) {
      this._status = "error";
      this._errorMessage = this.t("findingEditor.noneSelected");
      return;
    }
    this._status = "loading";
    try {
      this._items = await api.listEvidence(this.findingId);
      this._status = "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = err && err.detail ? err.detail : this.t("evidenceAnnotator.loadError");
    }
  }

  /** @param {ClipboardEvent} event */
  async _handlePaste(event) {
    const items = event.clipboardData ? Array.from(event.clipboardData.items) : [];
    const imageItem = items.find((item) => item.type.startsWith("image/"));
    if (!imageItem) return;
    event.preventDefault();
    const file = imageItem.getAsFile();
    if (!file) return;

    this._uploading = true;
    this._errorMessage = "";
    try {
      const created = await api.uploadEvidence(this.findingId, file);
      this._items = [...this._items, created];
    } catch (err) {
      this._errorMessage = err && err.detail ? err.detail : this.t("evidenceAnnotator.uploadError");
    } finally {
      this._uploading = false;
    }
  }

  /** @param {import("../api.js").Evidence} item */
  _selectEvidence(item) {
    this._selectedId = item.id;
    this._shapes = [...item.shapes];
    this._savedShapes = [...item.shapes];
    this._saveError = "";
    this._image = null;
    // A same-origin URL the browser loads directly, not a fetched Blob turned into an object URL:
    // CSP's img-src 'self' (docs/security.md section 11) does not permit a blob: source, only this
    // does. See api.js's own evidenceContentURL doc comment.
    const img = new Image();
    img.onload = () => {
      this._image = img;
      this.requestUpdate();
    };
    img.onerror = () => {
      this._saveError = this.t("evidenceAnnotator.imageLoadError");
      this.requestUpdate();
    };
    img.src = api.evidenceContentURL(item.id);
  }

  _closeCanvas() {
    this._selectedId = "";
    this._image = null;
    this._shapes = [];
    this._savedShapes = [];
  }

  /** @param {string} tool */
  _setTool(tool) {
    this._tool = tool;
  }

  get _isDirty() {
    return JSON.stringify(this._shapes) !== JSON.stringify(this._savedShapes);
  }

  async _saveAnnotation() {
    this._saving = true;
    this._saveError = "";
    try {
      const updated = await api.setEvidenceAnnotation(this._selectedId, this._shapes);
      this._items = this._items.map((item) => (item.id === updated.id ? updated : item));
      this._savedShapes = [...updated.shapes];
      this._shapes = [...updated.shapes];
    } catch (err) {
      this._saveError = err && err.detail ? err.detail : this.t("evidenceAnnotator.saveError");
    } finally {
      this._saving = false;
    }
  }

  /** @param {number} index */
  _removeShape(index) {
    this._shapes = this._shapes.filter((_, i) => i !== index);
  }

  /** @param {MouseEvent} event @returns {{x: number, y: number}} */
  _canvasPoint(event) {
    const canvas = /** @type {HTMLCanvasElement} */ (this.querySelector(".peart-evidence-canvas"));
    const rect = canvas.getBoundingClientRect();
    const scaleX = canvas.width / rect.width;
    const scaleY = canvas.height / rect.height;
    return { x: (event.clientX - rect.left) * scaleX, y: (event.clientY - rect.top) * scaleY };
  }

  /** @param {MouseEvent} event */
  _onCanvasMouseDown(event) {
    const point = this._canvasPoint(event);
    if (this._tool === "text") {
      const text = window.prompt(this.t("evidenceAnnotator.textPrompt"));
      if (text) {
        this._shapes = [...this._shapes, { type: "text", x: point.x, y: point.y, text, color: this._color }];
      }
      return;
    }
    this._dragStart = point;
    this._drawingShape = { type: this._tool, x: point.x, y: point.y, width: 0, height: 0, x2: point.x, y2: point.y, color: this._color };
  }

  /** @param {MouseEvent} event */
  _onCanvasMouseMove(event) {
    if (!this._dragStart || !this._drawingShape) return;
    const point = this._canvasPoint(event);
    if (this._tool === "arrow") {
      this._drawingShape = { ...this._drawingShape, x2: point.x, y2: point.y };
    } else {
      this._drawingShape = {
        ...this._drawingShape,
        x: Math.min(this._dragStart.x, point.x),
        y: Math.min(this._dragStart.y, point.y),
        width: Math.abs(point.x - this._dragStart.x),
        height: Math.abs(point.y - this._dragStart.y),
      };
    }
    this._redrawCanvas();
  }

  _onCanvasMouseUp() {
    if (!this._dragStart || !this._drawingShape) {
      this._dragStart = null;
      this._drawingShape = null;
      return;
    }
    const shape = this._drawingShape;
    const degenerate =
      this._tool === "arrow" ? shape.x === shape.x2 && shape.y === shape.y2 : (shape.width ?? 0) < 2 || (shape.height ?? 0) < 2;
    this._dragStart = null;
    this._drawingShape = null;
    if (!degenerate) {
      this._shapes = [...this._shapes, shape];
    } else {
      this.requestUpdate();
    }
  }

  _redrawCanvas() {
    const canvas = /** @type {HTMLCanvasElement | null} */ (this.querySelector(".peart-evidence-canvas"));
    if (!canvas || !this._image) return;
    canvas.width = this._image.naturalWidth;
    canvas.height = this._image.naturalHeight;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(this._image, 0, 0);
    for (const shape of this._shapes) this._drawShape(ctx, shape);
    if (this._drawingShape) this._drawShape(ctx, this._drawingShape);
  }

  /** @param {CanvasRenderingContext2D} ctx @param {AnnotationShape} shape */
  _drawShape(ctx, shape) {
    const color = shape.color || "#ff0000";
    ctx.strokeStyle = color;
    ctx.fillStyle = color;
    ctx.lineWidth = 3;
    if (shape.type === "rect") {
      ctx.strokeRect(shape.x ?? 0, shape.y ?? 0, shape.width ?? 0, shape.height ?? 0);
    } else if (shape.type === "redaction") {
      // Filled solid, not merely outlined: this is what publication flattens destructively into the
      // rendition. A pentester previewing here must see the same opaque cover the client will.
      ctx.fillRect(shape.x ?? 0, shape.y ?? 0, shape.width ?? 0, shape.height ?? 0);
    } else if (shape.type === "arrow") {
      this._drawArrow(ctx, shape.x ?? 0, shape.y ?? 0, shape.x2 ?? 0, shape.y2 ?? 0);
    } else if (shape.type === "text") {
      ctx.font = "20px sans-serif";
      ctx.fillText(shape.text || "", shape.x ?? 0, shape.y ?? 0);
    }
  }

  /** @param {CanvasRenderingContext2D} ctx */
  _drawArrow(ctx, x1, y1, x2, y2) {
    ctx.beginPath();
    ctx.moveTo(x1, y1);
    ctx.lineTo(x2, y2);
    ctx.stroke();
    const angle = Math.atan2(y2 - y1, x2 - x1);
    const headLen = 14;
    ctx.beginPath();
    ctx.moveTo(x2, y2);
    ctx.lineTo(x2 - headLen * Math.cos(angle - Math.PI / 6), y2 - headLen * Math.sin(angle - Math.PI / 6));
    ctx.lineTo(x2 - headLen * Math.cos(angle + Math.PI / 6), y2 - headLen * Math.sin(angle + Math.PI / 6));
    ctx.closePath();
    ctx.fill();
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("evidenceAnnotator.loading")}></peart-list-state>`;
    }
    if (this._status === "error") {
      return html`<peart-list-state state="error" message=${this._errorMessage} @peart-retry=${this._load}></peart-list-state>`;
    }
    return html`
      <div
        class="peart-evidence-paste-zone"
        tabindex="0"
        @paste=${this._handlePaste}
      >
        ${this._uploading ? this.t("evidenceAnnotator.uploading") : this.t("evidenceAnnotator.pasteHint")}
      </div>
      ${this._errorMessage ? html`<p class="peart-field-error">${this._errorMessage}</p>` : ""}

      ${this._items.length === 0
        ? html`<peart-list-state state="empty" message=${this.t("evidenceAnnotator.empty")}></peart-list-state>`
        : html`
            <ul class="peart-evidence-list">
              ${this._items.map(
                (item) => html`
                  <li class="peart-evidence-item">
                    <span>${item.original_filename || item.kind}</span>
                    ${item.has_annotation
                      ? html`<span class="peart-evidence-annotated-badge">${this.t("evidenceAnnotator.annotatedBadge")}</span>`
                      : ""}
                    ${item.kind === "image"
                      ? html`<button
                          type="button"
                          class="peart-button peart-button--secondary peart-evidence-annotate"
                          @click=${() => this._selectEvidence(item)}
                        >
                          ${this.t("evidenceAnnotator.annotateButton")}
                        </button>`
                      : ""}
                  </li>
                `,
              )}
            </ul>
          `}

      ${this._selectedId ? this._renderCanvas() : ""}
    `;
  }

  _renderCanvas() {
    const tools = toolLabels();
    return html`
      <div class="peart-evidence-canvas-wrap">
        <div class="peart-evidence-toolbar">
          ${Object.entries(tools).map(
            ([tool, label]) => html`
              <button
                type="button"
                class="peart-button ${this._tool === tool ? "peart-button--primary" : "peart-button--secondary"} peart-evidence-tool-${tool}"
                @click=${() => this._setTool(tool)}
              >
                ${label}
              </button>
            `,
          )}
          <input
            type="color"
            .value=${this._color}
            @input=${(/** @type {Event} */ e) => (this._color = /** @type {HTMLInputElement} */ (e.target).value)}
          />
        </div>

        <canvas
          class="peart-evidence-canvas"
          @mousedown=${this._onCanvasMouseDown}
          @mousemove=${this._onCanvasMouseMove}
          @mouseup=${this._onCanvasMouseUp}
        ></canvas>

        <ul class="peart-evidence-shape-list">
          ${this._shapes.map(
            (shape, i) => html`
              <li>
                ${tools[shape.type] ?? shape.type}
                <button type="button" class="peart-button peart-button--secondary" @click=${() => this._removeShape(i)}>
                  ${this.t("common.remove")}
                </button>
              </li>
            `,
          )}
        </ul>

        ${this._saveError ? html`<p class="peart-field-error">${this._saveError}</p>` : ""}

        <div class="peart-evidence-canvas-actions">
          <span class="peart-finding-dirty-indicator">${this._isDirty ? this.t("findingEditor.dirty") : this.t("findingEditor.clean")}</span>
          <button
            type="button"
            class="peart-button peart-button--primary peart-evidence-save"
            ?disabled=${this._saving}
            @click=${this._saveAnnotation}
          >
            ${this._saving ? this.t("common.saving") : this.t("evidenceAnnotator.saveAnnotations")}
          </button>
          <button type="button" class="peart-button peart-button--secondary" @click=${this._closeCanvas}>
            ${this.t("common.close")}
          </button>
        </div>
      </div>
    `;
  }
}

customElements.define("peart-evidence-annotator", PeartEvidenceAnnotator);
