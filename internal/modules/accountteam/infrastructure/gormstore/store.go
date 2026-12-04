package gormstore

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dujiao-next/internal/modules/accountteam/contract"
	team "github.com/dujiao-next/internal/modules/accountteam/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strings"
	"time"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

var _ contract.Store = (*Store)(nil)
var _ contract.OrderStore = (*Store)(nil)

func (s *Store) CreateTeam(ctx context.Context, owner uint, name string, now time.Time) (*team.Team, error) {
	var row team.Team
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row = team.Team{OwnerID: owner, Name: name, CreatedAt: now, UpdatedAt: now}
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "owner_id"}}, DoNothing: true}).Create(&row)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			row = team.Team{}
			return tx.Where("owner_id = ?", owner).Take(&row).Error
		}
		return writeAudit(tx, row.ID, 0, owner, "team_created", nil, row, now)
	})
	return &row, err
}

func (s *Store) Invite(ctx context.Context, in contract.InviteInput) (*team.Member, error) {
	var member team.Member
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var owned team.Team
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("owner_id = ?", in.OwnerID).Take(&owned).Error; err != nil {
			return forbiddenMissing(err)
		}
		// Expired or revoked unaccepted invitations may be issued again, but
		// an accepted member must be enabled through the versioned policy edit.
		var previous team.Member
		lookup := tx.Where("team_id = ? AND user_id = ?", owned.ID, in.UserID).Take(&previous).Error
		if lookup == nil {
			if previous.AcceptedAt != nil || (previous.Status == "invited" && previous.InvitationExpiresAt.After(in.Now)) {
				return contract.ErrMemberExists
			}
			before := safeMember(previous)
			previous.Email = in.Email
			previous.Status = "invited"
			previous.CanPurchase = in.CanPurchase
			previous.SpendLimit = in.SpendLimit
			previous.Currency = in.Currency
			previous.InvitationID = in.InvitationID
			previous.InvitationExpiresAt = in.ExpiresAt
			previous.Version++
			previous.UpdatedAt = in.Now
			if err := tx.Save(&previous).Error; err != nil {
				return err
			}
			member = previous
			return writeAudit(tx, owned.ID, member.ID, in.OwnerID, "member_invited", before, safeMember(member), in.Now)
		}
		if !errors.Is(lookup, gorm.ErrRecordNotFound) {
			return lookup
		}
		member = team.Member{TeamID: owned.ID, UserID: in.UserID, Email: in.Email, Status: "invited", CanPurchase: in.CanPurchase, SpendLimit: in.SpendLimit, Currency: in.Currency, InvitationID: in.InvitationID, InvitationExpiresAt: in.ExpiresAt, CreatedAt: in.Now, UpdatedAt: in.Now}
		if err := tx.Create(&member).Error; err != nil {
			return err
		}
		return writeAudit(tx, owned.ID, member.ID, in.OwnerID, "member_invited", nil, safeMember(member), in.Now)
	})
	return &member, err
}

func (s *Store) Accept(ctx context.Context, uid uint, email, id string, now time.Time) (*team.Member, error) {
	var member team.Member
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&team.Member{}).Where("invitation_id = ? AND user_id = ?", id, uid).UpdateColumn("version", gorm.Expr("version"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return contract.ErrForbidden
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("invitation_id = ? AND user_id = ?", id, uid).Take(&member).Error; err != nil {
			return forbiddenMissing(err)
		}
		if !strings.EqualFold(member.Email, email) {
			return contract.ErrForbidden
		}
		if member.Status == "active" && member.AcceptedAt != nil {
			return nil
		}
		if member.Status != "invited" {
			return contract.ErrForbidden
		}
		if !member.InvitationExpiresAt.After(now) {
			return contract.ErrInvitationExpired
		}
		before := safeMember(member)
		member.Status = "active"
		member.AcceptedAt = &now
		member.UpdatedAt = now
		member.Version++
		if err := tx.Save(&member).Error; err != nil {
			return err
		}
		return writeAudit(tx, member.TeamID, member.ID, uid, "invitation_accepted", before, safeMember(member), now)
	})
	return &member, err
}

