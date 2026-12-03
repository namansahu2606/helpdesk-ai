package service

import (
	"context"
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

type fakeStats struct{ s repository.Stats }

func (f fakeStats) Load(context.Context) (repository.Stats, error) { return f.s, nil }

func TestStats(t *testing.T) {
	svc := NewStatsService(fakeStats{repository.Stats{
		TicketsByStatus:      map[string]int64{"open": 3, "in_progress": 1, "waiting_customer": 2, "resolved": 4, "closed": 1},
		TriageByStatus:       map[string]int64{"pending": 1, "done": 9, "failed": 1},
		FirstReplies:         7,
		AvgFirstReplySeconds: 1234.5678,
		DraftsByStatus:       map[string]int64{"pending_review": 2, "approved": 6, "rejected": 3},
		DraftsApproved:       6,
		DraftsRejected:       2,
		AvgSteps:             3.456,
		AvgDurationMS:        41234.6,
	}})

	if _, err := svc.Get(context.Background(), ravi); errCode(err) != apperr.CodeForbidden {
		t.Errorf("staff err = %v", err)
	}
	s, err := svc.Get(context.Background(), meera)
	if err != nil {
		t.Fatal(err)
	}
	if s.Tickets.Total != 11 || s.Tickets.Open != 6 {
		t.Errorf("tickets = %+v", s.Tickets)
	}
	if s.FirstResponse.Tickets != 7 || s.FirstResponse.AverageSeconds != 1234.6 {
		t.Errorf("first response = %+v", s.FirstResponse)
	}
	// 6 approved of 8 reviewed; the superseded rejection is not a review.
	if s.Drafts.ApprovalRate == nil || *s.Drafts.ApprovalRate != 0.75 {
		t.Errorf("approval rate = %v", s.Drafts.ApprovalRate)
	}
	if s.Drafts.AvgSteps != 3.5 || s.Drafts.AvgDurationMS != 41235 {
		t.Errorf("drafts = %+v", s.Drafts)
	}
}

func TestStatsWithoutReviews(t *testing.T) {
	s, err := NewStatsService(fakeStats{}).Get(context.Background(), meera)
	if err != nil || s.Drafts.ApprovalRate != nil {
		t.Errorf("approval rate = %v, err = %v; want nil before any review", s.Drafts.ApprovalRate, err)
	}
}
