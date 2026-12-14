package aftersaleshttp

import (
	"github.com/dujiao-next/internal/modules/aftersales/contract"
	"github.com/dujiao-next/internal/modules/aftersales/domain"
	"github.com/gin-gonic/gin"
)

func customerKind(kind string) string {
	switch kind {
	case "sms":
		return "sms"
	case "supplier":
		return "product"
	default:
		return "unsupported"
	}
}

// Exclude admin notes and remote diagnostics from both user responses.
func customerRequest(r *domain.Request) gin.H {
	if r == nil {
		return nil
	}
	status := r.Status
	switch status {
	case "upstream_pending":
		status = "confirming"
	case "preparing", "releasing", "pending", "approved", "settling", "refunded", "rejected", "manual_review":
	default:
		status = "unknown"
	}
	return gin.H{
		"id": r.ID, "order_id": r.OrderID, "order_no": r.OrderNo, "kind": customerKind(r.Kind),
		"status": status, "requested_amount": r.RequestedAmount, "approved_amount": r.ApprovedAmount,
		"currency": r.Currency, "uses": r.Uses, "total_uses": r.TotalUses,
		"reason": r.Reason, "deadline": r.Deadline, "cash_status": r.CashStatus, "cash_amount": r.CashAmount,
		"cash_channel": r.CashChannel, "created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
	}
}

func customerOptions(v *contract.Option) gin.H {
	if v == nil {
		return nil
	}
	reason := v.Reason
	if reason == "supplier_ineligible" {
		reason = "ineligible"
	}
	out := gin.H{
		"order_id": v.OrderID, "order_no": v.OrderNo, "kind": customerKind(v.Kind),
		"eligible": v.Eligible, "reason": reason, "deadline": v.Deadline,
		"refundable_amount": v.RefundableAmount, "currency": v.Currency,
		"total_uses": v.TotalUses, "unused_uses": v.UnusedUses,
	}
	if v.Request != nil {
		out["request"] = customerRequest(v.Request)
	}
	return out
}
