module github.com/yunasuki/rag-system/services/api-gateway

go 1.27.5

require (
	github.com/yunasuki/rag-system/packages/go v0.0.0
	golang.org/x/crypto v0.62.0
	golang.org/x/term v0.49.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/pgx/v5 v5.12.0 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/mfridman/interpolate v0.2.0 // indirect
	github.com/pressly/goose/v3 v3.30.2 // indirect
	github.com/rabbitmq/amqp091-go v1.17.0 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/yunasuki/rag-system/packages/go => ../../packages/go
