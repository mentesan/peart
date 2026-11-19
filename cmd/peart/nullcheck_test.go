// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------------------------
// resolveField / resolveSchema: the pure OpenAPI-side resolution
// ---------------------------------------------------------------------------------------------

func TestResolveFieldOptionalField(t *testing.T) {
	schemas := map[string]any{
		"ClientInput": map[string]any{
			"type":       "object",
			"required":   []any{"legal_name"},
			"properties": map[string]any{"legal_name": map[string]any{"type": "string"}, "notes": map[string]any{"type": "string"}},
		},
	}
	permits, found := resolveField(schemas, "ClientInput", "notes")
	if !found {
		t.Fatal("field not found")
	}
	if !permits {
		t.Error("notes is absent from required, want permitsAbsence = true")
	}
	permits, found = resolveField(schemas, "ClientInput", "legal_name")
	if !found {
		t.Fatal("field not found")
	}
	if permits {
		t.Error("legal_name is in required and non-nullable, want permitsAbsence = false")
	}
}

func TestResolveFieldNullableType(t *testing.T) {
	schemas := map[string]any{
		"Engagement": map[string]any{
			"type":       "object",
			"properties": map[string]any{"lead_user_id": map[string]any{"type": []any{"string", "null"}}},
		},
	}
	permits, found := resolveField(schemas, "Engagement", "lead_user_id")
	if !found || !permits {
		t.Errorf("permits = %v, found = %v, want true/true: a nullable field always permits absence", permits, found)
	}
}

// TestResolveFieldNoRequiredListMeansRequiredByConvention is the load-bearing convention
// api/schema-map.yaml's header documents at length: this codebase's response schemas (Client,
// Engagement, ...) never declare a required list at all, relying on nullable typing alone to mark
// what may be absent. JSON Schema's own literal reading -- no required list, so nothing is
// required -- would make every response field "optional" and flood the check with false positives
// the moment it met a NOT NULL column with no default, which is most of them.
func TestResolveFieldNoRequiredListMeansRequiredByConvention(t *testing.T) {
	schemas := map[string]any{
		"Client": map[string]any{
			"type":       "object",
			"properties": map[string]any{"legal_name": map[string]any{"type": "string"}},
		},
	}
	permits, found := resolveField(schemas, "Client", "legal_name")
	if !found {
		t.Fatal("field not found")
	}
	if permits {
		t.Error("permits = true, want false: no required list at all defaults to required by convention")
	}
}

func TestResolveFieldMissingReturnsNotFound(t *testing.T) {
	schemas := map[string]any{
		"Client": map[string]any{"type": "object", "properties": map[string]any{"legal_name": map[string]any{"type": "string"}}},
	}
	if _, found := resolveField(schemas, "Client", "does_not_exist"); found {
		t.Fatal("found = true for a field that does not exist")
	}
	if _, found := resolveField(schemas, "NoSuchSchema", "x"); found {
		t.Fatal("found = true for a schema that does not exist")
	}
}

// TestResolveFieldAllOfMerge covers the Finding shape: an object with no properties of its own,
// only allOf branches, one of which is a $ref and one of which is anonymous. Both the properties
// and the required lists of every branch must be visible on the composed schema.
func TestResolveFieldAllOfMerge(t *testing.T) {
	schemas := map[string]any{
		"FindingSummary": map[string]any{
			"type":       "object",
			"properties": map[string]any{"title": map[string]any{"type": "string"}},
		},
		"Finding": map[string]any{
			"allOf": []any{
				map[string]any{"$ref": "#/components/schemas/FindingSummary"},
				map[string]any{
					"type":       "object",
					"properties": map[string]any{"engagement_id": map[string]any{"type": "string"}},
				},
			},
		},
	}
	if _, found := resolveField(schemas, "Finding", "title"); !found {
		t.Error("title from the $ref branch not found on the composed schema")
	}
	if _, found := resolveField(schemas, "Finding", "engagement_id"); !found {
		t.Error("engagement_id from the anonymous branch not found on the composed schema")
	}
}

