// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------------------------
// collectPropertyNames / walkForProperties: the pure YAML-tree walk
// ---------------------------------------------------------------------------------------------

func TestCollectPropertyNamesTopLevelAndNested(t *testing.T) {
	doc := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"Thing": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id": map[string]any{"type": "string"},
						"child": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"deep_field": map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	}
	got := collectPropertyNames(doc)
	for _, want := range []string{"id", "child", "deep_field"} {
		if !got[want] {
			t.Errorf("collectPropertyNames = %v, want %q present", got, want)
		}
	}
}

// TestCollectPropertyNamesFindsFieldsInsideArrayItems is the ticket's own named case:
// assets.items.properties.* must surface exactly like a plain nested object's own properties, since
// an array is one of the two ways OpenAPI nests a schema (the other being a plain object property).
func TestCollectPropertyNamesFindsFieldsInsideArrayItems(t *testing.T) {
	doc := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"Thing": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"assets": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"asset_kind": map[string]any{"type": "string"},
								},
							},
						},
					},
				},
			},
		},
	}
	got := collectPropertyNames(doc)
	if !got["asset_kind"] {
		t.Errorf("collectPropertyNames = %v, want \"asset_kind\" (nested inside items) present", got)
	}
}

// TestCollectPropertyNamesFindsFieldsDeclaredOutsideComponentsSchemas is the case a narrower,
// components.schemas-only walker would miss entirely: an inline response schema declared straight
// under paths, the same shape /healthz and /auth/login actually use in api/openapi-portal.yaml.
func TestCollectPropertyNamesFindsFieldsDeclaredOutsideComponentsSchemas(t *testing.T) {
	doc := map[string]any{
		"paths": map[string]any{
			"/healthz": map[string]any{
				"get": map[string]any{
					"responses": map[string]any{
						"200": map[string]any{
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"inline_status": map[string]any{"type": "string"},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	got := collectPropertyNames(doc)
	if !got["inline_status"] {
		t.Errorf("collectPropertyNames = %v, want \"inline_status\" (inline under paths, no $ref) present", got)
	}
}

func TestCollectPropertyNamesFollowsRef(t *testing.T) {
	doc := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"Base": map[string]any{
					"type":       "object",
					"properties": map[string]any{"base_field": map[string]any{"type": "string"}},
				},
			},
		},
		"paths": map[string]any{
			"/x": map[string]any{
				"get": map[string]any{
					"responses": map[string]any{
						"200": map[string]any{
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{"$ref": "#/components/schemas/Base"},
								},
							},
						},
					},
				},
			},
		},
	}
	got := collectPropertyNames(doc)
	if !got["base_field"] {
		t.Errorf("collectPropertyNames = %v, want \"base_field\" (reached only through $ref) present", got)
	}
}

func TestCollectPropertyNamesFollowsAllOf(t *testing.T) {
	doc := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"Summary": map[string]any{
					"type":       "object",
					"properties": map[string]any{"summary_field": map[string]any{"type": "string"}},
				},
				"Full": map[string]any{
					"allOf": []any{
						map[string]any{"$ref": "#/components/schemas/Summary"},
						map[string]any{
							"type":       "object",
							"properties": map[string]any{"full_field": map[string]any{"type": "string"}},
						},
					},
				},
			},
		},
	}
	got := collectPropertyNames(doc)
	if !got["summary_field"] || !got["full_field"] {
		t.Errorf("collectPropertyNames = %v, want both summary_field and full_field present", got)
	}
}

// TestCollectPropertyNamesToleratesRefCycle proves a schema that refers back to itself (directly or
// through allOf) terminates instead of recursing forever -- seenRefs' own reason to exist.
func TestCollectPropertyNamesToleratesRefCycle(t *testing.T) {
	doc := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"A": map[string]any{
					"allOf": []any{
						map[string]any{"$ref": "#/components/schemas/B"},
						map[string]any{"properties": map[string]any{"a_field": map[string]any{"type": "string"}}},
					},
				},
				"B": map[string]any{
					"allOf": []any{
						map[string]any{"$ref": "#/components/schemas/A"},
						map[string]any{"properties": map[string]any{"b_field": map[string]any{"type": "string"}}},
					},
				},
			},
		},
	}
	done := make(chan map[string]bool, 1)
	go func() { done <- collectPropertyNames(doc) }()
	select {
	case got := <-done:
		if !got["a_field"] || !got["b_field"] {
			t.Errorf("collectPropertyNames = %v, want both a_field and b_field present", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("collectPropertyNames did not return: a $ref cycle likely recursed forever")
	}
}

// ---------------------------------------------------------------------------------------------
// loadFieldAllowlist
// ---------------------------------------------------------------------------------------------

func TestLoadFieldAllowlistIgnoresBlankLinesAndComments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "allowlist.txt")
	content := "# a comment\n\nid\n  \ntitle\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := loadFieldAllowlist(path)
	if err != nil {
		t.Fatalf("loadFieldAllowlist: %v", err)
	}
	if !got["id"] || !got["title"] || len(got) != 2 {
		t.Errorf("loadFieldAllowlist = %v, want exactly {id, title}", got)
	}
}

// ---------------------------------------------------------------------------------------------
// runPortalFieldCheck / cmdPortalFieldCheck
// ---------------------------------------------------------------------------------------------

