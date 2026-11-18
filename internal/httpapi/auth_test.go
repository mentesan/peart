// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/locales"
)

// testPassword is every test account's password in this file: short enough to keep call sites
// under this codebase's 120 column limit, long enough to exercise real Argon2id hashing.
const testPassword = "correct horse battery staple"

// fastTestPasswordParams is internal/auth/password_test.go's own fastTestParams, duplicated here
// (that one lives in a _test.go and is not importable): none of the ~400 tests in this file assert
// on Argon2id's real cost, encoded format or timing -- every one just needs a password hash it can
// actually authenticate against, the account-creation and login helpers below hash and check one
// apiece -- so auth.DefaultPasswordParams' own memory-hard, production cost (task FAST-HASH-TESTS)
// was pure overhead here, the difference between this package clearing go test's default 600s
// timeout under -race on a loaded runner and not. A test that ever needs the real cost still reaches
// for auth.DefaultPasswordParams directly, the way internal/httpapi/users.go's own production
// handlers already do and always should.
var fastTestPasswordParams = auth.PasswordParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1, KeyLen: 32, SaltLen: 16}

// ---------------------------------------------------------------------------------------------
// ChallengeSigner
// ---------------------------------------------------------------------------------------------

func TestChallengeSignerIssueAndVerify(t *testing.T) {
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	now := time.Now()

	challenge := signer.Issue("alice@example.com", now)
	subject, err := signer.Verify(challenge, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if subject != "alice@example.com" {
		t.Errorf("subject = %q, want alice@example.com", subject)
	}
}

func TestChallengeSignerRejectsExpired(t *testing.T) {
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	now := time.Now()
	challenge := signer.Issue("alice@example.com", now)

	if _, err := signer.Verify(challenge, now.Add(ChallengeTTL+time.Second)); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("Verify after expiry: err = %v, want ErrInvalidChallenge", err)
	}
}

func TestChallengeSignerRejectsTamperedOrForeignSignature(t *testing.T) {
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	other, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner (other): %v", err)
	}
	now := time.Now()

	tests := []struct {
		name      string
		challenge string
	}{
		{"malformed, no separator", "not-a-challenge"},
		{"garbage payload", "!!!not-base64!!!.alsonotbase64"},
		{"signed by a different key", other.Issue("alice@example.com", now)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := signer.Verify(tt.challenge, now); !errors.Is(err, ErrInvalidChallenge) {
				t.Errorf("Verify(%q): err = %v, want ErrInvalidChallenge", tt.challenge, err)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// AuthService
// ---------------------------------------------------------------------------------------------

// testMasterIdentity is the one installation master identity every test in this file shares: task
// C-02 encrypts an internal account's TOTP secret against it on enrollment and decrypts against it
// on login, so mustCreateActiveInternalAccount (the write side, below) and newTestAuthService (the
// read side) must agree on the same identity or every TOTP login in this file would fail with the
// same "wrong identity" refusal TestCompleteTOTPRejectsSecretEncryptedForADifferentMasterIdentity
// deliberately provokes. Generated once, lazily, the same reason DefaultPasswordParams and
// DefaultTimeouts are package-level constants rather than re-derived per test: this is fixture
// setup, not the mutable global state CLAUDE.md's own rule against it is aimed at in production
// code.
var testMasterIdentity = sync.OnceValue(func() *crypto.MasterIdentity {
	m, err := crypto.GenerateMasterIdentity()
	if err != nil {
		panic(err)
	}
	return m
})

// mustCreateActiveInternalAccount creates and fully enrolls an internal account -- active,
// TOTP-enabled, a real Argon2id password hash -- the same two-step CreateInternalAccount then
// CompleteEnrollment sequence internal/store/account_test.go's own enrollment tests use, since
// there is no shortcut store method for "just make me a logged-in-able account" and there should
// not be one: task 4.5's whole point is that this is the only path. The returned totpSecret is
// always plaintext, for a caller to compute a valid code from (auth.GenerateTOTP); what actually
// lands in totp_secret_enc is encrypted against testMasterIdentity, task C-02, the same way a real
// enrollment through auth.ConfirmAccountEnrollment would leave it.
func mustCreateActiveInternalAccount(
	t *testing.T, st *store.Store, email, displayName string, role domain.UserRole, password string,
) (userID string, totpSecret []byte) {
	t.Helper()
	ctx := context.Background()

	id, err := st.CreateInternalAccount(
		ctx, store.CLIActor(), email, displayName, role, "placeholder-hash", "enroll-"+email, time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	passwordHash, err := auth.HashPassword(password, fastTestPasswordParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	encSecret, err := crypto.EncryptForMaster(secret, testMasterIdentity())
	if err != nil {
		t.Fatalf("EncryptForMaster: %v", err)
	}
	if err := st.CompleteEnrollment(ctx, id, "enroll-"+email, passwordHash, encSecret, nil); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	return id, secret
}

// mustCreateActiveInternalAccountWithRecoveryCode is mustCreateActiveInternalAccount's own sibling
// for task C-05's recovery-code tests: the same fully enrolled account, plus exactly one real
// recovery code -- generated and hashed through the same auth package functions the real enrollment
// path uses, not a literal placeholder, so a test can present the plaintext code back and have it
// genuinely match.
func mustCreateActiveInternalAccountWithRecoveryCode(
	t *testing.T, st *store.Store, email, displayName string, role domain.UserRole, password string,
) (userID string, totpSecret []byte, recoveryCode string) {
	t.Helper()
	ctx := context.Background()

	id, err := st.CreateInternalAccount(
		ctx, store.CLIActor(), email, displayName, role, "placeholder-hash", "enroll-"+email, time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	passwordHash, err := auth.HashPassword(password, fastTestPasswordParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	encSecret, err := crypto.EncryptForMaster(secret, testMasterIdentity())
	if err != nil {
		t.Fatalf("EncryptForMaster: %v", err)
	}
	rc, err := auth.GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("GenerateRecoveryCode: %v", err)
	}
	if err := st.CompleteEnrollment(
		ctx, id, "enroll-"+email, passwordHash, encSecret, []string{auth.HashRecoveryCode(rc)},
	); err != nil {
		t.Fatalf("CompleteEnrollment: %v", err)
	}
	return id, secret, rc
}

func newTestAuthService(st *store.Store) *AuthService {
	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		panic(err) // Only fails on invalid params; fastTestPasswordParams is always valid.
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		panic(err)
	}
	return NewAuthService(
		st, testMasterIdentity(), checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts,
		fastTestPasswordParams, false,
	)
}

func TestAuthServiceLoginAlwaysRequiresTOTPForAnActiveAccount(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)

	result, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", time.Now())
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !result.TOTPRequired || result.ChallengeID == "" {
		t.Fatalf("result = %+v, want TOTPRequired true with a non-empty ChallengeID", result)
	}
	if result.Cookie != nil {
		t.Error("Login set a cookie before TOTP completed, want none: every active internal account requires TOTP")
	}
}

func TestAuthServiceLoginWrongPasswordAndUnknownAccountAreIndistinguishable(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)
	ctx := context.Background()

	_, wrongPasswordErr := svc.Login(ctx, "alice@example.com", "not the password", "127.0.0.1", "test", time.Now())
	_, unknownAccountErr := svc.Login(ctx, "nobody@example.com", "whatever", "127.0.0.2", "test", time.Now())

	if !errors.Is(wrongPasswordErr, auth.ErrInvalidCredentials) {
		t.Errorf("wrong password: err = %v, want auth.ErrInvalidCredentials", wrongPasswordErr)
	}
	if !errors.Is(unknownAccountErr, auth.ErrInvalidCredentials) {
		t.Errorf("unknown account: err = %v, want auth.ErrInvalidCredentials", unknownAccountErr)
	}
}

func TestAuthServiceLoginRefusesADeactivatedAccountLikeAWrongPassword(t *testing.T) {
	st := newTestStore(t)
	userID, _ := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	if err := st.DeactivateAccount(context.Background(), store.CLIActor(), userID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}
	svc := newTestAuthService(st)

	_, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", time.Now())
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want auth.ErrInvalidCredentials", err)
	}
}

func TestAuthServiceLoginLocksAfterAFailedAttempt(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)
	now := time.Now()

	_, firstErr := svc.Login(context.Background(), "alice@example.com", "wrong", "127.0.0.1", "test", now)
	if !errors.Is(firstErr, auth.ErrInvalidCredentials) {
		t.Fatalf("first (failing) login: err = %v, want auth.ErrInvalidCredentials", firstErr)
	}
	// The very next attempt, at the same instant, is refused before the password is even checked --
	// ProgressiveDelay(1) alone is already enough to lock out the account for a second.
	_, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("second login at the same instant: err = %v, want ErrLocked", err)
	}
}

