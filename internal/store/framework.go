// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/framework"
)

// Framework is one row of the framework table: a named, versioned test methodology catalogue,
// global to the installation (ADR 0003), never scoped to any one engagement or client. TestCaseCount
// is not a column; it is counted live from test_case on every read, the same denormalisation
// api/openapi.yaml's own Framework schema asks for.
//
// Family, Locale, License, Attribution and DerivedFromID back docs/framework-format.md sections 4
// and 7 (migrations/0002_framework_provenance.sql): Family plus Version plus Locale is the
// catalogue's identity, unique across the installation; License and Attribution carry provenance
// for a catalogue derived from an external methodology; DerivedFromID records which framework a
// customised copy came from, when it came from one.
type Framework struct {
	ID          string
	Slug        string
	Name        string
	Version     string
	Description string
	IsSeed      bool
	// IsActive mirrors framework.is_active (migrations/0001): written 1 at CreateFramework, never
	// updated by any writer in this file today -- there is no "retire a framework" operation the way
	// LibraryItem's own is_active has one. Read here anyway (task FRAMEWORKS-RESTYLE-1's own
	// provenance badges) rather than left unselected, so a future writer of it needs to add no SELECT
	// of its own, and so the field is honest about the column's real value instead of silently always
	// true.
	IsActive      bool
	TestCaseCount int
	Family        string
	Locale        string
	License       string
	Attribution   string
	DerivedFromID *string
	// SourceURL is framework.source_url (migrations/0001): the catalogue file's own optional
	// source.url, written at CreateFramework but -- like IsActive above -- never selected back
	// before task FRAMEWORKS-RESTYLE-1, which is the first caller to need it (the detail drawer's
	// own metadata).
	SourceURL *string
}

// ListFrameworks returns every framework the installation has, keyset paginated by id (a ULID, so
// also import order) -- the same shape ListTestCases already uses for the same reason: a fixed,
// stable order pagination can key off, not necessarily a display order.
func (s *Store) ListFrameworks(ctx context.Context, after string, limit int) (frameworks []Framework, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.id, f.slug, f.name, f.version, f.description, f.is_seed, f.is_active,
		       (SELECT count(*) FROM test_case tc WHERE tc.framework_id = f.id AND tc.is_active = 1),
		       f.family, f.locale, f.license, f.attribution, f.derived_from_id, f.source_url
		FROM framework f
		WHERE ? = '' OR f.id > ?
		ORDER BY f.id
		LIMIT ?`,
		after, after, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list frameworks: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var f Framework
		var derivedFromID, sourceURL sql.NullString
		if err := rows.Scan(&f.ID, &f.Slug, &f.Name, &f.Version, &f.Description, &f.IsSeed, &f.IsActive, &f.TestCaseCount,
			&f.Family, &f.Locale, &f.License, &f.Attribution, &derivedFromID, &sourceURL); err != nil {
			return nil, fmt.Errorf("store: list frameworks: scan: %w", err)
		}
		if derivedFromID.Valid {
			f.DerivedFromID = &derivedFromID.String
		}
		if sourceURL.Valid {
			f.SourceURL = &sourceURL.String
		}
		frameworks = append(frameworks, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list frameworks: %w", err)
	}
	return frameworks, nil
}

// ErrUnknownFramework means SetEngagementFrameworks was asked to adopt a frameworkID that does not
// name an existing framework. Mirrors ErrUnknownMember (SetEngagementMembers): the id is checked
// against the installation's own catalogue, not merely a syntactic string.
var ErrUnknownFramework = errors.New("store: not a known framework")

// SetEngagementFrameworks replaces engagementID's entire adopted-framework set with frameworkIDs,
// the same PUT-the-whole-list semantics and delete-then-insert transaction SetEngagementMembers
// already uses for the same reason: a caller never observes a partial list. Adopting a framework
// here is exactly what freezes it (IsFrameworkAdopted derives from engagement_framework's own
// existence, docs/framework-format.md section 4); removing the only engagement that had adopted one
// un-freezes it just as automatically, with no separate code path for either direction.
//
// It returns ErrNotFound if engagementID does not name an existing Engagement, or
// ErrUnknownFramework naming the first offending id if any entry in frameworkIDs is not a known
// framework.
func (s *Store) SetEngagementFrameworks(
	ctx context.Context, engagementID string, frameworkIDs []string,
) ([]Framework, error) {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		existsErr := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM engagement WHERE id = ?`, engagementID,
		).Scan(&exists)
		if existsErr != nil {
			return fmt.Errorf("check engagement %s exists: %w", engagementID, existsErr)
		}
		if exists == 0 {
			return ErrNotFound
		}

		deduped := make([]string, 0, len(frameworkIDs))
		seen := make(map[string]bool, len(frameworkIDs))
		for _, id := range frameworkIDs {
			if !seen[id] {
				seen[id] = true
				deduped = append(deduped, id)
			}
		}

		for _, id := range deduped {
			var frameworkExists int
			checkErr := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM framework WHERE id = ?`, id,
			).Scan(&frameworkExists)
			if checkErr != nil {
				return fmt.Errorf("check framework %s exists: %w", id, checkErr)
			}
			if frameworkExists == 0 {
				return fmt.Errorf("%w: %s", ErrUnknownFramework, id)
			}
		}

		if _, err := tx.ExecContext(ctx,
			`DELETE FROM engagement_framework WHERE engagement_id = ?`, engagementID,
		); err != nil {
			return fmt.Errorf("clear frameworks of engagement %s: %w", engagementID, err)
		}
		for position, id := range deduped {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, ?)`,
				engagementID, id, position,
			); err != nil {
				return fmt.Errorf("insert framework %s of engagement %s: %w", id, engagementID, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: set frameworks of engagement %s: %w", engagementID, err)
	}
	return s.ListEngagementFrameworks(ctx, engagementID)
}

