package service

import (
	"context"
	"math"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"

	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// ErrAdminOnly is returned when a non-admin asks for the stats.
var ErrAdminOnly = apperr.Forbidden("Only admins can see the stats")

// StatsLoader runs the aggregate queries.
type StatsLoader interface {
	Load(ctx context.Context) (repository.Stats, error)
}

// StatsService builds the admin stats page.
type StatsService struct {
	stats StatsLoader
}

// NewStatsService returns a StatsService.
func NewStatsService(stats StatsLoader) *StatsService {
	return &StatsService{stats: stats}
}

// Stats is the response of GET /admin/stats.
type Stats struct {
	Tickets       TicketStats `json:"tickets"`
	FirstResponse struct {
		// Tickets counts tickets that have had a staff reply.
		Tickets        int64   `json:"tickets"`
		AverageSeconds float64 `json:"average_seconds"`
	} `json:"first_response"`
	Triage map[string]int64 `json:"triage"`
	Drafts DraftStats       `json:"drafts"`
}

// TicketStats counts tickets by status. Open is everything not resolved
// or closed, i.e. what the team still has to deal with.
type TicketStats struct {
	Total    int64            `json:"total"`
	Open     int64            `json:"open"`
	ByStatus map[string]int64 `json:"by_status"`
}

// DraftStats describes how useful the AI's drafts are.
type DraftStats struct {
	ByStatus map[string]int64 `json:"by_status"`
	Approved int64            `json:"approved"`
	Rejected int64            `json:"rejected"`
	// ApprovalRate is approved / (approved + rejected) over drafts staff
	// actually reviewed; nil until the first review.
	ApprovalRate  *float64 `json:"approval_rate"`
	AvgSteps      float64  `json:"avg_steps"`
	AvgDurationMS float64  `json:"avg_duration_ms"`
}

// Get returns the stats. Admins only.
func (s *StatsService) Get(ctx context.Context, u CurrentUser) (Stats, error) {
	if !u.IsAdmin() {
		return Stats{}, ErrAdminOnly
	}
	raw, err := s.stats.Load(ctx)
	if err != nil {
		return Stats{}, err
	}

	var out Stats
	out.Tickets.ByStatus = raw.TicketsByStatus
	for status, n := range raw.TicketsByStatus {
		out.Tickets.Total += n
		if status != model.StatusResolved && status != model.StatusClosed {
			out.Tickets.Open += n
		}
	}
	out.FirstResponse.Tickets = raw.FirstReplies
	out.FirstResponse.AverageSeconds = round(raw.AvgFirstReplySeconds, 1)
	out.Triage = raw.TriageByStatus
	out.Drafts = DraftStats{
		ByStatus:      raw.DraftsByStatus,
		Approved:      raw.DraftsApproved,
		Rejected:      raw.DraftsRejected,
		AvgSteps:      round(raw.AvgSteps, 1),
		AvgDurationMS: math.Round(raw.AvgDurationMS),
	}
	if reviewed := raw.DraftsApproved + raw.DraftsRejected; reviewed > 0 {
		rate := round(float64(raw.DraftsApproved)/float64(reviewed), 3)
		out.Drafts.ApprovalRate = &rate
	}
	return out, nil
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}
