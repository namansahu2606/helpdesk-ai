package repository

import (
	"context"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"gorm.io/gorm"
)

// TicketFilter narrows a ticket list. Empty fields mean "any".
type TicketFilter struct {
	CustomerID uint // only this customer's tickets (used for customers)
	Status     string
	Priority   string
	Category   string
	AssigneeID uint // only tickets assigned to this user
	Unassigned bool // only tickets with no assignee
	// QueueOrder sorts by priority (urgent first) and then oldest first, the
	// order staff should work through. Otherwise newest first.
	QueueOrder bool
	Limit      int
	Offset     int
}

// priorityRank orders priorities for the staff queue. It is a constant SQL
// fragment, never built from user input.
const priorityRank = "CASE priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END"

// TicketRepo stores tickets and their messages.
type TicketRepo struct {
	db *gorm.DB
}

// NewTicketRepo returns a TicketRepo using db.
func NewTicketRepo(db *gorm.DB) *TicketRepo {
	return &TicketRepo{db: db}
}

// Create inserts a ticket and returns it with its ID.
func (r *TicketRepo) Create(ctx context.Context, t model.Ticket) (model.Ticket, error) {
	err := r.db.WithContext(ctx).Create(&t).Error
	return t, err
}

// FindByID returns a ticket without its messages.
func (r *TicketRepo) FindByID(ctx context.Context, id uint) (model.Ticket, error) {
	var t model.Ticket
	err := r.db.WithContext(ctx).First(&t, id).Error
	return t, notFound(err)
}

// FindWithMessages returns a ticket with all its messages, oldest first.
// Filtering out internal notes for customers is the service's job.
func (r *TicketRepo) FindWithMessages(ctx context.Context, id uint) (model.Ticket, error) {
	var t model.Ticket
	err := r.db.WithContext(ctx).
		Preload("Messages", func(db *gorm.DB) *gorm.DB { return db.Order("created_at, id") }).
		First(&t, id).Error
	return t, notFound(err)
}

// List returns one page of tickets matching f, and the total number of
// matches so clients can page through them.
func (r *TicketRepo) List(ctx context.Context, f TicketFilter) ([]model.Ticket, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.Ticket{})
	if f.CustomerID != 0 {
		q = q.Where("customer_id = ?", f.CustomerID)
	}
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	if f.Priority != "" {
		q = q.Where("priority = ?", f.Priority)
	}
	if f.Category != "" {
		q = q.Where("category = ?", f.Category)
	}
	if f.AssigneeID != 0 {
		q = q.Where("assignee_id = ?", f.AssigneeID)
	}
	if f.Unassigned {
		q = q.Where("assignee_id IS NULL")
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if f.QueueOrder {
		q = q.Order(priorityRank).Order("created_at ASC").Order("id ASC")
	} else {
		q = q.Order("created_at DESC").Order("id DESC")
	}
	tickets := []model.Ticket{}
	err := q.Limit(f.Limit).Offset(f.Offset).Find(&tickets).Error
	return tickets, total, err
}

// triageColumns are owned by the triage worker and written only with
// targeted updates (see DraftRepo). Saving a whole ticket skips them, so a
// staff edit made while a run is in progress cannot reset triage_status to
// a stale value.
var triageColumns = []string{"Messages", "TriageStatus", "TriageError"}

// Save writes every field of t except the triage columns. The service loads
// the ticket, applies its rules, and saves the result.
func (r *TicketRepo) Save(ctx context.Context, t model.Ticket) (model.Ticket, error) {
	t.Messages = nil
	err := r.db.WithContext(ctx).Omit(triageColumns...).Save(&t).Error
	return t, err
}

// AddMessage inserts m and saves the ticket's new state (status, timestamps)
// in one transaction, so a reply is never stored without its status change
// or the other way round.
func (r *TicketRepo) AddMessage(ctx context.Context, m model.Message, t model.Ticket) (model.Message, error) {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		t.Messages = nil
		return tx.Omit(triageColumns...).Save(&t).Error
	})
	return m, err
}
