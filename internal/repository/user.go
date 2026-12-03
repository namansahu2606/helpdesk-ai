package repository

import (
	"context"
	"errors"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UserRepo stores users and their refresh tokens.
type UserRepo struct {
	db *gorm.DB
}

// NewUserRepo returns a UserRepo using db.
func NewUserRepo(db *gorm.DB) *UserRepo {
	return &UserRepo{db: db}
}

// Create inserts u and returns it with its ID. A taken email gives
// ErrDuplicate.
func (r *UserRepo) Create(ctx context.Context, u model.User) (model.User, error) {
	if err := r.db.WithContext(ctx).Create(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return model.User{}, ErrDuplicate
		}
		return model.User{}, err
	}
	return u, nil
}

// FindByEmail returns the user with this (already normalised) email.
func (r *UserRepo) FindByEmail(ctx context.Context, email string) (model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).Where("email = ?", email).First(&u).Error
	return u, notFound(err)
}

// FindByID returns the user with this ID.
func (r *UserRepo) FindByID(ctx context.Context, id uint) (model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).First(&u, id).Error
	return u, notFound(err)
}

// List returns every user, oldest first.
func (r *UserRepo) List(ctx context.Context) ([]model.User, error) {
	users := []model.User{}
	err := r.db.WithContext(ctx).Order("id").Find(&users).Error
	return users, err
}

// SetRole changes a user's role.
func (r *UserRepo) SetRole(ctx context.Context, id uint, role string) error {
	res := r.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).Update("role", role)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveRefreshToken stores a new refresh token hash.
func (r *UserRepo) SaveRefreshToken(ctx context.Context, t model.RefreshToken) error {
	return r.db.WithContext(ctx).Create(&t).Error
}

// ConsumeRefreshToken deletes the token with this hash and returns it.
// Reading and deleting in one DELETE ... RETURNING statement means two
// requests racing with the same token cannot both succeed.
func (r *UserRepo) ConsumeRefreshToken(ctx context.Context, hash string) (model.RefreshToken, error) {
	var deleted []model.RefreshToken
	err := r.db.WithContext(ctx).Clauses(clause.Returning{}).Where("token_hash = ?", hash).Delete(&deleted).Error
	if err != nil {
		return model.RefreshToken{}, err
	}
	if len(deleted) == 0 {
		return model.RefreshToken{}, ErrNotFound
	}
	return deleted[0], nil
}

// DeleteRefreshToken removes a token (logout). Deleting a token that does
// not exist is not an error.
func (r *UserRepo) DeleteRefreshToken(ctx context.Context, hash string) error {
	return r.db.WithContext(ctx).Where("token_hash = ?", hash).Delete(&model.RefreshToken{}).Error
}

// notFound maps GORM's "no rows" error to ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