func TestAuthServiceCompleteTOTPEstablishesSession(t *testing.T) {
	st := newTestStore(t)
	userID, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "", "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("CompleteTOTP: no cookie set")
	}
	wantRole, wantName := domain.UserRolePentester, "Alice"
	if result.Actor.UserID != userID || result.Actor.Role != wantRole || result.Actor.DisplayName != wantName {
		t.Errorf("Actor = %+v", result.Actor)
	}
}

// TestEveryAuthenticationGetsItsOwnSessionIdentifier is the proof behind
// docs/security-verification.md's "Rotação do identificador de sessão na autenticação": two
// authentications of the same credential land on two different session rows, each identified by
// what the store generated for it.
//
// It goes through Login and CompleteTOTP rather than calling store.CreateSession twice because the
// claim is about authentication, and only this path shows that authentication has no way of
// obtaining a session other than creating a new one. The other half of what closes session
// fixation is not a behaviour and so is not asserted here: CreateSession takes no identifier
// parameter, so no caller can offer one, which is the shape of the interface rather than anything
// a test can read.
func TestEveryAuthenticationGetsItsOwnSessionIdentifier(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)

	// A minute apart, each with the code valid at its own instant: two authentications one person
	// could really perform, rather than the same instant presented twice.
	now := time.Now()
	first := authenticateForSessionID(t, svc, st, secret, now)
	second := authenticateForSessionID(t, svc, st, secret, now.Add(time.Minute))

	if first == second {
		t.Errorf("both authentications got session identifier %q, want two different ones: an identifier"+
			" repeated across authentications is what session fixation needs", first)
	}
}

// authenticateForSessionID runs one full internal authentication at now and returns the identifier
// of the session row it created, resolved from the cookie the way the session middleware resolves
// it. An identifier repeated from an earlier session surfaces as a failure of CompleteTOTP rather
// than as two equal returns, because session.id is a primary key and the insert conflicts; the
// message says so, so that red names the repetition instead of only the error.
func authenticateForSessionID(
	t *testing.T, svc *AuthService, st *store.Store, secret []byte, now time.Time,
) string {
	t.Helper()
	ctx := context.Background()
	at := now.Format(time.RFC3339)

	login, err := svc.Login(ctx, "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login at %s: %v", at, err)
	}
	result, err := svc.CompleteTOTP(
		ctx, login.ChallengeID, auth.GenerateTOTP(secret, now), "", "127.0.0.1", "test", now,
	)
	if err != nil {
		t.Fatalf("CompleteTOTP at %s: %v (a session identifier repeated from an earlier authentication"+
			" surfaces exactly here, as a conflict on the session.id primary key)", at, err)
	}
	rec, err := st.GetSessionByTokenHash(ctx, auth.HashSessionToken(result.Cookie.Value), auth.SurfaceInternal)
	if err != nil {
		t.Fatalf("GetSessionByTokenHash at %s: %v", at, err)
	}
	return rec.ID
}

// TestInternalAccountTOTPSecretIsEncryptedAtRestAndLoginStillWorks is task C-02's own required
// proof #1 at this layer: what actually lands in totp_secret_enc for an internal account is age
// ciphertext, not the plaintext secret -- and the full pipeline still works end to end through this
// package's own CompleteTOTP, exactly the "gera, cifra, grava, lê, decifra, verifica" chain the task
// describes, not merely that the crypto primitive round-trips in isolation
// (TestConfirmAccountEnrollmentEncryptsTOTPSecretForMaster, internal/auth, already proves that half).
func TestInternalAccountTOTPSecretIsEncryptedAtRestAndLoginStillWorks(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(t, st, "dana@example.com", "Dana", domain.UserRoleAdmin, testPassword)

	cred, err := st.GetInternalCredential(context.Background(), "dana@example.com")
	if err != nil {
		t.Fatalf("GetInternalCredential: %v", err)
	}
	if string(cred.TOTPSecretEnc) == string(secret) {
		t.Fatal("totp_secret_enc is the plaintext secret, want age ciphertext")
	}

	svc := newTestAuthService(st)
	now := time.Now()
	login, err := svc.Login(context.Background(), "dana@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "", "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("CompleteTOTP: no cookie set")
	}
}

// TestCompleteTOTPRejectsSecretEncryptedForADifferentMasterIdentity is task C-02's own required
// proof #2 at this layer: an AuthService constructed with the wrong master identity -- a
// misconfiguration, or a stale ciphertext from a different installation -- refuses the code rather
// than crashing or, worse, accepting it. CompleteTOTP folds a decryption failure into the same
// ErrInvalidChallenge a wrong code gives, so this also confirms that fold does not panic or bypass
// the check.
func TestCompleteTOTPRejectsSecretEncryptedForADifferentMasterIdentity(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(t, st, "erin@example.com", "Erin", domain.UserRoleAdmin, testPassword)

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	wrongMaster, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	svc := NewAuthService(
		st, wrongMaster, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts,
		fastTestPasswordParams, false,
	)
	now := time.Now()

	login, err := svc.Login(context.Background(), "erin@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	_, err = svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "", "127.0.0.1", "test", now)
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("CompleteTOTP with a mismatched master identity: err = %v, want ErrInvalidChallenge", err)
	}
}

func TestAuthServiceCompleteTOTPWrongCode(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	_, totpErr := svc.CompleteTOTP(context.Background(), login.ChallengeID, "000000", "", "127.0.0.1", "test", now)
	if !errors.Is(totpErr, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", totpErr)
	}
}

// TestCompleteTOTPWithValidRecoveryCodeEstablishesSession is task C-05's own required proof #1:
// presenting a real, unused recovery code at POST /auth/totp -- recoveryCode instead of code --
// establishes a session exactly the way a correct TOTP code does. api/openapi.yaml declared this
// field since task 9.9; this is the first test that ever exercised it actually working.
func TestCompleteTOTPWithValidRecoveryCodeEstablishesSession(t *testing.T) {
	st := newTestStore(t)
	userID, _, recoveryCode := mustCreateActiveInternalAccountWithRecoveryCode(
		t, st, "grace@example.com", "Grace", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "grace@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, "", recoveryCode, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP with a valid recovery code: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("CompleteTOTP with a valid recovery code: no cookie set")
	}
	if result.Actor.UserID != userID {
		t.Errorf("Actor.UserID = %q, want %q", result.Actor.UserID, userID)
	}
}

