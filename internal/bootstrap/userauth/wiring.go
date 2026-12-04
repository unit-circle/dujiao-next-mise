package userauthwiring

import (
	"context"
	"fmt"

	"github.com/dujiao-next/internal/app/container"
	captchahttp "github.com/dujiao-next/internal/modules/captcha/transport/http"
	passkeyapp "github.com/dujiao-next/internal/modules/identity/userauth/passkey/application"
	passkeystore "github.com/dujiao-next/internal/modules/identity/userauth/passkey/infrastructure/gormstore"
	passkeyhttp "github.com/dujiao-next/internal/modules/identity/userauth/passkey/transport/http"
	sessionhttp "github.com/dujiao-next/internal/modules/identity/userauth/session/transport/http"
	userauthtransport "github.com/dujiao-next/internal/modules/identity/userauth/transport/http"
	"github.com/dujiao-next/internal/platform/database/gormdb"
)

// Handlers contains the complete user authentication HTTP entrypoint set.
type Handlers struct {
	Profile      *userauthtransport.UserProfileHandler
	Email        *userauthtransport.UserEmailHandler
	Password     *userauthtransport.UserPasswordHandler
	Verify       *userauthtransport.UserVerifyHandler
	Login        *userauthtransport.UserLoginHandler
	TwoFA        *userauthtransport.User2FAHandler
	TelegramOIDC *userauthtransport.UserTelegramOIDCHandler
	Telegram     *userauthtransport.UserTelegramHandler
	Google       *userauthtransport.UserGoogleHandler
	Invite       *userauthtransport.UserInviteHandler
	Sessions     *sessionhttp.UserSessionsHandler
}

func NewPasskeys(c *container.Container, twoFA *userauthtransport.User2FAHandler) *passkeyhttp.Handler {
	cfg := c.Config.Passkey
	if !cfg.Enabled {
		return passkeyhttp.New(cfg, nil, nil)
	}
	if err := cfg.Validate(); err != nil {
		panic(err)
	}
	service, err := passkeyapp.New(cfg.RPID, cfg.Origin, passkeystore.New(gormdb.DB), c.UserStore, c.UserAuthService)
	if err != nil {
		panic(fmt.Errorf("configure passkey: %w", err))
	}
	twoFA.ConfigurePasskeys(cfg, func(ctx context.Context, jti string, uid uint, version uint64, remember bool) (*userauthtransport.AuthLoginResult, error) {
		result, err := service.CompleteMFA(ctx, jti, uid, version, remember)
		if err != nil {
			return nil, err
		}
		return toUserAuthTransportLoginResult(ctx, c.UserAuthService, result)
	})
	return passkeyhttp.New(cfg, service, userLoginRecorderAdapter{logs: c.UserLoginLogService})
}

// New assembles user authentication transports at the application boundary.
func New(c *container.Container) Handlers {
	verify := userVerifyTransportAdapter{auth: c.UserAuthService, settings: c.SettingService}
	login := userLoginTransportAdapter{auth: c.UserAuthService, settings: c.SettingService}
	recorder := userLoginRecorderAdapter{logs: c.UserLoginLogService}
	captcha := captchahttp.NewVerifier(c.CaptchaService)

	return Handlers{
		Sessions: sessionhttp.NewUserSessionsHandler(c.UserAuthService),
		Profile: userauthtransport.NewUserProfileHandler(
			userProfileTransportAdapter{service: c.UserAuthService},
		),
		Email: userauthtransport.NewUserEmailHandler(
			userEmailTransportAdapter{service: c.UserAuthService},
		),
		Password: userauthtransport.NewUserPasswordHandler(userPasswordTransportAdapter{
			auth: c.UserAuthService, settings: c.SettingService,
		}),
		Verify: userauthtransport.NewUserVerifyHandler(
			verify,
			captcha,
			verify,
		),
		Login: userauthtransport.NewUserLoginHandler(
			login,
			login,
			captcha,
			recorder,
		),
		TwoFA: userauthtransport.NewUser2FAHandler(
			user2FATOTPTransportAdapter{totp: c.UserTOTPService},
			user2FAAuthTransportAdapter{auth: c.UserAuthService, users: c.UserStore},
			user2FAChallengeStoreAdapter{},
			recorder,
		),
		TelegramOIDC: userauthtransport.NewUserTelegramOIDCHandler(
			userTelegramOIDCTransportAdapter{auth: c.UserAuthService},
			recorder,
		),
		Telegram: userauthtransport.NewUserTelegramHandler(
			userTelegramTransportAdapter{auth: c.UserAuthService},
			recorder,
		),
		Google: userauthtransport.NewUserGoogleHandler(
			userGoogleTransportAdapter{auth: c.UserAuthService},
			recorder,
		),
		Invite: userauthtransport.NewUserInviteHandler(
			userInviteTransportAdapter{auth: c.UserAuthService},
			recorder,
		),
	}
}
