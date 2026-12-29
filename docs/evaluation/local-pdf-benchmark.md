# Local PDF benchmark

This benchmark uses private/local PDF fixtures and judgments under `data/`.
That directory is Git-ignored; do not commit the PDFs, dataset JSON, or raw
answer output. This document tracks the procedure and aggregate results only.
Use it as a functional smoke/regression check for the fixed local model
configuration, not to compare models or configurations or claim general RAG
quality.

## Local files

Keep the benchmark files in this layout:

```text
data/tests/
├── dataset.json
└── <PDF files referenced by dataset.json>
```

Each dataset document's `path` is resolved relative to `dataset.json`. The
dataset contains document relevance judgments, expected answers, and optional
relevant passage chunk indexes. Keep it local if its contents or questions are
not approved for publication.

## Run the benchmark

Start the local dependencies, API, and ingestion worker as described in the
[README](../../README.md). Apply any pending database migrations with the
containerized API image:

```sh
docker compose --env-file .env \
  -f infra/local/compose.yaml \
  -f infra/local/compose.apps.yaml \
  run --rm --build migrate
```

Upload and index the fixtures once:

```sh
docker run --rm --entrypoint /retrieval-eval --network rag-system_default --env-file .env \
  -e POSTGRES_HOST=postgres -e POSTGRES_PORT=5432 \
  -e RABBITMQ_HOST=rabbitmq -e RABBITMQ_PORT=5672 \
  -e QDRANT_URL=http://qdrant:6333 \
  -v "$PWD/data/tests:/data/tests:ro" \
  rag-system-api \
  -api-url http://api:8080 -dataset /data/tests/dataset.json -upload -answers
```

The command waits for each uploaded document to be indexed, evaluates search
at `k=5`, and prints generated answers and citations for manual review. Repeat
the evaluation against that same indexed corpus without `-upload`:

```sh
docker run --rm --entrypoint /retrieval-eval --network rag-system_default --env-file .env \
  -e POSTGRES_HOST=postgres -e POSTGRES_PORT=5432 \
  -e RABBITMQ_HOST=rabbitmq -e RABBITMQ_PORT=5672 \
  -e QDRANT_URL=http://qdrant:6333 \
  -v "$PWD/data/tests:/data/tests:ro" \
  rag-system-api \
  -api-url http://api:8080 -dataset /data/tests/dataset.json -answers
```

To interactively label each generated answer and save those judgments with the
run, add `-review-answers`:

```sh
docker run --rm --interactive --entrypoint /retrieval-eval --network rag-system_default --env-file .env \
  -e POSTGRES_HOST=postgres -e POSTGRES_PORT=5432 \
  -e RABBITMQ_HOST=rabbitmq -e RABBITMQ_PORT=5672 \
  -e QDRANT_URL=http://qdrant:6333 \
  -v "$PWD/data/tests:/data/tests:ro" \
  rag-system-api \
  -api-url http://api:8080 -dataset /data/tests/dataset.json \
  -answers -review-answers
```

For each question, compare the answer with its expected answer and the cited
passages, then enter `c` (correct and supported), `p` (partially supported or
incomplete), `u` (unsupported or incorrect), `x` (citation issue), `a`
(appropriate abstention), `n` (inappropriate abstention), or `s` (skip).
Only the selected category is saved; answer text remains in the terminal.

Avoid repeating `-upload` against an already populated collection: uploads
create new document IDs and can add duplicate copies to the index. Record
whether a run reused the existing index or used a freshly prepared one. A
rerun against the same index checks run-to-run consistency; it does not measure
re-ingestion consistency.

Each invocation now creates a record in the local PostgreSQL database. The
database stores run status, dataset fingerprint, code revision/dirty state,
model and retrieval settings, aggregate metrics, and per-question metrics.
When `-answers` is set, it stores only whether the answer had citations, the
citation count, and whether it abstained—not the generated answer, query text,
or retrieved passages. With `-review-answers`, it also stores the selected
manual judgment category. Failed runs are marked `failed`; completed runs require
all questions to have recorded results. A forced process termination can leave
a run in `running` state. The command prints the saved run ID. Model values are
read from the evaluator's environment; use the same local configuration as the
API process for accurate model metadata.

The evaluation tables are added by Goose migration 0002, moved into the
`evaluation` schema by migration 0003, and extended with manual answer labels
by migration 0004. Application document metadata lives in
the `rag` schema; `public` contains the Goose migration ledger. Apply pending
migrations with the containerized migration command before running the evaluator.
Records live in the local PostgreSQL database and will be lost if its data
volume is reset, so export results you need to keep.