// TestFieldNullableAllOfWrappedRef covers api/openapi.yaml's own pattern for a read-only field
// that is just an enum reference, e.g. FindingSummary.verification_status:
// allOf: [{ $ref: "#/components/schemas/VerificationStatus" }].
func TestFieldNullableAllOfWrappedRef(t *testing.T) {
	schemas := map[string]any{
		"Status": map[string]any{"type": "string", "enum": []any{"open", "closed"}},
	}
	def := map[string]any{"allOf": []any{map[string]any{"$ref": "#/components/schemas/Status"}}}
	if fieldNullable(schemas, def) {
		t.Error("Status is a plain non-nullable string; the allOf-wrapped ref must resolve to that, not default to nullable")
	}
}

// ---------------------------------------------------------------------------------------------
// evaluateNullability: the comparison itself
// ---------------------------------------------------------------------------------------------

// TestEvaluateNullabilityCatchesTheHistoricalBug reproduces, as a fixture independent of the live
// database, the exact incident CLAUDE.md's "armadilhas conhecidas" records and
// migrations/0004_report_generation_state.sql fixed: a contract promising a pending report with no
// file yet, against a table whose file columns were NOT NULL with no default.
func TestEvaluateNullabilityCatchesTheHistoricalBug(t *testing.T) {
	schemas := map[string]any{
		"GeneratedReport": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status":     map[string]any{"type": "string", "enum": []any{"pending", "ready", "failed"}},
				"size_bytes": map[string]any{"type": []any{"integer", "null"}},
			},
		},
	}
	sqlSchema := map[string]map[string]sqlColumn{
		"generated_report": {
			"status":     {NotNull: true, HasDefault: true},
			"size_bytes": {NotNull: true, HasDefault: false}, // the bug: NOT NULL, no DEFAULT
		},
	}
	mappings := []schemaMapping{
		{Schema: "GeneratedReport", Field: "status", Table: "generated_report", Column: "status"},
		{Schema: "GeneratedReport", Field: "size_bytes", Table: "generated_report", Column: "size_bytes"},
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	if len(result.Mismatches) != 1 {
		t.Fatalf("Mismatches = %v, want exactly one (size_bytes)", result.Mismatches)
	}
	if !strings.Contains(result.Mismatches[0], "size_bytes") {
		t.Errorf("Mismatches[0] = %q, want it to name size_bytes", result.Mismatches[0])
	}
}

