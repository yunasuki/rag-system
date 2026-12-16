# Local operations

The API accepts uploads up to 25 MiB by default. Local host-run uploads are
stored under `./data/uploads`. Ingestion jobs are retried up to three times
with a five-second delay; jobs that continue to fail remain in the
`rag.ingestion.dead` RabbitMQ queue for later inspection.
