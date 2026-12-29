package main

import (
	"bufio"
	"bytes"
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
	"time"

	"github.com/yunasuki/rag-system/packages/go/storage"
)

type fakeEvaluationRecorder struct {
	run       storage.RetrievalEvaluationRun
	cases     []storage.RetrievalEvaluationCase
	summary   storage.RetrievalEvaluationSummary
	started   bool
	completed bool
	failed    bool
}

type fakeAnswerReviewer struct {
	label string
	calls int
}

func (r *fakeAnswerReviewer) Review() (string, error) {
	r.calls++
	return r.label, nil
}

func (r *fakeEvaluationRecorder) Start(_ context.Context, run storage.RetrievalEvaluationRun) (int64, error) {
	r.run = run
	r.started = true
	return 42, nil
}

func (r *fakeEvaluationRecorder) RecordCase(_ context.Context, _ int64, result storage.RetrievalEvaluationCase) error {
	r.cases = append(r.cases, result)
	return nil
}

func (r *fakeEvaluationRecorder) Complete(_ context.Context, _ int64, summary storage.RetrievalEvaluationSummary) error {
	r.summary = summary
	r.completed = true
	return nil
}

func (r *fakeEvaluationRecorder) Fail(_ context.Context, _ int64) error {
	r.failed = true
	return nil
}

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

