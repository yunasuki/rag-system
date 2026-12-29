package storage

import (
	"context"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func integrationTestDatabaseURL(t *testing.T) string {
	t.Helper()
	connectionString := os.Getenv("TEST_DATABASE_URL")
	if connectionString == "" {
		hasPostgresSettings := false
		for _, key := range []string{"POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_USER", "POSTGRES_PASSWORD"} {
			if _, exists := os.LookupEnv(key); exists {
				hasPostgresSettings = true
				break
			}
		}
		if !hasPostgresSettings {
			t.Skip("set TEST_DATABASE_URL or load local POSTGRES_* settings to run PostgreSQL integration tests")
		}
		connectionURL := url.URL{
			Scheme: "postgres",
			User: url.UserPassword(
				envOrDefault("POSTGRES_USER", "rag"),
				os.Getenv("POSTGRES_PASSWORD"),
			),
			Host:     net.JoinHostPort(envOrDefault("POSTGRES_HOST", "localhost"), envOrDefault("POSTGRES_PORT", "5432")),
			Path:     "/rag_storage_test",
			RawQuery: "sslmode=disable",
		}
		connectionString = connectionURL.String()
	}
	parsedURL, err := url.Parse(connectionString)
	if err != nil {
		t.Fatal("parse test database connection URL")
	}
	if strings.Trim(parsedURL.Path, "/") != "rag_storage_test" {
		t.Fatal("integration tests must target the rag_storage_test database")
	}
	return connectionString
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func TestPostgresStorageIntegration(t *testing.T) {
	connectionString := integrationTestDatabaseURL(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := OpenPostgres(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close test database connection: %v", err)
		}
	})

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if err := CheckSchema(ctx, db); err != nil {
		t.Fatalf("check migrated schema: %v", err)
	}
	var schemasReady bool
	if err := db.QueryRowContext(ctx, `
SELECT to_regclass('rag.documents') IS NOT NULL
   AND to_regclass('evaluation.retrieval_eval_runs') IS NOT NULL
   AND to_regclass('evaluation.retrieval_eval_cases') IS NOT NULL
   AND to_regclass('auth.users') IS NOT NULL
   AND to_regclass('auth.sessions') IS NOT NULL
   AND to_regclass('public.documents') IS NULL
   AND to_regclass('public.retrieval_eval_runs') IS NULL
   AND to_regclass('public.goose_db_version') IS NOT NULL`).Scan(&schemasReady); err != nil {
		t.Fatalf("check database schema layout: %v", err)
	}
	if !schemasReady {
		t.Fatal("application/evaluation tables or Goose ledger are in unexpected schemas")
	}

	var id string
	if err := db.QueryRowContext(ctx, "SELECT gen_random_uuid()::text").Scan(&id); err != nil {
		t.Fatalf("generate document ID: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := db.ExecContext(cleanupCtx, "DELETE FROM rag.documents WHERE id = $1", id); err != nil {
			t.Errorf("clean up test document: %v", err)
		}
	})

	doc := Document{ID: id, Filename: "integration.md", MediaType: "text/markdown"}
	if err := doc.Insert(ctx, db, "/tmp/integration.md"); err != nil {
		t.Fatalf("insert document: %v", err)
	}
	got, contentPath, err := GetDocument(ctx, db, id)
	if err != nil {
		t.Fatalf("get inserted document: %v", err)
	}
	if got.Filename != doc.Filename || got.MediaType != doc.MediaType || got.Status != "queued" {
		t.Fatalf("inserted document = %+v, want filename %q, media type %q, status queued", got, doc.Filename, doc.MediaType)
	}
	if contentPath != "/tmp/integration.md" {
		t.Fatalf("content path = %q, want %q", contentPath, "/tmp/integration.md")
	}

	if err := UpdateDocument(ctx, db, id, "indexed", "", 3); err != nil {
		t.Fatalf("update document: %v", err)
	}
	got, _, err = GetDocument(ctx, db, id)
	if err != nil {
		t.Fatalf("get updated document: %v", err)
	}
	if got.Status != "indexed" || got.ChunkCount != 3 {
		t.Fatalf("updated document = %+v, want status indexed and chunk count 3", got)
	}
	documents, err := ListDocuments(ctx, db, 1)
	if err != nil {
		t.Fatalf("list documents: %v", err)
	}
	if len(documents) != 1 || documents[0].ID != id {
		t.Fatalf("most recent documents = %+v, want inserted document %s", documents, id)
	}
}

