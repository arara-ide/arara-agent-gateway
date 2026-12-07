package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
)

func LockPreviews(ctx context.Context, dataDir string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "preview-lock.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		db.Close()
		return nil, fmt.Errorf("acquire preview runtime lock: %w", err)
	}
	return db, nil
}
