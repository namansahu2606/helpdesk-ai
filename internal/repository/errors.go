// Package repository implements data access with GORM. Repositories return
// the sentinel errors below instead of GORM errors, so the service layer
// never depends on GORM.
package repository

import "errors"

// Sentinel errors returned by the repositories.
var (
	// ErrNotFound means no row matched.
	ErrNotFound = errors.New("record not found")
	// ErrDuplicate means a unique index rejected the row.
	ErrDuplicate = errors.New("duplicate record")
)
