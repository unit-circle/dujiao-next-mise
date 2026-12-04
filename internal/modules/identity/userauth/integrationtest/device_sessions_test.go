package integrationtest

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/httpserver/middleware"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	userauthapp "github.com/dujiao-next/internal/modules/identity/userauth/application"
	passkeyapp "github.com/dujiao-next/internal/modules/identity/userauth/passkey/application"
	passkeydomain "github.com/dujiao-next/internal/modules/identity/userauth/passkey/domain"
	sessioncontract "github.com/dujiao-next/internal/modules/identity/userauth/session/contract"
	sessiondomain "github.com/dujiao-next/internal/modules/identity/userauth/session/domain"
	sessionstore "github.com/dujiao-next/internal/modules/identity/userauth/session/infrastructure/gormstore"
	sessionhttp "github.com/dujiao-next/internal/modules/identity/userauth/session/transport/http"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const devicePassword = "Device-session-test-1234!"

func enableDeviceSessions(t *testing.T, auth *userauthapp.Service, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&sessiondomain.Session{}, &sessiondomain.LegacyGate{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	auth.SetSessionStore(sessionstore.New(db))
}
func deviceLogin(t *testing.T, auth *userauthapp.Service, user *userdomain.User, tenant uint) string {
	t.Helper()
	result, err := auth.LoginStep1(user.Email, devicePassword, false)
	require.NoError(t, err)
	token, err := auth.BindUserTokenTenant(result.Token, tenant)
	require.NoError(t, err)
	return token
}
func sessionHTTP(t *testing.T, auth *userauthapp.Service, accounts usercontract.Store, tenant uint, token, method, path string) map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if tenant != 0 {
			c.Request = c.Request.WithContext(reseller.WithTenantContext(c.Request.Context(), reseller.ResellerTenantContext("tenant.example.test", tenant, 0, "")))
		}
		c.Next()
	})
	group := router.Group("", middleware.UserJWTAuthMiddleware("user-jwt-test-secret-2fa", accounts, auth))
	sessionhttp.RegisterUserSessionRoutes(group, sessionhttp.NewUserSessionsHandler(auth))
	request := httptest.NewRequest(method, path, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/120.0")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body
}
func requireDeviceAllowed(t *testing.T, auth *userauthapp.Service, token string, want bool) {
	t.Helper()
	err := auth.AuthorizeUserSession(context.Background(), token, "192.0.2.1", "Synthetic test device")
	if want {
		require.NoError(t, err)
	} else {
		require.Error(t, err)
	}
}

func TestDeviceSessionHTTPRevokeLogoutAndTenantIsolation(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	enableDeviceSessions(t, auth, db)
	owner := createActiveUser(t, accounts, "device-owner@example.test", devicePassword)
	a := deviceLogin(t, auth, owner, 0)
	b := deviceLogin(t, auth, owner, 0)
	tenant := deviceLogin(t, auth, owner, 42)
	claimsB, err := auth.ParseUserJWT(b)
	require.NoError(t, err)
	claimsTenant, err := auth.ParseUserJWT(tenant)
	require.NoError(t, err)
	listed := sessionHTTP(t, auth, accounts, 0, a, "GET", "/me/sessions")
	require.Equal(t, float64(0), listed["status_code"])
	items := listed["data"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)
	current := 0
	for _, item := range items {
		row := item.(map[string]any)
		require.NotContains(t, row, "token_hash")
		require.NotContains(t, row, "user_id")
		if row["current"] == true {
			current++
			require.Equal(t, "Chrome / Windows", row["device_label"])
			require.Equal(t, "password", row["auth_method"])
		}
	}
	require.Equal(t, 1, current)
	foreign := sessionHTTP(t, auth, accounts, 0, a, "DELETE", "/me/sessions/"+claimsTenant.SessionID)
	require.NotEqual(t, float64(0), foreign["status_code"])
	wrongHost := sessionHTTP(t, auth, accounts, 42, a, "GET", "/me/sessions")
	require.Equal(t, float64(401), wrongHost["status_code"])
	revoked := sessionHTTP(t, auth, accounts, 0, a, "DELETE", "/me/sessions/"+claimsB.SessionID)
	require.Equal(t, float64(0), revoked["status_code"])
	require.Equal(t, false, revoked["data"].(map[string]any)["current"])
	requireDeviceAllowed(t, auth, a, true)
	requireDeviceAllowed(t, auth, b, false)
	requireDeviceAllowed(t, auth, tenant, true)
	require.Equal(t, float64(401), sessionHTTP(t, auth, accounts, 0, b, "GET", "/me/sessions")["status_code"])
	loggedOut := sessionHTTP(t, auth, accounts, 0, a, "POST", "/auth/logout")
	require.Equal(t, float64(0), loggedOut["status_code"])
	requireDeviceAllowed(t, auth, a, false)
	requireDeviceAllowed(t, auth, tenant, true)
}

