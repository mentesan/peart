// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

func TestAcquireFindingLockSucceedsAndReturnsHolderDisplayName(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	lock := decodeBody[findingLockResponse](t, rec)
	if lock.FindingID != f.ID {
		t.Errorf("FindingID = %q, want %q", lock.FindingID, f.ID)
	}
	if lock.UserID != admin.UserID {
		t.Errorf("UserID = %q, want %q", lock.UserID, admin.UserID)
	}
	if lock.DisplayName != "Test Actor" {
		t.Errorf("DisplayName = %q, want %q", lock.DisplayName, "Test Actor")
	}
	if lock.AcquiredAt == "" || lock.ExpiresAt == "" {
		t.Errorf("AcquiredAt/ExpiresAt should not be empty: %+v", lock)
	}
}

// TestAcquireFindingLockBySameHolderRenews is the "or renew" half of the route's own summary: a
// second POST by the same holder must not be treated as a conflict with itself.
func TestAcquireFindingLockBySameHolderRenews(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	first := decodeBody[findingLockResponse](t, doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &admin, nil))

	rec := doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second acquire (renew) status = %d, body = %s", rec.Code, rec.Body.String())
	}
	second := decodeBody[findingLockResponse](t, rec)
	if second.UserID != admin.UserID {
		t.Errorf("UserID after renew = %q, want %q", second.UserID, admin.UserID)
	}
	if second.ExpiresAt < first.ExpiresAt {
		t.Errorf("ExpiresAt after renew = %q, want >= %q", second.ExpiresAt, first.ExpiresAt)
	}
}

// TestAcquireFindingLockHeldByAnotherUserReturns409WithHolderInfo is docs/ux-flows.md section 5's
// own requirement: "a tela mostra quem e desde quando."
func TestAcquireFindingLockHeldByAnotherUserReturns409WithHolderInfo(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	holder := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	challenger := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	holderLock := decodeBody[findingLockResponse](t, doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &holder, nil))

	rec := doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &challenger, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
	conflict := decodeBody[findingLockConflictProblem](t, rec)
	if conflict.HolderDisplayName != "Test Actor" {
		t.Errorf("HolderDisplayName = %q, want %q", conflict.HolderDisplayName, "Test Actor")
	}
	if conflict.HolderSince != holderLock.AcquiredAt {
		t.Errorf("HolderSince = %q, want %q", conflict.HolderSince, holderLock.AcquiredAt)
	}
	if conflict.Status != http.StatusConflict {
		t.Errorf("Problem.Status = %d, want 409", conflict.Status)
	}
}

func TestReleaseFindingLockByHolderSucceeds(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	holder := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	other := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &holder, nil)

	rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock", &holder, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("release status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// The lock is free again: anyone, including a different user, can now acquire it.
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &other, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("acquire after release status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// TestReleaseFindingLockByNonHolderNonAdminForbidden: a pentester has no authority over a lock it
// does not hold and is not an admin overriding.
func TestReleaseFindingLockByNonHolderNonAdminForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	holder := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	bystander := mustCreateActorWithAccount(t, st, domain.UserRolePentester, memberOf(e.ID))

	doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &holder, nil)

	rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock", &bystander, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// TestReleaseFindingLockByNonAdminWhenNothingHeldIsIdempotent matches how every other release-style
// endpoint in this codebase (auth.RevokeSession) treats releasing something already gone.
func TestReleaseFindingLockByNonAdminWhenNothingHeldIsIdempotent(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, memberOf(e.ID))

	rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock", &pentester, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}
}

// TestReleaseFindingLockByAdminForceReleasesAnyonesLock is docs/prd.md section 5.3's override.
func TestReleaseFindingLockByAdminForceReleasesAnyonesLock(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	pentester := mustCreateActorWithAccount(t, st, domain.UserRolePentester, memberOf(e.ID))
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &pentester, nil)

	rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	// Free again: the admin itself can now acquire it.
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("acquire after force release status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// countForceReleases is these tests' own read of the one event that must not appear: a release
// nobody asked to be forced.
func countForceReleases(t *testing.T, st *store.Store, findingID string) int {
	t.Helper()
	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 200)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	n := 0
	for _, e := range events {
		if e.Action == "finding_lock.force_released" && e.SubjectID == findingID {
			n++
		}
	}
	return n
}

