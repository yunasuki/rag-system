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
│       └── compose.yaml     # PostgreSQL, Qdrant, RabbitMQ, and Docling
├── packages/
│   └── go/
│       ├── config/          # Shared configuration
│       ├── queue/           # RabbitMQ queue setup
│       ├── search/          # Ollama embeddings and Qdrant hybrid search
│       └── storage/
│           └── migrations/ # Versioned Goose SQL migrations
├── services/
│   ├── api-gateway/         # Upload and document-status REST API module
│   └── ingestion/           # Asynchronous ingestion worker module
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

In two repository-root terminals, load local settings and start the API and
worker. Run both from the repository root so the default relative upload
directory is shared:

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

The worker runs on the host in this setup, so its default localhost URLs reach
the native Ollama service and the localhost-published Docker services. If the
worker is containerized later, its service URLs must be changed to use
`host.docker.internal` for native Ollama and Compose service names for
containerized dependencies.

The `POST /search` endpoint accepts a question and returns ranked chunks from
Qdrant using dense embeddings and sparse BM25-style terms combined with
reciprocal-rank fusion. For example:

```sh
curl -fsS http://localhost:8080/search \
  -H 'Content-Type: application/json' \
  -d '{"query":"What are the local model choices?","limit":5}' | jq
```

The endpoint returns retrieved passages and source metadata, not generated
answers. Grounded answer generation and the frontend are not yet implemented.

Stop the services and preserve their data with:

```sh
docker compose --env-file .env -f infra/local/compose.yaml down
```

To also delete the local database, vector, and broker data volumes, use
`docker compose --env-file .env -f infra/local/compose.yaml down -v`. This
permanently removes the data stored in those local volumes.

## License

This project is licensed under the MIT License. See [LICENSE](LICENSE).
