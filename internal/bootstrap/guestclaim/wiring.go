package guestclaimbootstrap

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/app/container"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	notificationsmtp "github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	guestclaimapp "github.com/dujiao-next/internal/modules/order/guestclaim/application"
	guestclaimstore "github.com/dujiao-next/internal/modules/order/guestclaim/infrastructure/gormstore"
	guestclaimhttp "github.com/dujiao-next/internal/modules/order/guestclaim/transport/http"
	guestcashapp "github.com/dujiao-next/internal/modules/wallet/guestcash/application"
	guestcashcontract "github.com/dujiao-next/internal/modules/wallet/guestcash/contract"
	guestcashstore "github.com/dujiao-next/internal/modules/wallet/guestcash/infrastructure/gormstore"
	walletstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/mailbrand"
	"github.com/dujiao-next/internal/shared/money"
	"gorm.io/gorm"
	"time"
)

type guestClaimProfiles struct{ users usercontract.Store }
type claimMail struct{ sender *notificationsmtp.Service }

func (m claimMail) SendVerifyCode(email, code, purpose, locale string, brand mailbrand.Brand) error {
	return m.sender.SendVerifyCodeWithExpiry(email, code, purpose, locale, brand, 10)
}

func (p guestClaimProfiles) Email(_ context.Context, id uint) (string, bool, error) {
	u, err := p.users.GetByID(id)
	if err != nil {
		return "", false, err
	}
	if u == nil {
		return "", false, errors.New("user not found")
	}
	return u.Email, u.EmailVerifiedAt != nil, nil
}
func NewGuestClaimHandler(c *container.Container) *guestclaimhttp.Handler {
	cash := guestcashapp.New(c.WalletService)
	funds := guestclaimstore.Funds{
		Pending: func(ctx context.Context, db *gorm.DB, scope guestclaimapp.Scope, email string) (money.Amount, error) {
			summary, err := cash.PendingSummary(guestcashstore.New(db.WithContext(ctx)), guestcashcontract.Scope{UserID: scope.UserID, TenantID: scope.TenantID, Email: email})
			return summary.Amount, err
		},
		Claim: func(ctx context.Context, tx *gorm.DB, scope guestclaimapp.Scope, email string, roots []uint, now time.Time) (money.Amount, error) {
			result, err := cash.Claim(guestcashstore.New(tx.WithContext(ctx)), walletstore.UseTransaction(tx), guestcashcontract.Scope{UserID: scope.UserID, TenantID: scope.TenantID, Email: email}, roots, now)
			return result.Amount, err
		},
	}
	return guestclaimhttp.New(guestclaimapp.New(guestclaimstore.New(gormdb.DB, funds), guestClaimProfiles{c.UserStore}, claimMail{c.EmailSender}, c.EmailBrandResolver))
}
