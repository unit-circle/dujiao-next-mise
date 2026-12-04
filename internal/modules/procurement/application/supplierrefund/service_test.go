package supplierrefund

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	pc "github.com/dujiao-next/internal/modules/procurement/contract"
	pd "github.com/dujiao-next/internal/modules/procurement/domain"
)

type testRepo struct {
	pc.Repository
	mu    sync.Mutex
	order pd.Order
}

func (r *testRepo) GetByID(uint) (*pd.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.order
	return &v, nil
}
func (r *testRepo) GetByLocalOrderID(uint) (*pd.Order, error) { return r.GetByID(1) }
func (r *testRepo) ClaimSupplierRefund(order *pd.Order, key string, now time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.order.SupplierRefundAttemptedAt != nil {
		return false, nil
	}
	r.order.SupplierRefundAttemptedAt = &now
	r.order.SupplierRefundRequestKey = key
	return true, nil
}
func (r *testRepo) SaveSupplierRefund(id uint, d *pc.SupplierRefundOrder, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.order.SupplierRefundOrderStatus == "REFUNDED" && d.OrderStatus != "REFUNDED" {
		return nil
	}
	if d.State == "NONE" && r.order.SupplierRefundState != "" && r.order.SupplierRefundState != "NONE" {
		return nil
	}
	if d.State == "REQUESTED" && (r.order.SupplierRefundState == "APPROVED" || r.order.SupplierRefundState == "DECLINED") {
		return nil
	}
	r.order.SupplierRefundState = d.State
	r.order.SupplierRefundOrderStatus = d.OrderStatus
	r.order.SupplierRefundUntil = d.RefundUntil
	r.order.SupplierRefundClosedAt = d.RefundClosedAt
	return nil
}

type testOrders struct {
	pc.OrderRepository
	local pd.LocalOrder
}

func (o *testOrders) GetByID(uint) (*pd.LocalOrder, error) { v := o.local; return &v, nil }

type testConnection struct {
	pc.UpstreamConnection
	mu      sync.Mutex
	detail  pc.SupplierRefundOrder
	posts   int
	keys    []string
	postErr error
	getErr  error
}

func (c *testConnection) GetSupplierRefund(context.Context, uint) (*pc.SupplierRefundOrder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.detail
	return &d, c.getErr
}
func (c *testConnection) RequestSupplierRefund(_ context.Context, _ uint, key string) (*pc.SupplierRefundOrder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.posts++
	c.keys = append(c.keys, key)
	if c.postErr != nil {
		return nil, c.postErr
	}
	c.detail.State = "REQUESTED"
	d := c.detail
	return &d, nil
}

type testConnections struct{ c *testConnection }

func (c testConnections) Open(uint) (pc.UpstreamConnection, error) { return c.c, nil }

func fixture() (*SupplierRefundService, *testRepo, *testOrders, *testConnection) {
	un := time.Now().Add(time.Hour)
	r := &testRepo{order: pd.Order{ID: 1, ConnectionID: 3, LocalOrderID: 5, LocalOrderNo: "leaf-5", UpstreamOrderID: 9, UpstreamOrderNo: "bound-uuid"}}
	o := &testOrders{local: pd.LocalOrder{ID: 5, OrderNo: "leaf-5", Status: "delivered", Items: []pd.LocalOrderItem{{Quantity: 1}}}}
	c := &testConnection{detail: pc.SupplierRefundOrder{OrderID: 9, OrderNo: "bound-uuid", State: "NONE", OrderStatus: "DELIVERED", FulfillmentMode: "REDEEM_CODE", External: true, RefundUntil: &un}}
	return New(r, o, testConnections{c}), r, o, c
}

func TestOnlyConfirmedRefundCanSettleAndDTOOmitsReferences(t *testing.T) {
	s, _, _, c := fixture()
	r, err := s.RequestSupplierRefund(context.Background(), 5, "case-1")
	if err != nil || r.Confirmed || r.State != "REQUESTED" || !r.Attempted {
		t.Fatalf("request: %#v %v", r, err)
	}
	c.detail.State = "APPROVED"
	r, err = s.GetSupplierRefund(context.Background(), 5)
	if err != nil || r.Confirmed {
		t.Fatalf("approved is not settlement: %#v %v", r, err)
	}
	c.detail.OrderStatus = "REFUNDED"
	r, err = s.GetSupplierRefund(context.Background(), 5)
	if err != nil || !r.Confirmed {
		t.Fatalf("confirmed: %#v %v", r, err)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "bound-uuid") || strings.Contains(string(b), "upstream_order_no") {
		t.Fatalf("internal reference leaked: %s", b)
	}
}

