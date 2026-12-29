package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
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

type IndexedDocument struct {
	ID       string
	Filename string
}

func ListDocuments(ctx context.Context, db *sql.DB, limit int) ([]Document, error) {
	rows, err := db.QueryContext(ctx, `
SELECT id, filename, media_type, status, error, chunk_count, created_at, updated_at
FROM rag.documents
ORDER BY created_at DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list documents: %w", err)
	}
	defer rows.Close()

	documents := make([]Document, 0)
	for rows.Next() {
		var document Document
		if err := rows.Scan(
			&document.ID,
			&document.Filename,
			&document.MediaType,
			&document.Status,
			&document.Error,
			&document.ChunkCount,
			&document.CreatedAt,
			&document.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan document: %w", err)
		}
		documents = append(documents, document)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate documents: %w", err)
	}
	return documents, nil
}

func OpenPostgres(ctx context.Context, connectionString string) (*sql.DB, error) {
	db, err := sql.Open("pgx", connectionString)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL connection pool: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	return db, nil
}

func (d *Document) Insert(ctx context.Context, db *sql.DB, contentPath string) error {
	_, err := db.ExecContext(ctx, `
INSERT INTO rag.documents (id, filename, media_type, content_path, status)
VALUES ($1, $2, $3, $4, 'queued')`,
		d.ID, d.Filename, d.MediaType, contentPath)
	if err != nil {
		return fmt.Errorf("insert document metadata: %w", err)
	}
	return nil
}

func GetDocument(ctx context.Context, db *sql.DB, id string) (Document, string, error) {
	var doc Document
	var contentPath string
	err := db.QueryRowContext(ctx, `
SELECT id, filename, media_type, status, error, chunk_count, created_at, updated_at, content_path
FROM rag.documents WHERE id = $1`, id).Scan(
		&doc.ID, &doc.Filename, &doc.MediaType, &doc.Status, &doc.Error,
		&doc.ChunkCount, &doc.CreatedAt, &doc.UpdatedAt, &contentPath)
	if err != nil {
		return Document{}, "", err
	}
	return doc, contentPath, nil
}

func ListIndexedDocuments(ctx context.Context, db *sql.DB) ([]IndexedDocument, error) {
	rows, err := db.QueryContext(ctx, `
SELECT id, filename
FROM rag.documents
WHERE status = 'indexed'
ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list indexed documents: %w", err)
	}
	defer rows.Close()

	var documents []IndexedDocument
	for rows.Next() {
		var document IndexedDocument
		if err := rows.Scan(&document.ID, &document.Filename); err != nil {
			return nil, fmt.Errorf("scan indexed document: %w", err)
		}
		documents = append(documents, document)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate indexed documents: %w", err)
	}
	return documents, nil
}

func UpdateDocument(ctx context.Context, db *sql.DB, id, status, message string, chunkCount int) error {
	_, err := db.ExecContext(ctx, `
UPDATE rag.documents
SET status = $2, error = $3, chunk_count = $4, updated_at = now()
WHERE id = $1`, id, status, message, chunkCount)
	if err != nil {
		return fmt.Errorf("update document status: %w", err)
	}
	return nil
}
