package orderwiring

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	oc "github.com/dujiao-next/internal/modules/order/contract"
	od "github.com/dujiao-next/internal/modules/order/domain"
	sitecontract "github.com/dujiao-next/internal/modules/siteconnection/contract"
	"github.com/dujiao-next/internal/shared/misequote"
)

type ownedOrderStub struct {
	oc.Store
	order *od.Order
}

func (s ownedOrderStub) GetByOrderNoAndUser(no string, uid uint) (*od.Order, error) {
	if s.order == nil || s.order.UserID != uid || s.order.OrderNo != no {
		return nil, nil
	}
	return s.order, nil
}
func TestDirectDeliveryOwnershipBeforeSupplierAccess(t *testing.T) {
	no := "MQaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	owner := &od.Order{ID: 1, UserID: 10, OrderNo: no, Children: []od.Order{{ID: 2, UserID: 10, OrderNo: no + "-01"}}}
	// Supplier and procurement repositories are intentionally absent. These
	// requests must be denied before any supplier or procurement access.
	g := directGateway{&container.Container{OrderStore: ownedOrderStub{order: owner}}}
	if _, _, _, err := g.ownedDirectOrder(11, no); err == nil {
		t.Fatal("another user read the order")
	}
	resellerID := uint(5)
	owner.ResellerID = &resellerID
	if _, _, _, err := g.ownedDirectOrder(10, no); err == nil {
		t.Fatal("reseller order crossed main-store boundary")
	}
}

type codexRefs struct {
	sitecontract.Repository
	mu     sync.Mutex
	values map[string]string
}

func (r *codexRefs) EnsureSupplierRef(connection uint, kind, key, value string) (uint, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := fmt.Sprintf("%d/%s/%s", connection, kind, key)
	if stored, exists := r.values[index]; exists {
		return 99, stored, nil
	}
	r.values[index] = value
	return 99, value, nil
}
func (r *codexRefs) SupplierRefByID(uint, string, uint) (string, error)    { return "", nil }
func (r *codexRefs) SupplierRefByKey(uint, string, string) (string, error) { return "", nil }

func TestCustomCodexBindingRetriesKeepOneOwnerAndSelection(t *testing.T) {
	refs := &codexRefs{values: map[string]string{}}
	g := directGateway{&container.Container{SiteConnectionRepo: refs}}
	target := oc.DirectTarget{ConnectionID: 3, ProductID: 22, SKUID: 50, SKU: misequote.CodexCustomSKU, CodexCredits: 750, CodexPricing: misequote.NewCodexPricing(), Retail: "222.08"}
	quote := misequote.Quote{ConnectionID: 3, ID: "synthetic-custom-quote", SKU: misequote.CodexCustomSKU, CodexCredits: 750, CodexPricing: misequote.NewCodexPricing(), Total: "3100", Currency: "USD", CNYRate: "6.68", ExpiresAt: time.Now().Add(time.Minute)}
	var wg sync.WaitGroup
	results := make(chan misequote.Binding, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			binding, err := g.Bind(target, 10, quote)
			if err != nil {
				t.Errorf("concurrent retry failed: %v", err)
				return
			}
			results <- binding
		}()
	}
	wg.Wait()
	close(results)
	for binding := range results {
		if !binding.AutoRefundOnRelease || binding.UserID != 10 || binding.Quote.CodexCredits != 750 || binding.Retail != "222.08" || binding.ChildOrderNo() != (misequote.Binding{Quote: quote}).ChildOrderNo() {
			t.Fatalf("binding changed: %+v", binding)
		}
	}
	if len(refs.values) != 3 {
		t.Fatalf("retry wrote duplicate refs: %d", len(refs.values))
	}
	if _, err := g.Bind(target, 11, quote); err == nil {
		t.Fatal("quote rebound to another buyer")
	}
	target.CodexCredits = 1250
	quote.CodexCredits = 1250
	if _, err := g.Bind(target, 10, quote); err == nil {
		t.Fatal("accepted quote rebound to different credits")
	}
	target.CodexCredits = 750
	quote.CodexCredits = 750
	target.Retail = "999.00"
	if _, err := g.Bind(target, 10, quote); err == nil {
		t.Fatal("accepted custom retail changed")
	}
}

func TestLegacyBindingCannotOptInOnRetry(t *testing.T) {
	refs := &codexRefs{values: map[string]string{}}
	g := directGateway{&container.Container{SiteConnectionRepo: refs}}
	q := misequote.Quote{ConnectionID: 3, ID: "before-release", SKU: "sample", Currency: "CNY", Total: "1000", ExpiresAt: time.Now().Add(time.Minute)}
	target := oc.DirectTarget{ConnectionID: 3, ProductID: 44, SKUID: 5, SKU: q.SKU, Retail: "12.00"}
	legacy := misequote.Binding{Quote: q, ProductID: 44, SKUID: 5, UserID: 1, UpstreamSKUID: 99, Retail: "12.00"}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	refs.values["3/direct_order/"+legacy.ChildOrderNo()] = string(raw)
	retry, err := g.Bind(target, 1, q)
	if err != nil || retry.AutoRefundOnRelease {
		t.Fatalf("legacy eligibility changed on retry: %v", err)
	}
}