// TestCompleteTOTPWithRecoveryCodeIsSingleUse is task C-05's own required proof: the code that just
// established a session cannot establish a second one. A second /auth/totp attempt with the
// identical recovery code -- a fresh challenge, since the first one was already redeemed by
// establishSession -- must fail with the same generic ErrInvalidChallenge a wrong code gives.
func TestCompleteTOTPWithRecoveryCodeIsSingleUse(t *testing.T) {
	st := newTestStore(t)
	_, _, recoveryCode := mustCreateActiveInternalAccountWithRecoveryCode(
		t, st, "heidi@example.com", "Heidi", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login1, err := svc.Login(context.Background(), "heidi@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("first Login: %v", err)
	}
	if _, err := svc.CompleteTOTP(context.Background(), login1.ChallengeID, "", recoveryCode, "127.0.0.1", "test", now); err != nil {
		t.Fatalf("first CompleteTOTP with the recovery code: %v", err)
	}

	login2, err := svc.Login(context.Background(), "heidi@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("second Login: %v", err)
	}
	_, err = svc.CompleteTOTP(context.Background(), login2.ChallengeID, "", recoveryCode, "127.0.0.1", "test", now)
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("second CompleteTOTP with the already-used recovery code: err = %v, want ErrInvalidChallenge", err)
	}
}

// TestCompleteTOTPWithWrongRecoveryCodeFailsGeneric is task C-05's own required proof: a recovery
// code that was never issued fails with the same ErrInvalidChallenge a wrong TOTP code or an
// already-used recovery code gives -- no third, more specific outcome that would tell a caller
// probing this endpoint which of the three happened.
func TestCompleteTOTPWithWrongRecoveryCodeFailsGeneric(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccountWithRecoveryCode(
		t, st, "ivan@example.com", "Ivan", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "ivan@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	_, err = svc.CompleteTOTP(context.Background(), login.ChallengeID, "", "NOTAREALCODE-NEVERISSUED", "127.0.0.1", "test", now)
	if !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", err)
	}
}

func TestAuthServiceCompleteTOTPExpiredChallenge(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	later := now.Add(ChallengeTTL + time.Second)
	code := auth.GenerateTOTP(secret, later)
	_, totpErr := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "", "127.0.0.1", "test", later)
	if !errors.Is(totpErr, ErrInvalidChallenge) {
		t.Fatalf("err = %v, want ErrInvalidChallenge", totpErr)
	}
}

func TestAuthServiceAuthenticateResolvesActorFromARealSession(t *testing.T) {
	st := newTestStore(t)
	userID, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "", "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.AddCookie(result.Cookie)
	actor, err := svc.Authenticate(context.Background(), req, now)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if actor.UserID != userID {
		t.Errorf("UserID = %q, want %q", actor.UserID, userID)
	}
	ok, err := actor.IsEngagementMember(context.Background(), "some-engagement")
	if err != nil || ok {
		t.Errorf("IsEngagementMember = (%v, %v), want (false, nil) for an engagement with no membership row", ok, err)
	}
}

func TestAuthServiceAuthenticateNoCookie(t *testing.T) {
	st := newTestStore(t)
	svc := newTestAuthService(st)
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)

	if _, err := svc.Authenticate(context.Background(), req, time.Now()); !errors.Is(err, ErrNoSession) {
		t.Fatalf("err = %v, want ErrNoSession", err)
	}
}

func TestAuthServiceLogoutIsIdempotent(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()

	login, err := svc.Login(context.Background(), "alice@example.com", testPassword, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	result, err := svc.CompleteTOTP(context.Background(), login.ChallengeID, code, "", "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("CompleteTOTP: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/auth/session", nil)
	req.AddCookie(result.Cookie)
	if err := svc.Logout(context.Background(), req, "127.0.0.1", "test", now); err != nil {
		t.Fatalf("first Logout: %v", err)
	}
	if err := svc.Logout(context.Background(), req, "127.0.0.1", "test", now); err != nil {
		t.Fatalf("second Logout (idempotent): %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), req, now); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Authenticate after logout: err = %v, want ErrNoSession", err)
	}

	// Logout with no cookie at all, and with an unknown token, are both silently no-ops.
	noCookieReq := httptest.NewRequest(http.MethodDelete, "/auth/session", nil)
	if err := svc.Logout(context.Background(), noCookieReq, "127.0.0.1", "test", now); err != nil {
		t.Errorf("Logout with no cookie: %v", err)
	}
}

// ---------------------------------------------------------------------------------------------
// HTTP, end to end: login -> TOTP -> session -> logout
// ---------------------------------------------------------------------------------------------

func newAuthTestMux(t *testing.T, st *store.Store, authSvc *AuthService) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterAuthRoutes(r, authSvc, locales.FS)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

// serveWithSessionActor wraps mux with SessionActor, the same middleware a real Chain(...) would
// place before the mux in production, so these tests exercise the whole path a real browser
// request takes: cookie in, Actor resolved, requireRole enforcing what the route declared.
func serveWithSessionActor(authSvc *AuthService, mux http.Handler) http.Handler {
	return SessionActor(authSvc)(mux)
}

func TestFullLoginTOTPSessionLogoutFlowOverHTTP(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	jar := &cookieJar{}
	client := &http.Client{}

	// 1. POST /auth/login with the correct password: 200, totp_required, a challenge_id, no cookie.
	loginBody, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: testPassword})
	resp, err := client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("POST /auth/login: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/login status = %d", resp.StatusCode)
	}
	var loginResp loginResponse
	if err := json.NewDecoder(resp.Body).Decode(&loginResp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	_ = resp.Body.Close()
	if !loginResp.TOTPRequired || loginResp.ChallengeID == "" {
		t.Fatalf("loginResp = %+v, want totp_required with a challenge_id", loginResp)
	}
	if len(resp.Cookies()) != 0 {
		t.Error("POST /auth/login set a cookie before TOTP completed")
	}

	// 2. POST /auth/totp with the correct code: 200, session body, a Set-Cookie.
	code := auth.GenerateTOTP(secret, time.Now())
	totpBody, _ := json.Marshal(totpRequest{ChallengeID: loginResp.ChallengeID, Code: code})
	resp, err = client.Post(srv.URL+"/auth/totp", "application/json", bytes.NewReader(totpBody))
	if err != nil {
		t.Fatalf("POST /auth/totp: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/totp status = %d", resp.StatusCode)
	}
	var session sessionResponse
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	_ = resp.Body.Close()
	if session.DisplayName != "Alice" || session.Role != "pentester" {
		t.Errorf("session = %+v", session)
	}
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		t.Fatal("POST /auth/totp did not set a session cookie")
	}
	jar.set(cookies)

	// 3. GET /auth/session with the cookie: 200, the same identity.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/session status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 4. GET /auth/session with no cookie at all: 401, per requireRole's own enforcement of
	// Authenticated() with no Actor in context.
	resp, err = client.Get(srv.URL + "/auth/session")
	if err != nil {
		t.Fatalf("GET /auth/session (no cookie): %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /auth/session (no cookie) status = %d, want 401", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 5. DELETE /auth/session: 204.
	req, _ = http.NewRequest(http.MethodDelete, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("DELETE /auth/session: %v", err)
	}
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /auth/session status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 6. GET /auth/session with the now-revoked cookie: 401 again.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session (after logout): %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /auth/session (after logout) status = %d, want 401", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func TestLoginWrongPasswordOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	body, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: "wrong"})
	req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Change password
// ---------------------------------------------------------------------------------------------

// mustLoginOverHTTP runs the login-then-totp handshake TestFullLoginTOTPSessionLogoutFlowOverHTTP
// already exercises step by step, and returns a jar carrying the resulting session cookie -- the
// setup every test below needs before it can reach an Authenticated() route.
func mustLoginOverHTTP(
	t *testing.T, client *http.Client, srv *httptest.Server, email, password string, secret []byte,
) *cookieJar {
	t.Helper()
	loginBody, _ := json.Marshal(loginRequest{Email: email, Password: password})
	resp, err := client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("POST /auth/login: %v", err)
	}
	var loginResp loginResponse
	if err := json.NewDecoder(resp.Body).Decode(&loginResp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	_ = resp.Body.Close()

	code := auth.GenerateTOTP(secret, time.Now())
	totpBody, _ := json.Marshal(totpRequest{ChallengeID: loginResp.ChallengeID, Code: code})
	resp, err = client.Post(srv.URL+"/auth/totp", "application/json", bytes.NewReader(totpBody))
	if err != nil {
		t.Fatalf("POST /auth/totp: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/totp status = %d", resp.StatusCode)
	}
	jar := &cookieJar{}
	jar.set(resp.Cookies())
	_ = resp.Body.Close()
	return jar
}

// TestChangePasswordOverHTTP is docs/security.md section 3.3's own requirement made end to end:
// changing the password revokes every session of the account, including the one that just made
// the change, and the new password is what a fresh login must use afterward.
func TestChangePasswordOverHTTP(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	const newPassword = "a whole new correct horse"
	body, _ := json.Marshal(changePasswordRequest{CurrentPassword: testPassword, NewPassword: newPassword})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/password: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /auth/password status = %d, want 204", resp.StatusCode)
	}

	// The very session that made the change is revoked too -- docs/security.md draws no exception
	// for it.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /auth/session after password change status = %d, want 401", resp.StatusCode)
	}

	// The new password works. Checked before the old-password check below: a failed login attempt
	// trips docs/security.md section 3.2's progressive lockout from the very first failure, which
	// would otherwise turn this account's next login -- the legitimate one -- into a 429 instead of
	// the 200 it deserves.
	newLoginBody, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: newPassword})
	resp, err = client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(newLoginBody))
	if err != nil {
		t.Fatalf("POST /auth/login (new password): %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/login (new password) status = %d, want 200", resp.StatusCode)
	}

	// The old password no longer works.
	oldLoginBody, _ := json.Marshal(loginRequest{Email: "alice@example.com", Password: testPassword})
	resp, err = client.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(oldLoginBody))
	if err != nil {
		t.Fatalf("POST /auth/login (old password): %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /auth/login (old password) status = %d, want 401", resp.StatusCode)
	}
}

