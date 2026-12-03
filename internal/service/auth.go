package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
	"golang.org/x/crypto/bcrypt"
)

// Token and password settings.
const (
	// BcryptCost is the production bcrypt work factor. Tests pass a lower
	// cost to NewAuthService so they stay fast.
	BcryptCost = 12
	// AccessTokenTTL is how long an access token is valid. It is short
	// because access tokens cannot be revoked.
	AccessTokenTTL = 15 * time.Minute
	// RefreshTokenTTL is how long a refresh token is valid if unused.
	RefreshTokenTTL = 7 * 24 * time.Hour

	minPasswordLength = 8
	// bcrypt ignores everything after 72 bytes, so longer passwords would
	// silently be truncated.
	maxPasswordBytes = 72
)

// Errors returned by AuthService.
var (
	ErrEmailTaken          = apperr.Conflict("Email is already registered")
	ErrInvalidCredentials  = &apperr.Error{Code: apperr.CodeInvalidCredentials, Message: "Invalid email or password"}
	ErrMissingToken        = apperr.Unauthorized("Authorization header must be: Bearer <token>")
	ErrInvalidToken        = apperr.Unauthorized("Token is invalid")
	ErrTokenExpired        = apperr.Unauthorized("Token is expired")
	ErrInvalidRefreshToken = apperr.Unauthorized("Refresh token is invalid or expired")
)

// UserStore is the storage AuthService and UserService need.
type UserStore interface {
	Create(ctx context.Context, u model.User) (model.User, error)
	FindByEmail(ctx context.Context, email string) (model.User, error)
	FindByID(ctx context.Context, id uint) (model.User, error)
	List(ctx context.Context) ([]model.User, error)
	SetRole(ctx context.Context, id uint, role string) error
	SaveRefreshToken(ctx context.Context, t model.RefreshToken) error
	ConsumeRefreshToken(ctx context.Context, hash string) (model.RefreshToken, error)
	DeleteRefreshToken(ctx context.Context, hash string) error
}

// Claims are the JWT access-token claims. The role is included for clients
// that want to show or hide UI; the server itself re-reads the role from the
// database on every request.
type Claims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// TokenPair is what login and refresh return.
type TokenPair struct {
	AccessToken  string
	RefreshToken string
	User         model.User
}

// AuthService handles registration, login, token refresh and token checks.
type AuthService struct {
	users      UserStore
	secret     []byte
	bcryptCost int
	now        func() time.Time
	// dummyHash is compared against when an email is unknown, so a failed
	// login takes the same time whether or not the account exists.
	dummyHash []byte
}

// NewAuthService returns an AuthService signing tokens with secret and
// hashing passwords at bcryptCost (use BcryptCost in production).
func NewAuthService(users UserStore, secret string, bcryptCost int) *AuthService {
	dummy, _ := bcrypt.GenerateFromPassword([]byte("dummy-password-for-timing"), bcryptCost)
	return &AuthService{
		users:      users,
		secret:     []byte(secret),
		bcryptCost: bcryptCost,
		now:        time.Now,
		dummyHash:  dummy,
	}
}

// Register creates a customer account. The public API can never choose the
// role: staff and admins are promoted by an admin afterwards.
func (s *AuthService) Register(ctx context.Context, name, email, password string) (model.User, error) {
	return s.CreateUser(ctx, name, email, password, model.RoleCustomer)
}

