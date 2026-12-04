package passkeyapp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/identity/jwttoken"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	userauthapp "github.com/dujiao-next/internal/modules/identity/userauth/application"
	passkeydomain "github.com/dujiao-next/internal/modules/identity/userauth/passkey/domain"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
)

const (
	ceremonyTTL     = 5 * time.Minute
	recentAuthTTL   = 10 * time.Minute
	credentialLimit = 16
	maxCredentialID = 1023
	registerPurpose = "register"
	loginPurpose    = "login"
	mfaPurpose      = "mfa"
)

var (
	ErrInvalid     = errors.New("passkey verification failed")
	ErrRecentAuth  = errors.New("passkey requires recent authentication")
	ErrInvalidName = errors.New("invalid passkey name")
	ErrTooMany     = errors.New("passkey per-account limit reached")
)

type Store interface {
	List(context.Context, uint) ([]passkeydomain.Credential, error)
	Find(context.Context, string) (*passkeydomain.Credential, error)
	SaveCeremony(context.Context, *passkeydomain.Ceremony, time.Time) error
	TakeCeremony(context.Context, string, string, string, time.Time) (*passkeydomain.Ceremony, error)
	Create(context.Context, *passkeydomain.Credential, uint64, time.Time, int) error
	Rename(context.Context, uint, uint64, string, string) (*passkeydomain.Credential, error)
	Delete(context.Context, uint, uint64, string, time.Time) error
	MarkUsed(context.Context, *passkeydomain.Credential, []byte, time.Time) error
}

type Users interface {
	GetByID(uint) (*userdomain.User, error)
}

type Service struct {
	verifier *webauthn.WebAuthn
	store    Store
	users    Users
	auth     *userauthapp.Service
	origin   string
}

func New(rpID, origin string, store Store, users Users, auth *userauthapp.Service) (*Service, error) {
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: ceremonyTTL, TimeoutUVD: ceremonyTTL}
	verifier, err := webauthn.New(&webauthn.Config{
		RPID: rpID, RPDisplayName: rpID, RPOrigins: []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired},
		AttestationPreference:  protocol.PreferNoAttestation,
		Timeouts:               webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
	if err != nil {
		return nil, err
	}
	return &Service{verifier: verifier, store: store, users: users, auth: auth, origin: origin}, nil
}

type Options struct {
	CeremonyID string `json:"ceremony_id"`
	PublicKey  any    `json:"public_key"`
}

type Item struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

