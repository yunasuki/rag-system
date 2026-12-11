# RAG system POC architecture plan

## Goal

Build a proof of concept for an enterprise-oriented RAG/document system in one
repository. Validate document ingestion, retrieval quality, and answer
generation before committing to a full microservices deployment.

## Decisions made

- **Repository:** Monorepo.
- **Backend:** Go.
- **Frontend:** TypeScript with React and Vite.
- **Database:** PostgreSQL is the source of truth for users, tenants, document
  metadata, permissions, and ingestion state.
- **Vector/search retrieval:** Qdrant for vector retrieval and initial hybrid
  (dense + BM25) search.
- **Ingestion jobs:** RabbitMQ for durable asynchronous document-ingestion
  jobs. Keep the queue workflow focused on ingestion rather than introducing a
  general-purpose event platform.
- **Model integration:** Provider-neutral interfaces for LLM and embedding
  providers. Select concrete providers/models after defining deployment,
  quality, and cost requirements.
- **Initial document formats:** PDF and plain text/Markdown.
- **Extended document search:** Elasticsearch is a planned optional extension,
  not a POC dependency. Add it only if document-search requirements or
  evaluation results justify the operational and synchronization cost.
- **Service modules:** If/when backend services are split into independently
  deployable Go services, each will own a `go.mod`; a root `go.work` may support
  local multi-module development.
- **Deployment target:** Keep customer-managed/on-premises or private-cloud
  deployment in mind, but do not build production infrastructure before the
  POC validates the core workflow.

## POC scope

Implement one end-to-end vertical slice:

1. Upload a document and store its canonical metadata in PostgreSQL.
2. Publish an ingestion job to RabbitMQ; a Go worker parses and chunks the
   document, generates embeddings through the provider interface, and indexes
   the chunks in Qdrant.
3. Accept a question, retrieve relevant chunks, and generate a grounded answer
   with citations.
4. Include a basic TypeScript UI to exercise the workflow.
5. Evaluate retrieval with representative queries and a small judgment set.

Use a Go API application and a Go ingestion worker in the same repository; they
can share a Go module for the POC and run as separate processes because the
ingestion workflow already needs a durable queue. This does not require
splitting the codebase into independently deployed microservice modules yet.
Keep persistence, vector search, and model integrations behind focused
interfaces to make later replacement practical, without creating speculative
abstraction layers.

Treat Qdrant as a derived, rebuildable index; PostgreSQL remains authoritative.
Design indexing so failed updates can be retried and deleted documents can be
removed from the index. Enforce tenant and document permissions in retrieval,
not only in the UI.

## Suggested eventual repository structure

```text
rag-system/
├── AGENTS.md
├── README.md
├── apps/
│   └── web/                   # React + Vite TypeScript frontend
│       ├── src/
│       ├── public/
│       ├── tests/
│       └── package.json
├── services/
│   ├── api-gateway/           # Optional future service boundary
│   │   ├── cmd/server/
│   │   ├── internal/
│   │   ├── go.mod
│   │   └── Dockerfile
│   ├── auth/                  # Future identity/authorization service
│   ├── documents/             # Future document lifecycle service
│   ├── ingestion/             # Future ingestion workers/service
│   ├── retrieval/             # Future retrieval service
│   └── generation/            # Future model orchestration service
├── packages/
│   ├── go/                    # Small, stable Go libraries shared by services
│   └── typescript/            # Frontend shared UI/types, if needed
├── contracts/
│   ├── openapi/               # Public and internal HTTP API specifications
│   └── events/                # Async event schemas and compatibility rules
├── infra/
│   ├── local/                 # Local PostgreSQL, Qdrant, and RabbitMQ setup
│   ├── docker/                # Container build assets, as needed
│   ├── kubernetes/            # Add when there is a deployment target
│   └── terraform/             # Add when cloud infrastructure is selected
├── observability/
│   ├── dashboards/
│   └── alerts/
├── tests/
│   ├── e2e/
│   └── testdata/
├── docs/
│   ├── architecture/
│   ├── decisions/
│   └── runbooks/
└── scripts/
```

This is a destination, not a request to create all directories now. Start with
only the directories needed for the POC; introduce service folders as actual
deployment boundaries emerge. Elasticsearch-related infrastructure and
indexing code should remain absent until that extension is approved.

## Still open

- Frontend package manager.
- Concrete LLM and embedding providers/models, including customer-managed
  model needs and whether they can share a provider.
- PDF parsing library and handling of scanned/image-only PDFs.
- Maximum document sizes, OCR, and connector scope.
- API contract and transport.
- RabbitMQ topology and job retry/dead-letter policy.
- Elasticsearch vendor/version, analyzers, and deployment model if/when
  requirements justify adding it.
- Production deployment, backup/restore, monitoring, and upgrade strategy.

## Implementation sequence

1. Select package management, API transport/contract, and concrete model
   provider(s); decide PDF parsing and ingestion retry behavior.
2. Create the minimal Go API and worker, React/Vite frontend, and local
   PostgreSQL + Qdrant + RabbitMQ development environment.
3. Implement the end-to-end upload, asynchronous ingestion, retrieval, and
   cited-answer workflow.
4. Evaluate retrieval quality and operational behavior with representative
   documents and queries.
5. Review whether additional service boundaries or Elasticsearch are
   justified by measured requirements.
