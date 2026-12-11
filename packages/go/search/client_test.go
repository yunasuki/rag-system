package search

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestSearchEmbedsAndFusesDenseAndSparseResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/embed":
			var request struct {
				Model string `json:"model"`
				Input string `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode embedding request: %v", err)
			}
			if request.Model != "test-embedding" || request.Input != "RAG retrieval" {
				t.Errorf("unexpected embedding request: %+v", request)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"embeddings":[[0.1,0.2]]}`)
		case "/collections/test/points/query":
			var request struct {
				Prefetch []struct {
					Query json.RawMessage `json:"query"`
					Using string          `json:"using"`
					Limit int             `json:"limit"`
				} `json:"prefetch"`
				Query       map[string]map[string]int `json:"query"`
				Limit       int                       `json:"limit"`
				WithPayload bool                      `json:"with_payload"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode Qdrant request: %v", err)
			}
			if len(request.Prefetch) != 2 || request.Prefetch[0].Using != "dense" || request.Prefetch[1].Using != "bm25" {
				t.Errorf("expected dense and sparse prefetches, got %+v", request.Prefetch)
			}
			if request.Limit != 2 || !request.WithPayload {
				t.Errorf("unexpected Qdrant query options: %+v", request)
			}
			var sparse SparseVector
			if err := json.Unmarshal(request.Prefetch[1].Query, &sparse); err != nil {
				t.Errorf("decode sparse query: %v", err)
			}
			wantSparse := SparseQuery("RAG retrieval")
			if !reflect.DeepEqual(sparse, wantSparse) {
				t.Errorf("sparse query = %+v, want %+v", sparse, wantSparse)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"result":{"points":[{"score":0.8,"payload":{"document_id":"doc-1","filename":"guide.md","chunk_index":3,"text":"Relevant retrieval passage."}}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-embedding", server.URL, "test")
	results, err := client.Search(context.Background(), "RAG retrieval", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	want := Result{
		DocumentID: "doc-1",
		Filename:   "guide.md",
		ChunkIndex: 3,
		Text:       "Relevant retrieval passage.",
		Score:      0.8,
	}
	if results[0] != want {
		t.Errorf("result = %+v, want %+v", results[0], want)
	}
}

func TestSearchRejectsInvalidInput(t *testing.T) {
	client := NewClient("", "", "", "")
	for _, test := range []struct {
		name  string
		query string
		limit int
	}{
		{name: "empty query", query: "  ", limit: 5},
		{name: "zero limit", query: "question", limit: 0 - 1},
		{name: "too many results", query: "question", limit: queryLimit + 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := client.Search(context.Background(), test.query, test.limit); err == nil {
				t.Fatal("expected invalid search request to fail")
			}
		})
	}
}

func TestSparseQueryUsesSameDeterministicTokenIndicesAsChunks(t *testing.T) {
	chunk := SparseTerms("RAG retrieval RAG")
	query := SparseQuery("rag retrieval")
	if !reflect.DeepEqual(chunk.Indices, query.Indices) {
		t.Fatalf("query term indices %v do not match chunk indices %v", query.Indices, chunk.Indices)
	}
	if !reflect.DeepEqual(query, SparseQuery("RAG retrieval")) {
		t.Fatal("sparse query should be case-insensitive and deterministic")
	}
}
