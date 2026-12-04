package smsreceivebootstrap

import (
	"errors"
	"strconv"

	"github.com/dujiao-next/internal/app/container"
	smscontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smshttp "github.com/dujiao-next/internal/modules/smsreceive/transport/http"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

func RegisterUser(group *gin.RouterGroup, c *container.Container) {
	group = group.Group("", noStore)
	s := Install(c)
	smshttp.NewHandler(s).RegisterUser(group)
	group.GET("/sms-receive/products", func(ctx *gin.Context) { serveProducts(ctx, c, true) })
	group.POST("/sms-receive/orders/:id/claim", func(ctx *gin.Context) {
		uid, ok := ginutil.GetUserID(ctx)
		if !ok {
			return
		}
		id, err := strconv.ParseUint(ctx.Param("id"), 10, 64)
		if err != nil || id == 0 {
			respondError(ctx, smscontract.ErrInvalid)
			return
		}
		o, err := c.OrderStore.GetByID(uint(id))
		if err != nil {
			respondError(ctx, err)
			return
		}
		if o == nil || o.UserID != uid {
			respondError(ctx, smscontract.ErrNotFound)
			return
		}
		v, err := (integration{c}).deliver(ctx.Request.Context(), uint(id))
		if err != nil {
			respondError(ctx, err)
			return
		}
		response.Success(ctx, v)
	})
}

func RegisterPublic(group *gin.RouterGroup, c *container.Container) {
	Install(c)
	group.GET("/sms-receive/products", noStore, func(ctx *gin.Context) { serveProducts(ctx, c, true) })
}
func RegisterAdmin(group *gin.RouterGroup, c *container.Container) {
	group = group.Group("", noStore)
	s := Install(c)
	smshttp.NewHandler(s).RegisterAdmin(group)
	group.GET("/sms-receive/products", func(ctx *gin.Context) { serveProducts(ctx, c, false) })
	group.POST("/sms-receive/products", func(ctx *gin.Context) { saveProduct(ctx, c, 0) })
	group.PUT("/sms-receive/products/:id", func(ctx *gin.Context) {
		id, err := strconv.ParseUint(ctx.Param("id"), 10, 64)
		if err != nil || id == 0 {
			respondError(ctx, smscontract.ErrInvalid)
			return
		}
		saveProduct(ctx, c, uint(id))
	})
	group.POST("/sms-receive/orders/:id/revoke", func(ctx *gin.Context) {
		id, err := strconv.ParseUint(ctx.Param("id"), 10, 64)
		if err != nil || id == 0 {
			respondError(ctx, smscontract.ErrInvalid)
			return
		}
		o, err := c.OrderStore.GetByID(uint(id))
		if err != nil {
			respondError(ctx, err)
			return
		}
		if o == nil {
			respondError(ctx, smscontract.ErrNotFound)
			return
		}
		if len(o.Children) > 0 {
			respondError(ctx, smscontract.ErrInvalid)
			return
		}
		marked := false
		for _, item := range o.Items {
			if uses, _ := snapshotEntitlement(item); uses > 0 {
				marked = true
			}
		}
		if !marked {
			respondError(ctx, smscontract.ErrNotFound)
			return
		}
		if err := s.RevokeDeliveryForRefund(ctx.Request.Context(), uint(id)); err != nil {
			respondError(ctx, err)
			return
		}
		response.Success(ctx, gin.H{"revoked": true})
	})
}

func noStore(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")
	ctx.Header("Pragma", "no-cache")
	ctx.Next()
}
func serveProducts(ctx *gin.Context, c *container.Container, public bool) {
	items, err := listProducts(c, public)
	if err != nil {
		respondError(ctx, err)
		return
	}
	response.Success(ctx, gin.H{"items": items})
}
func saveProduct(ctx *gin.Context, c *container.Container, id uint) {
	var input ProductInput
	if ctx.ShouldBindJSON(&input) != nil {
		respondError(ctx, smscontract.ErrInvalid)
		return
	}
	item, err := writeProduct(c, id, input)
	if err != nil {
		respondError(ctx, err)
		return
	}
	response.Success(ctx, item)
}
func respondError(ctx *gin.Context, err error) {
	key := "error.sms_receive_invalid"
	code := response.CodeBadRequest
	if errors.Is(err, smscontract.ErrNotFound) {
		key = "error.sms_receive_not_found"
		code = response.CodeNotFound
	}
	if errors.Is(err, smscontract.ErrDisabled) {
		key = "error.sms_receive_disabled"
	}
	if errors.Is(err, smscontract.ErrRefundBlocked) {
		key = "error.sms_receive_refund_blocked"
	}
	ginutil.RespondError(ctx, code, key, nil)
}