func TestChangePasswordWrongCurrentPassword(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	body, _ := json.Marshal(changePasswordRequest{CurrentPassword: "wrong", NewPassword: "whatever new"})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/password: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}

	// The session survives a refused change: only a successful one revokes anything.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/session after a refused change status = %d, want 200", resp.StatusCode)
	}
}

func TestChangePasswordRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	mux := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))

	body, _ := json.Marshal(changePasswordRequest{CurrentPassword: "x", NewPassword: "y"})
	req := httptest.NewRequest(http.MethodPost, "/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestChangePasswordMissingFields(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	body, _ := json.Marshal(changePasswordRequest{})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/password: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", resp.StatusCode)
	}
}

// TestChangeLocaleOverHTTP is the self-service half of a real, previously unreachable gap:
// user_account.locale defaults to 'en' and, before this route, no path anywhere -- invite, admin
// edit, self-service -- ever set it to anything else. The pt-BR catalogue existed, complete,
// tested (make i18n-check), unreachable by any real account.
func TestChangeLocaleOverHTTP(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	body, _ := json.Marshal(changeLocaleBody{Locale: "pt-BR"})
	req, _ := http.NewRequest(http.MethodPatch, srv.URL+"/auth/locale", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PATCH /auth/locale: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PATCH /auth/locale status = %d, want 204", resp.StatusCode)
	}

	// Unlike a password change, changing locale is not a security-sensitive action: the session that
	// made the change survives it, so the caller sees the new value on its very next request rather
	// than having to log in again just to read a preference back.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/session status = %d, want 200", resp.StatusCode)
	}
	var session sessionResponse
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if session.Locale != "pt-BR" {
		t.Errorf("Locale = %q, want pt-BR", session.Locale)
	}
}

