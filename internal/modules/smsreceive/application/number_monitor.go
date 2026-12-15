package application

import (
	"context"
	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"strings"
	"time"
)

func adminNumber(v domain.NumberOrder) contract.AdminNumberOrder {
	r := contract.AdminNumberOrder{NumberOrder: v, ProviderID: v.ProviderID, PoolID: v.PoolID, QuotedCostUSD: v.CostUSD, ActualCostUSD: v.ActualCostUSD, ProviderStatus: v.ProviderStatus, ProviderCheckedAt: v.ProviderCheckedAt, ProviderError: v.ProviderError, CheckState: "unknown"}
	switch {
	case v.ProviderID == "":
		r.CheckState = "unlinked"
	case v.ProviderError != "":
		r.CheckState = "unconfirmed"
	case v.ProviderStatus == "":
	case v.ProviderStatus == v.Status:
		r.CheckState = "matched"
	case v.ProviderStatus == "received" && v.Status == "code_pending", v.ProviderStatus == "refunded" && v.Status == "refund_pending":
		r.CheckState = "pending"
	default:
		r.CheckState = "mismatch"
	}
	if v.ActualCostUSD != "" {
		a, e := decimal.NewFromString(v.ActualCostUSD)
		b, f := decimal.NewFromString(v.CostUSD)
		r.CostDifference = e != nil || f != nil || !a.Equal(b)
	}
	return r
}

func (s *Service) MonitorNumbers(f contract.NumberFilter) (*contract.NumberMonitor, error) {
	f.Search = strings.TrimSpace(f.Search)
	if len(f.Search) > 128 || len(f.Status) > 30 {
		return nil, contract.ErrInvalid
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 20
	}
	store, ok := s.store.(contract.NumberMonitorStore)
	if !ok {
		return nil, contract.ErrDisabled
	}
	rows, total, counts, err := store.AdminNumberOrders(f)
	if err != nil {
		return nil, err
	}
	result := &contract.NumberMonitor{Items: []contract.AdminNumberOrder{}, Total: total, StatusCounts: counts}
	for _, row := range rows {
		result.Items = append(result.Items, adminNumber(row))
	}
	return result, nil
}

// AdminCheckNumber only observes an existing upstream order. It never allocates,
// cancels or refunds, including when the original purchase result is uncertain.
func (s *Service) AdminCheckNumber(ctx context.Context, admin uint, id string) (*contract.AdminNumberOrder, error) {
	if admin == 0 || len(id) != 36 {
		return nil, contract.ErrInvalid
	}
	store, err := s.numberStore()
	if err != nil {
		return nil, err
	}
	order, err := store.NumberOrder(id, 0, false)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, contract.ErrNotFound
	}
	if order.ProviderID == "" {
		v := adminNumber(*order)
		return &v, nil
	}
	if order.ProviderCheckedAt != nil && s.now().Sub(*order.ProviderCheckedAt) < 10*time.Second {
		v := adminNumber(*order)
		return &v, nil
	}
	started := s.now()
	provider, err := s.numberProvider()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	status, callErr := provider.Check(ctx, order.ProviderID)
	var result contract.AdminNumberOrder
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(order.UserID); e != nil {
			return e
		}
		ns, ok := tx.(contract.NumberStore)
		if !ok {
			return contract.ErrDisabled
		}
		current, e := ns.NumberOrder(order.ID, order.UserID, true)
		if e != nil {
			return e
		}
		if current == nil {
			return contract.ErrNotFound
		}
		if current.ProviderID != order.ProviderID {
			return contract.ErrConflict
		}
		if current.ProviderCheckedAt == nil || !current.ProviderCheckedAt.After(started) {
			checked := s.now()
			current.ProviderCheckedAt = &checked
			current.ProviderError = ""
			if callErr != nil || status == nil {
				current.ProviderError = "upstream_unconfirmed"
			} else {
				current.ProviderStatus = status.Status
			}
			if e = ns.SaveNumberOrder(current); e != nil {
				return e
			}
		}
		if e = tx.CreateLog(&domain.Log{Reference: "number:check:" + order.ID + ":" + uuid.NewString(), AdminID: admin, UserID: order.UserID, Kind: "number_checked", CreatedAt: s.now()}); e != nil {
			return e
		}
		result = adminNumber(*current)
		return nil
	})
	return &result, err
}
