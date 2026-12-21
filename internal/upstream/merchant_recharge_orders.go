package upstream

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/crypto"
	"github.com/dujiao-next/internal/platform/cardapi"
	"github.com/dujiao-next/internal/platform/merchantapi"
	"github.com/dujiao-next/internal/shared/misequote"
	"github.com/dujiao-next/internal/shared/recharge"
	"github.com/shopspring/decimal"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only non-sensitive operation IDs and frozen request metadata are persisted.
// Every mutation is tied to this immutable preparation ID, never a retry number.
type rechargeOrderState struct {
	PreparationID      string    `json:"preparation_id"`
	LocalOrderNo       string    `json:"local_order_no"`
	IssueOperationType string    `json:"issue_operation_type"`
	IssueAmount        string    `json:"issue_amount"`
	OperationID        string    `json:"operation_id"`
	CardID             string    `json:"card_id"`
	MerchantOrderNo    string    `json:"merchant_order_no"`
	RequestDigest      string    `json:"request_digest"`
	Status             string    `json:"status"`
	LeaseUntil         time.Time `json:"lease_until"`
}

func (m *MerchantRechargeAdapter) CreateOrder(ctx context.Context, req CreateUpstreamOrderReq) (*CreateUpstreamOrderResp, error) {
	if req.Quantity != 1 || req.DownstreamOrderNo == "" {
		return nil, errors.New("invalid recharge order")
	}
	id, ok := req.ManualFormData["mise_quote_id"].(string)
	if !ok || !miseUUID(id) {
		return nil, errors.New("invalid recharge preparation")
	}
	p, e := m.Preparation(id)
	if e != nil {
		return nil, e
	}
	bound, e := m.refs.SupplierRefByKey(m.connection, "bound_quote", id)
	if e != nil || bound != req.DownstreamOrderNo {
		return nil, errors.New("recharge binding unavailable")
	}
	raw, e := m.refs.SupplierRefByKey(m.connection, "direct_order", req.DownstreamOrderNo)
	if e != nil {
		return nil, e
	}
	var binding misequote.Binding
	if json.Unmarshal([]byte(raw), &binding) != nil || binding.Quote.ID != id || binding.UpstreamSKUID != req.SKUID || binding.ChildOrderNo() != req.DownstreamOrderNo || binding.AutoRefundOnRelease {
		return nil, errors.New("invalid recharge binding")
	}
	state := rechargeOrderState{PreparationID: id, LocalOrderNo: req.DownstreamOrderNo, Status: "pending", IssueOperationType: m.config.CardIssueOperationType}
	data, _ := json.Marshal(state)
	rid, saved, e := m.refs.EnsureSupplierRef(m.connection, "recharge_order", id, string(data))
	if e != nil {
		return nil, e
	}
	if json.Unmarshal([]byte(saved), &state) != nil || state.PreparationID != id || state.LocalOrderNo != req.DownstreamOrderNo {
		return nil, errors.New("invalid recharge state")
	}
	// Registration is the durable acceptance point. Procurement polls GetOrder;
	// this returns before issuing a card, so retries never generate another order.
	return &CreateUpstreamOrderResp{OK: true, OrderID: rid, OrderNo: id, Status: "processing", Amount: p.Offer.CostCNY, Currency: "CNY"}, nil
}