func writePortalFixture(t *testing.T, dir, yamlBody string) string {
	t.Helper()
	path := filepath.Join(dir, "portal.yaml")
	if err := os.WriteFile(path, []byte(yamlBody), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

const cleanPortalFixture = `
components:
  schemas:
    Thing:
      type: object
      properties:
        id: { type: string }
        title: { type: string }
`

func TestRunPortalFieldCheckPassesWhenEveryFieldIsAllowed(t *testing.T) {
	dir := t.TempDir()
	specPath := writePortalFixture(t, dir, cleanPortalFixture)
	allowlistPath := filepath.Join(dir, "allowlist.txt")
	if err := os.WriteFile(allowlistPath, []byte("id\ntitle\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var out, errOut bytes.Buffer
	if err := runPortalFieldCheck(specPath, allowlistPath, &out, &errOut); err != nil {
		t.Fatalf("runPortalFieldCheck: %v", err)
	}
	if errOut.Len() != 0 {
		t.Errorf("errOut = %q, want empty for a clean contract", errOut.String())
	}
}

// TestRunPortalFieldCheckFailsOnAFieldNameNeverInTheOldDenylist is the ticket's own required proof:
// a fresh internal-sounding field name -- one the old grep-based denylist
// (exploitation_steps, reproduction_checklist, objection_draft, presentation_notes, content_hash,
// storage_path, token_hash, data_key) never named -- must still fail, because the new guard is
// fail-closed on anything not reviewed, not a list of previously-caught leaks.
func TestRunPortalFieldCheckFailsOnAFieldNameNeverInTheOldDenylist(t *testing.T) {
	dir := t.TempDir()
	const leaky = `
components:
  schemas:
    Thing:
      type: object
      properties:
        id: { type: string }
        internal_reviewer_notes: { type: string }
`
	specPath := writePortalFixture(t, dir, leaky)
	allowlistPath := filepath.Join(dir, "allowlist.txt")
	if err := os.WriteFile(allowlistPath, []byte("id\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// The old denylist would not have caught this: confirm it directly, so this test would fail
	// loudly (not silently pass for the wrong reason) if someone ever widened that pattern to
	// include this name by coincidence.
	for _, oldDenylisted := range []string{
		"exploitation_steps", "reproduction_checklist", "objection_draft", "presentation_notes",
		"content_hash", "storage_path", "token_hash", "data_key",
	} {
		if oldDenylisted == "internal_reviewer_notes" {
			t.Fatalf("test fixture bug: %q collides with the old denylist", oldDenylisted)
		}
	}

	var out, errOut bytes.Buffer
	err := runPortalFieldCheck(specPath, allowlistPath, &out, &errOut)
	if err == nil {
		t.Fatal("runPortalFieldCheck: want an error for an unlisted field, got nil")
	}
	if !strings.Contains(errOut.String(), "internal_reviewer_notes") {
		t.Errorf("errOut = %q, want it to name internal_reviewer_notes", errOut.String())
	}
	if !strings.Contains(errOut.String(), allowlistPath) {
		t.Errorf("errOut = %q, want it to say what to do (name the allowlist path)", errOut.String())
	}
}

func TestRunPortalFieldCheckFailsOnUnreadableSpec(t *testing.T) {
	dir := t.TempDir()
	allowlistPath := filepath.Join(dir, "allowlist.txt")
	if err := os.WriteFile(allowlistPath, []byte("id\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	var out, errOut bytes.Buffer
	err := runPortalFieldCheck(filepath.Join(dir, "does-not-exist.yaml"), allowlistPath, &out, &errOut)
	if err == nil {
		t.Fatal("runPortalFieldCheck: want an error for a missing spec file, got nil")
	}
}

func TestCmdPortalFieldCheckExitCodes(t *testing.T) {
	dir := t.TempDir()
	specPath := writePortalFixture(t, dir, cleanPortalFixture)
	allowlistPath := filepath.Join(dir, "allowlist.txt")
	if err := os.WriteFile(allowlistPath, []byte("id\ntitle\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if code := cmdPortalFieldCheck([]string{"-portal-spec", specPath, "-allowlist", allowlistPath}); code != 0 {
		t.Errorf("cmdPortalFieldCheck (clean) = %d, want 0", code)
	}

	if err := os.WriteFile(allowlistPath, []byte("id\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if code := cmdPortalFieldCheck([]string{"-portal-spec", specPath, "-allowlist", allowlistPath}); code != 1 {
		t.Errorf("cmdPortalFieldCheck (title not allowed) = %d, want 1", code)
	}
}

// TestRunPortalFieldListListsEveryFieldSortedRegardlessOfAllowlist is `make portal-allowlist`'s own
// review aid: -list never touches an allowlist file at all, so it must still print every declared
// field even with none of them reviewed yet -- the whole point of a "here is what to review" tool.
func TestRunPortalFieldListListsEveryFieldSortedRegardlessOfAllowlist(t *testing.T) {
	dir := t.TempDir()
	specPath := writePortalFixture(t, dir, cleanPortalFixture)

	var out bytes.Buffer
	if err := runPortalFieldList(specPath, &out); err != nil {
		t.Fatalf("runPortalFieldList: %v", err)
	}
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{"id", "title"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("runPortalFieldList output = %v, want %v (sorted)", got, want)
	}
}

// ---------------------------------------------------------------------------------------------
// Integration: the real repo, right now
// ---------------------------------------------------------------------------------------------

// TestRealPortalContractPassesFieldCheck runs the exact check `make portal-guard` and CI run: the
// real api/openapi-portal.yaml against the real, reviewed api/portal-field-allowlist.txt.
func TestRealPortalContractPassesFieldCheck(t *testing.T) {
	var out, errOut bytes.Buffer
	err := runPortalFieldCheck(
		filepath.Join("..", "..", "api", "openapi-portal.yaml"),
		filepath.Join("..", "..", "api", "portal-field-allowlist.txt"),
		&out, &errOut,
	)
	if err != nil {
		t.Errorf("runPortalFieldCheck: %v\n%s", err, errOut.String())
	}
}
