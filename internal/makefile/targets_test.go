// SPDX-License-Identifier: AGPL-3.0-only

package makefile

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// targetPrereqPattern captures a Makefile target's own prerequisite list: everything between the
// colon that ends "name:" and either a "##" help comment or the end of the line, whichever comes
// first. (?m) so ^ matches the start of each line, not just the start of the file.
func targetPrereqPattern(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `:([^\n]*)$`)
}

// targetPrereqs returns targetName's own prerequisite list, in the order the Makefile declares
// them, from makefileText. t.Fatal if the target is not declared at all, or declared more than
// once -- either is a Makefile that no longer matches what this guard was written to check.
func targetPrereqs(t *testing.T, makefileText, targetName string) []string {
	t.Helper()
	matches := targetPrereqPattern(targetName).FindAllStringSubmatch(makefileText, -1)
	if len(matches) == 0 {
		t.Fatalf("Makefile does not declare a %q target", targetName)
	}
	if len(matches) > 1 {
		t.Fatalf("Makefile declares %q more than once (%d times)", targetName, len(matches))
	}
	line := matches[0][1]
	if i := strings.Index(line, "##"); i != -1 {
		line = line[:i]
	}
	return strings.Fields(line)
}

// TestCheckFastMirrorsCheckExceptBrowserSuite is task CHECK-FAST's own required guard: `check` and
// `check-fast` must run the identical set of gates except for the one deliberate swap -- `test`
// (full suite, browser included) for `check`, `test-short` (browser skipped) for `check-fast`. A
// future gate added to one and forgotten in the other is exactly the silent drift this exists to
// catch, the same reasoning CLAUDE.md's own "Paridade entre make check e a CI" section already
// applies to Makefile vs. ci.yml, one level down.
func TestCheckFastMirrorsCheckExceptBrowserSuite(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("../..", "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	text := string(data)

	check := targetPrereqs(t, text, "check")
	checkFast := targetPrereqs(t, text, "check-fast")

	checkHasTest, checkHasTestShort := contains(check, "test"), contains(check, "test-short")
	if !checkHasTest {
		t.Error(`check's own prerequisite list does not contain "test"`)
	}
	if checkHasTestShort {
		t.Error(`check's own prerequisite list contains "test-short"; the full suite is what CI parity requires`)
	}

	fastHasTest, fastHasTestShort := contains(checkFast, "test"), contains(checkFast, "test-short")
	if !fastHasTestShort {
		t.Error(`check-fast's own prerequisite list does not contain "test-short"`)
	}
	if fastHasTest {
		t.Error(`check-fast's own prerequisite list contains "test"; that is the full browser suite ` +
			`this target exists to skip`)
	}

	// Beyond the test/test-short swap, the two lists must name exactly the same gates -- neither
	// missing one the other has, in either direction.
	wantFast := replaceOne(check, "test", "test-short")
	if !sameSet(wantFast, checkFast) {
		t.Errorf("check-fast's own gates = %v, want the same set as check with test-short in place of test: %v",
			sortedCopy(checkFast), sortedCopy(wantFast))
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// replaceOne returns a copy of items with the first occurrence of old replaced by new.
func replaceOne(items []string, old, new string) []string {
	out := make([]string, len(items))
	copy(out, items)
	for i, item := range out {
		if item == old {
			out[i] = new
			return out
		}
	}
	return out
}

func sameSet(a, b []string) bool {
	return strings.Join(sortedCopy(a), ",") == strings.Join(sortedCopy(b), ",")
}

func sortedCopy(items []string) []string {
	out := make([]string, len(items))
	copy(out, items)
	sort.Strings(out)
	return out
}
