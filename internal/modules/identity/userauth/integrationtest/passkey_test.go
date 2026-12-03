package integrationtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"testing"
	"time"

	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	passkeyapp "github.com/dujiao-next/internal/modules/identity/userauth/passkey/application"
	passkeydomain "github.com/dujiao-next/internal/modules/identity/userauth/passkey/domain"
	passkeystore "github.com/dujiao-next/internal/modules/identity/userauth/passkey/infrastructure/gormstore"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const passkeyTestOrigin = "http://localhost:15175"

func newPasskeyTestStore(t *testing.T, db *gorm.DB) *passkeystore.Store {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&passkeydomain.Credential{}, &passkeydomain.Ceremony{}))
	return passkeystore.New(db)
}

func TestPasskeyCeremonyIsBoundExpiringAndConsumedOnce(t *testing.T) {
	ctx := context.Background()
	_, _, _, db := newUser2FATestServices(t)
	store := newPasskeyTestStore(t, db)
	now := time.Now()
	ceremony := &passkeydomain.Ceremony{
		ID: uuid.NewString(), Purpose: "register", SessionKey: "owner-session",
		Session: []byte(`{"challenge":"synthetic"}`), ExpiresAt: now.Add(5 * time.Minute),
	}
	require.NoError(t, store.SaveCeremony(ctx, ceremony, now))
	for _, wrong := range [][2]string{{"login", "owner-session"}, {"register", "foreign-session"}} {
		row, err := store.TakeCeremony(ctx, ceremony.ID, wrong[0], wrong[1], now)
		require.NoError(t, err)
		require.Nil(t, row)
	}
	var wait sync.WaitGroup
	type taken struct {
		row *passkeydomain.Ceremony
		err error
	}
	results := make(chan taken, 8)
	for range cap(results) {
		wait.Go(func() {
			row, err := store.TakeCeremony(ctx, ceremony.ID, ceremony.Purpose, ceremony.SessionKey, now)
			results <- taken{row: row, err: err}
		})
	}
	wait.Wait()
	close(results)
	count := 0
	for result := range results {
		require.NoError(t, result.err)
		if result.row != nil {
			count++
			require.Equal(t, ceremony.Session, result.row.Session)
		}
	}
	require.Equal(t, 1, count)

	ceremony.ID = uuid.NewString()
	require.NoError(t, store.SaveCeremony(ctx, ceremony, now))
	expired, err := store.TakeCeremony(ctx, ceremony.ID, ceremony.Purpose, ceremony.SessionKey, ceremony.ExpiresAt.Add(time.Second))
	require.NoError(t, err)
	require.Nil(t, expired)
}

func TestPasskeyCredentialOwnerUniquenessAndAtomicRotation(t *testing.T) {
	ctx := context.Background()
	_, _, accounts, db := newUser2FATestServices(t)
	store := newPasskeyTestStore(t, db)
	const password = "Synthetic-local-password-2026!"
	alice := createActiveUser(t, accounts, "passkey-alice@example.test", password)
	bob := createActiveUser(t, accounts, "passkey-bob@example.test", password)
	assertVersion := func(uid uint, expected uint64) {
		t.Helper()
		fresh, err := accounts.GetByID(uid)
		require.NoError(t, err)
		require.Equal(t, expected, fresh.TokenVersion)
	}
	now := time.Now()
	key := &passkeydomain.Credential{
		ID: uuid.NewString(), UserID: alice.ID, CredentialID: "synthetic-id", Name: "Local fixture",
		UserHandle: []byte("synthetic-handle"), Record: []byte(`{}`), CreatedAt: now,
	}
	require.NoError(t, store.Create(ctx, key, 0, now, 16))
	assertVersion(alice.ID, 1)
	duplicate := *key
	duplicate.ID = uuid.NewString()
	duplicate.UserID = bob.ID
	require.ErrorIs(t, store.Create(ctx, &duplicate, 0, now, 16), passkeydomain.ErrCredentialChanged)
	require.ErrorIs(t, store.Delete(ctx, bob.ID, 0, key.ID, now), passkeydomain.ErrCredentialChanged)
	_, err := store.Rename(ctx, bob.ID, 0, key.ID, "Wrong owner")
	require.ErrorIs(t, err, passkeydomain.ErrCredentialChanged)
	assertVersion(bob.ID, 0)
	row, err := store.Rename(ctx, alice.ID, 1, key.ID, "Renamed")
	require.NoError(t, err)
	require.Equal(t, "Renamed", row.Name)
	require.NoError(t, store.MarkUsed(ctx, row, []byte(`{"synthetic":1}`), now))
	require.ErrorIs(t, store.MarkUsed(ctx, row, []byte(`{"synthetic":2}`), now), passkeydomain.ErrCredentialChanged)
	require.ErrorIs(t, store.Delete(ctx, alice.ID, 0, key.ID, now), usercontract.ErrAuthStateChanged)
	require.NoError(t, store.Delete(ctx, alice.ID, 1, key.ID, now))
	assertVersion(alice.ID, 2)
	deleted, err := store.Find(ctx, key.CredentialID)
	require.NoError(t, err)
	require.Nil(t, deleted)
}

