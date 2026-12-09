package upstreamfunding

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/app/container"
	d "github.com/dujiao-next/internal/modules/upstreamfunding/domain"
	gw "github.com/dujiao-next/internal/modules/upstreamfunding/infrastructure/gateway"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"strings"
	"time"
)

func Register(admin gin.IRoutes, c *container.Container) {
	s := New(c)
	admin.GET("/upstream-funding/:id", s.handle("view"))
	admin.PUT("/upstream-funding/:id", s.handle("save"))
	admin.GET("/upstream-funding/:id/balances", s.handle("balances"))
	admin.POST("/upstream-funding/:id/preview", s.handle("preview"))
	admin.POST("/upstream-funding/:id/confirm", s.handle("confirm"))
	admin.POST("/upstream-funding/:id/cancel", s.handle("cancel"))
}

type reading struct {
	Value string     `json:"value"`
	At    *time.Time `json:"at"`
}

func readAmount(read func() (string, error)) reading {
	v, e := read()
	if e != nil {
		return reading{}
	}
	t := time.Now().UTC()
	return reading{Value: v, At: &t}
}
func (s *Service) balances(ctx context.Context, g gw.Client) map[string]reading {
	ch := make(chan reading, 1)
	go func() {
		ch <- readAmount(func() (string, error) { n, e := g.SupplierBalance(ctx); return n.StringFixed(2), e })
	}()
	var okx reading
	if g.Keys.Key != "" {
		okx = readAmount(func() (string, error) { return g.AvailableUSDT(ctx) })
	}
	return map[string]reading{"supplier": <-ch, "okx": okx}
}
func (s *Service) handle(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, e := ginutil.ParseParamUint(c, "id")
		if e != nil {
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
			return
		}
		p, e := s.db.FundingPolicy(id)
		var g gw.Client
		if e == nil {
			g, e = s.gateway(id, p)
		}
		if e != nil {
			ginutil.RespondError(c, response.CodeBadRequest, "error.connection_fetch_failed", nil)
			return
		}
		c.Header("Cache-Control", "no-store")
		ctx := c.Request.Context()
		var result any
		switch action {
		case "view":
			var orders []d.FundingOrder
			orders, e = s.db.FundingHistory(id)
			result = gin.H{"settings": p, "configured": p.Secrets != "", "orders": orders}
		case "save":
			var in settings
			if e = c.ShouldBindJSON(&in); e == nil {
				e = s.configure(ctx, id, in)
			}
		case "balances":
			result = s.balances(ctx, g)
		default:
			var in struct{ ID, USD string }
			if e = c.ShouldBindJSON(&in); e != nil {
				break
			}
			parsed, err := uuid.Parse(in.ID)
			if err != nil || parsed == uuid.Nil {
				e = errors.New("id")
				break
			}
			key := strings.ReplaceAll(parsed.String(), "-", "")
			var row d.FundingOrder
			row, e = s.db.ActiveFunding(id)
			if e != nil {
				break
			}
			if action == "preview" {
				n, err := number(in.USD, 2)
				if err != nil {
					e = err
					break
				}
				if row.ID != "" {
					if row.ID != key {
						e = errors.New("active")
					}
					break
				}
				_, e = s.start(ctx, p, g, n, false, key)
				break
			}
			if row.ID != key {
				e = errors.New("state")
				break
			}
			if action == "confirm" && !row.Automatic {
				e = s.pay(ctx, p, g, row)
				break
			}
			if action == "cancel" && (row.State == "preparing" || row.State == "ready" || row.State == "blocked") {
				prev := row.State
				row.State = "cancelled"
				row.Slot = nil
				e = s.db.MoveFunding(row, prev)
				break
			}
			e = errors.New("state")
		}
		if e != nil {
			key := "error.funding_request"
			switch e.Error() {
			case "active":
				key = "error.funding_active"
			case "keys":
				key = "error.funding_keys"
			case "settings", "amount", "address", "setup":
				key = "error.funding_settings"
			}
			ginutil.RespondError(c, response.CodeBadRequest, key, nil)
			return
		}
		response.Success(c, result)
	}
}
