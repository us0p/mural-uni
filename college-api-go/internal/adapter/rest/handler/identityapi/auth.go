package identityapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/auth"
)

// AuthUseCase is the auth use case.
type AuthUseCase interface {
	Login(ctx context.Context, username, password string) (auth.Session, error)
	Refresh(ctx context.Context, p domain.Principal) (auth.Session, error)
	Logout(ctx context.Context, p *domain.Principal) error
	SetPassword(ctx context.Context, token, password string) error
	RequestPasswordReset(ctx context.Context, email string) error
}

// LoginRequest is the login body.
type LoginRequest struct {
	_        struct{} `additionalProperties:"true"`
	Username *string  `json:"username" required:"false" example:"admin"`
	Password *string  `json:"password" required:"false" example:"secret123"`
}

// LoginResponse is the session payload of login and /me. The token itself is
// only ever sent in the HttpOnly cookie.
type LoginResponse struct {
	UserID      int     `json:"userId" example:"1"`
	Username    string  `json:"username" example:"admin"`
	Email       string  `json:"email" example:"admin@example.com"`
	PhoneNumber *string `json:"phoneNumber"`
	RA          *string `json:"ra"`
	RoleID      int     `json:"roleId" example:"1"`
	RoleName    string  `json:"roleName" example:"admin"`
}

// SetPasswordRequest is the set-password body.
type SetPasswordRequest struct {
	_        struct{} `additionalProperties:"true"`
	Token    *string  `json:"token" required:"false" doc:"Token received by email"`
	Password *string  `json:"password" required:"false" doc:"8 to 72 characters"`
}

// ForgotPasswordRequest is the forgot-password body.
type ForgotPasswordRequest struct {
	_     struct{} `additionalProperties:"true"`
	Email *string  `json:"email" required:"false" example:"aluno@example.com"`
}

type loginInput struct{ Body LoginRequest }

type sessionOutput struct {
	SetCookie string `header:"Set-Cookie"`
	Body      LoginResponse
}

type logoutOutput struct {
	SetCookie string `header:"Set-Cookie"`
}

type setPasswordInput struct{ Body SetPasswordRequest }

type forgotPasswordInput struct{ Body ForgotPasswordRequest }

const (
	authTag = "Auth"
	// clearCookie is the exact header the Java logout sent.
	clearCookie = "token=; HttpOnly; Secure; SameSite=Strict; Path=/; Max-Age=0"
)

// sessionCookie renders the cookie exactly like AuthController.setTokenCookie;
// Max-Age is JWT_EXPIRATION_MS / 1000 (integer division).
func sessionCookie(token string, ttl time.Duration) string {
	return middleware.CookieName + "=" + token +
		"; HttpOnly; Secure; SameSite=Strict; Path=/; Max-Age=" +
		strconv.FormatInt(ttl.Milliseconds()/1000, 10)
}

func toLoginResponse(u domain.User) LoginResponse {
	return LoginResponse{
		UserID: u.ID, Username: u.Username, Email: u.Email, PhoneNumber: u.PhoneNumber, RA: u.RA,
		RoleID: u.Role.ID, RoleName: u.Role.Name,
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// mapAuthError adds the auth-specific statuses to rest.MapError.
func mapAuthError(err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidCredentials):
		return huma.Error401Unauthorized(domain.InvalidCredentialsMessage)
	case errors.Is(err, domain.ErrInvalidResetToken):
		return huma.Error400BadRequest(domain.InvalidResetTokenMessage)
	default:
		return rest.MapError(err)
	}
}

// RegisterAuth adds the /api/auth routes. sessionTTL is the JWT lifetime,
// used for the cookie Max-Age.
func RegisterAuth(api huma.API, uc AuthUseCase, sessionTTL time.Duration) {
	session := func(s auth.Session, err error) (*sessionOutput, error) {
		if err != nil {
			return nil, mapAuthError(err)
		}
		return &sessionOutput{SetCookie: sessionCookie(s.Token, sessionTTL), Body: toLoginResponse(s.User)}, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "login", Method: http.MethodPost, Path: "/api/auth/login",
		Summary:     "Login and receive a JWT token",
		Description: "Sets the HttpOnly `token` cookie. Rate limited to 5 requests per minute.",
		Tags:        []string{authTag},
		Errors:      []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *loginInput) (*sessionOutput, error) {
		return session(uc.Login(ctx, deref(in.Body.Username), deref(in.Body.Password)))
	})

	huma.Register(api, huma.Operation{
		OperationID: "me", Method: http.MethodGet, Path: "/api/auth/me",
		Summary:     "Get current authenticated user info (validates session cookie)",
		Description: "Also refreshes the session cookie with a new token.",
		Tags:        []string{authTag}, Security: rest.Secured(),
		Errors: []int{http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, _ *struct{}) (*sessionOutput, error) {
		p, ok := middleware.PrincipalFrom(ctx)
		if !ok {
			return nil, rest.MapError(domain.ErrUnauthenticated)
		}
		return session(uc.Refresh(ctx, p))
	})

	huma.Register(api, huma.Operation{
		OperationID: "logout", Method: http.MethodPost, Path: "/api/auth/logout",
		Summary:     "Logout — clears the session cookie and invalidates the token",
		Description: "Returns 200 with an empty body. When called with a valid session, every token of the user is revoked.",
		Tags:        []string{authTag}, DefaultStatus: http.StatusOK,
	}, func(ctx context.Context, _ *struct{}) (*logoutOutput, error) {
		var principal *domain.Principal
		if p, ok := middleware.PrincipalFrom(ctx); ok {
			principal = &p
		}
		if err := uc.Logout(ctx, principal); err != nil {
			return nil, rest.MapError(err)
		}
		return &logoutOutput{SetCookie: clearCookie}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "forgot-password", Method: http.MethodPost, Path: "/api/auth/forgot-password",
		Summary:     "Request a password-reset email",
		Description: "Always 204: the response never reveals whether the address is registered. Rate limited to 3 requests per hour.",
		Tags:        []string{authTag}, DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusBadRequest, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *forgotPasswordInput) (*struct{}, error) {
		return nil, mapAuthError(uc.RequestPasswordReset(ctx, deref(in.Body.Email)))
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-password", Method: http.MethodPost, Path: "/api/auth/set-password",
		Summary:     "Set password using a one-time token sent by email",
		Description: "Revokes existing sessions. Rate limited to 10 requests per minute.",
		Tags:        []string{authTag}, DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusBadRequest, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *setPasswordInput) (*struct{}, error) {
		return nil, mapAuthError(uc.SetPassword(ctx, deref(in.Body.Token), deref(in.Body.Password)))
	})
}
