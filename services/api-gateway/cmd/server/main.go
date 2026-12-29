package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/yunasuki/rag-system/packages/go/config"
	"github.com/yunasuki/rag-system/packages/go/generation"
	"github.com/yunasuki/rag-system/packages/go/queue"
	"github.com/yunasuki/rag-system/packages/go/search"
	"github.com/yunasuki/rag-system/packages/go/storage"
)

type searcher interface {
	Search(context.Context, string, int) ([]search.Result, error)
	SearchInDocuments(context.Context, string, int, []string) ([]search.Result, error)
}

type answerer interface {
	Answer(context.Context, string, []search.Result) (generation.Response, error)
}

type server struct {
	cfg          config.Config
	db           *sql.DB
	queue        *queue.Client
	searchClient searcher
	answerClient answerer
	auth         authRepository
}

func validUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	for i, r := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := storage.OpenPostgres(ctx, cfg.PostgresURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := storage.CheckSchema(ctx, db); err != nil {
		log.Fatal(err)
	}
	q, err := queue.Open(cfg.RabbitMQURL, time.Duration(cfg.RetryDelayMillis)*time.Millisecond)
	if err != nil {
		log.Fatal(err)
	}
	defer q.Close()

	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		log.Fatalf("create upload directory: %v", err)
	}
	s := &server{
		cfg:          cfg,
		db:           db,
		queue:        q,
		searchClient: search.NewClient(cfg.OllamaURL, cfg.EmbeddingModel, cfg.QdrantURL, cfg.QdrantCollection),
		answerClient: generation.NewClient(cfg.OllamaURL, cfg.ChatModel),
		auth:         postgresAuthRepository{db: db},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /auth/session", s.createSession)
	mux.HandleFunc("GET /auth/session", s.currentSession)
	mux.HandleFunc("DELETE /auth/session", s.deleteSession)
	mux.Handle("GET /documents", s.requireAuth(http.HandlerFunc(s.listDocuments)))
	mux.Handle("POST /documents", s.requireAuth(http.HandlerFunc(s.uploadDocument)))
	mux.Handle("GET /documents/{id}", s.requireAuth(http.HandlerFunc(s.getDocument)))
	mux.Handle("POST /search", s.requireAuth(http.HandlerFunc(s.searchDocuments)))
	mux.Handle("POST /answer", s.requireAuth(http.HandlerFunc(s.answerQuestion)))

	httpServer := &http.Server{
		Addr:              cfg.APIAddr,
		Handler:           s.checkOrigin(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP server shutdown: %v", err)
		}
	}()

	log.Printf("API listening on %s", cfg.APIAddr)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		http.Error(w, "PostgreSQL unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) uploadDocument(w http.ResponseWriter, r *http.Request) {
	maxBody := s.cfg.MaxUploadBytes + (1 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			http.Error(w, "upload exceeds the configured request size limit", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid multipart upload", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "multipart field 'file' is required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	filename := safeFilename(header.Filename)
	extension := strings.ToLower(filepath.Ext(filename))
	mediaType := ""
	switch extension {
	case ".pdf":
		mediaType = "application/pdf"
	case ".txt", ".md":
		mediaType = "text/plain"
	default:
		http.Error(w, "only PDF, TXT, and Markdown files are supported", http.StatusUnsupportedMediaType)
		return
	}

	id, err := newUUID()
	if err != nil {
		http.Error(w, "could not allocate document ID", http.StatusInternalServerError)
		return
	}
	temp, err := os.CreateTemp(s.cfg.DataDir, ".upload-*")
	if err != nil {
		log.Printf("create upload temp file: %v", err)
		http.Error(w, "could not store upload", http.StatusInternalServerError)
		return
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	size, err := io.Copy(temp, io.LimitReader(file, s.cfg.MaxUploadBytes+1))
	if err != nil {
		log.Printf("write upload: %v", err)
		http.Error(w, "could not store upload", http.StatusInternalServerError)
		return
	}
	if err := temp.Close(); err != nil {
		log.Printf("close upload: %v", err)
		http.Error(w, "could not store upload", http.StatusInternalServerError)
		return
	}
	if size == 0 {
		http.Error(w, "uploaded file is empty", http.StatusBadRequest)
		return
	}
	if size > s.cfg.MaxUploadBytes {
		http.Error(w, "uploaded file exceeds the configured size limit", http.StatusRequestEntityTooLarge)
		return
	}

	contentPath := filepath.Join(s.cfg.DataDir, id+extension)
	if err := os.Rename(tempPath, contentPath); err != nil {
		log.Printf("finalize upload: %v", err)
		http.Error(w, "could not store upload", http.StatusInternalServerError)
		return
	}
	defer func() {
		if err := os.Remove(tempPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("remove upload temp file: %v", err)
		}
	}()

	doc := storage.Document{ID: id, Filename: filename, MediaType: mediaType, Status: "queued"}
	if err := doc.Insert(r.Context(), s.db, contentPath); err != nil {
		_ = os.Remove(contentPath)
		log.Printf("store uploaded document metadata: %v", err)
		http.Error(w, "could not store document metadata", http.StatusInternalServerError)
		return
	}
	if err := s.queue.Publish(r.Context(), queue.Job{DocumentID: id}); err != nil {
		updateCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if updateErr := storage.UpdateDocument(updateCtx, s.db, id, "failed", err.Error(), 0); updateErr != nil {
			log.Printf("record failed enqueue for document %s: %v", id, updateErr)
		}
		log.Printf("publish ingestion job for document %s: %v", id, err)
		http.Error(w, "could not enqueue document for ingestion", http.StatusServiceUnavailable)
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{"document_id": id, "status": "queued"})
}

func (s *server) getDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validUUID(id) {
		http.Error(w, "invalid document ID", http.StatusBadRequest)
		return
	}
	doc, _, err := storage.GetDocument(r.Context(), s.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "document not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("load document %s: %v", id, err)
		http.Error(w, "could not load document", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (s *server) listDocuments(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 200 {
			http.Error(w, "limit must be between 1 and 200", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	documents, err := storage.ListDocuments(r.Context(), s.db, limit)
	if err != nil {
		log.Printf("list documents: %v", err)
		http.Error(w, "could not list documents", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": documents})
}

func (s *server) searchDocuments(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeQueryRequest(w, r, "search")
	if !ok {
		return
	}
	results, err := s.searchPassages(r.Context(), request.Query, request.Limit)
	if err != nil {
		log.Printf("search request failed: %v", err)
		http.Error(w, "search service unavailable", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query":   request.Query,
		"results": results,
	})
}

func (s *server) answerQuestion(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeQueryRequest(w, r, "answer")
	if !ok {
		return
	}
	passages, err := s.searchPassages(r.Context(), request.Query, request.Limit)
	if err != nil {
		log.Printf("answer retrieval failed: %v", err)
		http.Error(w, "search service unavailable", http.StatusBadGateway)
		return
	}
	response, err := s.answerClient.Answer(r.Context(), request.Query, passages)
	if err != nil {
		log.Printf("answer generation failed: %v", err)
		http.Error(w, "answer generation unavailable", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query":     request.Query,
		"answer":    response.Answer,
		"citations": response.Citations,
	})
}

func (s *server) searchPassages(ctx context.Context, query string, limit int) ([]search.Result, error) {
	if !search.HasDocumentTypeClue(query) {
		return s.searchClient.Search(ctx, query, limit)
	}
	indexedDocuments, err := storage.ListIndexedDocuments(ctx, s.db)
	if err != nil {
		return nil, err
	}
	documents := make([]search.Document, 0, len(indexedDocuments))
	for _, document := range indexedDocuments {
		documents = append(documents, search.Document{ID: document.ID, Filename: document.Filename})
	}
	return searchPassagesInDocuments(ctx, s.searchClient, query, limit, documents)
}

func searchPassagesInDocuments(ctx context.Context, searchClient searcher, query string, limit int, documents []search.Document) ([]search.Result, error) {
	documentIDs := search.ResolveDocumentIDs(query, documents)
	if len(documentIDs) == 0 {
		return []search.Result{}, nil
	}
	return searchClient.SearchInDocuments(ctx, query, limit, documentIDs)
}

type queryRequest struct {
	Query string `json:"query"`
	Limit int    `json:"limit"`
}

func decodeQueryRequest(w http.ResponseWriter, r *http.Request, kind string) (queryRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request queryRequest
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid "+kind+" request", http.StatusBadRequest)
		return queryRequest{}, false
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		http.Error(w, kind+" request must contain a single JSON object", http.StatusBadRequest)
		return queryRequest{}, false
	}

	request.Query = strings.TrimSpace(request.Query)
	if request.Query == "" || len([]rune(request.Query)) > 2000 {
		http.Error(w, "query must contain between 1 and 2000 characters", http.StatusBadRequest)
		return queryRequest{}, false
	}
	if request.Limit == 0 {
		request.Limit = 5
	}
	if request.Limit < 1 || request.Limit > 20 {
		http.Error(w, "limit must be between 1 and 20", http.StatusBadRequest)
		return queryRequest{}, false
	}
	return request, true
}

func safeFilename(filename string) string {
	filename = filepath.Base(strings.TrimSpace(filename))
	var result strings.Builder
	for _, r := range filename {
		if !unicode.IsControl(r) {
			result.WriteRune(r)
		}
		if result.Len() >= 240 {
			break
		}
	}
	return strings.TrimSpace(result.String())
}

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate UUID: %w", err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := fmt.Sprintf("%x", value)
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write JSON response: %v", err)
	}
}