// ExportFramework returns the framework identified by id, marshalled back into the catalogue file
// format (framework.Export), under its own original family, version and locale identity --
// docs/framework-format.md section 5's own closing promise, "exportar um framework produz de volta
// um arquivo equivalente ao importado," made reachable by HTTP rather than only proven by
// TestImportExportRoundTripIsEquivalent against an in-memory Catalogue.
func (s *Store) ExportFramework(ctx context.Context, id string) ([]byte, error) {
	fw, err := s.GetFramework(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("store: export framework %s: %w", id, err)
	}
	cat, err := s.loadFrameworkAsCatalogue(ctx, fw, fw.Family, fw.Version, fw.Locale)
	if err != nil {
		return nil, fmt.Errorf("store: export framework %s: %w", id, err)
	}
	data, err := framework.Export(cat)
	if err != nil {
		return nil, fmt.Errorf("store: export framework %s: %w", id, err)
	}
	return data, nil
}

// ListEngagementFrameworks returns the frameworks engagementID has adopted, in adoption order
// (engagement_framework.position, then name to break ties deterministically).
func (s *Store) ListEngagementFrameworks(ctx context.Context, engagementID string) (frameworks []Framework, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.id, f.slug, f.name, f.version, f.description, f.is_seed, f.is_active,
		       (SELECT count(*) FROM test_case tc WHERE tc.framework_id = f.id AND tc.is_active = 1),
		       f.family, f.locale, f.license, f.attribution, f.derived_from_id, f.source_url
		FROM framework f
		JOIN engagement_framework ef ON ef.framework_id = f.id
		WHERE ef.engagement_id = ?
		ORDER BY ef.position, f.name`,
		engagementID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list frameworks adopted by engagement %s: %w", engagementID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var f Framework
		var derivedFromID, sourceURL sql.NullString
		if err := rows.Scan(&f.ID, &f.Slug, &f.Name, &f.Version, &f.Description, &f.IsSeed, &f.IsActive, &f.TestCaseCount,
			&f.Family, &f.Locale, &f.License, &f.Attribution, &derivedFromID, &sourceURL); err != nil {
			return nil, fmt.Errorf("store: list frameworks adopted by engagement %s: scan: %w", engagementID, err)
		}
		if derivedFromID.Valid {
			f.DerivedFromID = &derivedFromID.String
		}
		if sourceURL.Valid {
			f.SourceURL = &sourceURL.String
		}
		frameworks = append(frameworks, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list frameworks adopted by engagement %s: %w", engagementID, err)
	}
	return frameworks, nil
}

// TestCase is one row of the test_case table, with its own category's name denormalised alongside --
// api/openapi.yaml's TestCase schema carries both, the same reasoning coverage.go's Coverage type
// documents for TestCaseCode/CategoryID.
type TestCase struct {
	ID           string
	FrameworkID  string
	CategoryID   string
	CategoryName string
	Code         string
	Title        string
	Description  string
	IsActive     bool
}

// Category is one row of test_case_category: a named grouping of test cases within a Framework.
type Category struct {
	ID          string
	FrameworkID string
	Code        string
	Name        string
}

// ListTestCases returns frameworkID's active test cases, ordered by id (a ULID, so also catalogue
// import order) starting strictly after the id named by after, up to limit rows -- the same keyset
// pagination shape ListCoverage uses, required for the same reason: ORDER BY has to agree with the
// column the cursor compares against, or pagination silently skips or repeats rows. A caller wanting
// display order (by category, then position) sorts client side; this only has to be stable.
func (s *Store) ListTestCases(ctx context.Context, frameworkID, after string, limit int) ([]TestCase, error) {
	return s.listTestCases(ctx, frameworkID, after, limit, true)
}

// ListTestCasesIncludingInactive is ListTestCases' own sibling with the is_active = 1 filter
// dropped: reactivating a test case UpdateTestCase (task 15.7) turned off needs a way to see it
// again in the first place, which ListTestCases alone can never offer once a test case is off. A
// separate method, not a parameter threaded onto ListTestCases, so none of that method's own many
// existing callers -- every one of them reading "the test cases a coverage picker or a finding's
// origin selector should offer," never "everything, active or not" -- have to change at all.
func (s *Store) ListTestCasesIncludingInactive(ctx context.Context, frameworkID, after string, limit int) ([]TestCase, error) {
	return s.listTestCases(ctx, frameworkID, after, limit, false)
}

func (s *Store) listTestCases(ctx context.Context, frameworkID, after string, limit int, activeOnly bool) (cases []TestCase, err error) {
	// activeFilter is one of two fixed, code-authored strings, never caller input -- the same
	// pattern internal/store/finding.go's own listFindingIDs already uses for a sort expression
	// selected by map lookup, not string concatenation of anything external.
	activeFilter := ""
	if activeOnly {
		activeFilter = "AND tc.is_active = 1"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT tc.id, tc.framework_id, tc.category_id, cat.name, tc.code, tc.title, tc.description, tc.is_active
		FROM test_case tc
		JOIN test_case_category cat ON cat.id = tc.category_id
		WHERE tc.framework_id = ? `+activeFilter+`
		  AND (? = '' OR tc.id > ?)
		ORDER BY tc.id
		LIMIT ?`,
		frameworkID, after, after, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list test cases of framework %s: %w", frameworkID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var tc TestCase
		if err := rows.Scan(
			&tc.ID, &tc.FrameworkID, &tc.CategoryID, &tc.CategoryName, &tc.Code, &tc.Title, &tc.Description, &tc.IsActive,
		); err != nil {
			return nil, fmt.Errorf("store: list test cases of framework %s: scan: %w", frameworkID, err)
		}
		cases = append(cases, tc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list test cases of framework %s: %w", frameworkID, err)
	}
	return cases, nil
}

// ErrFrameworkAdopted means frameworkID is referenced by at least one engagement_framework row.
// docs/framework-format.md section 4: "depois que um engajamento o adota, ele é imutável." There is
// no status column backing this -- IsFrameworkAdopted derives it live from the adoption link itself,
// which is the one fact that can never go stale relative to a cached flag.
var ErrFrameworkAdopted = errors.New("store: framework is adopted by an engagement and is immutable")

// ErrFrameworkIdentityConflict means the family, version and locale CreateFramework or
// DeriveFramework was asked to write already identify an existing framework
// (idx_framework_identity, migrations/0002_framework_provenance.sql).
var ErrFrameworkIdentityConflict = errors.New("store: a framework with this family, version and locale already exists")

