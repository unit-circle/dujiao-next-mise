package accountteambootstrap

import (
	"context"
	"github.com/dujiao-next/internal/app/container"
	teamapp "github.com/dujiao-next/internal/modules/accountteam/application"
	teamcontract "github.com/dujiao-next/internal/modules/accountteam/contract"
	teamstore "github.com/dujiao-next/internal/modules/accountteam/infrastructure/gormstore"
	teamhttp "github.com/dujiao-next/internal/modules/accountteam/transport/http"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	userauth "github.com/dujiao-next/internal/modules/identity/userauth/application"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/money"
)

type directory struct{ users usercontract.Store }

func (d directory) ByID(id uint) (*teamcontract.Account, error) {
	u, err := d.users.GetByID(id)
	if err != nil || u == nil {
		return nil, err
	}
	return &teamcontract.Account{ID: u.ID, Email: u.Email, Name: u.DisplayName, Verified: u.EmailVerifiedAt != nil, Active: u.Status == "active"}, nil
}
func (d directory) ByEmail(email string) (*teamcontract.Account, error) {
	u, err := d.users.GetByEmail(email)
	if err != nil || u == nil {
		return nil, err
	}
	return &teamcontract.Account{ID: u.ID, Email: u.Email, Name: u.DisplayName, Verified: u.EmailVerifiedAt != nil, Active: u.Status == "active"}, nil
}

type authorizer struct{ auth *userauth.Service }

func (a authorizer) RequireRecent(ctx context.Context, uid, rid uint, token string) error {
	return a.auth.RequireRecentSensitiveSession(ctx, uid, rid, token)
}
func NewHandler(c *container.Container) *teamhttp.Handler {
	service := teamapp.New(teamstore.New(gormdb.DB), directory{c.UserStore}, authorizer{c.UserAuthService})
	service.SetWalletReader(walletReader{c.WalletService})
	return teamhttp.New(service)
}

type walletReader struct{ wallets *walletapp.Service }

func (w walletReader) Balance(id uint) (money.Amount, error) {
	row, err := w.wallets.GetAccount(id)
	if err != nil {
		return money.Amount{}, err
	}
	return row.Balance, nil
}
