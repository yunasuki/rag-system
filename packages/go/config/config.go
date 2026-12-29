package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
)

type Config struct {
	APIAddr          string
	DataDir          string
	PostgresURL      string
	RabbitMQURL      string
	DoclingURL       string
	OllamaURL        string
	ChatModel        string
	EmbeddingModel   string
	QdrantURL        string
	QdrantCollection string
	WebOrigin        string
	MaxUploadBytes   int64
	MaxRetries       int
	RetryDelayMillis int32
}

func Load() (Config, error) {
	cfg := Config{
		APIAddr:          env("API_ADDR", "127.0.0.1:8080"),
		DataDir:          env("DATA_DIR", "./data/uploads"),
		DoclingURL:       env("DOCLING_URL", "http://localhost:5001"),
		OllamaURL:        env("OLLAMA_URL", "http://localhost:11434"),
		ChatModel:        env("OLLAMA_CHAT_MODEL", "qwen3.5:4b"),
		EmbeddingModel:   env("OLLAMA_EMBEDDING_MODEL", "qwen3-embedding:0.6b"),
		QdrantURL:        env("QDRANT_URL", "http://localhost:6333"),
		QdrantCollection: env("QDRANT_COLLECTION", "rag_chunks"),
		WebOrigin:        env("WEB_ORIGIN", "http://localhost:5173"),
		MaxUploadBytes:   25 << 20,
		MaxRetries:       3,
		RetryDelayMillis: 5000,
	}

	var err error
	if cfg.MaxUploadBytes, err = envInt64("MAX_UPLOAD_BYTES", cfg.MaxUploadBytes); err != nil {
		return Config{}, err
	}
	if cfg.MaxRetries, err = envInt("INGESTION_MAX_RETRIES", cfg.MaxRetries); err != nil {
		return Config{}, err
	}
	retrySeconds, err := envInt("INGESTION_RETRY_DELAY_SECONDS", int(cfg.RetryDelayMillis/1000))
	if err != nil {
		return Config{}, err
	}
	if retrySeconds < 1 || retrySeconds > 3600 {
		return Config{}, fmt.Errorf("INGESTION_RETRY_DELAY_SECONDS must be between 1 and 3600")
	}
	cfg.RetryDelayMillis = int32(retrySeconds * 1000)
	if cfg.MaxUploadBytes < 1 || cfg.MaxUploadBytes > 1<<30 {
		return Config{}, fmt.Errorf("MAX_UPLOAD_BYTES must be between 1 byte and 1 GiB")
	}
	if cfg.MaxRetries < 0 || cfg.MaxRetries > 10 {
		return Config{}, fmt.Errorf("INGESTION_MAX_RETRIES must be between 0 and 10")
	}
	origin, err := url.Parse(cfg.WebOrigin)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Host == "" ||
		origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return Config{}, fmt.Errorf("WEB_ORIGIN must be an HTTP origin without a path")
	}

	cfg.PostgresURL, err = postgresURL()
	if err != nil {
		return Config{}, err
	}
	cfg.RabbitMQURL, err = rabbitMQURL()
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func postgresURL() (string, error) {
	if value := os.Getenv("DATABASE_URL"); value != "" {
		return value, nil
	}
	port, err := envInt("POSTGRES_PORT", 5432)
	if err != nil {
		return "", err
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(env("POSTGRES_USER", "rag"), env("POSTGRES_PASSWORD", "")),
		Host:   fmt.Sprintf("%s:%d", env("POSTGRES_HOST", "localhost"), port),
		Path:   "/" + env("POSTGRES_DB", "rag_system"),
	}
	return u.String(), nil
}

func rabbitMQURL() (string, error) {
	if value := os.Getenv("AMQP_URL"); value != "" {
		return value, nil
	}
	port, err := envInt("RABBITMQ_PORT", 5672)
	if err != nil {
		return "", err
	}
	u := url.URL{
		Scheme: "amqp",
		User:   url.UserPassword(env("RABBITMQ_USER", "rag"), env("RABBITMQ_PASSWORD", "")),
		Host:   fmt.Sprintf("%s:%d", env("RABBITMQ_HOST", "localhost"), port),
	}
	return u.String(), nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	result, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return result, nil
}

func envInt64(key string, fallback int64) (int64, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	result, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return result, nil
}
