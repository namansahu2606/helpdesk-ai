// Package testdb gives database tests a migrated Postgres schema of their
// own. It is only imported from _test.go files.
package testdb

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

// DefaultDSN matches the Postgres from docker-compose.yml. Override it with
// TEST_DATABASE_URL.
const DefaultDSN = "postgres://helpdesk:change-me@localhost:5432/helpdesk_test?sslmode=disable"

var (
	mu      sync.Mutex
	schemas = map[string]*gorm.DB{}
)

// Open returns a migrated database whose tables live in the given schema,
// with every table emptied. Each package uses its own schema, so packages
// that run their tests at the same time never touch each other's rows.
// It skips the test under -short and fails with a hint when Postgres is
// unreachable.
func Open(t *testing.T, schema string) *gorm.DB {
	t.Helper()
	if testing.Short() {
		t.Skip("database test: skipped with -short")
	}

	mu.Lock()
	db, ok := schemas[schema]
	if !ok {
		var err error
		db, err = setup(schema)
		if err != nil {
			mu.Unlock()
			t.Fatalf("test database (start Postgres, set TEST_DATABASE_URL, or run go test -short): %v", err)
		}
		schemas[schema] = db
	}
	mu.Unlock()

	var tables []string
	if err := db.Raw(`SELECT tablename FROM pg_tables WHERE schemaname = current_schema() AND tablename <> 'schema_migrations'`).Scan(&tables).Error; err != nil {
		t.Fatal(err)
	}
	if len(tables) > 0 {
		if err := db.Exec("TRUNCATE " + strings.Join(tables, ", ") + " RESTART IDENTITY CASCADE").Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// setup recreates the schema and runs the migrations inside it.
func setup(schema string) (*gorm.DB, error) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = DefaultDSN
	}
	ctx := context.Background()
	admin, err := database.Connect(ctx, dsn, zap.NewNop())
	if err != nil {
		return nil, err
	}
	err = admin.Exec(fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE; CREATE SCHEMA %s", schema, schema)).Error
	if sqlDB, dbErr := admin.DB(); dbErr == nil {
		_ = sqlDB.Close()
	}
	if err != nil {
		return nil, err
	}

	u, err := url.Parse(dsn)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	db, err := database.Connect(ctx, u.String(), zap.NewNop())
	if err != nil {
		return nil, err
	}
	return db, database.Migrate(ctx, db, migrations.Files, zap.NewNop())
}
