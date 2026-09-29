// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/portal"
)

// ---------------------------------------------------------------------------------------------
// diffRoutes
// ---------------------------------------------------------------------------------------------

func TestDiffRoutesNoDivergence(t *testing.T) {
	routes := []string{"GET /clients", "POST /clients"}
	result := diffRoutes(routes, routes)
	if len(result.ExtraPaths) != 0 || len(result.ExtraMethods) != 0 || len(result.MissingPaths) != 0 || len(result.MissingMethods) != 0 {
		t.Fatalf("identical route sets produced a non-empty diff: %+v", result)
	}
}

func TestDiffRoutesExtraPath(t *testing.T) {
	registered := []string{"GET /clients", "GET /secret-admin-backdoor"}
	spec := []string{"GET /clients"}
	result := diffRoutes(registered, spec)
	if len(result.ExtraPaths) != 1 || result.ExtraPaths[0] != "GET /secret-admin-backdoor" {
		t.Fatalf("ExtraPaths = %v, want [GET /secret-admin-backdoor]", result.ExtraPaths)
	}
	if len(result.ExtraMethods) != 0 || len(result.MissingPaths) != 0 || len(result.MissingMethods) != 0 {
		t.Errorf("unexpected findings in other categories: %+v", result)
	}
}

func TestDiffRoutesExtraMethod(t *testing.T) {
	registered := []string{"GET /clients/{clientId}", "DELETE /clients/{clientId}"}
	spec := []string{"GET /clients/{clientId}"}
	result := diffRoutes(registered, spec)
	if len(result.ExtraMethods) != 1 || !strings.HasPrefix(result.ExtraMethods[0], "DELETE /clients/{clientId}:") {
		t.Fatalf("ExtraMethods = %v, want one entry naming DELETE /clients/{clientId}", result.ExtraMethods)
	}
	if len(result.ExtraPaths) != 0 || len(result.MissingPaths) != 0 || len(result.MissingMethods) != 0 {
		t.Errorf("unexpected findings in other categories: %+v", result)
	}
}

func TestDiffRoutesMissingPath(t *testing.T) {
	registered := []string{"GET /clients"}
	spec := []string{"GET /clients", "GET /audit-events"}
	result := diffRoutes(registered, spec)
	if len(result.MissingPaths) != 1 || result.MissingPaths[0] != "GET /audit-events" {
		t.Fatalf("MissingPaths = %v, want [GET /audit-events]", result.MissingPaths)
	}
	if len(result.ExtraPaths) != 0 || len(result.ExtraMethods) != 0 || len(result.MissingMethods) != 0 {
		t.Errorf("unexpected findings in other categories: %+v", result)
	}
}

func TestDiffRoutesMissingMethod(t *testing.T) {
	registered := []string{"GET /clients/{clientId}"}
	spec := []string{"GET /clients/{clientId}", "DELETE /clients/{clientId}"}
	result := diffRoutes(registered, spec)
	if len(result.MissingMethods) != 1 || !strings.HasPrefix(result.MissingMethods[0], "DELETE /clients/{clientId}:") {
		t.Fatalf("MissingMethods = %v, want one entry naming DELETE /clients/{clientId}", result.MissingMethods)
	}
	if len(result.ExtraPaths) != 0 || len(result.ExtraMethods) != 0 || len(result.MissingPaths) != 0 {
		t.Errorf("unexpected findings in other categories: %+v", result)
	}
}

// ---------------------------------------------------------------------------------------------
// runSpecDiff: which categories actually block
// ---------------------------------------------------------------------------------------------

func TestRunSpecDiffFailsOnExtraPathEvenWithoutStrict(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runSpecDiff([]string{"GET /clients", "GET /rogue"}, []string{"GET /clients"}, false, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "GET /rogue") {
		t.Errorf("stderr = %q, want it to name GET /rogue", errOut.String())
	}
}

func TestRunSpecDiffFailsOnExtraMethodEvenWithoutStrict(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runSpecDiff([]string{"GET /clients/{id}", "DELETE /clients/{id}"}, []string{"GET /clients/{id}"}, false, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "DELETE /clients/{id}") {
		t.Errorf("stderr = %q, want it to name the extra method", errOut.String())
	}
}