// ErrCategoryCodeConflict means the code CreateCategory was asked to write already identifies a
// category of the same framework (idx_category_code).
var ErrCategoryCodeConflict = errors.New("store: a category with this code already exists in this framework")

// ErrTestCaseCodeConflict means the code CreateTestCase was asked to write already identifies a
// test case of the same framework (idx_test_case_code).
var ErrTestCaseCodeConflict = errors.New("store: a test case with this code already exists in this framework")

// ErrFrameworkNotDeletable means DeleteFramework was asked to remove a framework that is not a
// derived copy (derived_from_id IS NULL): the seed catalogue (reimport recreates it) or one
// imported directly from a file. Deletion closes the derive -> edit -> discard cycle task
// FRAMEWORK-DELETE gives a customised copy; extending it to an imported, non-derived framework is
// deliberately left for a future task to decide, not assumed here.
var ErrFrameworkNotDeletable = errors.New("store: only a derived framework can be deleted")

// ErrFrameworkCovered means DeleteFramework was refused because at least one of the framework's own
// test cases already has a coverage row (coverage.test_case_id is ON DELETE RESTRICT,
// migrations/0001_init.sql): the schema itself would refuse the cascade with an opaque constraint
// error, so this is checked first and named.
var ErrFrameworkCovered = errors.New(
	"store: framework has test cases already covered by an engagement and cannot be deleted")

// GetFramework returns the Framework identified by id, or ErrNotFound.
func (s *Store) GetFramework(ctx context.Context, id string) (Framework, error) {
	return getFramework(ctx, s.db, id)
}

func getFramework(ctx context.Context, q querier, id string) (Framework, error) {
	var f Framework
	var derivedFromID, sourceURL sql.NullString
	err := q.QueryRowContext(ctx, `
		SELECT f.id, f.slug, f.name, f.version, f.description, f.is_seed, f.is_active,
		       (SELECT count(*) FROM test_case tc WHERE tc.framework_id = f.id AND tc.is_active = 1),
		       f.family, f.locale, f.license, f.attribution, f.derived_from_id, f.source_url
		FROM framework f WHERE f.id = ?`, id,
	).Scan(&f.ID, &f.Slug, &f.Name, &f.Version, &f.Description, &f.IsSeed, &f.IsActive, &f.TestCaseCount,
		&f.Family, &f.Locale, &f.License, &f.Attribution, &derivedFromID, &sourceURL)
	if err != nil {
		return Framework{}, fmt.Errorf("store: get framework %s: %w", id, wrapNotFound(err))
	}
	if derivedFromID.Valid {
		f.DerivedFromID = &derivedFromID.String
	}
	if sourceURL.Valid {
		f.SourceURL = &sourceURL.String
	}
	return f, nil
}

// IsFrameworkAdopted reports whether frameworkID is frozen: at least one engagement has adopted it.
// This is the single source of truth every write in this file consults before mutating a framework
// or its content -- docs/framework-format.md section 4's "congelamento é derivado da existência de
// vínculo, sem coluna de estado."
func (s *Store) IsFrameworkAdopted(ctx context.Context, frameworkID string) (bool, error) {
	return isFrameworkAdopted(ctx, s.db, frameworkID)
}

func isFrameworkAdopted(ctx context.Context, q querier, frameworkID string) (bool, error) {
	var adopted bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM engagement_framework WHERE framework_id = ?)`, frameworkID,
	).Scan(&adopted)
	if err != nil {
		return false, fmt.Errorf("store: check adoption of framework %s: %w", frameworkID, err)
	}
	return adopted, nil
}

// frameworkSlug is the identity docs/framework-format.md section 2 worked example spells out --
// "owasp-wstg-4.2-en" -- family, version and locale joined by hyphens. It is a display and
// diagnostic convenience only; family+version+locale, not slug, is what idx_framework_identity
// actually enforces.
func frameworkSlug(family, version, locale string) string {
	return family + "-" + version + "-" + locale
}

// CreateFramework persists cat -- already parsed and validated by framework.Import -- as a new
// framework, together with its categories and test cases, in one transaction: every id,
// created_at and updated_at is assigned here, never carried in from the file. isSeed marks the
// catalogue shipped with the installation (framework.is_seed); every catalogue an administrator
// imports afterward passes false.
//
// A family+version+locale identity already in use is refused with ErrFrameworkIdentityConflict --
// docs/framework-format.md section 5 step 7's own conflict check, enforced here by
// idx_framework_identity rather than a separate SELECT, so the check and the insert can never race
// against a concurrent import of the same identity. The gentler half of step 7 -- reconciling an
// existing catalogue of the same identity in place instead of refusing outright -- now exists as
// UpsertSeedFramework, for the one caller that actually needs it: reimporting the installation's
// own seed catalogue after a correction. This method keeps refusing outright on purpose: an
// administrator's own upload (POST /frameworks/import) colliding with an existing identity is a
// mistake to report, never content to silently merge, and DeriveFramework's own new identity is
// meant to be genuinely new.
func (s *Store) CreateFramework(ctx context.Context, cat *framework.Catalogue, isSeed bool) (Framework, error) {
	return s.createFramework(ctx, cat, isSeed, nil)
}

func (s *Store) createFramework(ctx context.Context, cat *framework.Catalogue, isSeed bool, derivedFromID *string) (fw Framework, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var innerErr error
		fw, innerErr = insertFramework(ctx, tx, s, cat, isSeed, derivedFromID)
		return innerErr
	})
	if err != nil {
		return Framework{}, err
	}
	return fw, nil
}

// insertFramework is createFramework's own transaction body, pulled out on its own so
// UpsertSeedFramework can run it inside a transaction it already opened -- to decide, atomically,
// whether an identity is absent (insert) or present (reconcile), without a second caller ever able
// to race between the lookup and the write.
func insertFramework(
	ctx context.Context, tx *sql.Tx, s *Store, cat *framework.Catalogue, isSeed bool, derivedFromID *string,
) (Framework, error) {
	now := formatTime(time.Now().UTC())
	fw := Framework{
		ID: s.ids.NewULID(time.Now().UTC()), Slug: frameworkSlug(cat.Family, cat.Version, cat.Locale),
		Name: cat.Name, Version: cat.Version, Description: cat.Description, IsSeed: isSeed, IsActive: true,
		Family: cat.Family, Locale: cat.Locale, License: cat.Source.License,
		Attribution: cat.Source.Attribution, DerivedFromID: derivedFromID,
	}

	var sourceURL, derivedFrom any
	if cat.Source.URL != "" {
		sourceURL = cat.Source.URL
		fw.SourceURL = &cat.Source.URL
	}
	if derivedFromID != nil {
		derivedFrom = *derivedFromID
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO framework (
			id, slug, name, version, description, source_url, is_seed, is_active,
			family, locale, license, attribution, derived_from_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?)`,
		fw.ID, fw.Slug, fw.Name, fw.Version, fw.Description, sourceURL, fw.IsSeed,
		fw.Family, fw.Locale, fw.License, fw.Attribution, derivedFrom, now, now,
	)
	if err != nil {
		if isConstraintViolation(err) {
			return Framework{}, fmt.Errorf("%w: family=%s version=%s locale=%s",
				ErrFrameworkIdentityConflict, fw.Family, fw.Version, fw.Locale)
		}
		return Framework{}, fmt.Errorf("insert framework: %w", err)
	}

	for _, category := range cat.Categories {
		categoryID := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO test_case_category (id, framework_id, code, name) VALUES (?, ?, ?, ?)`,
			categoryID, fw.ID, category.Code, category.Name,
		); err != nil {
			return Framework{}, fmt.Errorf("insert category %s: %w", category.Code, err)
		}

		for _, tc := range category.Tests {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO test_case (id, framework_id, category_id, code, title, description, is_active)
				VALUES (?, ?, ?, ?, ?, ?, 1)`,
				s.ids.NewULID(time.Now().UTC()), fw.ID, categoryID, tc.Code, tc.Title, tc.Description,
			); err != nil {
				return Framework{}, fmt.Errorf("insert test case %s: %w", tc.Code, err)
			}
		}
		fw.TestCaseCount += len(category.Tests)
	}
	return fw, nil
}

