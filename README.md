# rag-system

A starter project for a retrieval-augmented generation (RAG) system.

## Project status

The repository contains a local development environment and the first Go
ingestion slice: a REST API accepts PDF, TXT, and Markdown uploads, records
metadata in PostgreSQL, and queues work in RabbitMQ. A Go worker converts
documents through Docling, creates Ollama embeddings, and stores dense and
sparse (BM25-style) chunk vectors in Qdrant.

## Architecture

The [POC architecture plan](docs/architecture/poc-plan.md) records the current
technology choices, scope, and remaining decisions.

## What is RAG?

Retrieval-augmented generation combines information retrieved from a knowledge
source with a language model's generation process. A typical system retrieves
relevant context for a query and provides that context to a model when
generating a response.

## Repository contents

```text
.
├── AGENTS.md                # Shared instructions for AI coding assistants
├── contracts/
│   └── openapi/             # Frontend-facing REST contract
├── docs/
│   └── architecture/
│       └── poc-plan.md
├── infra/
│   └── local/
│       ├── compose.yaml      # Shared local infrastructure
│       └── compose.apps.yaml # Optional API and worker containers
├── packages/
│   └── go/
│       ├── config/          # Shared configuration
│       ├── queue/           # RabbitMQ queue setup
│       ├── search/          # Ollama embeddings and Qdrant hybrid search
│       └── storage/
│           ├── migrations/ # Versioned Goose SQL migrations
│           └── *_test.go
├── services/
│   ├── api-gateway/         # REST API and migrations; includes its Dockerfile
│   └── ingestion/           # Asynchronous worker; includes its Dockerfile
├── tests/
│   └── retrieval/           # Small retrieval evaluation dataset and fixtures
├── go.work                  # Local workspace for the Go modules
├── .env.example             # Local configuration template
├── LICENSE
└── README.md                # Project overview and setup documentation
```

## Getting started

### Start local dependencies

Requires Go 1.27 or newer, Docker with the Compose plugin, and Ollama. Copy
`.env.example` to `.env` and set local-only PostgreSQL and RabbitMQ passwords
before starting the stack.

Start the services from the repository root:

```sh
docker compose --env-file .env -f infra/local/compose.yaml up -d
```

To start only the document parser when the database stack is already running:

```sh
docker compose --env-file .env -f infra/local/compose.yaml up -d docling
```

The default Compose stack contains shared infrastructure only. To run the API
and worker as containers instead of native Go processes, add the app Compose
file. First run the migration container, then start the app services:

```sh
docker compose --env-file .env -f infra/local/compose.yaml -f infra/local/compose.apps.yaml run --rm migrate
docker compose --env-file .env -f infra/local/compose.yaml -f infra/local/compose.apps.yaml up -d api worker
```

The API and worker share a Docker volume for uploaded files. The containerized
services use Compose DNS for PostgreSQL, RabbitMQ, Docling, and Qdrant, and
connect to native Ollama at `host.docker.internal:11434`; Compose overrides
`OLLAMA_URL` for the container network. If Ollama is hosted elsewhere, change
the app overlay's `OLLAMA_URL` value. Keep using the host-run option below if
you want Go's fast edit/rebuild loop; its uploads stay under `./data/uploads`.

`API_ADDR` is the address the Go API listens on; `API_HOST_PORT` is the
localhost port published by Docker for the containerized API. They are separate
because the container listens on port `8080`, while the host-side port can be
changed independently.

### Run storage integration tests

Storage unit tests run without PostgreSQL. The PostgreSQL integration test
applies the real migrations and exercises document insert, read, and update
against a separate `rag_storage_test` database on the local PostgreSQL server.
This keeps test data and schema changes isolated from the development database
without running a second PostgreSQL container.

Start the local dependencies, then create the test database once:

```sh
docker compose --env-file .env -f infra/local/compose.yaml up -d --wait postgres
docker compose --env-file .env -f infra/local/compose.yaml exec postgres \
  sh -c 'createdb -U "$POSTGRES_USER" rag_storage_test'
```

Run the integration test from the shared Go module, using your local PostgreSQL
credentials in the connection URL, using the configured PostgreSQL port
(URL-encode reserved characters in the password):

```sh
cd packages/go
TEST_DATABASE_URL='postgres://rag:<url-encoded-password>@localhost:<port>/rag_storage_test?sslmode=disable' go test ./storage
cd ../..
```

The test database lives on the same persistent PostgreSQL volume as the
development database. Remove only the test database when desired with
`docker compose --env-file .env -f infra/local/compose.yaml exec postgres sh -c 'dropdb -U "$POSTGRES_USER" rag_storage_test'`.

Check service status:

```sh
docker compose --env-file .env -f infra/local/compose.yaml ps
```

The services bind to localhost only:

- PostgreSQL: `localhost:5432` (database `rag_system`, user `rag`)
- Qdrant HTTP API/dashboard: <http://localhost:6333/dashboard>
- Qdrant gRPC: `localhost:6334`
- RabbitMQ AMQP: `localhost:5672`
- RabbitMQ management UI: <http://localhost:15672>
- Docling API and interactive API docs: <http://localhost:5001/docs>

Docling runs in a CPU-only container for this local setup. The first document
conversion may download model artifacts and take longer than subsequent
conversions. Docker Desktop on macOS does not expose Apple Silicon's MPS
acceleration to this Linux container.

