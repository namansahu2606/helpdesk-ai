// Package service holds the business rules: who may do what, how ticket
// status changes, and how AI drafts are approved. Services depend on small
// repository interfaces defined here, so they can be tested with in-memory
// fakes.
package service

import "github.com/namansahu2606/helpdesk-ai/internal/model"

// CurrentUser is the authenticated caller, as loaded by the auth middleware
// on every request. Role comes from the database, not from the token, so a
// role change takes effect on the next request.
type CurrentUser struct {
	ID   uint
	Role string
}

// IsStaff reports whether the caller works on the support team. Admins can
// do everything staff can.
func (u CurrentUser) IsStaff() bool {
	return u.Role == model.RoleStaff || u.Role == model.RoleAdmin
}

// IsAdmin reports whether the caller is an admin.
func (u CurrentUser) IsAdmin() bool {
	return u.Role == model.RoleAdmin
}
