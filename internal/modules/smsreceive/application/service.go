package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	appcrypto "github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/shopspring/decimal"
)

type Options struct {
	NumberPayments         contract.NumberPayments
	Currency               func() (string, error)
	Store                  contract.Store
	ProviderFactory        func(string) contract.Provider
	PricingProviderFactory func(string) contract.PricingProvider
	NumberProviderFactory  func(string) contract.NumberProvider
	Wallet                 wallet.ServiceBalance
	AppSecretKey           string
	Orders                 contract.OrderReader
	Now                    func() time.Time
}
type Service struct {
	numberPayments         contract.NumberPayments
	currency               func() (string, error)
	store                  contract.Store
	providerFactory        func(string) contract.Provider
	pricingProviderFactory func(string) contract.PricingProvider
	numberProviderFactory  func(string) contract.NumberProvider
	wallet                 wallet.ServiceBalance
	rateInFlight           int
	catalogMu              sync.Mutex
	catalogServices        []contract.SMSService
	catalogAt              time.Time
	catalogs               map[int]*servicePrices
	pricesMu               sync.Mutex
	pricesAt               time.Time
	prices                 []contract.NumberPrice
	encryptionKey          []byte
	orders                 contract.OrderReader
	now                    func() time.Time
}

func NewService(opts Options) *Service {
	if opts.Store == nil {
		panic("sms receive: store required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Service{numberPayments: opts.NumberPayments, store: opts.Store, currency: opts.Currency, providerFactory: opts.ProviderFactory, pricingProviderFactory: opts.PricingProviderFactory, numberProviderFactory: opts.NumberProviderFactory, wallet: opts.Wallet, encryptionKey: appcrypto.DeriveKey(opts.AppSecretKey), orders: opts.Orders, now: now}
}

func (s *Service) Settings() (*contract.SettingsView, error) {
	v, err := s.store.Settings()
	if err != nil {
		return nil, err
	}
	if v == nil {
		return &contract.SettingsView{CostPerUse: "1.00", UpstreamBase: contract.UpstreamBase}, nil
	}
	capacity, err := s.Capacity()
	if err != nil {
		return nil, err
	}
	return &contract.SettingsView{Enabled: v.Enabled, APIKeySet: v.APIKeyEncrypted != "", CostPerUse: v.CostPerUse, UpstreamBase: contract.UpstreamBase, Capacity: capacity}, nil
}
func (s *Service) UpdateSettings(in contract.SettingsInput) (*contract.SettingsView, error) {
	cost, err := decimal.NewFromString(strings.TrimSpace(in.CostPerUse))
	if err != nil || cost.IsNegative() || cost.GreaterThan(decimal.NewFromInt(1000000)) || cost.Exponent() < -6 {
		return nil, contract.ErrInvalid
	}
	key := strings.TrimSpace(in.APIKey)
	if len(key) > 4096 || strings.ContainsAny(key, "\r\n") {
		return nil, contract.ErrInvalid
	}
	var encrypted string
	if key != "" {
		encrypted, err = appcrypto.Encrypt(s.encryptionKey, key)
		if err != nil {
			return nil, err
		}
	}
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if err := tx.LockUser(0); err != nil {
			return err
		}
		v, e := tx.Settings()
		if e != nil {
			return e
		}
		if v == nil {
			v = &domain.Settings{ID: 1}
		}
		if key != "" || in.ClearAPIKey {
			busy, e := tx.HasUnsettledLeases()
			if e != nil {
				return e
			}
			if busy {
				return contract.ErrBusy
			}
			v.APIKeyEncrypted = encrypted
		}
		if in.Enabled && v.APIKeyEncrypted == "" {
			return contract.ErrInvalid
		}
		v.Enabled = in.Enabled
		v.CostPerUse = cost.String()
		v.UpdatedAt = s.now()
		return tx.SaveSettings(v)
	})
	if err != nil {
		return nil, err
	}
	return s.Settings()
}
func (s *Service) provider(requireEnabled bool) (contract.Provider, *domain.Settings, error) {
	cfg, err := s.store.Settings()
	if err != nil {
		return nil, nil, err
	}
	if cfg == nil || cfg.APIKeyEncrypted == "" || s.providerFactory == nil || (requireEnabled && !cfg.Enabled) {
		return nil, nil, contract.ErrDisabled
	}
	key, err := appcrypto.Decrypt(s.encryptionKey, cfg.APIKeyEncrypted)
	if err != nil {
		return nil, nil, contract.ErrUpstream
	}
	p := s.providerFactory(key)
	if p == nil {
		return nil, nil, contract.ErrUpstream
	}
	return p, cfg, nil
}
func (s *Service) TestConnection(ctx context.Context) (*contract.ProviderAccount, error) {
	p, _, err := s.provider(false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return p.Me(ctx)
}
func (s *Service) SaveOffer(offer domain.Offer) (*domain.Offer, error) {
	if offer.ProductID == 0 || offer.SKUID == 0 || offer.Uses < 1 || offer.Uses > 1000000 || !validMode(offer.Mode) {
		return nil, contract.ErrInvalid
	}
	current, err := s.store.Offer(offer.ProductID, offer.SKUID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if current != nil {
		offer.ID = current.ID
		offer.CreatedAt = current.CreatedAt
	} else {
		offer.ID = 0
		offer.CreatedAt = now
	}
	offer.UpdatedAt = now
	if err = s.store.SaveOffer(&offer); err != nil {
		return nil, err
	}
	return &offer, nil
}
func (s *Service) ListOffers() ([]domain.Offer, error) { return s.store.Offers() }
func (s *Service) GetOffer(productID, skuID uint) (*domain.Offer, error) {
	return s.store.Offer(productID, skuID)
}
func validMode(mode string) bool { return mode == "direct" || mode == "card" }

func (s *Service) Me(userID uint) (*contract.AccountView, error) {
	if userID == 0 {
		return nil, contract.ErrInvalid
	}
	cfg, err := s.Settings()
	if err != nil {
		return nil, err
	}
	grants, err := s.store.Grants(userID, false)
	if err != nil {
		return nil, err
	}
	view := &contract.AccountView{Enabled: cfg.Enabled, Leases: []contract.LeaseView{}}
	for _, g := range grants {
		if !g.Revoked {
			view.TotalUses += g.Uses
			view.FrozenUses += g.FrozenUses
			view.RefundedUses += g.RefundedUses
			view.ReservedUses += g.ReservedUses
			view.ChargedUses += g.ChargedUses
		} else {
			// Revocation removes spendable credits, not completed usage history.
			charged := max(0, g.ChargedUses)
			view.TotalUses += charged
			view.ChargedUses += charged
		}
	}
	view.AvailableUses = view.TotalUses - view.ReservedUses - view.ChargedUses - view.FrozenUses - view.RefundedUses
	if view.AvailableUses < 0 {
		view.AvailableUses = 0
	}
	leases, _, err := s.store.ListLeases(contract.ListFilter{UserID: userID, PageSize: 50})
	if err != nil {
		return nil, err
	}
	for i := range leases {
		view.Leases = append(view.Leases, s.leaseView(&leases[i]))
	}
	return view, nil
}
func (s *Service) GetLease(userID uint, id string) (*contract.LeaseView, error) {
	if userID == 0 {
		return nil, contract.ErrInvalid
	}
	l, err := s.store.Lease(id, userID, false)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, contract.ErrNotFound
	}
	v := s.leaseView(l)
	return &v, nil
}
func (s *Service) leaseView(l *domain.Lease) contract.LeaseView {
	retry := int(l.NextRefreshAt.Sub(s.now()).Seconds())
	if retry < 0 {
		retry = 0
	}
	phone := l.Phone
	if !l.PhoneReady || l.PendingAction == "change" || l.SMSCode == "" && l.ExpiresAt != nil && !l.ExpiresAt.After(s.now()) {
		phone = ""
	}
	return contract.LeaseView{ID: l.ID, Phone: phone, Status: l.Status, SMSCode: l.SMSCode, ExpiresAt: l.ExpiresAt, CreatedAt: l.CreatedAt, CanChange: l.CanChange && l.PendingAction == "" && l.AccountingState == "reserved" && !l.HadSMS && l.SMSCode == "", CanRelease: l.CanRelease && l.PendingAction == "" && l.AccountingState == "reserved", PendingAction: l.PendingAction, QuotaCharged: l.QuotaCharged, Error: l.Error, RetryAfterSeconds: retry}
}
func hash(value string) string { v := sha256.Sum256([]byte(value)); return hex.EncodeToString(v[:]) }
func requestKey(userID uint, action, key string) (string, error) {
	key = strings.TrimSpace(key)
	if len(key) < 8 || len(key) > 128 {
		return "", contract.ErrInvalid
	}
	for _, r := range key {
		if r < 33 || r > 126 {
			return "", contract.ErrInvalid
		}
	}
	return hash(fmt.Sprintf("%d:%s:%s", userID, action, key)), nil
}
func newCode() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	v := strings.ToUpper(hex.EncodeToString(b))
	return "SMS-" + v[:8] + "-" + v[8:16] + "-" + v[16:24] + "-" + v[24:], nil
}
func (s *Service) log(tx contract.Store, reference, kind string, userID, orderID uint, leaseID string, uses int) error {
	return tx.CreateLog(&domain.Log{Reference: reference, Kind: kind, UserID: userID, OrderID: orderID, LeaseID: leaseID, Uses: uses, CreatedAt: s.now()})
}

func (s *Service) checkSource(ctx context.Context, orderID uint) error {
	if orderID == 0 {
		return nil
	}
	if s.orders == nil {
		return contract.ErrInvalid
	}
	o, err := s.orders.ReadPaidOrder(ctx, orderID)
	if err != nil {
		return err
	}
	if o == nil || !o.Paid || o.Refunded {
		return contract.ErrRefundBlocked
	}
	return nil
}