func (m *MerchantRechargeAdapter) GetOrder(ctx context.Context, id uint) (*UpstreamOrderDetail, error) {
	raw, e := m.refs.SupplierRefByID(m.connection, "recharge_order", id)
	if e != nil {
		return nil, e
	}
	var state rechargeOrderState
	if json.Unmarshal([]byte(raw), &state) != nil || !miseUUID(state.PreparationID) {
		return nil, errors.New("recharge order unavailable")
	}
	p, e := m.Preparation(state.PreparationID)
	if e != nil {
		return nil, e
	}
	detail := func() *UpstreamOrderDetail {
		status := "processing"
		if state.Status == "success" {
			status = "completed"
		}
		out := &UpstreamOrderDetail{OrderID: id, OrderNo: state.PreparationID, Status: status, Amount: p.Offer.CostCNY, Currency: "CNY"}
		if state.Status == "success" {
			now := time.Now()
			out.Fulfillment = &UpstreamFulfillment{Type: "manual", Status: "delivered", Payload: "Recharge completed", DeliveredAt: &now}
		}
		return out
	}
	if state.Status == "success" || state.Status == "failed" || state.Status == "attention" {
		return detail(), nil
	}
	if state.LeaseUntil.After(time.Now()) {
		return detail(), nil
	}
	state.LeaseUntil = time.Now().Add(2 * time.Minute)
	locked, _ := json.Marshal(state)
	acquired, e := m.refs.CompareSupplierRef(m.connection, "recharge_order", state.PreparationID, raw, string(locked))
	if e != nil {
		return nil, e
	}
	if !acquired {
		return detail(), nil
	}
	// Release only our version. A crashed worker can be resumed after the lease,
	// and provider idempotency still guards a slow request overlapping that lease.
	advanceErr := m.advanceRecharge(ctx, p, &state)
	state.LeaseUntil = time.Time{}
	next, _ := json.Marshal(state)
	saved, e := m.refs.CompareSupplierRef(m.connection, "recharge_order", state.PreparationID, string(locked), string(next))
	if e != nil {
		return nil, e
	}
	if !saved {
		return nil, errors.New("recharge operation concurrent update")
	}
	if state.Status == "success" || state.Status == "failed" {
		if e = m.refs.DeleteSupplierRef(m.connection, "recharge_secret", state.PreparationID); e != nil {
			return nil, e
		}
	}
	// Errors leave procurement processing. They never release funds, change the
	// mutation key, open an additional card or submit a second merchant order.
	_ = advanceErr
	return detail(), nil
}

func (m *MerchantRechargeAdapter) RechargeStatus(id string) (string, error) {
	raw, e := m.refs.SupplierRefByKey(m.connection, "recharge_order", id)
	if e != nil {
		return "", e
	}
	if raw == "" {
		return "pending", nil
	}
	var s rechargeOrderState
	if json.Unmarshal([]byte(raw), &s) != nil {
		return "", errors.New("invalid recharge state")
	}
	return s.Status, nil
}