func TestLocalAuthStorageIntegration(t *testing.T) {
	connectionString := integrationTestDatabaseURL(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := OpenPostgres(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close test database connection: %v", err)
		}
	})
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	var suffix string
	if err := db.QueryRowContext(ctx, "SELECT gen_random_uuid()::text").Scan(&suffix); err != nil {
		t.Fatalf("generate test account suffix: %v", err)
	}
	email := "auth-" + suffix + "@example.test"
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := db.ExecContext(cleanupCtx, "DELETE FROM auth.users WHERE email = $1", email); err != nil {
			t.Errorf("clean up test account: %v", err)
		}
	})

	if err := BootstrapLocalUser(ctx, db, email, "test-password-hash"); err != nil {
		t.Fatalf("bootstrap local user: %v", err)
	}
	user, err := AuthUserByEmail(ctx, db, email)
	if err != nil {
		t.Fatalf("read local user: %v", err)
	}
	if user.Email != email || user.PasswordHash != "test-password-hash" {
		t.Fatalf("local user = %+v", user)
	}

	tokenHash := make([]byte, 32)
	tokenHash[0] = 1
	expiresAt := time.Now().Add(time.Hour)
	if err := CreateAuthSession(ctx, db, user.ID, tokenHash, expiresAt); err != nil {
		t.Fatalf("create auth session: %v", err)
	}
	sessionUser, err := AuthUserBySession(ctx, db, tokenHash)
	if err != nil {
		t.Fatalf("read auth session: %v", err)
	}
	if sessionUser.ID != user.ID || sessionUser.Email != user.Email {
		t.Fatalf("session user = %+v, want %+v", sessionUser, user)
	}

	if err := BootstrapLocalUser(ctx, db, email, "updated-test-password-hash"); err != nil {
		t.Fatalf("update local user: %v", err)
	}
	if _, err := AuthUserBySession(ctx, db, tokenHash); err == nil {
		t.Fatal("account bootstrap should revoke existing sessions")
	}
}

func TestRetrievalEvaluationStorageIntegration(t *testing.T) {
	connectionString := integrationTestDatabaseURL(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := OpenPostgres(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close test database connection: %v", err)
		}
	})
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	run := RetrievalEvaluationRun{
		DatasetName:      "local.json",
		DatasetSHA256:    strings.Repeat("a", 64),
		CodeRevision:     strings.Repeat("b", 40),
		CodeDirty:        true,
		EmbeddingModel:   "embedding-test",
		ChatModel:        "chat-test",
		QdrantCollection: "test_collection",
		ResultLimit:      5,
		DocumentCount:    1,
		QuestionCount:    1,
		EvaluatedAnswers: true,
	}
	runID, err := StartRetrievalEvaluation(ctx, db, run)
	if err != nil {
		t.Fatalf("start evaluation: %v", err)
	}
	failedRunID, err := StartRetrievalEvaluation(ctx, db, run)
	if err != nil {
		t.Fatalf("start second evaluation: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := db.ExecContext(cleanupCtx, "DELETE FROM evaluation.retrieval_eval_runs WHERE id IN ($1, $2)", runID, failedRunID); err != nil {
			t.Errorf("clean up evaluation records: %v", err)
		}
	})

	answerReview := "correct"
	if err := RecordRetrievalEvaluationCase(ctx, db, runID, RetrievalEvaluationCase{
		QuestionNumber: 1,
		QuestionSHA256: strings.Repeat("c", 64),
		DocumentMRR:    1,
		DocumentRecall: 1,
		AnswerReview:   &answerReview,
	}); err != nil {
		t.Fatalf("record evaluation case: %v", err)
	}
	if err := CompleteRetrievalEvaluation(ctx, db, runID, RetrievalEvaluationSummary{
		MeanDocumentMRR:    1,
		MeanDocumentRecall: 1,
	}); err != nil {
		t.Fatalf("complete evaluation: %v", err)
	}
	var status string
	var datasetHash string
	var recordedCases int
	if err := db.QueryRowContext(ctx, `
SELECT r.status, r.dataset_sha256, count(c.question_number)
FROM evaluation.retrieval_eval_runs r
LEFT JOIN evaluation.retrieval_eval_cases c ON c.run_id = r.id
WHERE r.id = $1
GROUP BY r.id`, runID).Scan(&status, &datasetHash, &recordedCases); err != nil {
		t.Fatalf("read completed evaluation: %v", err)
	}
	if status != "completed" || datasetHash != run.DatasetSHA256 || recordedCases != 1 {
		t.Fatalf("completed evaluation = status %q, dataset hash %q, cases %d", status, datasetHash, recordedCases)
	}
	record, err := GetRetrievalEvaluation(ctx, db, runID)
	if err != nil {
		t.Fatalf("get evaluation record: %v", err)
	}
	if record.ID != runID || record.Status != "completed" || !record.MeanDocumentMRR.Valid || record.MeanDocumentMRR.Float64 != 1 {
		t.Fatalf("evaluation record = %+v", record)
	}
	cases, err := ListRetrievalEvaluationCases(ctx, db, runID)
	if err != nil {
		t.Fatalf("list evaluation cases: %v", err)
	}
	if len(cases) != 1 || cases[0].QuestionNumber != 1 || cases[0].DocumentMRR != 1 ||
		!cases[0].AnswerReview.Valid || cases[0].AnswerReview.String != answerReview {
		t.Fatalf("evaluation cases = %+v, want one case with document MRR 1", cases)
	}
	listed, err := ListRetrievalEvaluations(ctx, db, 20)
	if err != nil {
		t.Fatalf("list evaluation records: %v", err)
	}
	foundRun := false
	for _, listedRun := range listed {
		if listedRun.ID == runID {
			foundRun = true
			break
		}
	}
	if !foundRun {
		t.Fatalf("evaluation run %d was not returned in recent runs", runID)
	}

	if err := FailRetrievalEvaluation(ctx, db, failedRunID); err != nil {
		t.Fatalf("fail evaluation: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT status FROM evaluation.retrieval_eval_runs WHERE id = $1", failedRunID).Scan(&status); err != nil {
		t.Fatalf("read failed evaluation: %v", err)
	}
	if status != "failed" {
		t.Fatalf("failed evaluation status = %q, want failed", status)
	}
}
