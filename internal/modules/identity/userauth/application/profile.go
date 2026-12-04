package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/identity/jwttoken"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	sessioncontract "github.com/dujiao-next/internal/modules/identity/userauth/session/contract"
	sessiondomain "github.com/dujiao-next/internal/modules/identity/userauth/session/domain"
	"github.com/dujiao-next/internal/shared/passwordpolicy"

	"github.com/dujiao-next/internal/cache"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/telegramidentity"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// ResetPassword 重置密码
func (s *Service) ResetPassword(email, code, newPassword string) error {
	normalized, err := normalizeEmail(email)
	if err != nil {
		return err
	}
	if err := passwordpolicy.Validate(s.cfg.Security.PasswordPolicy.ValidationPolicy(), newPassword); err != nil {
		return err
	}
	user, err := s.userRepo.GetByEmail(normalized)
	if err != nil {
		return err
	}
	if user == nil {
		return ErrNotFound
	}

	if _, err := s.verifyCode(normalized, constants.VerifyPurposeReset, code); err != nil {
		return err
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	user.PasswordHash = string(hashedPassword)
	user.PasswordSetupRequired = false
	now := time.Now()
	user.UpdatedAt = now
	previousTokenVersion := user.TokenVersion
	user.TokenVersion++
	user.TokenInvalidBefore = &now
	if err := s.userRepo.UpdateAuthState(user, previousTokenVersion); err != nil {
		return err
	}
	_ = cache.SetUserAuthState(context.Background(), cache.BuildUserAuthState(user))
	return nil
}

// ChangePassword 登录态修改密码
func (s *Service) ChangePassword(userID uint, oldPassword, newPassword string) error {
	if userID == 0 {
		return ErrNotFound
	}

	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return err
	}
	if user == nil {
		return ErrNotFound
	}
	mode, err := s.ResolvePasswordChangeMode(user)
	if err != nil {
		return err
	}
	if mode == PasswordChangeModeChangeWithOld {
		if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(oldPassword)); err != nil {
			return ErrInvalidPassword
		}
	}

	if err := passwordpolicy.Validate(s.cfg.Security.PasswordPolicy.ValidationPolicy(), newPassword); err != nil {
		return err
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	user.PasswordHash = string(hashedPassword)
	user.PasswordSetupRequired = false
	now := time.Now()
	user.UpdatedAt = now
	previousTokenVersion := user.TokenVersion
	user.TokenVersion++
	user.TokenInvalidBefore = &now
	if err := s.userRepo.UpdateAuthState(user, previousTokenVersion); err != nil {
		return err
	}
	_ = cache.SetUserAuthState(context.Background(), cache.BuildUserAuthState(user))
	return nil
}

// UpdateProfile 更新用户资料
func (s *Service) UpdateProfile(userID uint, nickname, locale *string) (*userdomain.User, error) {
	if userID == 0 {
		return nil, ErrNotFound
	}

	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrNotFound
	}

	updated := false
	if nickname != nil {
		trimmed := strings.TrimSpace(*nickname)
		if trimmed != "" {
			if !userdomain.ValidDisplayName(trimmed) {
				return nil, ErrNicknameInvalid
			}
			user.DisplayName = trimmed
			updated = true
		}
	}

	if locale != nil {
		trimmed := strings.TrimSpace(*locale)
		if trimmed != "" {
			user.Locale = trimmed
			updated = true
		}
	}

	if !updated {
		return nil, ErrProfileEmpty
	}

	user.UpdatedAt = time.Now()
	if err := s.userRepo.Update(user); err != nil {
		return nil, err
	}
	return user, nil
}

// SendChangeEmailCode 发送更换邮箱验证码
func (s *Service) SendChangeEmailCode(ctx context.Context, userID uint, kind, newEmail, locale string) error {
	if s.emailService == nil {
		return ErrEmailServiceNotConfigured
	}
	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return err
	}
	if user == nil {
		return ErrNotFound
	}

	if strings.TrimSpace(user.Locale) != "" {
		locale = user.Locale
	}
	mode, err := s.ResolveEmailChangeMode(user)
	if err != nil {
		return err
	}

	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "old":
		if mode == EmailChangeModeBindOnly {
			return ErrEmailChangeInvalid
		}
		return s.sendVerifyCode(ctx, user.Email, constants.VerifyPurposeChangeEmailOld, locale)
	case "new":
		normalized, err := normalizeUserSuppliedEmail(newEmail)
		if err != nil {
			return err
		}
		if strings.EqualFold(normalized, user.Email) {
			return ErrEmailChangeInvalid
		}
		exist, err := s.userRepo.GetByEmail(normalized)
		if err != nil {
			return err
		}
		if exist != nil {
			return ErrEmailChangeExists
		}
		return s.sendVerifyCode(ctx, normalized, constants.VerifyPurposeChangeEmailNew, locale)
	default:
		return ErrEmailChangeInvalid
	}
}