func TestDeviceSessionRevokeOthersRotatesOnlyCurrentTenantAndKeepsAuthenticationAge(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	enableDeviceSessions(t, auth, db)
	owner := createActiveUser(t, accounts, "device-other@example.test", devicePassword)
	a := deviceLogin(t, auth, owner, 42)
	b := deviceLogin(t, auth, owner, 42)
	main := deviceLogin(t, auth, owner, 0)
	before, err := auth.ParseUserJWT(a)
	require.NoError(t, err)
	replacement, expiry, err := auth.RevokeOtherSessions(owner.ID, a)
	require.NoError(t, err)
	after, err := auth.ParseUserJWT(replacement)
	require.NoError(t, err)
	require.Equal(t, before.SessionID, after.SessionID)
	require.Equal(t, before.TokenVersion, after.TokenVersion)
	require.Equal(t, before.ResellerID, after.ResellerID)
	require.True(t, expiry.Equal(before.ExpiresAt.Time))
	require.True(t, before.AuthenticatedAt.Equal(after.AuthenticatedAt.Time))
	require.NotEqual(t, before.ID, after.ID)
	requireDeviceAllowed(t, auth, a, false)
	requireDeviceAllowed(t, auth, b, false)
	requireDeviceAllowed(t, auth, replacement, true)
	requireDeviceAllowed(t, auth, main, true)
	_, _, err = auth.RevokeOtherSessions(owner.ID, a)
	require.Error(t, err)
	all := sessionHTTP(t, auth, accounts, 42, replacement, "POST", "/me/sessions/revoke-all")
	require.Equal(t, float64(0), all["status_code"])
	requireDeviceAllowed(t, auth, replacement, false)
	requireDeviceAllowed(t, auth, main, true)
	requireDeviceAllowed(t, auth, deviceLogin(t, auth, owner, 42), true)
}

func TestDeviceSessionLegacyCannotResurrectAfterRevokeOrAll(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	owner := createActiveUser(t, accounts, "device-legacy@example.test", devicePassword)
	a := deviceLogin(t, auth, owner, 0)
	unseen := deviceLogin(t, auth, owner, 0)
	tenant := deviceLogin(t, auth, owner, 42)
	enableDeviceSessions(t, auth, db)
	requireDeviceAllowed(t, auth, a, true)
	_, err := auth.RevokeUserSession(context.Background(), owner.ID, a, "", false)
	require.NoError(t, err)
	for range 3 {
		requireDeviceAllowed(t, auth, a, false)
	}
	fresh := deviceLogin(t, auth, owner, 0)
	_, err = auth.RevokeUserSession(context.Background(), owner.ID, fresh, "", true)
	require.NoError(t, err)
	for range 3 {
		requireDeviceAllowed(t, auth, unseen, false)
	}
	requireDeviceAllowed(t, auth, tenant, true)
	requireDeviceAllowed(t, auth, deviceLogin(t, auth, owner, 0), true)
	var tombstone sessiondomain.Session
	require.NoError(t, db.Where("id LIKE ? AND reseller_id = 0", "legacy-%").First(&tombstone).Error)
	require.NotNil(t, tombstone.RevokedAt)
}

