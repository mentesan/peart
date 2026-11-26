// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/storetest"
)

// attributionMux builds a mux carrying only these two routes, against a real store, because
// newTestMux does not register them and widening that shared helper is another task's business.
func attributionMux(t *testing.T, st *store.Store) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterFindingAttributionRoutes(r, st)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

func getAs(t *testing.T, mux *http.ServeMux, path string, actor *Actor) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if actor != nil {
		req = req.WithContext(WithActor(req.Context(), *actor))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestFindingAttributionRoutesEnforceTheirDeclarations is criterion 4: the admin route refuses a
// pentester, the own route answers only about the caller, and the admin route answers for every
// account. The role decision is the route's declaration and never the handler's, so these cases
// are about which door each caller gets through, not about what the handler chose to do.
func TestFindingAttributionRoutesEnforceTheirDeclarations(t *testing.T) {
	db := storetest.DB(t)
	st := store.New(db)
	mux := attributionMux(t, st)

	mine, theirs := seedTwoAttributedAccounts(t, st, db)
	admin := adminActor()
	admin.UserID = mine
	pentester := pentesterActor(nil)
	pentester.UserID = mine

	t.Run("a pentester is refused on the admin route", func(t *testing.T) {
		if rec := getAs(t, mux, "/finding-stats", &pentester); rec.Code != http.StatusForbidden {
			t.Errorf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("no session is refused on the own route", func(t *testing.T) {
		if rec := getAs(t, mux, "/auth/finding-stats", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("the own route answers only about the caller", func(t *testing.T) {
		rec := getAs(t, mux, "/auth/finding-stats", &pentester)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var got findingAttributionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if got.UserID != mine {
			t.Errorf("user_id = %q, want the caller's own %q", got.UserID, mine)
		}
		if total := totalOf(got); total != 1 {
			t.Errorf("own total = %d, want 1: the other account's finding must not be in here", total)
		}
	})

	t.Run("the admin route answers for every account", func(t *testing.T) {
		rec := getAs(t, mux, "/finding-stats", &admin)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var got allFindingAttributionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		seen := map[string]int{}
		for _, a := range got.Accounts {
			seen[a.UserID] = totalOf(a)
		}
		if seen[mine] != 1 || seen[theirs] != 1 || len(got.Accounts) != 2 {
			t.Errorf("accounts = %+v, want both %q and %q with one each", got.Accounts, mine, theirs)
		}
	})
}

// seedTwoAttributedAccounts gives two internal accounts one counted finding each, in one
// engagement with one released report, and returns their ids. Raw SQL for the three columns the
// store has no API to set directly here (created_by, published_revision_id, released_at), which is
// what the store's own tests do too.
func seedTwoAttributedAccounts(t *testing.T, st *store.Store, db *sql.DB) (mine, theirs string) {
	t.Helper()
	ctx := context.Background()
	e := mustCreateTestEngagement(t, st)
	asset, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "api.example.com", Kind: "web_app"})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	ids := make([]string, 0, 2)
	for i, email := range []string{"one@example.com", "two@example.com"} {
		userID, err := st.CreateInternalAccount(ctx, store.CLIActor(), email, "Person",
			domain.UserRolePentester, "placeholder-hash", "token-"+email, time.Now().UTC().Add(time.Hour))
		if err != nil {
			t.Fatalf("CreateInternalAccount(%s): %v", email, err)
		}
		ids = append(ids, userID)

		f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
			AssetID: asset.ID, Title: "Finding", Severity: domain.SeverityHigh,
		}, &userID)
		if err != nil {
			t.Fatalf("CreateFinding: %v", err)
		}
		revID := fmt.Sprintf("rev-attrib-%d", i)
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := db.ExecContext(ctx, `
			INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, note, created_at)
			VALUES (?, ?, 1, '{}', ?, '', ?)`, revID, f.ID, revID+"-hash", now); err != nil {
			t.Fatalf("insert revision: %v", err)
		}
		if _, err := db.ExecContext(ctx,
			`UPDATE finding SET published_revision_id = ? WHERE id = ?`, revID, f.ID); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO generated_report (
			id, engagement_id, profile_name, format, locale, status,
			storage_path, size_bytes, sha256, generated_by, generated_at, released_at, released_by
		) VALUES ('report-attrib', ?, 'Profile', 'pdf', 'en', 'ready', 'p', 1, 'h', ?, ?, ?, ?)`,
		e.ID, ids[0], now, now, ids[0]); err != nil {
		t.Fatalf("insert released report: %v", err)
	}
	return ids[0], ids[1]
}

func totalOf(a findingAttributionResponse) int {
	total := 0
	for _, c := range a.Counts {
		total += c.Count
	}
	return total
}
