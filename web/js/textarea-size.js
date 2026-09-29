// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Task SIZE-MEM-1's own pixel-exact, per-key textarea size memory, replacing Fase 22's own
 * four-tier version (compact/comfortable/tall/xtall, .peart-textarea-size-* in components.css):
 * that one snapped a drag to whichever of four named heights it landed closest to and stored only
 * the tier NAME, keyed by field name alone -- shared between every finding, so resizing Technical
 * description on one finding resized it on every other one too, and never landed on the exact
 * height a pentester actually dragged to.
 *
 * This module knows nothing about findings: the caller (finding-editor.js, finding-create.js)
 * builds whatever key makes sense -- "finding:<id>:<field>" -- and passes it through unchanged.
 * That is also why migrateTextareaSizes below takes two whole key prefixes, not a finding id: it is
 * a generic "rename this namespace" operation, reusable anywhere a draft's own provisional key needs
 * to become a permanent one once a real id exists.
 *
 * A remembered height is applied through the CSSOM (applyRememberedHeights, element.style.
 * setProperty), never a `style="..."` attribute: docs/security.md section 11's own CSP
 * (`style-src 'self'`, no `unsafe-inline`, internal/httpapi/middleware.go's cspHeaderValue) blocks a
 * literal inline style attribute the same way it blocks an inline <style> block -- Lit's own plain
 * `style=${...}` binding writes exactly that attribute, so it would be silently dropped in a real
 * browser under this CSP even though it renders fine in a test with no CSP enforced. Per spec, CSP's
 * style-src does not cover CSSOM property assignment (`el.style.setProperty(...)`), which is why
 * Lit's own styleMap directive is implemented that way -- this module does the same thing directly,
 * without vendoring that directive, since a component only ever needs one property (height) applied
 * once per element. rememberedHeightStyle below stays a plain, directly testable string-returning
 * function -- useful on its own merits and asked for by name in this task's own tests -- but nothing
 * in this codebase may bind its return value to a template's `style=` attribute.
 */

const STORAGE_PREFIX = "peart:textarea-size:";

/**
 * DEFAULT_TEXTAREA_SIZE_CLASS is the static .peart-textarea-size-* class (components.css) every
 * content textarea starts with, before applyRememberedHeights below -- when there is a remembered
 * height -- overrides it. "compact" (3rem) is what every field already defaulted to under Fase 22's
 * own version (rememberedTextareaSizeClass's own fallback, with no per-field default of its own
 * beyond that), so this keeps every field's own first-ever paint identical to before this task.
 */
export const DEFAULT_TEXTAREA_SIZE_CLASS = "peart-textarea-size-compact";

/** @param {string} key @returns {number | null} the remembered pixel height for key, or null when
 * nothing valid is stored. */
function readRememberedPx(key) {
  try {
    const stored = window.localStorage.getItem(STORAGE_PREFIX + key);
    if (!stored) return null;
    const px = Number(stored);
    return Number.isFinite(px) && px > 0 ? px : null;
  } catch {
    // localStorage can throw (private browsing, storage disabled, quota); no remembered height is a
    // perfectly usable fallback, so this is not worth surfacing as an error anywhere.
    return null;
  }
}

/**
 * rememberedHeightStyle reads whatever pixel height was last remembered for key and returns it as a
 * `height: <n>px;` declaration. Not for binding to a template's `style=` attribute (see this file's
 * own doc comment above) -- this exists to be tested directly, and as the one place the "what height
 * is remembered for this key" question is answered as plain data, independent of any particular way
 * of applying it to an element.
 * @param {string} key @returns {string} "" when nothing valid is remembered.
 */
export function rememberedHeightStyle(key) {
  const px = readRememberedPx(key);
  return px === null ? "" : `height: ${px}px;`;
}

/**
 * applyRememberedHeights scans root for every `<textarea data-size-key="...">` whose own
 * data-size-key-applied marker does not already match its current data-size-key, and sets its height
 * via the CSSOM to whatever is remembered for that key (readRememberedPx) -- see this file's own top
 * doc comment for why the CSSOM, not a style attribute. The marker is what makes this idempotent
 * across repeated calls (a component's own updated() lifecycle hook, once per render, calls this on
 * every keystroke in the whole form): an element already carrying the height its own current key asks
 * for is left alone, so a manual drag in progress -- or one that just ended -- is never fought with a
 * reapplied value; only a genuinely new element, or one whose key just changed (finding-create.js's
 * own new -> real-id handoff), gets a fresh CSSOM write.
 * @param {ParentNode} root
 */
export function applyRememberedHeights(root) {
  for (const el of /** @type {NodeListOf<HTMLTextAreaElement>} */ (root.querySelectorAll("textarea[data-size-key]"))) {
    const key = el.dataset.sizeKey;
    if (!key || el.dataset.sizeKeyApplied === key) continue;
    el.dataset.sizeKeyApplied = key;
    const px = readRememberedPx(key);
    if (px !== null) el.style.setProperty("height", `${px}px`);
  }
}

/**
 * rememberHeightOnResize reads the textarea's own current (post-drag) height, read only, on the
 * mouseup/pointerup that ends a native resize-handle drag, and stores it verbatim -- no snapping,
 * no rounding. Skips the write entirely when the height did not actually change, so a plain click
 * (mousedown+mouseup with no drag in between) never touches storage.
 * @param {MouseEvent | PointerEvent} event @param {string} key
 */
export function rememberHeightOnResize(event, key) {
  const el = /** @type {HTMLTextAreaElement} */ (event.currentTarget);
  const px = el.offsetHeight;
  const storageKey = STORAGE_PREFIX + key;
  try {
    if (window.localStorage.getItem(storageKey) === String(px)) return;
    window.localStorage.setItem(storageKey, String(px));
  } catch {
    // Same as above: a failed write just means nothing gets remembered this time.
  }
}

/**
 * migrateTextareaSizes copies every stored size under oldBase:* to newBase:*, then removes the old
 * entries -- finding-create.js's own handoff, the moment a draft finding gets a real id
 * (_ensureDraftFinding), from "finding:new:<field>" to "finding:<id>:<field>", so a size a pentester
 * already dragged to before the draft existed is not silently lost the moment it does.
 * @param {string} oldBase @param {string} newBase
 */
export function migrateTextareaSizes(oldBase, newBase) {
  try {
    const oldPrefix = STORAGE_PREFIX + oldBase + ":";
    const newPrefix = STORAGE_PREFIX + newBase + ":";
    const keysToMove = [];
    for (let i = 0; i < window.localStorage.length; i++) {
      const k = window.localStorage.key(i);
      if (k && k.startsWith(oldPrefix)) keysToMove.push(k);
    }
    for (const k of keysToMove) {
      const value = window.localStorage.getItem(k);
      if (value === null) continue;
      window.localStorage.setItem(newPrefix + k.slice(oldPrefix.length), value);
      window.localStorage.removeItem(k);
    }
  } catch {
    // Same as above: a failed migration just means the size does not carry over this time.
  }
}