// ChangeEmail 更换邮箱（旧邮箱/新邮箱双验证）
func (s *Service) ChangeEmail(userID uint, newEmail, oldCode, newCode string) (*userdomain.User, error) {
	if userID == 0 {
		return nil, ErrNotFound
	}
	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrNotFound
	}
	mode, err := s.ResolveEmailChangeMode(user)
	if err != nil {
		return nil, err
	}

	normalized, err := normalizeUserSuppliedEmail(newEmail)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(normalized, user.Email) {
		return nil, ErrEmailChangeInvalid
	}
	exist, err := s.userRepo.GetByEmail(normalized)
	if err != nil {
		return nil, err
	}
	if exist != nil {
		return nil, ErrEmailChangeExists
	}

	if mode != EmailChangeModeBindOnly {
		if _, err := s.verifyCode(user.Email, constants.VerifyPurposeChangeEmailOld, oldCode); err != nil {
			return nil, err
		}
	}
	if _, err := s.verifyCode(normalized, constants.VerifyPurposeChangeEmailNew, newCode); err != nil {
		return nil, err
	}

	now := time.Now()
	user.Email = normalized
	user.EmailVerifiedAt = &now
	user.UpdatedAt = now
	if err := s.userRepo.Update(user); err != nil {
		return nil, err
	}
	return user, nil
}

// GetUserByID 获取用户信息
func (s *Service) GetUserByID(id uint) (*userdomain.User, error) {
	if id == 0 {
		return nil, ErrNotFound
	}
	user, err := s.userRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if err := s.ensureTelegramVirtualEmailState(user); err != nil {
		return nil, err
	}
	return user, nil
}

// ResolveEmailChangeMode 返回当前用户邮箱修改模式
func (s *Service) ResolveEmailChangeMode(user *userdomain.User) (string, error) {
	if user == nil {
		return EmailChangeModeChangeWithOldAndNew, nil
	}
	if err := s.ensureTelegramVirtualEmailState(user); err != nil {
		return "", err
	}
	if telegramidentity.IsPlaceholderEmail(user.Email) {
		return EmailChangeModeBindOnly, nil
	}
	return EmailChangeModeChangeWithOldAndNew, nil
}

// ResolvePasswordChangeMode 返回当前用户密码修改模式
func (s *Service) ResolvePasswordChangeMode(user *userdomain.User) (string, error) {
	if user == nil {
		return PasswordChangeModeChangeWithOld, nil
	}
	if err := s.ensureTelegramVirtualEmailState(user); err != nil {
		return "", err
	}
	if user.PasswordSetupRequired {
		return PasswordChangeModeSetWithoutOld, nil
	}
	return PasswordChangeModeChangeWithOld, nil
}

func (s *Service) ensureTelegramVirtualEmailState(user *userdomain.User) error {
	if user == nil || !telegramidentity.IsPlaceholderEmail(user.Email) {
		return nil
	}
	updated := false
	if user.EmailVerifiedAt != nil {
		user.EmailVerifiedAt = nil
		updated = true
	}
	if !user.PasswordSetupRequired {
		user.PasswordSetupRequired = true
		updated = true
	}
	if !updated {
		return nil
	}
	user.UpdatedAt = time.Now()
	return s.userRepo.Update(user)
}

// RevokeOtherSessions rotates the account's access-token version and returns a
// replacement for this browser only. Keep the original expiry and tenant.
func (s *Service) RevokeOtherSessions(userID uint, token string) (string, time.Time, error) {
	if s.sessionStore != nil {
		return s.revokeOtherDeviceSessions(userID, token)
	}
	now := time.Now()
	replacement, expiry, previousVersion, err := s.ReplacementUserSession(userID, token, now)
	if err != nil {
		return "", time.Time{}, err
	}
	if err := s.userRepo.RotateSessionVersion(userID, previousVersion, now); err != nil {
		return "", time.Time{}, err
	}
	return replacement, expiry, nil
}