func TestDeviceSessionConcurrentLegacyMigrationAndAllRevocation(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	owner := createActiveUser(t, accounts, "device-race@example.test", devicePassword)
	legacy := deviceLogin(t, auth, owner, 0)
	enableDeviceSessions(t, auth, db)
	current := deviceLogin(t, auth, owner, 0)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 12 {
		wg.Go(func() { <-start; _ = auth.AuthorizeUserSession(context.Background(), legacy, "", "") })
	}
	wg.Go(func() {
		<-start
		_, err := auth.RevokeUserSession(context.Background(), owner.ID, current, "", true)
		require.NoError(t, err)
	})
	close(start)
	wg.Wait()
	requireDeviceAllowed(t, auth, legacy, false)
	requireDeviceAllowed(t, auth, current, false)
}

func TestDeviceSessionPasswordAndPasskeySecurityRotations(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	enableDeviceSessions(t, auth, db)
	owner := createActiveUser(t, accounts, "device-security@example.test", devicePassword)
	a := deviceLogin(t, auth, owner, 0)
	b := deviceLogin(t, auth, owner, 0)
	store := newPasskeyTestStore(t, db)
	ctx := context.Background()
	now := time.Now()
	prepared, expiry, version, err := auth.ReplacementUserSession(owner.ID, a, now)
	require.NoError(t, err)
	key := &passkeydomain.Credential{ID: uuid.NewString(), UserID: owner.ID, CredentialID: "device-test-key", Name: "Fixture", UserHandle: []byte("fixture"), Record: []byte(`{}`), CreatedAt: now}
	require.NoError(t, store.Create(ctx, key, version, now, 16))
	requireDeviceAllowed(t, auth, prepared, false) // Not usable until server rotation commits.
	require.NoError(t, auth.CommitReplacementUserSession(ctx, a, prepared))
	requireDeviceAllowed(t, auth, a, false)
	requireDeviceAllowed(t, auth, b, false)
	requireDeviceAllowed(t, auth, prepared, true)
	claims, err := auth.ParseUserJWT(prepared)
	require.NoError(t, err)
	require.True(t, claims.ExpiresAt.Time.Equal(expiry))
	service, err := passkeyapp.New("localhost", passkeyTestOrigin, store, accounts, auth)
	require.NoError(t, err)
	deleted, err := service.Delete(ctx, owner.ID, prepared, key.ID)
	require.NoError(t, err)
	requireDeviceAllowed(t, auth, prepared, false)
	requireDeviceAllowed(t, auth, deleted.Token, true)
	require.NoError(t, auth.ChangePassword(owner.ID, devicePassword, "Changed-device-password-9876!"))
	requireDeviceAllowed(t, auth, deleted.Token, false)
	_, _, err = auth.RevokeOtherSessions(owner.ID, deleted.Token)
	require.Error(t, err)
}

func TestDeviceSessionUnknownSIDAndRevokedRotationFailClosed(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	enableDeviceSessions(t, auth, db)
	owner := createActiveUser(t, accounts, "device-forgery@example.test", devicePassword)
	token := deviceLogin(t, auth, owner, 0)
	claims, err := auth.ParseUserJWT(token)
	require.NoError(t, err)
	claims.SessionID = uuid.NewString()
	unknown, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("user-jwt-test-secret-2fa"))
	require.NoError(t, err)
	requireDeviceAllowed(t, auth, unknown, false)
	replacement, _, version, err := auth.ReplacementUserSession(owner.ID, token, time.Now())
	require.NoError(t, err)
	_, err = auth.RevokeUserSession(context.Background(), owner.ID, token, "", false)
	require.NoError(t, err)
	require.NoError(t, accounts.RotateSessionVersion(owner.ID, version, time.Now()))
	require.Error(t, auth.CommitReplacementUserSession(context.Background(), token, replacement))
	requireDeviceAllowed(t, auth, replacement, false)
}

func TestDeviceSessionMethodsAndSensitiveAuthentication(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	enableDeviceSessions(t, auth, db)
	owner := createActiveUser(t, accounts, "device-methods@example.test", devicePassword)
	password := deviceLogin(t, auth, owner, 0)
	require.ErrorIs(t, auth.RequireRecentSensitiveSession(context.Background(), owner.ID, 0, password), sessioncontract.ErrRecentAuthentication)
	passkey, err := auth.CompletePasskeyLogin(owner.ID, owner.TokenVersion, false, false)
	require.NoError(t, err)
	require.NoError(t, auth.RequireRecentSensitiveSession(context.Background(), owner.ID, 0, passkey.Token))
	require.Error(t, auth.RequireRecentSensitiveSession(context.Background(), owner.ID, 42, passkey.Token))
	for _, source := range []string{"web", "google", "telegram"} {
		login, err := auth.CompleteLoginAfter2FAForSource(owner.ID, false, source)
		require.NoError(t, err)
		items, err := auth.ListUserSessions(context.Background(), owner.ID, login.Token)
		require.NoError(t, err)
		expected := source + "+totp"
		if source == "web" {
			expected = "password+totp"
		}
		found := false
		for _, item := range items {
			if item.Current {
				found = true
				require.Equal(t, expected, item.AuthMethod)
			}
		}
		require.True(t, found)
	}
}