To inspect recent runs:

```sh
docker run --rm --entrypoint /retrieval-eval --network rag-system_default --env-file .env \
  -e POSTGRES_HOST=postgres -e POSTGRES_PORT=5432 \
  -e RABBITMQ_HOST=rabbitmq -e RABBITMQ_PORT=5672 \
  -e QDRANT_URL=http://qdrant:6333 \
  rag-system-api -list-runs
```

List more runs or inspect a specific run's per-question metrics:

```sh
docker run --rm --entrypoint /retrieval-eval --network rag-system_default --env-file .env \
  -e POSTGRES_HOST=postgres -e POSTGRES_PORT=5432 \
  -e RABBITMQ_HOST=rabbitmq -e RABBITMQ_PORT=5672 \
  -e QDRANT_URL=http://qdrant:6333 \
  rag-system-api -list-runs -runs-limit 50
docker run --rm --entrypoint /retrieval-eval --network rag-system_default --env-file .env \
  -e POSTGRES_HOST=postgres -e POSTGRES_PORT=5432 \
  -e RABBITMQ_HOST=rabbitmq -e RABBITMQ_PORT=5672 \
  -e QDRANT_URL=http://qdrant:6333 \
  rag-system-api -show-run 3
```

These commands use the same local PostgreSQL configuration and do not call the
RAG API. They display hashes and aggregate metrics, not dataset queries or
generated answer text. SQL can also be used for further analysis:

```sql
SELECT id, status, started_at, code_revision, code_dirty, dataset_sha256,
       embedding_model, chat_model, result_limit,
       mean_document_mrr, mean_document_recall,
       mean_passage_mrr, mean_passage_recall
FROM evaluation.retrieval_eval_runs
ORDER BY started_at DESC
LIMIT 20;
```

Per-question records use the dataset's question number and a query hash, not
the query itself:

```sql
SELECT question_number, document_mrr, document_recall,
       passage_mrr, passage_recall,
       answer_citation_count, answer_abstained, answer_review
FROM evaluation.retrieval_eval_cases
WHERE run_id = 1
ORDER BY question_number;
```

The evaluator reports document-level and, when judgments are present,
passage-level MRR@5 and Recall@5. It does not calculate an answer-quality
score. Review generated answers and citations manually against the expected
answers and source documents. Do not copy sensitive question text, answers, or
document excerpts into this committed report.

## Recorded results

| Corpus | Runs | Document MRR@5 | Document Recall@5 | Passage MRR@5 | Passage Recall@5 | Notes |
|---|---:|---:|---:|---:|---:|---|
| Earlier local PDF runs (13 questions, 6 documents) | 2, date/config not recorded | 1.000 | 1.000 | 0.637–0.644 | 0.962–1.000 | Historical measurements; model/build and index preparation were not recorded. |
| Local PDF dataset (SHA-256 `24bca8127b7d`) | Local DB run IDs 1 and 2, 2026-12-29 | 1.000 | 1.000 | 0.669–0.682 | 0.962–1.000 | Completed against the same existing index without uploads; dataset has 6 documents and 13 questions. Models: `qwen3-embedding:0.6b` / `qwen3.5:4b`; code revision `5e70ba3c` with uncommitted changes. |
| Local PDF dataset (SHA-256 `24bca8127b7d`) | Local DB run ID 3, 2026-12-29 | 1.000 | 1.000 | 0.676 | 0.962 | Same existing index, no uploads; a reviewer labeled all 13 answers correct and supported. Models: `qwen3-embedding:0.6b` / `qwen3.5:4b`; code revision `5e70ba3c` with uncommitted changes. |

In run 3, all 13 answers received the review label `correct` (correct and
supported). This is one reviewer's qualitative judgment for this dataset and
configuration, not an automated score or broad validation. Earlier spot checks
found one document-location question that abstained despite the document title
appearing in retrieved passages; ratio and financial-amount answers matched
expected answers.

The two latest runs used `-answers`. For one question, the first run abstained
with no citations while the second returned five citations. Generated answer
text was not retained or manually rescored, so this is evidence of answer-path
variation, not a judgment of correctness.

The database stores answer-review categories per case, but not answer text.
Keep detailed review tied to private documents in local notes; this tracked
file records aggregate judgments only.
