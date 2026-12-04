package domain

import (
	"github.com/dujiao-next/internal/shared/money"
	"time"
)

type Team struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	OwnerID   uint      `gorm:"uniqueIndex;not null" json:"owner_id"`
	Name      string    `gorm:"type:varchar(80);not null" json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Team) TableName() string { return "account_teams" }

type Member struct {
	ID                  uint         `gorm:"primaryKey" json:"id"`
	TeamID              uint         `gorm:"uniqueIndex:idx_team_member_user;not null" json:"team_id"`
	UserID              uint         `gorm:"uniqueIndex:idx_team_member_user;index;not null" json:"user_id"`
	Email               string       `gorm:"type:varchar(254);not null" json:"email"`
	Status              string       `gorm:"type:varchar(16);not null;index" json:"status"`
	CanPurchase         bool         `gorm:"not null;default:false" json:"can_purchase"`
	SpendLimit          money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"spend_limit"`
	Currency            string       `gorm:"type:varchar(3);not null" json:"currency"`
	InvitationID        string       `gorm:"type:varchar(36);uniqueIndex;not null" json:"invitation_id"`
	InvitationExpiresAt time.Time    `json:"invitation_expires_at"`
	AcceptedAt          *time.Time   `json:"accepted_at"`
	Version             uint64       `gorm:"not null;default:0" json:"version"`
	CreatedAt           time.Time    `json:"created_at"`
	UpdatedAt           time.Time    `json:"updated_at"`
}

func (Member) TableName() string { return "account_team_members" }

type Purchase struct {
	ID             uint         `gorm:"primaryKey" json:"id"`
	OrderID        uint         `gorm:"uniqueIndex;not null" json:"order_id"`
	TeamID         uint         `gorm:"index;not null" json:"team_id"`
	MemberID       uint         `gorm:"index;not null" json:"member_id"`
	ActorUserID    uint         `gorm:"index;not null" json:"actor_user_id"`
	PayerOwnerID   uint         `gorm:"index;not null" json:"payer_owner_id"`
	Currency       string       `gorm:"type:varchar(3);not null" json:"currency"`
	ReservedAmount money.Amount `gorm:"type:decimal(20,2);not null" json:"reserved_amount"`
	CreatedAt      time.Time    `json:"created_at"`
}

func (Purchase) TableName() string { return "account_team_orders" }

type AuditEntry struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	TeamID      uint      `gorm:"index;not null" json:"team_id"`
	MemberID    uint      `gorm:"index" json:"member_id"`
	ActorUserID uint      `gorm:"index;not null" json:"actor_user_id"`
	Action      string    `gorm:"type:varchar(32);not null" json:"action"`
	Before      string    `gorm:"type:text" json:"before"`
	After       string    `gorm:"type:text" json:"after"`
	CreatedAt   time.Time `gorm:"index;not null" json:"created_at"`
}

func (AuditEntry) TableName() string { return "account_team_audit" }

type MemberView struct {
	Member
	TeamName        string       `json:"team_name"`
	OwnerID         uint         `json:"owner_id"`
	UsedAmount      money.Amount `json:"used_amount"`
	RemainingAmount money.Amount `json:"remaining_amount"`
}
type Overview struct {
	OwnedTeam                *Team        `json:"owned_team"`
	Members                  []MemberView `json:"members"`
	Memberships              []MemberView `json:"memberships"`
	Invitations              []MemberView `json:"invitations"`
	Audit                    []AuditEntry `json:"audit"`
	RequiresReauthentication bool         `json:"requires_reauthentication"`
}
