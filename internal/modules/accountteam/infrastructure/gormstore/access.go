package gormstore

import (
	"context"
	"github.com/dujiao-next/internal/modules/accountteam/contract"
	team "github.com/dujiao-next/internal/modules/accountteam/domain"
)

func (s *Store) CheckPurchaseAccess(ctx context.Context, teamID, actorID uint) error {
	_, err := s.WalletOwner(ctx, teamID, actorID)
	return err
}
func (s *Store) WalletOwner(ctx context.Context, teamID, actorID uint) (uint, error) {
	if teamID == 0 || actorID == 0 {
		return 0, contract.ErrForbidden
	}
	var member team.Member
	if err := s.db.WithContext(ctx).Where("team_id = ? AND user_id = ? AND status = ? AND can_purchase = ? AND accepted_at IS NOT NULL", teamID, actorID, "active", true).Take(&member).Error; err != nil {
		return 0, forbiddenMissing(err)
	}
	var parent team.Team
	if err := s.db.WithContext(ctx).First(&parent, teamID).Error; err != nil {
		return 0, err
	}
	if err := New(s.db.WithContext(ctx)).requireActiveOwner(parent.OwnerID); err != nil {
		return 0, err
	}
	return parent.OwnerID, nil
}
func (s *Store) OrderWalletOwner(ctx context.Context, actorID uint, orderNo string) (uint, error) {
	var order orderRow
	if err := s.db.WithContext(ctx).Table("orders").Where("order_no = ? AND user_id = ? AND account_team_id > 0 AND (reseller_id IS NULL OR reseller_id = 0)", orderNo, actorID).Take(&order).Error; err != nil {
		return 0, forbiddenMissing(err)
	}
	if _, err := s.WalletOwner(ctx, order.AccountTeamID, actorID); err != nil {
		return 0, err
	}
	return New(s.db.WithContext(ctx)).PayerForOrder(order.ID)
}

func (s *Store) requireActiveOwner(owner uint) error {
	var count int64
	if err := s.db.Table("users").Where("id = ? AND status = ? AND deleted_at IS NULL", owner, "active").Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return contract.ErrForbidden
	}
	return nil
}
