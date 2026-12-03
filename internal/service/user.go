package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// Errors returned by UserService.
var (
	ErrUserNotFound  = apperr.NotFound("User not found")
	ErrOwnRoleChange = apperr.Forbidden("Admins cannot change their own role")
)

// UserService reads users and lets admins manage roles.
type UserService struct {
	users UserStore
}

// NewUserService returns a UserService backed by users.
func NewUserService(users UserStore) *UserService {
	return &UserService{users: users}
}

// Me returns the caller's own account.
func (s *UserService) Me(ctx context.Context, u CurrentUser) (model.User, error) {
	user, err := s.users.FindByID(ctx, u.ID)
	if errors.Is(err, repository.ErrNotFound) {
		return model.User{}, ErrInvalidToken
	}
	return user, err
}

// List returns all users. The router only lets admins call it.
func (s *UserService) List(ctx context.Context) ([]model.User, error) {
	return s.users.List(ctx)
}

// ChangeRole sets a user's role. Admins may not change their own role, so the
// team can never lock itself out by demoting its last admin by mistake.
func (s *UserService) ChangeRole(ctx context.Context, actor CurrentUser, userID uint, role string) (model.User, error) {
	if !actor.IsAdmin() {
		return model.User{}, apperr.Forbidden("Only admins can change roles")
	}
	if !slices.Contains(model.Roles, role) {
		return model.User{}, apperr.Validation("Request body is invalid", map[string]string{
			"role": "must be one of: " + strings.Join(model.Roles, ", "),
		})
	}
	if actor.ID == userID {
		return model.User{}, ErrOwnRoleChange
	}

	if err := s.users.SetRole(ctx, userID, role); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return model.User{}, ErrUserNotFound
		}
		return model.User{}, err
	}
	return s.users.FindByID(ctx, userID)
}
