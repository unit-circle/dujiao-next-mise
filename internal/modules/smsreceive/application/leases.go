package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/google/uuid"
)

// Start reserves a local use before requesting a short-lived number. The
// provider key is persisted with that reservation and reused after any crash.
func (s *Service) Start(ctx context.Context, userID uint, key string) (*contract.LeaseView, error) {
	if userID == 0 {
		return nil, contract.ErrInvalid
	}
	rk, err := requestKey(userID, "create", key)
	if err != nil {
		return nil, err
	}
	existing, err := s.store.LeaseByRequest(rk)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return s.Refresh(ctx, userID, existing.ID)
	}
	p, cfg, err := s.provider(true)
	if err != nil {
		return nil, err
	}
	grants, err := s.store.Grants(userID, false)
	if err != nil {
		return nil, err
	}
	eligible := map[uint]bool{}
	for _, g := range grants {
		if !g.Revoked && g.Uses-g.ReservedUses-g.ChargedUses-g.FrozenUses-g.RefundedUses > 0 {
			if e := s.checkSource(ctx, g.OrderID); e == nil {
				eligible[g.ID] = true
			}
		}
	}
	var id string
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(0); e != nil {
			return e
		}
		current, e := tx.Settings()
		if e != nil {
			return e
		}
		if current == nil || !current.Enabled || current.APIKeyEncrypted != cfg.APIKeyEncrypted {
			return contract.ErrDisabled
		}
		if e = tx.LockUser(userID); e != nil {
			return e
		}
		old, e := tx.LeaseByRequest(rk)
		if e != nil {
			return e
		}
		if old != nil {
			id = old.ID
			return nil
		}
		rows, e := tx.Grants(userID, false)
		if e != nil {
			return e
		}
		var chosen *domain.Grant
		for _, row := range rows {
			if !eligible[row.ID] || row.Revoked || row.Uses-row.ReservedUses-row.ChargedUses-row.FrozenUses-row.RefundedUses < 1 {
				continue
			}
			if row.OrderID != 0 {
				d, e := tx.Delivery(row.OrderID, true)
				if e != nil {
					return e
				}
				if d == nil || d.Revoked {
					continue
				}
			}
			g, e := tx.Grant(row.ID, true)
			if e != nil {
				return e
			}
			if g != nil && !g.Revoked && g.Uses-g.ReservedUses-g.ChargedUses-g.FrozenUses-g.RefundedUses > 0 {
				chosen = g
				break
			}
		}
		if chosen == nil {
			return contract.ErrNoUses
		}
		now := s.now()
		chosen.ReservedUses++
		chosen.UpdatedAt = now
		if e = tx.SaveGrant(chosen); e != nil {
			return e
		}
		id = uuid.NewString()
		op := &domain.Operation{ID: uuid.NewString(), LeaseID: id, UserID: userID, RequestKey: rk, ProviderKey: "sr-create-" + uuid.NewString(), Action: "create", State: "pending", CreatedAt: now, UpdatedAt: now}
		l := &domain.Lease{ID: id, UserID: userID, GrantID: chosen.ID, RequestKey: rk, Status: "creating", AccountingState: "reserved", PendingAction: "create", OperationID: op.ID, CostPerUse: current.CostPerUse, CreatedAt: now, UpdatedAt: now}
		if e = tx.CreateLease(l); e != nil {
			return e
		}
		if e = tx.CreateOperation(op); e != nil {
			return e
		}
		return s.log(tx, "lease:"+id+":reserve", "lease_reserved", userID, chosen.OrderID, id, 1)
	})
	if err != nil {
		return nil, err
	}
	return s.execute(ctx, userID, id, p)
}

