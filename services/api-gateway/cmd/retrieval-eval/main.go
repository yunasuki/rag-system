package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type dataset struct {
	Documents []document `json:"documents"`
	Questions []question `json:"questions"`
}

type document struct {
	Filename string `json:"filename"`
	Path     string `json:"path"`
}

type question struct {
	Query             string    `json:"query"`
	RelevantDocuments []string  `json:"relevant_documents"`
	ExpectedAnswer    string    `json:"expected_answer,omitempty"`
	RelevantPassages  []passage `json:"relevant_passages,omitempty"`
}

type passage struct {
	Filename   string `json:"filename"`
	ChunkIndex int    `json:"chunk_index"`
}

type searchResult struct {
	Filename   string `json:"filename"`
	ChunkIndex int    `json:"chunk_index"`
}

type searchResponse struct {
	Results []searchResult `json:"results"`
}

type answerCitation struct {
	Filename   string `json:"filename"`
	ChunkIndex int    `json:"chunk_index"`
}

type answerResponse struct {
	Answer    string           `json:"answer"`
	Citations []answerCitation `json:"citations"`
}

type evaluation struct {
	Query         string
	MRR           float64
	Recall        float64
	PassageMRR    float64
	PassageRecall float64
	HasPassages   bool
}

func main() {
	apiURL := flag.String("api-url", "http://localhost:8080", "base URL of the RAG API")
	datasetPath := flag.String("dataset", "tests/retrieval/dataset.json", "path to the retrieval dataset")
	limit := flag.Int("k", 5, "number of ranked results to evaluate (1-20)")
	upload := flag.Bool("upload", false, "upload the dataset documents before evaluating")
	answers := flag.Bool("answers", false, "call /answer and print answers for manual review")
	waitTimeout := flag.Duration("wait-timeout", 5*time.Minute, "maximum wait for uploaded documents to be indexed")
	flag.Parse()

	if err := run(context.Background(), *apiURL, *datasetPath, *limit, *upload, *answers, *waitTimeout); err != nil {
		fmt.Fprintln(os.Stderr, "retrieval evaluation:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, apiURL, datasetPath string, limit int, upload, evaluateAnswers bool, waitTimeout time.Duration) error {
	if limit < 1 || limit > 20 {
		return fmt.Errorf("K must be between 1 and 20")
	}
	if waitTimeout <= 0 {
		return fmt.Errorf("wait timeout must be greater than zero")
	}

	data, err := loadDataset(datasetPath)
	if err != nil {
		return err
	}
	if evaluateAnswers {
		for i, item := range data.Questions {
			if strings.TrimSpace(item.ExpectedAnswer) == "" {
				return fmt.Errorf("question %d requires expected_answer when -answers is enabled", i+1)
			}
		}
	}
	apiURL = strings.TrimRight(apiURL, "/")
	client := &http.Client{Timeout: 2 * time.Minute}
	if upload {
		for i, doc := range data.Documents {
			fmt.Printf("Preparing %d/%d: %s\n", i+1, len(data.Documents), doc.Filename)
			if err := uploadAndWait(ctx, client, apiURL, datasetPath, doc, waitTimeout); err != nil {
				return fmt.Errorf("prepare %q: %w", doc.Filename, err)
			}
			fmt.Printf("Indexed %d/%d: %s\n", i+1, len(data.Documents), doc.Filename)
		}
	}

	scores := make([]evaluation, 0, len(data.Questions))
	for i, item := range data.Questions {
		fmt.Printf("Evaluating %d/%d: %s\n", i+1, len(data.Questions), item.Query)
		results, err := search(ctx, client, apiURL, item.Query, limit)
		if err != nil {
			return fmt.Errorf("search for %q: %w", item.Query, err)
		}
		if evaluateAnswers {
			generated, err := answer(ctx, client, apiURL, item.Query, limit)
			if err != nil {
				return fmt.Errorf("answer for %q: %w", item.Query, err)
			}
			fmt.Printf("   Expected answer: %s\n", item.ExpectedAnswer)
			fmt.Printf("   Generated answer: %s\n", generated.Answer)
			for _, citation := range generated.Citations {
				fmt.Printf("   Citation: %s chunk %d\n", citation.Filename, citation.ChunkIndex)
			}
		}
		mrr, recall := score(item.RelevantDocuments, results, limit)
		score := evaluation{Query: item.Query, MRR: mrr, Recall: recall}
		if len(item.RelevantPassages) > 0 {
			score.PassageMRR, score.PassageRecall = scorePassages(item.RelevantPassages, results, limit)
			score.HasPassages = true
		}
		scores = append(scores, score)
	}

	var totalMRR, totalRecall, totalPassageMRR, totalPassageRecall float64
	passageQuestions := 0
	for i, result := range scores {
		totalMRR += result.MRR
		totalRecall += result.Recall
		fmt.Printf("%d. MRR@%d=%.3f Recall@%d=%.3f  %s\n", i+1, limit, result.MRR, limit, result.Recall, result.Query)
		if result.HasPassages {
			totalPassageMRR += result.PassageMRR
			totalPassageRecall += result.PassageRecall
			passageQuestions++
			fmt.Printf("   Passage MRR@%d=%.3f Recall@%d=%.3f\n",
				limit, result.PassageMRR, limit, result.PassageRecall)
		}
	}
	fmt.Printf("Mean MRR@%d=%.3f Mean Recall@%d=%.3f (%d questions)\n",
		limit, totalMRR/float64(len(scores)), limit, totalRecall/float64(len(scores)), len(scores))
	if passageQuestions > 0 {
		fmt.Printf("Mean Passage MRR@%d=%.3f Mean Passage Recall@%d=%.3f (%d questions)\n",
			limit, totalPassageMRR/float64(passageQuestions), limit,
			totalPassageRecall/float64(passageQuestions), passageQuestions)
	}
	return nil
}

func loadDataset(path string) (dataset, error) {
	file, err := os.Open(path)
	if err != nil {
		return dataset{}, fmt.Errorf("open dataset: %w", err)
	}
	defer file.Close()

	var data dataset
	decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return dataset{}, fmt.Errorf("decode dataset: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return dataset{}, fmt.Errorf("dataset must contain a single JSON object")
	}
	if len(data.Questions) == 0 {
		return dataset{}, fmt.Errorf("dataset must include at least one question")
	}
	documentNames := make(map[string]bool, len(data.Documents))
	for _, doc := range data.Documents {
		if doc.Filename == "" || doc.Path == "" {
			return dataset{}, fmt.Errorf("each document requires a filename and path")
		}
		if filepath.Base(doc.Filename) != doc.Filename {
			return dataset{}, fmt.Errorf("document filename %q must not contain a path", doc.Filename)
		}
		if documentNames[doc.Filename] {
			return dataset{}, fmt.Errorf("duplicate document filename %q", doc.Filename)
		}
		documentNames[doc.Filename] = true
	}
	for i, item := range data.Questions {
		if strings.TrimSpace(item.Query) == "" || len(item.RelevantDocuments) == 0 {
			return dataset{}, fmt.Errorf("question %d requires a query and relevant documents", i+1)
		}
		for _, name := range item.RelevantDocuments {
			if !documentNames[name] {
				return dataset{}, fmt.Errorf("question %d references unknown document %q", i+1, name)
			}
		}
		for _, relevantPassage := range item.RelevantPassages {
			if relevantPassage.Filename == "" || relevantPassage.ChunkIndex < 0 {
				return dataset{}, fmt.Errorf("question %d has an invalid relevant passage", i+1)
			}
			if !documentNames[relevantPassage.Filename] {
				return dataset{}, fmt.Errorf("question %d passage references unknown document %q", i+1, relevantPassage.Filename)
			}
			if !contains(item.RelevantDocuments, relevantPassage.Filename) {
				return dataset{}, fmt.Errorf("question %d passage document %q must also be relevant", i+1, relevantPassage.Filename)
			}
		}
	}
	return data, nil
}

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func search(ctx context.Context, client *http.Client, apiURL, query string, limit int) ([]searchResult, error) {
	body, err := json.Marshal(map[string]any{"query": query, "limit": limit})
	if err != nil {
		return nil, fmt.Errorf("encode search request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/search", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create search request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call /search: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("/search returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	var result searchResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode /search response: %w", err)
	}
	return result.Results, nil
}

func answer(ctx context.Context, client *http.Client, apiURL, query string, limit int) (answerResponse, error) {
	body, err := json.Marshal(map[string]any{"query": query, "limit": limit})
	if err != nil {
		return answerResponse{}, fmt.Errorf("encode answer request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/answer", bytes.NewReader(body))
	if err != nil {
		return answerResponse{}, fmt.Errorf("create answer request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return answerResponse{}, fmt.Errorf("call /answer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return answerResponse{}, fmt.Errorf("/answer returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	var result answerResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return answerResponse{}, fmt.Errorf("decode /answer response: %w", err)
	}
	return result, nil
}

func uploadAndWait(ctx context.Context, client *http.Client, apiURL, datasetPath string, doc document, timeout time.Duration) error {
	path := doc.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(datasetPath), path)
	}
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open fixture: %w", err)
	}
	defer file.Close()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", doc.Filename)
	if err != nil {
		return fmt.Errorf("create upload form: %w", err)
	}
	if _, err := io.Copy(part, file); err != nil {
		return fmt.Errorf("copy fixture: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("finish upload form: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/documents", &body)
	if err != nil {
		return fmt.Errorf("create upload request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upload fixture: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("upload returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	var uploaded struct {
		DocumentID string `json:"document_id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&uploaded); err != nil {
		return fmt.Errorf("decode upload response: %w", err)
	}
	if uploaded.DocumentID == "" {
		return fmt.Errorf("upload response omitted document_id")
	}

	fmt.Printf("Waiting for document %s to be indexed (timeout: %s)\n", uploaded.DocumentID, timeout)
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		indexed, status, message, err := documentStatus(waitCtx, client, apiURL, uploaded.DocumentID)
		if err != nil {
			return err
		}
		if indexed {
			return nil
		}
		if status == "failed" {
			return fmt.Errorf("ingestion failed: %s", message)
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("document %s was not indexed before timeout: %w", uploaded.DocumentID, waitCtx.Err())
		case <-ticker.C:
		}
	}
}

func documentStatus(ctx context.Context, client *http.Client, apiURL, id string) (bool, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL+"/documents/"+id, nil)
	if err != nil {
		return false, "", "", fmt.Errorf("create document status request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, "", "", fmt.Errorf("check document status: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return false, "", "", fmt.Errorf("document status returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	var result struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return false, "", "", fmt.Errorf("decode document status: %w", err)
	}
	return result.Status == "indexed", result.Status, result.Error, nil
}

func score(relevant []string, results []searchResult, limit int) (float64, float64) {
	if len(relevant) == 0 || limit < 1 {
		return 0, 0
	}
	relevantSet := make(map[string]bool, len(relevant))
	for _, filename := range relevant {
		relevantSet[filename] = true
	}

	found := make(map[string]bool)
	firstRelevantRank := 0
	for i, result := range results {
		if i >= limit {
			break
		}
		if relevantSet[result.Filename] {
			found[result.Filename] = true
			if firstRelevantRank == 0 {
				firstRelevantRank = i + 1
			}
		}
	}
	mrr := 0.0
	if firstRelevantRank > 0 {
		mrr = 1 / float64(firstRelevantRank)
	}
	return mrr, float64(len(found)) / float64(len(relevantSet))
}

func scorePassages(relevant []passage, results []searchResult, limit int) (float64, float64) {
	if len(relevant) == 0 || limit < 1 {
		return 0, 0
	}
	relevantSet := make(map[passage]bool, len(relevant))
	for _, item := range relevant {
		relevantSet[item] = true
	}

	found := make(map[passage]bool)
	firstRelevantRank := 0
	for i, result := range results {
		if i >= limit {
			break
		}
		item := passage{Filename: result.Filename, ChunkIndex: result.ChunkIndex}
		if relevantSet[item] {
			found[item] = true
			if firstRelevantRank == 0 {
				firstRelevantRank = i + 1
			}
		}
	}
	mrr := 0.0
	if firstRelevantRank > 0 {
		mrr = 1 / float64(firstRelevantRank)
	}
	return mrr, float64(len(found)) / float64(len(relevantSet))
}