func TestDeviceSessionMigrationAndRotationNeverRefreshRecentAuthentication(t *testing.T) {
	auth, _, accounts, db := newUser2FATestServices(t)
	owner := createActiveUser(t, accounts, "device-recent@example.test", devicePassword)
	original := deviceLogin(t, auth, owner, 0)
	claims, err := auth.ParseUserJWT(original)
	require.NoError(t, err)
	claims.AuthMethod = "passkey"
	claims.AuthenticatedAt = jwt.NewNumericDate(time.Now().Add(-11 * time.Minute))
	stale, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("user-jwt-test-secret-2fa"))
	require.NoError(t, err)
	claims.AuthenticatedAt = nil
	claims.ID = uuid.NewString()
	legacy, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("user-jwt-test-secret-2fa"))
	require.NoError(t, err)
	enableDeviceSessions(t, auth, db)
	service, err := passkeyapp.New("localhost", passkeyTestOrigin, newPasskeyTestStore(t, db), accounts, auth)
	require.NoError(t, err)
	for _, token := range []string{legacy, stale} {
		requireDeviceAllowed(t, auth, token, true)
		_, err = service.BeginRegistration(context.Background(), owner.ID, token, "Fixture")
		require.ErrorIs(t, err, passkeyapp.ErrRecentAuth)
		require.ErrorIs(t, auth.RequireRecentSensitiveSession(context.Background(), owner.ID, 0, token), sessioncontract.ErrRecentAuthentication)
	}
	rotated, _, err := auth.RevokeOtherSessions(owner.ID, stale)
	require.NoError(t, err)
	_, err = service.BeginRegistration(context.Background(), owner.ID, rotated, "Fixture")
	require.ErrorIs(t, err, passkeyapp.ErrRecentAuth)
	require.ErrorIs(t, auth.RequireRecentSensitiveSession(context.Background(), owner.ID, 0, rotated), sessioncontract.ErrRecentAuthentication)
	requireDeviceAllowed(t, auth, legacy, false)
	requireDeviceAllowed(t, auth, stale, false)
}

func TestDeviceSessionTOTPSetupCommitsCurrentSessionButRequiresFreshMFA(t *testing.T) {
	auth, otp, accounts, db := newUser2FATestServices(t)
	enableDeviceSessions(t, auth, db)
	owner := createActiveUser(t, accounts, "device-totp@example.test", devicePassword)
	a := deviceLogin(t, auth, owner, 0)
	b := deviceLogin(t, auth, owner, 0)
	before, err := auth.ParseUserJWT(a)
	require.NoError(t, err)
	setup, err := otp.Setup(owner.ID)
	require.NoError(t, err)
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	require.NoError(t, err)
	_, err = otp.Enable(owner.ID, code)
	require.NoError(t, err)
	replacement, expiry, err := auth.RefreshAfterTOTPSetup(owner.ID, a)
	require.NoError(t, err)
	require.True(t, expiry.Equal(before.ExpiresAt.Time))
	requireDeviceAllowed(t, auth, a, false)
	requireDeviceAllowed(t, auth, b, false)
	requireDeviceAllowed(t, auth, replacement, true)
	require.ErrorIs(t, auth.RequireRecentSensitiveSession(context.Background(), owner.ID, 0, replacement), sessioncontract.ErrRecentAuthentication)
	fresh, err := auth.CompleteLoginAfter2FA(owner.ID, false)
	require.NoError(t, err)
	require.NoError(t, auth.RequireRecentSensitiveSession(context.Background(), owner.ID, 0, fresh.Token))
}