func (s *Service) Control(ctx context.Context, userID uint, id, action, key string) (*contract.LeaseView, error) {
	if userID == 0 || (action != "change" && action != "release") {
		return nil, contract.ErrInvalid
	}
	rk, err := requestKey(userID, action+":"+id, key)
	if err != nil {
		return nil, err
	}
	p, _, err := s.provider(false)
	if err != nil {
		return nil, err
	}
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(userID); e != nil {
			return e
		}
		l, e := tx.Lease(id, userID, true)
		if e != nil {
			return e
		}
		if l == nil {
			return contract.ErrNotFound
		}
		old, e := tx.OperationByRequest(rk)
		if e != nil {
			return e
		}
		if old != nil {
			if old.LeaseID != id || old.Action != action {
				return contract.ErrConflict
			}
			return nil
		}
		now := s.now()
		if l.PendingAction != "" || locked(l.RefreshLockUntil, now) {
			return contract.ErrBusy
		}
		if l.AccountingState != "reserved" || l.ProviderJobID == nil || l.LeaseGeneration == nil || l.ExecutionGeneration == nil {
			return contract.ErrConflict
		}
		if (action == "change" && (!l.CanChange || l.HadSMS || l.SMSCode != "" || l.CodeReceivedAt != nil)) || (action == "release" && !l.CanRelease) {
			return contract.ErrConflict
		}
		op := &domain.Operation{ID: uuid.NewString(), LeaseID: id, UserID: userID, RequestKey: rk, ProviderKey: "sr-" + action + "-" + uuid.NewString(), Action: action, State: "pending", LeaseGeneration: l.LeaseGeneration, ExecutionGeneration: l.ExecutionGeneration, CreatedAt: now, UpdatedAt: now}
		if e = tx.CreateOperation(op); e != nil {
			return e
		}
		l.OperationID = op.ID
		l.PendingAction = action
		l.UpdatedAt = now
		if e = tx.SaveLease(l); e != nil {
			return e
		}
		return s.log(tx, "operation:"+op.ID+":requested", "lease_"+action+"_requested", userID, 0, id, 0)
	})
	if err != nil {
		return nil, err
	}
	return s.execute(ctx, userID, id, p)
}

func locked(until *time.Time, now time.Time) bool { return until != nil && until.After(now) }
func delay(seconds int) time.Duration {
	if seconds < 5 {
		seconds = 5
	}
	if seconds > 86400 {
		seconds = 86400
	}
	return time.Duration(seconds) * time.Second
}

func (s *Service) execute(ctx context.Context, userID uint, id string, p contract.Provider) (*contract.LeaseView, error) {
	var op *domain.Operation
	var lease *domain.Lease
	err := s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(userID); e != nil {
			return e
		}
		l, e := tx.Lease(id, userID, true)
		if e != nil {
			return e
		}
		if l == nil {
			return contract.ErrNotFound
		}
		lease = l
		if l.PendingAction == "" {
			return nil
		}
		o, e := tx.Operation(l.OperationID, true)
		if e != nil {
			return e
		}
		if o == nil {
			return contract.ErrConflict
		}
		now := s.now()
		if o.State == "done" || o.State == "waiting" || locked(o.LockedUntil, now) || o.NextAttemptAt.After(now) || locked(l.RefreshLockUntil, now) {
			return nil
		}
		until := now.Add(time.Minute)
		// A process may have died after the previous request reached upstream.
		// Its later 401/429 cannot prove that first request did nothing.
		if o.State == "running" || o.State == "unknown" {
			o.Uncertain = true
		}
		o.State = "running"
		o.LockedUntil = &until
		o.UpdatedAt = now
		l.RefreshLockUntil = &until
		l.UpdatedAt = now
		if e = tx.SaveOperation(o); e != nil {
			return e
		}
		if e = tx.SaveLease(l); e != nil {
			return e
		}
		op = o
		return nil
	})
	if err != nil {
		return nil, err
	}
	if op == nil {
		return s.GetLease(userID, id)
	}
	requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var result *contract.ProviderLease
	switch op.Action {
	case "create":
		result, err = p.Create(requestCtx, op.ProviderKey)
	case "change", "release":
		if lease.ProviderJobID == nil {
			err = contract.ErrConflict
			break
		}
		control := contract.ControlRequest{LeaseGeneration: op.LeaseGeneration, ExecutionGeneration: op.ExecutionGeneration}
		if op.Action == "change" {
			result, err = p.Change(requestCtx, *lease.ProviderJobID, op.ProviderKey, control)
		} else {
			result, err = p.Release(requestCtx, *lease.ProviderJobID, op.ProviderKey, control)
		}
	default:
		err = contract.ErrInvalid
	}
	if e := s.applyResult(userID, id, op.ID, result, err); e != nil {
		return nil, e
	}
	return s.GetLease(userID, id)
}

