package triage

import (
	"context"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// RepoSearcher implements Searcher on top of the GORM repositories.
type RepoSearcher struct {
	Tickets *repository.TicketRepo
	KB      *repository.KBRepo
}

// SimilarResolved searches resolved and closed tickets.
func (s RepoSearcher) SimilarResolved(ctx context.Context, q string, limit int) ([]model.Ticket, error) {
	return s.Tickets.SimilarResolved(ctx, q, limit)
}

// SearchKB searches knowledge-base articles.
func (s RepoSearcher) SearchKB(ctx context.Context, q string, limit int) ([]model.KBArticle, error) {
	return s.KB.Search(ctx, q, limit)
}
