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
  status, with runtime data in the `rag` schema and benchmark history in
  `evaluation` (`public` is reserved for the Goose migration ledger).
- **RabbitMQ** to queue ingestion work and handle retries.
- **Docling** to convert PDFs and text documents, with OCR enabled for scanned
  PDFs.
- **Ollama** for local text embeddings and answer generation.
- **Qdrant** as a derived index of document chunks, vectors, and source
  metadata.

The API and worker can run as local Go processes or as optional Compose
services. PostgreSQL, RabbitMQ, Qdrant, and Docling are orchestrated locally
with Docker Compose; Ollama runs natively in the current development setup.
The [POC architecture plan](docs/architecture/poc-plan.md) describes the
technology choices and intended boundaries in more detail.

## Running and testing locally

Requires Go, Docker Compose, and Ollama. Copy `.env.example` to `.env`, set
local PostgreSQL and RabbitMQ credentials, then start the dependencies:

```sh
test -f .env || cp .env.example .env
docker compose --env-file .env -f infra/local/compose.yaml up -d
ollama pull qwen3.5:4b
ollama pull qwen3-embedding:0.6b
```

Apply the database migration, then run the API and worker in separate
repository-root terminals:

```sh
set -a; . ./.env; set +a
go run ./services/api-gateway/cmd/migrate
go run ./services/api-gateway/cmd/server
```

```sh
set -a; . ./.env; set +a
go run ./services/ingestion/cmd/worker
```

The API listens on `127.0.0.1:8080` by default. Upload a document and check
that it reaches `indexed` before searching or answering:

```sh
curl -F 'file=@./document.pdf' http://localhost:8080/documents
curl -fsS http://localhost:8080/search \
  -H 'Content-Type: application/json' \
  -d '{"query":"What does the report say?","limit":5}' | jq
curl -fsS http://localhost:8080/answer \
  -H 'Content-Type: application/json' \
  -d '{"query":"What does the report say?","limit":5}' | jq
```

The answer endpoint returns model-generated text and citations; review the
cited passages manually, especially for tables and financial figures.

The committed retrieval smoke-test dataset can be indexed and evaluated with:

```sh
go run ./services/api-gateway/cmd/retrieval-eval -upload
go run ./services/api-gateway/cmd/retrieval-eval
```

For a local dataset with passage judgments and expected answers, pass its path.
`-answers` also calls `/answer` and prints each expected and generated answer
with citations for manual review; it does not calculate an automated
answer-quality score:

```sh
go run ./services/api-gateway/cmd/retrieval-eval \
  -dataset data/tests/dataset.json -upload -answers
```

The local `data/` directory is Git-ignored, so this dataset is available only
where it has been created. Avoid repeating `-upload` against an already
populated collection unless duplicate document uploads are intended.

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

The current prototype includes document ingestion, hybrid retrieval, a small
retrieval-evaluation tool, and a first grounded-answer flow.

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

The backend workflow is implemented, but there is no frontend or
authentication yet. A basic authenticated UI is the next planned vertical
slice. Tenant isolation and production-grade authorization are out of scope
unless the POC requirements change; do not expose this prototype as a
user-facing service.

## License

This project is licensed under the MIT License. See [LICENSE](LICENSE).