// Refresh is a mutation route because it can resume an unconfirmed operation
// using its original key. GET routes only return locally stored information.
func (s *Service) Refresh(ctx context.Context, userID uint, id string) (*contract.LeaseView, error) {
	if userID == 0 {
		return nil, contract.ErrInvalid
	}
	l, err := s.store.Lease(id, userID, false)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, contract.ErrNotFound
	}
	if (l.AccountingState == "charged" && l.PendingAction == "" && l.SMSCode != "") || l.AccountingState == "released" {
		return s.GetLease(userID, id)
	}
	p, _, err := s.provider(false)
	if err != nil {
		return nil, err
	}
	if l.PendingAction != "" {
		o, e := s.store.Operation(l.OperationID, false)
		if e != nil {
			return nil, e
		}
		if o == nil {
			return nil, contract.ErrConflict
		}
		// With a known job, reconcile an uncertain control via GET first. A 409
		// may mean an SMS won the race, so blindly replaying POST would lock the
		// customer into an endless conflict without ever retrieving their code.
		checkControl := o.Action != "create" && (o.State == "unknown" || o.State == "running")
		if o.State != "waiting" && o.State != "done" && !checkControl {
			return s.execute(ctx, userID, id, p)
		}
	}
	var job string
	var opID string
	claimed := false
	err = s.store.WithinTransaction(func(tx contract.Store) error {
		if e := tx.LockUser(userID); e != nil {
			return e
		}
		row, e := tx.Lease(id, userID, true)
		if e != nil {
			return e
		}
		if row == nil {
			return contract.ErrNotFound
		}
		now := s.now()
		if row.NextRefreshAt.After(now) || locked(row.RefreshLockUntil, now) {
			return nil
		}
		if row.ProviderJobID == nil {
			return nil
		}
		until := now.Add(time.Minute)
		row.RefreshLockUntil = &until
		row.NextRefreshAt = now.Add(5 * time.Second)
		row.UpdatedAt = now
		job = *row.ProviderJobID
		opID = row.OperationID
		claimed = true
		return tx.SaveLease(row)
	})
	if err != nil {
		return nil, err
	}
	if !claimed {
		return s.GetLease(userID, id)
	}
	requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, upErr := p.Get(requestCtx, job)
	if err = s.applyResult(userID, id, opID, result, upErr, true); err != nil {
		return nil, err
	}
	return s.GetLease(userID, id)
}

