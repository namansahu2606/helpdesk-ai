package model

import "time"

// Ticket statuses. See the README for who may move a ticket between them.
const (
	StatusOpen            = "open"             // new, nobody has replied
	StatusInProgress      = "in_progress"      // staff are working on it
	StatusWaitingCustomer = "waiting_customer" // staff replied and need an answer
	StatusResolved        = "resolved"         // fixed; the customer can reopen by replying
	StatusClosed          = "closed"           // finished; no more replies
)

// Ticket priorities, from least to most urgent.
const (
	PriorityLow    = "low"
	PriorityMedium = "medium"
	PriorityHigh   = "high"
	PriorityUrgent = "urgent"
)

// Ticket categories.
const (
	CategoryBilling   = "billing"
	CategoryTechnical = "technical"
	CategoryAccount   = "account"
	CategoryOther     = "other"
)

// Triage statuses: where the AI agent is with a ticket.
const (
	TriagePending = "pending" // waiting for, or being read by, the agent
	TriageDone    = "done"    // a draft was saved
	TriageFailed  = "failed"  // the agent gave up; staff can re-run it
)

// Valid values, used for validation in the service layer and the agent tools.
var (
	Statuses   = []string{StatusOpen, StatusInProgress, StatusWaitingCustomer, StatusResolved, StatusClosed}
	Priorities = []string{PriorityLow, PriorityMedium, PriorityHigh, PriorityUrgent}
	Categories = []string{CategoryBilling, CategoryTechnical, CategoryAccount, CategoryOther}
)

// Ticket is one customer request.
type Ticket struct {
	ID           uint   `gorm:"primaryKey" json:"id"`
	Subject      string `gorm:"size:200;not null" json:"subject"`
	Body         string `gorm:"type:text;not null" json:"body"`
	Status       string `gorm:"size:20;not null;default:open;index" json:"status"`
	Priority     string `gorm:"size:10;not null;default:medium;index" json:"priority"`
	Category     string `gorm:"size:20;not null;default:other" json:"category"`
	CustomerID   uint   `gorm:"not null;index" json:"customer_id"`
	AssigneeID   *uint  `gorm:"index" json:"assignee_id"` // nil = unassigned
	TriageStatus string `gorm:"size:10;not null;default:pending" json:"triage_status"`
	// TriageError says why the last triage run failed (staff only).
	TriageError  *string    `json:"triage_error,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	FirstReplyAt *time.Time `json:"first_reply_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`

	// Messages is only loaded by queries that ask for it.
	Messages []Message `gorm:"foreignKey:TicketID" json:"messages,omitempty"`
}

// Message is a reply on a ticket. Internal messages are staff-only notes
// that customers never see.
type Message struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	TicketID  uint      `gorm:"not null;index" json:"ticket_id"`
	AuthorID  uint      `gorm:"not null" json:"author_id"`
	Body      string    `gorm:"type:text;not null" json:"body"`
	Internal  bool      `gorm:"not null;default:false" json:"internal"`
	CreatedAt time.Time `json:"created_at"`
}
