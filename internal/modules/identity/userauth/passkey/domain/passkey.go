package passkeydomain

import (
	"errors"
	"time"
)

var ErrCredentialChanged = errors.New("passkey credential changed")

// Credential retains the verifier's public-key record and its account owner.
type Credential struct {
	ID           string    `gorm:"primaryKey;size:36"`
	UserID       uint      `gorm:"not null;index"`
	CredentialID string    `gorm:"not null;uniqueIndex;size:1368"`
	UserHandle   []byte    `gorm:"not null"`
	Record       []byte    `gorm:"not null"`
	Name         string    `gorm:"not null;size:60"`
	Revision     uint64    `gorm:"not null;default:0"`
	CreatedAt    time.Time `gorm:"not null"`
	LastUsedAt   *time.Time
}

func (Credential) TableName() string { return "user_passkeys" }

// Ceremony holds a single-use WebAuthn session and the request binding.
type Ceremony struct {
	ID         string `gorm:"primaryKey;size:36"`
	Purpose    string `gorm:"not null;size:16"`
	SessionKey string `gorm:"not null;size:64"`
	UserHandle []byte
	Name       string    `gorm:"size:60"`
	RememberMe bool      `gorm:"not null"`
	Session    []byte    `gorm:"not null"`
	ExpiresAt  time.Time `gorm:"not null;index"`
}

func (Ceremony) TableName() string { return "user_passkey_ceremonies" }
