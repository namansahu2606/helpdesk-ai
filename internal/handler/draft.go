package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/middleware"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
)

// ApproveRequest is the optional body of POST /tickets/:id/ai-draft/approve.
// Leave a field out to accept the agent's suggestion as is.
type ApproveRequest struct {
	Reply    *string `json:"reply"`
	Category *string `json:"category"`
	Priority *string `json:"priority"`
}

// RejectRequest is the optional body of POST /tickets/:id/ai-draft/reject.
type RejectRequest struct {
	Reason string `json:"reason"`
}

// RerunResponse answers POST /tickets/:id/triage.
type RerunResponse struct {
	TicketID     uint   `json:"ticket_id"`
	TriageStatus string `json:"triage_status"`
	// Queued is false when the queue was full; the ticket is still pending
	// and will be triaged after the next restart.
	Queued bool `json:"queued"`
}

// DraftHandler serves the AI draft review endpoints. The service lets only
// staff and admins in; customers get 403.
type DraftHandler struct {
	drafts *service.DraftService
}

// NewDraftHandler returns a DraftHandler.
func NewDraftHandler(drafts *service.DraftService) *DraftHandler {
	return &DraftHandler{drafts: drafts}
}

// Get handles GET /tickets/:id/ai-draft: the triage state and latest draft.
func (h *DraftHandler) Get(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	v, err := h.drafts.Get(c.Request.Context(), middleware.CurrentUser(c), id)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, v)
}

// Approve handles POST /tickets/:id/ai-draft/approve and returns the posted
// message.
func (h *DraftHandler) Approve(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	var req ApproveRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	m, err := h.drafts.Approve(c.Request.Context(), middleware.CurrentUser(c), id,
		service.Approval{Reply: req.Reply, Category: req.Category, Priority: req.Priority})
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, m)
}

// Reject handles POST /tickets/:id/ai-draft/reject.
func (h *DraftHandler) Reject(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	var req RejectRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	d, err := h.drafts.Reject(c.Request.Context(), middleware.CurrentUser(c), id, req.Reason)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// Rerun handles POST /tickets/:id/triage. It answers 202: the run happens
// in the background.
func (h *DraftHandler) Rerun(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	queued, err := h.drafts.Rerun(c.Request.Context(), middleware.CurrentUser(c), id)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusAccepted, RerunResponse{TicketID: id, TriageStatus: "pending", Queued: queued})
}

// StatsHandler serves GET /admin/stats.
type StatsHandler struct {
	stats *service.StatsService
}

// NewStatsHandler returns a StatsHandler.
func NewStatsHandler(stats *service.StatsService) *StatsHandler {
	return &StatsHandler{stats: stats}
}

// Get handles GET /admin/stats.
func (h *StatsHandler) Get(c *gin.Context) {
	s, err := h.stats.Get(c.Request.Context(), middleware.CurrentUser(c))
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, s)
}
