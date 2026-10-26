// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { t } from "../i18n.js";
import "./list-state.js";
import { extractPastedImageFile } from "../evidence-paste.js";

/** @typedef {import("../api.js").AnnotationShape} AnnotationShape */

// UNDO_LIMIT bounds _undoStack: an unbounded stack in a long annotation session would grow without
// end, the same concern this task's own operator raised first ("podemos trabalhar com número
// limitado de desfazer, se for um problema"). 20 steps is generous for the handful of shapes a
// single screenshot usually gets.
const UNDO_LIMIT = 20;

// ZOOM_LEVELS is the canvas's own discrete set of display sizes, a percentage of the image's
// natural resolution -- fixed steps, not a free-form slider. The level is applied as the canvas's
// displayed width (see _applyZoom), not as a transform: a transform leaves the layout box at its
// original size, so the scrolling viewport never gains the area an enlarged image needs and its
// scrollbar cannot reach what overflows. 100 is always one of the levels: it is _zoom's own default,
// and _canvasPoint's mapping from displayed to natural pixels tolerates any of these sizes
// unchanged, since it reads the canvas's actual bounding box rather than assuming a 1:1 scale.
const ZOOM_LEVELS = [50, 75, 100, 150, 200];

/**
 * TOOL_ICONS are decoration beside each tool's own name, never instead of it: the four tools differ
 * in what they mean downstream (a redaction is destructive at publication, a rectangle is not), and
 * a glyph alone is not a place to say that. aria-hidden, so a screen reader reads the word only.
 */
const TOOL_ICONS = { rect: "\u25ad", arrow: "\u2197", text: "T", redaction: "\u25ae" };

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
 * Reported directly, twice: the paste zone used to render as this element's own full-width block above
 * everything else, which was both too large and never in the exact spot either host page wanted it.
 * It is the writable host's own to render, wherever it wants, wired to this element's public
 * uploadFile(file) -- see that method's doc comment.
 *
 * Whether the section is open is this element's own (task EVIDENCE-HEADING-DISCLOSURE). It draws the
 * section's heading, and the heading is the control: one place that both shows and changes the state.
 * It used to be the editor's, pushed down on every render, with a toggle in the drawer footer and a
 * second one here for readonly mounts; a write from anywhere else was undone by the next push. A host
 * picks the initial state with the `collapsed` attribute at mount, and reveals the section later by
 * setting `collapsed` to false or calling reveal() -- a write that now stays written.
 *
 * @element peart-evidence-annotator
 * @attr {string} finding-id
 * @attr {boolean} readonly
 * @attr {boolean} collapsed
 */
