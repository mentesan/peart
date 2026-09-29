// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

// Registers <peart-severity-badge> and <peart-list-state>: both are used purely declaratively below,
// so importing them for their customElements.define side effect is all this page needs from them.
import "/js/components/severity-badge.js";
import "/js/components/list-state.js";

// The error-state demo's own retry counter: proof, on the page itself, that PeartListState's retry
// button really dispatches peart-retry rather than only looking like a button. A real list page's
// listener would call its loader again instead of incrementing a counter.
const retryDemo = document.querySelector("#retry-demo");
const retryCount = document.querySelector("#retry-demo-count");
if (retryDemo && retryCount) {
  retryDemo.addEventListener("peart-retry", () => {
    retryCount.textContent = String(Number(retryCount.textContent) + 1);
  });
}
