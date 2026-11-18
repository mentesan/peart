// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/store"
)

// fakeSessionStore is an in-memory PortalSessionStore, for AuthService tests that exercise
// decision logic (rate limiting, the TOTP branch, error uniformity) without a real database. The
// end-to-end proof against a real *store.Store lives in
// TestAuthServiceLoginRoundTripAgainstRealStore below.
type fakeEnrollmentToken struct {
	UserID    string
	Email     string
	TokenHash string
	ExpiresAt time.Time
	Used      bool
	Kind      string
}

type fakeSessionStore struct {
	mu          sync.Mutex
	byEmail     map[string]store.PortalCredential
	byID        map[string]store.PortalCredential
	sessions    map[string]auth.SessionRecord // keyed by token hash
	tokens      []*fakeEnrollmentToken
	auditEvents []store.AuditEventInput
	sessionSeq  int
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{
		byEmail:  map[string]store.PortalCredential{},
		byID:     map[string]store.PortalCredential{},
		sessions: map[string]auth.SessionRecord{},
	}
}

func (f *fakeSessionStore) addCredential(email string, c store.PortalCredential) {
	f.byEmail[email] = c
	f.byID[c.UserID] = c
}

// addEnrollmentToken registers a redeemable invite, the fake's own counterpart to
// store.CreatePortalAccount's second write: kind is task 11.5's own discriminator
// BeginPortalEnrollment refuses anything but "client" for.
func (f *fakeSessionStore) addEnrollmentToken(userID, email, tokenHash, kind string, expiresAt time.Time) {
	f.tokens = append(
		f.tokens, &fakeEnrollmentToken{UserID: userID, Email: email, TokenHash: tokenHash, ExpiresAt: expiresAt, Kind: kind},
	)
}

func (f *fakeSessionStore) LookupEnrollmentToken(
	_ context.Context, tokenHash string,
) (userID, email string, expiresAt time.Time, used, isActive bool, kind string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, tok := range f.tokens {
		if tok.TokenHash == tokenHash {
			cred := f.byID[tok.UserID]
			return tok.UserID, tok.Email, tok.ExpiresAt, tok.Used, cred.IsActive, tok.Kind, nil
		}
	}
	return "", "", time.Time{}, false, false, "", store.ErrNotFound
}