// ReplacementUserSession prepares a replacement for a security update that
// advances the account's version in the same transaction as the update.
func (s *Service) ReplacementUserSession(userID uint, token string, now time.Time) (string, time.Time, uint64, error) {
	claims, err := s.ParseUserJWT(token)
	if err != nil || userID == 0 || claims.UserID != userID || !jwttoken.IsAccessType(claims.Typ) ||
		claims.ExpiresAt == nil || !claims.ExpiresAt.After(now) {
		return "", time.Time{}, 0, usercontract.ErrAuthStateChanged
	}
	previousVersion := claims.TokenVersion
	if s.sessionStore != nil {
		// A legacy JWT must have been migrated by middleware before a security
		// update. Do not lazily import here after a version-changing mutation.
		claims.SessionID = sessionRow(claims, token, "", "", now).ID
		claims.ID = uuid.NewString()
	}
	claims.TokenVersion++
	claims.Typ = jwttoken.TypeAccess
	claims.IssuedAt = jwt.NewNumericDate(now)
	claims.NotBefore = claims.IssuedAt
	replacement, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(s.cfg.UserJWT.SecretKey))
	if err != nil {
		return "", time.Time{}, 0, err
	}
	return replacement, claims.ExpiresAt.Time, previousVersion, nil
}

// RefreshAfterTOTPSetup preserves the underlying authentication age. Setting
// up a second factor from an existing session is separate from a fresh login.
func (s *Service) RefreshAfterTOTPSetup(userID uint, token string) (string, time.Time, error) {
	replacement, expiry, previousVersion, err := s.ReplacementUserSession(userID, token, time.Now())
	if err != nil {
		return "", time.Time{}, err
	}
	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return "", time.Time{}, err
	}
	if user == nil || user.TokenVersion != previousVersion+1 || user.TOTPEnabledAt == nil ||
		!strings.EqualFold(strings.TrimSpace(user.Status), constants.UserStatusActive) {
		return "", time.Time{}, usercontract.ErrAuthStateChanged
	}
	if err := s.CommitReplacementUserSession(context.Background(), token, replacement); err != nil {
		return "", time.Time{}, err
	}
	return replacement, expiry, nil
}

func (s *Service) SetSessionStore(store sessioncontract.Store) { s.sessionStore = store }

// RequireRecentSensitiveSession is the bootstrap-facing step-up check for
// sensitive account-management actions. IssuedAt refreshes never reset auth_time.
func (s *Service) RequireRecentSensitiveSession(ctx context.Context, uid, tenant uint, token string) error {
	if _, err := s.currentSession(ctx, uid, token); err != nil {
		return err
	}
	claims, err := s.parseSession(token, time.Now())
	if err != nil || claims.UserID != uid || claims.ResellerID != tenant {
		return usercontract.ErrAuthStateChanged
	}
	now := time.Now()
	if claims.AuthenticatedAt == nil || claims.AuthenticatedAt.After(now) || now.Sub(claims.AuthenticatedAt.Time) > 10*time.Minute {
		return sessioncontract.ErrRecentAuthentication
	}
	passkey := claims.AuthMethod == "passkey" || claims.AuthMethod == "passkey+totp"
	if !passkey && !(claims.AuthMethod == "password+totp" && claims.VerifiedMFA) {
		return sessioncontract.ErrRecentAuthentication
	}
	user, err := s.userRepo.GetByID(uid)
	if err != nil {
		return err
	}
	if user == nil || user.TokenVersion != claims.TokenVersion {
		return usercontract.ErrAuthStateChanged
	}
	if user.TOTPEnabledAt != nil && (!claims.VerifiedMFA || claims.AuthenticatedAt.Unix() < user.TOTPEnabledAt.Unix()) {
		return sessioncontract.ErrRecentAuthentication
	}
	return nil
}

func sessionAuthMethod(source string) string {
	switch source {
	case "google", "telegram", "passkey":
		return source
	default:
		return "password"
	}
}

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func sessionRow(claims *UserJWTClaims, token, ip, ua string, now time.Time) *sessiondomain.Session {
	digest := tokenDigest(token)
	id := claims.SessionID
	legacy := id == ""
	if legacy {
		id = "legacy-" + digest
	}
	created := now
	if claims.IssuedAt != nil {
		created = claims.IssuedAt.Time
	}
	var authenticated *time.Time
	if claims.AuthenticatedAt != nil {
		value := claims.AuthenticatedAt.Time
		authenticated = &value
	}
	method := claims.AuthMethod
	if method == "" {
		method = "legacy"
	}
	ua = truncateSessionText(ua, 512)
	return &sessiondomain.Session{ID: id, UserID: claims.UserID, ResellerID: claims.ResellerID, TokenHash: digest, TokenVersion: claims.TokenVersion, Legacy: legacy, AuthMethod: method, CreatedAt: created, AuthenticatedAt: authenticated, LastSeenAt: now, ExpiresAt: claims.ExpiresAt.Time, IPAddress: truncateSessionText(ip, 64), UserAgent: ua, DeviceLabel: sessionDeviceLabel(ua)}
}

func truncateSessionText(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes)
}

