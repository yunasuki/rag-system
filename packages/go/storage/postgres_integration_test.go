package storage

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresStorageIntegration(t *testing.T) {
	connectionString := os.Getenv("TEST_DATABASE_URL")
	if connectionString == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	parsedURL, err := url.Parse(connectionString)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	if strings.Trim(parsedURL.Path, "/") != "rag_storage_test" {
		t.Fatal("TEST_DATABASE_URL must target the rag_storage_test database")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := OpenPostgres(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close test database connection: %v", err)
		}
	})

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if err := CheckSchema(ctx, db); err != nil {
		t.Fatalf("check migrated schema: %v", err)
	}

	var id string
	if err := db.QueryRowContext(ctx, "SELECT gen_random_uuid()::text").Scan(&id); err != nil {
		t.Fatalf("generate document ID: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := db.ExecContext(cleanupCtx, "DELETE FROM documents WHERE id = $1", id); err != nil {
			t.Errorf("clean up test document: %v", err)
		}
	})

	doc := Document{ID: id, Filename: "integration.md", MediaType: "text/markdown"}
	if err := doc.Insert(ctx, db, "/tmp/integration.md"); err != nil {
		t.Fatalf("insert document: %v", err)
	}
	got, contentPath, err := GetDocument(ctx, db, id)
	if err != nil {
		t.Fatalf("get inserted document: %v", err)
	}
	if got.Filename != doc.Filename || got.MediaType != doc.MediaType || got.Status != "queued" {
		t.Fatalf("inserted document = %+v, want filename %q, media type %q, status queued", got, doc.Filename, doc.MediaType)
	}
	if contentPath != "/tmp/integration.md" {
		t.Fatalf("content path = %q, want %q", contentPath, "/tmp/integration.md")
	}

	if err := UpdateDocument(ctx, db, id, "indexed", "", 3); err != nil {
		t.Fatalf("update document: %v", err)
	}
	got, _, err = GetDocument(ctx, db, id)
	if err != nil {
		t.Fatalf("get updated document: %v", err)
	}
	if got.Status != "indexed" || got.ChunkCount != 3 {
		t.Fatalf("updated document = %+v, want status indexed and chunk count 3", got)
	}
}
