# RAG system

## Background

This repository is a local proof of concept and engineering showcase for a
retrieval-augmented generation (RAG) document Q&A application. It demonstrates
an end-to-end software workflow: ingest documents, retrieve relevant passages,
and generate answers grounded in source material.

The goal is a coherent, well-structured implementation—not to find the best
model or configuration, and not to build a production service. The POC uses
one documented local model setup; evaluation is a functional smoke/regression
check rather than a model comparison.

## Current architecture

The backend is implemented in Go. The API process accepts documents and
questions, while a separate worker handles asynchronous ingestion. Shared
Go packages contain configuration, queue, storage, search, and generation
logic.

The local proof of concept uses:

- **PostgreSQL** as the source of truth for document metadata and ingestion
  status, with the single local account and sessions in `auth`, application
  data in `rag`, and optional benchmark history in `evaluation` (`public` is
  reserved for the Goose migration ledger).
- **RabbitMQ** to queue ingestion work and handle retries.
- **Docling** to convert PDFs and text documents, with OCR enabled for scanned
  PDFs.
- **Ollama** for local text embeddings and answer generation.
- **Qdrant** as a derived index of document chunks, vectors, and source
  metadata.

The API, ingestion worker, and web UI run in Docker containers. PostgreSQL,
RabbitMQ, Qdrant, and Docling are orchestrated with Docker Compose; Ollama runs
natively in the current development setup. Go and Node are needed inside the
container builds, not as host binaries.
The [POC architecture plan](docs/architecture/poc-plan.md) describes the
technology choices and intended boundaries in more detail.

## Running and testing locally

Requires Docker Compose and Ollama. Copy `.env.example` to `.env` and set
local PostgreSQL and RabbitMQ credentials. Pull the configured models in
Ollama, then start the infrastructure containers:

```sh
test -f .env || cp .env.example .env
ollama pull qwen3.5:4b
ollama pull qwen3-embedding:0.6b
docker compose --env-file .env \
  -f infra/local/compose.yaml \
  -f infra/local/compose.apps.yaml \
  up -d postgres rabbitmq qdrant docling
```

Run database migrations, then create or reset the one local account. The
bootstrap command prompts for the email and reads the password without echoing
it:

```sh
docker compose --env-file .env \
  -f infra/local/compose.yaml \
  -f infra/local/compose.apps.yaml \
  run --rm --build migrate
docker compose --env-file .env \
  -f infra/local/compose.yaml \
  -f infra/local/compose.apps.yaml \
  run --rm --build --no-deps --interactive --tty \
  --entrypoint /bootstrap-user api
```

Start the API, worker, and web UI containers:

```sh
docker compose --env-file .env \
  -f infra/local/compose.yaml \
  -f infra/local/compose.apps.yaml \
  up -d --build api worker web
```