Verify the Docling API is responding:

```sh
curl -fsS http://localhost:5001/docs >/dev/null
```

RabbitMQ's local credentials are set in `.env`. The example values are for
local development only; do not reuse them in shared or production environments.

### Run the ingestion API and worker

Database schema changes use Goose SQL migrations. Neither the API nor
worker changes the schema at startup; both fail fast with a migration command
if the database is behind. Run migrations once before starting application
processes, and run them for every deployment before rolling out code that
depends on the new schema:

```sh
set -a; . ./.env; set +a
go run ./services/api-gateway/cmd/migrate
```

For local development only, roll back the latest migration with:

```sh
set -a; . ./.env; set +a
go run ./services/api-gateway/cmd/migrate down
```

The current rollback drops the `documents` table and all its rows. Never run it
against data you need to keep; use backups and a reviewed recovery plan for
important databases.

Add each schema change as a new sequentially numbered SQL file under
`packages/go/storage/migrations/`, for example
`0002_add_document_metadata.sql`. Define the forward change after
`-- +goose Up` and a deliberate rollback after `-- +goose Down`. Applied
migrations are immutable: correct a deployed schema with a new migration
rather than editing an existing file. Goose records applied versions in
`goose_db_version`; migrations run in transactions by default and the runner
uses a PostgreSQL advisory lock to prevent concurrent migration runs. A Down
migration may discard data, so review its effect and back up important data
before rolling back.

Install the selected local models if needed:

```sh
ollama pull qwen3.5:4b
ollama pull qwen3-embedding:0.6b
```

For native development, in two repository-root terminals load local settings
and start the API and worker. Run both from the repository root so the default
relative upload directory is shared:

```sh
set -a; . ./.env; set +a
go run ./services/api-gateway/cmd/server
```

```sh
set -a; . ./.env; set +a
go run ./services/ingestion/cmd/worker
```

The API binds to `127.0.0.1:8080` by default. Upload a PDF, TXT, or Markdown
file and retain the returned document ID:

```sh
curl -F 'file=@./document.pdf' http://localhost:8080/documents
curl http://localhost:8080/documents/<document-id>
```

The document-status endpoint reports `queued`, `processing`, `indexed`, or
`failed`. Failed jobs are retried up to three times with a five-second delay;
jobs that continue to fail are retained in RabbitMQ's
`rag.ingestion.dead` queue. The original uploaded file remains in
`./data/uploads` so it can be reprocessed. API routes are documented in
[`contracts/openapi/rag.yaml`](contracts/openapi/rag.yaml).

In this host-run setup, localhost URLs reach native Ollama and the
localhost-published Docker services. In the optional app-container setup, the
Compose overlay uses service DNS names and `host.docker.internal` for Ollama.

The `POST /search` endpoint accepts a question and returns ranked chunks from
Qdrant using dense embeddings and sparse BM25-style terms combined with
reciprocal-rank fusion. For example:

```sh
curl -fsS http://localhost:8080/search \
  -H 'Content-Type: application/json' \
  -d '{"query":"What are the local model choices?","limit":5}' | jq
```

The `POST /answer` endpoint retrieves passages, asks the configured Ollama chat
model to answer using only that context, and returns citations referencing
document IDs, filenames, and chunk indexes. If retrieval returns no passages,
the API responds that it could not find enough information. For example:

```sh
curl -fsS http://localhost:8080/answer \
  -H 'Content-Type: application/json' \
  -d '{"query":"風險加權數額於2025年12月31日及2026年3月31日分別是多少？","limit":5}' | jq
```

The chat model is selected by `OLLAMA_CHAT_MODEL` (default
`qwen3.5:4b`). The answer endpoint returns model-generated text with citations;
verify answers against the cited passages, especially for tables and financial
figures. The basic frontend is not yet implemented.

### Evaluate retrieval

The retrieval evaluation dataset under `tests/retrieval/` contains four small
Markdown fixtures and eight question-to-document judgments. The evaluator
reports macro-averaged MRR@K and Recall@K using the filenames returned by
`/search`; it measures document-level relevance, not exact chunk relevance.
Upload the fixture documents once and wait for them to reach `indexed` with:

```sh
go run ./services/api-gateway/cmd/retrieval-eval -upload
```

The `-upload` flag uploads every fixture and waits for indexing before
evaluation. Do not use it again against the same Qdrant collection without
first cleaning that collection, because uploads create new document records.
After the fixtures are indexed, rerun evaluation without `-upload`:

```sh
go run ./services/api-gateway/cmd/retrieval-eval
```

Use `-k 10` to evaluate a different cutoff, `-api-url` to target another API
address, or `-dataset` to provide another JSON judgment set. A representative
baseline must be collected against a running API, worker, and populated Qdrant
collection; the command does not assign a quality threshold or fail merely
because a score is low.

Stop the infrastructure and app containers and preserve their data with:

```sh
docker compose --env-file .env -f infra/local/compose.yaml -f infra/local/compose.apps.yaml down
```

To also delete the local database, vector, broker, and containerized uploads
volumes, use:

```sh
docker compose --env-file .env -f infra/local/compose.yaml -f infra/local/compose.apps.yaml down -v
```

This permanently removes the data stored in those local volumes.

## License

This project is licensed under the MIT License. See [LICENSE](LICENSE).