func (s *Store) UpdateMember(ctx context.Context, owner, id uint, patch contract.MemberPatch, now time.Time) (*team.Member, error) {
	var member team.Member
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&team.Member{}).Where("id = ? AND team_id IN (?)", id, tx.Model(&team.Team{}).Select("id").Where("owner_id = ?", owner)).UpdateColumn("version", gorm.Expr("version"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return contract.ErrForbidden
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&member, id).Error; err != nil {
			return forbiddenMissing(err)
		}
		if member.Version != patch.Version {
			return contract.ErrConflict
		}
		if patch.Enabled && member.AcceptedAt == nil && member.Status != "invited" {
			return contract.ErrForbidden
		}
		before := safeMember(member)
		member.CanPurchase = patch.CanPurchase
		member.SpendLimit = patch.SpendLimit
		if !patch.Enabled {
			member.Status = "disabled"
		} else if member.AcceptedAt != nil {
			member.Status = "active"
		}
		member.Version++
		member.UpdatedAt = now
		if err := tx.Save(&member).Error; err != nil {
			return err
		}
		return writeAudit(tx, member.TeamID, member.ID, owner, "member_updated", before, safeMember(member), now)
	})
	return &member, err
}

func (s *Store) Overview(ctx context.Context, actor uint, now time.Time) (*team.Overview, error) {
	result := &team.Overview{Members: []team.MemberView{}, Memberships: []team.MemberView{}, Invitations: []team.MemberView{}, Audit: []team.AuditEntry{}}
	db := s.db.WithContext(ctx)
	var owned team.Team
	if err := db.Where("owner_id = ?", actor).Take(&owned).Error; err == nil {
		result.OwnedTeam = &owned
		var members []team.Member
		if err = db.Where("team_id = ?", owned.ID).Order("id ASC").Find(&members).Error; err != nil {
			return nil, err
		}
		for _, member := range members {
			view, err := s.view(ctx, member, owned)
			if err != nil {
				return nil, err
			}
			result.Members = append(result.Members, view)
		}
		if err = db.Where("team_id = ?", owned.ID).Order("id DESC").Limit(100).Find(&result.Audit).Error; err != nil {
			return nil, err
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var memberships []team.Member
	if err := db.Where("user_id = ? AND status IN ?", actor, []string{"active", "invited"}).Order("id DESC").Find(&memberships).Error; err != nil {
		return nil, err
	}
	for _, member := range memberships {
		var parent team.Team
		if err := db.First(&parent, member.TeamID).Error; err != nil {
			return nil, err
		}
		view, err := s.view(ctx, member, parent)
		if err != nil {
			return nil, err
		}
		if member.Status == "invited" {
			if member.InvitationExpiresAt.After(now) {
				result.Invitations = append(result.Invitations, view)
			}
		} else {
			result.Memberships = append(result.Memberships, view)
		}
	}
	return result, nil
}

func (s *Store) view(ctx context.Context, member team.Member, parent team.Team) (team.MemberView, error) {
	used, err := New(s.db.WithContext(ctx)).usedAmount(member.ID, member.Currency)
	if err != nil {
		return team.MemberView{}, err
	}
	remaining := member.SpendLimit.Decimal.Sub(used)
	if remaining.IsNegative() {
		remaining = decimal.Zero
	}
	return team.MemberView{Member: member, TeamName: parent.Name, OwnerID: parent.OwnerID, UsedAmount: money.FromDecimal(used), RemainingAmount: money.FromDecimal(remaining)}, nil
}
func forbiddenMissing(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return contract.ErrForbidden
	}
	return err
}
func safeMember(member team.Member) any {
	return struct {
		Status      string       `json:"status"`
		CanPurchase bool         `json:"can_purchase"`
		SpendLimit  money.Amount `json:"spend_limit"`
		Currency    string       `json:"currency"`
	}{member.Status, member.CanPurchase, member.SpendLimit, member.Currency}
}
func writeAudit(db *gorm.DB, teamID, memberID, actor uint, action string, before, after any, now time.Time) error {
	b, err := json.Marshal(before)
	if err != nil {
		return err
	}
	a, err := json.Marshal(after)
	if err != nil {
		return err
	}
	return db.Create(&team.AuditEntry{TeamID: teamID, MemberID: memberID, ActorUserID: actor, Action: action, Before: string(b), After: string(a), CreatedAt: now}).Error
}
