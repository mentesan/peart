// SPDX-License-Identifier: AGPL-3.0-only

// Package browserretry proves the decision scripts/browser-suite.sh makes: what a browser suite's
// failure was, and whether that failure earns another attempt. The script is what the two browser
// jobs in ci.yml run, and this package is the only place its behaviour is measured, because neither
// job can be exercised without a runner and a browser. It implements nothing itself.
package browserretry
