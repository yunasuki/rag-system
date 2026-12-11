package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/yunasuki/rag-system/packages/go/storage"
)

const (
	chunkSize    = 1200
	chunkOverlap = 150
	pointBatch   = 64
)

type Processor struct {
	db               *pgxpool.Pool
	httpClient       *http.Client
	doclingURL       string
	ollamaURL        string
	embeddingModel   string
	qdrantURL        string
	qdrantCollection string
}

func NewProcessor(db *pgxpool.Pool, doclingURL, ollamaURL, embeddingModel, qdrantURL, collection string) *Processor {
	return &Processor{
		db:               db,
		httpClient:       &http.Client{Timeout: 10 * time.Minute},
		doclingURL:       strings.TrimRight(doclingURL, "/"),
		ollamaURL:        strings.TrimRight(ollamaURL, "/"),
		embeddingModel:   embeddingModel,
		qdrantURL:        strings.TrimRight(qdrantURL, "/"),
		qdrantCollection: collection,
	}
}

func (p *Processor) Process(ctx context.Context, documentID string) (int, error) {
	doc, contentPath, err := storage.GetDocument(ctx, p.db, documentID)
	if err != nil {
		return 0, fmt.Errorf("load document metadata: %w", err)
	}
	if err := storage.UpdateDocument(ctx, p.db, documentID, "processing", "", 0); err != nil {
		return 0, err
	}

	markdown, err := p.convert(ctx, contentPath)
	if err != nil {
		return 0, err
	}
	chunks := chunkText(markdown, chunkSize, chunkOverlap)
	if len(chunks) == 0 {
		return 0, fmt.Errorf("document conversion produced no text")
	}
	vectors, err := p.embed(ctx, chunks)
	if err != nil {
		return 0, err
	}
	if len(vectors) != len(chunks) || len(vectors[0]) == 0 {
		return 0, fmt.Errorf("embedding service returned an unexpected number or size of vectors")
	}
	for i, vector := range vectors {
		if len(vector) != len(vectors[0]) {
			return 0, fmt.Errorf("embedding vector %d has inconsistent dimensions", i)
		}
	}

	if err := p.ensureCollection(ctx, len(vectors[0])); err != nil {
		return 0, err
	}
	if err := p.deleteDocumentPoints(ctx, documentID); err != nil {
		return 0, err
	}
	for start := 0; start < len(chunks); start += pointBatch {
		end := min(start+pointBatch, len(chunks))
		points := make([]qdrantPoint, 0, end-start)
		for i := start; i < end; i++ {
			points = append(points, qdrantPoint{
				ID: pointID(documentID, i),
				Vector: map[string]any{
					"dense": vectors[i],
					"bm25":  sparseTerms(chunks[i]),
				},
				Payload: map[string]any{
					"document_id": documentID,
					"filename":    doc.Filename,
					"chunk_index": i,
					"text":        chunks[i],
				},
			})
		}
		if err := p.upsert(ctx, points); err != nil {
			return 0, err
		}
	}
	return len(chunks), nil
}