func TestScorePassagesUsesFirstRelevantRankAndUniquePassages(t *testing.T) {
	relevant := []passage{
		{Filename: "report.pdf", ChunkIndex: 7},
		{Filename: "report.pdf", ChunkIndex: 25},
	}
	results := []searchResult{
		{Filename: "report.pdf", ChunkIndex: 3},
		{Filename: "report.pdf", ChunkIndex: 25},
		{Filename: "report.pdf", ChunkIndex: 25},
	}
	mrr, recall := scorePassages(relevant, results, 3)
	if mrr != 0.5 {
		t.Errorf("passage MRR = %v, want 0.5", mrr)
	}
	if recall != 0.5 {
		t.Errorf("passage recall = %v, want 0.5", recall)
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

func TestLoadDatasetValidatesRelevantPassages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dataset.json")
	data := `{"documents":[{"filename":"guide.md","path":"guide.md"}],"questions":[{"query":"What?","relevant_documents":["guide.md"],"relevant_passages":[{"filename":"missing.md","chunk_index":2}]}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDataset(path); err == nil {
		t.Fatal("expected unknown relevant passage document to fail")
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

func TestRunRequiresExpectedAnswersWhenAnswerReviewIsEnabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dataset.json")
	data := `{"documents":[{"filename":"guide.md","path":"guide.md"}],"questions":[{"query":"What?","relevant_documents":["guide.md"]}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), "http://localhost", path, 5, false, true, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "expected_answer") {
		t.Errorf("run error = %v, want expected_answer validation error", err)
	}
}

func TestRunWithRecorderPersistsRetrievalAndAnswerSummary(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search":
			_, _ = fmt.Fprint(w, `{"results":[{"filename":"guide.md","chunk_index":3}]}`)
		case "/answer":
			_, _ = fmt.Fprint(w, `{"answer":"The guide says this.","citations":[{"filename":"guide.md","chunk_index":3}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	path := filepath.Join(t.TempDir(), "dataset.json")
	data := `{"documents":[{"filename":"guide.md","path":"guide.md"}],"questions":[{"query":"What does the guide say?","relevant_documents":["guide.md"],"expected_answer":"The guide answer.","relevant_passages":[{"filename":"guide.md","chunk_index":3}]}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}

	recorder := &fakeEvaluationRecorder{}
	reviewer := &fakeAnswerReviewer{label: "correct"}
	err := runWithReviewer(
		context.Background(),
		api.URL,
		path,
		5,
		false,
		true,
		time.Minute,
		recorder,
		storage.RetrievalEvaluationRun{EmbeddingModel: "embed-model", ChatModel: "chat-model"},
		reviewer,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !recorder.started || !recorder.completed || recorder.failed {
		t.Fatalf("run lifecycle: started=%t completed=%t failed=%t", recorder.started, recorder.completed, recorder.failed)
	}
	if recorder.run.DatasetName != "dataset.json" || len(recorder.run.DatasetSHA256) != 64 ||
		recorder.run.ResultLimit != 5 || recorder.run.QuestionCount != 1 || !recorder.run.EvaluatedAnswers {
		t.Errorf("run metadata = %+v", recorder.run)
	}
	if len(recorder.cases) != 1 {
		t.Fatalf("recorded cases = %d, want 1", len(recorder.cases))
	}
	result := recorder.cases[0]
	if result.QuestionNumber != 1 || len(result.QuestionSHA256) != 64 ||
		result.DocumentMRR != 1 || result.DocumentRecall != 1 ||
		result.PassageMRR == nil || *result.PassageMRR != 1 ||
		result.AnswerCitationCount == nil || *result.AnswerCitationCount != 1 ||
		result.AnswerAbstained == nil || *result.AnswerAbstained ||
		result.AnswerReview == nil || *result.AnswerReview != "correct" {
		t.Errorf("recorded case = %+v", result)
	}
	if reviewer.calls != 1 {
		t.Errorf("review prompts = %d, want 1", reviewer.calls)
	}
	if recorder.summary.MeanDocumentMRR != 1 || recorder.summary.MeanDocumentRecall != 1 ||
		recorder.summary.MeanPassageMRR == nil || *recorder.summary.MeanPassageMRR != 1 ||
		recorder.summary.PassageQuestionCount != 1 {
		t.Errorf("recorded summary = %+v", recorder.summary)
	}
}

func TestTerminalAnswerReviewerRetriesInvalidLabel(t *testing.T) {
	var output bytes.Buffer
	reviewer := terminalAnswerReviewer{
		reader: bufio.NewReader(strings.NewReader("invalid\np\n")),
		output: &output,
	}
	label, err := reviewer.Review()
	if err != nil {
		t.Fatal(err)
	}
	if label != "partially_supported" {
		t.Errorf("review label = %q, want partially_supported", label)
	}
	if !strings.Contains(output.String(), "Invalid choice") {
		t.Errorf("review prompt did not explain invalid choice: %q", output.String())
	}
}

func TestRunWithRecorderMarksFailedRuns(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusBadGateway)
	}))
	defer api.Close()

	path := filepath.Join(t.TempDir(), "dataset.json")
	data := `{"documents":[{"filename":"guide.md","path":"guide.md"}],"questions":[{"query":"What?","relevant_documents":["guide.md"]}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}

	recorder := &fakeEvaluationRecorder{}
	err := runWithRecorder(
		context.Background(),
		api.URL,
		path,
		5,
		false,
		false,
		time.Minute,
		recorder,
		storage.RetrievalEvaluationRun{},
	)
	if err == nil {
		t.Fatal("expected search error")
	}
	if !recorder.started || !recorder.failed || recorder.completed {
		t.Fatalf("run lifecycle: started=%t completed=%t failed=%t", recorder.started, recorder.completed, recorder.failed)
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

func TestAnswerCallsAPIAnswerEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/answer" {
			t.Errorf("request = %s %s, want POST /answer", r.Method, r.URL.Path)
		}
		var request struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode answer request: %v", err)
		}
		if request.Query != "what is reported?" || request.Limit != 5 {
			t.Errorf("answer request = %+v", request)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"answer":"Revenue grew 4%.","citations":[{"filename":"report.pdf","chunk_index":3}]}`)
	}))
	defer server.Close()

	got, err := answer(context.Background(), server.Client(), server.URL, "what is reported?", 5)
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer != "Revenue grew 4%." || len(got.Citations) != 1 ||
		got.Citations[0] != (answerCitation{Filename: "report.pdf", ChunkIndex: 3}) {
		t.Errorf("answer response = %+v", got)
	}

	failureServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "service unavailable", http.StatusBadGateway)
	}))
	defer failureServer.Close()
	_, err = answer(context.Background(), failureServer.Client(), failureServer.URL, "question", 5)
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("answer error = %v, want HTTP 502 error", err)
	}
}