// TestAutomaticReleaseNeverForcesAnothersLock is task LOCK-RELEASED-ON-LEAVE's own worst case, and
// the reason the never-force mode exists at all.
//
// An admin holds a lock; it expires and a colleague picks it up; then the admin's editor fires the
// release it has always fired on switching findings. Through the plain DELETE that release forces,
// because the caller is an admin -- it takes the colleague's lock away and records a forced release
// nobody asked for. Through only_mine=true it does nothing, which is exactly right: the client's
// belief that it holds the lock is stale.
func TestAutomaticReleaseNeverForcesAnothersLock(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	colleague := mustCreateActorWithAccount(t, st, domain.UserRolePentester, memberOf(e.ID))

	// The colleague holds it: the state the admin's stale client does not know about.
	if rec := doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &colleague, nil); rec.Code != http.StatusOK {
		t.Fatalf("colleague acquire = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock?only_mine=true", &admin, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("automatic release over a colleague's lock = %d, want 403 and nothing done; body = %s",
			rec.Code, rec.Body.String())
	}

	lock, err := st.GetLock(context.Background(), e.ID, f.ID)
	if err != nil {
		t.Fatalf("the colleague's lock is gone: an automatic release took it away: %v", err)
	}
	if lock.UserID != colleague.UserID {
		t.Errorf("the live lock is held by %q, want the colleague %q", lock.UserID, colleague.UserID)
	}
	if n := countForceReleases(t, st, f.ID); n != 0 {
		t.Errorf("%d forced release(s) recorded: an automatic release must never look like an admin "+
			"deciding to take a lock away", n)
	}
}

// TestReleaseOnlyMineForEveryRole is contract 1 case by case: the mode behaves the same whatever the
// caller's role, which is what makes it safe for a client to use without knowing who is logged in.
func TestReleaseOnlyMineForEveryRole(t *testing.T) {
	for _, role := range []domain.UserRole{domain.UserRoleAdmin, domain.UserRolePentester} {
		t.Run(string(role), func(t *testing.T) {
			st := newTestStore(t)
			mux := newTestMux(t, st)
			e := mustCreateTestEngagement(t, st)
			a := mustCreateTestAsset(t, st, e.ID)
			f := mustCreateTestFinding(t, st, e.ID, a.ID)
			actor := mustCreateActorWithAccount(t, st, role, memberOf(e.ID))

			// Nothing live: releasing what is already gone is not a violation.
			rec := doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock?only_mine=true", &actor, nil)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("release with nothing held = %d, want 204", rec.Code)
			}

			// Its own: released.
			doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &actor, nil)
			rec = doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock?only_mine=true", &actor, nil)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("release of its own lock = %d, want 204", rec.Code)
			}
			if _, err := st.GetLock(context.Background(), e.ID, f.ID); err == nil {
				t.Error("the lock survived a release by its own holder")
			}

			// Someone else's: untouched, and never forced.
			other := mustCreateActorWithAccount(t, st, domain.UserRolePentester, memberOf(e.ID))
			doRequest(t, mux, http.MethodPost, "/findings/"+f.ID+"/lock", &other, nil)
			rec = doRequest(t, mux, http.MethodDelete, "/findings/"+f.ID+"/lock?only_mine=true", &actor, nil)
			if rec.Code != http.StatusForbidden {
				t.Errorf("release over another's lock = %d, want 403", rec.Code)
			}
			if _, err := st.GetLock(context.Background(), e.ID, f.ID); err != nil {
				t.Errorf("another user's lock was released: %v", err)
			}
			if n := countForceReleases(t, st, f.ID); n != 0 {
				t.Errorf("%d forced release(s) recorded in a mode that never forces", n)
			}
		})
	}
}
