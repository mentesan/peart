// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { t } from "../i18n.js";
import "./list-state.js";

/** @typedef {import("../api.js").AnnotationShape} AnnotationShape */

// UNDO_LIMIT bounds _undoStack: an unbounded stack in a long annotation session would grow without
// end, the same concern this task's own operator raised first ("podemos trabalhar com número
// limitado de desfazer, se for um problema"). 20 steps is generous for the handful of shapes a
// single screenshot usually gets.
const UNDO_LIMIT = 20;

// ZOOM_LEVELS is the canvas's own discrete set of display sizes, a percentage of the image's
// natural resolution -- fixed steps, not a free-form slider, keep every level a static CSS class
// (.peart-evidence-canvas--zoom-N) rather than a value computed into an inline style attribute,
// which CLAUDE.md's own CSP invariant (no style generated from data) rules out regardless of
// whether the value itself is trusted. 100 is always one of the levels: it is _zoom's own default,
// and _canvasPoint's mapping from displayed to natural pixels already tolerates any of these sizes
// unchanged, since it reads the canvas's actual post-transform bounding box rather than assuming
// a 1:1 scale.
const ZOOM_LEVELS = [50, 75, 100, 150, 200];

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
 * Task 13.1 adds undo: _undoStack holds a bounded history of _shapes snapshots, one pushed before
 * every mutation (a shape drawn, text placed, a shape removed), popped by the toolbar's own Undo
 * button. Redo is deliberately not implemented -- it was not asked for, and a second, inverse stack
 * with no real caller yet is exactly the speculative generalisation CLAUDE.md's own protocol rules
 * out.
 *
 * Task 22's own read-only mode (`readonly`) drops the paste zone and every mutating control --
 * annotate/delete on each item, the whole toolbar (tool picker, color, undo, save) inside the
 * canvas -- for the findings-list.js inline "expand" preview, which shows a finding the way it
 * would read in the final report and must not offer an editing surface a pure preview cannot back
 * (the same fields-are-read-only rule the preview already applies to title/summary/etc.). Zoom and
 * the thumbnail click into the canvas both stay: reviewing an already-placed screenshot at full size
 * is still "reading" the finding, not editing it. _onCanvasMouseDown returning early is what makes
 * clicking or dragging on the canvas inert instead of starting a shape, since mousemove/mouseup only
 * ever act on a drag _onCanvasMouseDown itself started.
 *
 * Collapsed by default in every writable mount, reported directly as clutter on an otherwise plain
 * finding page (superseding task 16.6's original "visible by default"): the paste zone itself is the
 * one part that never collapses, since pasting -- including the very first paste on a brand new
 * finding, before anything else has been touched -- has to stay possible with zero clicks first, and
 * a successful paste always reveals whatever it just attached regardless of the resting state
 * (_handlePaste's own `this._hidden = false`). readonly mode is the one exception to the new default,
 * unchanged from before: the findings-list.js "Expand" preview already is the deliberate "show me the
 * evidence" action, so collapsing it again on top would just be a second click for the same intent.
 *
 * @element peart-evidence-annotator
 * @attr {string} finding-id
 * @attr {boolean} readonly
 */
export class PeartEvidenceAnnotator extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    readonly: { type: Boolean },
    _status: { state: true },
    _errorMessage: { state: true },
    _items: { state: true },
    _uploading: { state: true },
    _hidden: { state: true },
    _layout: { state: true },
    _selectedId: { state: true },
    _zoom: { state: true },
    _tool: { state: true },
    _color: { state: true },
    _shapes: { state: true },
    _savedShapes: { state: true },
    _undoStack: { state: true },
    _saving: { state: true },
    _saveError: { state: true },
  };

  constructor() {
    super();
    this.findingId = "";
    this.readonly = false;
    this._status = "loading";
    this._errorMessage = "";
    /** @type {Array<import("../api.js").Evidence>} */
    this._items = [];
    this._uploading = false;
    // Real value set in connectedCallback, once the readonly attribute (present in the initial
    // markup, if at all) has actually applied -- see that method's own doc comment for why.
    this._hidden = false;
    /** @type {"row"|"column"} */
    this._layout = "row";
    this._selectedId = "";
    this._zoom = 100;
    this._tool = "rect";
    this._color = "#ff0000";
    /** @type {AnnotationShape[]} */
    this._shapes = [];
    /** @type {AnnotationShape[]} */
    this._savedShapes = [];
    /** @type {AnnotationShape[][]} */
    this._undoStack = [];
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
    // Collapsed by default in every writable mount (create and edit): opening a finding no longer
    // shows a wall of evidence UI unasked for, reported directly as clutter. readonly mounts (the
    // findings-list.js "Expand" report-style preview) are the one exception, kept exactly as before
    // -- reaching that view is already the deliberate "show me the evidence" action, so collapsing
    // it again on top would be a second click for the same intent. this.readonly is trustworthy
    // here specifically because connectedCallback, unlike the constructor, runs after Lit has
    // already applied any readonly attribute present in the initial markup.
    this._hidden = !this.readonly;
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
      this._errorMessage = api.apiErrorMessage(err, this.t("evidenceAnnotator.loadError"));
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
      // A paste always reveals whatever it just attached, even from the now-collapsed-by-default
      // state: the pentester acted on this specific screenshot moments ago, so hiding the result of
      // their own action would be surprising regardless of whatever the section's resting state is.
      this._hidden = false;
      // Task 16.6: a pasted screenshot opens straight into the canvas, the same as clicking
      // "Annotate" would -- no reason to make the pentester take a second action on evidence they
      // just placed on the clipboard specifically to attach and mark up.
      if (created.kind === "image") this._selectEvidence(created);
    } catch (err) {
      this._errorMessage = api.apiErrorMessage(err, this.t("evidenceAnnotator.uploadError"));
    } finally {
      this._uploading = false;
    }
  }

  /** @param {import("../api.js").Evidence} item */
  _selectEvidence(item) {
    this._selectedId = item.id;
    this._zoom = 100;
    this._shapes = [...item.shapes];
    this._savedShapes = [...item.shapes];
    this._undoStack = [];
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
    this._undoStack = [];
  }

  /** DELETE /evidence/{id} existed, tested, since task 8.10's own upload/annotate work -- nothing
   * anywhere ever called it. @param {import("../api.js").Evidence} item */
  async _deleteEvidence(item) {
    if (!window.confirm(this.t("evidenceAnnotator.deleteConfirm"))) return;
    this._errorMessage = "";
    try {
      await api.deleteEvidence(item.id);
      this._items = this._items.filter((i) => i.id !== item.id);
      if (this._selectedId === item.id) this._closeCanvas();
    } catch (err) {
      this._errorMessage = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    }
  }

  // _pushUndo snapshots the current _shapes onto the undo stack before a mutation is applied, so
  // _undo can restore exactly that snapshot later. Called once per mutation, never per mouse event:
  // _onCanvasMouseMove redraws the in-progress shape continuously but only _onCanvasMouseUp commits
  // it to _shapes, which is the only moment worth an undo step.
  _pushUndo() {
    const stack = [...this._undoStack, this._shapes];
    this._undoStack = stack.length > UNDO_LIMIT ? stack.slice(stack.length - UNDO_LIMIT) : stack;
  }

  _undo() {
    if (this._undoStack.length === 0) return;
    const previous = this._undoStack[this._undoStack.length - 1];
    this._undoStack = this._undoStack.slice(0, -1);
    this._shapes = previous;
  }

  /** @param {string} tool */
  _setTool(tool) {
    this._tool = tool;
  }

  _toggleHidden() {
    this._hidden = !this._hidden;
  }

  _toggleLayout() {
    this._layout = this._layout === "row" ? "column" : "row";
  }

  /** @param {number} direction 1 to zoom in, -1 to zoom out, clamped at ZOOM_LEVELS's own ends. */
  _stepZoom(direction) {
    const index = ZOOM_LEVELS.indexOf(this._zoom);
    const next = ZOOM_LEVELS[index + direction];
    if (next !== undefined) this._zoom = next;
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
      this._saveError = api.apiErrorMessage(err, this.t("evidenceAnnotator.saveError"));
    } finally {
      this._saving = false;
    }
  }

  /** @param {number} index */
  _removeShape(index) {
    this._pushUndo();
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
    if (this.readonly) return;
    const point = this._canvasPoint(event);
    if (this._tool === "text") {
      const text = window.prompt(this.t("evidenceAnnotator.textPrompt"));
      if (text) {
        this._pushUndo();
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
      this._pushUndo();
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
      <div class="peart-evidence-header">
        <button
          type="button"
          class="peart-button peart-button--secondary peart-evidence-toggle-hidden"
          aria-expanded=${!this._hidden}
          @click=${this._toggleHidden}
        >
          ${this._hidden ? this.t("evidenceAnnotator.showButton") : this.t("evidenceAnnotator.hideButton")}
        </button>
        ${this.readonly
          ? ""
          : html`
              <div
                class="peart-evidence-paste-zone"
                tabindex="0"
                @paste=${this._handlePaste}
              >
                ${this._uploading ? this.t("evidenceAnnotator.uploading") : this.t("evidenceAnnotator.pasteHint")}
              </div>
            `}
        ${!this._hidden && this._items.length > 1
          ? html`<button
              type="button"
              class="peart-button peart-button--secondary peart-evidence-toggle-layout"
              @click=${this._toggleLayout}
            >
              ${this._layout === "row" ? this.t("evidenceAnnotator.stackButton") : this.t("evidenceAnnotator.sideBySideButton")}
            </button>`
          : ""}
      </div>

      ${this._errorMessage ? html`<p class="peart-field-error">${this._errorMessage}</p>` : ""}

      ${this._hidden
        ? ""
        : html`
            ${this._renderAnnotationArea()}
            ${this._items.length === 0
              ? html`<peart-list-state state="empty" message=${this.t("evidenceAnnotator.empty")}></peart-list-state>`
              : html`
                  <ul class="peart-evidence-list peart-evidence-list--${this._layout}">
                    ${this._items.map(
                      (item) => html`
                        <li class="peart-evidence-item">
                          ${item.kind === "image"
                            ? html`<img
                                class="peart-evidence-thumb"
                                src="${api.evidenceContentURL(item.id)}"
                                alt=${item.original_filename || item.kind}
                                @click=${() => this._selectEvidence(item)}
                              >`
                            : ""}
                          <span class="peart-evidence-item-meta">
                            <span>${item.original_filename || item.kind}</span>
                            ${item.has_annotation
                              ? html`<span class="peart-evidence-annotated-badge">${this.t("evidenceAnnotator.annotatedBadge")}</span>`
                              : ""}
                            ${this.readonly
                              ? ""
                              : html`
                                  <span class="peart-evidence-item-actions">
                                    ${item.kind === "image"
                                      ? html`<button
                                          type="button"
                                          class="peart-button peart-button--secondary peart-evidence-annotate"
                                          @click=${() => this._selectEvidence(item)}
                                        >
                                          ${this.t("evidenceAnnotator.annotateButton")}
                                        </button>`
                                      : ""}
                                    <button
                                      type="button"
                                      class="peart-button peart-button--secondary peart-evidence-delete"
                                      @click=${() => this._deleteEvidence(item)}
                                    >
                                      ${this.t("evidenceAnnotator.deleteButton")}
                                    </button>
                                  </span>
                                `}
                          </span>
                        </li>
                      `,
                    )}
                  </ul>
                `}
          `}
    `;
  }

  /** The stacked picker on the left is what a pasted screenshot is selected into, and what lets a
   * pentester switch which one they are annotating without ever leaving the canvas -- separate from
   * the fuller item list below (filenames, the annotated badge, delete), which stays exactly what it
   * was; this is a second, purpose-built list, not that one reflowed sideways. Rendered ahead of that
   * fuller list (reported directly: paste, then annotation, then the list, top to bottom) rather than
   * after it. Thumbnail only, no filename or delete button here: those actions already live in the
   * list below, and duplicating them here would be a second place to keep in sync with no benefit.
   * Non-image items never appear here since only images are annotatable at all (see the item list's
   * own `item.kind === "image"` guard on the Annotate button). readonly mode never reaches this at
   * all: _selectedId is only ever set through _selectEvidence, which readonly's own item list never
   * offers a control for. */
  _renderAnnotationArea() {
    if (!this._selectedId) return "";
    const imageItems = this._items.filter((item) => item.kind === "image");
    return html`
      <div class="peart-evidence-annotate-split">
        <ul class="peart-evidence-picker">
          ${imageItems.map(
            (item) => html`
              <li>
                <button
                  type="button"
                  class="peart-evidence-picker-item ${item.id === this._selectedId ? "peart-evidence-picker-item--selected" : ""}"
                  aria-pressed=${item.id === this._selectedId}
                  aria-label=${item.original_filename || item.kind}
                  @click=${() => this._selectEvidence(item)}
                >
                  <img
                    class="peart-evidence-picker-thumb"
                    src="${api.evidenceContentURL(item.id)}"
                    alt=${item.original_filename || item.kind}
                  >
                </button>
              </li>
            `,
          )}
        </ul>
        ${this._renderCanvas()}
      </div>
    `;
  }

  _renderCanvas() {
    const tools = toolLabels();
    return html`
      <div class="peart-evidence-canvas-wrap">
        <div class="peart-evidence-toolbar">
          ${this.readonly
            ? ""
            : html`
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
                <button
                  type="button"
                  class="peart-button peart-button--secondary peart-evidence-undo"
                  ?disabled=${this._undoStack.length === 0}
                  @click=${this._undo}
                >
                  ${this.t("evidenceAnnotator.undoButton")}
                </button>
              `}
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
        </div>

        <div class="peart-evidence-canvas-viewport">
          <canvas
            class="peart-evidence-canvas peart-evidence-canvas--zoom-${this._zoom}"
            @mousedown=${this._onCanvasMouseDown}
            @mousemove=${this._onCanvasMouseMove}
            @mouseup=${this._onCanvasMouseUp}
          ></canvas>
        </div>

        ${this.readonly
          ? ""
          : html`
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
            `}

        <div class="peart-evidence-canvas-actions">
          ${this.readonly
            ? ""
            : html`
                <span class="peart-finding-dirty-indicator">${this._isDirty ? this.t("findingEditor.dirty") : this.t("findingEditor.clean")}</span>
                <button
                  type="button"
                  class="peart-button peart-button--primary peart-evidence-save"
                  ?disabled=${this._saving}
                  @click=${this._saveAnnotation}
                >
                  ${this._saving ? this.t("common.saving") : this.t("evidenceAnnotator.saveAnnotations")}
                </button>
              `}
          <button type="button" class="peart-button peart-button--secondary" @click=${this._closeCanvas}>
            ${this.t("common.close")}
          </button>
        </div>
      </div>
    `;
  }
}

customElements.define("peart-evidence-annotator", PeartEvidenceAnnotator);
