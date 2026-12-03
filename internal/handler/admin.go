package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/middleware"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
)

// ChangeRoleRequest is the body of PATCH /admin/users/:id/role.
type ChangeRoleRequest struct {
	Role string `json:"role" binding:"required,oneof=customer staff admin"`
}

// AdminHandler serves the /admin endpoints. The router only lets admins in.
type AdminHandler struct {
	users *service.UserService
}

// NewAdminHandler returns an AdminHandler.
func NewAdminHandler(users *service.UserService) *AdminHandler {
	return &AdminHandler{users: users}
}

// ListUsers handles GET /admin/users.
func (h *AdminHandler) ListUsers(c *gin.Context) {
	users, err := h.users.List(c.Request.Context())
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, users)
}

// ChangeRole handles PATCH /admin/users/:id/role.
func (h *AdminHandler) ChangeRole(c *gin.Context) {
	id, err := pathID(c, "id")
	if err != nil {
		c.Error(err)
		return
	}
	var req ChangeRoleRequest
	if err := bindJSON(c, &req); err != nil {
		c.Error(err)
		return
	}
	user, err := h.users.ChangeRole(c.Request.Context(), middleware.CurrentUser(c), id, req.Role)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, user)
}