Open [http://localhost:5173](http://localhost:5173), sign in with the local
account, upload a PDF/TXT/Markdown document, and ask questions after it is
indexed. The corpus is shared; this POC does not implement per-user document
isolation. Review citations in the UI for important answers. Stop containers
while preserving named data volumes with:

```sh
docker compose --env-file .env \
  -f infra/local/compose.yaml \
  -f infra/local/compose.apps.yaml down
```

## Architecture at a glance

```text
                         ┌───────────────┐
                         │ Client / user  │
                         └───────┬───────┘
                                 │
                          ┌──────▼──────┐
                          │   Go API    │
                          └───┬─────┬────┘
             upload job      │     │ question
                   ┌─────────▼┐   ┌▼──────────────────────┐
                   │ RabbitMQ │   │ Ollama embeddings     │
                   └────┬─────┘   └──────────┬───────────┘
                        │                    │ query vector
                   ┌────▼─────┐         ┌────▼─────┐
                   │ Go worker│         │ Qdrant   │
                   └──┬────┬──┘         └────┬─────┘
                      │    │                 │ passages
          ┌───────────▼┐  ┌▼────────────┐    │
          │  Docling   │  │ PostgreSQL  │    │
          │ parse / OCR│  │ metadata    │    │
          └────────────┘  └─────────────┘    │
                                             ▼
                                      ┌──────────────┐
                                      │ Ollama chat  │
                                      └──────┬───────┘
                                             │
                                      answer + citations
```

PostgreSQL tracks document metadata and status; Qdrant holds the searchable
chunks and vectors. RabbitMQ decouples uploads from document processing.
Ollama provides both embeddings and answer generation.

## Data flow

During ingestion, the API stores the original document and its metadata, then
places a job on RabbitMQ. The worker asks Docling to extract text, splits the
text into overlapping chunks, obtains embeddings from Ollama, and writes the
chunks and vectors to Qdrant. PostgreSQL tracks the document's ingestion
status.

For a question, the API embeds the query and combines dense vector retrieval
with sparse BM25-style retrieval in Qdrant. The answer flow sends the question
and retrieved passages to the local chat model. Its response includes
citations identifying source documents and chunk indexes. Qdrant is a
rebuildable search index; PostgreSQL remains authoritative for document
metadata. When a question clearly names a supported document type, the API
resolves matching indexed filenames and periods from PostgreSQL, then filters
both Qdrant retrieval stages to those documents. Other questions remain
corpus-wide.

## Project status and limitations

The core local POC vertical slice is implemented: document ingestion, hybrid
retrieval, grounded answers with citations, a small retrieval-evaluation tool,
and a React UI for the single bootstrapped account, document upload/status, and
questions. The API, worker, and web UI are built and run in containers.

Development is paused at this scope rather than continuing to add features.
Container builds, Go tests, isolated PostgreSQL integration tests, and
dependency checks have passed. A browser-level end-to-end login-to-answer
check has not been run, so the setup below describes how to try the workflow
locally rather than claiming that full-stack acceptance testing is complete.

### Retrieval evaluation status

The shared `tests/retrieval/` benchmark contains small Markdown fixtures and
question-to-document judgments. It has been used as an automated smoke test for
end-to-end indexing and search.

A separate local PDF test set has also been used for retrieval and answer
evaluation. The 13-question set in `data/tests/dataset.json` records expected
answers and relevant chunk IDs as well as relevant documents. Three
database-recorded runs against the same indexed six-document corpus returned
document MRR@5 and Recall@5 of 1.000. Passage MRR@5 varied from 0.669 to 0.682
and passage Recall@5 from 0.962 to 1.000. This is a functional POC smoke check,
not a comparison of models or configurations.

The evaluator's `-answers` mode prints generated answers and citations beside
the expected answers for manual review; it does not compute an automated
answer-quality score. Add `-review-answers` to label each answer interactively
and store the selected category without storing answer text. In the third run,
one reviewer labeled all 13 answers correct and supported. Earlier spot checks
found one document-location abstention and matching ratio and financial-amount
answers; one question abstained in the first run but returned citations in the
second. These are limited manual observations, not broad answer-quality
validation.

The local PDF procedure and aggregate historical results are tracked in
[Local PDF benchmark](docs/evaluation/local-pdf-benchmark.md). New evaluation
runs are recorded in the local PostgreSQL database; the PDFs, dataset, and
detailed answer output remain local under the Git-ignored `data/` directory.

These results show the indexing and retrieval path working for this small
local sample. They are not a broad retrieval-quality baseline or a comparison
of models/configurations. Passage judgments use current chunk indices and
should be rechecked if documents are reingested with different chunking.
Retrieval metrics do not establish answer correctness. Local datasets and
documents may be kept under the Git-ignored `data/` directory.

Answer generation is an early prototype. Citations help trace generated claims
to retrieved passages but do not guarantee that the model interpreted them
correctly, especially for tables and financial figures. Retrieval quality,
operational behavior, and answer grounding still need broader validation.

Authentication and the UI are an initial local POC slice, not production
security. There is one bootstrapped account and a shared corpus; signup,
per-user document isolation, and production-grade authorization are out of
scope. Do not expose this prototype as a user-facing service.

## License

This project is licensed under the MIT License. See [LICENSE](LICENSE).