func (m *MerchantRechargeAdapter) advanceRecharge(ctx context.Context, p *RechargePreparation, s *rechargeOrderState) error {
	issueKey := "recharge-issue-" + s.PreparationID
	if s.OperationID == "" && s.CardID == "" {
		products, e := m.cards.ListProducts(ctx)
		if e != nil {
			return e
		}
		found := false
		amount, e := initialFundingAmount(p.Offer)
		if e != nil {
			return e
		}
		for _, product := range products.Items {
			if product.ID != p.Offer.CardProductID {
				continue
			}
			minimum, e := decimal.NewFromString(product.MinimumOpenAmount)
			if e != nil || product.BinCode != "537872" || !product.Available || product.MaxOpenCardCount < 1 || !slices.Contains(product.SupportedCountries, p.Offer.Country) || amount.LessThan(minimum) {
				return errors.New("configured recharge card product unavailable")
			}
			found = true
		}
		if !found {
			return errors.New("configured recharge card product unavailable")
		}
		s.IssueAmount = amount.StringFixed(2)
		accepted, e := m.cards.IssueCards(ctx, issueKey, cardapi.IssueCardsRequest{RequestNo: issueKey, ProductID: p.Offer.CardProductID, CardCount: 1, InitialAmount: s.IssueAmount, Remark: "Recharge " + s.PreparationID})
		if e != nil {
			return e
		}
		s.OperationID = accepted.OperationID
		return nil
	}
	if s.MerchantOrderNo != "" {
		order, e := m.merchant.QueryOrder(ctx, s.MerchantOrderNo)
		if e != nil {
			return e
		}
		return m.applyMerchantStatus(s, order)
	}
	operation, e := m.cards.GetOperation(ctx, s.OperationID)
	if e != nil {
		return e
	}
	if operation.RequestNo != issueKey || operation.OperationType == "" || operation.ID != s.OperationID || (s.CardID != "" && (operation.CardID == nil || *operation.CardID != s.CardID)) {
		s.Status = "attention"
		return errors.New("recharge operation mismatch")
	}
	s.IssueOperationType = operation.OperationType
	if operation.Status != cardapi.StatusSuccess {
		if operation.Status.Terminal() {
			s.Status = "attention"
		}
		return nil
	}
	if operation.CardID == nil || *operation.CardID == "" {
		s.Status = "attention"
		return errors.New("recharge card ID missing")
	}
	s.CardID = *operation.CardID
	card, e := m.cards.GetCard(ctx, s.CardID)
	if e != nil {
		return e
	}
	if card.Card.CardID != s.CardID || card.Card.Status != "ACTIVE" || card.Card.InitialFundingStatus != "SUCCESS" || card.Card.Product == nil || card.Card.Product.BinCode != "537872" {
		return errors.New("recharge card is not ready")
	}
	balance, e := decimal.NewFromString(card.Card.Balance)
	if e != nil || balance.LessThan(decimal.RequireFromString(s.IssueAmount)) {
		return errors.New("recharge funding incomplete")
	}
	expiry := strings.Split(card.Card.ExpiryDate, "/")
	if len(expiry) != 2 {
		s.Status = "attention"
		return errors.New("unsupported card expiry format")
	}
	month, e := strconv.Atoi(expiry[0])
	if e != nil {
		return errors.New("invalid card expiry")
	}
	year, e := strconv.Atoi(expiry[1])
	if e != nil {
		return errors.New("invalid card expiry")
	}
	if year < 100 {
		year += 2000
	}
	encrypted, e := m.refs.SupplierRefByKey(m.connection, "recharge_secret", s.PreparationID)
	if e != nil {
		return e
	}
	token, e := crypto.Decrypt(m.key, encrypted)
	if e != nil {
		return errors.New("recharge credentials unavailable")
	}
	request := merchantapi.CreateOrderRequest{OrderType: "direct", Country: p.Offer.Country, PlanType: p.Offer.PlanType, CardNumber: card.Card.CardNumber, ExpMonth: month, ExpYear: year, CVV: card.Card.CVV, Token: json.RawMessage(token)}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, m.key)
	_, _ = mac.Write(body)
	digest := hex.EncodeToString(mac.Sum(nil))
	if s.RequestDigest == "" {
		s.RequestDigest = digest
		return nil
	}
	if !hmac.Equal([]byte(s.RequestDigest), []byte(digest)) {
		s.Status = "attention"
		return errors.New("recharge request changed; manual verification required")
	}
	order, e := m.merchant.CreateOrder(ctx, "recharge-merchant-"+s.PreparationID, request)
	if e != nil {
		return e
	}
	s.MerchantOrderNo = order.OrderNo
	return m.applyMerchantStatus(s, order)
}

func initialFundingAmount(o recharge.Offer) (decimal.Decimal, error) {
	base, err := decimal.NewFromString(o.InitialAmount)
	if err != nil || !base.GreaterThan(decimal.Zero) {
		return decimal.Zero, errors.New("invalid offer initial amount")
	}
	if o.Country == "PH" && o.PlanType == "plus" {
		return base.Mul(decimal.NewFromInt(3)).Round(2), nil
	}
	return base.Add(decimal.NewFromInt(2)).Round(2), nil
}

func (m *MerchantRechargeAdapter) applyMerchantStatus(s *rechargeOrderState, o *merchantapi.Order) error {
	if o == nil || o.OrderNo == "" || (s.MerchantOrderNo != "" && o.OrderNo != s.MerchantOrderNo) {
		return errors.New("merchant order mismatch")
	}
	switch string(o.Status) {
	case "success":
		s.Status = "success"
	case "failed":
		s.Status = "failed"
	case "pending_verification":
		s.Status = "pending_verification"
		if o.NeedsAttention() {
			s.Status = "attention"
		}
	case "needs_attention":
		s.Status = "attention"
	case "pending", "processing":
		s.Status = "processing"
	default:
		return fmt.Errorf("unknown merchant recharge status")
	}
	return nil
}
