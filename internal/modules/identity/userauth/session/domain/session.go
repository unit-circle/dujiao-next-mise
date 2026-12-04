package sessiondomain

import "time"

// Session stores only a digest of the bearer token. Revocation tombstones must
// outlive the token; deleting them early would resurrect legacy JWTs.
type Session struct {
	ID              string     `gorm:"primaryKey;size:80" json:"id"`
	UserID          uint       `gorm:"not null;index:idx_user_session_scope" json:"-"`
	ResellerID      uint       `gorm:"not null;index:idx_user_session_scope" json:"-"`
	TokenHash       string     `gorm:"not null;size:64" json:"-"`
	TokenVersion    uint64     `gorm:"not null" json:"-"`
	Legacy          bool       `gorm:"not null" json:"-"`
	AuthMethod      string     `gorm:"size:32" json:"auth_method"`
	DeviceLabel     string     `gorm:"size:128" json:"device_label"`
	UserAgent       string     `gorm:"size:512" json:"user_agent"`
	IPAddress       string     `gorm:"size:64" json:"ip_address"`
	CreatedAt       time.Time  `json:"created_at"`
	AuthenticatedAt *time.Time `json:"authenticated_at"`
	LastSeenAt      time.Time  `json:"last_seen_at"`
	ExpiresAt       time.Time  `gorm:"index" json:"expires_at"`
	RevokedAt       *time.Time `json:"-"`
}

func (Session) TableName() string { return "user_sessions" }

// LegacyGate serializes migration and revocation for one tenant. Once closed,
// old JWTs that have never been seen cannot become new active sessions.
type LegacyGate struct {
	UserID     uint `gorm:"primaryKey;autoIncrement:false"`
	ResellerID uint `gorm:"primaryKey;autoIncrement:false"`
	Blocked    bool `gorm:"not null"`
	UpdatedAt  time.Time
}

func (LegacyGate) TableName() string { return "user_session_legacy_gates" }
