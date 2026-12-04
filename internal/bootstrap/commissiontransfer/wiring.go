package commissiontransfer

import (
	"context"
	"github.com/dujiao-next/internal/app/container"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	userauthapp "github.com/dujiao-next/internal/modules/identity/userauth/application"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/application"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/contract"
	"github.com/dujiao-next/internal/workflows/commissiontransfer/infrastructure/gormuow"
	commissionhttp "github.com/dujiao-next/internal/workflows/commissiontransfer/transport/http"
)

type authorizer struct{ auth *userauthapp.Service }

func (a authorizer) AuthorizeCommissionTransfer(ctx context.Context, actor contract.Actor, sensitive bool) error {
	if actor.ResellerID != 0 || a.auth == nil {
		return contract.ErrForbidden
	}
	if sensitive {
		return a.auth.RequireRecentSensitiveSession(ctx, actor.UserID, 0, actor.Token)
	}
	claims, err := a.auth.ParseUserJWT(actor.Token)
	if err != nil || claims.UserID != actor.UserID || claims.ResellerID != 0 {
		return usercontract.ErrAuthStateChanged
	}
	return a.auth.AuthorizeUserSession(ctx, actor.Token, "", "")
}
func New(c *container.Container) *commissionhttp.Handler {
	service := application.New(gormuow.New(gormdb.DB, c.WalletService), authorizer{auth: c.UserAuthService})
	return commissionhttp.New(service)
}
