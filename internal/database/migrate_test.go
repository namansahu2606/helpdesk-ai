package database_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/namansahu2606/helpdesk-ai/internal/database"
	"github.com/namansahu2606/helpdesk-ai/internal/testdb"
	"go.uber.org/zap"
)

func TestMigrateAppliesNewFilesOnce(t *testing.T) {
	// testdb.Open has already applied the real migrations.
	db := testdb.Open(t, "database_test")
	ctx := context.Background()
	_ = db.Exec("DROP TABLE IF EXISTS extra; DELETE FROM schema_migrations WHERE version LIKE '9%'")

	files := fstest.MapFS{
		"9001_extra.sql": {Data: []byte("CREATE TABLE extra (id INT);")},
		"9002_more.sql":  {Data: []byte("INSERT INTO extra VALUES (1);")},
		"notes.txt":      {Data: []byte("ignored: not a .sql file")},
	}
	for i := 0; i < 2; i++ { // the second run must be a no-op
		if err := database.Migrate(ctx, db, files, zap.NewNop()); err != nil {
			t.Fatal(err)
		}
	}
	var rows int64
	db.Raw("SELECT count(*) FROM extra").Scan(&rows)
	if rows != 1 {
		t.Errorf("extra has %d rows: a migration ran twice or not at all", rows)
	}
}

func TestFailedMigrationLeavesNothingBehind(t *testing.T) {
	db := testdb.Open(t, "database_test")
	ctx := context.Background()
	_ = db.Exec("DROP TABLE IF EXISTS half; DELETE FROM schema_migrations WHERE version LIKE '9%'")

	files := fstest.MapFS{
		"9100_broken.sql": {Data: []byte("CREATE TABLE half (id INT); INSERT INTO missing_table VALUES (1);")},
	}
	err := database.Migrate(ctx, db, files, zap.NewNop())
	if err == nil || !strings.Contains(err.Error(), "9100_broken.sql") {
		t.Fatalf("err = %v", err)
	}
	var tables, recorded int64
	db.Raw("SELECT count(*) FROM pg_tables WHERE schemaname = current_schema() AND tablename = 'half'").Scan(&tables)
	db.Raw("SELECT count(*) FROM schema_migrations WHERE version = '9100_broken.sql'").Scan(&recorded)
	if tables != 0 || recorded != 0 {
		t.Errorf("half-applied migration: table %d, recorded %d", tables, recorded)
	}
}

func TestConnectFailsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("database test")
	}
	_, err := database.Connect(context.Background(), "postgres://nobody:wrong@127.0.0.1:1/none?sslmode=disable&connect_timeout=2", zap.NewNop())
	if err == nil {
		t.Error("connected to a closed port")
	}
}