// FrameworkImportOutcome names what UpsertSeedFramework actually did with the identity it was
// asked to write.
type FrameworkImportOutcome string

const (
	FrameworkImportCreated    FrameworkImportOutcome = "created"
	FrameworkImportReconciled FrameworkImportOutcome = "reconciled"
)

// UpsertSeedFramework creates or reconciles the seed catalogue cat identifies by
// (family, version, locale) -- the "reimportado à vontade" half of docs/framework-format.md section
// 4 that CreateFramework's own doc comment says was deliberately left out until a caller needed it.
// A caller now does: cmd/peart seed's own -catalog flag and POST /frameworks/bundled both import a
// catalogue this codebase ships, not a caller-supplied upload, and both used to break outright on a
// second import of an already-corrected file (ErrFrameworkIdentityConflict), which is exactly the
// case a WSTG provenance fix needs to reach an installation that already imported the broken
// version.
//
// Absent, the identity is inserted exactly as CreateFramework would (FrameworkImportCreated).
// Present and itself a seed row (framework.is_seed), it is reconciled in place
// (FrameworkImportReconciled, reconcileFramework): framework.id survives, name/description/license/
// attribution/source_url are refreshed from cat, every category and test case in cat is upserted by
// its own stable code preserving its id, a test case the file no longer carries is deactivated
// (is_active = 0) rather than deleted whenever a coverage row or a finding's own origin still names
// it, and deleted outright otherwise, and a category left with no test case afterward is deleted too
// if nothing still references it.
//
// Present and not itself a seed row -- an administrator's own upload happens to occupy this exact
// identity -- reconciliation is refused with ErrFrameworkIdentityConflict rather than silently
// overwriting content this installation did not ship: reconciling is a promise this codebase can
// keep about its own bundled content, never about a stranger's file that happens to collide with it.
//
// This runs regardless of adoption, on purpose (see docs/framework-format.md section 4): the
// invariant that matters is that a covered test case never loses its id and is never deleted, not
// that the catalogue row stays frozen byte for byte once an engagement has adopted it. Refusing
// every reconciliation over an adopted framework would make it impossible to ever correct the seed
// catalogue on the one installation that most needs the correction -- one that already imported and
// already adopted the broken version.
func (s *Store) UpsertSeedFramework(
	ctx context.Context, cat *framework.Catalogue,
) (fw Framework, outcome FrameworkImportOutcome, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var id string
		var isSeed bool
		lookupErr := tx.QueryRowContext(ctx,
			`SELECT id, is_seed FROM framework WHERE family = ? AND version = ? AND locale = ?`,
			cat.Family, cat.Version, cat.Locale,
		).Scan(&id, &isSeed)
		switch {
		case errors.Is(lookupErr, sql.ErrNoRows):
			created, innerErr := insertFramework(ctx, tx, s, cat, true, nil)
			if innerErr != nil {
				return innerErr
			}
			fw = created
			outcome = FrameworkImportCreated
			return nil
		case lookupErr != nil:
			return fmt.Errorf("look up framework family=%s version=%s locale=%s: %w",
				cat.Family, cat.Version, cat.Locale, lookupErr)
		}

		if !isSeed {
			return fmt.Errorf("%w: family=%s version=%s locale=%s",
				ErrFrameworkIdentityConflict, cat.Family, cat.Version, cat.Locale)
		}

		reconciled, innerErr := reconcileFramework(ctx, tx, s, id, cat)
		if innerErr != nil {
			return innerErr
		}
		fw = reconciled
		outcome = FrameworkImportReconciled
		return nil
	})
	if err != nil {
		return Framework{}, "", fmt.Errorf("store: upsert seed framework family=%s version=%s locale=%s: %w",
			cat.Family, cat.Version, cat.Locale, err)
	}
	return fw, outcome, nil
}