func TestPasskeyFreshAuthenticationRemainsDistinctFromSessionRotation(t *testing.T) {
	ctx := context.Background()
	auth, _, accounts, db := newUser2FATestServices(t)
	service, err := passkeyapp.New("localhost", passkeyTestOrigin, newPasskeyTestStore(t, db), accounts, auth)
	require.NoError(t, err)
	const password = "Synthetic-local-password-2026!"
	owner := createActiveUser(t, accounts, "passkey-recent@example.test", password)
	login, err := auth.LoginStep1(owner.Email, password, false)
	require.NoError(t, err)
	claims, err := auth.ParseUserJWT(login.Token)
	require.NoError(t, err)
	legacyClaims := *claims
	legacyClaims.AuthenticatedAt = nil
	legacy, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &legacyClaims).SignedString([]byte("user-jwt-test-secret-2fa"))
	require.NoError(t, err)
	_, legacyReauth, err := service.List(ctx, owner.ID, legacy)
	require.NoError(t, err)
	require.True(t, legacyReauth)
	claims.AuthenticatedAt = jwt.NewNumericDate(time.Now().Add(-11 * time.Minute))
	stale, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("user-jwt-test-secret-2fa"))
	require.NoError(t, err)
	_, reauth, err := service.List(ctx, owner.ID, stale)
	require.NoError(t, err)
	require.True(t, reauth)
	rotated, _, err := auth.RevokeOtherSessions(owner.ID, stale)
	require.NoError(t, err)
	_, err = service.BeginRegistration(ctx, owner.ID, rotated, "Local fixture")
	require.ErrorIs(t, err, passkeyapp.ErrRecentAuth)
	login, err = auth.LoginStep1(owner.Email, password, false)
	require.NoError(t, err)
	registration, err := service.BeginRegistration(ctx, owner.ID, login.Token, "Local fixture")
	require.NoError(t, err)
	encoded, err := json.Marshal(registration.PublicKey)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"userVerification":"required"`)
	require.Contains(t, string(encoded), `"residentKey":"required"`)
	tenantToken, err := auth.BindUserTokenTenant(login.Token, 42)
	require.NoError(t, err)
	_, err = service.FinishRegistration(ctx, owner.ID, tenantToken, registration.CeremonyID, []byte(`{}`))
	require.ErrorIs(t, err, passkeyapp.ErrInvalid)
	_, err = service.FinishRegistration(ctx, owner.ID, login.Token, registration.CeremonyID, []byte(`{}`))
	require.ErrorIs(t, err, passkeyapp.ErrInvalid)
	var ceremonies int64
	require.NoError(t, db.Model(&passkeydomain.Ceremony{}).Where("id = ?", registration.CeremonyID).Count(&ceremonies).Error)
	require.Zero(t, ceremonies)
}

func TestPasskeyLoginPreservesTOTPAndConsumesSecondStepOnce(t *testing.T) {
	ctx := context.Background()
	auth, totpService, accounts, db := newUser2FATestServices(t)
	store := newPasskeyTestStore(t, db)
	service, err := passkeyapp.New("localhost", passkeyTestOrigin, store, accounts, auth)
	require.NoError(t, err)
	const password = "Synthetic-local-password-2026!"
	owner := createActiveUser(t, accounts, "passkey-mfa@example.test", password)
	passwordLogin, err := auth.LoginStep1(owner.Email, password, false)
	require.NoError(t, err)
	setup, err := totpService.Setup(owner.ID)
	require.NoError(t, err)
	now := time.Now()
	code, err := totp.GenerateCode(setup.Secret, now)
	require.NoError(t, err)
	_, err = totpService.Enable(owner.ID, code)
	require.NoError(t, err)
	setupSession, _, err := auth.RefreshAfterTOTPSetup(owner.ID, passwordLogin.Token)
	require.NoError(t, err)
	_, reauth, err := service.List(ctx, owner.ID, setupSession)
	require.NoError(t, err)
	require.True(t, reauth, "TOTP setup cannot reauthenticate an existing session")
	owner, err = accounts.GetByID(owner.ID)
	require.NoError(t, err)
	login, err := auth.CompletePasskeyLogin(owner.ID, owner.TokenVersion, false, false)
	require.NoError(t, err)
	require.True(t, login.RequiresTOTP)
	require.Empty(t, login.Token)
	claims, err := auth.ParseUserChallengeToken(login.ChallengeToken)
	require.NoError(t, err)
	require.NotNil(t, claims.PasskeyVersion)
	require.Equal(t, owner.TokenVersion, *claims.PasskeyVersion)
	originKey := sha256.Sum256([]byte(passkeyTestOrigin))
	require.NoError(t, store.SaveCeremony(ctx, &passkeydomain.Ceremony{
		ID: login.ChallengeJTI, Purpose: "mfa", SessionKey: hex.EncodeToString(originKey[:]),
		Session: []byte{1}, ExpiresAt: login.ChallengeExpiresAt,
	}, now))
	require.NoError(t, totpService.VerifyChallengeCode(owner.ID, code))
	signed, err := service.CompleteMFA(ctx, login.ChallengeJTI, owner.ID, owner.TokenVersion, false)
	require.NoError(t, err)
	require.NotEmpty(t, signed.Token)
	_, err = service.CompleteMFA(ctx, login.ChallengeJTI, owner.ID, owner.TokenVersion, false)
	require.ErrorIs(t, err, passkeyapp.ErrInvalid)
}
