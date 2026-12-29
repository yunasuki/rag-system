package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type RetrievalEvaluationRun struct {
	DatasetName       string
	DatasetSHA256     string
	CodeRevision      string
	CodeDirty         bool
	EmbeddingModel    string
	ChatModel         string
	QdrantCollection  string
	ResultLimit       int
	UploadedDocuments bool
	EvaluatedAnswers  bool
	DocumentCount     int
	QuestionCount     int
}

type RetrievalEvaluationCase struct {
	QuestionNumber      int
	QuestionSHA256      string
	DocumentMRR         float64
	DocumentRecall      float64
	PassageMRR          *float64
	PassageRecall       *float64
	AnswerCitationCount *int
	AnswerAbstained     *bool
	AnswerReview        *string
}

type RetrievalEvaluationSummary struct {
	MeanDocumentMRR      float64
	MeanDocumentRecall   float64
	MeanPassageMRR       *float64
	MeanPassageRecall    *float64
	PassageQuestionCount int
}

type RetrievalEvaluationRecord struct {
	ID                   int64
	Status               string
	DatasetName          string
	DatasetSHA256        string
	CodeRevision         string
	CodeDirty            bool
	EmbeddingModel       string
	ChatModel            string
	QdrantCollection     string
	ResultLimit          int
	UploadedDocuments    bool
	EvaluatedAnswers     bool
	DocumentCount        int
	QuestionCount        int
	StartedAt            time.Time
	CompletedAt          sql.NullTime
	MeanDocumentMRR      sql.NullFloat64
	MeanDocumentRecall   sql.NullFloat64
	MeanPassageMRR       sql.NullFloat64
	MeanPassageRecall    sql.NullFloat64
	PassageQuestionCount int
}

type RetrievalEvaluationCaseRecord struct {
	QuestionNumber      int
	QuestionSHA256      string
	DocumentMRR         float64
	DocumentRecall      float64
	PassageMRR          sql.NullFloat64
	PassageRecall       sql.NullFloat64
	AnswerCitationCount sql.NullInt64
	AnswerAbstained     sql.NullBool
	AnswerReview        sql.NullString
}

type evaluationRowScanner interface {
	Scan(dest ...any) error
}

const retrievalEvaluationRecordColumns = `
id, status, dataset_name, dataset_sha256, code_revision, code_dirty,
embedding_model, chat_model, qdrant_collection, result_limit,
uploaded_documents, evaluated_answers, document_count, question_count,
started_at, completed_at, mean_document_mrr, mean_document_recall,
mean_passage_mrr, mean_passage_recall, passage_question_count`