// TestEvaluateNullabilityOptionalFieldWithDefaultColumnIsFine is the case that would flood the
// check with false positives if the NOT NULL / DEFAULT distinction were dropped: an optional
// contract field backed by a column that is NOT NULL only because it has a DEFAULT to fall back
// on. Every Markdown field on FindingInput (executive_summary and friends) is exactly this shape.
func TestEvaluateNullabilityOptionalFieldWithDefaultColumnIsFine(t *testing.T) {
	schemas := map[string]any{
		"FindingInput": map[string]any{
			"type":       "object",
			"required":   []any{"title"},
			"properties": map[string]any{"executive_summary": map[string]any{"type": "string"}},
		},
	}
	sqlSchema := map[string]map[string]sqlColumn{
		"finding": {"executive_summary": {NotNull: true, HasDefault: true}},
	}
	mappings := []schemaMapping{
		{Schema: "FindingInput", Field: "executive_summary", Table: "finding", Column: "executive_summary"},
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	if len(result.Mismatches) != 0 {
		t.Fatalf("Mismatches = %v, want none: optional field, NOT NULL column, but it has a DEFAULT", result.Mismatches)
	}
}

// TestEvaluateNullabilityRequiredFieldAgainstNullableColumn is the mirror case: a field the
// contract marks required and non-nullable, backed by a column that allows NULL. The database can
// hold a state the contract promises never to return.
func TestEvaluateNullabilityRequiredFieldAgainstNullableColumn(t *testing.T) {
	schemas := map[string]any{
		"GeneratedReport": map[string]any{
			"type":       "object",
			"properties": map[string]any{"generated_by": map[string]any{"type": "string"}},
		},
	}
	sqlSchema := map[string]map[string]sqlColumn{
		"generated_report": {"generated_by": {NotNull: false, HasDefault: false}},
	}
	mappings := []schemaMapping{
		{Schema: "GeneratedReport", Field: "generated_by", Table: "generated_report", Column: "generated_by"},
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	if len(result.Mismatches) != 1 {
		t.Fatalf("Mismatches = %v, want exactly one", result.Mismatches)
	}
	if !strings.Contains(result.Mismatches[0], "required and non-nullable") {
		t.Errorf("Mismatches[0] = %q, want it to describe the required/non-nullable direction", result.Mismatches[0])
	}
}

func TestEvaluateNullabilityCleanPairsProduceNoMismatch(t *testing.T) {
	schemas := map[string]any{
		"Client": map[string]any{
			"type":       "object",
			"properties": map[string]any{"legal_name": map[string]any{"type": "string"}, "notes": map[string]any{"type": "string"}},
		},
	}
	sqlSchema := map[string]map[string]sqlColumn{
		"client": {
			"legal_name": {NotNull: true, HasDefault: false},
			"notes":      {NotNull: true, HasDefault: true},
		},
	}
	mappings := []schemaMapping{
		{Schema: "Client", Field: "legal_name", Table: "client", Column: "legal_name"},
		{Schema: "Client", Field: "notes", Table: "client", Column: "notes"},
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	if len(result.Mismatches) != 0 || len(result.Broken) != 0 {
		t.Fatalf("result = %+v, want no mismatches and no broken entries", result)
	}
}

func TestEvaluateNullabilityBrokenMappingReportsEachKind(t *testing.T) {
	schemas := map[string]any{
		"Client": map[string]any{"type": "object", "properties": map[string]any{"legal_name": map[string]any{"type": "string"}}},
	}
	sqlSchema := map[string]map[string]sqlColumn{
		"client": {"legal_name": {NotNull: true}},
	}
	mappings := []schemaMapping{
		{Schema: "Client", Field: "does_not_exist", Table: "client", Column: "legal_name"},
		{Schema: "Client", Field: "legal_name", Table: "no_such_table", Column: "x"},
		{Schema: "Client", Field: "legal_name", Table: "client", Column: "no_such_column"},
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	if len(result.Broken) != 3 {
		t.Fatalf("Broken = %v, want 3 entries, one per kind of stale reference", result.Broken)
	}
	if len(result.Mismatches) != 0 {
		t.Errorf("Mismatches = %v, want none: a broken mapping is not a nullability finding", result.Mismatches)
	}
}

func TestEvaluateNullabilityCoverageCounts(t *testing.T) {
	schemas := map[string]any{
		"Client": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"legal_name": map[string]any{"type": "string"},
				"notes":      map[string]any{"type": "string"},
			},
		},
	}
	sqlSchema := map[string]map[string]sqlColumn{"client": {"legal_name": {NotNull: true}}}
	mappings := []schemaMapping{
		{Schema: "Client", Field: "legal_name", Table: "client", Column: "legal_name"},
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	if result.TotalFields != 2 {
		t.Errorf("TotalFields = %d, want 2", result.TotalFields)
	}
	if result.MappedFields != 1 {
		t.Errorf("MappedFields = %d, want 1", result.MappedFields)
	}
}

// ---------------------------------------------------------------------------------------------
// loadSchemaMap / loadSpecSchemas: file I/O
// ---------------------------------------------------------------------------------------------

func TestLoadSchemaMapParsesFlowEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema-map.yaml")
	yamlText := `
mappings:
  - { schema: Client, field: legal_name, table: client, column: legal_name }
  - schema: ClientInput
    field: notes
    table: client
    column: notes
`
	if err := os.WriteFile(path, []byte(yamlText), 0o600); err != nil {
		t.Fatal(err)
	}
	mappings, err := loadSchemaMap(path)
	if err != nil {
		t.Fatalf("loadSchemaMap: %v", err)
	}
	if len(mappings) != 2 {
		t.Fatalf("mappings = %+v, want 2 entries", mappings)
	}
	if mappings[0].Schema != "Client" || mappings[0].Column != "legal_name" {
		t.Errorf("mappings[0] = %+v", mappings[0])
	}
}

func TestLoadSchemaMapMissingFile(t *testing.T) {
	if _, err := loadSchemaMap(filepath.Join(t.TempDir(), "does-not-exist.yaml")); err == nil {
		t.Fatal("loadSchemaMap on a missing file returned no error")
	}
}

func TestLoadSpecSchemasParsesComponents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spec.yaml")
	yamlText := `
components:
  schemas:
    Client:
      type: object
      properties:
        legal_name: { type: string }
`
	if err := os.WriteFile(path, []byte(yamlText), 0o600); err != nil {
		t.Fatal(err)
	}
	schemas, err := loadSpecSchemas(path)
	if err != nil {
		t.Fatalf("loadSpecSchemas: %v", err)
	}
	if _, found := resolveField(schemas, "Client", "legal_name"); !found {
		t.Error("legal_name not found after round tripping through loadSpecSchemas")
	}
}

// ---------------------------------------------------------------------------------------------
// loadSQLSchema: real migrations, real SQLite
// ---------------------------------------------------------------------------------------------

func TestLoadSQLSchemaReflectsRealMigrations(t *testing.T) {
	sqlSchema, err := loadSQLSchema(context.Background())
	if err != nil {
		t.Fatalf("loadSQLSchema: %v", err)
	}
	client, ok := sqlSchema["client"]
	if !ok {
		t.Fatal("client table missing from loaded schema")
	}
	if !client["legal_name"].NotNull {
		t.Error("client.legal_name.NotNull = false, want true")
	}
	if client["notes"].NotNull != true || !client["notes"].HasDefault {
		t.Errorf("client.notes = %+v, want NOT NULL with a DEFAULT", client["notes"])
	}
	if col, ok := client["logo_path"]; !ok || col.NotNull {
		t.Errorf("client.logo_path = %+v (ok=%v), want a nullable column", col, ok)
	}

	// The historical bug, confirmed fixed: these two remain nullable, no DEFAULT.
	report, ok := sqlSchema["generated_report"]
	if !ok {
		t.Fatal("generated_report table missing from loaded schema")
	}
	if report["size_bytes"].NotNull {
		t.Error("generated_report.size_bytes.NotNull = true, want false: migrations/0004 relaxed this")
	}
	if report["sha256"].NotNull {
		t.Error("generated_report.sha256.NotNull = true, want false: migrations/0004 relaxed this")
	}
}

// ---------------------------------------------------------------------------------------------
// runNullabilityCheck: the I/O wrapper, against real migrations but fixture spec/map files
// ---------------------------------------------------------------------------------------------

func TestRunNullabilityCheckPassesWithNoMappings(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "spec.yaml")
	mapPath := filepath.Join(dir, "schema-map.yaml")
	if err := os.WriteFile(specPath, []byte("components:\n  schemas: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mapPath, []byte("mappings: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := runNullabilityCheck(context.Background(), specPath, mapPath, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, want 0, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "0 of 0") {
		t.Errorf("stdout = %q, want the coverage line for an empty document", out.String())
	}
}

// TestRunNullabilityCheckFailsOnMismatch maps a fixture schema field to a real column
// (client.legal_name, genuinely NOT NULL with no DEFAULT) with contradicting nullability, so the
// mismatch comes from the real, embedded-migration schema, not a faked one.
func TestRunNullabilityCheckFailsOnMismatch(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "spec.yaml")
	mapPath := filepath.Join(dir, "schema-map.yaml")
	specYAML := "components:\n  schemas:\n    Fake:\n      type: object\n      properties:\n        legal_name: { type: [string, \"null\"] }\n"
	mapYAML := "mappings:\n  - { schema: Fake, field: legal_name, table: client, column: legal_name }\n"
	if err := os.WriteFile(specPath, []byte(specYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mapPath, []byte(mapYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := runNullabilityCheck(context.Background(), specPath, mapPath, &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1, stdout = %s", code, out.String())
	}
	if !strings.Contains(errOut.String(), "legal_name") {
		t.Errorf("stderr = %q, want it to name legal_name", errOut.String())
	}
}

func TestRunNullabilityCheckFailsOnBrokenMapping(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "spec.yaml")
	mapPath := filepath.Join(dir, "schema-map.yaml")
	if err := os.WriteFile(specPath, []byte("components:\n  schemas: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mapYAML := "mappings:\n  - { schema: NoSuchSchema, field: x, table: client, column: legal_name }\n"
	if err := os.WriteFile(mapPath, []byte(mapYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := runNullabilityCheck(context.Background(), specPath, mapPath, &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "stale") {
		t.Errorf("stderr = %q, want it to flag the mapping as stale", errOut.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Integration: the real repo, right now
// ---------------------------------------------------------------------------------------------

// TestRealSchemaMapHasNoBlockingDivergence runs the exact check CI and `make check` run: the real
// api/schema-map.yaml against the real api/openapi.yaml and the schema every embedded migration
// actually produces. This is the test that would have caught the historical
// generated_report/GeneratedReport divergence CLAUDE.md records, and the one that keeps catching
// its like for every task after this one.
func TestRealSchemaMapHasNoBlockingDivergence(t *testing.T) {
	schemas, err := loadSpecSchemas(filepath.Join("..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("loadSpecSchemas: %v", err)
	}
	mappings, err := loadSchemaMap(filepath.Join("..", "..", "api", "schema-map.yaml"))
	if err != nil {
		t.Fatalf("loadSchemaMap: %v", err)
	}
	sqlSchema, err := loadSQLSchema(context.Background())
	if err != nil {
		t.Fatalf("loadSQLSchema: %v", err)
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	if len(result.Broken) != 0 {
		t.Errorf("schema-map.yaml has stale entries:\n%s", strings.Join(result.Broken, "\n"))
	}
	if len(result.Mismatches) != 0 {
		t.Errorf("nullability mismatches between the contract and the schema:\n%s", strings.Join(result.Mismatches, "\n"))
	}
	if result.MappedFields == 0 {
		t.Error("MappedFields = 0, want a real, non-zero mapped count")
	}
	t.Logf("schema-map coverage: %d of %d contract fields mapped", result.MappedFields, result.TotalFields)
}

// ---------------------------------------------------------------------------------------------
// fieldNullable: the three forms that carry nullability, and the one that no longer does
// ---------------------------------------------------------------------------------------------

// TestFieldNullableReadsEveryFormThatCarriesIt is the table the three existing forms needed and did
// not have, plus the two the 3.1 conversion introduced. The first three are behaviour that already
// existed and must not regress; oneOf and anyOf are how a nullable $ref is spelled once "nullable"
// is gone, since a reference cannot carry a type union of its own.
func TestFieldNullableReadsEveryFormThatCarriesIt(t *testing.T) {
	schemas := map[string]any{
		"Status":        map[string]any{"type": "string", "enum": []any{"open", "closed"}},
		"MaybeStatus":   map[string]any{"type": []any{"string", "null"}},
		"Signature":     map[string]any{"type": "object"},
		"DeepReference": map[string]any{"$ref": "#/components/schemas/MaybeStatus"},
	}
	ref := func(name string) map[string]any {
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}

	for _, tc := range []struct {
		name string
		def  any
		want bool
		why  string
	}{
		{
			name: "type union including null", def: map[string]any{"type": []any{"string", "null"}},
			want: true, why: "the 3.1 form for a typed field",
		},
		{
			name: "plain type", def: map[string]any{"type": "string"},
			want: false, why: "a single type that is not null",
		},
		{
			name: "type that is only null", def: map[string]any{"type": "null"},
			want: true, why: "the branch a oneOf union is built from",
		},
		{
			name: "ref to a nullable schema", def: ref("MaybeStatus"),
			want: true, why: "the target's own type union decides",
		},
		{
			name: "ref to a non-nullable schema", def: ref("Status"),
			want: false, why: "the target is a plain string",
		},
		{
			name: "ref through a ref", def: ref("DeepReference"),
			want: true, why: "resolution follows as far as the chain goes",
		},
		{
			name: "allOf wrapping a nullable ref",
			def:  map[string]any{"allOf": []any{ref("MaybeStatus")}},
			want: true, why: "the single-branch wrapper pattern api/openapi.yaml uses for read-only refs",
		},
		{
			name: "allOf wrapping a non-nullable ref",
			def:  map[string]any{"allOf": []any{ref("Status")}},
			want: false, why: "the wrapper adds nothing the target does not have",
		},
		{
			name: "oneOf of a ref and null",
			def:  map[string]any{"oneOf": []any{ref("Signature"), map[string]any{"type": "null"}}},
			want: true, why: "GeneratedReport.signature's own converted form",
		},
		{
			name: "anyOf of a ref and null",
			def:  map[string]any{"anyOf": []any{ref("Signature"), map[string]any{"type": "null"}}},
			want: true, why: "the same union written with the other keyword",
		},
		{
			name: "oneOf with no null branch",
			def:  map[string]any{"oneOf": []any{ref("Signature"), ref("Status")}},
			want: false, why: "a choice between two non-null shapes is not nullable",
		},
		{
			name: "the 3.0 nullable keyword alone",
			def:  map[string]any{"type": "string", "nullable": true},
			want: false,
			why: "3.1 removed the keyword, so reading it here would be the one place in the codebase" +
				" where it still means something; runNullableFormCheck refuses the document instead",
		},
		{
			name: "not a mapping at all", def: "just a string",
			want: false, why: "a node that is not an object carries no nullability",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fieldNullable(schemas, tc.def); got != tc.want {
				t.Errorf("fieldNullable = %t, want %t: %s", got, tc.want, tc.why)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// runNullableFormCheck: the refusal that keeps the eleventh from arriving
// ---------------------------------------------------------------------------------------------

func TestSpecDropsNullableKeyword(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"3.1.0", true},
		{"3.1", true},
		{"3.2.0", true},
		{"4.0.0", true},
		{"3.0.3", false},
		{"3.0", false},
		{"2.0", false},
		{"", false},
		{"not a version", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			if got := specDropsNullableKeyword(tc.version); got != tc.want {
				t.Errorf("specDropsNullableKeyword(%q) = %t, want %t", tc.version, got, tc.want)
			}
		})
	}
}

// writeSpecFile writes one fixture document and returns its path.
func writeSpecFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRunNullableFormCheckRefusesTheKeywordInA31Document is the refusal in both directions, and the
// third case is the one that says why the value is never read: "nullable: false" is as meaningless
// under 3.1 as "nullable: true", and accepting it as if the key were absent would leave the reader
// with a line that looks like a statement about the field and is not.
func TestRunNullableFormCheckRefusesTheKeywordInA31Document(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		wantCode int
		wantText string
	}{
		{
			name: "nullable: true under a 3.1 header",
			body: "openapi: 3.1.0\ncomponents:\n  schemas:\n    User:\n      properties:\n" +
				"        last_login_at:\n          type: string\n          nullable: true\n",
			wantCode: 1,
			wantText: "components.schemas.User.properties.last_login_at",
		},
		{
			name: "nullable: false under a 3.1 header",
			body: "openapi: 3.1.0\ncomponents:\n  schemas:\n    User:\n      properties:\n" +
				"        email:\n          type: string\n          nullable: false\n",
			wantCode: 1,
			wantText: "components.schemas.User.properties.email",
		},
		{
			name: "the 3.1 form itself",
			body: "openapi: 3.1.0\ncomponents:\n  schemas:\n    User:\n      properties:\n" +
				"        last_login_at:\n          type: [string, \"null\"]\n",
			wantCode: 0,
			wantText: "uses the nullable keyword nowhere",
		},
		{
			name: "the keyword in a 3.0 document, where it is still the right form",
			body: "openapi: 3.0.3\ncomponents:\n  schemas:\n    User:\n      properties:\n" +
				"        last_login_at:\n          type: string\n          nullable: true\n",
			wantCode: 0,
			wantText: "still has the nullable keyword",
		},
		{
			name: "the keyword outside components, in an inline response schema",
			body: "openapi: 3.1.0\npaths:\n  /things:\n    get:\n      responses:\n" +
				"        \"200\":\n          content:\n            application/json:\n" +
				"              schema:\n                type: string\n                nullable: true\n",
			wantCode: 1,
			wantText: "paths./things.get.responses.200.content.application/json.schema",
		},
		{
			name: "prose naming a nullable column is not the keyword",
			body: "openapi: 3.1.0\ncomponents:\n  schemas:\n    User:\n      properties:\n" +
				"        operator:\n          type: [string, \"null\"]\n" +
				"          description: Mirrors the nullable column it is read from.\n",
			wantCode: 0,
			wantText: "uses the nullable keyword nowhere",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := runNullableFormCheck(writeSpecFile(t, tc.body), &out, &errOut)
			if code != tc.wantCode {
				t.Errorf("code = %d, want %d. stdout=%q stderr=%q", code, tc.wantCode, out.String(), errOut.String())
			}
			combined := out.String() + errOut.String()
			if !strings.Contains(combined, tc.wantText) {
				t.Errorf("output does not mention %q:\n%s", tc.wantText, combined)
			}
		})
	}
}

// TestRunNullableFormCheckSaysBothCorrectForms is the half of the message that is not the verdict.
// A refusal that only says no costs the next reader the hour this task spent finding out that a
// $ref cannot carry a type union and that an enum omitting null forbids it regardless.
func TestRunNullableFormCheckSaysBothCorrectForms(t *testing.T) {
	body := "openapi: 3.1.0\ncomponents:\n  schemas:\n    User:\n      properties:\n" +
		"        thing:\n          nullable: true\n"
	var out, errOut bytes.Buffer
	if code := runNullableFormCheck(writeSpecFile(t, body), &out, &errOut); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	for _, want := range []string{`type: [string, "null"]`, `oneOf: [{$ref: ...}, {type: "null"}]`, "enum"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("the refusal never mentions %q:\n%s", want, errOut.String())
		}
	}
}

// TestRunNullableFormCheckFailsClosedOnAnUnreadableSpec: a check that cannot read its input has not
// found a clean document, and reporting zero findings would be the same output as a clean one.
func TestRunNullableFormCheckFailsClosedOnAnUnreadableSpec(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runNullableFormCheck(filepath.Join(t.TempDir(), "absent.yaml"), &out, &errOut); code != 1 {
		t.Errorf("code = %d, want 1 for a spec that cannot be read", code)
	}
	if code := runNullableFormCheck(writeSpecFile(t, "openapi: 3.1.0\n\tbad: [indent\n"), &out, &errOut); code != 1 {
		t.Errorf("code = %d, want 1 for a spec that cannot be parsed", code)
	}
}

// TestRealSpecsUseTheFormTheirVersionDeclares runs the refusal against the two contracts this
// repository publishes, which is the assertion the ten converted fields exist for.
func TestRealSpecsUseTheFormTheirVersionDeclares(t *testing.T) {
	for _, spec := range []string{"openapi.yaml", "openapi-portal.yaml"} {
		t.Run(spec, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := runNullableFormCheck(filepath.Join("..", "..", "api", spec), &out, &errOut)
			if code != 0 {
				t.Errorf("api/%s still uses the 3.0 nullable keyword:\n%s", spec, errOut.String())
			}
		})
	}
}
