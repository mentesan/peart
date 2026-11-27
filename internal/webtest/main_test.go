// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// censusInterval is how often the run counts its own browsers. One reading costs about 140
// milliseconds, nearly all of it listing the machine's processes, so a minute apart is roughly four
// seconds over a twenty-four minute gate run -- about a quarter of one percent of it. Twenty-four
// readings are plenty to see accumulation begin, which is what the series is for; the run's own
// report prints what the sampling cost, so this stays honest if the machine gets busier.
const censusInterval = time.Minute

// TestMain wraps the browser suite in the census task BROWSER-SUITE-HANGS-AT-THE-DEADLINE asks for,
// and reports what the run's browser error channel dropped.
// It runs for every invocation of this package's tests, including a single -run, so a hang observed
// while investigating one test carries the same series as a full run.
func TestMain(m *testing.M) {
	census := startBrowserCensus(os.Stderr, censusInterval)
	code := m.Run()
	census.stopAndReport()
	// One line for the whole run, or none: the lines themselves are dropped where the browser reports
	// them, and this is the only place that says how many there were (internal/browsererror).
	if summary := browserErrors.Summary(); summary != "" {
		fmt.Fprintln(os.Stderr, summary)
	}
	os.Exit(code)
}