func (s *Service) applyResult(userID uint, id, opID string, r *contract.ProviderLease, upErr error, fromRead ...bool) error {
	return s.store.WithinTransaction(func(tx contract.Store) error {
		if err := tx.LockUser(0); err != nil {
			return err
		}
		if err := tx.LockUser(userID); err != nil {
			return err
		}
		l, err := tx.Lease(id, userID, true)
		if err != nil {
			return err
		}
		if l == nil {
			return contract.ErrNotFound
		}
		op, err := tx.Operation(opID, true)
		if err != nil {
			return err
		}
		if op == nil {
			return contract.ErrConflict
		}
		if l.OperationID != opID {
			return nil
		}
		now := s.now()
		l.RefreshLockUntil = nil
		op.LockedUntil = nil
		l.UpdatedAt = now
		op.UpdatedAt = now
		if upErr != nil || r == nil {
			l.CanChange = false
			l.CanRelease = false
			code, retry, pending := safeProviderError(upErr)
			l.Error = code
			l.NextRefreshAt = now.Add(delay(retry))
			op.NextAttemptAt = l.NextRefreshAt
			// A rejected create with no upstream job can safely return its local hold.
			// Transport errors and all ambiguous outcomes keep both hold and key.
			definitive := op.Action == "create" && l.ProviderJobID == nil && !op.Uncertain && !pending && definitiveCreateRejection(code)
			if pending {
				op.Uncertain = true
			}
			if definitive {
				q := false
				l.QuotaCharged = &q
				if err = s.settle(tx, l, false); err != nil {
					return err
				}
				l.Status = "failed"
				l.PendingAction = ""
				op.State = "done"
			} else {
				if op.State != "waiting" && op.State != "done" {
					op.State = "unknown"
				}
				l.Status = "pending"
			}
			if err = tx.SaveOperation(op); err != nil {
				return err
			}
			return tx.SaveLease(l)
		}
		if r.JobID != "" && l.ProviderJobID != nil && *l.ProviderJobID != r.JobID {
			return contract.ErrConflict
		}
		if l.ProviderJobID == nil && r.JobID != "" {
			job := r.JobID
			l.ProviderJobID = &job
		}
		if r.SMSCode != "" || r.CodeReceivedAt != nil {
			l.HadSMS = true
		}
		// A true charge is monotonic even if an older phone-generation response
		// arrives later. A false/missing field can never undo a confirmed charge.
		if r.QuotaCharged != nil && *r.QuotaCharged {
			q := true
			l.QuotaCharged = &q
			if err = s.settle(tx, l, true); err != nil {
				return err
			}
		} else if l.QuotaCharged == nil && r.QuotaCharged != nil {
			q := false
			l.QuotaCharged = &q
		}
		stale := older(r.LeaseGeneration, l.LeaseGeneration) || older(r.ExecutionGeneration, l.ExecutionGeneration)
		missingGeneration := l.LeaseGeneration != nil && r.LeaseGeneration == nil || l.ExecutionGeneration != nil && r.ExecutionGeneration == nil
		trusted := !stale && !missingGeneration
		if trusted {
			if newer(r.LeaseGeneration, l.LeaseGeneration) || newer(r.ExecutionGeneration, l.ExecutionGeneration) {
				l.Phone = ""
				l.PhoneReady = false
				l.SMSCode = ""
				l.CodeReceivedAt = nil
				l.ExpiresAt = nil
			}
			l.PhoneReady = r.PhoneReady
			if r.PhoneNumber != "" {
				l.Phone = r.PhoneNumber
			}
			if r.SMSCode != "" {
				l.SMSCode = r.SMSCode
			}
			if r.CodeReceivedAt != nil {
				l.CodeReceivedAt = r.CodeReceivedAt
			}
			if r.ExpiresAt != nil {
				l.ExpiresAt = r.ExpiresAt
			}
			if r.LeaseGeneration != nil {
				l.LeaseGeneration = r.LeaseGeneration
			}
			if r.ExecutionGeneration != nil {
				l.ExecutionGeneration = r.ExecutionGeneration
			}
			l.CanChange = r.CanChange != nil && *r.CanChange
			l.CanRelease = r.CanRelease != nil && *r.CanRelease
			if r.SettlementFinal && r.QuotaCharged != nil && !*r.QuotaCharged && !r.Pending && !l.HadSMS && l.SMSCode == "" && l.CodeReceivedAt == nil && l.AccountingState == "reserved" {
				if err = s.settle(tx, l, false); err != nil {
					return err
				}
			}
		}
		l.Error = ""
		if r.Pending || !trusted {
			l.CanChange = false
			l.CanRelease = false
		}
		if !trusted {
			l.Error = "state_unconfirmed"
		}
		l.NextRefreshAt = now.Add(delay(r.RetryAfterSeconds))
		op.NextAttemptAt = l.NextRefreshAt
		complete := !r.Pending && trusted && ((op.Action == "create" && l.ProviderJobID != nil) || (op.Action == "change" && newer(r.LeaseGeneration, op.LeaseGeneration)) || (op.Action == "release" && r.SettlementFinal))
		retryControl := len(fromRead) > 0 && fromRead[0] && (op.State == "unknown" || op.State == "running") && op.Action != "create" && trusted && !r.Pending && !l.HadSMS && l.AccountingState == "reserved" && sameGeneration(r.LeaseGeneration, op.LeaseGeneration) && sameGeneration(r.ExecutionGeneration, op.ExecutionGeneration) && ((op.Action == "change" && l.CanChange) || (op.Action == "release" && l.CanRelease))
		if complete || l.AccountingState == "released" {
			op.State = "done"
			l.PendingAction = ""
		} else if retryControl {
			op.State = "pending"
			op.Uncertain = true
		} else if op.State != "done" {
			op.State = "waiting"
		}
		switch {
		case l.SMSCode != "" || l.CodeReceivedAt != nil:
			l.Status = "received"
		case l.AccountingState == "released":
			l.Status = terminalStatus(r.Status)
		case l.PendingAction != "" || r.Pending || !trusted:
			l.Status = "pending"
		case l.Phone != "" && l.PhoneReady:
			l.Status = "waiting"
		default:
			l.Status = "pending"
		}
		if l.AccountingState == "charged" {
			l.CanChange = false
			l.CanRelease = false
			if l.SMSCode != "" {
				op.State = "done"
				l.PendingAction = ""
			}
		}
		// An expiry is only a UI fact. It is not proof that a late SMS cannot charge.
		if l.AccountingState == "reserved" && l.ExpiresAt != nil && !l.ExpiresAt.After(now) && l.SMSCode == "" {
			l.Status = "pending"
			l.Error = "settlement_pending"
		}
		if err = tx.SaveOperation(op); err != nil {
			return err
		}
		return tx.SaveLease(l)
	})
}