// reconcileFramework brings the framework identified by id in line with cat, preserving its own id
// and the id of every category and test case cat still names -- the store/methodology_import.go
// precedent (reconcileMethodologySteps) applied to the framework plane: upsert by stable code
// (idx_category_code, idx_test_case_code), never delete-then-reinsert, because a coverage or finding
// row keys against the id directly, not against a position this file could ever reconstruct.
func reconcileFramework(
	ctx context.Context, tx *sql.Tx, s *Store, id string, cat *framework.Catalogue,
) (Framework, error) {
	now := formatTime(time.Now().UTC())
	var sourceURL any
	if cat.Source.URL != "" {
		sourceURL = cat.Source.URL
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE framework SET name = ?, description = ?, source_url = ?, license = ?, attribution = ?, updated_at = ?
		WHERE id = ?`,
		cat.Name, cat.Description, sourceURL, cat.Source.License, cat.Source.Attribution, now, id,
	); err != nil {
		return Framework{}, fmt.Errorf("update framework %s: %w", id, err)
	}

	keptCategories := make(map[string]bool, len(cat.Categories))
	keptTestCases := make(map[string]bool)

	for _, category := range cat.Categories {
		categoryID, err := upsertCategory(ctx, tx, s, id, category)
		if err != nil {
			return Framework{}, err
		}
		keptCategories[categoryID] = true

		for _, tc := range category.Tests {
			tcID, err := upsertFrameworkTestCase(ctx, tx, s, id, categoryID, tc)
			if err != nil {
				return Framework{}, err
			}
			keptTestCases[tcID] = true
		}
	}

	if err := reconcileSurplusTestCases(ctx, tx, id, keptTestCases); err != nil {
		return Framework{}, err
	}
	if err := reconcileSurplusCategories(ctx, tx, id, keptCategories); err != nil {
		return Framework{}, err
	}

	return getFramework(ctx, tx, id)
}

// upsertCategory writes category under frameworkID by its own stable code (idx_category_code),
// preserving the id an existing row of that code already has -- the same "conflict clause never
// touches id" shape upsertMethodologyStep already uses for the same reason.
func upsertCategory(
	ctx context.Context, tx *sql.Tx, s *Store, frameworkID string, category framework.Category,
) (string, error) {
	var categoryID string
	err := tx.QueryRowContext(ctx, `
		INSERT INTO test_case_category (id, framework_id, code, name) VALUES (?, ?, ?, ?)
		ON CONFLICT (framework_id, code) DO UPDATE SET name = excluded.name
		RETURNING id`,
		s.ids.NewULID(time.Now().UTC()), frameworkID, category.Code, category.Name,
	).Scan(&categoryID)
	if err != nil {
		return "", fmt.Errorf("upsert category %s of framework %s: %w", category.Code, frameworkID, err)
	}
	return categoryID, nil
}

// upsertFrameworkTestCase writes tc under frameworkID and categoryID by its own stable code
// (idx_test_case_code), preserving the id an existing row of that code already has, and forcing
// is_active = 1: a test case the file lists again after having been deactivated by a previous
// reconcile (removed, then reinstated in a later correction) is live again, no separate reactivation
// step required.
func upsertFrameworkTestCase(
	ctx context.Context, tx *sql.Tx, s *Store, frameworkID, categoryID string, tc framework.TestCase,
) (string, error) {
	var tcID string
	err := tx.QueryRowContext(ctx, `
		INSERT INTO test_case (id, framework_id, category_id, code, title, description, is_active)
		VALUES (?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT (framework_id, code) DO UPDATE SET
			category_id = excluded.category_id, title = excluded.title, description = excluded.description,
			is_active = 1
		RETURNING id`,
		s.ids.NewULID(time.Now().UTC()), frameworkID, categoryID, tc.Code, tc.Title, tc.Description,
	).Scan(&tcID)
	if err != nil {
		return "", fmt.Errorf("upsert test case %s of framework %s: %w", tc.Code, frameworkID, err)
	}
	return tcID, nil
}

// reconcileSurplusTestCases brings frameworkID's own test_case rows in line with kept, the set of
// ids the reconcile above just wrote or refreshed: a row not in kept is one cat no longer carries.
// Referenced by a coverage row (coverage.test_case_id) or a finding's own origin
// (finding.origin_test_case_id), it is deactivated (is_active = 0) rather than deleted -- the row,
// its id and the coverage or finding that names it all survive, only the checklist stops offering
// it as active -- and deleted outright otherwise, since nothing depends on it. This is
// docs/framework-format.md section 4's own coverage-safety guarantee, made concrete: a covered test
// case never loses its id and is never removed, whether or not its framework has been adopted.
func reconcileSurplusTestCases(ctx context.Context, tx *sql.Tx, frameworkID string, kept map[string]bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM test_case WHERE framework_id = ?`, frameworkID)
	if err != nil {
		return fmt.Errorf("list test cases of framework %s: %w", frameworkID, err)
	}
	var surplus []string
	for rows.Next() {
		var tcID string
		if err := rows.Scan(&tcID); err != nil {
			return errors.Join(fmt.Errorf("scan test case of framework %s: %w", frameworkID, err), rows.Close())
		}
		if !kept[tcID] {
			surplus = append(surplus, tcID)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("list test cases of framework %s: %w", frameworkID, err)
	}

	for _, tcID := range surplus {
		var referenced bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(SELECT 1 FROM coverage WHERE test_case_id = ?)
				OR EXISTS(SELECT 1 FROM finding WHERE origin_test_case_id = ?)`,
			tcID, tcID,
		).Scan(&referenced); err != nil {
			return fmt.Errorf("check references to test case %s: %w", tcID, err)
		}
		if referenced {
			if _, err := tx.ExecContext(ctx, `UPDATE test_case SET is_active = 0 WHERE id = ?`, tcID); err != nil {
				return fmt.Errorf("deactivate test case %s: %w", tcID, err)
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM test_case WHERE id = ?`, tcID); err != nil {
			return fmt.Errorf("delete test case %s: %w", tcID, err)
		}
	}
	return nil
}

// reconcileSurplusCategories removes frameworkID's own test_case_category rows cat no longer names
// (kept is the set reconcileFramework just wrote or refreshed) and that no test case, active or
// deactivated, references any more. A surplus category still holding a test case
// reconcileSurplusTestCases just deactivated is left in place on purpose: deleting it would cascade
// onto that test case (test_case.category_id is ON DELETE CASCADE), destroying the very row the
// coverage-safety guarantee above just preserved.
func reconcileSurplusCategories(ctx context.Context, tx *sql.Tx, frameworkID string, kept map[string]bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM test_case_category WHERE framework_id = ?`, frameworkID)
	if err != nil {
		return fmt.Errorf("list categories of framework %s: %w", frameworkID, err)
	}
	var surplus []string
	for rows.Next() {
		var catID string
		if err := rows.Scan(&catID); err != nil {
			return errors.Join(fmt.Errorf("scan category of framework %s: %w", frameworkID, err), rows.Close())
		}
		if !kept[catID] {
			surplus = append(surplus, catID)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("list categories of framework %s: %w", frameworkID, err)
	}

	for _, catID := range surplus {
		var hasTestCases bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM test_case WHERE category_id = ?)`, catID,
		).Scan(&hasTestCases); err != nil {
			return fmt.Errorf("check test cases of category %s: %w", catID, err)
		}
		if hasTestCases {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM test_case_category WHERE id = ?`, catID); err != nil {
			return fmt.Errorf("delete category %s: %w", catID, err)
		}
	}
	return nil
}

// FrameworkUpdateInput is UpdateFramework's patch: the two fields docs/framework-format.md section
// 4 means by "pode ser corrigido... à vontade" while a framework is not yet adopted. Nothing about
// a framework's identity (family, version, locale) or its content (categories, test cases) is
// editable through this method; correcting content is a reimport, and identity is fixed at
// creation, per section 4's own "versão nova é um framework novo."
type FrameworkUpdateInput struct {
	Name        string
	Description string
}

// UpdateFramework corrects name and description of the framework identified by id. Refused with
// ErrFrameworkAdopted once any engagement has adopted it: docs/framework-format.md section 4's
// freeze rule, checked here rather than left to a UNIQUE or CHECK constraint, because "adopted"
// is a join against engagement_framework, not a property the framework row can enforce on itself.
func (s *Store) UpdateFramework(ctx context.Context, id string, in FrameworkUpdateInput) (fw Framework, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// Checked and written inside the same transaction, not as two separate round trips:
		// SQLite's own transaction isolation is what makes "not adopted" still true at the
		// moment of the UPDATE, not merely at the moment this method started.
		adopted, err := isFrameworkAdopted(ctx, tx, id)
		if err != nil {
			return err
		}
		if adopted {
			return ErrFrameworkAdopted
		}

		now := formatTime(time.Now().UTC())
		result, err := tx.ExecContext(ctx,
			`UPDATE framework SET name = ?, description = ?, updated_at = ? WHERE id = ?`,
			in.Name, in.Description, now, id,
		)
		if err != nil {
			return fmt.Errorf("update framework %s: %w", id, err)
		}
		if err := requireRowsAffected(result); err != nil {
			return fmt.Errorf("update framework %s: %w", id, err)
		}

		fw, err = getFramework(ctx, tx, id)
		return err
	})
	if err != nil {
		return Framework{}, err
	}
	return fw, nil
}

// DeleteFramework removes the derived framework identified by id, together with its own categories
// and test cases (test_case_category and test_case both cascade away with it, ON DELETE CASCADE).
// A finding that originated from one of those test cases survives, its own OriginTestCaseID set to
// NULL (finding.origin_test_case_id, ON DELETE SET NULL); a framework derived from this one survives
// too, its own DerivedFromID set to NULL the same way -- neither is a reason to refuse the delete,
// only provenance is lost.
//
// Refused with ErrFrameworkNotDeletable unless id names a derived framework (derived_from_id IS NOT
// NULL) -- a seed or directly imported framework is not deletable here (see that error's own doc
// comment) -- with ErrFrameworkAdopted once an engagement has adopted it, and with
// ErrFrameworkCovered while any of its test cases already has a coverage row: coverage.test_case_id
// is ON DELETE RESTRICT, so the cascade would otherwise fail as an opaque constraint error instead
// of a named one. All three are pre-checked and the DELETE runs in the same transaction, so nothing
// can adopt or cover the framework between the check and the delete.
func (s *Store) DeleteFramework(ctx context.Context, id string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var derivedFromID sql.NullString
		if err := tx.QueryRowContext(ctx,
			`SELECT derived_from_id FROM framework WHERE id = ?`, id,
		).Scan(&derivedFromID); err != nil {
			return wrapNotFound(err)
		}
		if !derivedFromID.Valid {
			return fmt.Errorf("%w: %s", ErrFrameworkNotDeletable, id)
		}

		adopted, err := isFrameworkAdopted(ctx, tx, id)
		if err != nil {
			return err
		}
		if adopted {
			return ErrFrameworkAdopted
		}

		var covered bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM coverage c JOIN test_case tc ON tc.id = c.test_case_id WHERE tc.framework_id = ?
			)`, id,
		).Scan(&covered); err != nil {
			return fmt.Errorf("check coverage of framework %s: %w", id, err)
		}
		if covered {
			return ErrFrameworkCovered
		}

		result, err := tx.ExecContext(ctx, `DELETE FROM framework WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("delete framework: %w", err)
		}
		return requireRowsAffected(result)
	})
	if err != nil {
		return fmt.Errorf("store: delete framework %s: %w", id, err)
	}
	return nil
}

// DeriveFramework creates an independent copy of sourceFrameworkID under a new family, version and
// locale identity: every category and active test case duplicated with fresh ids, DerivedFromID set
// to sourceFrameworkID for provenance only. docs/framework-format.md section 4: "customização é
// derivação... nada muda retroativamente em relatório já entregue" -- editing the derived copy
// afterward never reaches the source, because nothing beyond DerivedFromID ties the two together.
//
// It works regardless of whether the source is itself adopted: deriving reads the source, it does
// not write to it, so the source's own freeze (if any) is irrelevant here.
func (s *Store) DeriveFramework(ctx context.Context, sourceFrameworkID, family, version, locale string) (Framework, error) {
	source, err := s.GetFramework(ctx, sourceFrameworkID)
	if err != nil {
		return Framework{}, fmt.Errorf("store: derive framework from %s: %w", sourceFrameworkID, err)
	}

	cat, err := s.loadFrameworkAsCatalogue(ctx, source, family, version, locale)
	if err != nil {
		return Framework{}, fmt.Errorf("store: derive framework from %s: %w", sourceFrameworkID, err)
	}

	return s.createFramework(ctx, cat, false, &sourceFrameworkID)
}

// loadFrameworkAsCatalogue reads source's categories and active test cases and assembles them,
// together with the new identity DeriveFramework was asked for, into a framework.Catalogue --
// reusing createFramework's own insert path instead of a second, parallel copy-in-SQL
// implementation that could drift from it.
func (s *Store) loadFrameworkAsCatalogue(ctx context.Context, source Framework, family, version, locale string) (*framework.Catalogue, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT cat.id, cat.code, cat.name, tc.code, tc.title, tc.description
		FROM test_case_category cat
		LEFT JOIN test_case tc ON tc.category_id = cat.id AND tc.is_active = 1
		WHERE cat.framework_id = ?
		ORDER BY cat.id, tc.id`,
		source.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("load categories and test cases of framework %s: %w", source.ID, err)
	}
	defer func() { _ = rows.Close() }()

	categories := make([]framework.Category, 0)
	index := make(map[string]int) // category id -> index in categories
	for rows.Next() {
		var categoryID, categoryCode, categoryName string
		var testCode, testTitle, testDescription sql.NullString
		if err := rows.Scan(&categoryID, &categoryCode, &categoryName, &testCode, &testTitle, &testDescription); err != nil {
			return nil, fmt.Errorf("scan category/test case of framework %s: %w", source.ID, err)
		}

		i, ok := index[categoryID]
		if !ok {
			categories = append(categories, framework.Category{Code: categoryCode, Name: categoryName})
			i = len(categories) - 1
			index[categoryID] = i
		}
		if testCode.Valid {
			categories[i].Tests = append(categories[i].Tests, framework.TestCase{
				Code: testCode.String, Title: testTitle.String, Description: testDescription.String,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load categories and test cases of framework %s: %w", source.ID, err)
	}

	return &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: version, Locale: locale,
		Name: source.Name, Description: source.Description,
		Source:     framework.Source{License: source.License, Attribution: source.Attribution},
		Categories: categories,
	}, nil
}

// CategoryInput is CreateCategory's input: a code, unique within the framework (idx_category_code),
// and a display name.
type CategoryInput struct {
	Code string
	Name string
}

// CreateCategory adds a new category to frameworkID -- task 15.7's own answer to
// docs/framework-format.md section 4's "acrescentar checagens próprias": a consultancy that derived
// its own copy of a catalogue can now give it a category the source never had, not only correct the
// copy's own name and description (UpdateFramework). Refused with ErrFrameworkAdopted once any
// engagement has adopted frameworkID, the same guard every other write in this file already applies
// -- content stops being editable the moment a report could depend on it, same as identity.
func (s *Store) CreateCategory(ctx context.Context, frameworkID string, in CategoryInput) (cat Category, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		adopted, err := isFrameworkAdopted(ctx, tx, frameworkID)
		if err != nil {
			return err
		}
		if adopted {
			return ErrFrameworkAdopted
		}
		if _, err := getFramework(ctx, tx, frameworkID); err != nil {
			return err
		}

		cat = Category{ID: s.ids.NewULID(time.Now().UTC()), FrameworkID: frameworkID, Code: in.Code, Name: in.Name}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO test_case_category (id, framework_id, code, name) VALUES (?, ?, ?, ?)`,
			cat.ID, frameworkID, in.Code, in.Name,
		); err != nil {
			if isConstraintViolation(err) {
				return fmt.Errorf("%w: code=%s", ErrCategoryCodeConflict, in.Code)
			}
			return fmt.Errorf("insert category: %w", err)
		}
		return nil
	})
	if err != nil {
		return Category{}, fmt.Errorf("store: create category in framework %s: %w", frameworkID, err)
	}
	return cat, nil
}

// CategoryUpdateInput is UpdateCategory's input: name alone, the same "identity is fixed at
// creation" restriction FrameworkUpdateInput's and TestCaseUpdateInput's own doc comments already
// give for a framework's family/version/locale and a test case's own code -- a category's code is
// not editable through this method either.
type CategoryUpdateInput struct {
	Name string
}

// UpdateCategory corrects the name of the category identified by id. Refused with
// ErrFrameworkAdopted once the category's own framework is adopted, the same guard every other
// write in this file already applies.
func (s *Store) UpdateCategory(ctx context.Context, id string, in CategoryUpdateInput) (cat Category, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var frameworkID string
		if err := tx.QueryRowContext(ctx,
			`SELECT framework_id FROM test_case_category WHERE id = ?`, id,
		).Scan(&frameworkID); err != nil {
			return wrapNotFound(err)
		}

		adopted, err := isFrameworkAdopted(ctx, tx, frameworkID)
		if err != nil {
			return err
		}
		if adopted {
			return ErrFrameworkAdopted
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE test_case_category SET name = ? WHERE id = ?`, in.Name, id,
		); err != nil {
			return fmt.Errorf("update category: %w", err)
		}
		return nil
	})
	if err != nil {
		return Category{}, fmt.Errorf("store: update category %s: %w", id, err)
	}
	return getCategory(ctx, s.db, id)
}

