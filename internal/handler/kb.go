package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/middleware"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
)

// ArticleRequest is the body of POST /kb and PUT /kb/:id.
type ArticleRequest struct {
	Title string `json:"title" binding:"required,max=200"`
	Body  string `json:"body"  binding:"required,max=20000"`
}

// KBHandler serves the /kb endpoints.
type KBHandler struct {
	kb *service.KBService
}

// NewKBHandler returns a KBHandler.
func NewKBHandler(kb *service.KBService) *KBHandler {
	return &KBHandler{kb: kb}
}

// List handles GET /kb and GET /kb?q=password+reset (full-text search).
func (h *KBHandler) List(c *gin.Context) {
	articles, err := h.kb.List(c.Request.Context(), middleware.CurrentUser(c), c.Query("q"))
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, articles)
}

// Get handles GET /kb/:id.
func (h *KBHandler) Get(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	a, err := h.kb.Get(c.Request.Context(), middleware.CurrentUser(c), id)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, a)
}

// Create handles POST /kb.
func (h *KBHandler) Create(c *gin.Context) {
	var req ArticleRequest
	if err := bindJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	a, err := h.kb.Create(c.Request.Context(), middleware.CurrentUser(c), req.Title, req.Body)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, a)
}

// Update handles PUT /kb/:id.
func (h *KBHandler) Update(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	var req ArticleRequest
	if err := bindJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	a, err := h.kb.Update(c.Request.Context(), middleware.CurrentUser(c), id, req.Title, req.Body)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, a)
}

// Delete handles DELETE /kb/:id.
func (h *KBHandler) Delete(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	if err := h.kb.Delete(c.Request.Context(), middleware.CurrentUser(c), id); err != nil {
		c.Error(err)
		return
	}
	c.Status(http.StatusNoContent)
}
