package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yunasuki/rag-system/packages/go/generation"
	"github.com/yunasuki/rag-system/packages/go/search"
)

type fakeSearcher struct {
	results     []search.Result
	err         error
	query       string
	limit       int
	documentIDs []string
}

func (f *fakeSearcher) Search(_ context.Context, query string, limit int) ([]search.Result, error) {
	f.query = query
	f.limit = limit
	return f.results, f.err
}

func (f *fakeSearcher) SearchInDocuments(_ context.Context, query string, limit int, documentIDs []string) ([]search.Result, error) {
	f.query = query
	f.limit = limit
	f.documentIDs = documentIDs
	return f.results, f.err
}

type fakeAnswerer struct {
	response generation.Response
	err      error
	query    string
	sources  []search.Result
}

func (f *fakeAnswerer) Answer(_ context.Context, query string, sources []search.Result) (generation.Response, error) {
	f.query = query
	f.sources = sources
	return f.response, f.err
}

func TestAnswerQuestionRetrievesThenGeneratesWithCitations(t *testing.T) {
	source := search.Result{DocumentID: "doc-1", Filename: "report.pdf", ChunkIndex: 7, Text: "Source passage"}
	searchClient := &fakeSearcher{results: []search.Result{source}}
	answerClient := &fakeAnswerer{response: generation.Response{
		Answer:    "The amount is 1,760,928 million [1].",
		Citations: []generation.Citation{{DocumentID: "doc-1", Filename: "report.pdf", ChunkIndex: 7}},
	}}
	s := &server{searchClient: searchClient, answerClient: answerClient}
	req := httptest.NewRequest(http.MethodPost, "/answer", strings.NewReader(`{"query":"  What is the amount?  "}`))
	recorder := httptest.NewRecorder()

	s.answerQuestion(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if searchClient.query != "What is the amount?" || searchClient.limit != 5 {
		t.Errorf("search called with query %q and limit %d", searchClient.query, searchClient.limit)
	}
	if answerClient.query != searchClient.query || len(answerClient.sources) != 1 || answerClient.sources[0] != source {
		t.Errorf("answerer received query %q and sources %+v", answerClient.query, answerClient.sources)
	}
	var response struct {
		Query     string                `json:"query"`
		Answer    string                `json:"answer"`
		Citations []generation.Citation `json:"citations"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Query != "What is the amount?" || response.Answer != answerClient.response.Answer ||
		len(response.Citations) != 1 || response.Citations[0] != answerClient.response.Citations[0] {
		t.Errorf("unexpected answer response: %+v", response)
	}
}

func TestAnswerQuestionReturnsBadGatewayOnGenerationFailure(t *testing.T) {
	s := &server{
		searchClient: &fakeSearcher{},
		answerClient: &fakeAnswerer{err: errors.New("Ollama unavailable")},
	}
	recorder := httptest.NewRecorder()
	s.answerQuestion(recorder, httptest.NewRequest(http.MethodPost, "/answer", strings.NewReader(`{"query":"question"}`)))
	if recorder.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadGateway)
	}
}

func TestAnswerQuestionRejectsInvalidRequest(t *testing.T) {
	for _, body := range []string{
		`{"query":" "}`,
		`{"query":"question","unknown":true}`,
		`{"query":"question","limit":21}`,
	} {
		t.Run(body, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/answer", strings.NewReader(body))
			(&server{}).answerQuestion(recorder, req)
			if recorder.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestSearchPassagesInDocumentsDoesNotBroadenWhenExplicitDocumentIsMissing(t *testing.T) {
	searchClient := &fakeSearcher{
		results: []search.Result{{Filename: "banking-disclosure-statement-2026.pdf"}},
	}
	results, err := searchPassagesInDocuments(
		context.Background(),
		searchClient,
		"Find the 2024 banking disclosure statement",
		5,
		[]search.Document{{ID: "doc-2026", Filename: "banking-disclosure-statement-2026.pdf"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Errorf("results = %+v, want no results for unmatched explicit document request", results)
	}
	if searchClient.query != "" {
		t.Errorf("search should not be called when explicit document has no match, got query %q", searchClient.query)
	}
}
