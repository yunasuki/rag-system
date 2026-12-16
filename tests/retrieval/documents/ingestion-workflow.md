# Ingestion workflow

The REST API accepts PDF, TXT, and Markdown uploads and stores canonical
document metadata in PostgreSQL. It publishes an ingestion job to RabbitMQ.
The Go worker sends the file to Docling for Markdown conversion, creates chunk
embeddings through Ollama, then stores dense and sparse vectors with chunk
metadata in Qdrant.
