package sessioncontract

import (
	"context"
	"errors"
	sessiondomain "github.com/dujiao-next/internal/modules/identity/userauth/session/domain"
	"time"
)

var ErrRecentAuthentication = errors.New("recent strong authentication required")

type Store interface {
	Create(context.Context, *sessiondomain.Session) error
	Authorize(context.Context, *sessiondomain.Session, time.Time) error
	BindTenant(context.Context, *sessiondomain.Session, *sessiondomain.Session) error
	List(context.Context, *sessiondomain.Session, time.Time) ([]sessiondomain.Session, error)
	Revoke(context.Context, *sessiondomain.Session, string, bool, time.Time) error
	Rotate(context.Context, *sessiondomain.Session, *sessiondomain.Session, bool, time.Time) error
}

// Authorizer is the only extra dependency needed by the HTTP JWT middleware.
type Authorizer interface {
	AuthorizeUserSession(context.Context, string, string, string) error
}
