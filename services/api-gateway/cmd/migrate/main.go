package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/yunasuki/rag-system/packages/go/config"
	"github.com/yunasuki/rag-system/packages/go/storage"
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

	command := "up"
	if len(os.Args) > 2 {
		log.Fatal("usage: go run ./services/api-gateway/cmd/migrate [up|down]")
	}
	if len(os.Args) == 2 {
		command = os.Args[1]
	}
	switch command {
	case "up":
		err = storage.Migrate(ctx, db)
	case "down":
		err = storage.RollbackOne(ctx, db)
	default:
		log.Fatal("usage: go run ./services/api-gateway/cmd/migrate [up|down]")
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("database migration command %q completed\n", command)
}