// ErrCategoryHasTestCases means DeleteCategory was refused because at least one test case, active
// or not, still references the category. test_case.category_id is ON DELETE CASCADE
// (migrations/0001_init.sql), so deleting the category outright would silently destroy every test
// case in it, including a deactivated one kept specifically for its own history -- the same
// "refuse rather than cascade" stance ErrClientHasEngagements and ErrAssetHasPublishedFindings already take
// elsewhere in this codebase.
var ErrCategoryHasTestCases = errors.New("store: category still has test cases and cannot be deleted")

// DeleteCategory removes the category identified by id. Refused with ErrFrameworkAdopted once its
// own framework is adopted, and with ErrCategoryHasTestCases while any test case, active or not,
// still belongs to it -- move or deactivate every one first.
func (s *Store) DeleteCategory(ctx context.Context, id string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var frameworkID string
		if err := tx.QueryRowContext(ctx,
			`SELECT framework_id FROM test_case_category WHERE id = ?`, id,
		).Scan(&frameworkID); err != nil {
			return wrapNotFound(err)
		}

		adopted, err := isFrameworkAdopted(ctx, tx, frameworkID)
		if err != nil {
			return err
		}
		if adopted {
			return ErrFrameworkAdopted
		}

		var hasTestCases bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM test_case WHERE category_id = ?)`, id,
		).Scan(&hasTestCases); err != nil {
			return fmt.Errorf("check test cases of category %s: %w", id, err)
		}
		if hasTestCases {
			return ErrCategoryHasTestCases
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM test_case_category WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete category: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: delete category %s: %w", id, err)
	}
	return nil
}

// getCategory returns the Category identified by id, or ErrNotFound.
func getCategory(ctx context.Context, q querier, id string) (Category, error) {
	var cat Category
	err := q.QueryRowContext(ctx,
		`SELECT id, framework_id, code, name FROM test_case_category WHERE id = ?`, id,
	).Scan(&cat.ID, &cat.FrameworkID, &cat.Code, &cat.Name)
	if err != nil {
		return Category{}, fmt.Errorf("store: get category %s: %w", id, wrapNotFound(err))
	}
	return cat, nil
}

// NewTestCaseInput is CreateTestCase's input: which category the new test case belongs to (must
// already exist in the same framework), a code unique within the framework (idx_test_case_code),
// and its content. A new test case always starts active -- there is no caller-supplied is_active
// here, unlike TestCaseUpdateInput, since a test case nobody has seen yet has nothing to deactivate.
type NewTestCaseInput struct {
	CategoryID  string
	Code        string
	Title       string
	Description string
}

// CreateTestCase adds a new test case to frameworkID under in.CategoryID -- the other half of task
// 15.7's "acrescentar checagens próprias," alongside CreateCategory. Refused with ErrFrameworkAdopted
// once frameworkID is adopted, the same guard CreateCategory and UpdateFramework already apply.
// in.CategoryID must belong to frameworkID itself; a category id from a different framework (or one
// that does not exist at all) is refused with ErrNotFound, never silently attached to the wrong
// framework's own roster.
func (s *Store) CreateTestCase(ctx context.Context, frameworkID string, in NewTestCaseInput) (tc TestCase, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		adopted, err := isFrameworkAdopted(ctx, tx, frameworkID)
		if err != nil {
			return err
		}
		if adopted {
			return ErrFrameworkAdopted
		}

		var categoryName string
		err = tx.QueryRowContext(ctx,
			`SELECT name FROM test_case_category WHERE id = ? AND framework_id = ?`, in.CategoryID, frameworkID,
		).Scan(&categoryName)
		if err != nil {
			return fmt.Errorf("category %s: %w", in.CategoryID, wrapNotFound(err))
		}

		tc = TestCase{
			ID: s.ids.NewULID(time.Now().UTC()), FrameworkID: frameworkID, CategoryID: in.CategoryID,
			CategoryName: categoryName, Code: in.Code, Title: in.Title, Description: in.Description,
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO test_case (id, framework_id, category_id, code, title, description, is_active)
			 VALUES (?, ?, ?, ?, ?, ?, 1)`,
			tc.ID, frameworkID, in.CategoryID, in.Code, in.Title, in.Description,
		); err != nil {
			if isConstraintViolation(err) {
				return fmt.Errorf("%w: code=%s", ErrTestCaseCodeConflict, in.Code)
			}
			return fmt.Errorf("insert test case: %w", err)
		}
		return nil
	})
	if err != nil {
		return TestCase{}, fmt.Errorf("store: create test case in framework %s: %w", frameworkID, err)
	}
	return tc, nil
}

