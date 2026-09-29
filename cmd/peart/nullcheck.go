// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/mentesan/peart/internal/store"
	"gopkg.in/yaml.v3"
)

// schemaMapping is one entry of api/schema-map.yaml: a single OpenAPI schema field, paired by hand
// with the SQL table column it is read from or written to. See that file's own header for why this
// is never inferred from names.
type schemaMapping struct {
	Schema string `yaml:"schema"`
	Field  string `yaml:"field"`
	Table  string `yaml:"table"`
	Column string `yaml:"column"`
}

type schemaMapFile struct {
	Mappings []schemaMapping `yaml:"mappings"`
}

// loadSchemaMap reads path (api/schema-map.yaml) and returns its declared mappings.
func loadSchemaMap(path string) ([]schemaMapping, error) {
	// G304 false positive: path is always cmd/peart/specdiff.go's own -schema-map CLI flag,
	// process-startup only, same as loadSpecSchemas below.
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc schemaMapFile
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return doc.Mappings, nil
}

// specSchemasDoc is the minimal shape nullcheck.go reads out of an OpenAPI document: just
// components.schemas, resolved generically as map[string]any since a JSON Schema's own shape --
// allOf composition, $ref, a nullable type union -- is exactly what needs walking here, not
// anything a single fixed Go struct could represent.
type specSchemasDoc struct {
	Components struct {
		Schemas map[string]any `yaml:"schemas"`
	} `yaml:"components"`
}

// loadSpecSchemas reads path and returns its components.schemas object.
func loadSpecSchemas(path string) (map[string]any, error) {
	// G304 false positive: path is always cmd/peart/specdiff.go's own -spec or -portal-spec CLI
	// flag, process-startup only.
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc specSchemasDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return doc.Components.Schemas, nil
}

// refName returns the schema name a "#/components/schemas/Foo" $ref points at.
func refName(ref string) string {
	const prefix = "#/components/schemas/"
	return strings.TrimPrefix(ref, prefix)
}

// resolvedSchema is one schema's properties and requiredness, merged across every allOf branch it
// composes. Finding, for instance, carries no properties of its own at the top level: it is
// FindingSummary allOf'd together with one anonymous object holding the rest.
type resolvedSchema struct {
	properties map[string]any
	required   map[string]bool
	// hasRequired distinguishes "this schema (or one of its allOf branches) declared a required
	// list, and field is not on it" from "no branch anywhere declared one at all." The two read
	// oppositely -- see fieldRequired -- because this codebase's response schemas mark optionality
	// through nullable typing, not through omitting keys from required (api/schema-map.yaml's
	// header explains why at length).
	hasRequired bool
}

// resolveSchema walks schemas[name], following $ref and allOf, and returns its merged view. seen
// guards against a schema that, directly or through allOf, ends up referring back to itself.
func resolveSchema(schemas map[string]any, name string, seen map[string]bool) resolvedSchema {
	if seen[name] {
		return resolvedSchema{properties: map[string]any{}, required: map[string]bool{}}
	}
	seen[name] = true
	node, _ := schemas[name].(map[string]any)
	return resolveNode(schemas, node, seen)
}

func resolveNode(schemas map[string]any, node map[string]any, seen map[string]bool) resolvedSchema {
	out := resolvedSchema{properties: map[string]any{}, required: map[string]bool{}}
	if node == nil {
		return out
	}

	if branches, ok := node["allOf"].([]any); ok {
		for _, branch := range branches {
			b, ok := branch.(map[string]any)
			if !ok {
				continue
			}
			var sub resolvedSchema
			if ref, ok := b["$ref"].(string); ok {
				sub = resolveSchema(schemas, refName(ref), seen)
			} else {
				sub = resolveNode(schemas, b, seen)
			}
			for k, v := range sub.properties {
				out.properties[k] = v
			}
			for k := range sub.required {
				out.required[k] = true
			}
			out.hasRequired = out.hasRequired || sub.hasRequired
		}
	}

	if props, ok := node["properties"].(map[string]any); ok {
		for k, v := range props {
			out.properties[k] = v
		}
	}
	if req, ok := node["required"].([]any); ok {
		out.hasRequired = true
		for _, name := range req {
			if s, ok := name.(string); ok {
				out.required[s] = true
			}
		}
	}
	return out
}

// fieldRequired reports whether field is required on a schema whose merged view is r: present in
// an explicitly declared required list when at least one branch declared one, or, when none did,
// true by convention -- a response schema with no required list at all is read as "every field
// always present," per api/schema-map.yaml's header.
func (r resolvedSchema) fieldRequired(field string) bool {
	if r.hasRequired {
		return r.required[field]
	}
	return true
}

