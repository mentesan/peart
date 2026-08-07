package store

import (
	"context"
	"errors"
	"fmt"
)

// Framework is one row of the framework table: a named, versioned test methodology catalogue,
// global to the installation (ADR 0003), never scoped to any one engagement or client. TestCaseCount
// is not a column; it is counted live from test_case on every read, the same denormalisation
// api/openapi.yaml's own Framework schema asks for.
type Framework struct {
	ID            string
	Slug          string
	Name          string
	Version       string
	Description   string
	IsSeed        bool
	TestCaseCount int
}

// ListEngagementFrameworks returns the frameworks engagementID has adopted, in adoption order
// (engagement_framework.position, then name to break ties deterministically). There is no write
// side to this yet -- adopting a framework (PUT /engagements/{id}/frameworks) has no store method of
// its own, so engagement_framework has no rows in a fresh installation; this method only reads
// whatever it finds, the same as ListCoverage never assumes coverage rows exist either.
func (s *Store) ListEngagementFrameworks(ctx context.Context, engagementID string) (frameworks []Framework, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.id, f.slug, f.name, f.version, f.description, f.is_seed,
		       (SELECT count(*) FROM test_case tc WHERE tc.framework_id = f.id AND tc.is_active = 1)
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
		if err := rows.Scan(&f.ID, &f.Slug, &f.Name, &f.Version, &f.Description, &f.IsSeed, &f.TestCaseCount); err != nil {
			return nil, fmt.Errorf("store: list frameworks adopted by engagement %s: scan: %w", engagementID, err)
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
}

// ListTestCases returns frameworkID's active test cases, ordered by id (a ULID, so also catalogue
// import order) starting strictly after the id named by after, up to limit rows -- the same keyset
// pagination shape ListCoverage uses, required for the same reason: ORDER BY has to agree with the
// column the cursor compares against, or pagination silently skips or repeats rows. A caller wanting
// display order (by category, then position) sorts client side; this only has to be stable.
func (s *Store) ListTestCases(ctx context.Context, frameworkID, after string, limit int) (cases []TestCase, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT tc.id, tc.framework_id, tc.category_id, cat.name, tc.code, tc.title, tc.description
		FROM test_case tc
		JOIN test_case_category cat ON cat.id = tc.category_id
		WHERE tc.framework_id = ? AND tc.is_active = 1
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
		if err := rows.Scan(&tc.ID, &tc.FrameworkID, &tc.CategoryID, &tc.CategoryName, &tc.Code, &tc.Title, &tc.Description); err != nil {
			return nil, fmt.Errorf("store: list test cases of framework %s: scan: %w", frameworkID, err)
		}
		cases = append(cases, tc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list test cases of framework %s: %w", frameworkID, err)
	}
	return cases, nil
}
