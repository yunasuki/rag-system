package storage

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func Migrate(ctx context.Context, db *sql.DB) error {
	provider, err := newMigrationProvider(db)
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply database migrations: %w", err)
	}
	return nil
}

func RollbackOne(ctx context.Context, db *sql.DB) error {
	provider, err := newMigrationProvider(db)
	if err != nil {
		return err
	}
	if _, err := provider.Down(ctx); err != nil {
		return fmt.Errorf("roll back latest database migration: %w", err)
	}
	return nil
}

func CheckSchema(ctx context.Context, db *sql.DB) error {
	var ledgerExists bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass('public.goose_db_version') IS NOT NULL").Scan(&ledgerExists); err != nil {
		return fmt.Errorf("check Goose migration ledger: %w", err)
	}
	if !ledgerExists {
		return fmt.Errorf("database schema is not initialized; run `go run ./services/api-gateway/cmd/migrate`")
	}

	provider, err := newMigrationProvider(db)
	if err != nil {
		return err
	}
	current, target, err := provider.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("read Goose migration version: %w", err)
	}
	if current < target {
		return fmt.Errorf("database schema is behind (version %d, latest %d); run `go run ./services/api-gateway/cmd/migrate`", current, target)
	}
	if current > target {
		return fmt.Errorf("database schema is newer than this application (version %d, latest supported %d)", current, target)
	}
	return nil
}

func newMigrationProvider(db *sql.DB) (*goose.Provider, error) {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("open embedded database migrations: %w", err)
	}
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(731942681))
	if err != nil {
		return nil, fmt.Errorf("initialize PostgreSQL migration lock: %w", err)
	}
	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		db,
		migrations,
		goose.WithSessionLocker(locker),
		goose.WithTableName("public.goose_db_version"),
	)
	if err != nil {
		return nil, fmt.Errorf("initialize Goose migration provider: %w", err)
	}
	return provider, nil
}
