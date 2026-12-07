// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// requestHold pauses requests at the network layer, for as long as a test needs the window between
// asking and answering to stay open. A slow server opens the same window for a few milliseconds;
// holding it makes the window the whole test, so an assertion inside it cannot pass by arriving late.
//
// It began as the hold for the editor's two classification reads, and became the suite's general one:
// asset lists, locks, methodologies, the finding's own save and compliance reads are all held through
// holdPatterns. Its name and its file now say so (task HYGIENE-2); the classification pair and the two
// methods that name it stay beside classificationPatterns in finding_mapping_stale_window_test.go.
//
// It also records which GETs have finished, which is the settle signal the tests use once released:
// the answer having arrived, not the form having rendered.
type requestHold struct {
	mu       sync.Mutex
	paused   []*fetch.EventRequestPaused
	released []network.RequestID
	urls     map[network.RequestID]string
	finished map[network.RequestID]bool
}

// newRequestHold starts listening to ctx's target. Nothing is held until holdPatterns says what.
func newRequestHold(ctx context.Context) *requestHold {
	h := &requestHold{urls: map[network.RequestID]string{}, finished: map[network.RequestID]bool{}}
	chromedp.ListenTarget(ctx, func(ev any) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch e := ev.(type) {
		case *fetch.EventRequestPaused:
			h.paused = append(h.paused, e)
		case *network.EventRequestWillBeSent:
			if e.Request.Method == "GET" {
				h.urls[e.RequestID] = e.Request.URL
			}
		case *network.EventLoadingFinished:
			h.finished[e.RequestID] = true
		case *network.EventLoadingFailed:
			h.finished[e.RequestID] = true
		}
	})
	return h
}

func (h *requestHold) holdPatterns(patterns []*fetch.RequestPattern) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return fetch.Enable().WithPatterns(patterns).Do(ctx)
	})
}

func (h *requestHold) waitPausedN(want int) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		for {
			h.mu.Lock()
			n := len(h.paused)
			h.mu.Unlock()
			if n >= want {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("the page never made the reads this test holds: %d held, want %d", n, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// release lets every held read through and stops intercepting.
func (h *requestHold) release() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		h.mu.Lock()
		paused := h.paused
		h.paused = nil
		h.mu.Unlock()
		for _, p := range paused {
			if err := fetch.ContinueRequest(p.RequestID).Do(ctx); err != nil {
				return fmt.Errorf("continue %s: %w", p.Request.URL, err)
			}
			h.mu.Lock()
			h.released = append(h.released, p.NetworkID)
			h.mu.Unlock()
		}
		return fetch.Disable().Do(ctx)
	})
}

// releaseFirst lets the oldest held read through and keeps intercepting, so the rest stay held.
// release() answers all of them and disables interception, which cannot express the state a test
// of a stale answer needs: one read landed, another is still in flight asking something else.
func (h *requestHold) releaseFirst() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		h.mu.Lock()
		if len(h.paused) == 0 {
			h.mu.Unlock()
			return fmt.Errorf("releaseFirst: nothing is held")
		}
		p := h.paused[0]
		h.paused = h.paused[1:]
		h.mu.Unlock()
		if err := fetch.ContinueRequest(p.RequestID).Do(ctx); err != nil {
			return fmt.Errorf("continue %s: %w", p.Request.URL, err)
		}
		h.mu.Lock()
		h.released = append(h.released, p.NetworkID)
		h.mu.Unlock()
		return nil
	})
}

// fail answers every held read with a network error and stops intercepting.
func (h *requestHold) fail() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		h.mu.Lock()
		paused := h.paused
		h.paused = nil
		h.mu.Unlock()
		for _, p := range paused {
			if err := fetch.FailRequest(p.RequestID, network.ErrorReasonFailed).Do(ctx); err != nil {
				return fmt.Errorf("fail %s: %w", p.Request.URL, err)
			}
			h.mu.Lock()
			h.released = append(h.released, p.NetworkID)
			h.mu.Unlock()
		}
		return fetch.Disable().Do(ctx)
	})
}

// waitReleasedFinished waits until every released read has been answered.
func (h *requestHold) waitReleasedFinished() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		for {
			h.mu.Lock()
			done := len(h.released) > 0
			for _, id := range h.released {
				done = done && h.finished[id]
			}
			h.mu.Unlock()
			if done {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("the released classification reads never finished")
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// sentGets counts the GETs whose URL ends in suffix that the page has made so far, answered or not.
// waitGetsFinished below says "at least this many arrived"; this says how many were asked for, which
// is what a test about a component loading once per mount has to assert (task
// STATE-THAT-RENDERS-IS-DECLARED).
func (h *requestHold) sentGets(suffix string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, url := range h.urls {
		if strings.HasSuffix(url, suffix) {
			n++
		}
	}
	return n
}

// finishedGets counts the GETs whose URL ends in suffix that have been answered, whatever the
// answer came to be. It is sentGets' own other half, and the pair is what tells a read still in
// flight from a read that came back: "2 sent, 1 answered" is a component waiting, "2 sent, 2
// answered" is a component that has already seen everything it asked for and whose own state is
// therefore the whole story (task THE-GIVE-UP-NAMES-THE-STATE-THAT-SWALLOWED-THE-WARNING).
func (h *requestHold) finishedGets(suffix string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for id, url := range h.urls {
		if strings.HasSuffix(url, suffix) && h.finished[id] {
			n++
		}
	}
	return n
}

// waitGetsFinished waits until count GETs whose URL ends in suffix have been answered.
func (h *requestHold) waitGetsFinished(suffix string, count int) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		for {
			h.mu.Lock()
			n := 0
			for id, url := range h.urls {
				if strings.HasSuffix(url, suffix) && h.finished[id] {
					n++
				}
			}
			h.mu.Unlock()
			if n >= count {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("%d finished GETs ending in %s, want %d", n, suffix, count)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// waitGetsAllFinished waits until each of suffixes has at least one answered GET, under a single
// deadline, and names every one still outstanding when it gives up.
//
// Not a sequence of waitGetsFinished calls, for two reasons measured on the set it was written for:
// each of those carries the whole waitHelperLimit, so seven reads a page fires together would be
// given seven limits and could outlast the test's own deadline; and the failure would name the first
// read missing rather than the set, which is the one thing worth knowing about a page that half
// loaded.
//
// Answered means answered, whatever the answer. A 404 lands in the component and reflows the page
// exactly as a 200 does -- the engagement dashboard's own methodology read is a 404 on any
// engagement with nothing bound, and it still decides whether the coverage KPI draws a progress bar
// or a dash, which are different heights. What this waits for is the layout to stop moving, never for
// the content to be right.
func (h *requestHold) waitGetsAllFinished(suffixes ...string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		for {
			missing := h.unansweredGets(suffixes)
			if len(missing) == 0 {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("webtest: waitGetsAllFinished gave up after %s: %d of %d reads never came "+
					"back, still waiting on %s", waitHelperLimit, len(missing), len(suffixes),
					strings.Join(missing, ", "))
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
}

// unansweredGets is which of suffixes has no answered GET yet, in the order given so the failure
// reads the same way twice.
func (h *requestHold) unansweredGets(suffixes []string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var missing []string
	for _, suffix := range suffixes {
		answered := false
		for id, url := range h.urls {
			if strings.HasSuffix(url, suffix) && h.finished[id] {
				answered = true
				break
			}
		}
		if !answered {
			missing = append(missing, suffix)
		}
	}
	return missing
}
