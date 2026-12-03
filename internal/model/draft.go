package model

import "time"

// AI draft review states.
const (
	DraftPendingReview = "pending_review" // waiting for a staff member
	DraftApproved      = "approved"       // posted to the customer
	DraftRejected      = "rejected"       // discarded by staff, or superseded by a newer run
)

// SupersededReason is the reject reason given to a draft that was still
// waiting for review when a newer triage run replaced it. These drafts have
// no reviewer and are left out of the approval rate.
const SupersededReason = "superseded by a newer triage run"

// AIDraft is what the triage agent suggests for a ticket. Nothing in it
// reaches the customer until a staff member approves it.
type AIDraft struct {
	ID                uint       `gorm:"primaryKey" json:"id"`
	TicketID          uint       `gorm:"not null;index" json:"ticket_id"`
	SuggestedCategory string     `gorm:"size:20" json:"suggested_category"`
	SuggestedPriority string     `gorm:"size:10" json:"suggested_priority"`
	Reply             string     `gorm:"type:text" json:"reply"`
	Summary           string     `gorm:"type:text" json:"summary"`
	Status            string     `gorm:"size:20;not null;default:pending_review" json:"status"`
	ReviewedBy        *uint      `json:"reviewed_by"`
	ReviewedAt        *time.Time `json:"reviewed_at"`
	RejectReason      string     `gorm:"type:text" json:"reject_reason,omitempty"`
	Model             string     `gorm:"size:100" json:"model"`
	Steps             int        `json:"steps"`
	// DurationMS is how long the agent took, for the stats page.
	DurationMS int64     `json:"duration_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

// TableName keeps GORM from guessing "a_i_drafts".
func (AIDraft) TableName() string { return "ai_drafts" }