func (f *fakeSessionStore) CompletePortalEnrollment(_ context.Context, userID, tokenHash, passwordHash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, tok := range f.tokens {
		if tok.TokenHash == tokenHash {
			tok.Used = true
			cred := f.byID[userID]
			cred.PasswordHash = passwordHash
			cred.IsActive = true
			f.byID[userID] = cred
			for email, c := range f.byEmail {
				if c.UserID == userID {
					f.byEmail[email] = cred
				}
			}
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeSessionStore) GetPortalCredential(_ context.Context, email string) (store.PortalCredential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.byEmail[email]
	if !ok {
		return store.PortalCredential{}, store.ErrNotFound
	}
	return c, nil
}

func (f *fakeSessionStore) GetPortalCredentialByID(_ context.Context, userID string) (store.PortalCredential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.byID[userID]
	if !ok {
		return store.PortalCredential{}, store.ErrNotFound
	}
	return c, nil
}

func (f *fakeSessionStore) CreateSession(
	_ context.Context, userID string, surface auth.Surface, ip, userAgent string,
	now time.Time, timeouts auth.Timeouts,
) (auth.SessionRecord, string, error) {
	f.mu.Lock()
	f.sessionSeq++
	id := fmt.Sprintf("session-%d", f.sessionSeq)
	f.mu.Unlock()

	rec, token, err := auth.NewSession(id, userID, surface, ip, userAgent, now, timeouts)
	if err != nil {
		return auth.SessionRecord{}, "", err
	}
	f.mu.Lock()
	f.sessions[rec.TokenHash] = rec
	f.mu.Unlock()
	return rec, token, nil
}

func (f *fakeSessionStore) GetSessionByTokenHash(
	_ context.Context, tokenHash string, surface auth.Surface,
) (auth.SessionRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec, ok := f.sessions[tokenHash]
	if !ok || rec.Surface != surface {
		return auth.SessionRecord{}, store.ErrNotFound
	}
	return rec, nil
}

func (f *fakeSessionStore) TouchSession(_ context.Context, id string, lastSeenAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rec := range f.sessions {
		if rec.ID == id {
			rec.LastSeenAt = lastSeenAt
			f.sessions[k] = rec
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeSessionStore) RevokeSession(_ context.Context, id string, revokedAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, rec := range f.sessions {
		if rec.ID == id {
			t := revokedAt
			rec.RevokedAt = &t
			f.sessions[k] = rec
			return nil
		}
	}
	return nil
}

func (f *fakeSessionStore) RecordAuditEvent(_ context.Context, in store.AuditEventInput) (store.AuditEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auditEvents = append(f.auditEvents, in)
	return store.AuditEvent{}, nil
}

// SetPortalTOTP and ClearPortalTOTP are the fake's own counterpart to store.Store's real UPDATE
// statements: byID and byEmail both need the write, the same double-map upkeep
// CompletePortalEnrollment above already does, or a credential looked up by email after either call
// would still read the pre-activation/pre-deactivation value.
func (f *fakeSessionStore) SetPortalTOTP(_ context.Context, userID string, secret []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cred, ok := f.byID[userID]
	if !ok {
		return store.ErrNotFound
	}
	cred.TOTPEnabled = true
	cred.TOTPSecretEnc = secret
	f.byID[userID] = cred
	for email, c := range f.byEmail {
		if c.UserID == userID {
			f.byEmail[email] = cred
		}
	}
	return nil
}

func (f *fakeSessionStore) ClearPortalTOTP(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cred, ok := f.byID[userID]
	if !ok {
		return store.ErrNotFound
	}
	cred.TOTPEnabled = false
	cred.TOTPSecretEnc = nil
	f.byID[userID] = cred
	for email, c := range f.byEmail {
		if c.UserID == userID {
			f.byEmail[email] = cred
		}
	}
	return nil
}

var _ PortalSessionStore = (*fakeSessionStore)(nil)

// fastTestPasswordParams is internal/auth/password_test.go's own fastTestParams, duplicated here
// (that one lives in a _test.go and is not importable): no test in this package asserts on
// Argon2id's real cost, encoded format or timing, only that a real login round-trip works, so
// auth.DefaultPasswordParams' own memory-hard, production cost (task FAST-HASH-TESTS) was pure
// overhead paid by every one of them. A test that ever needs the real cost still reaches for
// auth.DefaultPasswordParams directly, the way internal/httpapi/users.go's own production handlers
// already do and always should.
var fastTestPasswordParams = auth.PasswordParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1, KeyLen: 32, SaltLen: 16}

func mustHashPassword(t *testing.T, password string) string {
	t.Helper()
	h, err := auth.HashPassword(password, fastTestPasswordParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	return h
}

func newTestAuthService(t *testing.T, fake *fakeSessionStore) *AuthService {
	t.Helper()
	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	return NewAuthService(
		fake, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)
}

// ---------------------------------------------------------------------------------------------
// Login
// ---------------------------------------------------------------------------------------------

// TestLoginCookieIsPortalScoped is the property this task names directly: name and path distinct
// from the internal surface's own session cookie.
func TestLoginCookieIsPortalScoped(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", ClientID: "client-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)

	result, err := svc.Login(ctx, "alice@example.com", "correct horse", "203.0.113.1", "test-agent", time.Now())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("Cookie is nil for a successful login with no TOTP enabled")
	}
	if result.Cookie.Name != auth.CookieName(auth.SurfacePortal) {
		t.Errorf("Cookie.Name = %q, want %q", result.Cookie.Name, auth.CookieName(auth.SurfacePortal))
	}
	if result.Cookie.Name == auth.CookieName(auth.SurfaceInternal) {
		t.Error("Cookie.Name equals the internal surface's own cookie name")
	}
	if result.Cookie.Path != auth.CookiePath(auth.SurfacePortal) {
		t.Errorf("Cookie.Path = %q, want %q", result.Cookie.Path, auth.CookiePath(auth.SurfacePortal))
	}
	if result.Cookie.Path == auth.CookiePath(auth.SurfaceInternal) {
		t.Error("Cookie.Path equals the internal surface's own cookie path")
	}
}

func TestLoginRequiresTOTPWhenEnabled(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("bob@example.com", store.PortalCredential{
		UserID: "user-2", ClientID: "client-1", PasswordHash: mustHashPassword(t, "s3cret!"),
		TOTPEnabled: true, IsActive: true,
	})
	svc := newTestAuthService(t, fake)

	result, err := svc.Login(ctx, "bob@example.com", "s3cret!", "203.0.113.1", "test-agent", time.Now())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !result.TOTPRequired || result.ChallengeID == "" {
		t.Fatalf("result = %+v, want TOTPRequired with a non-empty ChallengeID", result)
	}
	if result.Cookie != nil {
		t.Error("Cookie is set before the second factor was verified")
	}
}

func TestLoginWrongPasswordReturnsGenericError(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)

	_, err := svc.Login(ctx, "alice@example.com", "wrong password", "203.0.113.1", "test-agent", time.Now())
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want auth.ErrInvalidCredentials", err)
	}
}

func TestLoginNoSuchAccountReturnsSameGenericError(t *testing.T) {
	ctx := context.Background()
	svc := newTestAuthService(t, newFakeSessionStore())

	_, err := svc.Login(ctx, "nobody@example.com", "anything", "203.0.113.1", "test-agent", time.Now())
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want auth.ErrInvalidCredentials", err)
	}
}

// TestLoginDeactivatedAccountReturnsSameGenericError: correct password, but the account is
// deactivated, must still read as an ordinary invalid-credentials failure -- not a distinct error
// that would confirm to an attacker the account exists and simply is not active.
func TestLoginDeactivatedAccountReturnsSameGenericError(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("gone@example.com", store.PortalCredential{
		UserID: "user-3", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: false,
	})
	svc := newTestAuthService(t, fake)

	_, err := svc.Login(ctx, "gone@example.com", "correct horse", "203.0.113.1", "test-agent", time.Now())
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want auth.ErrInvalidCredentials", err)
	}
}

func TestLoginLocksOutAfterRepeatedFailures(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	_, err := svc.Login(ctx, "alice@example.com", "wrong", "203.0.113.1", "test-agent", now)
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("first failure: err = %v", err)
	}

	// Immediately afterward, even the correct password is refused: the account is locked out
	// before the credential is ever checked.
	_, err = svc.Login(ctx, "alice@example.com", "correct horse", "203.0.113.1", "test-agent", now)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
}

