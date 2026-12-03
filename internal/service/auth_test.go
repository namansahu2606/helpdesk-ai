package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"golang.org/x/crypto/bcrypt"
)

const testSecret = "test-secret-that-is-at-least-32-characters"

var fixedNow = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// newTestAuth returns an AuthService on a fresh fake store with a fixed
// clock and the cheapest bcrypt cost, so tests are fast and repeatable.
func newTestAuth(t *testing.T) (*AuthService, *fakeUserStore, *time.Time) {
	t.Helper()
	store := newFakeUserStore()
	svc := NewAuthService(store, testSecret, bcrypt.MinCost)
	now := fixedNow
	svc.now = func() time.Time { return now }
	return svc, store, &now
}

func errCode(err error) string {
	var e *apperr.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestRegisterAlwaysCreatesCustomers(t *testing.T) {
	tests := []struct {
		name, userName, email, password string
		wantCode                        string
	}{
		{"valid", "Asha", "asha@example.com", "correct-horse", ""},
		{"email is normalised", "Asha", "  ASHA@Example.com ", "correct-horse", ""},
		{"name too short", "A", "asha@example.com", "correct-horse", apperr.CodeValidationFailed},
		{"bad email", "Asha", "not-an-email", "correct-horse", apperr.CodeValidationFailed},
		{"short password", "Asha", "asha@example.com", "short", apperr.CodeValidationFailed},
		{"password over 72 bytes", "Asha", "asha@example.com", string(make([]byte, 73)), apperr.CodeValidationFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, store, _ := newTestAuth(t)
			u, err := svc.Register(context.Background(), tt.userName, tt.email, tt.password)
			if tt.wantCode != "" {
				if errCode(err) != tt.wantCode {
					t.Fatalf("err = %v, want %s", err, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if u.Role != model.RoleCustomer || u.Email != "asha@example.com" {
				t.Errorf("user = %+v, want a customer with a normalised email", u)
			}
			if bcrypt.CompareHashAndPassword([]byte(store.users[u.ID].PasswordHash), []byte(tt.password)) != nil {
				t.Error("stored hash does not match the password")
			}
		})
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	svc, _, _ := newTestAuth(t)
	ctx := context.Background()
	if _, err := svc.Register(ctx, "Asha", "asha@example.com", "correct-horse"); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Register(ctx, "Other", "ASHA@example.com", "correct-horse")
	if !errors.Is(err, ErrEmailTaken) {
		t.Errorf("err = %v, want ErrEmailTaken", err)
	}
}

func TestCreateUserRejectsUnknownRole(t *testing.T) {
	svc, _, _ := newTestAuth(t)
	_, err := svc.CreateUser(context.Background(), "Meera", "meera@example.com", "correct-horse", "superuser")
	if errCode(err) != apperr.CodeValidationFailed {
		t.Errorf("err = %v, want validation error", err)
	}
}

func TestLogin(t *testing.T) {
	tests := []struct {
		name, email, password string
		wantErr               error
	}{
		{"success", "asha@example.com", "correct-horse", nil},
		{"email case does not matter", "ASHA@example.com", "correct-horse", nil},
		{"wrong password", "asha@example.com", "wrong-horse", ErrInvalidCredentials},
		{"unknown email", "nobody@example.com", "correct-horse", ErrInvalidCredentials},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, store, _ := newTestAuth(t)
			if _, err := svc.Register(context.Background(), "Asha", "asha@example.com", "correct-horse"); err != nil {
				t.Fatal(err)
			}
			pair, err := svc.Login(context.Background(), tt.email, tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if len(store.tokens) != 0 {
					t.Error("refresh token stored for a failed login")
				}
				return
			}
			if _, ok := store.tokens[hashToken(pair.RefreshToken)]; !ok {
				t.Error("refresh token hash not stored")
			}
			if u, err := svc.Authenticate(context.Background(), pair.AccessToken); err != nil || u.ID != pair.User.ID {
				t.Errorf("Authenticate(access token) = %+v, %v", u, err)
			}
		})
	}
}

func TestRefreshRotatesAndRejectsReuse(t *testing.T) {
	svc, store, now := newTestAuth(t)
	ctx := context.Background()
	if _, err := svc.Register(ctx, "Asha", "asha@example.com", "correct-horse"); err != nil {
		t.Fatal(err)
	}
	first, err := svc.Login(ctx, "asha@example.com", "correct-horse")
	if err != nil {
		t.Fatal(err)
	}

	second, err := svc.Refresh(ctx, first.RefreshToken)
	if err != nil || second.RefreshToken == first.RefreshToken {
		t.Fatalf("Refresh = %v; want a new refresh token", err)
	}
	if _, err := svc.Refresh(ctx, first.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("reused token err = %v, want ErrInvalidRefreshToken", err)
	}

	if err := svc.Logout(ctx, second.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(ctx, second.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("token after logout err = %v, want ErrInvalidRefreshToken", err)
	}

	third, err := svc.Login(ctx, "asha@example.com", "correct-horse")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(RefreshTokenTTL)
	if _, err := svc.Refresh(ctx, third.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("expired token err = %v, want ErrInvalidRefreshToken", err)
	}

	fourth, err := svc.Login(ctx, "asha@example.com", "correct-horse")
	if err != nil {
		t.Fatal(err)
	}
	delete(store.users, fourth.User.ID)
	if _, err := svc.Refresh(ctx, fourth.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("deleted user err = %v, want ErrInvalidRefreshToken", err)
	}
}

func TestAuthenticate(t *testing.T) {
	svc, store, _ := newTestAuth(t)
	ctx := context.Background()
	user, err := svc.Register(ctx, "Asha", "asha@example.com", "correct-horse")
	if err != nil {
		t.Fatal(err)
	}

	sign := func(method jwt.SigningMethod, key any, sub string, exp time.Time) string {
		claims := Claims{Role: "admin", RegisteredClaims: jwt.RegisteredClaims{Subject: sub}}
		if !exp.IsZero() {
			claims.ExpiresAt = jwt.NewNumericDate(exp)
		}
		s, err := jwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	later := fixedNow.Add(time.Hour)

	tests := []struct {
		name    string
		token   string
		wantErr error
	}{
		{"valid", sign(jwt.SigningMethodHS256, []byte(testSecret), "1", later), nil},
		{"expired", sign(jwt.SigningMethodHS256, []byte(testSecret), "1", fixedNow.Add(-time.Minute)), ErrTokenExpired},
		{"wrong secret", sign(jwt.SigningMethodHS256, []byte("another-secret-that-is-32-characters!"), "1", later), ErrInvalidToken},
		{"other algorithm", sign(jwt.SigningMethodHS512, []byte(testSecret), "1", later), ErrInvalidToken},
		{"alg none", sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, "1", later), ErrInvalidToken},
		{"no expiry", sign(jwt.SigningMethodHS256, []byte(testSecret), "1", time.Time{}), ErrInvalidToken},
		{"bad subject", sign(jwt.SigningMethodHS256, []byte(testSecret), "abc", later), ErrInvalidToken},
		{"unknown user", sign(jwt.SigningMethodHS256, []byte(testSecret), "99", later), ErrInvalidToken},
		{"garbage", "not.a.jwt", ErrInvalidToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := svc.Authenticate(ctx, tt.token)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && (got.ID != user.ID || got.Role != model.RoleCustomer) {
				t.Errorf("user = %+v; the role must come from the database, not the token", got)
			}
		})
	}

	store.users[user.ID] = model.User{ID: user.ID, Role: model.RoleStaff}
	got, err := svc.Authenticate(ctx, sign(jwt.SigningMethodHS256, []byte(testSecret), "1", later))
	if err != nil || got.Role != model.RoleStaff {
		t.Errorf("after a role change Authenticate = %+v, %v; want the new role at once", got, err)
	}
}
