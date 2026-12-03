package repository

import (
	"context"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"gorm.io/gorm"
)

// Stats is the raw data behind GET /admin/stats.
type Stats struct {
	TicketsByStatus map[string]int64
	TriageByStatus  map[string]int64
	// FirstReplies is how many tickets have had a staff reply, and
	// AvgFirstReplySeconds the average wait for it.
	FirstReplies         int64
	AvgFirstReplySeconds float64
	DraftsByStatus       map[string]int64
	// Reviewed drafts only: superseded drafts were never reviewed and are not
	// a staff decision, so they are not counted here.
	DraftsApproved int64
	DraftsRejected int64
	AvgSteps       float64
	AvgDurationMS  float64
}

// StatsRepo runs the aggregate queries for the admin stats page.
type StatsRepo struct {
	db *gorm.DB
}

// NewStatsRepo returns a StatsRepo using db.
func NewStatsRepo(db *gorm.DB) *StatsRepo {
	return &StatsRepo{db: db}
}

type countRow struct {
	Key   string
	Count int64
}

// Load runs the queries. Every status appears in the maps, with 0 when
// there are no rows, so the response shape never changes.
func (r *StatsRepo) Load(ctx context.Context) (Stats, error) {
	db := r.db.WithContext(ctx)
	s := Stats{
		TicketsByStatus: zeroed(model.Statuses),
		TriageByStatus:  zeroed([]string{model.TriagePending, model.TriageDone, model.TriageFailed}),
		DraftsByStatus:  zeroed([]string{model.DraftPendingReview, model.DraftApproved, model.DraftRejected}),
	}

	for _, q := range []struct {
		column string
		model  any
		into   map[string]int64
	}{
		{"status", &model.Ticket{}, s.TicketsByStatus},
		{"triage_status", &model.Ticket{}, s.TriageByStatus},
		{"status", &model.AIDraft{}, s.DraftsByStatus},
	} {
		var rows []countRow
		if err := db.Model(q.model).Select(q.column + " AS key, count(*) AS count").Group(q.column).Scan(&rows).Error; err != nil {
			return Stats{}, err
		}
		for _, row := range rows {
			q.into[row.Key] = row.Count
		}
	}

	var reply struct {
		N   int64
		Avg float64
	}
	if err := db.Model(&model.Ticket{}).
		Select("count(*) AS n, COALESCE(avg(EXTRACT(EPOCH FROM first_reply_at - created_at)), 0) AS avg").
		Where("first_reply_at IS NOT NULL").Scan(&reply).Error; err != nil {
		return Stats{}, err
	}
	s.FirstReplies, s.AvgFirstReplySeconds = reply.N, reply.Avg

	var drafts struct {
		Approved, Rejected int64
		AvgSteps           float64
		AvgDuration        float64
	}
	if err := db.Model(&model.AIDraft{}).Select(`
		count(*) FILTER (WHERE status = 'approved' AND reviewed_at IS NOT NULL) AS approved,
		count(*) FILTER (WHERE status = 'rejected' AND reviewed_at IS NOT NULL) AS rejected,
		COALESCE(avg(steps), 0) AS avg_steps,
		COALESCE(avg(duration_ms), 0) AS avg_duration`).Scan(&drafts).Error; err != nil {
		return Stats{}, err
	}
	s.DraftsApproved, s.DraftsRejected = drafts.Approved, drafts.Rejected
	s.AvgSteps, s.AvgDurationMS = drafts.AvgSteps, drafts.AvgDuration
	return s, nil
}

func zeroed(keys []string) map[string]int64 {
	m := make(map[string]int64, len(keys))
	for _, k := range keys {
		m[k] = 0
	}
	return m
}