func sessionDeviceLabel(ua string) string {
	if ua == "" {
		return ""
	}
	os := ""
	browser := ""
	for _, p := range []struct{ needle, label string }{{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Windows", "Windows"}, {"Macintosh", "macOS"}, {"Linux", "Linux"}} {
		if strings.Contains(ua, p.needle) {
			os = p.label
			break
		}
	}
	for _, p := range []struct{ needle, label string }{{"Edg/", "Edge"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, p.needle) {
			browser = p.label
			break
		}
	}
	return strings.Trim(strings.Join([]string{browser, os}, " / "), " / ")
}

func (s *Service) parseSession(token string, now time.Time) (*UserJWTClaims, error) {
	claims, err := s.ParseUserJWT(token)
	if err != nil || claims.UserID == 0 || !jwttoken.IsAccessType(claims.Typ) || claims.ExpiresAt == nil || !claims.ExpiresAt.After(now) || claims.IssuedAt == nil {
		return nil, usercontract.ErrAuthStateChanged
	}
	return claims, nil
}

// AuthorizeUserSession is called after signature, tenant and account-version
// checks. Database failures fail closed, and signed unknown sids are rejected.
func (s *Service) AuthorizeUserSession(ctx context.Context, token, ip, ua string) error {
	if s.sessionStore == nil {
		return nil
	} // legacy non-HTTP unit-test composition
	now := time.Now()
	claims, err := s.parseSession(token, now)
	if err != nil {
		return err
	}
	return s.sessionStore.Authorize(ctx, sessionRow(claims, token, ip, ua, now), now)
}

type UserSessionItem struct {
	sessiondomain.Session
	Current bool `json:"current"`
}

func (s *Service) currentSession(ctx context.Context, uid uint, token string) (*sessiondomain.Session, error) {
	if s.sessionStore == nil {
		return nil, usercontract.ErrAuthStateChanged
	}
	now := time.Now()
	claims, err := s.parseSession(token, now)
	if err != nil || claims.UserID != uid {
		return nil, usercontract.ErrAuthStateChanged
	}
	row := sessionRow(claims, token, "", "", now)
	if err = s.sessionStore.Authorize(ctx, row, now); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Service) ListUserSessions(ctx context.Context, uid uint, token string) ([]UserSessionItem, error) {
	current, err := s.currentSession(ctx, uid, token)
	if err != nil {
		return nil, err
	}
	rows, err := s.sessionStore.List(ctx, current, time.Now())
	if err != nil {
		return nil, err
	}
	items := make([]UserSessionItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, UserSessionItem{Session: row, Current: row.ID == current.ID})
	}
	return items, nil
}

func (s *Service) RevokeUserSession(ctx context.Context, uid uint, token, id string, all bool) (bool, error) {
	current, err := s.currentSession(ctx, uid, token)
	if err != nil {
		return false, err
	}
	if id == "" {
		id = current.ID
	}
	if len(id) > 80 {
		return false, usercontract.ErrAuthStateChanged
	}
	err = s.sessionStore.Revoke(ctx, current, id, all, time.Now())
	return all || id == current.ID, err
}

func (s *Service) revokeOtherDeviceSessions(uid uint, token string) (string, time.Time, error) {
	ctx := context.Background()
	now := time.Now()
	old, err := s.currentSession(ctx, uid, token)
	if err != nil {
		return "", time.Time{}, err
	}
	claims, err := s.parseSession(token, now)
	if err != nil {
		return "", time.Time{}, err
	}
	claims.SessionID = old.ID
	claims.ID = uuid.NewString()
	claims.IssuedAt = jwt.NewNumericDate(now)
	claims.NotBefore = claims.IssuedAt
	replacement, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(s.cfg.UserJWT.SecretKey))
	if err != nil {
		return "", time.Time{}, err
	}
	if err = s.sessionStore.Rotate(ctx, old, sessionRow(claims, replacement, "", "", now), true, now); err != nil {
		return "", time.Time{}, err
	}
	return replacement, claims.ExpiresAt.Time, nil
}

// CommitReplacementUserSession must succeed after an account security change
// and before returning its replacement JWT. It never recreates a revoked row.
func (s *Service) CommitReplacementUserSession(ctx context.Context, oldToken, newToken string) error {
	if s.sessionStore == nil {
		return nil
	}
	now := time.Now()
	old, err := s.parseSession(oldToken, now)
	if err != nil {
		return err
	}
	next, err := s.parseSession(newToken, now)
	if err != nil {
		return err
	}
	return s.sessionStore.Rotate(ctx, sessionRow(old, oldToken, "", "", now), sessionRow(next, newToken, "", "", now), false, now)
}