export class PeartEvidenceAnnotator extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    readonly: { type: Boolean },
    // The initial state is the host's, set once as an attribute at mount; from then on it is this
    // element's, changed by its own heading -- see the class doc comment.
    collapsed: { type: Boolean },
    _status: { state: true },
    _errorMessage: { state: true },
    _items: { state: true },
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
    _pasteBusy: { state: true },
  };

  constructor() {
    super();
    this.findingId = "";
    this.readonly = false;
    this.collapsed = false;
    this._status = "loading";
    this._errorMessage = "";
    /** @type {Array<import("../api.js").Evidence>} */
    this._items = [];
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
    this._pasteBusy = false;
    // null, not "": "connectedCallback has not loaded anything yet", which is what keeps
    // _followFindingId out of the way until the mount's own first _load has run. See both.
    /** @type {string | null} */
    this._loadedFindingId = null;
    this._switching = false;
    this._switchBlocked = false;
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
    // Unconditional rather than gated on a changed-properties entry, and the id comparison inside is
    // the real guard: a switch this element refused because the drawing would not save has to be able
    // to resume later, when the pentester's own Save finally succeeds -- and that success is a state
    // change in which findingId did not change at all.
    this._followFindingId();
    this._redrawCanvas();
    this._applyZoom();
    this._resetViewportOnEvidenceChange();
    // A native <dialog> shown with showModal(), like every other drawer in this product, and a side
    // panel rather than a centred modal (task EDITOR-ADJUST): it opens over the finding drawer, which
    // the top layer stacks for free, and it brings the focus trap and Escape with it. Idempotent by
    // the open check -- showModal() on an open dialog throws.
    const dialog = /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-evidence-drawer"));
    if (dialog && !dialog.open) dialog.showModal();
  }

  /** Public: lets a host that uploaded evidence some other way than uploadFile (finding-create.js's
   * own pre-draft path, which has to call api.uploadEvidence directly since this element has not
   * mounted yet at that point -- there is no draft finding id to give it) ask this element to pick
   * up what it missed. Needed specifically because this element's own first _load(), fired the
   * moment it mounts (the same render that made _draftFindingId truthy in the first place), races
   * that still-in-flight upload and loses almost every time: nothing else ever re-fetches
   * afterward, so without this call the item would stay invisible until a full page reload. */
  reload() {
    return this._load();
  }

  /**
   * Follows finding-id when it changes on an element that is already mounted -- the case both hosts
   * that show one finding at a time produce, and the one this element used to ignore completely.
   *
   * findings-list.js and finding-drawer.js each render a single <peart-evidence-annotator> and change
   * its finding-id as the pentester moves between findings; lit keeps the node and updates the
   * attribute. Loading only from connectedCallback meant the list stayed on whichever finding this
   * element saw first, for the rest of the page's life, with the id already pointing somewhere else.
   * Measured before the fix: switching findings produced no second request at all, and the element
   * reported the new finding's id beside the previous finding's evidence. That is not a cosmetic
   * defect -- clicking a thumbnail there opens another finding's capture for annotation or deletion,
   * while an upload made in the same breath goes to the finding actually selected.
   *
   * It belongs here and not in the hosts. "The id says one finding and the list shows another" is a
   * broken promise of this element's own, so fixing it in a host would leave the next host to
   * rediscover it; and the obvious host-side fix, forcing a remount, would break finding-create.js,
   * where the id arrives after mount (the moment a draft comes into being) and a remount would throw
   * away the canvas state that made the draft exist.
   *
   * Unsaved work is the same boundary switching prints and closing the canvas already are (see
   * _selectEvidence and _closeCanvasSaving): the drawing goes to the server first, and if it will not
   * go, nothing is switched and nothing is cleared -- the canvas stays on screen carrying its own
   * error, because the alternative is destroying a redaction the pentester believes they drew.
   * _switchBlocked is what stops that refusal from retrying the same failing request on every
   * subsequent render; saveIfDirty clears it the moment a save does succeed, which is what lets the
   * pentester's own Save release the switch that was waiting on it.
   */
  async _followFindingId() {
    if (this._loadedFindingId === null) return; // connectedCallback owns the first load
    if (this.findingId === this._loadedFindingId) return;
    if (this._switching || this._switchBlocked) return;
    this._switching = true;
    try {
      try {
        await this.saveIfDirty();
      } catch {
        // saveIfDirty already set _saveError, and the drawing it failed on is still on screen.
        this._switchBlocked = true;
        return;
      }
      this._resetForNewFinding();
      // Announced empty and already carrying the new id, before the fetch rather than after it: the
      // editor's own evidence card mirrors this list through peart-evidence-items-changed and filters
      // by finding id, so an announcement made with the old id would be dropped and leave the card
      // showing the previous finding's thumbnails for as long as the request takes.
      this._announceItems();
      await this._load();
    } finally {
      this._switching = false;
    }
  }

  /** Drops everything that belonged to the finding being left. Reached only from _followFindingId,
   * past its save, so _closeCanvas here discards nothing that was not already written. */
  _resetForNewFinding() {
    this._items = [];
    this._status = "loading";
    this._errorMessage = "";
    this._saveError = "";
    this._zoom = 100;
    this._closeCanvas();
  }

  async _load() {
    // Recorded before the await, so the property path (_followFindingId) and this one can never both
    // decide to fetch the same list: whichever runs first claims the id.
    this._loadedFindingId = this.findingId;
    if (!this.findingId) {
      this._status = "error";
      this._errorMessage = this.t("findingEditor.noneSelected");
      return;
    }
    // _loadedFindingId, read back after the await, is this read's own freshness key. It is written
    // just above for the reason that comment gives, and it carries nothing else: _followFindingId is
    // its only other reader and uses it for the same question, which finding this element loaded.
    //
    // Without the comparison, the list of the finding just left lands under the finding now shown,
    // and the actions here take their target from that list: updateEvidence(item.id),
    // deleteEvidence(item.id), and setEvidenceAnnotation(this._selectedId, ...). A click would then
    // annotate or delete evidence belonging to a finding nobody is looking at
    // (task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE).
    const loading = this._loadedFindingId;
    this._status = "loading";
    try {
      const items = await api.listEvidence(this.findingId);
      if (loading !== this._loadedFindingId) return;
      this._items = items;
      this._status = "ready";
      this._announceItems();
    } catch (err) {
      if (loading !== this._loadedFindingId) return;
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("evidenceAnnotator.loadError"));
    }
  }

  /** Uploads file as a new evidence item and, if it is an image, opens it straight into the canvas
   * (task 16.6: the same "no extra click" guarantee clicking "Annotate" gives, now here too) --
   * public because the paste zone that used to call this internally now lives in the writable host's
   * own template (finding-create.js's action row; finding-editor.js's Save/Delete row), which
   * extracts the File from its own paste event and forwards it here directly. Throws on failure:
   * uploading state and any error message are the host's own to show now. Never called for a readonly
   * mount -- readonly hosts no paste zone anywhere, so nothing ever has a File to forward.
   * @param {File} file @returns {Promise<import("../api.js").Evidence>} */
  async uploadFile(file) {
    const created = await api.uploadEvidence(this.findingId, file);
    this._items = [...this._items, created];
    this._announceItems();
    // Awaited: _selectEvidence writes the drawing on the print being left before opening the new one,
    // so a screenshot pasted while a redaction is still unsaved no longer costs that redaction.
    if (created.kind === "image") await this._selectEvidence(created);
    return created;
  }

  /** Public: opens one already-uploaded item for marking, the same selection this element's own list
   * performs on click. The creation form's own first paste has to upload directly (this element has
   * not mounted yet at that point, see finding-create.js's own _uploadEvidenceFile) and then asks for
   * the item it just created, so that a paste opens the markup surface there exactly as it does
   * everywhere else -- task EDITOR-ADJUST's own flow point. The editor's evidence card calls it for
   * the same reason from the other direction: that card lives in the rail, outside this element, and
   * reaches it the way finding-drawer.js already reaches its panels -- find the element, call a method
   * it exposes for exactly this. A no-op for an id this element does not hold, so a stale thumbnail
   * can never leave the canvas showing someone else's evidence.
   *
   * Async since _selectEvidence became so, and awaited here: the answer is still "was there such an
   * item", which is settled before the switch even starts. Both callers -- finding-create.js's own
   * post-upload open and finding-editor.js's rail thumbnail -- ignore the result, so the promise is
   * the only thing that changed for them.
   * @param {string} evidenceId @returns {Promise<boolean>} whether the item was found and opened */
  async openEvidence(evidenceId) {
    const item = this._items.find((candidate) => candidate.id === evidenceId);
    if (!item || item.kind !== "image") return false;
    await this._selectEvidence(item);
    return true;
  }

  /** Pastes a screenshot straight into the open drawer. Marking up a capture is where the pentester
   * already is when the next one is taken, and until this the only way in was to close the drawer,
   * find the card's own paste zone behind it, and have the drawer reopen -- the whole path walked
   * again for every capture of a sequence.
   *
   * The whole dialog is the drop area rather than a second copy of the card's paste zone inside it:
   * a working window that accepts a paste anywhere is what the gesture already means elsewhere.
   *
   * preventDefault only once an image is actually in hand. A paste carrying no image is left alone,
   * so typing into the caption field and pasting text there goes on working exactly as before.
   *
   * Upload failures land in _saveError, the same inline message inside the canvas that
   * _saveAnnotation and _saveCaption already use -- never an alert, and never silence. The busy flag
   * is cleared in a finally, so a failure leaves the hint readable rather than stuck on "uploading".
   *
   * uploadFile selects what it uploaded, which drops unsaved shapes on the evidence being left. That
   * is the behaviour clicking another capture in the picker or the list already has; this path
   * deliberately does not invent a second policy for it.
   *
   * The readonly check is belt and braces rather than the thing that stops a read-only viewer from
   * attaching: that is already impossible a step earlier, since _renderAnnotationArea never renders
   * this dialog for a readonly mount (see its own doc comment) and so never attaches this listener.
   * Removing the check changes nothing observable today; it is here for the day the dialog does open
   * read-only for some other reason.
   * @param {ClipboardEvent} event */
  async _onDialogPaste(event) {
    if (this.readonly) return;
    const file = extractPastedImageFile(event);
    if (!file) return;
    event.preventDefault();
    this._pasteBusy = true;
    this._saveError = "";
    try {
      await this.uploadFile(file);
    } catch (err) {
      this._saveError = api.apiErrorMessage(err, this.t("evidenceAnnotator.uploadError"));
    } finally {
      this._pasteBusy = false;
    }
  }

  /** Escape reaches the dialog as `cancel`, which is cancelable -- unlike `close`, which fires once
   * the closing has already happened and can only be observed. Prevented unconditionally and routed
   * through the same handler the two close buttons use, so all three ways out of the canvas save the
   * same way rather than Escape being the one that still loses a drawing.
   * @param {Event} event */
  _onDialogCancel(event) {
    event.preventDefault();
    this._closeCanvasSaving();
  }

  /** Says what this finding currently has attached, for a host that shows it somewhere else -- the
   * editor's own evidence card puts the thumbnails in its rail (task EDITOR-ADJUST). The list is this
   * element's to own; the card only mirrors it, the same shape peart-finding-techniques uses for the
   * technique links. */
  _announceItems() {
    this.dispatchEvent(new CustomEvent("peart-evidence-items-changed", {
      bubbles: true, composed: true, detail: { findingId: this.findingId, items: this._items },
    }));
  }

  /** Switching prints is the same boundary as closing: the drawing on the print being left goes to
   * the server first. A failed save keeps the current print selected, so the pentester sees the error
   * with the drawing still on screen instead of losing it on the way to the next one.
   *
   * The guard lives here rather than at each call site because every one of them is a switch a person
   * asked for -- the item list, the picker, the rail card's thumbnail through openEvidence, and
   * uploadFile opening what was just pasted. A second door that skipped the save is exactly how the
   * drawing got lost in the first place.
   *
   * Async as a result, and the callers were reviewed: uploadFile awaits it; openEvidence awaits it
   * and still answers the same boolean; the three template handlers fire it without awaiting, which
   * is what a click handler does anyway.
   *
   * saveIfDirty is a no-op when nothing changed, so reselecting the same print, or picking one with
   * no pending drawing, costs no request.
   * @param {import("../api.js").Evidence} item */
  async _selectEvidence(item) {
    if (item.id !== this._selectedId) {
      try {
        await this.saveIfDirty();
      } catch {
        // saveIfDirty already set _saveError, and the print it failed on is the one still on screen.
        return;
      }
    }
    this._applySelection(item);
  }

  /** The selection itself, with no save in front of it: used by _selectEvidence once the print being
   * left is safe, and by nothing else. Split out so the guard above has exactly one body to guard.
   * @param {import("../api.js").Evidence} item */
  _applySelection(item) {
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

  /** Tears the canvas down, discarding whatever is in _shapes. Only ever called once that is safe:
   * from _closeCanvasSaving, which writes first; from _resetForNewFinding, which is reached only past
   * the same write (see _followFindingId); and from the delete path, where the item the shapes
   * belonged to no longer exists and there is nothing to write them to. */
  _closeCanvas() {
    this._selectedId = "";
    this._image = null;
    this._shapes = [];
    this._savedShapes = [];
    this._undoStack = [];
  }

  /** Closing is a boundary like any other in this product -- the drawer saves on close, the findings
   * list saves when it switches findings -- so what was drawn goes to the server before the canvas is
   * torn down, and a failed save keeps the canvas open with its own error instead of discarding the
   * work. Drawing a redaction and clicking Close used to lose it outright, which is the worst place
   * in the product to lose a shape: the black box over a credential.
   *
   * Not a confirmation dialog. An annotation is additive, saving destroys nothing, undo is there for
   * a shape drawn wrong, and a prompt on every close would tax an action done many times in a row.
   *
   * saveIfDirty is a no-op when nothing changed, so the common close costs no request. */
  async _closeCanvasSaving() {
    try {
      await this.saveIfDirty();
    } catch {
      // saveIfDirty already set _saveError; the canvas stays open with the drawing on it.
      return;
    }
    this._closeCanvas();
  }

  /** Saves item's caption on blur -- task EVIDENCE-CAPTION-EDIT reopening the field task 8.10 had
   * removed, with a comment explaining the route it needed did not exist yet (see this file's own
   * git history at the point _renderCanvas used to hold that comment). A no-op when the value did
   * not actually change, so tabbing through the field without editing it never fires a request.
   * Errors reuse _saveError, the same inline message _saveAnnotation's own failures already show
   * below the shape list: one place to look for "something about this evidence item did not save,"
   * regardless of which field triggered it.
   * @param {import("../api.js").Evidence} item @param {string} caption */
  async _saveCaption(item, caption) {
    if (caption === item.caption) return;
    this._saveError = "";
    try {
      const updated = await api.updateEvidence(item.id, { caption });
      this._items = this._items.map((i) => (i.id === updated.id ? updated : i));
    } catch (err) {
      this._saveError = api.apiErrorMessage(err, this.t("evidenceAnnotator.captionSaveError"));
    }
  }

  /** DELETE /evidence/{id} existed, tested, since task 8.10's own upload/annotate work -- nothing
   * anywhere ever called it. @param {import("../api.js").Evidence} item */
  async _deleteEvidence(item) {
    if (!window.confirm(this.t("evidenceAnnotator.deleteConfirm"))) return;
    this._errorMessage = "";
    try {
      await api.deleteEvidence(item.id);
      this._items = this._items.filter((i) => i.id !== item.id);
      this._announceItems();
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

  _toggleCollapsed() {
    this.collapsed = !this.collapsed;
  }

  /** Takes the pentester to the section: opens it if it was closed, scrolls it into view and moves
   * focus to its heading, so the next key press acts on the section rather than on whatever launched
   * this. The rail card's shortcut calls it; the gestures that reveal the section as a side effect of
   * something else -- a paste, a thumbnail -- set `collapsed` instead, since moving focus there would
   * pull it away from the canvas they open. */
  async reveal() {
    this.collapsed = false;
    await this.updateComplete;
    /** @type {HTMLButtonElement | null} */
    const heading = this.querySelector(".peart-evidence-heading-toggle");
    heading?.scrollIntoView({ block: "start" });
    heading?.focus();
  }

  _toggleLayout() {
    this._layout = this._layout === "row" ? "column" : "row";
  }

  /** Keeps whatever was at the middle of the viewport at the middle after the step, instead of
   * letting the scroll position stay where it was and the image slide out from under the pointer.
   * Fractions, not pixels: the scrollable size itself changes with the zoom.
   * @param {number} direction 1 to zoom in, -1 to zoom out, clamped at ZOOM_LEVELS's own ends. */
  async _stepZoom(direction) {
    const index = ZOOM_LEVELS.indexOf(this._zoom);
    const next = ZOOM_LEVELS[index + direction];
    if (next === undefined) return;
    const viewport = this.querySelector(".peart-evidence-canvas-viewport");
    const centerX = viewport
      ? (viewport.scrollLeft + viewport.clientWidth / 2) / Math.max(viewport.scrollWidth, 1)
      : 0.5;
    const centerY = viewport
      ? (viewport.scrollTop + viewport.clientHeight / 2) / Math.max(viewport.scrollHeight, 1)
      : 0.5;
    this._zoom = next;
    await this.updateComplete;
    if (!viewport) return;
    viewport.scrollLeft = centerX * viewport.scrollWidth - viewport.clientWidth / 2;
    viewport.scrollTop = centerY * viewport.scrollHeight - viewport.clientHeight / 2;
  }

  /** The zoom is the canvas's own displayed width, not a transform: a transform leaves the layout
   * box at its original size, so the scrolling viewport around it never gains the area the enlarged
   * image needs and the scrollbar cannot reach what overflows. Applied through the CSSOM for the
   * same CSP reason every other computed dimension in this codebase is (web/js/textarea-size.js's
   * own doc comment has the rule: style-src does not cover CSSOM property assignment, a style="..."
   * attribute it does). canvas.width/height stay the image's natural pixels, which is what
   * _redrawCanvas paints into and what _canvasPoint divides by, so nothing about drawing moves.
   *
   * Guarded on the resulting width rather than on _zoom alone: switching evidence resets _zoom to
   * 100 without changing it, and a guard that only watched the level would leave the next image
   * displayed at the previous one's pixel width. */
  _applyZoom() {
    const canvas = /** @type {HTMLCanvasElement | null} */ (this.querySelector(".peart-evidence-canvas"));
    if (!canvas || !this._image) return;
    const width = (this._image.naturalWidth * this._zoom) / 100;
    if (canvas.dataset.zoomWidth === String(width)) return;
    canvas.style.setProperty("width", `${width}px`);
    canvas.style.setProperty("height", "auto");
    canvas.dataset.zoomWidth = String(width);
  }

  /** Sends the viewport back to the top left when the canvas starts showing a different evidence.
   * _selectEvidence already returns _zoom to 100; without this the scroll offset the previous image
   * was left at survives, and the next one opens part-way down for no reason the pentester can see.
   * Stamped on the viewport rather than done in _selectEvidence because the element only exists once
   * the image has loaded and the canvas has rendered, which is after that call has returned. */
  _resetViewportOnEvidenceChange() {
    const viewport = this.querySelector(".peart-evidence-canvas-viewport");
    if (!(viewport instanceof HTMLElement) || viewport.dataset.scrolledFor === this._selectedId) return;
    viewport.dataset.scrolledFor = this._selectedId;
    viewport.scrollLeft = 0;
    viewport.scrollTop = 0;
  }

  get _isDirty() {
    return JSON.stringify(this._shapes) !== JSON.stringify(this._savedShapes);
  }

  /** Public: a writable host (finding-create.js's own submit, findings-list.js's own close-the-edit-
   * row) calls this right before an action that finalizes or unmounts this element -- reported
   * directly, pasting a screenshot, drawing an annotation, then clicking "Criar achado" (or closing
   * an in-progress edit row) without ever clicking this element's own "Salvar anotações" button first
   * discarded the drawing silently. A no-op when there is nothing unsaved, so a host can call it
   * unconditionally on every such action without adding a redundant round trip on the common case.
   * Sets _saveError the same way _saveAnnotation's own catch below does (so its inline message shows
   * regardless of which caller triggered the save) and rethrows, so a host bails out of its own
   * close/reset instead of finishing the action and losing the work anyway. */
  async saveIfDirty() {
    if (!this._isDirty) return;
    this._saveError = "";
    try {
      const updated = await api.setEvidenceAnnotation(this._selectedId, this._shapes);
      this._items = this._items.map((item) => (item.id === updated.id ? updated : item));
      this._savedShapes = [...updated.shapes];
      this._shapes = [...updated.shapes];
      // The drawing that was holding a refused finding switch is now on the server, so the switch may
      // go ahead: _followFindingId is called from updated() and this assignment is itself followed by
      // one. See _followFindingId.
      this._switchBlocked = false;
    } catch (err) {
      // Set here, not left to each caller: findings-list.js's own _toggleEditRow calls this
      // directly (never through _saveAnnotation below), and still needs the same inline message
      // this element already shows below the item list -- rethrown so a caller bailing out of its
      // own close/reset on failure (both do) has something to branch on.
      this._saveError = api.apiErrorMessage(err, this.t("evidenceAnnotator.saveError"));
      throw err;
    }
  }

  async _saveAnnotation() {
    this._saving = true;
    try {
      await this.saveIfDirty();
    } catch {
      // saveIfDirty already set _saveError above.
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
      // rendition. A pentester previewing here must see the same opaque cover the client will, which
      // is why the fill is black here rather than the toolbar's colour: internal/evidence/
      // rendition.go's redactionFill is opaque black and ignores Shape.Color entirely. Previewing in
      // the toolbar's colour let a pentester approve a cover the client never receives -- bad in the
      // one tool whose whole job is confirming a secret is gone. The strokeStyle/fillStyle set above
      // still stand for rect, arrow and text; only this branch overrides them.
      ctx.fillStyle = "#000000";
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

  /** The section's heading, and its disclosure control: a real button inside the <h3>, which the
   * stylesheet strips of every button look, so it reads as the title while Tab, Enter and Space work
   * the way they do on any button. Rendered in every state, loading and error included, so the
   * section keeps its name while there is nothing to show under it. */
  _renderHeading() {
    return html`
      <h3 class="peart-evidence-heading">
        <button
          type="button" class="peart-evidence-heading-toggle"
          aria-expanded=${this.collapsed ? "false" : "true"}
          @click=${this._toggleCollapsed}
        >${this.t("common.evidence")}</button>
      </h3>
    `;
  }

  /** One template, with the heading outside the branch that picks a state (task
   * EVIDENCE-HEADING-SURVIVES-THE-LOAD). Lit reuses nodes within a template and throws the whole tree
   * away when the template itself changes, so a heading repeated inside three alternative templates
   * was destroyed and rebuilt on every status change: focus put on the disclosure while the list was
   * still loading was lost the moment it arrived, and anything holding that node was left holding a
   * node no longer in the document. Only the body below swaps templates, which is where a swap is
   * what is meant. */
  render() {
    return html`
      ${this._renderHeading()}
      ${this._renderBody()}
    `;
  }

  /** What sits under the heading: the loading and error states, or the section proper. */
  _renderBody() {
    if (this._status === "loading") {
      return html`
        <peart-list-state state="loading" message=${this.t("evidenceAnnotator.loading")}></peart-list-state>
      `;
    }
    if (this._status === "error") {
      return html`
        <peart-list-state state="error" message=${this._errorMessage} @peart-retry=${this._load}></peart-list-state>
      `;
    }
    return html`
      ${this._errorMessage ? html`<p class="peart-field-error">${this._errorMessage}</p>` : ""}

      <!-- Outside the collapsed guard (task EDITOR-ADJUST): collapsed means the item list is put
           away, not that marking up is forbidden. Pasting a screenshot selects it for marking, and
           with this inside the guard the drawer opened and vanished on any host that mounts this
           element collapsed -- the creation form, and the list's own edit row. -->
      ${this._renderAnnotationArea()}

      ${this.collapsed
        ? ""
        : html`
            ${this._items.length === 0
              ? html`<peart-list-state state="empty" message=${this.t("evidenceAnnotator.empty")}></peart-list-state>`
              : html`
                  ${this._items.length > 1
                    ? html`<button
                        type="button"
                        class="peart-button peart-button--secondary peart-evidence-toggle-layout"
                        @click=${this._toggleLayout}
                      >
                        ${this._layout === "row" ? this.t("evidenceAnnotator.stackButton") : this.t("evidenceAnnotator.sideBySideButton")}
                      </button>`
                    : ""}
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
                                      class="peart-button peart-button--danger peart-evidence-delete"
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
    const index = imageItems.findIndex((item) => item.id === this._selectedId);
    return html`
      <dialog
        class="peart-drawer peart-evidence-drawer" aria-labelledby="evidence-modal-title"
        @cancel=${this._onDialogCancel}
        @close=${this._closeCanvas}
        @paste=${this._onDialogPaste}
      >
        <header class="peart-drawer-head peart-evidence-modal-head">
          <div>
            <h2 id="evidence-modal-title">${this.t("evidenceAnnotator.modalTitle")}</h2>
            <p class="peart-evidence-modal-sub">
              ${this.t("evidenceAnnotator.captureCounter")
                .replace("{n}", String(index + 1))
                .replace("{total}", String(imageItems.length))}
            </p>
            ${this.readonly
              ? ""
              : html`<p class="peart-evidence-modal-paste-hint">
                  ${this._pasteBusy
                    ? this.t("evidenceAnnotator.uploading")
                    : this.t("evidenceAnnotator.drawerPasteHint")}
                </p>`}
          </div>
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${this._closeCanvasSaving}
          >&times;</button>
        </header>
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
      </dialog>
    `;
  }

  _renderCanvas() {
    const tools = toolLabels();
    const selected = this._items.find((item) => item.id === this._selectedId);
    return html`
      <div class="peart-evidence-canvas-wrap">
        <div class="peart-evidence-toolbar" role="toolbar" aria-label=${this.t("evidenceAnnotator.toolbarLabel")}>
          ${this.readonly
            ? ""
            : html`
                ${Object.entries(tools).map(
                  ([tool, label]) => html`
                    <button
                      type="button"
                      aria-pressed=${this._tool === tool ? "true" : "false"}
                      class="peart-evidence-tool peart-evidence-tool-${tool} ${
                        this._tool === tool ? "peart-evidence-tool--active" : ""
                      }"
                      @click=${() => this._setTool(tool)}
                    >
                      <span class="peart-evidence-tool-icon" aria-hidden="true">${TOOL_ICONS[tool] ?? ""}</span>
                      ${label}
                    </button>
                  `,
                )}
                <span class="peart-evidence-toolbar-sep" aria-hidden="true"></span>
                <!-- The native picker, styled as the swatch the mockup draws rather than replaced by
                     the mockup's own five fixed swatches: five colours would take away every other
                     one, and this task is skin, not a narrowing of what the pentester can do. -->
                <input
                  class="peart-evidence-color"
                  type="color"
                  aria-label=${this.t("evidenceAnnotator.colorLabel")}
                  .value=${this._color}
                  @input=${(/** @type {Event} */ e) => (this._color = /** @type {HTMLInputElement} */ (e.target).value)}
                />
                <span class="peart-evidence-toolbar-sep" aria-hidden="true"></span>
                <button
                  type="button"
                  class="peart-evidence-tool peart-evidence-undo"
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
            class="peart-evidence-canvas"
            @mousedown=${this._onCanvasMouseDown}
            @mousemove=${this._onCanvasMouseMove}
            @mouseup=${this._onCanvasMouseUp}
          ></canvas>
        </div>

        ${this.readonly
          ? ""
          : html`
              <label class="peart-field peart-evidence-caption-field">
                <span>${this.t("evidenceAnnotator.captionLabel")}</span>
                <input
                  type="text"
                  name="caption"
                  placeholder=${this.t("evidenceAnnotator.captionPlaceholder")}
                  .value=${selected?.caption ?? ""}
                  @blur=${(/** @type {Event} */ e) =>
                    selected && this._saveCaption(selected, /** @type {HTMLInputElement} */ (e.target).value)}
                />
              </label>

              <!-- The one thing about this screen that is not a preference: a rectangle is a layer
                   over the pixel and a redaction is not. CLAUDE.md's own "tarja removível" trap is
                   exactly this being unclear to whoever draws it. -->
              <p class="peart-evidence-redaction-note">${this.t("evidenceAnnotator.redactionNote")}</p>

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
                <span class="peart-evidence-shape-count">
                  ${this.t("evidenceAnnotator.shapeCount").replace("{n}", String(this._shapes.length))}
                </span>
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
          <button type="button" class="peart-button peart-button--secondary" @click=${this._closeCanvasSaving}>
            ${this.t("common.close")}
          </button>
        </div>
      </div>
    `;
  }
}

customElements.define("peart-evidence-annotator", PeartEvidenceAnnotator);
