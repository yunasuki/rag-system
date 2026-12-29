# RAG system POC architecture plan

## Goal

Build a local document Q&A proof of concept that demonstrates a coherent,
well-structured software system. The project showcases an end-to-end workflow
from document ingestion to grounded answers, plus a basic authenticated UI.
Use one fixed local model configuration; do not spend project effort comparing
models or tuning configurations. This is an engineering showcase, not a
production or enterprise-readiness effort.

## Decisions made

- **Repository:** Monorepo.
- **Backend:** Go.
- **Frontend:** TypeScript with React and Vite.
- **Frontend package manager:** pnpm.
- **Frontend runtime:** Build and run the React/Vite UI in a pinned Node LTS
  container; no host Node runtime is required.
- **Frontend-facing API:** REST over HTTP/JSON, described with OpenAPI.
- **Internal service calls:** Defer gRPC until backend components become
  independently deployed services and need synchronous RPC. The POC's
  ingestion workflow uses RabbitMQ for asynchronous work.
- **Database:** PostgreSQL is the source of truth for document metadata and
  ingestion state; evaluation history is stored separately. A single
  bootstrapped local account and its sessions live in the `auth` schema. The
  document corpus is shared; there is no per-user isolation.
- **Database schema changes:** Use Goose with numbered SQL migrations in the
  shared storage package. Run migrations explicitly before launching services;
  API and worker startup validate the schema and fail fast rather than applying
  DDL. Keep document data in the `rag` schema and evaluation history in
  `evaluation`; reserve `public` for the Goose migration ledger.
- **Vector/search retrieval:** Qdrant for vector retrieval and initial hybrid
  (dense + BM25) search. Resolve explicit document type and reporting-period
  clues against indexed metadata, then apply Qdrant document-ID filters rather
  than mixing filenames into chunk vectors.
- **Ingestion jobs:** RabbitMQ for durable asynchronous document-ingestion
  jobs. Keep the queue workflow focused on ingestion rather than introducing a
  general-purpose event platform. Use bounded retries and a dead-letter queue
  for jobs that continue to fail.
- **Document parsing:** Docling, run as a separate local HTTP parsing service
  called by the Go ingestion worker. Enable OCR for scanned/image-only PDFs.
  The initial Docker Desktop setup uses CPU inference; native Apple Silicon
  acceleration can be evaluated separately if parsing performance requires it.
- **Model integration:** Use the current local Ollama configuration for the
  POC: `qwen3.5:4b` for generation and `qwen3-embedding:0.6b` for embeddings.
  Keep the configuration fixed; model and configuration comparisons are not a
  project objective.
- **Initial document formats:** PDF and plain text/Markdown.
- **Extended document search:** Elasticsearch is a planned optional extension,
  not a POC dependency. Add it only if document-search requirements or
  evaluation results justify the operational and synchronization cost.
- **Go modules:** The API and ingestion worker are independent Go modules from
  the start, located under `services/api-gateway` and `services/ingestion`.
  Genuinely shared Go packages live under `packages/go`; the root `go.work`
  coordinates local multi-module development.
- **Deployment target:** Local development and demonstration only. Production
  deployment infrastructure is out of scope.

## POC scope

Implement one end-to-end vertical slice:

1. Upload a document and store its canonical metadata in PostgreSQL.
2. Publish an ingestion job to RabbitMQ; a Go worker parses and chunks the
   document through the Docling parsing service (including OCR for scanned
   PDFs), generates embeddings through Ollama, and indexes the chunks in
   Qdrant.
3. Accept a question, retrieve relevant chunks, and generate a grounded answer
   with citations.
4. Include login for one locally bootstrapped account and a TypeScript UI to
   exercise the workflow. The account accesses a shared corpus.
5. Run focused automated checks and a small retrieval/answer smoke evaluation
   using the fixed local configuration.

Use a Go API application and a Go ingestion worker in the same repository; they
are separate Go modules and run as separate processes because the
ingestion workflow already needs a durable queue. The API and worker live
under `services/api-gateway` and `services/ingestion`; genuinely shared
packages live in `packages/go`, coordinated by the root `go.work`. The React
frontend calls the API using REST/OpenAPI. Defer gRPC until a real synchronous
service-to-service boundary exists. Keep persistence, vector search, document
parsing, and model integrations behind focused interfaces to make later
replacement practical, without creating speculative abstraction layers.

Treat Qdrant as a derived, rebuildable index; PostgreSQL remains authoritative.
Design indexing so failed updates can be retried and deleted documents can be
removed from the index. The POC login gates API routes, but does not partition
documents by user. Do not imply tenant isolation or production-grade
authorization.

## POC repository structure

```text
rag-system/
├── AGENTS.md
├── README.md
├── apps/
│   └── web/                  # React/Vite user interface
├── packages/
│   └── go/                   # Small Go packages shared by the API and worker
│       ├── config/
│       ├── queue/
│       ├── storage/
│       └── go.mod
├── services/
│   ├── api-gateway/
│   │   ├── cmd/server/
│   │   ├── cmd/migrate/
│   │   ├── cmd/bootstrap-user/
│   │   ├── Dockerfile          # API and one-shot migration image
│   │   └── go.mod
│   └── ingestion/
│       ├── cmd/worker/
│       ├── internal/ingest/
│       ├── Dockerfile
│       └── go.mod
├── .dockerignore
├── contracts/
│   └── openapi/               # HTTP API specification
├── infra/
│   └── local/                 # Shared dev dependencies and optional app Compose overlay
├── tests/
│   ├── e2e/
│   └── testdata/
├── docs/
│   ├── architecture/
│   └── evaluation/
└── go.work
```

This is the intended POC structure, not a request to create every directory at
once. Each independently run Go service owns its module; `packages/go` contains
only code currently shared by both. The API and worker each have a container
image because they are independently run processes; shared packages are
compiled into those images, not deployed as containers. Shared local
dependencies are orchestrated under `infra/local`; app containers remain an
optional Compose overlay. Storage integration tests use a separate logical
database on the local PostgreSQL instance. Add the web and end-to-end test
directories as their implementation begins; do not add speculative deployment
infrastructure or search services.

## Still open

- Maximum document sizes and connector scope.
- RabbitMQ retry behavior needed for reliable local demonstrations.
- Ollama runs natively for local development; Docling and other infrastructure
  run in Docker. The API, worker, and web UI run in Compose containers; they use
  Compose service names for dependencies and `host.docker.internal` for native
  Ollama.
- Model/configuration comparisons, enterprise multi-tenancy, and production
  deployment are explicitly out of scope for this POC.

## Implementation sequence

1. **Complete:** Establish the local Ollama configuration and ingestion
   workflow.
2. **Complete:** Implement the Go upload API and worker, explicit Goose schema
   migrations, Docling conversion, Ollama embeddings, and Qdrant indexing.
3. **Complete:** Implement baseline hybrid retrieval and grounded answer
   generation with citations. The evaluator and local labeled dataset provide
   smoke/regression checks, not model comparisons or broad quality claims.
   The local PDF procedure and aggregate results are tracked in
   [the local PDF benchmark](../evaluation/local-pdf-benchmark.md); its PDFs
   and dataset remain Git-ignored local data.
4. **Complete:** Add a bootstrap command for the single local account,
   database-backed HttpOnly sessions, API route protection, and the React UI
   for login, document upload/status, and asking questions with cited answers.
5. **In progress:** Add focused end-to-end checks and keep the container-first
   setup/demo instructions straightforward. Defer production
   infrastructure, broad benchmarks, and model/configuration comparisons.