func (p *Processor) convert(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open uploaded document: %w", err)
	}
	defer file.Close()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("files", filepath.Base(path))
	if err != nil {
		return "", fmt.Errorf("create Docling file field: %w", err)
	}
	if _, err := io.Copy(part, file); err != nil {
		return "", fmt.Errorf("copy document to Docling request: %w", err)
	}
	if err := writer.WriteField("to_formats", "md"); err != nil {
		return "", fmt.Errorf("set Docling output format: %w", err)
	}
	if err := writer.WriteField("do_ocr", "true"); err != nil {
		return "", fmt.Errorf("enable Docling OCR: %w", err)
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("finish Docling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.doclingURL+"/v1/convert/file", &body)
	if err != nil {
		return "", fmt.Errorf("create Docling request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("call Docling service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("Docling returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}

	var result struct {
		Document struct {
			Markdown *string `json:"md_content"`
			Text     *string `json:"text_content"`
		} `json:"document"`
		Status string `json:"status"`
		Errors []any  `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 50<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("decode Docling response: %w", err)
	}
	if result.Status == "failure" {
		return "", fmt.Errorf("Docling conversion failed")
	}
	if result.Document.Markdown != nil {
		return *result.Document.Markdown, nil
	}
	if result.Document.Text != nil {
		return *result.Document.Text, nil
	}
	return "", fmt.Errorf("Docling response did not contain Markdown or text")
}

func (p *Processor) embed(ctx context.Context, texts []string) ([][]float32, error) {
	payload, err := json.Marshal(struct {
		Model string   `json:"model"`
		Input []string `json:"input"`
	}{Model: p.embeddingModel, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("encode embedding request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.ollamaURL+"/api/embed", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call Ollama embedding service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("Ollama returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	var result struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 50<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Ollama embedding response: %w", err)
	}
	if len(result.Embeddings) != len(texts) {
		return nil, fmt.Errorf("Ollama returned %d vectors for %d chunks", len(result.Embeddings), len(texts))
	}
	return result.Embeddings, nil
}

type qdrantPoint struct {
	ID      string         `json:"id"`
	Vector  map[string]any `json:"vector"`
	Payload map[string]any `json:"payload"`
}

func (p *Processor) ensureCollection(ctx context.Context, dimensions int) error {
	endpoint := p.qdrantURL + "/collections/" + p.qdrantCollection
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("create Qdrant collection check: %w", err)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("check Qdrant collection: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	if resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("Qdrant collection check returned HTTP %d", resp.StatusCode)
	}

	body, _ := json.Marshal(map[string]any{
		"vectors": map[string]any{
			"dense": map[string]any{"size": dimensions, "distance": "Cosine"},
		},
		"sparse_vectors": map[string]any{
			"bm25": map[string]any{"modifier": "idf"},
		},
	})
	req, err = http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Qdrant collection request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err = p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("create Qdrant collection: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("Qdrant collection creation returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	return nil
}

func (p *Processor) deleteDocumentPoints(ctx context.Context, documentID string) error {
	body, _ := json.Marshal(map[string]any{
		"filter": map[string]any{
			"must": []any{
				map[string]any{
					"key":   "document_id",
					"match": map[string]any{"value": documentID},
				},
			},
		},
	})
	return p.qdrantRequest(ctx, http.MethodPost, "/points/delete?wait=true", body)
}

func (p *Processor) upsert(ctx context.Context, points []qdrantPoint) error {
	body, err := json.Marshal(map[string]any{"points": points})
	if err != nil {
		return fmt.Errorf("encode Qdrant points: %w", err)
	}
	return p.qdrantRequest(ctx, http.MethodPut, "/points?wait=true", body)
}

func (p *Processor) qdrantRequest(ctx context.Context, method, path string, body []byte) error {
	endpoint := p.qdrantURL + "/collections/" + p.qdrantCollection + path
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Qdrant request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("call Qdrant: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("Qdrant returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	return nil
}

func chunkText(text string, size, overlap int) []string {
	runes := []rune(strings.TrimSpace(text))
	if size <= 0 || overlap < 0 || overlap >= size {
		return nil
	}
	var chunks []string
	for start := 0; start < len(runes); {
		end := min(start+size, len(runes))
		if end < len(runes) {
			for i := end; i > start+size/2; i-- {
				if unicode.IsSpace(runes[i-1]) {
					end = i
					break
				}
			}
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		if end == len(runes) {
			break
		}
		start = end - overlap
		for start < end && unicode.IsSpace(runes[start]) {
			start++
		}
	}
	return chunks
}

type sparseVector struct {
	Indices []uint32  `json:"indices"`
	Values  []float32 `json:"values"`
}

func sparseTerms(text string) sparseVector {
	counts := make(map[uint32]int)
	var term strings.Builder
	flush := func() {
		if term.Len() == 0 {
			return
		}
		token := strings.ToLower(term.String())
		hash := sha256.Sum256([]byte(token))
		index := binary.BigEndian.Uint32(hash[:4]) & 0x7fffffff
		counts[index]++
		term.Reset()
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			term.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()

	indices := make([]uint32, 0, len(counts))
	for index := range counts {
		indices = append(indices, index)
	}
	sort.Slice(indices, func(i, j int) bool { return indices[i] < indices[j] })
	values := make([]float32, len(indices))
	for i, index := range indices {
		values[i] = float32(1 + math.Log(float64(counts[index])))
	}
	return sparseVector{Indices: indices, Values: values}
}

func pointID(documentID string, chunkIndex int) string {
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", documentID, chunkIndex)))
	id := hash[:16]
	id[6] = (id[6] & 0x0f) | 0x50
	id[8] = (id[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(id)
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:]
}
