package httpapi

import (
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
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
