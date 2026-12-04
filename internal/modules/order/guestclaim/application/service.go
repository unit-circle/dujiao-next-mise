package guestclaimapp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	guestclaimdomain "github.com/dujiao-next/internal/modules/order/guestclaim/domain"
	"github.com/dujiao-next/internal/shared/mailbrand"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/telegramidentity"
)

var (
	ErrInvalid  = errors.New("guest claim verification failed")
	ErrFrequent = errors.New("guest claim code requested too frequently")
)

type Scope struct{ UserID, TenantID uint }
type Result struct {
	ClaimedOrders     int64        `json:"claimed_orders"`
	TransferredAmount money.Amount `json:"transferred_amount"`
	Currency          string       `json:"currency"`
}
type Summary struct {
	Email                string       `json:"email"`
	EmailVerified        bool         `json:"email_verified"`
	ClaimableOrders      int64        `json:"claimable_orders"`
	GuestWalletSupported bool         `json:"guest_wallet_supported"`
	ClaimableBalance     money.Amount `json:"claimable_balance"`
	Currency             string       `json:"currency"`
}
type BalanceReader interface {
	Balance(context.Context, Scope, string) (money.Amount, bool, error)
}
type Store interface {
	Reserve(context.Context, *guestclaimdomain.Challenge) error
	Discard(context.Context, string, string) error
	Count(context.Context, Scope, string) (int64, error)
	Claim(context.Context, Scope, string, string, time.Time) (Result, error)
}
type ProfileReader interface {
	Email(context.Context, uint) (string, bool, error)
}
type EmailSender interface {
	SendVerifyCode(string, string, string, string, mailbrand.Brand) error
}
type Service struct {
	store    Store
	profiles ProfileReader
	sender   EmailSender
	brands   mailbrand.Resolver
}

func New(store Store, profiles ProfileReader, sender EmailSender, brands mailbrand.Resolver) *Service {
	return &Service{store: store, profiles: profiles, sender: sender, brands: brands}
}

func NormalizeEmail(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	address, err := mail.ParseAddress(value)
	if err != nil || address.Address != value || len(value) > 254 || telegramidentity.IsPlaceholderEmail(value) {
		return "", ErrInvalid
	}
	return value, nil
}

func Slot(email string, tenant uint) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("guest-orders:%d:%s", tenant, email)))
	return hex.EncodeToString(sum[:])
}

func Digest(nonce, code string) string {
	sum := sha256.Sum256([]byte(nonce + ":" + code))
	return hex.EncodeToString(sum[:])
}

func (s *Service) Summary(ctx context.Context, scope Scope) (Summary, error) {
	email, verified, err := s.profiles.Email(ctx, scope.UserID)
	if err != nil {
		return Summary{}, err
	}
	result := Summary{Email: email, EmailVerified: verified, Currency: "CNY"}
	if !verified {
		return result, nil
	}
	email, err = NormalizeEmail(email)
	if err != nil {
		return result, nil
	}
	result.ClaimableOrders, err = s.store.Count(ctx, scope, email)
	if err == nil {
		if balances, ok := s.store.(BalanceReader); ok {
			result.ClaimableBalance, result.GuestWalletSupported, err = balances.Balance(ctx, scope, email)
		}
	}
	return result, err
}

func (s *Service) Send(ctx context.Context, scope Scope, email, locale string) error {
	if scope.UserID == 0 || s.sender == nil {
		return ErrInvalid
	}
	email, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	value, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", value.Int64())
	var nonceBytes [24]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		return err
	}
	nonce := hex.EncodeToString(nonceBytes[:])
	now := time.Now().UTC()
	entry := &guestclaimdomain.Challenge{Slot: Slot(email, scope.TenantID), UserID: scope.UserID, TenantID: scope.TenantID, Email: email, Nonce: nonce, Digest: Digest(nonce, code), SentAt: now, ExpiresAt: now.Add(10 * time.Minute)}
	if err := s.store.Reserve(ctx, entry); err != nil {
		return err
	}
	brand := mailbrand.Brand{}
	if s.brands != nil {
		brandScope := mailbrand.Scope{}
		if scope.TenantID > 0 {
			brandScope.ResellerID = &scope.TenantID
		}
		brand, err = s.brands.ResolveEmailBrand(ctx, brandScope)
	}
	if err == nil {
		err = s.sender.SendVerifyCode(email, code, "guest_order_claim", locale, brand)
	}
	if err != nil {
		_ = s.store.Discard(ctx, entry.Slot, nonce)
	}
	return err
}

func (s *Service) Claim(ctx context.Context, scope Scope, email, code string) (Result, error) {
	if scope.UserID == 0 {
		return Result{}, ErrInvalid
	}
	email, err := NormalizeEmail(email)
	if err != nil {
		return Result{}, err
	}
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return Result{}, ErrInvalid
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return Result{}, ErrInvalid
		}
	}
	return s.store.Claim(ctx, scope, email, code, time.Now().UTC())
}
