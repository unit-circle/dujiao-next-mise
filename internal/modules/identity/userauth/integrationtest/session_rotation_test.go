package integrationtest

import (
	"errors"
	"testing"

	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
)

func TestRevokeOtherSessionsRetainsCurrentExpiryAndTenant(t *testing.T) {
	auth, _, accounts, _ := newUser2FATestServices(t)
	const original = "Original-test-1234!"
	const changed = "Changed-test-2026!"
	user := createActiveUser(t, accounts, "sessions@example.test", original)
	login, err := auth.LoginStep1(user.Email, original, false)
	if err != nil {
		t.Fatal(err)
	}
	currentToken, err := auth.BindUserTokenTenant(login.Token, 42)
	if err != nil {
		t.Fatal(err)
	}
	initialClaims, err := auth.ParseUserJWT(currentToken)
	if err != nil {
		t.Fatal(err)
	}

	replacement, expiresAt, err := auth.RevokeOtherSessions(user.ID, currentToken)
	if err != nil || replacement == "" || replacement == currentToken || !expiresAt.Equal(initialClaims.ExpiresAt.Time) {
		t.Fatalf("could not rotate current session: %v", err)
	}
	claims, err := auth.ParseUserJWT(replacement)
	if err != nil || claims.UserID != user.ID || claims.ResellerID != 42 ||
		claims.TokenVersion != initialClaims.TokenVersion+1 || !claims.ExpiresAt.Equal(initialClaims.ExpiresAt.Time) {
		t.Fatal("replacement changed tenant, identity or expiry")
	}
	if _, _, err := auth.RevokeOtherSessions(user.ID, currentToken); !errors.Is(err, usercontract.ErrAuthStateChanged) {
		t.Fatalf("revoked session could rotate again: %v", err)
	}

	if err := auth.ChangePassword(user.ID, original, changed); err != nil {
		t.Fatal(err)
	}
	if _, _, err := auth.RevokeOtherSessions(user.ID, replacement); !errors.Is(err, usercontract.ErrAuthStateChanged) {
		t.Fatalf("replacement remained valid after a password change: %v", err)
	}
	if _, err := auth.LoginStep1(user.Email, original, false); err == nil {
		t.Fatal("old password still accepted")
	}
	afterChange, err := auth.LoginStep1(user.Email, changed, false)
	if err != nil {
		t.Fatal(err)
	}
	freshClaims, err := auth.ParseUserJWT(afterChange.Token)
	if err != nil || freshClaims.TokenVersion != claims.TokenVersion+1 {
		t.Fatal("new password login did not use current token version")
	}
}
