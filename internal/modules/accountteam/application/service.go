package application

import (
	"context"
	"github.com/dujiao-next/internal/modules/accountteam/contract"
	team "github.com/dujiao-next/internal/modules/accountteam/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type Service struct {
	store   contract.Store
	users   contract.Directory
	auth    contract.Authorizer
	now     func() time.Time
	wallets contract.WalletReader
}

func (s *Service) SetWalletReader(reader contract.WalletReader) { s.wallets = reader }
func (s *Service) Wallet(ctx context.Context, uid, rid, teamID uint, orderNo string) (money.Amount, error) {
	if uid == 0 || rid != 0 || s.wallets == nil {
		return money.Amount{}, contract.ErrForbidden
	}
	var owner uint
	var err error
	if orderNo != "" {
		owner, err = s.store.OrderWalletOwner(ctx, uid, orderNo)
	} else {
		owner, err = s.store.WalletOwner(ctx, teamID, uid)
	}
	if err != nil {
		return money.Amount{}, err
	}
	if owner == 0 {
		return money.Amount{}, contract.ErrForbidden
	}
	return s.wallets.Balance(owner)
}

func New(store contract.Store, users contract.Directory, auth contract.Authorizer) *Service {
	return &Service{store: store, users: users, auth: auth, now: time.Now}
}
func (s *Service) recent(ctx context.Context, uid, rid uint, token string) error {
	if uid == 0 || rid != 0 {
		return contract.ErrForbidden
	}
	if s.auth == nil || s.auth.RequireRecent(ctx, uid, rid, token) != nil {
		return contract.ErrRecentAuthentication
	}
	return nil
}
func (s *Service) Overview(ctx context.Context, uid, rid uint, token string) (*team.Overview, error) {
	if uid == 0 || rid != 0 {
		return nil, contract.ErrForbidden
	}
	result, err := s.store.Overview(ctx, uid, s.now())
	if err != nil {
		return nil, err
	}
	result.RequiresReauthentication = s.recent(ctx, uid, rid, token) != nil
	return result, nil
}
func (s *Service) Create(ctx context.Context, uid, rid uint, token, name string) (*team.Team, error) {
	if err := s.recent(ctx, uid, rid, token); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 60 || strings.ContainsAny(name, "\x00\r\n\t<>") {
		return nil, contract.ErrInvalid
	}
	return s.store.CreateTeam(ctx, uid, name, s.now())
}

var limitPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})(\.[0-9]{1,2})?$`)

func parseLimit(raw string) (money.Amount, error) {
	raw = strings.TrimSpace(raw)
	if !limitPattern.MatchString(raw) {
		return money.Amount{}, contract.ErrInvalid
	}
	value, err := decimal.NewFromString(raw)
	if err != nil {
		return money.Amount{}, contract.ErrInvalid
	}
	return money.FromDecimal(value), nil
}
func (s *Service) Invite(ctx context.Context, uid, rid uint, token, email, limit string, canPurchase bool) (*team.Member, error) {
	if err := s.recent(ctx, uid, rid, token); err != nil {
		return nil, err
	}
	amount, err := parseLimit(limit)
	if err != nil {
		return nil, err
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 254 || !strings.Contains(email, "@") {
		return nil, contract.ErrInvalid
	}
	account, err := s.users.ByEmail(email)
	if err != nil {
		return nil, err
	}
	if account == nil || !account.Active || !account.Verified || account.ID == uid {
		return nil, contract.ErrInvalid
	}
	now := s.now()
	return s.store.Invite(ctx, contract.InviteInput{OwnerID: uid, UserID: account.ID, Email: account.Email, CanPurchase: canPurchase, SpendLimit: amount, Currency: "CNY", InvitationID: uuid.NewString(), Now: now, ExpiresAt: now.Add(7 * 24 * time.Hour)})
}
func (s *Service) Accept(ctx context.Context, uid, rid uint, token, id string) (*team.Member, error) {
	if err := s.recent(ctx, uid, rid, token); err != nil {
		return nil, err
	}
	account, err := s.users.ByID(uid)
	if err != nil {
		return nil, err
	}
	if account == nil || !account.Active || !account.Verified {
		return nil, contract.ErrForbidden
	}
	if _, err = uuid.Parse(id); err != nil {
		return nil, contract.ErrInvalid
	}
	return s.store.Accept(ctx, uid, account.Email, id, s.now())
}
func (s *Service) Update(ctx context.Context, uid, rid uint, token string, id uint, limit string, purchase, enabled bool, version uint64) (*team.Member, error) {
	if err := s.recent(ctx, uid, rid, token); err != nil {
		return nil, err
	}
	amount, err := parseLimit(limit)
	if err != nil {
		return nil, err
	}
	return s.store.UpdateMember(ctx, uid, id, contract.MemberPatch{CanPurchase: purchase, SpendLimit: amount, Enabled: enabled, Version: version}, s.now())
}