func TestLoginLockoutIsPerAccountAndPerOrigin(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	fake.addCredential("bob@example.com", store.PortalCredential{
		UserID: "user-2", PasswordHash: mustHashPassword(t, "another password"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	// Fail alice's login from one IP.
	if _, err := svc.Login(ctx, "alice@example.com", "wrong", "203.0.113.1", "test-agent", now); err == nil {
		t.Fatal("expected an error")
	}
	// Bob, from a different IP, is unaffected.
	_, err := svc.Login(ctx, "bob@example.com", "another password", "198.51.100.1", "test-agent", now)
	if err != nil {
		t.Fatalf("bob's login from a different account and IP = %v, want success", err)
	}
}

// ---------------------------------------------------------------------------------------------
// CompleteTOTP
// ---------------------------------------------------------------------------------------------

func TestCompleteTOTPSucceedsWithCorrectCode(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	fake.addCredential("bob@example.com", store.PortalCredential{
		UserID: "user-2", ClientID: "client-1", PasswordHash: mustHashPassword(t, "s3cret!"),
		TOTPEnabled: true, TOTPSecretEnc: secret, IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	loginResult, err := svc.Login(ctx, "bob@example.com", "s3cret!", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(ctx, loginResult.ChallengeID, code, "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("Cookie is nil after a correct TOTP code")
	}
}

func TestCompleteTOTPWrongCodeFails(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	secret, _ := auth.GenerateTOTPSecret()
	fake.addCredential("bob@example.com", store.PortalCredential{
		UserID: "user-2", PasswordHash: mustHashPassword(t, "s3cret!"),
		TOTPEnabled: true, TOTPSecretEnc: secret, IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	loginResult, err := svc.Login(ctx, "bob@example.com", "s3cret!", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	_, err = svc.CompleteTOTP(ctx, loginResult.ChallengeID, "000000", "203.0.113.1", "test-agent", now)
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
}

func TestCompleteTOTPExpiredChallengeFails(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	secret, _ := auth.GenerateTOTPSecret()
	fake.addCredential("bob@example.com", store.PortalCredential{
		UserID: "user-2", PasswordHash: mustHashPassword(t, "s3cret!"),
		TOTPEnabled: true, TOTPSecretEnc: secret, IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	loginResult, err := svc.Login(ctx, "bob@example.com", "s3cret!", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	later := now.Add(ChallengeTTL + time.Minute)
	code := auth.GenerateTOTP(secret, later)
	_, err = svc.CompleteTOTP(ctx, loginResult.ChallengeID, code, "203.0.113.1", "test-agent", later)
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
}

// ---------------------------------------------------------------------------------------------
// CompleteTOTP: the per-account limit (task THE-PORTAL-SECOND-FACTOR-IS-LIMITED-TOO)
// ---------------------------------------------------------------------------------------------

// deniedSecondFactorActions is the only observable that separates CompleteTOTP's two refusals. The
// error value and the HTTP response are identical by contract -- that indistinguishability is the
// point -- so the audit trail is what says which path a given refusal took, and a test that only
// compared errors would be satisfied by an implementation that never consulted the counter at all.
func deniedSecondFactorActions(fake *fakeSessionStore, userID string) []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	var actions []string
	for _, e := range fake.auditEvents {
		if e.SubjectID == userID && e.Result == store.AuditResultDenied {
			actions = append(actions, e.Action)
		}
	}
	return actions
}

func countString(in []string, want string) int {
	n := 0
	for _, v := range in {
		if v == want {
			n++
		}
	}
	return n
}

// newTOTPAccountFake returns a fake holding one active, TOTP-enabled portal account plus its
// secret, which is the arrangement every test in this section starts from.
func newTOTPAccountFake(t *testing.T, email, userID, password string) (*fakeSessionStore, []byte) {
	t.Helper()
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	fake := newFakeSessionStore()
	fake.addCredential(email, store.PortalCredential{
		UserID: userID, ClientID: "client-1", PasswordHash: mustHashPassword(t, password),
		TOTPEnabled: true, TOTPSecretEnc: secret, IsActive: true,
	})
	return fake, secret
}

// TestPortalCompleteTOTPLimitIsPerAccountAndSurvivesAFreshChallengeFromAnotherOrigin is the
// judgement on the defect: docs/security.md section 3.2 requires the second factor to be rate
// limited per account, and until this task the only limit on the portal's POST /auth/totp was 10
// per minute per client IP, which an attacker spread across addresses never meets.
//
// The arrangement is the one the attacker actually has, which is why it varies the origin and mints
// a second challenge with a correct password in between: that password check calls RecordSuccess on
// attemptKeys's account and origin keys, so a counter sharing either of them would be cleared right
// here and the correct code at the end would be accepted. It is refused, and the audit trail names
// the lock rather than the code.
func TestPortalCompleteTOTPLimitIsPerAccountAndSurvivesAFreshChallengeFromAnotherOrigin(t *testing.T) {
	ctx := context.Background()
	fake, secret := newTOTPAccountFake(t, "bob@example.com", "user-2", "s3cret!")
	svc := newTestAuthService(t, fake)
	now := time.Now()

	first, err := svc.Login(ctx, "bob@example.com", "s3cret!", "198.51.100.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if _, err := svc.CompleteTOTP(ctx, first.ChallengeID, "000000", "198.51.100.1", "test-agent", now); !errors.Is(
		err, ErrInvalidChallenge,
	) {
		t.Fatalf("wrong code: err = %v, want ErrInvalidChallenge", err)
	}

	second, err := svc.Login(ctx, "bob@example.com", "s3cret!", "203.0.113.9", "test-agent", now)
	if err != nil {
		t.Fatalf("second Login from another origin: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	if _, err := svc.CompleteTOTP(ctx, second.ChallengeID, code, "203.0.113.9", "test-agent", now); !errors.Is(
		err, ErrInvalidChallenge,
	) {
		t.Fatalf("correct code from another origin while the account is locked: err = %v, want ErrInvalidChallenge", err)
	}

	actions := deniedSecondFactorActions(fake, "user-2")
	if got := countString(actions, "portal.login_totp_locked"); got != 1 {
		t.Fatalf("portal.login_totp_locked events = %d, want 1; denied actions = %v", got, actions)
	}
	if got := countString(actions, "portal.login_totp"); got != 1 {
		t.Fatalf("portal.login_totp events = %d, want 1 (the wrong code); denied actions = %v", got, actions)
	}
}

// TestPortalCompleteTOTPLockoutOfOneAccountLeavesAnotherAlone is the other side of "per account",
// and both accounts are attacked from the same address on purpose: a counter keyed by origin would
// pass the test above and fail this one.
func TestPortalCompleteTOTPLockoutOfOneAccountLeavesAnotherAlone(t *testing.T) {
	ctx := context.Background()
	fake, _ := newTOTPAccountFake(t, "bob@example.com", "user-2", "s3cret!")
	bobSecret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	fake.addCredential("carol@example.com", store.PortalCredential{
		UserID: "user-3", ClientID: "client-1", PasswordHash: mustHashPassword(t, "s3cret!"),
		TOTPEnabled: true, TOTPSecretEnc: bobSecret, IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	attacked, err := svc.Login(ctx, "bob@example.com", "s3cret!", "198.51.100.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login bob: %v", err)
	}
	if _, err := svc.CompleteTOTP(ctx, attacked.ChallengeID, "000000", "198.51.100.1", "test-agent", now); !errors.Is(
		err, ErrInvalidChallenge,
	) {
		t.Fatalf("bob wrong code: err = %v, want ErrInvalidChallenge", err)
	}

	other, err := svc.Login(ctx, "carol@example.com", "s3cret!", "198.51.100.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login carol: %v", err)
	}
	result, err := svc.CompleteTOTP(
		ctx, other.ChallengeID, auth.GenerateTOTP(bobSecret, now), "198.51.100.1", "test-agent", now,
	)
	if err != nil {
		t.Fatalf("carol's correct code from the same address while bob is locked: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("carol's correct code while bob is locked: no cookie set")
	}
}

// TestPortalCompleteTOTPSucceedsOnceTheDelayPassesAndTheSuccessClearsTheCount covers both halves,
// and the second half is the one worth explaining. "Clears the count" is not observable directly,
// so it is measured through auth.ProgressiveDelay, which doubles with each consecutive failure:
// after a success the next failure must lock for one second (count 1), not two (count 2). The last
// attempt lands 1500ms after that failure, which is inside the two-second window a count that had
// not been cleared would produce and outside the one-second window it should.
func TestPortalCompleteTOTPSucceedsOnceTheDelayPassesAndTheSuccessClearsTheCount(t *testing.T) {
	ctx := context.Background()
	fake, secret := newTOTPAccountFake(t, "bob@example.com", "user-2", "s3cret!")
	svc := newTestAuthService(t, fake)
	t0 := time.Now()

	completeAt := func(t *testing.T, code string, at time.Time) error {
		t.Helper()
		login, err := svc.Login(ctx, "bob@example.com", "s3cret!", "198.51.100.1", "test-agent", at)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		_, err = svc.CompleteTOTP(ctx, login.ChallengeID, code, "198.51.100.1", "test-agent", at)
		return err
	}

	if err := completeAt(t, "000000", t0); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("first wrong code: err = %v, want ErrInvalidChallenge", err)
	}
	// Two seconds later the one-second lock from a single failure has expired.
	at2 := t0.Add(2 * time.Second)
	if err := completeAt(t, auth.GenerateTOTP(secret, at2), at2); err != nil {
		t.Fatalf("correct code once the delay passed: %v", err)
	}
	at3 := at2.Add(time.Second)
	if err := completeAt(t, "000000", at3); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("second wrong code: err = %v, want ErrInvalidChallenge", err)
	}
	at4 := at3.Add(1500 * time.Millisecond)
	if err := completeAt(t, auth.GenerateTOTP(secret, at4), at4); err != nil {
		t.Fatalf("correct code 1500ms after a single failure: %v (the success did not clear the count)", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Authenticate / Logout
// ---------------------------------------------------------------------------------------------

func requestWithPortalCookie(cookie *http.Cookie) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/portal/api/v1/auth/session", nil)
	r.AddCookie(cookie)
	return r
}

func TestAuthenticateValidSessionReturnsActor(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", ClientID: "client-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	loginResult, err := svc.Login(ctx, "alice@example.com", "correct horse", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	actor, err := svc.Authenticate(ctx, requestWithPortalCookie(loginResult.Cookie), now)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if actor.UserID != "user-1" || actor.ClientID != "client-1" {
		t.Errorf("actor = %+v, want UserID=user-1 ClientID=client-1", actor)
	}
}

func TestAuthenticateNoCookie(t *testing.T) {
	ctx := context.Background()
	svc := newTestAuthService(t, newFakeSessionStore())
	r := httptest.NewRequest(http.MethodGet, "/portal/api/v1/auth/session", nil)

	if _, err := svc.Authenticate(ctx, r, time.Now()); !errors.Is(err, ErrNoSession) {
		t.Fatalf("err = %v, want ErrNoSession", err)
	}
}

func TestAuthenticateFailsAfterLogout(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", ClientID: "client-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	loginResult, err := svc.Login(ctx, "alice@example.com", "correct horse", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if err := svc.Logout(ctx, requestWithPortalCookie(loginResult.Cookie), "203.0.113.1", "test-agent", now); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	_, err = svc.Authenticate(ctx, requestWithPortalCookie(loginResult.Cookie), now)
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("Authenticate after logout: err = %v, want ErrNoSession", err)
	}
}

func TestAuthenticateTouchesLastSeenAt(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", ClientID: "client-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	loginResult, err := svc.Login(ctx, "alice@example.com", "correct horse", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	later := now.Add(5 * time.Minute)
	if _, err := svc.Authenticate(ctx, requestWithPortalCookie(loginResult.Cookie), later); err != nil {
		t.Fatalf("Authenticate: %v", err)
	}

	tokenHash := auth.HashSessionToken(loginResult.Cookie.Value)
	rec, err := fake.GetSessionByTokenHash(ctx, tokenHash, auth.SurfacePortal)
	if err != nil {
		t.Fatalf("GetSessionByTokenHash: %v", err)
	}
	if !rec.LastSeenAt.Equal(later) {
		t.Errorf("LastSeenAt = %v, want %v", rec.LastSeenAt, later)
	}
}

func TestLogoutWithNoCookieSucceeds(t *testing.T) {
	ctx := context.Background()
	svc := newTestAuthService(t, newFakeSessionStore())
	r := httptest.NewRequest(http.MethodDelete, "/portal/api/v1/auth/session", nil)

	if err := svc.Logout(ctx, r, "203.0.113.1", "test-agent", time.Now()); err != nil {
		t.Fatalf("Logout with no cookie: %v", err)
	}
}

func TestLogoutIsIdempotent(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("alice@example.com", store.PortalCredential{
		UserID: "user-1", PasswordHash: mustHashPassword(t, "correct horse"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	loginResult, err := svc.Login(ctx, "alice@example.com", "correct horse", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	req := requestWithPortalCookie(loginResult.Cookie)
	if err := svc.Logout(ctx, req, "203.0.113.1", "test-agent", now); err != nil {
		t.Fatalf("first Logout: %v", err)
	}
	if err := svc.Logout(ctx, req, "203.0.113.1", "test-agent", now); err != nil {
		t.Fatalf("second Logout: %v", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Enrollment redemption (task 11.5)
// ---------------------------------------------------------------------------------------------

func TestBeginThenConfirmEnrollmentActivatesAccountAndEstablishesSession(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("carol@example.com", store.PortalCredential{
		UserID: "user-1", ClientID: "client-1", DisplayName: "Carol", Locale: "en", IsActive: false,
	})
	fake.addEnrollmentToken("user-1", "carol@example.com", auth.HashEnrollmentToken("raw-token"), "client", time.Now().Add(time.Hour))
	svc := newTestAuthService(t, fake)

	now := time.Now()
	email, pendingToken, err := svc.BeginEnrollment(ctx, "raw-token", now)
	if err != nil {
		t.Fatalf("BeginEnrollment: %v", err)
	}
	if email != "carol@example.com" {
		t.Errorf("email = %q, want carol@example.com", email)
	}
	if pendingToken == "" {
		t.Fatal("BeginEnrollment returned an empty pending token")
	}

	result, err := svc.ConfirmEnrollment(ctx, "raw-token", pendingToken, "a real password", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("ConfirmEnrollment: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("ConfirmEnrollment did not return a session cookie")
	}
	if result.Actor.UserID != "user-1" {
		t.Errorf("Actor.UserID = %q, want user-1", result.Actor.UserID)
	}

	cred := fake.byID["user-1"]
	if !cred.IsActive {
		t.Error("account is not active after ConfirmEnrollment")
	}
}

func TestBeginEnrollmentRejectsUnknownToken(t *testing.T) {
	fake := newFakeSessionStore()
	svc := newTestAuthService(t, fake)

	_, _, err := svc.BeginEnrollment(context.Background(), "no-such-token", time.Now())
	if !errors.Is(err, auth.ErrEnrollmentTokenInvalid) {
		t.Fatalf("err = %v, want auth.ErrEnrollmentTokenInvalid", err)
	}
}

// TestBeginEnrollmentRejectsInternalKindToken proves BeginEnrollment refuses a token issued to an
// internal account -- account_enrollment_token is shared with the internal surface (task 4.6, 9.17),
// and this surface must never activate anything but a client-kind account.
func TestBeginEnrollmentRejectsInternalKindToken(t *testing.T) {
	fake := newFakeSessionStore()
	fake.addCredential("dave@example.com", store.PortalCredential{UserID: "user-2", ClientID: "client-1", IsActive: false})
	fake.addEnrollmentToken("user-2", "dave@example.com", auth.HashEnrollmentToken("raw-token-2"), "internal", time.Now().Add(time.Hour))
	svc := newTestAuthService(t, fake)

	_, _, err := svc.BeginEnrollment(context.Background(), "raw-token-2", time.Now())
	if !errors.Is(err, auth.ErrEnrollmentTokenInvalid) {
		t.Fatalf("err = %v, want auth.ErrEnrollmentTokenInvalid", err)
	}
}

// TestConfirmEnrollmentRejectsInvalidPendingToken is the same indistinguishability CompleteTOTP's
// own ErrInvalidChallenge already gives a forged or expired challenge_id, applied here to a
// pending_token that was never actually issued by BeginEnrollment.
func TestConfirmEnrollmentRejectsInvalidPendingToken(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("carol@example.com", store.PortalCredential{UserID: "user-1", ClientID: "client-1", IsActive: false})
	fake.addEnrollmentToken("user-1", "carol@example.com", auth.HashEnrollmentToken("raw-token"), "client", time.Now().Add(time.Hour))
	svc := newTestAuthService(t, fake)

	_, err := svc.ConfirmEnrollment(ctx, "raw-token", "not-a-real-pending-token", "a real password", "203.0.113.1", "test-agent", time.Now())
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Self-service TOTP (task TOTP-PORTAL)
// ---------------------------------------------------------------------------------------------

func TestBeginThenConfirmTOTPActivationEnablesAccount(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("dan@example.com", store.PortalCredential{
		UserID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", ClientID: "client-1", DisplayName: "Dan", IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	pendingToken, provisioningURI, err := svc.BeginTOTPActivation(ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", now)
	if err != nil {
		t.Fatalf("BeginTOTPActivation: %v", err)
	}
	if pendingToken == "" || provisioningURI == "" {
		t.Fatalf("pendingToken=%q provisioningURI=%q, want both non-empty", pendingToken, provisioningURI)
	}
	if cred := fake.byID["01ARZ3NDEKTSV4RRFFQ69G5FAV"]; cred.TOTPEnabled {
		t.Fatal("TOTP is already enabled before the code was ever confirmed")
	}

	_, secret, err := unpackTOTPSubject(mustVerifySignerSubject(t, svc, pendingToken, now))
	if err != nil {
		t.Fatalf("unpackTOTPSubject: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)

	if err := svc.ConfirmTOTPActivation(
		ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", pendingToken, code, "203.0.113.1", "test-agent", now,
	); err != nil {
		t.Fatalf("ConfirmTOTPActivation: %v", err)
	}
	cred := fake.byID["01ARZ3NDEKTSV4RRFFQ69G5FAV"]
	if !cred.TOTPEnabled {
		t.Error("TOTP is not enabled after a correct confirmation")
	}
	if string(cred.TOTPSecretEnc) != string(secret) {
		t.Error("stored secret does not match the one BeginTOTPActivation generated")
	}
}

// mustVerifySignerSubject reaches into svc's own signer to recover pendingToken's subject, the same
// way ConfirmTOTPActivation itself does internally -- a test-only shortcut to get at the generated
// secret without exporting it from BeginTOTPActivation's own public return values, which
// deliberately never hand the raw secret back to a caller ahead of confirmation.
func mustVerifySignerSubject(t *testing.T, svc *AuthService, pendingToken string, now time.Time) string {
	t.Helper()
	subject, err := svc.signer.Verify(pendingToken, now)
	if err != nil {
		t.Fatalf("signer.Verify: %v", err)
	}
	return subject
}

func TestConfirmTOTPActivationWrongCodeDoesNotEnable(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("dan@example.com", store.PortalCredential{
		UserID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", ClientID: "client-1", IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	pendingToken, _, err := svc.BeginTOTPActivation(ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", now)
	if err != nil {
		t.Fatalf("BeginTOTPActivation: %v", err)
	}

	err = svc.ConfirmTOTPActivation(
		ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", pendingToken, "000000", "203.0.113.1", "test-agent", now,
	)
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
	if cred := fake.byID["01ARZ3NDEKTSV4RRFFQ69G5FAV"]; cred.TOTPEnabled {
		t.Error("TOTP was enabled despite a wrong code")
	}
}

// TestConfirmTOTPActivationRejectsPendingTokenIssuedToAnotherAccount proves the subject-match check
// ConfirmTOTPActivation's own doc comment describes: a pendingToken generated for one account must
// not activate TOTP on a different one, even with a correct code for the secret it carries -- the
// same as presenting someone else's login challenge_id would refuse.
func TestConfirmTOTPActivationRejectsPendingTokenIssuedToAnotherAccount(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("dan@example.com", store.PortalCredential{UserID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", IsActive: true})
	fake.addCredential("eve@example.com", store.PortalCredential{UserID: "01BRZ3NDEKTSV4RRFFQ69G5FAV", IsActive: true})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	pendingToken, _, err := svc.BeginTOTPActivation(ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", now)
	if err != nil {
		t.Fatalf("BeginTOTPActivation: %v", err)
	}
	_, secret, err := unpackTOTPSubject(mustVerifySignerSubject(t, svc, pendingToken, now))
	if err != nil {
		t.Fatalf("unpackTOTPSubject: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)

	// user-2 tries to redeem user-1's own pendingToken.
	err = svc.ConfirmTOTPActivation(
		ctx, "01BRZ3NDEKTSV4RRFFQ69G5FAV", pendingToken, code, "203.0.113.1", "test-agent", now,
	)
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
	if cred := fake.byID["01BRZ3NDEKTSV4RRFFQ69G5FAV"]; cred.TOTPEnabled {
		t.Error("TOTP was enabled on the account that never asked to activate it")
	}
}

func TestDisableTOTPClearsEnabledAccount(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	secret, _ := auth.GenerateTOTPSecret()
	fake.addCredential("dan@example.com", store.PortalCredential{
		UserID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", TOTPEnabled: true, TOTPSecretEnc: secret, IsActive: true,
	})
	svc := newTestAuthService(t, fake)

	if err := svc.DisableTOTP(ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", "203.0.113.1", "test-agent"); err != nil {
		t.Fatalf("DisableTOTP: %v", err)
	}
	cred := fake.byID["01ARZ3NDEKTSV4RRFFQ69G5FAV"]
	if cred.TOTPEnabled {
		t.Error("TOTP is still enabled after DisableTOTP")
	}
	if cred.TOTPSecretEnc != nil {
		t.Error("secret was not cleared after DisableTOTP")
	}
}

// TestDisableTOTPOnAlreadyDisabledAccountSucceeds proves the idempotency
// disableTOTPHandler's own doc comment claims: turning TOTP off when it is already off is not an
// error, the same as logging out twice.
func TestDisableTOTPOnAlreadyDisabledAccountSucceeds(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("dan@example.com", store.PortalCredential{UserID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", IsActive: true})
	svc := newTestAuthService(t, fake)

	if err := svc.DisableTOTP(ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", "203.0.113.1", "test-agent"); err != nil {
		t.Fatalf("DisableTOTP on an already-disabled account: %v", err)
	}
}

// TestLoginWithSelfActivatedTOTPRequiresSecondStep is the ticket's own explicit request: once
// ConfirmTOTPActivation has enabled TOTP, the ordinary Login -> TOTPRequired -> CompleteTOTP flow --
// already proven generically by TestLoginRequiresTOTPWhenEnabled and
// TestCompleteTOTPSucceedsWithCorrectCode against a credential seeded straight into the fake -- also
// works end to end starting from a client account that began with TOTP off and turned it on itself
// through this exact package's own methods, not a fixture shortcut.
func TestLoginWithSelfActivatedTOTPRequiresSecondStep(t *testing.T) {
	ctx := context.Background()
	fake := newFakeSessionStore()
	fake.addCredential("dan@example.com", store.PortalCredential{
		UserID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", ClientID: "client-1",
		PasswordHash: mustHashPassword(t, "s3cret!"), IsActive: true,
	})
	svc := newTestAuthService(t, fake)
	now := time.Now()

	pendingToken, _, err := svc.BeginTOTPActivation(ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", now)
	if err != nil {
		t.Fatalf("BeginTOTPActivation: %v", err)
	}
	_, secret, err := unpackTOTPSubject(mustVerifySignerSubject(t, svc, pendingToken, now))
	if err != nil {
		t.Fatalf("unpackTOTPSubject: %v", err)
	}
	if err := svc.ConfirmTOTPActivation(
		ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV", pendingToken, auth.GenerateTOTP(secret, now), "203.0.113.1", "test-agent", now,
	); err != nil {
		t.Fatalf("ConfirmTOTPActivation: %v", err)
	}

	loginResult, err := svc.Login(ctx, "dan@example.com", "s3cret!", "203.0.113.1", "test-agent", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !loginResult.TOTPRequired || loginResult.Cookie != nil {
		t.Fatalf("loginResult = %+v, want TOTPRequired with no cookie yet", loginResult)
	}

	completeResult, err := svc.CompleteTOTP(
		ctx, loginResult.ChallengeID, auth.GenerateTOTP(secret, now), "203.0.113.1", "test-agent", now,
	)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}
	if completeResult.Cookie == nil {
		t.Fatal("CompleteTOTP did not return a session cookie")
	}
}

// ---------------------------------------------------------------------------------------------
// Integration: the real store, real SQLite, real migrations -- not the fake above
// ---------------------------------------------------------------------------------------------

// TestAuthServiceLoginRoundTripAgainstRealStore is the end-to-end proof: a real client-kind
// account, in a real migrated SQLite database, reached through portal.OpenSessionStore exactly the
// way cmd/peart-portal will, logging in, authenticating and logging out -- not the fakeSessionStore
// every other test in this file uses to isolate AuthService's own decision logic.
func TestAuthServiceLoginRoundTripAgainstRealStore(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	rw, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(ctx, rw); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	st := store.New(rw)
	client, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	now := formatTimeForTest(time.Now().UTC())
	passwordHash := mustHashPassword(t, "correct horse battery staple")
	userID := "portal-user-integration"
	_, err = rw.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, 0, 1, ?, ?)`,
		userID, client.ID, "portal@example.com", "Portal User", passwordHash, now, now,
	)
	if err != nil {
		t.Fatalf("insert portal account: %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	sessionStore, err := OpenSessionStore(dbPath)
	if err != nil {
		t.Fatalf("OpenSessionStore: %v", err)
	}
	t.Cleanup(func() {
		if err := sessionStore.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	svc := NewAuthService(
		sessionStore, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)

	loginTime := time.Now()
	loginResult, err := svc.Login(ctx, "portal@example.com", "correct horse battery staple",
		"203.0.113.1", "integration-test", loginTime)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if loginResult.Cookie == nil {
		t.Fatal("Cookie is nil after a successful login")
	}

	actor, err := svc.Authenticate(ctx, requestWithPortalCookie(loginResult.Cookie), loginTime)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if actor.UserID != userID || actor.ClientID != client.ID {
		t.Fatalf("actor = %+v, want UserID=%q ClientID=%q", actor, userID, client.ID)
	}

	logoutErr := svc.Logout(ctx, requestWithPortalCookie(loginResult.Cookie), "203.0.113.1", "integration-test", loginTime)
	if logoutErr != nil {
		t.Fatalf("Logout: %v", logoutErr)
	}
	_, err = svc.Authenticate(ctx, requestWithPortalCookie(loginResult.Cookie), loginTime)
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("Authenticate after logout: err = %v, want ErrNoSession", err)
	}
}

func formatTimeForTest(t time.Time) string {
	return t.Format(time.RFC3339)
}

// TestSelfServiceTOTPActivationRoundTripAgainstRealStore is the ticket's own explicit request,
// against the real schema this time, not fakeSessionStore: a real client-kind account, activating
// its own optional TOTP (migrations/0001_init.sql's own CHECK already allows kind = 'client' with
// totp_enabled either 0 or 1, so this needs no migration), then a real Login -> TOTPRequired ->
// CompleteTOTP round trip proving the login flow actually reads what SetPortalTOTP wrote, not a
// fixture standing in for it. userID here is shaped like a real ULID (26 characters), unlike
// TestAuthServiceLoginRoundTripAgainstRealStore's own "portal-user-integration" above: this test
// exercises packTOTPSubject/unpackTOTPSubject, which assume that exact length the way production
// account ids always have it.
func TestSelfServiceTOTPActivationRoundTripAgainstRealStore(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "peart.db")
	rw, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(ctx, rw); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	st := store.New(rw)
	client, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	now := formatTimeForTest(time.Now().UTC())
	passwordHash := mustHashPassword(t, "correct horse battery staple")
	userID := "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	_, err = rw.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, 0, 1, ?, ?)`,
		userID, client.ID, "portal-totp@example.com", "Portal User", passwordHash, now, now,
	)
	if err != nil {
		t.Fatalf("insert portal account: %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	sessionStore, err := OpenSessionStore(dbPath)
	if err != nil {
		t.Fatalf("OpenSessionStore: %v", err)
	}
	t.Cleanup(func() {
		if err := sessionStore.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	svc := NewAuthService(
		sessionStore, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)
	activationTime := time.Now()

	// Before activation: an ordinary, password-only login succeeds immediately, no second step.
	preActivationResult, err := svc.Login(
		ctx, "portal-totp@example.com", "correct horse battery staple", "203.0.113.1", "integration-test", activationTime,
	)
	if err != nil {
		t.Fatalf("Login before activation: %v", err)
	}
	if preActivationResult.TOTPRequired || preActivationResult.Cookie == nil {
		t.Fatalf("pre-activation login result = %+v, want an immediate session, no TOTP step", preActivationResult)
	}

	pendingToken, provisioningURI, err := svc.BeginTOTPActivation(ctx, userID, activationTime)
	if err != nil {
		t.Fatalf("BeginTOTPActivation: %v", err)
	}
	if pendingToken == "" || provisioningURI == "" {
		t.Fatalf("pendingToken=%q provisioningURI=%q, want both non-empty", pendingToken, provisioningURI)
	}
	_, secret, err := unpackTOTPSubject(mustVerifySignerSubject(t, svc, pendingToken, activationTime))
	if err != nil {
		t.Fatalf("unpackTOTPSubject: %v", err)
	}
	activationCode := auth.GenerateTOTP(secret, activationTime)
	if err := svc.ConfirmTOTPActivation(
		ctx, userID, pendingToken, activationCode, "203.0.113.1", "integration-test", activationTime,
	); err != nil {
		t.Fatalf("ConfirmTOTPActivation: %v", err)
	}

	// After activation: the same credentials now stop at TOTPRequired, reading totp_enabled and
	// totp_secret_enc back from the real row ConfirmTOTPActivation just wrote, through
	// store.GetPortalCredential's own real SELECT -- not the fake's in-memory map.
	loginTime := time.Now()
	loginResult, err := svc.Login(
		ctx, "portal-totp@example.com", "correct horse battery staple", "203.0.113.1", "integration-test", loginTime,
	)
	if err != nil {
		t.Fatalf("Login after activation: %v", err)
	}
	if !loginResult.TOTPRequired || loginResult.Cookie != nil {
		t.Fatalf("post-activation login result = %+v, want TOTPRequired with no cookie yet", loginResult)
	}

	completeResult, err := svc.CompleteTOTP(
		ctx, loginResult.ChallengeID, auth.GenerateTOTP(secret, loginTime), "203.0.113.1", "integration-test", loginTime,
	)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}
	if completeResult.Cookie == nil {
		t.Fatal("CompleteTOTP did not return a session cookie")
	}
}
