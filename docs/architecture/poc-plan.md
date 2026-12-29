# RAG system POC architecture plan

## Goal

Build a proof of concept for an enterprise-oriented RAG/document system in one
repository. Validate document ingestion, retrieval quality, and answer
generation before committing to a full microservices deployment.

## Decisions made

- **Repository:** Monorepo.
- **Backend:** Go.
- **Frontend:** TypeScript with React and Vite.
- **Frontend package manager:** pnpm.
- **Frontend-facing API:** REST over HTTP/JSON, described with OpenAPI.
- **Internal service calls:** Defer gRPC until backend components become
  independently deployed services and need synchronous RPC. The POC's
  ingestion workflow uses RabbitMQ for asynchronous work.
- **Database:** PostgreSQL is the source of truth for users, tenants, document
  metadata, permissions, and ingestion state.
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
- **Model integration:** Self-hosted LLM and embedding models served locally
  through Ollama for the POC. Keep model access behind provider-neutral
  interfaces so other customer-selected providers can be added later. The
  selected local models are `qwen3.5:4b` for generation and
  `qwen3-embedding:0.6b` for embeddings.
- **Initial document formats:** PDF and plain text/Markdown.
- **Extended document search:** Elasticsearch is a planned optional extension,
  not a POC dependency. Add it only if document-search requirements or
  evaluation results justify the operational and synchronization cost.
- **Go modules:** The API and ingestion worker are independent Go modules from
  the start, located under `services/api-gateway` and `services/ingestion`.
  Genuinely shared Go packages live under `packages/go`; the root `go.work`
  coordinates local multi-module development.
- **Deployment target:** Keep customer-managed/on-premises or private-cloud
  deployment in mind, but do not build production infrastructure before the
  POC validates the core workflow.

## POC scope

Implement one end-to-end vertical slice:

1. Upload a document and store its canonical metadata in PostgreSQL.
2. Publish an ingestion job to RabbitMQ; a Go worker parses and chunks the
   document through the Docling parsing service (including OCR for scanned
   PDFs), generates embeddings through Ollama, and indexes the chunks in
   Qdrant.
3. Accept a question, retrieve relevant chunks, and generate a grounded answer
   with citations.
4. Include a basic TypeScript UI to exercise the workflow.
5. Evaluate retrieval with representative queries and a small judgment set.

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
removed from the index. Enforce tenant and document permissions in retrieval,
not only in the UI.

## POC repository structure

```text
rag-system/
├── AGENTS.md
├── README.md
├── apps/
│   └── web/                  # Add when the frontend slice is implemented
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
│   │   ├── Dockerfile          # API and one-shot migration image
│   │   └── go.mod
│   └── ingestion/
│       ├── cmd/worker/
│       ├── internal/ingest/
│       ├── Dockerfile
│       └── go.mod
├── .dockerignore
├── contracts/
│   ├── openapi/               # Public and internal HTTP API specifications
│   └── events/                # Async event schemas and compatibility rules
├── infra/
│   ├── local/                 # Shared dev dependencies and optional app Compose overlay
│   ├── kubernetes/            # Add when there is a deployment target
│   └── terraform/             # Add when cloud infrastructure is selected
├── tests/
│   ├── e2e/
│   └── testdata/
├── docs/
│   ├── architecture/
│   ├── decisions/
│   └── runbooks/
├── go.work
└── scripts/
```

This is the active POC structure, not a request to create all future
directories. Each independently run Go service owns its module; `packages/go`
contains only code currently shared by both. The API and worker each have a
container image because they are independently run processes; shared packages
are compiled into those images, not deployed as containers. Service Dockerfiles
live beside their service code. Shared local dependencies are orchestrated
together under `infra/local`; app containers are in a separate optional Compose
overlay. Storage integration tests use a separate logical database on the
local PostgreSQL instance so they do not share schema or data with development.
Add frontend, test, and deployment directories as their implementation begins.
Elasticsearch-related infrastructure and indexing code should remain absent
until that extension is approved.

## Still open

- Model performance and resource requirements on the target hardware.
- Maximum document sizes and connector scope.
- RabbitMQ dead-letter reprocessing policy.
- Ollama runs natively for local development; Docling and other infrastructure
  run in Docker. The API and worker can run on the host for fast iteration or
  as Compose app-overlay containers. In the overlay they use Compose service
  names for dependencies and `host.docker.internal` for native Ollama.
- Elasticsearch vendor/version, analyzers, and deployment model if/when
  requirements justify adding it.
- Production deployment, backup/restore, monitoring, and upgrade strategy.

## Implementation sequence

1. **Complete:** Select local Ollama models and initial RabbitMQ retry defaults.
2. **Complete:** Implement the Go upload API and worker, explicit Goose schema
   migrations, Docling conversion, Ollama embeddings, and Qdrant indexing.
3. **Complete:** Add hybrid retrieval and a judgment set/evaluation command
   for representative documents and queries.
4. **In progress:** Broaden retrieval evaluation beyond the initial smoke test.
   The evaluator supports document- and passage-level metrics. Across three
   runs of the local 13-question, six-document PDF set, document MRR@5 and
   Recall@5 were 1.000; passage MRR@5 varied from 0.669 to 0.682 and Recall@5
   from 0.962 to 1.000. One reviewer labeled all 13 answers in the latest run
   correct and supported. Investigate repeatability and expand the shareable
   benchmark before treating retrieval or answer quality as validated. The
   local PDF procedure and aggregate historical results are tracked in
   [the local PDF benchmark](../evaluation/local-pdf-benchmark.md); its PDF
   corpus and judgment dataset remain Git-ignored local data. New runs are
   recorded in local PostgreSQL with per-question retrieval metrics and
   privacy-minimized answer outcomes.
5. **In progress:** Prototype grounded answer generation with citations.
   The evaluator can print generated answers alongside expected answers and
   store per-answer manual review labels, but does not score answer quality
   automatically. Add the basic TypeScript UI after validating the API
   workflow.
6. Review whether additional service boundaries or Elasticsearch are
   justified by measured requirements.
