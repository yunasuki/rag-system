-- +goose Up
CREATE TABLE retrieval_eval_runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    status text NOT NULL CHECK (status IN ('running', 'completed', 'failed')),
    dataset_name text NOT NULL,
    dataset_sha256 char(64) NOT NULL,
    code_revision text NOT NULL,
    code_dirty boolean NOT NULL,
    embedding_model text NOT NULL,
    chat_model text NOT NULL,
    qdrant_collection text NOT NULL,
    result_limit smallint NOT NULL CHECK (result_limit BETWEEN 1 AND 20),
    uploaded_documents boolean NOT NULL,
    evaluated_answers boolean NOT NULL,
    document_count integer NOT NULL CHECK (document_count >= 0),
    question_count integer NOT NULL CHECK (question_count > 0),
    started_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    mean_document_mrr double precision,
    mean_document_recall double precision,
    mean_passage_mrr double precision,
    mean_passage_recall double precision,
    passage_question_count integer NOT NULL DEFAULT 0 CHECK (passage_question_count >= 0),
    CHECK (
        (status = 'running' AND completed_at IS NULL)
        OR (status IN ('completed', 'failed') AND completed_at IS NOT NULL)
    ),
    CHECK (mean_document_mrr IS NULL OR mean_document_mrr BETWEEN 0 AND 1),
    CHECK (mean_document_recall IS NULL OR mean_document_recall BETWEEN 0 AND 1),
    CHECK (mean_passage_mrr IS NULL OR mean_passage_mrr BETWEEN 0 AND 1),
    CHECK (mean_passage_recall IS NULL OR mean_passage_recall BETWEEN 0 AND 1)
);

CREATE TABLE retrieval_eval_cases (
    run_id bigint NOT NULL REFERENCES retrieval_eval_runs(id) ON DELETE CASCADE,
    question_number integer NOT NULL CHECK (question_number > 0),
    question_sha256 char(64) NOT NULL,
    document_mrr double precision NOT NULL CHECK (document_mrr BETWEEN 0 AND 1),
    document_recall double precision NOT NULL CHECK (document_recall BETWEEN 0 AND 1),
    passage_mrr double precision CHECK (passage_mrr BETWEEN 0 AND 1),
    passage_recall double precision CHECK (passage_recall BETWEEN 0 AND 1),
    answer_citation_count integer CHECK (answer_citation_count >= 0),
    answer_abstained boolean,
    PRIMARY KEY (run_id, question_number),
    CHECK (
        (answer_citation_count IS NULL AND answer_abstained IS NULL)
        OR (answer_citation_count IS NOT NULL AND answer_abstained IS NOT NULL)
    )
);

CREATE INDEX retrieval_eval_runs_started_at_idx ON retrieval_eval_runs (started_at DESC);

-- +goose Down
DROP TABLE retrieval_eval_cases;
DROP TABLE retrieval_eval_runs;
