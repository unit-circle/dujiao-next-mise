package walletwithdrawbootstrap

import (
	"github.com/dujiao-next/internal/app/container"
	withdrawcontract "github.com/dujiao-next/internal/modules/wallet/withdrawal/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

func RegisterPolicyRoutes(admin gin.IRoutes, c *container.Container) {
	d := dependencies{c}
	admin.GET("/wallet/withdrawal-settings", func(ctx *gin.Context) {
		p, err := d.ReadWithdrawalPolicy(ctx.Request.Context())
		if err != nil {
			ginutil.RespondError(ctx, response.CodeInternal, "error.account_operation_failed", nil)
			return
		}
		response.Success(ctx, p)
	})
	admin.PUT("/wallet/withdrawal-settings", func(ctx *gin.Context) {
		var p withdrawcontract.Policy
		if ctx.ShouldBindJSON(&p) != nil {
			ginutil.RespondError(ctx, response.CodeBadRequest, "error.bad_request", nil)
			return
		}
		if err := d.SaveWithdrawalPolicy(ctx.Request.Context(), p); err != nil {
			ginutil.RespondError(ctx, response.CodeBadRequest, "error.bad_request", nil)
			return
		}
		response.Success(ctx, p)
	})
}
