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
//
// oneOf and anyOf are read the same way as allOf, and they are how a nullable $ref is spelled in
// 3.1: a reference cannot carry a type union of its own, so "this object or null" is a two-branch
// union with {"type": "null"} as the second branch (PortfolioDashboard.resume and
// GeneratedReport.signature, converted in task THE-SPEC-SAYS-NULL-THE-WAY-3.1-SAYS-IT). For oneOf
// and anyOf "one branch allows null" is exactly what nullability means; for allOf it is a
// deliberate over-read of the single-branch wrapper pattern above, kept as it was.
//
// It does not read the 3.0 "nullable" keyword, and that is not an omission: nullableKeywordFindings
// refuses the keyword outright in a document that declares 3.1, so there is no document in which
// this function could see it and no second place where its meaning is decided.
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
	for _, keyword := range []string{"allOf", "oneOf", "anyOf"} {
		branches, ok := node[keyword].([]any)
		if !ok {
			continue
		}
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

// nullableKeywordDoc is the whole document, read generically: the refusal below has to reach a
// "nullable" anywhere, including an inline schema under a path or a response, and not only the
// named schemas under components.
type nullableKeywordDoc struct {
	OpenAPI string `yaml:"openapi"`
	Root    any    `yaml:"-"`
}

// specDropsNullableKeyword reports whether version is an OpenAPI version that removed the 3.0
// "nullable" keyword, which is every 3.1 and later. Parsed rather than compared as a string so that
// 3.2 does not quietly stop being checked the day someone bumps the header.
//
// An unparseable or absent version is treated as not dropping it: this check exists to hold a
// document to its own declared version, and inventing a version it does not declare would be
// holding it to one nobody chose.
func specDropsNullableKeyword(version string) bool {
	var major, minor int
	if n, err := fmt.Sscanf(strings.TrimSpace(version), "%d.%d", &major, &minor); n < 2 || err != nil {
		return false
	}
	return major > 3 || (major == 3 && minor >= 1)
}

// nullableKeywordFindings walks node and returns the dotted path of every mapping that carries a
// "nullable" key, sorted. The key's value is never read: "nullable: false" is as meaningless in 3.1
// as "nullable: true" and misleads a reader in the same way, by looking like a statement about the
// field when the version it is written for ignores it entirely.
//
// The path is reported whole -- components.schemas.PortalAccount.properties.last_login_at -- rather
// than reduced to schema and field, because the walk is not limited to components.schemas and a
// shortened form would have nothing to say about the places it is not.
func nullableKeywordFindings(node any, path string, found *[]string) {
	switch typed := node.(type) {
	case map[string]any:
		if _, ok := typed["nullable"]; ok {
			*found = append(*found, path)
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			nullableKeywordFindings(typed[key], joinSpecPath(path, key), found)
		}
	case []any:
		for i, item := range typed {
			nullableKeywordFindings(item, fmt.Sprintf("%s[%d]", path, i), found)
		}
	}
}

func joinSpecPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// runNullableFormCheck holds specPath to the OpenAPI version it declares: in 3.1 the 3.0 "nullable"
// keyword no longer exists, so a field marked with it is read as non-nullable by every 3.1 consumer
// and by fieldNullable above. A generated client then types that field as never-null and receives
// null from a server that is behaving correctly, which is a defect in the contract rather than in
// either side of it.
//
// Ignoring the keyword is what let ten fields of api/openapi.yaml sit in the 3.0 form under a 3.1
// header, with one of them beside a sibling already written the new way; refusing it is what keeps
// the eleventh from arriving (task THE-SPEC-SAYS-NULL-THE-WAY-3.1-SAYS-IT). The message carries the
// correct form, both of them, because a refusal that only says no costs the next person the hour
// this one cost.
//
// Parsed and never grepped: api/openapi.yaml has a description whose prose names the nullable
// column it mirrors, and a text search cannot tell that from the keyword.
func runNullableFormCheck(specPath string, out, errOut io.Writer) int {
	// G304 false positive: specPath is cmd/peart/specdiff.go's own -spec or -portal-spec CLI flag,
	// process-startup only, the same provenance as loadSpecSchemas'.
	data, err := os.ReadFile(specPath) //nolint:gosec
	if err != nil {
		writeln(errOut, fmt.Sprintf("spec-diff: read %s: %v", specPath, err))
		return 1
	}
	var doc nullableKeywordDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		writeln(errOut, fmt.Sprintf("spec-diff: parse %s: %v", specPath, err))
		return 1
	}
	if err := yaml.Unmarshal(data, &doc.Root); err != nil {
		writeln(errOut, fmt.Sprintf("spec-diff: parse %s: %v", specPath, err))
		return 1
	}
	if !specDropsNullableKeyword(doc.OpenAPI) {
		writeln(out, fmt.Sprintf("nullable-form: %s declares OpenAPI %q, which still has the nullable"+
			" keyword; nothing to check", specPath, doc.OpenAPI))
		return 0
	}

	var found []string
	nullableKeywordFindings(doc.Root, "", &found)
	sort.Strings(found)
	if len(found) == 0 {
		writeln(out, fmt.Sprintf("nullable-form: %s declares OpenAPI %s and uses the nullable keyword"+
			" nowhere", specPath, doc.OpenAPI))
		return 0
	}

	writeln(errOut, fmt.Sprintf("%s declares OpenAPI %s, which removed the 3.0 \"nullable\" keyword,"+
		" but %d node(s) still carry it:", specPath, doc.OpenAPI, len(found)))
	for _, path := range found {
		writeln(errOut, "  "+path)
	}
	writeln(errOut, "  A 3.1 consumer ignores nullable and types the field as never-null. Declare null"+
		" in the type instead: type: [string, \"null\"] for a typed field, and, where the field is a"+
		" $ref that cannot carry a type, oneOf: [{$ref: ...}, {type: \"null\"}]. An enum needs null"+
		" among its own values too, or the union still forbids it.")
	return 1
}
