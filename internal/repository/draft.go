package repository

import (
	"context"
	"errors"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrConflict means the row changed under us: a draft was already reviewed,
// or triage is already queued. The service turns it into a 409.
var ErrConflict = errors.New("conflict")

// DraftRepo stores AI drafts and the ticket's triage state. It is used by
// the triage worker pool (saving results) and by the review endpoints.
type DraftRepo struct {
	db *gorm.DB
}

// NewDraftRepo returns a DraftRepo using db.
func NewDraftRepo(db *gorm.DB) *DraftRepo {
	return &DraftRepo{db: db}
}

// Ticket loads a ticket for the triage worker.
func (r *DraftRepo) Ticket(ctx context.Context, id uint) (model.Ticket, error) {
	var t model.Ticket
	err := r.db.WithContext(ctx).First(&t, id).Error
	return t, notFound(err)
}

// PendingIDs returns tickets still waiting for triage, oldest first. The
// pool queues them again at startup, because its in-memory queue does not
// survive a restart.
func (r *DraftRepo) PendingIDs(ctx context.Context) ([]uint, error) {
	var ids []uint
	err := r.db.WithContext(ctx).Model(&model.Ticket{}).
		Where("triage_status = ?", model.TriagePending).Order("id").Pluck("id", &ids).Error
	return ids, err
}

// SaveDraft stores a finished triage run in one transaction: any older
// draft still waiting for review is marked superseded, the new draft is
// inserted, and the ticket's triage state becomes done.
func (r *DraftRepo) SaveDraft(ctx context.Context, d model.AIDraft) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.AIDraft{}).
			Where("ticket_id = ? AND status = ?", d.TicketID, model.DraftPendingReview).
			Updates(map[string]any{"status": model.DraftRejected, "reject_reason": model.SupersededReason}).Error; err != nil {
			return err
		}
		d.ID, d.Status = 0, model.DraftPendingReview
		if err := tx.Create(&d).Error; err != nil {
			return err
		}
		return setTriage(tx, d.TicketID, model.TriageDone, nil)
	})
}

// MarkFailed records a failed run so staff can see why and re-run it.
func (r *DraftRepo) MarkFailed(ctx context.Context, ticketID uint, reason string) error {
	return setTriage(r.db.WithContext(ctx), ticketID, model.TriageFailed, &reason)
}

// Requeue sets a ticket back to pending for a re-run. It only succeeds if
// triage is not already pending, so two clicks on "re-run" cannot queue the
// same ticket twice (ErrConflict).
func (r *DraftRepo) Requeue(ctx context.Context, ticketID uint) error {
	res := r.db.WithContext(ctx).Model(&model.Ticket{}).
		Where("id = ? AND triage_status <> ?", ticketID, model.TriagePending).
		Updates(map[string]any{"triage_status": model.TriagePending, "triage_error": nil})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrConflict
	}
	return nil
}

func setTriage(db *gorm.DB, ticketID uint, status string, reason *string) error {
	return db.Model(&model.Ticket{}).Where("id = ?", ticketID).
		Updates(map[string]any{"triage_status": status, "triage_error": reason}).Error
}

// Latest returns the newest draft for a ticket.
func (r *DraftRepo) Latest(ctx context.Context, ticketID uint) (model.AIDraft, error) {
	var d model.AIDraft
	err := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID).Order("id DESC").First(&d).Error
	return d, notFound(err)
}

// ApproveFunc applies the business rules of an approval to the locked draft
// and ticket, and returns the message to post. Returning an error rolls the
// whole approval back.
type ApproveFunc func(d *model.AIDraft, t *model.Ticket) (model.Message, error)

// Approve runs an approval as one transaction. The draft and the ticket
// rows are locked (SELECT ... FOR UPDATE) so two staff approving at once
// cannot both succeed; fn checks the rules on the fresh rows; then the
// message is posted and the ticket and draft are saved. Either all of it
// happens or none of it.
func (r *DraftRepo) Approve(ctx context.Context, draftID uint, fn ApproveFunc) (model.Message, error) {
	var msg model.Message
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var d model.AIDraft
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&d, draftID).Error; err != nil {
			return notFound(err)
		}
		var t model.Ticket
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&t, d.TicketID).Error; err != nil {
			return notFound(err)
		}

		m, err := fn(&d, &t)
		if err != nil {
			return err
		}
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		t.Messages = nil
		if err := tx.Omit(triageColumns...).Save(&t).Error; err != nil {
			return err
		}
		if err := tx.Save(&d).Error; err != nil {
			return err
		}
		msg = m
		return nil
	})
	return msg, err
}

// Reject marks a draft rejected. The status condition makes it safe
// against a concurrent approve or reject (ErrConflict).
func (r *DraftRepo) Reject(ctx context.Context, draftID, reviewerID uint, reason string, at time.Time) (model.AIDraft, error) {
	res := r.db.WithContext(ctx).Model(&model.AIDraft{}).
		Where("id = ? AND status = ?", draftID, model.DraftPendingReview).
		Updates(map[string]any{
			"status": model.DraftRejected, "reviewed_by": reviewerID, "reviewed_at": at, "reject_reason": reason,
		})
	if res.Error != nil {
		return model.AIDraft{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.AIDraft{}, ErrConflict
	}
	var d model.AIDraft
	err := r.db.WithContext(ctx).First(&d, draftID).Error
	return d, err
}
