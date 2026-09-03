// Package makefile guards the Makefile's own target structure against drifting from what it
// documents -- task CHECK-FAST's own split between the full `check` gate (browser suite included,
// CI parity) and the fast local loop `check-fast` (browser suite left to CI's dedicated job). It
// does not implement any build step itself.
package makefile