// fieldNullable reports whether def -- one property's JSON Schema node -- allows the key to carry
// null: either its own type union includes "null", or, resolved through $ref or an
// allOf-wrapped-$ref (api/openapi.yaml's pattern for a read-only field that is just a reference to
// an enum, e.g. FindingSummary.verification_status), the schema it ultimately points at does.
func fieldNullable(schemas map[string]any, def any) bool {
	node, ok := def.(map[string]any)
	if !ok {
		return false
	}
	if t, ok := node["type"]; ok {
		return typeIncludesNull(t)
	}
	if ref, ok := node["$ref"].(string); ok {
		target := schemas[refName(ref)]
		return fieldNullable(schemas, target)
	}
	if branches, ok := node["allOf"].([]any); ok {
		for _, branch := range branches {
			if fieldNullable(schemas, branch) {
				return true
			}
		}
	}
	return false
}

func typeIncludesNull(t any) bool {
	switch v := t.(type) {
	case string:
		return v == "null"
	case []any:
		for _, item := range v {
			if s, _ := item.(string); s == "null" {
				return true
			}
		}
	}
	return false
}

// resolveField looks up schemaName.field in schemas and reports whether the contract permits it to
// be absent or null -- optional, nullable, or both -- and whether the field was found at all. A
// mapping naming a field that does not exist is a broken mapping, not silently skipped: see
// evaluateNullability.
func resolveField(schemas map[string]any, schemaName, field string) (permitsAbsence, found bool) {
	r := resolveSchema(schemas, schemaName, map[string]bool{})
	def, ok := r.properties[field]
	if !ok {
		return false, false
	}
	return fieldNullable(schemas, def) || !r.fieldRequired(field), true
}

// sqlColumn is one column's nullability shape, read from PRAGMA table_info.
type sqlColumn struct {
	NotNull    bool
	HasDefault bool
}

// identifierPattern is what loadSQLSchema requires of a table name before interpolating it into a
// PRAGMA statement: SQLite gives PRAGMA no way to bind a table name as a parameter, so this is
// defence in depth for a value that, in practice, only ever comes from sqlite_master on a database
// this process just migrated itself, never from outside input.
var identifierPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// loadSQLSchema builds a scratch SQLite database in a temporary directory, applies every embedded
// migration to it with store.Migrate -- the same code path the real application uses, so this
// reflects the schema those migrations actually produce rather than a hand parse of their SQL text
// -- and returns every table's column nullability. The scratch database is removed before this
// function returns.
func loadSQLSchema(ctx context.Context) (map[string]map[string]sqlColumn, error) {
	dir, err := os.MkdirTemp("", "peart-spec-diff-")
	if err != nil {
		return nil, fmt.Errorf("create scratch directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	db, err := store.Open(filepath.Join(dir, "schema.db"))
	if err != nil {
		return nil, fmt.Errorf("open scratch database: %w", err)
	}
	defer func() { _ = db.Close() }()

	if err := store.Migrate(ctx, db); err != nil {
		return nil, fmt.Errorf("apply migrations: %w", err)
	}

	tables, err := listTables(ctx, db)
	if err != nil {
		return nil, err
	}

	result := make(map[string]map[string]sqlColumn, len(tables))
	for _, table := range tables {
		if !identifierPattern.MatchString(table) {
			return nil, fmt.Errorf("refusing to introspect table with unexpected name %q", table)
		}
		cols, err := loadTableColumns(ctx, db, table)
		if err != nil {
			return nil, err
		}
		result[table] = cols
	}
	return result, nil
}

func listTables(ctx context.Context, db *sql.DB) (tables []string, err error) {
	rows, err := db.QueryContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("list tables: %w", cerr)
		}
	}()

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan table name: %w", err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	return tables, nil
}

func loadTableColumns(ctx context.Context, db *sql.DB, table string) (cols map[string]sqlColumn, err error) {
	// table is validated by identifierPattern before this is ever called; see loadSQLSchema.
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return nil, fmt.Errorf("read columns of %s: %w", table, err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("read columns of %s: %w", table, cerr)
		}
	}()

	cols = map[string]sqlColumn{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("scan column of %s: %w", table, err)
		}
		cols[name] = sqlColumn{NotNull: notNull == 1, HasDefault: dflt.Valid}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read columns of %s: %w", table, err)
	}
	return cols, nil
}

// nullabilityResult is evaluateNullability's output.
type nullabilityResult struct {
	// Broken names a mapping entry whose schema, field, table or column no longer exists: a stale
	// entry in api/schema-map.yaml, always a bug in the map itself, not a finding about the product.
	Broken []string
	// Mismatches names a mapped pair whose nullability posture disagrees between contract and
	// column -- the check this task exists to run.
	Mismatches []string
	// TotalFields and MappedFields back the coverage line: how many properties exist across every
	// schema in the document, and how many of them appear in api/schema-map.yaml at all.
	TotalFields  int
	MappedFields int
}

