package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/yunasuki/rag-system/packages/go/config"
	"github.com/yunasuki/rag-system/packages/go/queue"
	"github.com/yunasuki/rag-system/packages/go/storage"
	"github.com/yunasuki/rag-system/services/ingestion/internal/ingest"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := storage.OpenPostgres(ctx, cfg.PostgresURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := storage.CheckSchema(ctx, db); err != nil {
		log.Fatal(err)
	}
	q, err := queue.Open(cfg.RabbitMQURL, time.Duration(cfg.RetryDelayMillis)*time.Millisecond)
	if err != nil {
		log.Fatal(err)
	}
	defer q.Close()

	deliveries, err := q.Consume()
	if err != nil {
		log.Fatal(err)
	}
	processor := ingest.NewProcessor(db, cfg.DoclingURL, cfg.OllamaURL, cfg.EmbeddingModel, cfg.QdrantURL, cfg.QdrantCollection)
	log.Printf("worker consuming %s", queue.JobsQueue)

	for {
		select {
		case <-ctx.Done():
			return
		case delivery, ok := <-deliveries:
			if !ok {
				log.Print("RabbitMQ delivery channel closed")
				return
			}
			handle(ctx, processor, db, q, delivery, cfg.MaxRetries)
		}
	}
}

func handle(parent context.Context, processor *ingest.Processor, db *sql.DB, q *queue.Client, delivery amqp.Delivery, maxRetries int) {
	var job queue.Job
	if err := json.Unmarshal(delivery.Body, &job); err != nil || job.DocumentID == "" {
		log.Printf("reject malformed ingestion job (message %s)", delivery.MessageId)
		if nackErr := delivery.Nack(false, false); nackErr != nil {
			log.Printf("reject malformed job: %v", nackErr)
		}
		return
	}

	attempt := deliveryAttempt(delivery.Headers)
	ctx, cancel := context.WithTimeout(parent, 20*time.Minute)
	chunkCount, err := processor.Process(ctx, job.DocumentID)
	cancel()
	if err == nil {
		if updateErr := storage.UpdateDocument(parent, db, job.DocumentID, "indexed", "", chunkCount); updateErr != nil {
			log.Printf("save indexed status for document %s: %v", job.DocumentID, updateErr)
			if nackErr := delivery.Nack(false, true); nackErr != nil {
				log.Printf("requeue document %s after status error: %v", job.DocumentID, nackErr)
			}
			return
		}
		if ackErr := delivery.Ack(false); ackErr != nil {
			log.Printf("acknowledge document %s: %v", job.DocumentID, ackErr)
		}
		log.Printf("indexed document %s into %d chunks", job.DocumentID, chunkCount)
		return
	}

	nextAttempt := attempt + 1
	nextStatus := "queued"
	if attempt >= maxRetries {
		nextStatus = "failed"
	}
	publishCtx, publishCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer publishCancel()
	if updateErr := storage.UpdateDocument(publishCtx, db, job.DocumentID, nextStatus, err.Error(), 0); updateErr != nil {
		log.Printf("save ingestion failure for document %s: %v", job.DocumentID, updateErr)
		if nackErr := delivery.Nack(false, true); nackErr != nil {
			log.Printf("requeue document %s after status error: %v", job.DocumentID, nackErr)
		}
		return
	}

	if attempt < maxRetries {
		if publishErr := q.PublishRetry(publishCtx, job, nextAttempt, err.Error()); publishErr != nil {
			log.Printf("schedule retry for document %s: %v", job.DocumentID, publishErr)
			if nackErr := delivery.Nack(false, true); nackErr != nil {
				log.Printf("requeue document %s after retry publish error: %v", job.DocumentID, nackErr)
			}
			return
		}
		log.Printf("scheduled retry %d/%d for document %s: %v", nextAttempt, maxRetries, job.DocumentID, err)
	} else {
		if publishErr := q.PublishDead(publishCtx, job, attempt, err.Error()); publishErr != nil {
			log.Printf("send document %s to dead-letter queue: %v", job.DocumentID, publishErr)
			if nackErr := delivery.Nack(false, true); nackErr != nil {
				log.Printf("requeue document %s after dead-letter publish error: %v", job.DocumentID, nackErr)
			}
			return
		}
		log.Printf("document %s exhausted %d retries: %v", job.DocumentID, maxRetries, err)
	}
	if ackErr := delivery.Ack(false); ackErr != nil {
		log.Printf("acknowledge failed ingestion job for document %s: %v", job.DocumentID, ackErr)
	}
}

func deliveryAttempt(headers amqp.Table) int {
	value, ok := headers["x-attempt"]
	if !ok {
		return 0
	}
	switch attempt := value.(type) {
	case int32:
		return int(attempt)
	case int64:
		return int(attempt)
	case int:
		return attempt
	default:
		log.Printf("unexpected RabbitMQ retry header type %T", value)
		return 0
	}
}
