package contract

import (
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"time"
)

type NumberFilter struct {
	Search, Status string
	UserID         uint
	Page, PageSize int
}
type NumberMonitorStore interface {
	AdminNumberOrders(NumberFilter) ([]domain.NumberOrder, int64, map[string]int64, error)
}
type AdminNumberOrder struct {
	domain.NumberOrder
	ProviderID        string     `json:"provider_id"`
	PoolID            int        `json:"pool_id"`
	QuotedCostUSD     string     `json:"quoted_cost_usd"`
	ActualCostUSD     string     `json:"actual_cost_usd"`
	ProviderStatus    string     `json:"provider_status"`
	ProviderCheckedAt *time.Time `json:"provider_checked_at"`
	ProviderError     string     `json:"provider_error"`
	CheckState        string     `json:"check_state"`
	CostDifference    bool       `json:"cost_difference"`
}
type NumberMonitor struct {
	Items        []AdminNumberOrder `json:"items"`
	Total        int64              `json:"total"`
	StatusCounts map[string]int64   `json:"status_counts"`
}
