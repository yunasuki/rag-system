package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const queryLimit = 20

type Client struct {
	httpClient *http.Client
	ollamaURL  string
	qdrantURL  string
	model      string
	collection string
}

type Result struct {
	DocumentID string  `json:"document_id"`
	Filename   string  `json:"filename"`
	ChunkIndex int     `json:"chunk_index"`
	Text       string  `json:"text"`
	Score      float64 `json:"score"`
}

func NewClient(ollamaURL, model, qdrantURL, collection string) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 2 * time.Minute},
		ollamaURL:  strings.TrimRight(ollamaURL, "/"),
		qdrantURL:  strings.TrimRight(qdrantURL, "/"),
		model:      model,
		collection: collection,
	}
}

func (c *Client) Search(ctx context.Context, query string, limit int) ([]Result, error) {
	return c.SearchInDocuments(ctx, query, limit, nil)
}

func (c *Client) SearchInDocuments(ctx context.Context, query string, limit int, documentIDs []string) ([]Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("search query must not be empty")
	}
	if limit < 1 || limit > queryLimit {
		return nil, fmt.Errorf("search limit must be between 1 and %d", queryLimit)
	}

	dense, err := c.embed(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(dense) == 0 {
		return nil, fmt.Errorf("Ollama returned an empty query embedding")
	}

	sparse := SparseQuery(query)
	prefetch := []any{
		map[string]any{
			"query": dense,
			"using": "dense",
			"limit": limit * 2,
		},
	}
	if len(sparse.Indices) > 0 {
		prefetch = append(prefetch, map[string]any{
			"query": map[string]any{
				"indices": sparse.Indices,
				"values":  sparse.Values,
			},
			"using": "bm25",
			"limit": limit * 2,
		})
	}
	request := map[string]any{
		"prefetch":     prefetch,
		"query":        map[string]any{"rrf": map[string]any{"k": 60}},
		"limit":        limit,
		"with_payload": true,
	}
	if len(documentIDs) > 0 {
		filter := documentFilter(documentIDs)
		request["filter"] = filter
		for _, item := range prefetch {
			item.(map[string]any)["filter"] = filter
		}
	}
	requestBody, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode Qdrant query: %w", err)
	}

	endpoint := c.qdrantURL + "/collections/" + c.collection + "/points/query"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("create Qdrant query request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call Qdrant query API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return []Result{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("Qdrant query returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}

	var response struct {
		Result struct {
			Points []struct {
				Score   float64                    `json:"score"`
				Payload map[string]json.RawMessage `json:"payload"`
			} `json:"points"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(&response); err != nil {
		return nil, fmt.Errorf("decode Qdrant query response: %w", err)
	}

	results := make([]Result, 0, len(response.Result.Points))
	for i, point := range response.Result.Points {
		var result Result
		result.Score = point.Score
		for key, target := range map[string]any{
			"document_id": &result.DocumentID,
			"filename":    &result.Filename,
			"chunk_index": &result.ChunkIndex,
			"text":        &result.Text,
		} {
			value, ok := point.Payload[key]
			if !ok {
				return nil, fmt.Errorf("Qdrant result %d is missing payload field %q", i, key)
			}
			if err := json.Unmarshal(value, target); err != nil {
				return nil, fmt.Errorf("decode Qdrant result %d payload field %q: %w", i, key, err)
			}
		}
		results = append(results, result)
	}
	return results, nil
}

func documentFilter(documentIDs []string) map[string]any {
	values := make([]string, 0, len(documentIDs))
	seen := make(map[string]bool, len(documentIDs))
	for _, id := range documentIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		values = append(values, id)
	}
	return map[string]any{
		"must": []any{
			map[string]any{
				"key":   "document_id",
				"match": map[string]any{"any": values},
			},
		},
	}
}

func (c *Client) embed(ctx context.Context, text string) ([]float32, error) {
	requestBody, err := json.Marshal(map[string]any{
		"model": c.model,
		"input": text,
	})
	if err != nil {
		return nil, fmt.Errorf("encode Ollama embedding request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.ollamaURL+"/api/embed", bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("create Ollama embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call Ollama embedding API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("Ollama embedding returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}

	var response struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(&response); err != nil {
		return nil, fmt.Errorf("decode Ollama embedding response: %w", err)
	}
	if len(response.Embeddings) != 1 {
		return nil, fmt.Errorf("Ollama returned %d vectors for one query", len(response.Embeddings))
	}
	return response.Embeddings[0], nil
}