func ListRetrievalEvaluations(ctx context.Context, db *sql.DB, limit int) ([]RetrievalEvaluationRecord, error) {
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("retrieval evaluation list limit must be between 1 and 100")
	}
	rows, err := db.QueryContext(ctx, `
SELECT `+retrievalEvaluationRecordColumns+`
FROM evaluation.retrieval_eval_runs
ORDER BY started_at DESC, id DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list retrieval evaluations: %w", err)
	}
	defer rows.Close()

	var records []RetrievalEvaluationRecord
	for rows.Next() {
		record, err := scanRetrievalEvaluationRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("scan retrieval evaluation: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate retrieval evaluations: %w", err)
	}
	return records, nil
}

func GetRetrievalEvaluation(ctx context.Context, db *sql.DB, id int64) (RetrievalEvaluationRecord, error) {
	record, err := scanRetrievalEvaluationRecord(db.QueryRowContext(ctx, `
SELECT `+retrievalEvaluationRecordColumns+`
FROM evaluation.retrieval_eval_runs
WHERE id = $1`, id))
	if err != nil {
		return RetrievalEvaluationRecord{}, fmt.Errorf("get retrieval evaluation %d: %w", id, err)
	}
	return record, nil
}

func ListRetrievalEvaluationCases(ctx context.Context, db *sql.DB, runID int64) ([]RetrievalEvaluationCaseRecord, error) {
	rows, err := db.QueryContext(ctx, `
SELECT question_number, question_sha256, document_mrr, document_recall,
       passage_mrr, passage_recall, answer_citation_count, answer_abstained,
       answer_review
FROM evaluation.retrieval_eval_cases
WHERE run_id = $1
ORDER BY question_number`, runID)
	if err != nil {
		return nil, fmt.Errorf("list questions for retrieval evaluation %d: %w", runID, err)
	}
	defer rows.Close()

	var records []RetrievalEvaluationCaseRecord
	for rows.Next() {
		var record RetrievalEvaluationCaseRecord
		if err := rows.Scan(
			&record.QuestionNumber,
			&record.QuestionSHA256,
			&record.DocumentMRR,
			&record.DocumentRecall,
			&record.PassageMRR,
			&record.PassageRecall,
			&record.AnswerCitationCount,
			&record.AnswerAbstained,
			&record.AnswerReview,
		); err != nil {
			return nil, fmt.Errorf("scan question for retrieval evaluation %d: %w", runID, err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate questions for retrieval evaluation %d: %w", runID, err)
	}
	return records, nil
}

func scanRetrievalEvaluationRecord(row evaluationRowScanner) (RetrievalEvaluationRecord, error) {
	var record RetrievalEvaluationRecord
	err := row.Scan(
		&record.ID,
		&record.Status,
		&record.DatasetName,
		&record.DatasetSHA256,
		&record.CodeRevision,
		&record.CodeDirty,
		&record.EmbeddingModel,
		&record.ChatModel,
		&record.QdrantCollection,
		&record.ResultLimit,
		&record.UploadedDocuments,
		&record.EvaluatedAnswers,
		&record.DocumentCount,
		&record.QuestionCount,
		&record.StartedAt,
		&record.CompletedAt,
		&record.MeanDocumentMRR,
		&record.MeanDocumentRecall,
		&record.MeanPassageMRR,
		&record.MeanPassageRecall,
		&record.PassageQuestionCount,
	)
	if err != nil {
		return RetrievalEvaluationRecord{}, err
	}
	return record, nil
}

func StartRetrievalEvaluation(ctx context.Context, db *sql.DB, run RetrievalEvaluationRun) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `
INSERT INTO evaluation.retrieval_eval_runs (
    status, dataset_name, dataset_sha256, code_revision, code_dirty,
    embedding_model, chat_model, qdrant_collection, result_limit,
    uploaded_documents, evaluated_answers, document_count, question_count
)
VALUES ('running', $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING id`,
		run.DatasetName,
		run.DatasetSHA256,
		run.CodeRevision,
		run.CodeDirty,
		run.EmbeddingModel,
		run.ChatModel,
		run.QdrantCollection,
		run.ResultLimit,
		run.UploadedDocuments,
		run.EvaluatedAnswers,
		run.DocumentCount,
		run.QuestionCount,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("start retrieval evaluation record: %w", err)
	}
	return id, nil
}

func RecordRetrievalEvaluationCase(ctx context.Context, db *sql.DB, runID int64, result RetrievalEvaluationCase) error {
	_, err := db.ExecContext(ctx, `
INSERT INTO evaluation.retrieval_eval_cases (
    run_id, question_number, question_sha256, document_mrr, document_recall,
    passage_mrr, passage_recall, answer_citation_count, answer_abstained,
    answer_review
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		runID,
		result.QuestionNumber,
		result.QuestionSHA256,
		result.DocumentMRR,
		result.DocumentRecall,
		result.PassageMRR,
		result.PassageRecall,
		result.AnswerCitationCount,
		result.AnswerAbstained,
		result.AnswerReview,
	)
	if err != nil {
		return fmt.Errorf("record retrieval evaluation question %d: %w", result.QuestionNumber, err)
	}
	return nil
}

func CompleteRetrievalEvaluation(ctx context.Context, db *sql.DB, runID int64, summary RetrievalEvaluationSummary) error {
	var expected, recorded int
	if err := db.QueryRowContext(ctx, `
SELECT question_count,
       (SELECT count(*) FROM evaluation.retrieval_eval_cases WHERE run_id = $1)
FROM evaluation.retrieval_eval_runs
WHERE id = $1 AND status = 'running'`, runID).Scan(&expected, &recorded); err != nil {
		return fmt.Errorf("check retrieval evaluation questions before completion: %w", err)
	}
	if expected != recorded {
		return fmt.Errorf("cannot complete retrieval evaluation %d: recorded %d of %d questions", runID, recorded, expected)
	}

	result, err := db.ExecContext(ctx, `
UPDATE evaluation.retrieval_eval_runs
SET status = 'completed',
    completed_at = now(),
    mean_document_mrr = $2,
    mean_document_recall = $3,
    mean_passage_mrr = $4,
    mean_passage_recall = $5,
    passage_question_count = $6
WHERE id = $1 AND status = 'running'`,
		runID,
		summary.MeanDocumentMRR,
		summary.MeanDocumentRecall,
		summary.MeanPassageMRR,
		summary.MeanPassageRecall,
		summary.PassageQuestionCount,
	)
	if err != nil {
		return fmt.Errorf("complete retrieval evaluation record: %w", err)
	}
	if count, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("check retrieval evaluation completion: %w", err)
	} else if count != 1 {
		return fmt.Errorf("retrieval evaluation %d is not running", runID)
	}
	return nil
}

func FailRetrievalEvaluation(ctx context.Context, db *sql.DB, runID int64) error {
	result, err := db.ExecContext(ctx, `
UPDATE evaluation.retrieval_eval_runs
SET status = 'failed', completed_at = now()
WHERE id = $1 AND status = 'running'`, runID)
	if err != nil {
		return fmt.Errorf("mark retrieval evaluation failed: %w", err)
	}
	if count, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("check failed retrieval evaluation: %w", err)
	} else if count != 1 {
		return fmt.Errorf("retrieval evaluation %d is not running", runID)
	}
	return nil
}
