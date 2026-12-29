package generation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/yunasuki/rag-system/packages/go/search"
)

func TestAnswerSendsRetrievedPassagesAndMapsCitations(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/chat" {
			t.Errorf("request = %s %s, want POST /api/chat", r.Method, r.URL.Path)
		}
		var request struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Stream bool `json:"stream"`
			Think  bool `json:"think"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode chat request: %v", err)
		}
		if request.Model != "test-chat" || request.Stream || request.Think {
			t.Errorf("unexpected chat options: %+v", request)
		}
		if len(request.Messages) != 2 || !strings.Contains(request.Messages[1].Content, "Evidence passage") {
			t.Errorf("chat request omitted supplied passage: %+v", request.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"message":{"content":"{\"answer\":\"The reported amount is HK$1,760,928 million [1].\",\"citations\":[1]}"}}`)
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-chat")
	passages := []search.Result{{
		DocumentID: "doc-1",
		Filename:   "report.pdf",
		ChunkIndex: 7,
		Text:       "Evidence passage: 1,760,928 million.",
	}}
	got, err := client.Answer(context.Background(), "What is the amount?", passages)
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer != "The reported amount is HK$1,760,928 million [1]." {
		t.Errorf("answer = %q", got.Answer)
	}
	wantCitations := []Citation{{DocumentID: "doc-1", Filename: "report.pdf", ChunkIndex: 7}}
	if !reflect.DeepEqual(got.Citations, wantCitations) {
		t.Errorf("citations = %+v, want %+v", got.Citations, wantCitations)
	}
}

func TestAnswerAbstainsWhenNoPassagesAreRetrieved(t *testing.T) {
	client := NewClient("", "")
	got, err := client.Answer(context.Background(), "question", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer != abstention || len(got.Citations) != 0 {
		t.Errorf("response = %+v, want abstention without citations", got)
	}
}

func TestAnswerRejectsCitationOutsideRetrievedSources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"message":{"content":"{\"answer\":\"Unsupported [2].\",\"citations\":[2]}"}}`)
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-chat")
	_, err := client.Answer(context.Background(), "question", []search.Result{{Filename: "one.pdf"}})
	if err == nil || !strings.Contains(err.Error(), "outside the supplied source range") {
		t.Errorf("error = %v, want invalid citation error", err)
	}
}