// TestCaseUpdateInput is UpdateTestCase's input: title, description and is_active together, the
// same "whole record, not a partial patch" shape ClientInput already uses. Code, category and
// framework identity are not editable through this method -- a code correcting a mistake is a new
// test case, not a rename, since code is what a coverage row or a finding's own
// origin_test_case_id keys against, and moving a test case to a different category is not a
// customization docs/framework-format.md section 4 asks this codebase to support.
type TestCaseUpdateInput struct {
	Title       string
	Description string
	IsActive    bool
}

// UpdateTestCase corrects title, description and active state of the test case identified by id --
// task 15.7's own way to deactivate a test case a derived copy inherited but does not want (the
// schema's own is_active column, already respected by ListTestCases, never previously reachable
// from anywhere but an import), or to fix one just added through CreateTestCase. Refused with
// ErrFrameworkAdopted once the test case's own framework is adopted, the same guard every other
// write in this file already applies.
func (s *Store) UpdateTestCase(ctx context.Context, id string, in TestCaseUpdateInput) (tc TestCase, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var frameworkID string
		if err := tx.QueryRowContext(ctx,
			`SELECT framework_id FROM test_case WHERE id = ?`, id,
		).Scan(&frameworkID); err != nil {
			return wrapNotFound(err)
		}

		adopted, err := isFrameworkAdopted(ctx, tx, frameworkID)
		if err != nil {
			return err
		}
		if adopted {
			return ErrFrameworkAdopted
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE test_case SET title = ?, description = ?, is_active = ? WHERE id = ?`,
			in.Title, in.Description, in.IsActive, id,
		); err != nil {
			return fmt.Errorf("update test case: %w", err)
		}
		return nil
	})
	if err != nil {
		return TestCase{}, fmt.Errorf("store: update test case %s: %w", id, err)
	}
	return getTestCase(ctx, s.db, id)
}

// getTestCase returns the TestCase identified by id regardless of is_active, unlike ListTestCases
// (which only ever lists active ones): UpdateTestCase's own caller needs to see the row it just
// wrote even when the write just deactivated it.
func getTestCase(ctx context.Context, q querier, id string) (TestCase, error) {
	var tc TestCase
	err := q.QueryRowContext(ctx, `
		SELECT tc.id, tc.framework_id, tc.category_id, cat.name, tc.code, tc.title, tc.description
		FROM test_case tc
		JOIN test_case_category cat ON cat.id = tc.category_id
		WHERE tc.id = ?`, id,
	).Scan(&tc.ID, &tc.FrameworkID, &tc.CategoryID, &tc.CategoryName, &tc.Code, &tc.Title, &tc.Description)
	if err != nil {
		return TestCase{}, fmt.Errorf("store: get test case %s: %w", id, wrapNotFound(err))
	}
	return tc, nil
}
