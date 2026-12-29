package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/yunasuki/rag-system/packages/go/config"
	"github.com/yunasuki/rag-system/packages/go/storage"
	authcredentials "github.com/yunasuki/rag-system/services/api-gateway/internal/auth"
	"golang.org/x/term"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (runErr error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return fmt.Errorf("run this command from an interactive terminal")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := storage.OpenPostgres(ctx, cfg.PostgresURL)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close PostgreSQL connection: %w", err))
		}
	}()
	if err := storage.CheckSchema(ctx, db); err != nil {
		return err
	}

	reader := bufio.NewReader(os.Stdin)
	fmt.Print("Local account email: ")
	rawEmail, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return fmt.Errorf("read account email: %w", err)
	}
	email, err := authcredentials.NormalizeEmail(rawEmail)
	if err != nil {
		return err
	}

	password, err := readPassword("Password (12-72 bytes): ")
	if err != nil {
		return err
	}
	defer clear(password)
	confirmation, err := readPassword("Confirm password: ")
	if err != nil {
		return err
	}
	defer clear(confirmation)
	if subtle.ConstantTimeCompare(password, confirmation) != 1 {
		return fmt.Errorf("passwords do not match")
	}
	hash, err := authcredentials.HashPassword(password)
	if err != nil {
		return err
	}

	if err := storage.BootstrapLocalUser(ctx, db, email, string(hash)); err != nil {
		return err
	}
	fmt.Println("Local account saved; existing sessions were revoked.")
	return nil
}

func readPassword(prompt string) ([]byte, error) {
	fmt.Print(prompt)
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return nil, fmt.Errorf("read password: %w", err)
	}
	return password, nil
}
