// SPDX-License-Identifier: AGPL-3.0-only

// Package makefile guards the Makefile's own target structure against drifting from what it
// documents -- task CHECK-FAST's own split between the full `check` gate (browser suite included,
// CI parity) and the fast local loop `check-fast` (browser suite left to CI's dedicated job) -- and
// the verdict `check-log` prints (task LOCAL-FULL-SUITE-ROUTINE), the one line the local full-suite
// routine is read from. It does not implement any build step itself.
package makefile