func TestChangeLocaleRejectsUnknownLocale(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := &http.Client{}

	jar := mustLoginOverHTTP(t, client, srv, "alice@example.com", testPassword, secret)

	body, _ := json.Marshal(changeLocaleBody{Locale: "fr"})
	req, _ := http.NewRequest(http.MethodPatch, srv.URL+"/auth/locale", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	jar.attach(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PATCH /auth/locale: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", resp.StatusCode)
	}
	var problem Problem
	if err := json.NewDecoder(resp.Body).Decode(&problem); err != nil {
		t.Fatalf("decode problem: %v", err)
	}
	if len(problem.Errors) != 1 || problem.Errors[0].Field != "locale" {
		t.Fatalf("Errors = %+v, want one entry naming locale", problem.Errors)
	}
}

func TestChangeLocaleRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	mux := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))

	body, _ := json.Marshal(changeLocaleBody{Locale: "pt-BR"})
	req := httptest.NewRequest(http.MethodPatch, "/auth/locale", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// cookieJar is a minimal single-request-at-a-time cookie holder: net/http/httptest's own Client
// has no built-in jar, and pulling in net/http/cookiejar for three cookies across five requests in
// one test is more machinery than the test needs.
type cookieJar struct {
	cookies []*http.Cookie
}

func (j *cookieJar) set(cookies []*http.Cookie) {
	j.cookies = cookies
}

func (j *cookieJar) attach(req *http.Request) {
	for _, c := range j.cookies {
		req.AddCookie(c)
	}
}

// ---------------------------------------------------------------------------------------------
// Bootstrap (task 9.20)
// ---------------------------------------------------------------------------------------------

// totpSecretFromProvisioningURI extracts the base32 "secret" query parameter a real authenticator
// app would decode from the QR code otpauth:// URI, the same encoding auth.ProvisioningURI's own
// implementation writes it in -- exactly what a test standing in for "type back the six digit code
// the app shows" needs, since StartBootstrap never returns the raw secret directly.
func totpSecretFromProvisioningURI(t *testing.T, provisioningURI string) []byte {
	t.Helper()
	u, err := url.Parse(provisioningURI)
	if err != nil {
		t.Fatalf("parse provisioning uri %q: %v", provisioningURI, err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(u.Query().Get("secret"))
	if err != nil {
		t.Fatalf("decode secret from provisioning uri %q: %v", provisioningURI, err)
	}
	return secret
}

func TestAuthServiceBootstrapStatus(t *testing.T) {
	st := newTestStore(t)
	svc := newTestAuthService(st)
	ctx := context.Background()

	has, err := svc.BootstrapStatus(ctx)
	if err != nil {
		t.Fatalf("BootstrapStatus: %v", err)
	}
	if has {
		t.Error("BootstrapStatus = true on a fresh database, want false")
	}

	mustCreateActiveInternalAccount(t, st, "admin@example.com", "Admin", domain.UserRoleAdmin, testPassword)
	has, err = svc.BootstrapStatus(ctx)
	if err != nil {
		t.Fatalf("BootstrapStatus: %v", err)
	}
	if !has {
		t.Error("BootstrapStatus = false with an account already present, want true")
	}
}

func TestAuthServiceStartAndConfirmBootstrapEstablishesSession(t *testing.T) {
	st := newTestStore(t)
	svc := newTestAuthService(st)
	ctx := context.Background()
	now := time.Now()

	pendingToken, provisioningURI, err := svc.StartBootstrap(ctx, "admin@example.com", "Admin", testPassword, now)
	if err != nil {
		t.Fatalf("StartBootstrap: %v", err)
	}
	if pendingToken == "" || provisioningURI == "" {
		t.Fatalf("pendingToken=%q provisioningURI=%q, want both set", pendingToken, provisioningURI)
	}

	secret := totpSecretFromProvisioningURI(t, provisioningURI)
	code := auth.GenerateTOTP(secret, now)
	result, err := svc.ConfirmBootstrap(ctx, pendingToken, code, "127.0.0.1", "test", now)
	if err != nil {
		t.Fatalf("ConfirmBootstrap: %v", err)
	}
	if result.Cookie == nil {
		t.Error("ConfirmBootstrap: no cookie set")
	}
	if result.Actor.Role != domain.UserRoleAdmin || result.Actor.DisplayName != "Admin" {
		t.Errorf("Actor = %+v", result.Actor)
	}
	if len(result.RecoveryCodes) == 0 {
		t.Error("ConfirmBootstrap returned no recovery codes")
	}

	has, err := svc.BootstrapStatus(ctx)
	if err != nil {
		t.Fatalf("BootstrapStatus: %v", err)
	}
	if !has {
		t.Error("BootstrapStatus = false after a completed bootstrap, want true")
	}
}

func TestAuthServiceStartBootstrapRefusesOnceAnAdminExists(t *testing.T) {
	st := newTestStore(t)
	svc := newTestAuthService(st)
	ctx := context.Background()
	now := time.Now()

	if _, _, err := svc.StartBootstrap(ctx, "first@example.com", "First", testPassword, now); err != nil {
		t.Fatalf("first StartBootstrap: %v", err)
	}
	_, _, err := svc.StartBootstrap(ctx, "second@example.com", "Second", testPassword, now)
	if !errors.Is(err, auth.ErrAdminAlreadyExists) {
		t.Fatalf("second StartBootstrap: err = %v, want ErrAdminAlreadyExists", err)
	}
}

func TestAuthServiceConfirmBootstrapWrongCodeLeavesAccountInactive(t *testing.T) {
	st := newTestStore(t)
	svc := newTestAuthService(st)
	ctx := context.Background()
	now := time.Now()

	pendingToken, _, err := svc.StartBootstrap(ctx, "admin@example.com", "Admin", testPassword, now)
	if err != nil {
		t.Fatalf("StartBootstrap: %v", err)
	}
	_, confirmErr := svc.ConfirmBootstrap(ctx, pendingToken, "000000", "127.0.0.1", "test", now)
	if !errors.Is(confirmErr, ErrInvalidChallenge) {
		t.Fatalf("ConfirmBootstrap: err = %v, want ErrInvalidChallenge", confirmErr)
	}

	// The account this left behind is still inactive: docs/ux-flows.md section 3's "código TOTP
	// inválido mantém a etapa e não cria a conta."
	accounts, err := st.ListAccounts(ctx)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	var found bool
	for _, a := range accounts {
		if a.Email != "admin@example.com" {
			continue
		}
		found = true
		if a.IsActive {
			t.Error("account is active after a wrong confirmation code, want it left inactive")
		}
	}
	if !found {
		t.Fatal("the inactive account StartBootstrap created is gone")
	}
}

func TestFullBootstrapFlowOverHTTP(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	handler := serveWithSessionActor(authSvc, newAuthTestMux(t, st, authSvc))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	client := &http.Client{}

	// 1. GET /auth/bootstrap: admin_exists = false on a fresh database.
	resp, err := client.Get(srv.URL + "/auth/bootstrap")
	if err != nil {
		t.Fatalf("GET /auth/bootstrap: %v", err)
	}
	var status bootstrapStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("decode bootstrap status: %v", err)
	}
	_ = resp.Body.Close()
	if status.AdminExists {
		t.Fatal("admin_exists = true on a fresh database, want false")
	}

	// 2. POST /auth/bootstrap: 200, a pending_token and a provisioning_uri, no cookie yet.
	startBody, _ := json.Marshal(startBootstrapRequest{
		Email: "admin@example.com", DisplayName: "Admin", Password: testPassword,
	})
	resp, err = client.Post(srv.URL+"/auth/bootstrap", "application/json", bytes.NewReader(startBody))
	if err != nil {
		t.Fatalf("POST /auth/bootstrap: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/bootstrap status = %d", resp.StatusCode)
	}
	var startResp startBootstrapResponse
	if err := json.NewDecoder(resp.Body).Decode(&startResp); err != nil {
		t.Fatalf("decode start response: %v", err)
	}
	_ = resp.Body.Close()
	if startResp.PendingToken == "" || startResp.ProvisioningURI == "" {
		t.Fatalf("startResp = %+v, want both fields set", startResp)
	}
	if len(resp.Cookies()) != 0 {
		t.Error("POST /auth/bootstrap set a cookie before TOTP was confirmed")
	}

	// 3. POST /auth/bootstrap/confirm: 200, a Set-Cookie, recovery codes, and admin_exists flips.
	secret := totpSecretFromProvisioningURI(t, startResp.ProvisioningURI)
	code := auth.GenerateTOTP(secret, time.Now())
	confirmBody, _ := json.Marshal(confirmBootstrapRequest{PendingToken: startResp.PendingToken, Code: code})
	resp, err = client.Post(srv.URL+"/auth/bootstrap/confirm", "application/json", bytes.NewReader(confirmBody))
	if err != nil {
		t.Fatalf("POST /auth/bootstrap/confirm: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/bootstrap/confirm status = %d, body = %s", resp.StatusCode, mustReadAll(t, resp))
	}
	var confirmResp confirmBootstrapResponse
	if err := json.NewDecoder(resp.Body).Decode(&confirmResp); err != nil {
		t.Fatalf("decode confirm response: %v", err)
	}
	_ = resp.Body.Close()
	if confirmResp.Session.DisplayName != "Admin" || confirmResp.Session.Role != "admin" {
		t.Errorf("session = %+v", confirmResp.Session)
	}
	if len(confirmResp.RecoveryCodes) == 0 {
		t.Error("no recovery codes in the confirm response")
	}
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		t.Fatal("POST /auth/bootstrap/confirm did not set a session cookie")
	}

	// 4. That cookie is a real, usable session: GET /auth/session succeeds with it.
	jar := &cookieJar{}
	jar.set(cookies)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	jar.attach(req)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /auth/session: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/session status = %d, want 200: the confirm cookie should already be a real session",
			resp.StatusCode)
	}

	// 5. GET /auth/bootstrap now reports admin_exists = true.
	resp, err = client.Get(srv.URL + "/auth/bootstrap")
	if err != nil {
		t.Fatalf("GET /auth/bootstrap (after): %v", err)
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("decode bootstrap status: %v", err)
	}
	_ = resp.Body.Close()
	if !status.AdminExists {
		t.Error("admin_exists = false after a completed bootstrap, want true")
	}
}

func TestStartBootstrapConflictOnceAnAdminExists(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "existing@example.com", "Existing", domain.UserRoleAdmin, testPassword)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	body, _ := json.Marshal(startBootstrapRequest{Email: "new@example.com", DisplayName: "New", Password: testPassword})
	rec := doPlainRequest(t, mux, http.MethodPost, "/auth/bootstrap", body)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
	}
}

func TestStartBootstrapMissingFields(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	body, _ := json.Marshal(startBootstrapRequest{})
	rec := doPlainRequest(t, mux, http.MethodPost, "/auth/bootstrap", body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decode problem: %v", err)
	}
	if len(p.Errors) != 3 {
		t.Fatalf("Errors = %+v, want one entry each for email, display_name and password", p.Errors)
	}
}

func TestConfirmBootstrapWrongCodeOverHTTP(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)
	ctx := context.Background()

	pendingToken, _, err := authSvc.StartBootstrap(ctx, "admin@example.com", "Admin", testPassword, time.Now())
	if err != nil {
		t.Fatalf("StartBootstrap: %v", err)
	}

	body, _ := json.Marshal(confirmBootstrapRequest{PendingToken: pendingToken, Code: "000000"})
	rec := doPlainRequest(t, mux, http.MethodPost, "/auth/bootstrap/confirm", body)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401, body = %s", rec.Code, rec.Body.String())
	}
}

// doPlainRequest is doRequest's own shape without an Actor, for the two bootstrap routes this file
// tests directly against the auth-only mux newAuthTestMux builds -- that mux never registers
// engagement.go's own doRequest helper's Actor-context wiring, so a bare httptest round trip is
// simpler than pulling that machinery in for two routes that are Public() anyway.
func doPlainRequest(t *testing.T, mux *http.ServeMux, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// mustReadAll reads resp's body for a failure message and is not expected to be called on the
// success path, where the body is decoded as JSON instead.
func mustReadAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	_ = resp.Body.Close()
	return string(data)
}

