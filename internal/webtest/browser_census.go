// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mentesan/peart/internal/browserprofile"
)

// This file is task BROWSER-SUITE-HANGS-AT-THE-DEADLINE's own instrumentation. It measures, it does
// not fix: four tests of the 915b9fe gate run burned their whole deadline instead of failing on an
// assertion, while the same tests take two to five seconds alone, and the three candidate causes
// (a browser that never came up, resources piling up across a twenty-four minute run, a product
// request that never answers) are told apart by different readings.
//
// What it counts is this suite's own browsers, never the machine's: every process counted carries
// the chromedp profile directory on its command line, so a developer's own Chrome, open on the same
// machine while the suite runs, is invisible here and stays that way.

// profilePrefix is what names the temporary profile directory this suite gives each browser it
// launches, passed to that browser as --user-data-dir. It is both what makes a leftover directory
// attributable and what makes a running process attributable.
//
// Read from browserprofile rather than written here, and that is the whole repair of task
// THE-CENSUS-COUNTS-WHAT-THE-SUITE-ACTUALLY-LAUNCHES. This file used to carry the literal
// "chromedp-runner", which was right when the census was written on 2026-09-18 and stopped being
// right on 2026-09-30, when internal/browserprofile started creating the directory and handing it to
// chromedp as UserDataDir: with UserDataDir given, chromedp creates nothing of its own, so no
// process carries that string and no directory with it exists. Every sample since read
// "browsers=0 processes=0 profile-dirs=0", by construction, while NewWatcher was round-tripping CDP
// to a live browser in the same run -- a success that counted the wrong thing, which is precisely
// the failure the -1 below exists to distinguish and could not catch.
//
// One definition, in the package that creates the directory. A second copy is what went stale.
const profilePrefix = browserprofile.Prefix

// browserCensus samples, at intervals through a run, how many browsers this suite has running and
// how many profile directories it has left on disk.
//
// One process per test is the shape being measured: newBrowserContext builds its own ExecAllocator,
// so a suite running with -p 1 starts and stops dozens of browsers in sequence. If they accumulate,
// the series says so, and says when it began; if they do not, hypothesis 2 is out on evidence rather
// than on opinion.
type browserCensus struct {
	out      io.Writer
	interval time.Duration
	started  time.Time
	stop     chan struct{}
	done     chan struct{}

	mu      sync.Mutex
	samples int
	cost    time.Duration
	peak    census
}

// census is one reading. Counts are -1 when the reading itself failed, which is reported rather than
// silently rendered as zero: "no browsers" and "could not count browsers" are opposite facts.
type census struct {
	processes int
	browsers  int
	profiles  int
}

// startBrowserCensus begins sampling and writes the first reading immediately, so a run carries a
// baseline taken before any test started.
func startBrowserCensus(out io.Writer, interval time.Duration) *browserCensus {
	c := &browserCensus{
		out:      out,
		interval: interval,
		started:  time.Now(),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	_, _ = fmt.Fprintf(out, "webtest-census: sampling every %s -- browsers and profile directories carrying %q, "+
		"this suite's own, never the machine's other browsers (task BROWSER-SUITE-HANGS-AT-THE-DEADLINE)\n",
		interval, profilePrefix)
	c.sample("start")
	go func() {
		defer close(c.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.stop:
				return
			case <-ticker.C:
				c.sample("during")
			}
		}
	}()
	return c
}

// sample takes one reading, prints it, and accumulates what it cost.
func (c *browserCensus) sample(phase string) {
	begin := time.Now()
	processes, browsers, procErr := countChromedpBrowsers()
	profiles, profErr := countChromedpProfiles()
	took := time.Since(begin)

	c.mu.Lock()
	c.samples++
	c.cost += took
	if processes > c.peak.processes {
		c.peak.processes = processes
	}
	if browsers > c.peak.browsers {
		c.peak.browsers = browsers
	}
	if profiles > c.peak.profiles {
		c.peak.profiles = profiles
	}
	c.mu.Unlock()

	line := fmt.Sprintf("webtest-census: at=%s phase=%s browsers=%d processes=%d profile-dirs=%d took=%s",
		time.Now().Format("15:04:05"), phase, browsers, processes, profiles, took.Round(time.Millisecond))
	if procErr != nil {
		line += fmt.Sprintf(" process-count-error=%q", procErr)
	}
	if profErr != nil {
		line += fmt.Sprintf(" profile-count-error=%q", profErr)
	}
	c.say("%s\n", line)
}

// stopAndReport takes a last reading and says what the sampling itself cost, which is the number the
// ticket asks for: instrumentation that distorts the run it measures is not measurement.
func (c *browserCensus) stopAndReport() {
	close(c.stop)
	<-c.done
	c.sample("end")
	c.mu.Lock()
	defer c.mu.Unlock()
	c.say("webtest-census: %d sample(s) over %s cost %s in total; peak browsers=%d "+
		"peak processes=%d peak profile-dirs=%d\n", c.samples, time.Since(c.started).Round(time.Second),
		c.cost.Round(time.Millisecond), c.peak.browsers, c.peak.processes, c.peak.profiles)
}

// say writes one instrumentation line. The write error is discarded deliberately: this is a report
// about a run, going to that run's own stderr, and failing a suite because a log line could not be
// written would cost more than the missing line.
func (c *browserCensus) say(format string, args ...any) {
	_, _ = fmt.Fprintf(c.out, format, args...)
}

// countChromedpProfiles counts the temporary profile directories chromedp has left in the Go
// process's own temporary directory. A directory outliving its browser is the cheapest visible trace
// of a browser that was not cleaned up.
func countChromedpProfiles() (int, error) {
	matches, err := filepath.Glob(filepath.Join(os.TempDir(), profilePrefix+"*"))
	if err != nil {
		return -1, fmt.Errorf("glob profile directories: %w", err)
	}
	return len(matches), nil
}

// countChromedpBrowsers counts what this suite has running, separating the two numbers that answer
// different questions: how many processes carry a chromedp profile on their command line, and how
// many distinct profiles those processes belong to.
//
// The second is the number of live browsers. A browser is a process tree -- renderer, GPU, zygote --
// and every member of it inherits the same --user-data-dir, so counting processes alone would report
// a single healthy browser as eight and say nothing about whether browsers are piling up.
func countChromedpBrowsers() (processes, browsers int, err error) {
	// G204: the arguments are constants; nothing here comes from outside this file.
	out, err := exec.Command("ps", "-Ao", "command=").Output() //nolint:gosec
	if err != nil {
		return -1, -1, fmt.Errorf("ps: %w", err)
	}
	profiles := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, profilePrefix) {
			continue
		}
		processes++
		for _, field := range strings.Fields(line) {
			if dir, ok := strings.CutPrefix(field, "--user-data-dir="); ok {
				profiles[dir] = true
			}
		}
	}
	return processes, len(profiles), nil
}
