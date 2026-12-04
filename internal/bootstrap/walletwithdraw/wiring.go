package walletwithdrawbootstrap

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/dujiao-next/internal/app/container"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	withdrawapp "github.com/dujiao-next/internal/modules/wallet/withdrawal/application"
	withdrawcontract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	withdrawstore "github.com/dujiao-next/internal/modules/wallet/withdrawal/infrastructure/gormstore"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/mailbrand"
	"gorm.io/gorm"
)

const SettingKey = "wallet_withdrawal_config"

type dependencies struct{ c *container.Container }

func (d dependencies) ReadWithdrawalPolicy(_ context.Context) (withdrawcontract.Policy, error) {
	p := withdrawapp.DefaultPolicy()
	v, err := d.c.SettingService.GetByKey(SettingKey)
	if err != nil || v == nil {
		return p, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	return p, withdrawapp.ValidatePolicy(p)
}

func (d dependencies) SaveWithdrawalPolicy(_ context.Context, p withdrawcontract.Policy) error {
	if err := withdrawapp.ValidatePolicy(p); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var v map[string]interface{}
	if err = json.Unmarshal(b, &v); err != nil {
		return err
	}
	_, err = d.c.SettingService.Update(SettingKey, v)
	return err
}

func (d dependencies) WalletContact(_ context.Context, uid uint) (withdrawcontract.Contact, error) {
	u, err := d.c.UserStore.GetByID(uid)
	if err != nil {
		return withdrawcontract.Contact{}, err
	}
	if u == nil {
		return withdrawcontract.Contact{}, withdrawcontract.ErrEmail
	}
	return withdrawcontract.Contact{Email: u.Email, Locale: u.Locale, Verified: u.EmailVerifiedAt != nil, Active: u.Status == "active" && u.DeletedAt == nil}, nil
}

func (d dependencies) SendWalletWithdrawalCode(ctx context.Context, _ uint, email, code, locale string) error {
	if d.c.EmailSender == nil || d.c.EmailBrandResolver == nil {
		return withdrawcontract.ErrMail
	}
	brand, err := d.c.EmailBrandResolver.ResolveEmailBrand(ctx, mailbrand.Scope{})
	if err != nil {
		return err
	}
	return d.c.EmailSender.SendVerifyCodeWithExpiry(email, code, "wallet_withdrawal", locale, brand, 10)
}

func (d dependencies) SendWalletLowBalance(ctx context.Context, _ uint, email, balance, threshold, currency, locale string) error {
	if d.c.EmailSender == nil || d.c.EmailBrandResolver == nil {
		return withdrawcontract.ErrMail
	}
	brand, err := d.c.EmailBrandResolver.ResolveEmailBrand(ctx, mailbrand.Scope{})
	if err != nil {
		return err
	}
	subject, body := "余额不足提醒", fmt.Sprintf("您的可用余额为 %s %s，已低于您设置的提醒金额 %s %s。\n您可以登录店铺充值，或在个人中心关闭余额提醒。", balance, currency, threshold, currency)
	switch locale {
	case "zh-TW":
		subject, body = "餘額不足提醒", fmt.Sprintf("您的可用餘額為 %s %s，已低於您設定的提醒金額 %s %s。\n您可以登入商店儲值，或在個人中心關閉餘額提醒。", balance, currency, threshold, currency)
	case "en-US":
		subject, body = "Low balance reminder", fmt.Sprintf("Your available balance is %s %s, below your alert threshold of %s %s.\nSign in to top up, or disable balance reminders in your account overview.", balance, currency, threshold, currency)
	}
	return d.c.EmailSender.SendBrandedNotice(email, brand.SiteName+" · "+subject, body, brand)
}

// All provenance reads use the caller transaction, including team payer snapshots.
func fundingOrders(tx *gorm.DB, uid uint) (map[uint]withdrawcontract.FundingOrder, error) {
	if tx == nil || uid == 0 {
		return nil, errors.New("invalid funding scope")
	}
	teamParents := tx.Table("account_team_orders").Select("order_id").Where("payer_owner_id = ?", uid)
	var orders []orderdomain.Order
	err := tx.Select("id", "parent_id", "total_amount", "wallet_paid_amount", "online_paid_amount", "paid_at").Where("(user_id = ? AND account_team_id = 0) OR (account_team_id > 0 AND (id IN (?) OR parent_id IN (?)))", uid, teamParents, teamParents).Find(&orders).Error
	if err != nil {
		return nil, err
	}
	result := make(map[uint]withdrawcontract.FundingOrder, len(orders))
	for _, o := range orders {
		result[o.ID] = withdrawcontract.FundingOrder{ID: o.ID, ParentID: o.ParentID, TotalAmount: o.TotalAmount, WalletPaidAmount: o.WalletPaidAmount, OnlinePaidAmount: o.OnlinePaidAmount, PaidAt: o.PaidAt}
	}
	return result, nil
}

func NewService(c *container.Container) *withdrawapp.Service {
	d := dependencies{c}
	key := hmac.New(sha256.New, []byte(c.Config.UserJWT.SecretKey))
	key.Write([]byte("dujiao-next/wallet-withdrawal/verification/v1"))
	return withdrawapp.New(withdrawapp.Options{Store: withdrawstore.New(gormdb.DB, fundingOrders), Policies: d, Contacts: d, Messenger: d, Secret: key.Sum(nil)})
}