// evaluateNullability is the pure comparison at the heart of this check: no file, network or
// database I/O, so every case belongs in a table-driven unit test rather than the slower
// integration test against the real repository (see TestRealSchemaMapHasNoBlockingDivergence).
//
// For each mapped pair, a mismatch is reported when the contract permits absence (the field is
// optional, nullable, or both) while the column requires a value (NOT NULL with no DEFAULT to fall
// back on), or the exact inverse: the contract marks the field required and non-nullable while the
// column allows NULL. Either direction means the two artefacts, each validated independently
// against its own source of truth, no longer agree on whether a value must be there.
func evaluateNullability(mappings []schemaMapping, schemas map[string]any, sqlSchema map[string]map[string]sqlColumn) nullabilityResult {
	var result nullabilityResult

	for _, m := range mappings {
		permitsAbsence, found := resolveField(schemas, m.Schema, m.Field)
		if !found {
			result.Broken = append(result.Broken, fmt.Sprintf(
				"%s.%s: no such field on schema %s (api/schema-map.yaml is stale)", m.Schema, m.Field, m.Schema))
			continue
		}

		cols, ok := sqlSchema[m.Table]
		if !ok {
			result.Broken = append(result.Broken, fmt.Sprintf(
				"%s.%s -> %s.%s: no such table %q (api/schema-map.yaml is stale)",
				m.Schema, m.Field, m.Table, m.Column, m.Table))
			continue
		}
		col, ok := cols[m.Column]
		if !ok {
			result.Broken = append(result.Broken, fmt.Sprintf(
				"%s.%s -> %s.%s: no such column %q on table %q (api/schema-map.yaml is stale)",
				m.Schema, m.Field, m.Table, m.Column, m.Column, m.Table))
			continue
		}

		columnRequiresValue := col.NotNull && !col.HasDefault
		columnAllowsNull := !col.NotNull

		switch {
		case permitsAbsence && columnRequiresValue:
			result.Mismatches = append(result.Mismatches, fmt.Sprintf(
				"%s.%s is optional or nullable in the contract, but %s.%s is NOT NULL with no DEFAULT: "+
					"a write that follows the contract's own optionality can violate the database constraint",
				m.Schema, m.Field, m.Table, m.Column))
		case !permitsAbsence && columnAllowsNull:
			result.Mismatches = append(result.Mismatches, fmt.Sprintf(
				"%s.%s is required and non-nullable in the contract, but %s.%s allows NULL: "+
					"the database can hold a state the contract promises never to return absent or null",
				m.Schema, m.Field, m.Table, m.Column))
		}
	}

	sort.Strings(result.Broken)
	sort.Strings(result.Mismatches)

	mapped := make(map[string]bool, len(mappings))
	for _, m := range mappings {
		mapped[m.Schema+"."+m.Field] = true
	}
	for name := range schemas {
		r := resolveSchema(schemas, name, map[string]bool{})
		for field := range r.properties {
			result.TotalFields++
			if mapped[name+"."+field] {
				result.MappedFields++
			}
		}
	}

	return result
}

// runNullabilityCheck loads specPath's schemas and schemaMapPath's mappings, builds a scratch
// database from every embedded migration, and reports the comparison. Broken mappings and
// nullability mismatches are always blocking, unlike a spec route with no registration yet: a
// contract that promises something its own table cannot hold is wrong the moment it is written,
// not merely incomplete, so there is no -strict gate on this half of spec-diff.
func runNullabilityCheck(ctx context.Context, specPath, schemaMapPath string, out, errOut io.Writer) int {
	schemas, err := loadSpecSchemas(specPath)
	if err != nil {
		writeln(errOut, fmt.Sprintf("spec-diff: %v", err))
		return 1
	}
	mappings, err := loadSchemaMap(schemaMapPath)
	if err != nil {
		writeln(errOut, fmt.Sprintf("spec-diff: %v", err))
		return 1
	}
	sqlSchema, err := loadSQLSchema(ctx)
	if err != nil {
		writeln(errOut, fmt.Sprintf("spec-diff: %v", err))
		return 1
	}

	result := evaluateNullability(mappings, schemas, sqlSchema)
	blocking := false

	if len(result.Broken) > 0 {
		blocking = true
		writeln(errOut, "schema-map.yaml entries that no longer match the contract or the schema:")
		for _, r := range result.Broken {
			writeln(errOut, "  "+r)
		}
	}
	if len(result.Mismatches) > 0 {
		blocking = true
		writeln(errOut, "nullability mismatches between the contract and the schema:")
		for _, r := range result.Mismatches {
			writeln(errOut, "  "+r)
		}
	}

	writeln(out, fmt.Sprintf("schema-map: %d of %d contract fields checked against SQL nullability, %d not mapped",
		result.MappedFields, result.TotalFields, result.TotalFields-result.MappedFields))

	if blocking {
		return 1
	}
	return 0
}
