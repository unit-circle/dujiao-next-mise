package gormstore

import (
	"errors"
	"github.com/dujiao-next/internal/modules/accountteam/contract"
	team "github.com/dujiao-next/internal/modules/accountteam/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strings"
)

type orderRow struct {
	ID, UserID, AccountTeamID   uint
	ParentID, ResellerID        *uint
	Currency, Status            string
	TotalAmount, RefundedAmount money.Amount
}

func (s *Store) lockMember(teamID, actor uint) (*team.Member, error) {
	// Taking the write lock before reading is also safe on SQLite, where SELECT
	// FOR UPDATE is unavailable. This does not change the logical row version.
	result := s.db.Model(&team.Member{}).Where("team_id = ? AND user_id = ?", teamID, actor).UpdateColumn("version", gorm.Expr("version"))
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, contract.ErrForbidden
	}
	var member team.Member
	if err := s.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("team_id = ? AND user_id = ?", teamID, actor).Take(&member).Error; err != nil {
		return nil, forbiddenMissing(err)
	}
	if member.Status != "active" || !member.CanPurchase || member.AcceptedAt == nil {
		return nil, contract.ErrForbidden
	}
	var parent team.Team
	if err := s.db.First(&parent, teamID).Error; err != nil {
		return nil, err
	}
	if err := s.requireActiveOwner(parent.OwnerID); err != nil {
		return nil, err
	}
	return &member, nil
}

func (s *Store) ReservePurchase(in contract.ReserveInput) (*team.Purchase, error) {
	if in.TeamID == 0 || in.ActorUserID == 0 || in.OrderID == 0 || in.Amount.Decimal.IsNegative() {
		return nil, contract.ErrInvalid
	}
	member, err := s.lockMember(in.TeamID, in.ActorUserID)
	if err != nil {
		return nil, err
	}
	if strings.ToUpper(in.Currency) != member.Currency {
		return nil, contract.ErrInvalid
	}
	var owner team.Team
	if err = s.db.First(&owner, in.TeamID).Error; err != nil {
		return nil, err
	}
	var order orderRow
	if err = s.db.Table("orders").Where("id = ?", in.OrderID).Take(&order).Error; err != nil {
		return nil, err
	}
	if order.AccountTeamID != in.TeamID || order.UserID != in.ActorUserID || order.ParentID != nil || (order.ResellerID != nil && *order.ResellerID != 0) || order.Status != "pending_payment" || order.Currency != member.Currency || !order.TotalAmount.Decimal.Equal(in.Amount.Decimal) {
		return nil, contract.ErrForbidden
	}
	var existing team.Purchase
	err = s.db.Where("order_id = ?", in.OrderID).Take(&existing).Error
	if err == nil {
		if existing.TeamID != in.TeamID || existing.MemberID != member.ID || existing.ActorUserID != in.ActorUserID || existing.PayerOwnerID != owner.OwnerID || existing.Currency != in.Currency || !existing.ReservedAmount.Decimal.Equal(in.Amount.Decimal) {
			return nil, contract.ErrConflict
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	used, err := s.usedAmount(member.ID, member.Currency)
	if err != nil {
		return nil, err
	}
	if used.Add(in.Amount.Decimal).GreaterThan(member.SpendLimit.Decimal) {
		return nil, contract.ErrLimitExceeded
	}
	row := team.Purchase{OrderID: in.OrderID, TeamID: in.TeamID, MemberID: member.ID, ActorUserID: in.ActorUserID, PayerOwnerID: owner.OwnerID, Currency: in.Currency, ReservedAmount: in.Amount, CreatedAt: in.Now}
	if err = s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Store) usedAmount(memberID uint, currency string) (decimal.Decimal, error) {
	var rows []struct {
		ReservedAmount, TotalAmount, RefundedAmount money.Amount
		Currency, Status                            string
		OrderID                                     *uint
	}
	err := s.db.Table("account_team_orders AS purchase").Select("purchase.reserved_amount, orders.total_amount, orders.refunded_amount, orders.currency, orders.status, orders.id AS order_id").Joins("LEFT JOIN orders ON orders.id = purchase.order_id").Where("purchase.member_id = ?", memberID).Scan(&rows).Error
	if err != nil {
		return decimal.Zero, err
	}
	total := decimal.Zero
	for _, row := range rows {
		if row.OrderID == nil || row.Currency != currency || !row.ReservedAmount.Decimal.Equal(row.TotalAmount.Decimal) || row.RefundedAmount.Decimal.IsNegative() || row.RefundedAmount.Decimal.GreaterThan(row.TotalAmount.Decimal) {
			return decimal.Zero, contract.ErrConflict
		}
		if row.Status == "canceled" {
			continue
		}
		total = total.Add(row.TotalAmount.Decimal.Sub(row.RefundedAmount.Decimal))
	}
	return total, nil
}

func (s *Store) purchaseForOrder(orderID uint) (*team.Purchase, error) {
	var order orderRow
	if err := s.db.Table("orders").Where("id = ?", orderID).Take(&order).Error; err != nil {
		return nil, forbiddenMissing(err)
	}
	if order.ParentID != nil {
		parentID := *order.ParentID
		order = orderRow{}
		if err := s.db.Table("orders").Where("id = ?", parentID).Take(&order).Error; err != nil {
			return nil, err
		}
	}
	if order.AccountTeamID == 0 {
		return nil, nil
	}
	var purchase team.Purchase
	if err := s.db.Where("order_id = ?", order.ID).Take(&purchase).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, contract.ErrConflict
	} else if err != nil {
		return nil, err
	}
	if order.AccountTeamID != purchase.TeamID || order.UserID != purchase.ActorUserID || (order.ResellerID != nil && *order.ResellerID != 0) || order.Currency != purchase.Currency {
		return nil, contract.ErrConflict
	}
	return &purchase, nil
}

func (s *Store) PayerForOrder(orderID uint) (uint, error) {
	row, err := s.purchaseForOrder(orderID)
	if err != nil || row == nil {
		return 0, err
	}
	return row.PayerOwnerID, nil
}

func (s *Store) AuthorizePayment(orderID, actorID uint) error {
	purchase, err := s.purchaseForOrder(orderID)
	if err != nil || purchase == nil {
		return err
	}
	if purchase.ActorUserID != actorID {
		return contract.ErrForbidden
	}
	member, err := s.lockMember(purchase.TeamID, actorID)
	if err != nil {
		return err
	}
	if member.ID != purchase.MemberID {
		return contract.ErrForbidden
	}
	used, err := s.usedAmount(member.ID, member.Currency)
	if err != nil {
		return err
	}
	if used.GreaterThan(member.SpendLimit.Decimal) {
		return contract.ErrLimitExceeded
	}
	return nil
}
