package handler

import (
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/testdb"
	"gorm.io/gorm"
)

// openTestDB returns a clean, migrated database in this package's own
// schema.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	return testdb.Open(t, "handler_test")
}