// CreateUser creates an account with the given role. Only trusted code (the
// createadmin and seed commands) calls it with a role other than customer.
func (s *AuthService) CreateUser(ctx context.Context, name, email, password, role string) (model.User, error) {
	name = strings.TrimSpace(name)
	email = normalizeEmail(email)

	details := map[string]string{}
	if n := utf8.RuneCountInString(name); n < 2 || n > 120 {
		details["name"] = "must be 2-120 characters"
	}
	if _, err := mail.ParseAddress(email); err != nil || len(email) > 255 {
		details["email"] = "must be a valid email address"
	}
	if len(password) < minPasswordLength || len(password) > maxPasswordBytes {
		details["password"] = fmt.Sprintf("must be %d-%d characters", minPasswordLength, maxPasswordBytes)
	}
	if !slices.Contains(model.Roles, role) {
		details["role"] = "must be one of: " + strings.Join(model.Roles, ", ")
	}
	if len(details) > 0 {
		return model.User{}, apperr.Validation("Request body is invalid", details)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	if err != nil {
		return model.User{}, fmt.Errorf("hash password: %w", err)
	}
	user, err := s.users.Create(ctx, model.User{Name: name, Email: email, PasswordHash: string(hash), Role: role})
	if errors.Is(err, repository.ErrDuplicate) {
		return model.User{}, ErrEmailTaken
	}
	return user, err
}

// Login checks the email and password and issues a new token pair. A wrong
// password and an unknown email give the same error, so the API does not
// reveal which emails have accounts.
func (s *AuthService) Login(ctx context.Context, email, password string) (TokenPair, error) {
	user, err := s.users.FindByEmail(ctx, normalizeEmail(email))
	if errors.Is(err, repository.ErrNotFound) {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return TokenPair{}, ErrInvalidCredentials
	}
	if err != nil {
		return TokenPair{}, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return TokenPair{}, ErrInvalidCredentials
	}
	return s.issueTokens(ctx, user)
}

// Refresh exchanges a refresh token for a new pair. The old refresh token is
// deleted in the same statement that reads it, so each one works only once.
func (s *AuthService) Refresh(ctx context.Context, refreshToken string) (TokenPair, error) {
	stored, err := s.users.ConsumeRefreshToken(ctx, hashToken(refreshToken))
	if errors.Is(err, repository.ErrNotFound) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	if err != nil {
		return TokenPair{}, err
	}
	if !s.now().Before(stored.ExpiresAt) {
		return TokenPair{}, ErrInvalidRefreshToken
	}

	user, err := s.users.FindByID(ctx, stored.UserID)
	if errors.Is(err, repository.ErrNotFound) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	if err != nil {
		return TokenPair{}, err
	}
	return s.issueTokens(ctx, user)
}

// Logout revokes a refresh token. Unknown tokens are ignored so logout is
// safe to repeat.
func (s *AuthService) Logout(ctx context.Context, refreshToken string) error {
	return s.users.DeleteRefreshToken(ctx, hashToken(refreshToken))
}

// Authenticate verifies an access token and loads the caller from the
// database. Loading the user on every request means a deleted user or a
// changed role takes effect immediately, not when the token expires.
func (s *AuthService) Authenticate(ctx context.Context, rawToken string) (CurrentUser, error) {
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(rawToken, claims, func(*jwt.Token) (any, error) {
		return s.secret, nil
	},
		// Only accept the algorithm we sign with; this blocks "alg: none"
		// and algorithm-confusion attacks.
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(s.now),
	)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return CurrentUser{}, ErrTokenExpired
	}
	if err != nil {
		return CurrentUser{}, ErrInvalidToken
	}

	id, err := strconv.ParseUint(claims.Subject, 10, 64)
	if err != nil || id == 0 {
		return CurrentUser{}, ErrInvalidToken
	}
	user, err := s.users.FindByID(ctx, uint(id))
	if errors.Is(err, repository.ErrNotFound) {
		return CurrentUser{}, ErrInvalidToken
	}
	if err != nil {
		return CurrentUser{}, err
	}
	return CurrentUser{ID: user.ID, Role: user.Role}, nil
}

// issueTokens signs a new access token and stores a new refresh token.
func (s *AuthService) issueTokens(ctx context.Context, user model.User) (TokenPair, error) {
	now := s.now()
	claims := Claims{
		Role: user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatUint(uint64(user.ID), 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(AccessTokenTTL)),
		},
	}
	access, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
	if err != nil {
		return TokenPair{}, fmt.Errorf("sign access token: %w", err)
	}

	// 32 random bytes = 256 bits: impossible to guess, and the client only
	// ever sees this raw value; the database only sees its hash.
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return TokenPair{}, fmt.Errorf("generate refresh token: %w", err)
	}
	refresh := base64.RawURLEncoding.EncodeToString(raw)
	err = s.users.SaveRefreshToken(ctx, model.RefreshToken{
		UserID:    user.ID,
		TokenHash: hashToken(refresh),
		ExpiresAt: now.Add(RefreshTokenTTL),
	})
	if err != nil {
		return TokenPair{}, fmt.Errorf("save refresh token: %w", err)
	}
	return TokenPair{AccessToken: access, RefreshToken: refresh, User: user}, nil
}

// hashToken returns the hex SHA-256 of a refresh token. A fast hash is fine
// here (unlike passwords) because the token is long and random.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
