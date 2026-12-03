package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/middleware"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
)

// CreateTicketRequest is the body of POST /tickets. The customer comes from
// the token, never from the body.
type CreateTicketRequest struct {
	Subject string `json:"subject" binding:"required,max=200"`
	Body    string `json:"body"    binding:"required,max=10000"`
}

// ReplyRequest is the body of POST /tickets/:id/messages.
type ReplyRequest struct {
	Body     string `json:"body"     binding:"required,max=10000"`
	Internal bool   `json:"internal"`
}

// UpdateTicketRequest is the body of PATCH /tickets/:id. AssigneeID is raw
// JSON so that null (unassign) and a missing field (leave as is) differ.
type UpdateTicketRequest struct {
	Status     *string         `json:"status"`
	Priority   *string         `json:"priority"`
	Category   *string         `json:"category"`
	AssigneeID json.RawMessage `json:"assignee_id"`
}

// TicketListResponse is one page of tickets.
type TicketListResponse struct {
	Items any   `json:"items"`
	Page  int   `json:"page"`
	Limit int   `json:"limit"`
	Total int64 `json:"total"`
}

// CustomerTicket is the customer's view of a ticket. It leaves out the
// staff-only fields (priority, assignee, triage status), so they cannot leak
// even if a client forgets to hide them.
type CustomerTicket struct {
	ID         uint              `json:"id"`
	Subject    string            `json:"subject"`
	Body       string            `json:"body"`
	Status     string            `json:"status"`
	Category   string            `json:"category"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
	ResolvedAt *time.Time        `json:"resolved_at"`
	Messages   []CustomerMessage `json:"messages,omitempty"`
}

// CustomerMessage is a message as the customer sees it.
type CustomerMessage struct {
	ID        uint      `json:"id"`
	Body      string    `json:"body"`
	From      string    `json:"from"` // "you" or "support"
	CreatedAt time.Time `json:"created_at"`
}

// TicketHandler serves the /tickets endpoints.
type TicketHandler struct {
	tickets *service.TicketService
}

// NewTicketHandler returns a TicketHandler.
func NewTicketHandler(tickets *service.TicketService) *TicketHandler {
	return &TicketHandler{tickets: tickets}
}

// Create handles POST /tickets. It answers 201 at once; triage runs in the
// background.
func (h *TicketHandler) Create(c *gin.Context) {
	var req CreateTicketRequest
	if err := bindJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	u := middleware.CurrentUser(c)
	t, err := h.tickets.Create(c.Request.Context(), u, req.Subject, req.Body)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, viewFor(u, t))
}

// List handles GET /tickets?status=&priority=&category=&assignee=me&page=&limit=.
func (h *TicketHandler) List(c *gin.Context) {
	page, err1 := queryInt(c, "page")
	limit, err2 := queryInt(c, "limit")
	if err1 != nil || err2 != nil {
		c.Error(apperr.Validation("Query is invalid", map[string]string{"page/limit": "must be whole numbers"}))
		return
	}
	u := middleware.CurrentUser(c)
	res, err := h.tickets.List(c.Request.Context(), u, service.ListParams{
		Status:   c.Query("status"),
		Priority: c.Query("priority"),
		Category: c.Query("category"),
		Assignee: c.Query("assignee"),
		Page:     page,
		Limit:    limit,
	})
	if err != nil {
		c.Error(err)
		return
	}

	var items any = res.Items
	if !u.IsStaff() {
		views := make([]CustomerTicket, len(res.Items))
		for i, t := range res.Items {
			views[i] = customerView(t)
		}
		items = views
	}
	c.JSON(http.StatusOK, TicketListResponse{Items: items, Page: res.Page, Limit: res.Limit, Total: res.Total})
}

// Get handles GET /tickets/:id.
func (h *TicketHandler) Get(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	u := middleware.CurrentUser(c)
	t, err := h.tickets.Get(c.Request.Context(), u, id)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, viewFor(u, t))
}

// Reply handles POST /tickets/:id/messages.
func (h *TicketHandler) Reply(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	var req ReplyRequest
	if err := bindJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	u := middleware.CurrentUser(c)
	m, err := h.tickets.Reply(c.Request.Context(), u, id, req.Body, req.Internal)
	if err != nil {
		c.Error(err)
		return
	}
	if !u.IsStaff() {
		c.JSON(http.StatusCreated, CustomerMessage{ID: m.ID, Body: m.Body, From: "you", CreatedAt: m.CreatedAt})
		return
	}
	c.JSON(http.StatusCreated, m)
}

// Update handles PATCH /tickets/:id.
func (h *TicketHandler) Update(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	var req UpdateTicketRequest
	if err := bindJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	up := service.TicketUpdate{Status: req.Status, Priority: req.Priority, Category: req.Category}
	if len(req.AssigneeID) > 0 {
		up.SetAssignee = true
		if !bytes.Equal(req.AssigneeID, []byte("null")) {
			var assignee uint
			if err := json.Unmarshal(req.AssigneeID, &assignee); err != nil || assignee == 0 {
				c.Error(apperr.Validation("Request body is invalid", map[string]string{"assignee_id": "must be a user ID or null"}))
				return
			}
			up.AssigneeID = &assignee
		}
	}
	if up.Status == nil && up.Priority == nil && up.Category == nil && !up.SetAssignee {
		c.Error(apperr.Validation("Request body is invalid", map[string]string{"body": "set at least one of status, priority, category, assignee_id"}))
		return
	}

	u := middleware.CurrentUser(c)
	t, err := h.tickets.Update(c.Request.Context(), u, id, up)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, viewFor(u, t))
}

// viewFor picks the DTO for the caller's role.
func viewFor(u service.CurrentUser, t model.Ticket) any {
	if u.IsStaff() {
		return t
	}
	return customerView(t)
}

func customerView(t model.Ticket) CustomerTicket {
	v := CustomerTicket{
		ID: t.ID, Subject: t.Subject, Body: t.Body, Status: t.Status, Category: t.Category,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, ResolvedAt: t.ResolvedAt,
	}
	for _, m := range t.Messages {
		if m.Internal {
			// The service already removed these; this is a second guard.
			continue
		}
		from := "support"
		if m.AuthorID == t.CustomerID {
			from = "you"
		}
		v.Messages = append(v.Messages, CustomerMessage{ID: m.ID, Body: m.Body, From: from, CreatedAt: m.CreatedAt})
	}
	return v
}

// queryInt reads an optional integer query parameter; missing means 0.
func queryInt(c *gin.Context, name string) (int, error) {
	v := c.Query(name)
	if v == "" {
		return 0, nil
	}
	return strconv.Atoi(v)
}
