package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// kbSearchLimit caps search results; the API is for finding an article,
// not for exporting the knowledge base.
const kbSearchLimit = 20

// ErrArticleNotFound is returned for unknown knowledge-base articles.
var ErrArticleNotFound = apperr.NotFound("Article not found")

// KBStore is the storage KBService needs.
type KBStore interface {
	Create(ctx context.Context, a model.KBArticle) (model.KBArticle, error)
	FindByID(ctx context.Context, id uint) (model.KBArticle, error)
	List(ctx context.Context) ([]model.KBArticle, error)
	Update(ctx context.Context, a model.KBArticle) (model.KBArticle, error)
	Delete(ctx context.Context, id uint) error
	Search(ctx context.Context, q string, limit int) ([]model.KBArticle, error)
}

// KBService manages the knowledge base: staff may read it, admins may also
// write it. Customers have no access.
type KBService struct {
	kb KBStore
}

// NewKBService returns a KBService backed by kb.
func NewKBService(kb KBStore) *KBService {
	return &KBService{kb: kb}
}

// List returns all articles, or the best matches for q when it is set.
func (s *KBService) List(ctx context.Context, u CurrentUser, q string) ([]model.KBArticle, error) {
	if !u.IsStaff() {
		return nil, ErrStaffOnly
	}
	if q = strings.TrimSpace(q); q != "" {
		return s.kb.Search(ctx, q, kbSearchLimit)
	}
	return s.kb.List(ctx)
}

// Get returns one article.
func (s *KBService) Get(ctx context.Context, u CurrentUser, id uint) (model.KBArticle, error) {
	if !u.IsStaff() {
		return model.KBArticle{}, ErrStaffOnly
	}
	a, err := s.kb.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return model.KBArticle{}, ErrArticleNotFound
	}
	return a, err
}

// Create adds an article (admins only).
func (s *KBService) Create(ctx context.Context, u CurrentUser, title, body string) (model.KBArticle, error) {
	a, err := s.validArticle(u, 0, title, body)
	if err != nil {
		return model.KBArticle{}, err
	}
	return s.kb.Create(ctx, a)
}

// Update replaces an article's title and body (admins only).
func (s *KBService) Update(ctx context.Context, u CurrentUser, id uint, title, body string) (model.KBArticle, error) {
	a, err := s.validArticle(u, id, title, body)
	if err != nil {
		return model.KBArticle{}, err
	}
	a, err = s.kb.Update(ctx, a)
	if errors.Is(err, repository.ErrNotFound) {
		return model.KBArticle{}, ErrArticleNotFound
	}
	return a, err
}

// Delete removes an article (admins only).
func (s *KBService) Delete(ctx context.Context, u CurrentUser, id uint) error {
	if !u.IsAdmin() {
		return apperr.Forbidden("Only admins can change the knowledge base")
	}
	err := s.kb.Delete(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return ErrArticleNotFound
	}
	return err
}

func (s *KBService) validArticle(u CurrentUser, id uint, title, body string) (model.KBArticle, error) {
	if !u.IsAdmin() {
		return model.KBArticle{}, apperr.Forbidden("Only admins can change the knowledge base")
	}
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	details := map[string]string{}
	if n := utf8.RuneCountInString(title); n < 3 || n > 200 {
		details["title"] = "must be 3-200 characters"
	}
	if n := utf8.RuneCountInString(body); n < 10 || n > 20000 {
		details["body"] = "must be 10-20000 characters"
	}
	if len(details) > 0 {
		return model.KBArticle{}, apperr.Validation("Request body is invalid", details)
	}
	return model.KBArticle{ID: id, Title: title, Body: body}, nil
}
