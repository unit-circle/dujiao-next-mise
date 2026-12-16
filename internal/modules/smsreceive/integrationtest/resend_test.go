package integrationtest

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	app "github.com/dujiao-next/internal/modules/smsreceive/application"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
)

type resendMock struct {
	*supplier
	price, charge, id string
	count             atomic.Int32
	err               error
}

func (p *resendMock) CheckResend(_ context.Context, id string) (string, error) {
	if id != "source" {
		return "", contract.ErrConflict
	}
	return p.price, nil
}
func (p *resendMock) Resend(_ context.Context, id string) (*contract.ResendResult, error) {
	p.count.Add(1)
	if id != "source" {
		return nil, contract.ErrConflict
	}
	if p.err != nil {
		return nil, p.err
	}
	return &contract.ResendResult{ID: p.id, ChargeUSD: p.charge}, nil
}
func resendSetup(t *testing.T, balance, price string) (*fixture, *resendMock, *domain.NumberQuote) {
	t.Helper()
	f := setup(t, balance)
	p := &resendMock{supplier: f.p, price: price, charge: price, id: "second"}
	f.s = app.NewService(app.Options{Store: f.store, Wallet: f.w, AppSecretKey: "fixture-secret", Now: func() time.Time { return f.now }, NumberProviderFactory: func(string) contract.NumberProvider { return p }})
	if _, e := f.s.UpdatePricingSettings(contract.PricingSettingsInput{ExchangeRate: "6.68", MarkupCNY: "5"}); e != nil {
		t.Fatal(e)
	}
	o := &domain.NumberOrder{ID: "original", QuoteID: "old", UserID: 7, Status: "received", ProviderID: "source", Phone: "+12025550147", SMSCode: "old", PriceCNY: "8.00", CreatedAt: f.now.Add(-time.Hour)}
	if e := f.store.SaveNumberOrder(o); e != nil {
		t.Fatal(e)
	}
	q, e := f.s.QuoteResend(context.Background(), 7, o.ID)
	if e != nil {
		t.Fatal(e)
	}
	f.balance(t, balance)
	return f, p, q
}

func TestResendPriceOwnershipReplayAndDelivery(t *testing.T) {
	ctx := context.Background()
	f, p, q := resendSetup(t, "10", "0.1")
	if q.PriceCNY != "0.67" || q.ResendOf != "original" {
		t.Fatal(q)
	}
	if _, e := f.s.BuyNumber(ctx, 7, q.ID); e == nil {
		t.Fatal("resend quote entered purchase flow")
	}
	if _, e := f.s.QuoteResend(ctx, 8, "original"); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal(e)
	}
	if _, e := f.s.ConfirmResend(ctx, 8, "original", q.ID); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal(e)
	}
	if _, e := f.s.ConfirmResend(ctx, 7, "other", q.ID); !errors.Is(e, contract.ErrNotFound) {
		t.Fatal(e)
	}
	if p.count.Load() != 0 {
		t.Fatal("unexpected send")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := f.s.ConfirmResend(ctx, 7, "original", q.ID)
			if e != nil && !errors.Is(e, contract.ErrConflict) {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	row, e := f.s.ConfirmResend(ctx, 7, "original", q.ID)
	if e != nil || row.Status != "waiting" || row.ProviderID != "second" || row.Phone != "+12025550147" || row.SMSCode != "" || p.count.Load() != 1 || p.calls.Load() != 0 {
		t.Fatal(row, e)
	}
	f.balance(t, "9.33")
	if _, e = f.s.RefreshNumber(ctx, 7, row.ID, true); !errors.Is(e, contract.ErrInvalid) {
		t.Fatal(e)
	}
	p.status = "received"
	f.now = f.now.Add(time.Minute)
	v, e := f.s.RefreshNumber(ctx, 7, row.ID, false)
	if e != nil || v.Status != "received" || v.SMSCode != "123456" {
		t.Fatal(v, e)
	}
	parent, e := f.s.GetNumber(7, "original")
	if e != nil || parent.SMSCode != "old" || parent.ResendID != v.ID || parent.Status != "received" {
		t.Fatal(parent, e)
	}
	if _, e = f.s.QuoteResend(ctx, 7, "original"); !errors.Is(e, contract.ErrConflict) {
		t.Fatal(e)
	}
}
func TestResendFreeSameIDAndRefund(t *testing.T) {
	f, p, q := resendSetup(t, "0", "0")
	p.id = "source"
	ctx := context.Background()
	row, e := f.s.ConfirmResend(ctx, 7, "original", q.ID)
	if e != nil || row.PriceCNY != "0.00" {
		t.Fatal(e)
	}
	f.now = f.now.Add(time.Minute)
	if e = f.db.Model(&domain.NumberOrder{}).Where("id=?", "original").Update("sms_code", "123456").Error; e != nil {
		t.Fatal(e)
	}
	p.status = "received"
	v, e := f.s.RefreshNumber(ctx, 7, row.ID, false)
	if e != nil || v.SMSCode != "" || v.Status != "waiting" {
		t.Fatal(v, e)
	}
	p.status = "refunded"
	f.now = f.now.Add(time.Minute)
	v, e = f.s.RefreshNumber(ctx, 7, row.ID, false)
	if e != nil || v.Status != "cancelled" {
		t.Fatal(v, e)
	}
	f.balance(t, "0")
}
func TestResendFailureModes(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"changed", "expired", "funds", "rejected", "timeout", "refund", "crash", "higher", "free", "lower"} {
		t.Run(kind, func(t *testing.T) {
			balance := "10"
			if kind == "funds" {
				balance = "0.01"
			}
			f, p, q := resendSetup(t, balance, "0.1")
			var want error
			switch kind {
			case "changed":
				p.price = "0.11"
				want = contract.ErrQuoteExpired
			case "expired":
				f.now = f.now.Add(time.Minute)
				want = contract.ErrQuoteExpired
			case "funds":
				want = wallet.ErrInsufficientBalance
			case "rejected":
				p.err = contract.ErrConflict
			case "timeout":
				p.err = context.DeadlineExceeded
			case "lower":
				p.charge = "0.05"
			case "higher":
				p.charge = "0.2"
			case "free":
				p.charge = "0"
			}
			row, e := f.s.ConfirmResend(ctx, 7, "original", q.ID)
			if !errors.Is(e, want) {
				t.Fatal(e)
			}
			if want != nil {
				if p.count.Load() != 0 {
					t.Fatal("sent")
				}
				f.balance(t, balance)
				return
			}
			if kind == "crash" {
				row.ProviderID = ""
				row.Status = "creating"
				if e = f.store.SaveNumberOrder(row); e != nil {
					t.Fatal(e)
				}
			}
			if kind == "lower" {
				f.balance(t, "9.66")
				p.status = "refunded"
			}
			if kind == "refund" {
				p.status = "refunded"
			}
			f.now = f.now.Add(time.Minute * 3)
			row, e = f.s.RefreshNumber(ctx, 7, row.ID, false)
			if e != nil || p.count.Load() != 1 || p.calls.Load() != 0 || p.cancels.Load() != 0 {
				t.Fatal(row, e)
			}
			switch kind {
			case "rejected", "refund", "lower":
				if row.Status != "refunded" {
					t.Fatal(row)
				}
				f.balance(t, "10")
			case "timeout", "crash":
				if row.Status != "manual_review" {
					t.Fatal(row)
				}
				f.balance(t, "9.33")
			case "higher":
				f.balance(t, "9.33")
			case "free":
				f.balance(t, "10")
			}
		})
	}
}
