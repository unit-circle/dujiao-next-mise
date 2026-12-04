package application

import (
	"context"
	"errors"
	"github.com/dujiao-next/internal/modules/accountteam/contract"
	team "github.com/dujiao-next/internal/modules/accountteam/domain"
	"testing"
	"time"
)

type authFake struct {
	err   error
	calls int
}

func (a *authFake) RequireRecent(context.Context, uint, uint, string) error { a.calls++; return a.err }

type directoryFake struct{ account *contract.Account }

func (d directoryFake) ByID(uint) (*contract.Account, error)      { return d.account, nil }
func (d directoryFake) ByEmail(string) (*contract.Account, error) { return d.account, nil }

type storeFake struct {
	contract.Store
	calls  int
	invite contract.InviteInput
}

func (s *storeFake) CreateTeam(context.Context, uint, string, time.Time) (*team.Team, error) {
	s.calls++
	return &team.Team{}, nil
}
func (s *storeFake) Invite(_ context.Context, in contract.InviteInput) (*team.Member, error) {
	s.calls++
	s.invite = in
	return &team.Member{}, nil
}
func (s *storeFake) Accept(context.Context, uint, string, string, time.Time) (*team.Member, error) {
	s.calls++
	return &team.Member{}, nil
}
func (s *storeFake) UpdateMember(context.Context, uint, uint, contract.MemberPatch, time.Time) (*team.Member, error) {
	s.calls++
	return &team.Member{}, nil
}
func TestManagementRequiresLiveRecentStrongAuthentication(t *testing.T) {
	store := &storeFake{}
	auth := &authFake{err: errors.New("expired or weak session")}
	svc := New(store, directoryFake{}, auth)
	ctx := context.Background()
	for _, call := range []func() error{
		func() error { _, e := svc.Create(ctx, 1, 0, "synthetic", "Team"); return e },
		func() error { _, e := svc.Invite(ctx, 1, 0, "synthetic", "member@example.test", "10", true); return e },
		func() error { _, e := svc.Accept(ctx, 1, 0, "synthetic", "anything"); return e },
		func() error { _, e := svc.Update(ctx, 1, 0, "synthetic", 1, "10", true, true, 1); return e },
	} {
		if e := call(); !errors.Is(e, contract.ErrRecentAuthentication) {
			t.Fatal(e)
		}
	}
	if store.calls != 0 || auth.calls != 4 {
		t.Fatalf("weak auth reached store: %d/%d", store.calls, auth.calls)
	}
	auth.err = nil
	if _, e := svc.Create(ctx, 1, 9, "synthetic", "Team"); !errors.Is(e, contract.ErrForbidden) {
		t.Fatalf("reseller accepted: %v", e)
	}
	if store.calls != 0 || auth.calls != 4 {
		t.Fatal("tenant guard must run before identity validation")
	}
}
func TestInviteRequiresVerifiedExistingDifferentAccountAndExactLimit(t *testing.T) {
	for _, raw := range []string{"-1", "1.001", "NaN", "1e3", "9999999999"} {
		if _, e := parseLimit(raw); e == nil {
			t.Fatalf("invalid ceiling accepted: %s", raw)
		}
	}
	for _, account := range []*contract.Account{nil, {ID: 1, Active: true, Verified: true}, {ID: 2, Active: false, Verified: true}, {ID: 2, Active: true, Verified: false}} {
		store := &storeFake{}
		svc := New(store, directoryFake{account}, &authFake{})
		if _, e := svc.Invite(context.Background(), 1, 0, "synthetic", "member@example.test", "100.00", true); !errors.Is(e, contract.ErrInvalid) || store.calls != 0 {
			t.Fatalf("invalid account invited: %v", e)
		}
	}
	store := &storeFake{}
	svc := New(store, directoryFake{&contract.Account{ID: 2, Email: "member@example.test", Active: true, Verified: true}}, &authFake{})
	_, e := svc.Invite(context.Background(), 1, 0, "synthetic", "MEMBER@example.test", "100.01", true)
	if e != nil {
		t.Fatal(e)
	}
	if store.invite.OwnerID != 1 || store.invite.UserID != 2 || store.invite.SpendLimit.String() != "100.01" || store.invite.ExpiresAt.Sub(store.invite.Now) != 7*24*time.Hour {
		t.Fatalf("invite %+v", store.invite)
	}
}
