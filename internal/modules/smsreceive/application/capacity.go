package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/google/uuid"
)

func (s *Service) Capacity() (*contract.CapacityView, error) {
	p, err := s.store.Capacity(false)
	if err != nil {
		return nil, err
	}
	v := &contract.CapacityView{BlockedReason: "capacity_unavailable"}
	if p == nil {
		return v, nil
	}
	h, c, err := s.store.AllocationTotals()
	if err != nil {
		return nil, err
	}
	v.HeldUses, v.CommittedUses = h, c
	v.ProviderRemaining, v.ProviderAvailable, v.ProviderReserved, v.SyncedAt = p.ProviderRemaining, p.ProviderAvailable, p.ProviderReserved, p.SyncedAt
	cfg, err := s.store.Settings()
	if err != nil {
		return nil, err
	}
	v.Ready = p.Initialized && p.Error == "" && p.SyncedAt != nil && !p.SyncedAt.After(s.now().Add(time.Second)) && s.now().Sub(*p.SyncedAt) <= 45*time.Second && cfg != nil && cfg.Enabled && hash(cfg.APIKeyEncrypted) == p.KeyFingerprint
	if v.Ready {
		v.AvailableUses = max(0, p.LimitUses-h-c)
		v.BlockedReason = ""
		if v.AvailableUses == 0 {
			v.BlockedReason = "capacity_exhausted"
		}
	}
	return v, nil
}

func (s *Service) EnsureCapacity(ctx context.Context) error {
	v, err := s.Capacity()
	if err != nil {
		return err
	}
	if v.Ready && v.SyncedAt != nil && s.now().Sub(*v.SyncedAt) < 15*time.Second {
		return nil
	}
	_, err = s.SyncCapacity(ctx)
	if errors.Is(err, contract.ErrBusy) {
		current, e := s.Capacity()
		if e != nil {
			return e
		}
		if current.Ready {
			return nil
		}
		return contract.ErrCapacityUnavailable
	}
	return err
}

// SyncCapacity never holds a database transaction while calling the provider.
// Raising the ceiling is allowed only when no local lease can still settle and
// the confirmed charge watermark stayed unchanged throughout the request.
func (s *Service) SyncCapacity(ctx context.Context) (*contract.CapacityView, error) {
	p, cfg, err := s.provider(true)
	if err != nil {
		return nil, err
	}
	token := uuid.NewString()
	var chargedBefore int
	var busyBefore bool
	var initialize bool
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		pool, e := tx.Capacity(true)
		if e != nil {
			return e
		}
		if pool == nil {
			pool = &domain.Capacity{ID: 1}
		}
		if pool.SyncUntil != nil && pool.SyncUntil.After(s.now()) {
			return contract.ErrBusy
		}
		initialize = !pool.Initialized
		chargedBefore, e = chargedUses(tx)
		if e != nil {
			return e
		}
		busyBefore, e = tx.HasUnsettledLeases()
		if e != nil {
			return e
		}
		until := s.now().Add(25 * time.Second)
		pool.SyncToken, pool.SyncUntil, pool.UpdatedAt = token, &until, s.now()
		return tx.SaveCapacity(pool)
	})
	if err != nil {
		return nil, err
	}
	var legacy []contract.CapacityOrder
	if initialize {
		if reader, ok := s.orders.(contract.CapacityOrderReader); ok {
			legacy, err = reader.ReadCapacityOrders(ctx)
		}
	}
	var result *contract.ProviderAccount
	if err == nil {
		timeout, cancel := context.WithTimeout(ctx, 20*time.Second)
		result, err = p.Me(timeout)
		cancel()
	}
	upErr := err
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		pool, e := tx.Capacity(true)
		if e != nil {
			return e
		}
		if pool == nil || pool.SyncToken != token {
			return contract.ErrConflict
		}
		pool.SyncUntil, pool.SyncToken, pool.UpdatedAt = nil, "", s.now()
		current, e := tx.Settings()
		if e != nil {
			return e
		}
		if upErr != nil || current == nil || current.APIKeyEncrypted != cfg.APIKeyEncrypted || result == nil || result.RemainingUses == nil || result.AvailableUses == nil || result.ReservedUses == nil || *result.RemainingUses < 0 || *result.ReservedUses < 0 || *result.AvailableUses < 0 || *result.RemainingUses != *result.AvailableUses+*result.ReservedUses {
			pool.Error = "capacity_unavailable"
			retry := s.now().Add(15 * time.Second)
			pool.SyncUntil = &retry
			return tx.SaveCapacity(pool)
		}
		charged, e := chargedUses(tx)
		if e != nil {
			return e
		}
		busy, e := tx.HasUnsettledLeases()
		if e != nil {
			return e
		}
		if !pool.Initialized {
			if e = s.bootstrapCapacity(tx, legacy); e != nil {
				return e
			}
		}
		// Reserved provider units may belong to another integration. Conservatively
		// exclude them until final receipts remove ambiguity; never count available
		// returning after a release as newly funded inventory.
		ceiling := *result.RemainingUses - *result.ReservedUses + charged
		if !pool.Initialized || (!busyBefore && !busy && chargedBefore == charged) || ceiling < pool.LimitUses {
			pool.LimitUses = ceiling
		}
		pool.Initialized, pool.Error, pool.KeyFingerprint = true, "", hash(cfg.APIKeyEncrypted)
		pool.ProviderRemaining, pool.ProviderAvailable, pool.ProviderReserved = *result.RemainingUses, *result.AvailableUses, *result.ReservedUses
		now := s.now()
		pool.SyncedAt = &now
		return tx.SaveCapacity(pool)
	})
	if err != nil {
		return nil, err
	}
	v, err := s.Capacity()
	if err != nil {
		return nil, err
	}
	if !v.Ready {
		return v, contract.ErrCapacityUnavailable
	}
	return v, nil
}