func TestSupplierRefundLossAndRestartNeverPostAgain(t *testing.T) {
	s, r, o, c := fixture()
	c.postErr = errors.New("lost response")
	got, err := s.RequestSupplierRefund(context.Background(), 5, "case-1")
	if !errors.Is(err, pc.ErrSupplierRefundUncertain) || got == nil || !got.Uncertain || !got.Attempted {
		t.Fatalf("lost response: %#v %v", got, err)
	}
	s = New(r, o, testConnections{c})
	got, err = s.RequestSupplierRefund(context.Background(), 5, "case-1")
	if err != nil || !got.Uncertain || c.posts != 1 {
		t.Fatalf("retry: %#v %v posts=%d", got, err, c.posts)
	}
	if _, err = s.RequestSupplierRefund(context.Background(), 5, "case-2"); !errors.Is(err, pc.ErrSupplierRefundBinding) {
		t.Fatalf("key replacement: %v", err)
	}
	c.detail.State = "APPROVED"
	c.detail.OrderStatus = "REFUNDED"
	got, err = s.GetSupplierRefund(context.Background(), 5)
	if err != nil || !got.Confirmed || c.posts != 1 {
		t.Fatalf("reconcile: %#v %v posts=%d", got, err, c.posts)
	}
}

func TestSupplierRefundCrashAfterClaimDoesNotBlindlySubmit(t *testing.T) {
	s, r, _, c := fixture()
	now := time.Now()
	r.order.SupplierRefundAttemptedAt = &now
	r.order.SupplierRefundRequestKey = "case-1"
	got, err := s.RequestSupplierRefund(context.Background(), 5, "case-1")
	if err != nil || !got.Uncertain || c.posts != 0 {
		t.Fatalf("crash reconciliation: %#v %v posts=%d", got, err, c.posts)
	}
}

func TestSupplierRefundConcurrentApprovalsSubmitOnce(t *testing.T) {
	s, _, _, c := fixture()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.RequestSupplierRefund(context.Background(), 5, "case-1")
			if err != nil {
				t.Errorf("request: %v", err)
			}
		}()
	}
	wg.Wait()
	if c.posts != 1 {
		t.Fatalf("posts=%d", c.posts)
	}
}

func TestSupplierRefundEligibilityUsesActualDeadlineAndBinding(t *testing.T) {
	tests := []struct {
		name  string
		alter func(*testRepo, *testOrders, *testConnection)
	}{
		{"missing deadline", func(_ *testRepo, _ *testOrders, c *testConnection) { c.detail.RefundUntil = nil }},
		{"expired", func(_ *testRepo, _ *testOrders, c *testConnection) {
			x := time.Now().Add(-time.Second)
			c.detail.RefundUntil = &x
		}},
		{"closed", func(_ *testRepo, _ *testOrders, c *testConnection) { x := time.Now(); c.detail.RefundClosedAt = &x }},
		{"direct", func(_ *testRepo, _ *testOrders, c *testConnection) { c.detail.FulfillmentMode = "DIRECT" }},
		{"not external", func(_ *testRepo, _ *testOrders, c *testConnection) { c.detail.External = false }},
		{"declined", func(_ *testRepo, _ *testOrders, c *testConnection) { c.detail.State = "DECLINED" }},
		{"wrong uuid", func(_ *testRepo, _ *testOrders, c *testConnection) { c.detail.OrderNo = "other" }},
		{"wrong local", func(r *testRepo, _ *testOrders, _ *testConnection) { r.order.LocalOrderID = 77 }},
		{"parent", func(_ *testRepo, o *testOrders, _ *testConnection) { o.local.Children = []pd.LocalOrder{{ID: 6}} }},
		{"multiple products", func(_ *testRepo, o *testOrders, _ *testConnection) {
			o.local.Items = append(o.local.Items, pd.LocalOrderItem{})
		}},
		{"unpaid local", func(_ *testRepo, o *testOrders, _ *testConnection) { o.local.Status = "pending" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r, o, c := fixture()
			tt.alter(r, o, c)
			_, err := s.RequestSupplierRefund(context.Background(), 5, "case-1")
			if err == nil || c.posts != 0 {
				t.Fatalf("ineligible mutation err=%v posts=%d", err, c.posts)
			}
		})
	}
}

func TestSupplierRefundPreflightFailureNeverClaimsOrMutates(t *testing.T) {
	s, r, _, c := fixture()
	c.getErr = errors.New("unavailable")
	if _, err := s.RequestSupplierRefund(context.Background(), 5, "case-1"); err == nil {
		t.Fatal("expected error")
	}
	if r.order.SupplierRefundAttemptedAt != nil || c.posts != 0 {
		t.Fatal("preflight failure caused attempt")
	}
}