// ---------------------------------------------------------------------------------------------
// POST /auth/enroll, POST /auth/enroll/confirm
// ---------------------------------------------------------------------------------------------

// mustCreateInactiveInternalAccount mirrors mustCreateActiveInternalAccount but leaves the account
// exactly as CreateInternalAccount and a fresh invite token leave it: inactive, with a placeholder
// password nobody can authenticate with, waiting for POST /auth/enroll to redeem rawToken.
func mustCreateInactiveInternalAccount(
	t *testing.T, st *store.Store, email, displayName string, role domain.UserRole,
) (userID, rawToken string) {
	t.Helper()
	ctx := context.Background()

	rawToken, err := auth.GenerateEnrollmentToken()
	if err != nil {
		t.Fatalf("GenerateEnrollmentToken: %v", err)
	}
	id, err := st.CreateInternalAccount(
		ctx, store.CLIActor(),
		email, displayName, role, "placeholder-hash", auth.HashEnrollmentToken(rawToken), time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	return id, rawToken
}

// mustIssuePasswordResetToken issues a reset token directly through the store, the same shortcut
// mustCreateActiveInternalAccount takes for enrollment: task 9.22's own admin-initiated issuance
// route is out of scope here, only what a caller of POST /auth/enroll does with the raw token.
func mustIssuePasswordResetToken(t *testing.T, st *store.Store, userID string) (rawToken string) {
	t.Helper()
	rawToken, err := auth.GenerateEnrollmentToken()
	if err != nil {
		t.Fatalf("GenerateEnrollmentToken: %v", err)
	}
	err = st.ResetPassword(
		context.Background(), userID, "admin-1", auth.HashEnrollmentToken(rawToken), time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	return rawToken
}

// mustParseTOTPSecret pulls the base32 secret back out of an otpauth:// provisioning URI, the
// inverse of what auth.ProvisioningURI encoded it with, so a test can compute a real code for it.
func mustParseTOTPSecret(t *testing.T, provisioningURI string) []byte {
	t.Helper()
	u, err := url.Parse(provisioningURI)
	if err != nil {
		t.Fatalf("parse provisioning URI: %v", err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(u.Query().Get("secret"))
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	return secret
}

func TestFullInviteEnrollmentFlowOverHTTP(t *testing.T) {
	st := newTestStore(t)
	userID, rawToken := mustCreateInactiveInternalAccount(t, st, "bob@example.com", "Bob", domain.UserRolePentester)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	beginBody, _ := json.Marshal(beginEnrollmentRequest{Token: rawToken})
	req := httptest.NewRequest(http.MethodPost, "/auth/enroll", bytes.NewReader(beginBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/enroll status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var begin beginEnrollmentResponse
	if err := json.NewDecoder(rec.Body).Decode(&begin); err != nil {
		t.Fatalf("decode begin response: %v", err)
	}
	if !begin.RequiresTOTP || begin.PendingToken == "" || begin.ProvisioningURI == "" {
		t.Fatalf("begin = %+v, want requires_totp true with a pending_token and provisioning_uri", begin)
	}

	secret := mustParseTOTPSecret(t, begin.ProvisioningURI)
	code := auth.GenerateTOTP(secret, time.Now())

	confirmBody, _ := json.Marshal(confirmEnrollmentRequest{
		Token: rawToken, PendingToken: begin.PendingToken, Code: code, Password: testPassword,
	})
	req = httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", bytes.NewReader(confirmBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/enroll/confirm status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Error("POST /auth/enroll/confirm did not set a session cookie")
	}
	var confirm confirmEnrollmentResponse
	if err := json.NewDecoder(rec.Body).Decode(&confirm); err != nil {
		t.Fatalf("decode confirm response: %v", err)
	}
	if confirm.Session.DisplayName != "Bob" || len(confirm.RecoveryCodes) == 0 {
		t.Fatalf("confirm = %+v, want display_name Bob with recovery_codes", confirm)
	}

	cred, err := st.GetInternalCredentialByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetInternalCredentialByID: %v", err)
	}
	if !cred.IsActive || !cred.TOTPEnabled {
		t.Errorf("IsActive = %v, TOTPEnabled = %v, want both true after enrollment", cred.IsActive, cred.TOTPEnabled)
	}
}

// TestEnrollThenLoginWithRecoveryCodeOverHTTP is task C-05's own end-to-end proof, the shape the
// task itself names: enroll for real over HTTP (the same steps
// TestFullInviteEnrollmentFlowOverHTTP already takes), take one of the real recovery codes that
// enrollment actually returns, log out, and log back in presenting that code at POST /auth/totp
// instead of a TOTP code -- the full real path, no shortcut through AuthService directly.
func TestEnrollThenLoginWithRecoveryCodeOverHTTP(t *testing.T) {
	st := newTestStore(t)
	_, rawToken := mustCreateInactiveInternalAccount(t, st, "judy@example.com", "Judy", domain.UserRolePentester)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	beginBody, _ := json.Marshal(beginEnrollmentRequest{Token: rawToken})
	req := httptest.NewRequest(http.MethodPost, "/auth/enroll", bytes.NewReader(beginBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/enroll status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var begin beginEnrollmentResponse
	if err := json.NewDecoder(rec.Body).Decode(&begin); err != nil {
		t.Fatalf("decode begin response: %v", err)
	}

	secret := mustParseTOTPSecret(t, begin.ProvisioningURI)
	code := auth.GenerateTOTP(secret, time.Now())
	confirmBody, _ := json.Marshal(confirmEnrollmentRequest{
		Token: rawToken, PendingToken: begin.PendingToken, Code: code, Password: testPassword,
	})
	req = httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", bytes.NewReader(confirmBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/enroll/confirm status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var confirm confirmEnrollmentResponse
	if err := json.NewDecoder(rec.Body).Decode(&confirm); err != nil {
		t.Fatalf("decode confirm response: %v", err)
	}
	if len(confirm.RecoveryCodes) == 0 {
		t.Fatal("enrollment returned no recovery codes to test against")
	}
	recoveryCode := confirm.RecoveryCodes[0]

	loginBody, _ := json.Marshal(loginRequest{Email: "judy@example.com", Password: testPassword})
	req = httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewReader(loginBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var login loginResponse
	if err := json.NewDecoder(rec.Body).Decode(&login); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if !login.TOTPRequired || login.ChallengeID == "" {
		t.Fatalf("login = %+v, want totp_required=true with a challenge_id", login)
	}

	totpBody, _ := json.Marshal(totpRequest{ChallengeID: login.ChallengeID, RecoveryCode: recoveryCode})
	req = httptest.NewRequest(http.MethodPost, "/auth/totp", bytes.NewReader(totpBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/totp with recovery_code status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Error("POST /auth/totp with recovery_code did not set a session cookie")
	}
}

func TestFullPasswordResetEnrollmentFlowOverHTTP(t *testing.T) {
	st := newTestStore(t)
	userID, _ := mustCreateActiveInternalAccount(
		t, st, "carol@example.com", "Carol", domain.UserRolePentester, testPassword,
	)
	credBefore, err := st.GetInternalCredentialByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetInternalCredentialByID (before reset): %v", err)
	}
	originalEncSecret := credBefore.TOTPSecretEnc
	rawToken := mustIssuePasswordResetToken(t, st, userID)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	beginBody, _ := json.Marshal(beginEnrollmentRequest{Token: rawToken})
	req := httptest.NewRequest(http.MethodPost, "/auth/enroll", bytes.NewReader(beginBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/enroll status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var begin beginEnrollmentResponse
	if err := json.NewDecoder(rec.Body).Decode(&begin); err != nil {
		t.Fatalf("decode begin response: %v", err)
	}
	if begin.RequiresTOTP || begin.PendingToken == "" || begin.ProvisioningURI != "" {
		t.Fatalf("begin = %+v, want requires_totp false with a pending_token and no provisioning_uri", begin)
	}

	newPassword := "a different correct horse battery staple"
	confirmBody, _ := json.Marshal(confirmEnrollmentRequest{
		Token: rawToken, PendingToken: begin.PendingToken, Password: newPassword,
	})
	req = httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", bytes.NewReader(confirmBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /auth/enroll/confirm status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Error("POST /auth/enroll/confirm did not set a session cookie")
	}
	var confirm confirmEnrollmentResponse
	if err := json.NewDecoder(rec.Body).Decode(&confirm); err != nil {
		t.Fatalf("decode confirm response: %v", err)
	}
	if confirm.Session.DisplayName != "Carol" || len(confirm.RecoveryCodes) != 0 {
		t.Fatalf("confirm = %+v, want display_name Carol with no recovery_codes", confirm)
	}

	cred, err := st.GetInternalCredentialByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetInternalCredentialByID: %v", err)
	}
	if string(cred.TOTPSecretEnc) != string(originalEncSecret) {
		t.Error("totp_secret_enc changed by a password-only reset, want it left untouched")
	}

	loginResult, err := authSvc.Login(
		context.Background(), "carol@example.com", newPassword, "127.0.0.1", "test", time.Now(),
	)
	if err != nil || !loginResult.TOTPRequired {
		t.Fatalf("Login with new password: result = %+v, err = %v", loginResult, err)
	}
}

func TestBeginEnrollmentRejectsUnknownToken(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	body, _ := json.Marshal(beginEnrollmentRequest{Token: "no-such-token"})
	req := httptest.NewRequest(http.MethodPost, "/auth/enroll", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestConfirmEnrollmentRejectsWrongTOTPCode(t *testing.T) {
	st := newTestStore(t)
	_, rawToken := mustCreateInactiveInternalAccount(t, st, "dave@example.com", "Dave", domain.UserRolePentester)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	requiresTOTP, pendingToken, _, err := authSvc.BeginEnrollment(context.Background(), rawToken, time.Now())
	if err != nil || !requiresTOTP {
		t.Fatalf("BeginEnrollment: requiresTOTP = %v, err = %v", requiresTOTP, err)
	}

	body, _ := json.Marshal(confirmEnrollmentRequest{
		Token: rawToken, PendingToken: pendingToken, Code: "000000", Password: testPassword,
	})
	req := httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestConfirmEnrollmentRejectsMissingPassword(t *testing.T) {
	st := newTestStore(t)
	_, rawToken := mustCreateInactiveInternalAccount(t, st, "erin@example.com", "Erin", domain.UserRolePentester)
	authSvc := newTestAuthService(st)
	mux := newAuthTestMux(t, st, authSvc)

	requiresTOTP, pendingToken, _, err := authSvc.BeginEnrollment(context.Background(), rawToken, time.Now())
	if err != nil || !requiresTOTP {
		t.Fatalf("BeginEnrollment: requiresTOTP = %v, err = %v", requiresTOTP, err)
	}

	body, _ := json.Marshal(confirmEnrollmentRequest{Token: rawToken, PendingToken: pendingToken})
	req := httptest.NewRequest(http.MethodPost, "/auth/enroll/confirm", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Per-account rate limiting of the second factor (task THE-SECOND-FACTOR-IS-LIMITED-PER-ACCOUNT)
// ---------------------------------------------------------------------------------------------

// secondFactorAuditActions reads back the audit trail these tests judge by: the action of every
// denied event recorded against userID, in the order the store returns them. It is what separates
// "refused because the code was wrong" from "refused because the account was locked", since
// CompleteTOTP deliberately returns the same error for both.
func secondFactorAuditActions(t *testing.T, st *store.Store, userID string) []string {
	t.Helper()
	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 200)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	var actions []string
	for _, e := range events {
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

// TestCompleteTOTPLimitIsPerAccountAndSurvivesAFreshChallengeFromAnotherOrigin is the judgement on
// the defect: docs/security.md section 3.2 requires the second factor to be rate limited per
// account, and until this task the only limit on POST /auth/totp was 10 per minute per client IP,
// which an attacker spread across addresses never meets.
//
// The arrangement is the one the attacker actually has, which is why it varies the origin and mints
// a new challenge rather than reusing one. Holding the correct password -- the only way to reach
// this endpoint at all, since challenge_id comes out of Login -- it fails one code from one address,
// logs in again from another address to mine a fresh challenge_id, and presents the *correct* code.
// That attempt has to be refused: the correct password cleared Login's own account counter, and the
// second factor's counter is a different key precisely so it is not cleared with it.
func TestCompleteTOTPLimitIsPerAccountAndSurvivesAFreshChallengeFromAnotherOrigin(t *testing.T) {
	st := newTestStore(t)
	userID, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()
	ctx := context.Background()

	first, err := svc.Login(ctx, "alice@example.com", testPassword, "198.51.100.1", "test", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if _, err := svc.CompleteTOTP(ctx, first.ChallengeID, "000000", "", "198.51.100.1", "test", now); !errors.Is(
		err, ErrInvalidChallenge,
	) {
		t.Fatalf("wrong code: err = %v, want ErrInvalidChallenge", err)
	}

	// A different origin, a fresh challenge, and the right code. The password check in between is
	// the part that used to reset everything an attacker had spent.
	second, err := svc.Login(ctx, "alice@example.com", testPassword, "203.0.113.9", "test", now)
	if err != nil {
		t.Fatalf("second Login from another origin: %v", err)
	}
	code := auth.GenerateTOTP(secret, now)
	if _, err := svc.CompleteTOTP(ctx, second.ChallengeID, code, "", "203.0.113.9", "test", now); !errors.Is(
		err, ErrInvalidChallenge,
	) {
		t.Fatalf("correct code from another origin while the account is locked: err = %v, want ErrInvalidChallenge", err)
	}

	actions := secondFactorAuditActions(t, st, userID)
	if got := countString(actions, "internal.login_totp_locked"); got != 1 {
		t.Fatalf("internal.login_totp_locked events = %d, want 1; denied actions = %v", got, actions)
	}
	if got := countString(actions, "internal.login_totp"); got != 1 {
		t.Fatalf("internal.login_totp events = %d, want 1 (the wrong code); denied actions = %v", got, actions)
	}
}

// TestCompleteTOTPLockoutOfOneAccountLeavesAnotherAlone is the other side of "per account": a key
// that locked everything would pass the test above and fail this one.
func TestCompleteTOTPLockoutOfOneAccountLeavesAnotherAlone(t *testing.T) {
	st := newTestStore(t)
	mustCreateActiveInternalAccount(t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword)
	_, bobSecret := mustCreateActiveInternalAccount(
		t, st, "bob@example.com", "Bob", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	now := time.Now()
	ctx := context.Background()

	alice, err := svc.Login(ctx, "alice@example.com", testPassword, "198.51.100.1", "test", now)
	if err != nil {
		t.Fatalf("Login alice: %v", err)
	}
	if _, err := svc.CompleteTOTP(ctx, alice.ChallengeID, "000000", "", "198.51.100.1", "test", now); !errors.Is(
		err, ErrInvalidChallenge,
	) {
		t.Fatalf("alice wrong code: err = %v, want ErrInvalidChallenge", err)
	}

	bob, err := svc.Login(ctx, "bob@example.com", testPassword, "198.51.100.1", "test", now)
	if err != nil {
		t.Fatalf("Login bob: %v", err)
	}
	result, err := svc.CompleteTOTP(
		ctx, bob.ChallengeID, auth.GenerateTOTP(bobSecret, now), "", "198.51.100.1", "test", now,
	)
	if err != nil {
		t.Fatalf("bob's correct code while alice is locked: %v", err)
	}
	if result.Cookie == nil {
		t.Fatal("bob's correct code while alice is locked: no cookie set")
	}
}

// TestCompleteTOTPRefusalWhileLockedIsByteForByteTheWrongCodeRefusal is the indistinguishability
// contract, measured over the real route rather than on the error value: a caller must not be able
// to tell that it found the account worth attacking. It is also why CompleteTOTP returns
// ErrInvalidChallenge and never ErrLocked, which loginHandler turns into a 429.
func TestCompleteTOTPRefusalWhileLockedIsByteForByteTheWrongCodeRefusal(t *testing.T) {
	st := newTestStore(t)
	userID, _ := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	authSvc := newTestAuthService(st)
	srv := httptest.NewServer(newAuthTestMux(t, st, authSvc))
	t.Cleanup(srv.Close)
	ctx := context.Background()

	post := func(t *testing.T) (int, string) {
		t.Helper()
		login, err := authSvc.Login(ctx, "alice@example.com", testPassword, "127.0.0.1", "test", time.Now())
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		body, _ := json.Marshal(totpRequest{ChallengeID: login.ChallengeID, Code: "000000"})
		resp, err := http.Post(srv.URL+"/auth/totp", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /auth/totp: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		payload, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		return resp.StatusCode, string(payload)
	}

	wrongStatus, wrongBody := post(t)
	lockedStatus, lockedBody := post(t)

	// The second request is the locked path only if the audit says so; ProgressiveDelay(1) is one
	// second and these two requests are microseconds apart, but asserting the mechanism beats
	// assuming the clock.
	actions := secondFactorAuditActions(t, st, userID)
	if got := countString(actions, "internal.login_totp_locked"); got != 1 {
		t.Fatalf("internal.login_totp_locked events = %d, want 1; denied actions = %v", got, actions)
	}
	if wrongStatus != lockedStatus || wrongBody != lockedBody {
		t.Fatalf("locked refusal differs from a wrong code:\n  wrong : %d %s\n  locked: %d %s",
			wrongStatus, wrongBody, lockedStatus, lockedBody)
	}
}

// TestCompleteTOTPSucceedsOnceTheDelayPassesAndTheSuccessClearsTheCount covers both halves of
// criterion 4, and the second half is the one worth explaining. "Clears the count" is not
// observable directly, so it is measured through ProgressiveDelay, which doubles with each failure:
// after a success the next failure must lock for one second (count 1), not two (count 2). The last
// attempt lands 1500ms after that failure, which is inside the two-second window a count that had
// not been cleared would produce and outside the one-second window it should.
func TestCompleteTOTPSucceedsOnceTheDelayPassesAndTheSuccessClearsTheCount(t *testing.T) {
	st := newTestStore(t)
	_, secret := mustCreateActiveInternalAccount(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	ctx := context.Background()
	t0 := time.Now()

	completeAt := func(t *testing.T, code string, at time.Time) error {
		t.Helper()
		login, err := svc.Login(ctx, "alice@example.com", testPassword, "198.51.100.1", "test", at)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		_, err = svc.CompleteTOTP(ctx, login.ChallengeID, code, "", "198.51.100.1", "test", at)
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
	// One more failure, then an attempt inside the window an uncleared count would still hold.
	at3 := at2.Add(time.Second)
	if err := completeAt(t, "000000", at3); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("second wrong code: err = %v, want ErrInvalidChallenge", err)
	}
	at4 := at3.Add(1500 * time.Millisecond)
	if err := completeAt(t, auth.GenerateTOTP(secret, at4), at4); err != nil {
		t.Fatalf("correct code 1500ms after a single failure: %v (the success did not clear the count)", err)
	}
}

// TestCompleteTOTPCountsARecoveryCodeAttemptInTheSameCounter is criterion 5, and it proves the
// ordering decision too. A wrong recovery code locks the account; a correct TOTP code is then
// refused, which is the mixed-path claim. The reverse direction is what the ordering buys: while
// the account is locked, a *valid* recovery code is refused without being consumed, and the same
// code still works once the lock expires. A lock check placed after ConsumeRecoveryCode would burn
// it on an attempt that was never going to be allowed.
func TestCompleteTOTPCountsARecoveryCodeAttemptInTheSameCounter(t *testing.T) {
	st := newTestStore(t)
	userID, secret, recoveryCode := mustCreateActiveInternalAccountWithRecoveryCode(
		t, st, "alice@example.com", "Alice", domain.UserRolePentester, testPassword,
	)
	svc := newTestAuthService(st)
	ctx := context.Background()
	t0 := time.Now()

	completeAt := func(t *testing.T, code, recovery string, at time.Time) error {
		t.Helper()
		login, err := svc.Login(ctx, "alice@example.com", testPassword, "198.51.100.1", "test", at)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		_, err = svc.CompleteTOTP(ctx, login.ChallengeID, code, recovery, "198.51.100.1", "test", at)
		return err
	}

	if err := completeAt(t, "", "NOTAREALCODE-NEVERISSUED", t0); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("wrong recovery code: err = %v, want ErrInvalidChallenge", err)
	}
	if err := completeAt(t, auth.GenerateTOTP(secret, t0), "", t0); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("correct TOTP code after a failed recovery code: err = %v, want ErrInvalidChallenge "+
			"(the two paths share one counter)", err)
	}
	// Still locked, and the real recovery code must survive the refusal.
	if err := completeAt(t, "", recoveryCode, t0); !errors.Is(err, ErrInvalidChallenge) {
		t.Fatalf("valid recovery code while locked: err = %v, want ErrInvalidChallenge", err)
	}

	actions := secondFactorAuditActions(t, st, userID)
	if got := countString(actions, "internal.login_totp_locked"); got != 2 {
		t.Fatalf("internal.login_totp_locked events = %d, want 2; denied actions = %v", got, actions)
	}
	if got := countString(actions, "internal.login_recovery_code"); got != 1 {
		t.Fatalf("internal.login_recovery_code events = %d, want 1; denied actions = %v", got, actions)
	}

	// Past the lock the same code is still redeemable, which is the proof it was never consumed.
	later := t0.Add(5 * time.Second)
	if err := completeAt(t, "", recoveryCode, later); err != nil {
		t.Fatalf("the valid recovery code refused while locked no longer works: %v", err)
	}
}

// TestTOTPRouteStillLimitsPerClientIPAcrossDifferentAccounts is criterion 7. The per-account
// counter is the new defence, not a replacement: the route's own 10-per-minute limiter answers the
// different question of a flood from one address, and a run against eleven distinct accounts never
// touches any account's own counter twice, so the 429 can only come from the per-IP limiter.
//
// Every challenge is minted through AuthService.Login directly rather than over HTTP, because
// POST /auth/login carries a limiter of its own and eleven logins would hit that one instead.
func TestTOTPRouteStillLimitsPerClientIPAcrossDifferentAccounts(t *testing.T) {
	st := newTestStore(t)
	authSvc := newTestAuthService(st)
	srv := httptest.NewServer(newAuthTestMux(t, st, authSvc))
	t.Cleanup(srv.Close)
	ctx := context.Background()

	const attempts = 11
	for i := range attempts {
		email := fmt.Sprintf("user%d@example.com", i)
		mustCreateActiveInternalAccount(t, st, email, fmt.Sprintf("User %d", i), domain.UserRolePentester, testPassword)
		login, err := authSvc.Login(ctx, email, testPassword, "127.0.0.1", "test", time.Now())
		if err != nil {
			t.Fatalf("Login %s: %v", email, err)
		}
		body, _ := json.Marshal(totpRequest{ChallengeID: login.ChallengeID, Code: "000000"})
		resp, err := http.Post(srv.URL+"/auth/totp", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /auth/totp for %s: %v", email, err)
		}
		_ = resp.Body.Close()

		want := http.StatusUnauthorized
		if i == attempts-1 {
			want = http.StatusTooManyRequests
		}
		if resp.StatusCode != want {
			t.Fatalf("attempt %d against %s: status = %d, want %d", i+1, email, resp.StatusCode, want)
		}
	}
}