func chargedUses(tx contract.Store) (int, error) {
	rows, err := tx.AllGrants()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, g := range rows {
		n += g.ChargedUses
	}
	return n, nil
}

func (s *Service) bootstrapCapacity(tx contract.Store, orders []contract.CapacityOrder) error {
	put := func(a *domain.Allocation) error {
		old, e := tx.Allocation(a.Reference, true)
		if e != nil {
			return e
		}
		if old != nil {
			return nil
		}
		a.CreatedAt, a.UpdatedAt = s.now(), s.now()
		return tx.SaveAllocation(a)
	}
	deliveries, err := tx.AllDeliveries()
	if err != nil {
		return err
	}
	for _, d := range deliveries {
		state := "committed"
		if d.Revoked {
			state = "released"
		}
		if err = put(&domain.Allocation{Reference: fmt.Sprintf("order:%d", d.OrderID), OrderID: d.OrderID, UserID: d.UserID, Uses: d.Uses, State: state}); err != nil {
			return err
		}
	}
	cards, err := tx.AllCards()
	if err != nil {
		return err
	}
	for _, c := range cards {
		if c.OrderID != 0 {
			continue
		}
		state := "committed"
		if c.Status == "disabled" && c.VoidedUses == 0 {
			state = "released"
		}
		// A partially consumed voided card still backs its historical charges.
		// Only unused credits were returned; dropping the full allocation would
		// add those charged units to the sellable pool again after a rebuild.
		if err = put(&domain.Allocation{Reference: fmt.Sprintf("card:%d", c.ID), Uses: c.Uses, ReturnedUses: c.RefundedUses + c.VoidedUses, State: state}); err != nil {
			return err
		}
	}
	// Legacy standalone grants are backed even if no card/delivery row exists.
	grants, err := tx.AllGrants()
	if err != nil {
		return err
	}
	for _, g := range grants {
		if g.OrderID != 0 || len(g.Source) >= 5 && g.Source[:5] == "card:" {
			continue
		}
		state := "committed"
		if g.Revoked {
			state = "released"
		}
		if err = put(&domain.Allocation{Reference: fmt.Sprintf("grant:%d", g.ID), UserID: g.UserID, Uses: g.Uses, ReturnedUses: g.RefundedUses, State: state}); err != nil {
			return err
		}
	}
	for _, o := range orders {
		uses := 0
		for _, i := range o.Items {
			uses += i.Uses * i.Quantity
		}
		if uses <= 0 {
			continue
		}
		state := "held"
		if o.Paid {
			state = "committed"
		}
		if err = put(&domain.Allocation{Reference: fmt.Sprintf("order:%d", o.OrderID), OrderID: o.OrderID, UserID: o.UserID, Uses: uses, State: state, ExpiresAt: o.ExpiresAt}); err != nil {
			return err
		}
	}
	return nil
}
