package handler

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/database"
	"github.com/namansahu2606/helpdesk-ai/migrations"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// defaultTestDSN matches the Postgres from docker-compose.yml. Override it
// with TEST_DATABASE_URL.
const defaultTestDSN = "postgres://helpdesk:change-me@localhost:5432/helpdesk_test?sslmode=disable"

// testSchema isolates this package's tables, so packages that run their
// database tests at the same time never touch each other's rows.
const testSchema = "handler_test"

var (
	testDBOnce sync.Once
	testDB     *gorm.DB
	testDBErr  error
)

// openTestDB returns a migrated database with every table emptied. It skips
// the test under -short, and fails with a hint when Postgres is unreachable.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if testing.Short() {
		t.Skip("database test: skipped with -short")
	}
	testDBOnce.Do(func() { testDB, testDBErr = setupSchema() })
	if testDBErr != nil {
		t.Fatalf("test database (start Postgres, set TEST_DATABASE_URL, or run go test -short): %v", testDBErr)
	}

	var tables []string
	if err := testDB.Raw(`SELECT tablename FROM pg_tables WHERE schemaname = current_schema() AND tablename <> 'schema_migrations'`).Scan(&tables).Error; err != nil {
		t.Fatal(err)
	}
	if len(tables) > 0 {
		if err := testDB.Exec("TRUNCATE " + strings.Join(tables, ", ") + " RESTART IDENTITY CASCADE").Error; err != nil {
			t.Fatal(err)
		}
	}
	return testDB
}

func setupSchema() (*gorm.DB, error) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = defaultTestDSN
	}
	ctx := context.Background()
	admin, err := database.Connect(ctx, dsn, zap.NewNop())
	if err != nil {
		return nil, err
	}
	if err := admin.Exec(fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE; CREATE SCHEMA %s", testSchema, testSchema)).Error; err != nil {
		return nil, err
	}
	if sqlDB, err := admin.DB(); err == nil {
		_ = sqlDB.Close()
	}

	u, err := url.Parse(dsn)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("search_path", testSchema)
	u.RawQuery = q.Encode()

	db, err := database.Connect(ctx, u.String(), zap.NewNop())
	if err != nil {
		return nil, err
	}
	return db, database.Migrate(ctx, db, migrations.Files, zap.NewNop())
}