func TestRunSpecDiffPassesWithOnlyMissingRoutesByDefault(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runSpecDiff([]string{"GET /clients"}, []string{"GET /clients", "GET /not-built-yet"}, false, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0: an unbuilt spec route must not fail by default, body:\n%s", code, out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr = %q, want empty: nothing blocking happened", errOut.String())
	}
	if !strings.Contains(out.String(), "GET /not-built-yet") {
		t.Errorf("stdout = %q, want it to still report the gap informationally", out.String())
	}
}

func TestRunSpecDiffStrictFailsOnMissingPath(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runSpecDiff([]string{"GET /clients"}, []string{"GET /clients", "GET /not-built-yet"}, true, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 under -strict", code)
	}
}

func TestRunSpecDiffStrictFailsOnMissingMethod(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runSpecDiff([]string{"GET /clients/{id}"}, []string{"GET /clients/{id}", "DELETE /clients/{id}"}, true, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 under -strict", code)
	}
}

func TestRunSpecDiffCleanReportsSuccess(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runSpecDiff([]string{"GET /clients"}, []string{"GET /clients"}, true, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "no blocking divergence") {
		t.Errorf("stdout = %q, want a success message", out.String())
	}
}

// ---------------------------------------------------------------------------------------------
// loadSpecRoutes
// ---------------------------------------------------------------------------------------------

func TestLoadSpecRoutesParsesMethodsAndIgnoresOtherKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.yaml")
	yaml := `
paths:
  /clients:
    parameters:
      - name: x
    get:
      summary: List
    post:
      summary: Create
  /clients/{clientId}:
    get:
      summary: Get
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}

	routes, err := loadSpecRoutes(path)
	if err != nil {
		t.Fatalf("loadSpecRoutes: %v", err)
	}
	want := map[string]bool{"GET /clients": true, "POST /clients": true, "GET /clients/{clientId}": true}
	if len(routes) != len(want) {
		t.Fatalf("routes = %v, want exactly %v", routes, want)
	}
	for _, r := range routes {
		if !want[r] {
			t.Errorf("unexpected route %q", r)
		}
	}
}

func TestLoadSpecRoutesMissingFile(t *testing.T) {
	if _, err := loadSpecRoutes(filepath.Join(t.TempDir(), "does-not-exist.yaml")); err == nil {
		t.Fatal("loadSpecRoutes on a missing file returned no error")
	}
}

// ---------------------------------------------------------------------------------------------
// Integration: the real repo, right now
// ---------------------------------------------------------------------------------------------

// TestRealSpecHasNoBlockingDivergence runs the exact check CI will run: the internal surface's
// real registered routes (httpapi.AllRoutePatterns) against the real api/openapi.yaml. This is
// the test that would have caught every ghost route or method typo across tasks 5.5 through 5.10
// if one had slipped in, and the one that keeps doing so for every task after this one.
func TestRealSpecHasNoBlockingDivergence(t *testing.T) {
	specRoutes, err := loadSpecRoutes(filepath.Join("..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("loadSpecRoutes: %v", err)
	}

	var out, errOut bytes.Buffer
	code := runSpecDiff(httpapi.AllRoutePatterns(), specRoutes, false, &out, &errOut)
	if code != 0 {
		t.Fatalf("spec-diff found blocking divergence:\n%s", errOut.String())
	}
}

// TestRealPortalSpecHasNoBlockingDivergence is TestRealSpecHasNoBlockingDivergence's counterpart
// for the portal surface, task 8.12's own acceptance criterion: "spec-diff cobre as duas
// superfícies sem divergência."
func TestRealPortalSpecHasNoBlockingDivergence(t *testing.T) {
	specRoutes, err := loadSpecRoutes(filepath.Join("..", "..", "api", "openapi-portal.yaml"))
	if err != nil {
		t.Fatalf("loadSpecRoutes: %v", err)
	}

	var out, errOut bytes.Buffer
	code := runSpecDiff(portal.AllRoutePatterns(), specRoutes, false, &out, &errOut)
	if code != 0 {
		t.Fatalf("spec-diff found blocking divergence:\n%s", errOut.String())
	}
}
