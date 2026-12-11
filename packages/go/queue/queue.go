package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	JobsQueue  = "rag.ingestion.jobs"
	RetryQueue = "rag.ingestion.retry"
	DeadQueue  = "rag.ingestion.dead"
)

type Job struct {
	DocumentID string `json:"document_id"`
}

type Client struct {
	connection *amqp.Connection
	channel    *amqp.Channel
}

func Open(url string, retryDelay time.Duration) (*Client, error) {
	connection, err := amqp.Dial(url)
	if err != nil {
		return nil, fmt.Errorf("connect to RabbitMQ: %w", err)
	}
	channel, err := connection.Channel()
	if err != nil {
		connection.Close()
		return nil, fmt.Errorf("open RabbitMQ channel: %w", err)
	}

	if _, err = channel.QueueDeclare(JobsQueue, true, false, false, false, nil); err == nil {
		args := amqp.Table{
			"x-message-ttl":             int32(retryDelay.Milliseconds()),
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": JobsQueue,
		}
		_, err = channel.QueueDeclare(RetryQueue, true, false, false, false, args)
	}
	if err == nil {
		_, err = channel.QueueDeclare(DeadQueue, true, false, false, false, nil)
	}
	if err != nil {
		channel.Close()
		connection.Close()
		return nil, fmt.Errorf("declare ingestion queues: %w", err)
	}
	return &Client{connection: connection, channel: channel}, nil
}

func (c *Client) Publish(ctx context.Context, job Job) error {
	return c.publish(ctx, JobsQueue, job, 0, "")
}

func (c *Client) PublishRetry(ctx context.Context, job Job, attempt int, message string) error {
	return c.publish(ctx, RetryQueue, job, attempt, message)
}

func (c *Client) PublishDead(ctx context.Context, job Job, attempt int, message string) error {
	return c.publish(ctx, DeadQueue, job, attempt, message)
}

func (c *Client) publish(ctx context.Context, queueName string, job Job, attempt int, message string) error {
	body, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("encode ingestion job: %w", err)
	}
	headers := amqp.Table{"x-attempt": int32(attempt)}
	if message != "" {
		headers["x-last-error"] = message
	}
	if err := c.channel.PublishWithContext(
		ctx,
		"",
		queueName,
		false,
		false,
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			MessageId:    job.DocumentID,
			Headers:      headers,
			Body:         body,
		},
	); err != nil {
		return fmt.Errorf("publish ingestion job to %s: %w", queueName, err)
	}
	return nil
}

func (c *Client) Consume() (<-chan amqp.Delivery, error) {
	if err := c.channel.Qos(1, 0, false); err != nil {
		return nil, fmt.Errorf("set RabbitMQ prefetch: %w", err)
	}
	deliveries, err := c.channel.Consume(JobsQueue, "", false, false, false, false, nil)
	if err != nil {
		return nil, fmt.Errorf("consume ingestion jobs: %w", err)
	}
	return deliveries, nil
}

func (c *Client) Close() {
	if c.channel != nil {
		_ = c.channel.Close()
	}
	if c.connection != nil {
		_ = c.connection.Close()
	}
}
