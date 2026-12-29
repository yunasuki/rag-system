package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/yunasuki/rag-system/packages/go/config"
	"github.com/yunasuki/rag-system/packages/go/storage"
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
	Query               string
	MRR                 float64
	Recall              float64
	PassageMRR          float64
	PassageRecall       float64
	HasPassages         bool
	AnswerCitationCount *int
	AnswerAbstained     *bool
	AnswerReview        *string
}

func main() {
	apiURL := flag.String("api-url", "http://localhost:8080", "base URL of the RAG API")
	apiEmail := flag.String("api-email", os.Getenv("RAG_API_EMAIL"), "email for API authentication (or RAG_API_EMAIL)")
	datasetPath := flag.String("dataset", "tests/retrieval/dataset.json", "path to the retrieval dataset")
	databaseURL := flag.String("database-url", "", "PostgreSQL connection URL (defaults to DATABASE_URL or local config)")
	limit := flag.Int("k", 5, "number of ranked results to evaluate (1-20)")
	upload := flag.Bool("upload", false, "upload the dataset documents before evaluating")
	answers := flag.Bool("answers", false, "call /answer and print answers for manual review")
	reviewAnswers := flag.Bool("review-answers", false, "prompt for a manual judgment after each answer (requires -answers)")
	waitTimeout := flag.Duration("wait-timeout", 5*time.Minute, "maximum wait for uploaded documents to be indexed")
	listRuns := flag.Bool("list-runs", false, "list recent saved evaluation runs")
	showRunID := flag.Int64("show-run", 0, "show metadata and per-question results for a saved run")
	runsLimit := flag.Int("runs-limit", 20, "maximum number of saved runs to list (1-100)")
	flag.Parse()

	if *listRuns && *showRunID != 0 {
		log.Fatal("use either -list-runs or -show-run, not both")
	}
	if *showRunID < 0 {
		log.Fatal("-show-run must be a positive run ID")
	}
	if *listRuns && (*runsLimit < 1 || *runsLimit > 100) {
		log.Fatal("-runs-limit must be between 1 and 100")
	}
	if *reviewAnswers && !*answers {
		log.Fatal("-review-answers requires -answers")
	}
	if *reviewAnswers && (*listRuns || *showRunID != 0) {
		log.Fatal("-review-answers can only be used while running an evaluation")
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if *databaseURL != "" {
		cfg.PostgresURL = *databaseURL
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
	if *listRuns {
		if err := printRecentRuns(ctx, db, *runsLimit); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *showRunID > 0 {
		if err := printRunDetails(ctx, db, *showRunID); err != nil {
			log.Fatal(err)
		}
		return
	}
	apiPassword := os.Getenv("RAG_API_PASSWORD")
	if *apiEmail == "" || apiPassword == "" {
		log.Fatal("set RAG_API_EMAIL and RAG_API_PASSWORD to authenticate with the API")
	}

	recorder := postgresEvaluationRecorder{db: db}
	metadata := storage.RetrievalEvaluationRun{
		EmbeddingModel:   cfg.EmbeddingModel,
		ChatModel:        cfg.ChatModel,
		QdrantCollection: cfg.QdrantCollection,
	}
	var reviewer answerReviewer
	if *reviewAnswers {
		reviewer = terminalAnswerReviewer{reader: bufio.NewReader(os.Stdin), output: os.Stdout}
	}
	if err := runWithAPIAuth(ctx, *apiURL, *datasetPath, *limit, *upload, *answers, *waitTimeout, recorder, metadata, reviewer, apiCredentials{
		Email:    *apiEmail,
		Password: apiPassword,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "retrieval evaluation:", err)
		os.Exit(1)
	}
}

func printRecentRuns(ctx context.Context, db *sql.DB, limit int) error {
	runs, err := storage.ListRetrievalEvaluations(ctx, db, limit)
	if err != nil {
		return err
	}
	if len(runs) == 0 {
		fmt.Println("No saved evaluation runs.")
		return nil
	}

	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "ID\tSTATUS\tSTARTED\tDATASET\tEMBEDDING MODEL\tCHAT MODEL\tDOC MRR\tDOC RECALL\tPASSAGE MRR\tPASSAGE RECALL\tCODE")
	for _, run := range runs {
		code := run.CodeRevision
		if len(code) > 8 {
			code = code[:8]
		}
		if run.CodeDirty {
			code += "*"
		}
		fmt.Fprintf(writer, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			run.ID,
			run.Status,
			run.StartedAt.Format(time.RFC3339),
			run.DatasetName,
			run.EmbeddingModel,
			run.ChatModel,
			formatMetric(run.MeanDocumentMRR),
			formatMetric(run.MeanDocumentRecall),
			formatMetric(run.MeanPassageMRR),
			formatMetric(run.MeanPassageRecall),
			code,
		)
	}
	return writer.Flush()
}

func printRunDetails(ctx context.Context, db *sql.DB, runID int64) error {
	run, err := storage.GetRetrievalEvaluation(ctx, db, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("evaluation run %d not found", runID)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Run: %d (%s)\n", run.ID, run.Status)
	fmt.Printf("Started: %s\n", run.StartedAt.Format(time.RFC3339))
	if run.CompletedAt.Valid {
		fmt.Printf("Completed: %s\n", run.CompletedAt.Time.Format(time.RFC3339))
	}
	fmt.Printf("Dataset: %s (sha256 %s)\n", run.DatasetName, run.DatasetSHA256)
	fmt.Printf("Code: %s (dirty=%t)\n", run.CodeRevision, run.CodeDirty)
	fmt.Printf("Models: embedding=%s chat=%s\n", run.EmbeddingModel, run.ChatModel)
	fmt.Printf("Retrieval: collection=%s k=%d uploaded=%t answers=%t\n",
		run.QdrantCollection, run.ResultLimit, run.UploadedDocuments, run.EvaluatedAnswers)
	fmt.Printf("Documents: %d Questions: %d\n", run.DocumentCount, run.QuestionCount)
	fmt.Printf("Mean document MRR=%s Recall=%s\n",
		formatMetric(run.MeanDocumentMRR), formatMetric(run.MeanDocumentRecall))
	fmt.Printf("Mean passage MRR=%s Recall=%s (%d judged questions)\n",
		formatMetric(run.MeanPassageMRR), formatMetric(run.MeanPassageRecall), run.PassageQuestionCount)

	cases, err := storage.ListRetrievalEvaluationCases(ctx, db, runID)
	if err != nil {
		return err
	}
	if len(cases) == 0 {
		fmt.Println("No question results recorded.")
		return nil
	}
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "QUESTION\tQUERY SHA256\tDOC MRR\tDOC RECALL\tPASSAGE MRR\tPASSAGE RECALL\tCITATIONS\tABSTAINED\tANSWER REVIEW")
	for _, result := range cases {
		citationCount := "-"
		if result.AnswerCitationCount.Valid {
			citationCount = fmt.Sprintf("%d", result.AnswerCitationCount.Int64)
		}
		abstained := "-"
		if result.AnswerAbstained.Valid {
			abstained = fmt.Sprintf("%t", result.AnswerAbstained.Bool)
		}
		answerReview := "-"
		if result.AnswerReview.Valid {
			answerReview = result.AnswerReview.String
		}
		queryHash := result.QuestionSHA256
		if len(queryHash) > 12 {
			queryHash = queryHash[:12]
		}
		fmt.Fprintf(writer, "%d\t%s\t%.3f\t%.3f\t%s\t%s\t%s\t%s\t%s\n",
			result.QuestionNumber,
			queryHash,
			result.DocumentMRR,
			result.DocumentRecall,
			formatMetric(result.PassageMRR),
			formatMetric(result.PassageRecall),
			citationCount,
			abstained,
			answerReview,
		)
	}
	return writer.Flush()
}

func formatMetric(value sql.NullFloat64) string {
	if !value.Valid {
		return "-"
	}
	return fmt.Sprintf("%.3f", value.Float64)
}

func run(ctx context.Context, apiURL, datasetPath string, limit int, upload, evaluateAnswers bool, waitTimeout time.Duration) error {
	return runWithRecorder(ctx, apiURL, datasetPath, limit, upload, evaluateAnswers, waitTimeout, nil, storage.RetrievalEvaluationRun{})
}

type evaluationRecorder interface {
	Start(context.Context, storage.RetrievalEvaluationRun) (int64, error)
	RecordCase(context.Context, int64, storage.RetrievalEvaluationCase) error
	Complete(context.Context, int64, storage.RetrievalEvaluationSummary) error
	Fail(context.Context, int64) error
}

type postgresEvaluationRecorder struct {
	db *sql.DB
}

type apiCredentials struct {
	Email    string
	Password string
}

func (r postgresEvaluationRecorder) Start(ctx context.Context, run storage.RetrievalEvaluationRun) (int64, error) {
	return storage.StartRetrievalEvaluation(ctx, r.db, run)
}

func (r postgresEvaluationRecorder) RecordCase(ctx context.Context, runID int64, result storage.RetrievalEvaluationCase) error {
	return storage.RecordRetrievalEvaluationCase(ctx, r.db, runID, result)
}

func (r postgresEvaluationRecorder) Complete(ctx context.Context, runID int64, summary storage.RetrievalEvaluationSummary) error {
	return storage.CompleteRetrievalEvaluation(ctx, r.db, runID, summary)
}

func (r postgresEvaluationRecorder) Fail(ctx context.Context, runID int64) error {
	return storage.FailRetrievalEvaluation(ctx, r.db, runID)
}

func runWithRecorder(ctx context.Context, apiURL, datasetPath string, limit int, upload, evaluateAnswers bool, waitTimeout time.Duration, recorder evaluationRecorder, metadata storage.RetrievalEvaluationRun) error {
	return runWithReviewer(ctx, apiURL, datasetPath, limit, upload, evaluateAnswers, waitTimeout, recorder, metadata, nil)
}

type answerReviewer interface {
	Review() (string, error)
}

type terminalAnswerReviewer struct {
	reader *bufio.Reader
	output io.Writer
}

func (r terminalAnswerReviewer) Review() (string, error) {
	fmt.Fprintln(r.output, "Review the answer against the expected answer and cited passages:")
	fmt.Fprintln(r.output, "  c = correct and supported")
	fmt.Fprintln(r.output, "  p = partially supported or incomplete")
	fmt.Fprintln(r.output, "  u = unsupported or incorrect")
	fmt.Fprintln(r.output, "  x = citation issue")
	fmt.Fprintln(r.output, "  a = appropriate abstention")
	fmt.Fprintln(r.output, "  n = inappropriate abstention")
	fmt.Fprintln(r.output, "  s = skip")
	for {
		fmt.Fprint(r.output, "Judgment [c/p/u/x/a/n/s]: ")
		choice, err := r.reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", fmt.Errorf("read answer review judgment: %w", err)
		}
		if err == io.EOF && choice == "" {
			return "", fmt.Errorf("answer review input ended before a judgment was entered")
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "c":
			return "correct", nil
		case "p":
			return "partially_supported", nil
		case "u":
			return "unsupported", nil
		case "x":
			return "citation_issue", nil
		case "a":
			return "appropriate_abstention", nil
		case "n":
			return "inappropriate_abstention", nil
		case "s":
			return "skipped", nil
		default:
			fmt.Fprintln(r.output, "Invalid choice; enter c, p, u, x, a, n, or s.")
		}
	}
}

func runWithReviewer(ctx context.Context, apiURL, datasetPath string, limit int, upload, evaluateAnswers bool, waitTimeout time.Duration, recorder evaluationRecorder, metadata storage.RetrievalEvaluationRun, reviewer answerReviewer) (runErr error) {
	return runWithAPIAuth(ctx, apiURL, datasetPath, limit, upload, evaluateAnswers, waitTimeout, recorder, metadata, reviewer, apiCredentials{})
}

func runWithAPIAuth(ctx context.Context, apiURL, datasetPath string, limit int, upload, evaluateAnswers bool, waitTimeout time.Duration, recorder evaluationRecorder, metadata storage.RetrievalEvaluationRun, reviewer answerReviewer, credentials apiCredentials) (runErr error) {
	if limit < 1 || limit > 20 {
		return fmt.Errorf("K must be between 1 and 20")
	}
	if waitTimeout <= 0 {
		return fmt.Errorf("wait timeout must be greater than zero")
	}
	if reviewer != nil && !evaluateAnswers {
		return fmt.Errorf("manual answer review requires answer evaluation")
	}
	if reviewer != nil && recorder == nil {
		return fmt.Errorf("manual answer review requires result persistence")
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
	var runID int64
	if recorder != nil {
		datasetSHA256, err := fileSHA256(datasetPath)
		if err != nil {
			return fmt.Errorf("hash evaluation dataset: %w", err)
		}
		revision, dirty, err := repositoryRevision(ctx)
		if err != nil {
			return fmt.Errorf("read code revision: %w", err)
		}
		metadata.DatasetName = filepath.Base(datasetPath)
		metadata.DatasetSHA256 = datasetSHA256
		metadata.CodeRevision = revision
		metadata.CodeDirty = dirty
		metadata.ResultLimit = limit
		metadata.UploadedDocuments = upload
		metadata.EvaluatedAnswers = evaluateAnswers
		metadata.DocumentCount = len(data.Documents)
		metadata.QuestionCount = len(data.Questions)
		runID, err = recorder.Start(ctx, metadata)
		if err != nil {
			return fmt.Errorf("persist evaluation run: %w", err)
		}
		defer func() {
			if runErr == nil {
				return
			}
			failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := recorder.Fail(failCtx, runID); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("mark evaluation run %d failed: %w", runID, err))
			}
		}()
	}
	apiURL = strings.TrimRight(apiURL, "/")
	jar, err := cookiejar.New(nil)
	if err != nil {
		return fmt.Errorf("create API session cookie jar: %w", err)
	}
	client := &http.Client{Timeout: 2 * time.Minute, Jar: jar}
	if credentials.Email != "" || credentials.Password != "" {
		if credentials.Email == "" || credentials.Password == "" {
			return fmt.Errorf("both API email and password are required")
		}
		if err := loginAPI(ctx, client, apiURL, credentials); err != nil {
			return err
		}
	}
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
		var answerCitationCount *int
		var answerAbstained *bool
		var answerReview *string
		if evaluateAnswers {
			generated, err := answer(ctx, client, apiURL, item.Query, limit)
			if err != nil {
				return fmt.Errorf("answer for %q: %w", item.Query, err)
			}
			citationCount := len(generated.Citations)
			abstained := citationCount == 0
			answerCitationCount = &citationCount
			answerAbstained = &abstained
			fmt.Printf("   Expected answer: %s\n", item.ExpectedAnswer)
			fmt.Printf("   Generated answer: %s\n", generated.Answer)
			for _, citation := range generated.Citations {
				fmt.Printf("   Citation: %s chunk %d\n", citation.Filename, citation.ChunkIndex)
			}
			if reviewer != nil {
				label, err := reviewer.Review()
				if err != nil {
					return fmt.Errorf("review answer for question %d: %w", i+1, err)
				}
				answerReview = &label
			}
		}
		mrr, recall := score(item.RelevantDocuments, results, limit)
		score := evaluation{
			Query:               item.Query,
			MRR:                 mrr,
			Recall:              recall,
			AnswerCitationCount: answerCitationCount,
			AnswerAbstained:     answerAbstained,
			AnswerReview:        answerReview,
		}
		if len(item.RelevantPassages) > 0 {
			score.PassageMRR, score.PassageRecall = scorePassages(item.RelevantPassages, results, limit)
			score.HasPassages = true
		}
		scores = append(scores, score)
		if recorder != nil {
			record := storage.RetrievalEvaluationCase{
				QuestionNumber:      i + 1,
				QuestionSHA256:      stringSHA256(item.Query),
				DocumentMRR:         score.MRR,
				DocumentRecall:      score.Recall,
				AnswerCitationCount: score.AnswerCitationCount,
				AnswerAbstained:     score.AnswerAbstained,
				AnswerReview:        score.AnswerReview,
			}
			if score.HasPassages {
				record.PassageMRR = &score.PassageMRR
				record.PassageRecall = &score.PassageRecall
			}
			if err := recorder.RecordCase(ctx, runID, record); err != nil {
				return fmt.Errorf("persist evaluation question %d: %w", i+1, err)
			}
		}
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
	if recorder != nil {
		summary := storage.RetrievalEvaluationSummary{
			MeanDocumentMRR:      totalMRR / float64(len(scores)),
			MeanDocumentRecall:   totalRecall / float64(len(scores)),
			PassageQuestionCount: passageQuestions,
		}
		if passageQuestions > 0 {
			meanPassageMRR := totalPassageMRR / float64(passageQuestions)
			meanPassageRecall := totalPassageRecall / float64(passageQuestions)
			summary.MeanPassageMRR = &meanPassageMRR
			summary.MeanPassageRecall = &meanPassageRecall
		}
		if err := recorder.Complete(ctx, runID, summary); err != nil {
			return fmt.Errorf("complete persisted evaluation run %d: %w", runID, err)
		}
		fmt.Printf("Saved evaluation run %d to PostgreSQL\n", runID)
	}
	return nil
}

func loginAPI(ctx context.Context, client *http.Client, apiURL string, credentials apiCredentials) error {
	body, err := json.Marshal(map[string]string{"email": credentials.Email, "password": credentials.Password})
	if err != nil {
		return fmt.Errorf("encode API login request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/auth/session", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create API login request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("log in to API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("API login returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > 1<<20 {
		return "", fmt.Errorf("dataset exceeds the 1 MiB supported size")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum), nil
}

func stringSHA256(value string) string {
	sum := sha256.Sum256([]byte(value))
	return fmt.Sprintf("%x", sum)
}

func repositoryRevision(ctx context.Context) (string, bool, error) {
	root, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", false, err
	}
	repository := strings.TrimSpace(string(root))
	revision, err := exec.CommandContext(ctx, "git", "-C", repository, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", false, err
	}
	status, err := exec.CommandContext(ctx, "git", "-C", repository, "status", "--porcelain", "--untracked-files=all").Output()
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(revision)), len(status) > 0, nil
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
