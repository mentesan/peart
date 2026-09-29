// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The browser's own "leave site?" prompt, driven by whoever has unsaved work.
 *
 * A registry of providers rather than a listener per component: beforeunload is global by nature --
 * the page leaves once, not once per element -- and more than one component can be dirty at the same
 * time (a finding being edited beside an annotation being drawn). One listener asks everybody.
 *
 * A provider is a function answering whether that component is dirty right now, registered while it
 * is on screen and unregistered when it leaves. Nothing has to remember to clear a flag after a
 * successful save: the provider simply starts answering false, because it reads the same state the
 * component already keeps to decide whether saving is needed at all.
 *
 * Browsers show only their own generic text and ignore any message a page supplies, so there is
 * nothing to translate here. What this buys is the question being asked at all -- today closing the
 * tab with a half-written finding takes it away in silence.
 */

/** @type {Set<() => boolean>} */
const providers = new Set();

let listening = false;

/**
 * hasUnsavedWork is what the listener asks, exported so a test can read the same answer the browser
 * would act on. The prompt itself is deliberately not exercised in the suite: chromedp's own runner
 * suppresses the dialog, so a test clicking through it would be asserting the runner's behaviour
 * rather than the product's.
 *
 * A provider that throws is treated as not dirty rather than allowed to break the page's own unload:
 * an element mid-teardown is the likely cause, and refusing to unload over it would be worse than
 * the missed question.
 *
 * @returns {boolean}
 */
export function hasUnsavedWork() {
  for (const isDirty of providers) {
    try {
      if (isDirty()) return true;
    } catch {
      // See this function's own doc comment.
    }
  }
  return false;
}

/** @param {BeforeUnloadEvent} event */
function onBeforeUnload(event) {
  if (!hasUnsavedWork()) return;
  // Both halves are needed across browsers, and neither shows text of ours.
  event.preventDefault();
  event.returnValue = "";
}

/**
 * Registers isDirty as a source of "there is unsaved work here", and returns the function that
 * removes it again. Call it from connectedCallback and call the returned function from
 * disconnectedCallback -- ordinary lifecycle hygiene: a registry that only ever grows would keep
 * asking elements that are gone. Whether that would actually produce a spurious prompt depends on
 * what the detached element's own dirty state says afterwards, which is its business, not this
 * module's; unregistering means this module never has to care.
 *
 * The listener is attached with the first provider and removed with the last, so a page with nothing
 * registered carries no unload handler at all.
 *
 * @param {() => boolean} isDirty
 * @returns {() => void}
 */
export function registerUnsavedProvider(isDirty) {
  providers.add(isDirty);
  if (!listening) {
    window.addEventListener("beforeunload", onBeforeUnload);
    listening = true;
  }
  return () => {
    providers.delete(isDirty);
    if (providers.size === 0 && listening) {
      window.removeEventListener("beforeunload", onBeforeUnload);
      listening = false;
    }
  };
}
