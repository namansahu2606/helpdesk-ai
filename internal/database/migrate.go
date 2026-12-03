package database

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// schemaMigration records one applied migration file.
type schemaMigration struct {
	Version   string `gorm:"primaryKey;size:255"`
	AppliedAt time.Time
}

// Migrate applies every *.sql file in files that has not been applied yet,
// in file-name order (0001_..., 0002_...). Each file runs in its own
// transaction together with its row in schema_migrations, so a failing
// migration leaves no half-applied schema behind.
//
// Migrations are forward-only: to change the schema, add a new file; never
// edit one that has already been applied somewhere.
func Migrate(ctx context.Context, db *gorm.DB, files fs.FS, log *zap.Logger) error {
	if err := db.WithContext(ctx).AutoMigrate(&schemaMigration{}); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	slices.Sort(names)

	var applied []string
	if err := db.WithContext(ctx).Model(&schemaMigration{}).Pluck("version", &applied).Error; err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}

	for _, name := range names {
		if slices.Contains(applied, name) {
			continue
		}
		sql, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(string(sql)).Error; err != nil {
				return err
			}
			return tx.Create(&schemaMigration{Version: name, AppliedAt: time.Now()}).Error
		})
		if err != nil {
			return fmt.Errorf("apply migration %s: %w", path.Base(name), err)
		}
		log.Info("applied migration", zap.String("version", name))
	}
	return nil
}
