# Retrieval architecture

PostgreSQL is the source of truth for document metadata. Qdrant is a derived,
rebuildable index containing searchable chunks and their dense and sparse
vectors. The search API combines dense vector retrieval with BM25-style sparse
retrieval and fuses the ranked candidates using reciprocal-rank fusion (RRF).
The current endpoint returns ranked passages and source metadata; it does not
generate an answer.
