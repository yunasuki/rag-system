package storage

import (
	"database/sql"
	"reflect"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestEmbeddedGooseMigrations(t *testing.T) {
	db, err := sql.Open("pgx", "postgres://localhost:5432/rag_system?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	provider, err := newMigrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	sources := provider.ListSources()
	var versions []int64
	for _, source := range sources {
		if source.Type == goose.TypeSQL {
			versions = append(versions, source.Version)
		}
	}
	if want := []int64{1, 2, 3, 4, 5}; !reflect.DeepEqual(versions, want) {
		t.Fatalf("embedded SQL migration versions = %v, want %v", versions, want)
	}
}