func (s *Service) settle(tx contract.Store, l *domain.Lease, charged bool) error {
	if charged && l.AccountingState == "charged" || !charged && l.AccountingState != "reserved" {
		return nil
	}
	g, err := tx.Grant(l.GrantID, true)
	if err != nil {
		return err
	}
	if g == nil {
		return contract.ErrConflict
	}
	if l.AccountingState == "reserved" {
		if g.ReservedUses < 1 {
			return contract.ErrConflict
		}
		g.ReservedUses--
	}
	kind := "lease_released"
	suffix := "released"
	if charged {
		g.ChargedUses++
		l.AccountingState = "charged"
		kind = "lease_charged"
		suffix = "charged"
	} else {
		l.AccountingState = "released"
	}
	g.UpdatedAt = s.now()
	if err = tx.SaveGrant(g); err != nil {
		return err
	}
	return s.log(tx, "lease:"+l.ID+":"+suffix, kind, l.UserID, g.OrderID, l.ID, 1)
}
func older(a, b *int64) bool          { return a != nil && b != nil && *a < *b }
func newer(a, b *int64) bool          { return a != nil && b != nil && *a > *b }
func sameGeneration(a, b *int64) bool { return a != nil && b != nil && *a == *b }
func terminalStatus(status string) string {
	switch strings.ToLower(status) {
	case "expired", "timeout":
		return "expired"
	case "failed", "error":
		return "failed"
	default:
		return "released"
	}
}
func definitiveCreateRejection(code string) bool {
	switch code {
	case "invalid_request", "authentication_failed", "insufficient_quota", "provider_paused", "rate_limited", "invalid_configuration":
		return true
	}
	return false
}
func safeProviderError(err error) (string, int, bool) {
	var pe *contract.ProviderError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "invalid_configuration", "invalid_request", "request_cancelled", "request_unconfirmed", "invalid_response", "authentication_failed", "insufficient_quota", "not_found", "state_conflict", "provider_paused", "rate_limited", "redirect_blocked", "upstream_error":
			return pe.Code, pe.RetryAfterSeconds, pe.Pending
		}
	}
	return "request_unconfirmed", 5, true
}

func (s *Service) ListLeases(f contract.ListFilter) ([]contract.LeaseView, int64, error) {
	rows, n, err := s.store.ListLeases(f)
	if err != nil {
		return nil, 0, err
	}
	out := make([]contract.LeaseView, 0, len(rows))
	for i := range rows {
		out = append(out, s.leaseView(&rows[i]))
	}
	return out, n, nil
}
func (s *Service) ListLogs(f contract.ListFilter) ([]domain.Log, int64, error) {
	return s.store.ListLogs(f)
}

// Reconcile resumes persisted operations after a restart. The caller controls
// scheduling; no process-local goroutine or paid request runs automatically here.
func (s *Service) Reconcile(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	processed := 0
	rows, err := s.store.DueLeases(s.now(), limit)
	if err != nil {
		return 0, err
	}
	for _, l := range rows {
		if err := ctx.Err(); err != nil {
			return processed, err
		}
		if _, err = s.Refresh(ctx, l.UserID, l.ID); err != nil {
			return processed, fmt.Errorf("sms receive reconcile: %w", err)
		}
		processed++
	}
	return processed, nil
}
