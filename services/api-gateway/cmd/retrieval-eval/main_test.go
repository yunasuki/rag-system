package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScoreUsesFirstRelevantRankAndUniqueDocuments(t *testing.T) {
	results := []searchResult{
		{Filename: "other.md"},
		{Filename: "answer.md"},
		{Filename: "answer.md"},
		{Filename: "second-answer.md"},
	}
	mrr, recall := score([]string{"answer.md", "second-answer.md"}, results, 4)
	if mrr != 0.5 {
		t.Errorf("MRR = %v, want 0.5", mrr)
	}
	if recall != 1 {
		t.Errorf("Recall = %v, want 1", recall)
	}
}

func TestScoreReturnsZeroWhenNoRelevantDocumentIsRetrieved(t *testing.T) {
	mrr, recall := score(
		[]string{"answer.md"},
		[]searchResult{{Filename: "other.md"}},
		1,
	)
	if mrr != 0 || recall != 0 {
		t.Errorf("scores = (%v, %v), want (0, 0)", mrr, recall)
	}
}

func TestLoadDatasetValidatesRelevantDocuments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dataset.json")
	data := `{"documents":[{"filename":"guide.md","path":"guide.md"}],"questions":[{"query":"What?","relevant_documents":["missing.md"]}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDataset(path); err == nil {
		t.Fatal("expected unknown relevant document to fail")
	}
}

func TestLoadDatasetAcceptsValidJudgments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dataset.json")
	data := `{"documents":[{"filename":"guide.md","path":"guide.md"}],"questions":[{"query":"What?","relevant_documents":["guide.md"]}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := loadDataset(path)
	if err != nil {
		t.Fatal(err)
	}
	want := dataset{
		Documents: []document{{Filename: "guide.md", Path: "guide.md"}},
		Questions: []question{{Query: "What?", RelevantDocuments: []string{"guide.md"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dataset = %+v, want %+v", got, want)
	}
}

func TestRepositoryRetrievalDatasetIsValid(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "tests", "retrieval", "dataset.json")
	data, err := loadDataset(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Documents) != 4 || len(data.Questions) != 8 {
		t.Errorf("dataset has %d documents and %d questions, want 4 and 8", len(data.Documents), len(data.Questions))
	}
	for _, doc := range data.Documents {
		path := filepath.Join("..", "..", "..", "..", "tests", "retrieval", doc.Path)
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			t.Errorf("fixture %q is missing or empty: %v", doc.Path, err)
		}
	}
}

func TestSearchCallsAPISearchEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/search" {
			t.Errorf("request = %s %s, want POST /search", r.Method, r.URL.Path)
		}
		var request struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode search request: %v", err)
		}
		if request.Query != "find the guide" || request.Limit != 5 {
			t.Errorf("search request = %+v", request)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"query":"find the guide","results":[{"filename":"guide.md"}]}`)
	}))
	defer server.Close()

	results, err := search(context.Background(), server.Client(), server.URL, "find the guide", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Filename != "guide.md" {
		t.Errorf("results = %+v, want one result for guide.md", results)
	}

	failureServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "service unavailable", http.StatusBadGateway)
	}))
	defer failureServer.Close()
	_, err = search(context.Background(), failureServer.Client(), failureServer.URL, "find the guide", 5)
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("search error = %v, want HTTP 502 error", err)
	}
}
