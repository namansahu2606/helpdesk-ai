package repository

import (
	"context"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// kbDocument and ticketDocument must match the GIN index expressions in
// migrations/0003_knowledge_base.sql exactly, or the index is not used.
const (
	kbDocument     = "to_tsvector('english', title || ' ' || body)"
	ticketDocument = "to_tsvector('english', subject || ' ' || body)"

	// anyWord turns the search text into a query matching any of its
	// words (plainto_tsquery alone requires all of them). plainto_tsquery
	// still does the parsing, so the text is never tsquery syntax, and its
	// output lexemes are quoted and cannot contain '&'. ts_rank then puts
	// the documents matching the most words first.
	anyWord = "replace(plainto_tsquery('english', ?)::text, ' & ', ' | ')::tsquery"
)

// KBRepo stores knowledge-base articles.
type KBRepo struct {
	db *gorm.DB
}

// NewKBRepo returns a KBRepo using db.
func NewKBRepo(db *gorm.DB) *KBRepo {
	return &KBRepo{db: db}
}

// Create inserts an article.
func (r *KBRepo) Create(ctx context.Context, a model.KBArticle) (model.KBArticle, error) {
	err := r.db.WithContext(ctx).Create(&a).Error
	return a, err
}

// FindByID returns one article.
func (r *KBRepo) FindByID(ctx context.Context, id uint) (model.KBArticle, error) {
	var a model.KBArticle
	err := r.db.WithContext(ctx).First(&a, id).Error
	return a, notFound(err)
}

// List returns every article, most recently updated first.
func (r *KBRepo) List(ctx context.Context) ([]model.KBArticle, error) {
	out := []model.KBArticle{}
	err := r.db.WithContext(ctx).Order("updated_at DESC").Order("id DESC").Find(&out).Error
	return out, err
}

// Update replaces an article's title and body. updated_at comes from the
// app clock, like on create, so the two are always comparable.
func (r *KBRepo) Update(ctx context.Context, a model.KBArticle) (model.KBArticle, error) {
	res := r.db.WithContext(ctx).Model(&model.KBArticle{ID: a.ID}).
		Updates(map[string]any{"title": a.Title, "body": a.Body, "updated_at": time.Now()})
	if res.Error != nil {
		return model.KBArticle{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.KBArticle{}, ErrNotFound
	}
	return r.FindByID(ctx, a.ID)
}

// Delete removes an article.
func (r *KBRepo) Delete(ctx context.Context, id uint) error {
	res := r.db.WithContext(ctx).Delete(&model.KBArticle{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// Search returns up to limit articles matching q, best match first.
// q is plain words (no operators), so any user or model input is safe to
// pass, and stemming means "resetting" finds "reset".
func (r *KBRepo) Search(ctx context.Context, q string, limit int) ([]model.KBArticle, error) {
	out := []model.KBArticle{}
	err := r.db.WithContext(ctx).
		Where(kbDocument+" @@ "+anyWord, q).
		Clauses(rankedBy(kbDocument, q)).
		Limit(limit).
		Find(&out).Error
	return out, err
}

// SimilarResolved returns up to limit resolved or closed tickets matching q,
// best match first, each with its public messages (never internal notes) so
// the agent can see how the team answered.
func (r *TicketRepo) SimilarResolved(ctx context.Context, q string, limit int) ([]model.Ticket, error) {
	out := []model.Ticket{}
	err := r.db.WithContext(ctx).
		Preload("Messages", func(db *gorm.DB) *gorm.DB {
			return db.Where("internal = false").Order("created_at, id")
		}).
		Where("status IN ?", []string{model.StatusResolved, model.StatusClosed}).
		Where(ticketDocument+" @@ "+anyWord, q).
		Clauses(rankedBy(ticketDocument, q)).
		Limit(limit).
		Find(&out).Error
	return out, err
}

// rankedBy orders full-text matches best first, newest first on ties.
// It is a single ORDER BY expression because GORM's Order() silently drops
// expressions that carry bound parameters, and the query text must be bound.
func rankedBy(document, q string) clause.OrderBy {
	return clause.OrderBy{Expression: clause.Expr{
		SQL:                "ts_rank(" + document + ", " + anyWord + ") DESC, updated_at DESC",
		Vars:               []any{q},
		WithoutParentheses: true,
	}}
}