type Mutation struct {
	Item      *Item     `json:"item,omitempty"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) List(ctx context.Context, uid uint, token string) ([]Item, bool, error) {
	_, _, recent, err := s.session(uid, token, time.Now())
	if err != nil {
		return nil, false, err
	}
	rows, err := s.store.List(ctx, uid)
	if err != nil {
		return nil, false, err
	}
	items := make([]Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, itemFromRow(&row))
	}
	return items, !recent, nil
}

func (s *Service) BeginRegistration(ctx context.Context, uid uint, token, name string) (*Options, error) {
	now := time.Now()
	account, _, recent, err := s.session(uid, token, now)
	if err != nil {
		return nil, err
	}
	if !recent {
		return nil, ErrRecentAuth
	}
	name, err = validateName(name)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.List(ctx, uid)
	if err != nil {
		return nil, err
	}
	if len(rows) >= credentialLimit {
		return nil, ErrTooMany
	}
	handle := make([]byte, 32)
	if len(rows) > 0 {
		handle = rows[0].UserHandle
	} else if _, err := rand.Read(handle); err != nil {
		return nil, err
	}
	user, err := newUser(account, handle, rows)
	if err != nil {
		return nil, err
	}
	options, state, err := s.verifier.BeginRegistration(user,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithExclusions(webauthn.Credentials(user.credentials).CredentialDescriptors()),
		webauthn.WithExtensions(webauthn.WithExtensionCredProps()),
	)
	if err != nil {
		return nil, err
	}
	return s.save(ctx, passkeydomain.Ceremony{Purpose: registerPurpose, SessionKey: sessionKey(token), UserHandle: handle, Name: name}, state, options.Response, now)
}

func (s *Service) FinishRegistration(ctx context.Context, uid uint, token, id string, payload []byte) (*Mutation, error) {
	now := time.Now()
	account, _, recent, err := s.session(uid, token, now)
	if err != nil {
		return nil, err
	}
	if !recent {
		return nil, ErrRecentAuth
	}
	ceremony, state, err := s.take(ctx, id, registerPurpose, sessionKey(token), now)
	if err != nil {
		return nil, err
	}
	user, err := newUser(account, ceremony.UserHandle, nil)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(payload)
	if err != nil {
		return nil, ErrInvalid
	}
	credential, err := s.verifier.CreateCredential(user, *state, parsed)
	if err != nil || len(credential.ID) == 0 || len(credential.ID) > maxCredentialID {
		return nil, ErrInvalid
	}
	if credential.Extensions.RK != nil && !*credential.Extensions.RK {
		return nil, ErrInvalid
	}
	encoded, err := json.Marshal(credential)
	if err != nil {
		return nil, err
	}
	row := &passkeydomain.Credential{ID: uuid.NewString(), UserID: uid, CredentialID: encodeID(credential.ID), UserHandle: ceremony.UserHandle, Record: encoded, Name: ceremony.Name, CreatedAt: now}
	newToken, expiry, version, err := s.auth.ReplacementUserSession(uid, token, now)
	if err != nil {
		return nil, err
	}
	if err = s.store.Create(ctx, row, version, now, credentialLimit); err != nil {
		return nil, err
	}
	if err = s.auth.CommitReplacementUserSession(ctx, token, newToken); err != nil {
		return nil, err
	}
	item := itemFromRow(row)
	return &Mutation{Item: &item, Token: newToken, ExpiresAt: expiry}, nil
}

func (s *Service) BeginLogin(ctx context.Context, rememberMe bool) (*Options, error) {
	options, state, err := s.verifier.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, err
	}
	return s.save(ctx, passkeydomain.Ceremony{Purpose: loginPurpose, SessionKey: sessionKey(s.origin), RememberMe: rememberMe}, state, options.Response, time.Now())
}

func (s *Service) FinishLogin(ctx context.Context, id string, payload []byte) (*userauthapp.UserLoginResult, error) {
	now := time.Now()
	ceremony, state, err := s.take(ctx, id, loginPurpose, sessionKey(s.origin), now)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(payload)
	if err != nil {
		return nil, ErrInvalid
	}
	var row *passkeydomain.Credential
	var owner *userdomain.User
	lookup := func(rawID, handle []byte) (webauthn.User, error) {
		if len(rawID) == 0 || len(rawID) > maxCredentialID {
			return nil, ErrInvalid
		}
		row, err = s.store.Find(ctx, encodeID(rawID))
		if err != nil || row == nil || !bytes.Equal(row.UserHandle, handle) {
			return nil, ErrInvalid
		}
		owner, err = s.users.GetByID(row.UserID)
		if err != nil || !active(owner) {
			return nil, ErrInvalid
		}
		return newUser(owner, row.UserHandle, []passkeydomain.Credential{*row})
	}
	_, credential, err := s.verifier.ValidatePasskeyLogin(lookup, *state, parsed)
	if err != nil || credential.Authenticator.CloneWarning {
		return nil, ErrInvalid
	}
	encoded, err := json.Marshal(credential)
	if err != nil {
		return nil, err
	}
	if err = s.store.MarkUsed(ctx, row, encoded, now); err != nil {
		return nil, err
	}
	result, err := s.auth.CompletePasskeyLogin(owner.ID, owner.TokenVersion, ceremony.RememberMe, false)
	if err != nil || !result.RequiresTOTP {
		return result, err
	}
	err = s.store.SaveCeremony(ctx, &passkeydomain.Ceremony{
		ID: result.ChallengeJTI, Purpose: mfaPurpose, SessionKey: sessionKey(s.origin),
		Session: []byte{1}, ExpiresAt: result.ChallengeExpiresAt,
	}, now)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// CompleteMFA consumes the passkey's second-step state once the ordinary TOTP
// verifier succeeds, then checks the account version again before signing.
func (s *Service) CompleteMFA(ctx context.Context, jti string, uid uint, version uint64, rememberMe bool) (*userauthapp.UserLoginResult, error) {
	row, err := s.store.TakeCeremony(ctx, jti, mfaPurpose, sessionKey(s.origin), time.Now())
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrInvalid
	}
	return s.auth.CompletePasskeyLogin(uid, version, rememberMe, true)
}

func (s *Service) Rename(ctx context.Context, uid uint, token, id, name string) (*Item, error) {
	_, claims, recent, err := s.session(uid, token, time.Now())
	if err != nil {
		return nil, err
	}
	if !recent {
		return nil, ErrRecentAuth
	}
	if !validID(id) {
		return nil, ErrInvalid
	}
	name, err = validateName(name)
	if err != nil {
		return nil, err
	}
	row, err := s.store.Rename(ctx, uid, claims.TokenVersion, id, name)
	if err != nil {
		return nil, err
	}
	item := itemFromRow(row)
	return &item, nil
}

func (s *Service) Delete(ctx context.Context, uid uint, token, id string) (*Mutation, error) {
	now := time.Now()
	_, _, recent, err := s.session(uid, token, now)
	if err != nil {
		return nil, err
	}
	if !recent {
		return nil, ErrRecentAuth
	}
	if !validID(id) {
		return nil, ErrInvalid
	}
	newToken, expiry, version, err := s.auth.ReplacementUserSession(uid, token, now)
	if err != nil {
		return nil, err
	}
	if err = s.store.Delete(ctx, uid, version, id, now); err != nil {
		return nil, err
	}
	if err = s.auth.CommitReplacementUserSession(ctx, token, newToken); err != nil {
		return nil, err
	}
	return &Mutation{Token: newToken, ExpiresAt: expiry}, nil
}

func (s *Service) session(uid uint, token string, now time.Time) (*userdomain.User, *userauthapp.UserJWTClaims, bool, error) {
	if err := s.auth.AuthorizeUserSession(context.Background(), token, "", ""); err != nil {
		return nil, nil, false, ErrInvalid
	}
	claims, err := s.auth.ParseUserJWT(token)
	if err != nil || claims.UserID != uid || claims.ResellerID != 0 || !jwttoken.IsAccessType(claims.Typ) {
		return nil, nil, false, ErrInvalid
	}
	account, err := s.users.GetByID(uid)
	if err != nil {
		return nil, nil, false, err
	}
	if !active(account) || account.TokenVersion != claims.TokenVersion {
		return nil, nil, false, ErrInvalid
	}
	recent := claims.AuthenticatedAt != nil && !claims.AuthenticatedAt.After(now) && now.Sub(claims.AuthenticatedAt.Time) <= recentAuthTTL &&
		(account.TOTPEnabledAt == nil || claims.VerifiedMFA && claims.AuthenticatedAt.Unix() >= account.TOTPEnabledAt.Unix())
	return account, claims, recent, nil
}

func (s *Service) save(ctx context.Context, row passkeydomain.Ceremony, state *webauthn.SessionData, options any, now time.Time) (*Options, error) {
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	row.ID = uuid.NewString()
	row.Session = encoded
	row.ExpiresAt = now.Add(ceremonyTTL)
	if err = s.store.SaveCeremony(ctx, &row, now); err != nil {
		return nil, err
	}
	return &Options{CeremonyID: row.ID, PublicKey: options}, nil
}

func (s *Service) take(ctx context.Context, id, purpose, binding string, now time.Time) (*passkeydomain.Ceremony, *webauthn.SessionData, error) {
	if !validID(id) {
		return nil, nil, ErrInvalid
	}
	row, err := s.store.TakeCeremony(ctx, id, purpose, binding, now)
	if err != nil {
		return nil, nil, err
	}
	if row == nil {
		return nil, nil, ErrInvalid
	}
	var state webauthn.SessionData
	if err = json.Unmarshal(row.Session, &state); err != nil {
		return nil, nil, err
	}
	return row, &state, nil
}

type webUser struct {
	handle      []byte
	account     *userdomain.User
	credentials []webauthn.Credential
}

func (u webUser) WebAuthnID() []byte   { return u.handle }
func (u webUser) WebAuthnName() string { return u.account.Email }
func (u webUser) WebAuthnDisplayName() string {
	if u.account.DisplayName != "" {
		return u.account.DisplayName
	}
	return u.account.Email
}
func (u webUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func newUser(account *userdomain.User, handle []byte, rows []passkeydomain.Credential) (webUser, error) {
	user := webUser{account: account, handle: handle}
	for _, row := range rows {
		var credential webauthn.Credential
		if err := json.Unmarshal(row.Record, &credential); err != nil {
			return webUser{}, err
		}
		user.credentials = append(user.credentials, credential)
	}
	return user, nil
}

func itemFromRow(row *passkeydomain.Credential) Item {
	return Item{ID: row.ID, Name: row.Name, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}
}

func active(user *userdomain.User) bool {
	return user != nil && strings.EqualFold(strings.TrimSpace(user.Status), constants.UserStatusActive)
}

func sessionKey(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func encodeID(id []byte) string { return base64.RawURLEncoding.EncodeToString(id) }

func validID(id string) bool {
	_, err := uuid.Parse(id)
	return len(id) == 36 && err == nil
}

func validateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 60 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", ErrInvalidName
	}
	return name, nil
}
