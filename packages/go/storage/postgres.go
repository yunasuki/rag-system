package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Document struct {
	ID         string    `json:"id"`
	Filename   string    `json:"filename"`
	MediaType  string    `json:"media_type"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	ChunkCount int       `json:"chunk_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func OpenPostgres(ctx context.Context, connectionString string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, connectionString)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	const schema = `
CREATE TABLE IF NOT EXISTS documents (
    id uuid PRIMARY KEY,
    filename text NOT NULL,
    media_type text NOT NULL,
    content_path text NOT NULL,
    status text NOT NULL CHECK (status IN ('queued', 'processing', 'indexed', 'failed')),
    error text NOT NULL DEFAULT '',
    chunk_count integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
`
	if _, err := pool.Exec(ctx, schema); err != nil {
		return fmt.Errorf("initialize PostgreSQL schema: %w", err)
	}
	return nil
}

func (d *Document) Insert(ctx context.Context, pool *pgxpool.Pool, contentPath string) error {
	_, err := pool.Exec(ctx, `
INSERT INTO documents (id, filename, media_type, content_path, status)
VALUES ($1, $2, $3, $4, 'queued')`,
		d.ID, d.Filename, d.MediaType, contentPath)
	if err != nil {
		return fmt.Errorf("insert document metadata: %w", err)
	}
	return nil
}

func GetDocument(ctx context.Context, pool *pgxpool.Pool, id string) (Document, string, error) {
	var doc Document
	var contentPath string
	err := pool.QueryRow(ctx, `
SELECT id, filename, media_type, status, error, chunk_count, created_at, updated_at, content_path
FROM documents WHERE id = $1`, id).Scan(
		&doc.ID, &doc.Filename, &doc.MediaType, &doc.Status, &doc.Error,
		&doc.ChunkCount, &doc.CreatedAt, &doc.UpdatedAt, &contentPath)
	if err != nil {
		return Document{}, "", err
	}
	return doc, contentPath, nil
}

func UpdateDocument(ctx context.Context, pool *pgxpool.Pool, id, status, message string, chunkCount int) error {
	_, err := pool.Exec(ctx, `
UPDATE documents
SET status = $2, error = $3, chunk_count = $4, updated_at = now()
WHERE id = $1`, id, status, message, chunkCount)
	if err != nil {
		return fmt.Errorf("update document status: %w", err)
	}
	return nil
}
