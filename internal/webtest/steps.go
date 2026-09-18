package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
)

// Step is one named piece of a browser test's own sequence.
//
// A long chromedp.Run under a single t.Fatalf reports a timeout as the whole sequence expiring,
// naming nothing: the reader learns that something took too long, not which gesture never happened
// (task BROWSER-WAITS-MATCH-ASSERTIONS, where exactly that cost a measurement). Running the sequence
// step by step costs one round trip per step and buys a failure that says where it stopped.
type Step struct {
	Name string
	Do   chromedp.Action
}

// RunSteps runs each step in order and fails the test naming the one that did not finish. Fatal
// rather than Error: the steps that follow assume the ones before them happened.
func RunSteps(ctx context.Context, t *testing.T, steps ...Step) {
	t.Helper()
	for _, step := range steps {
		if err := chromedp.Run(ctx, step.Do); err != nil {
			t.Fatalf("step %q: %v", step.Name, err)
		}
	}
}
