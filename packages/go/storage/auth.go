package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type AuthUser struct {
	ID           string
	Email        string
	PasswordHash string
}

func AuthUserByEmail(ctx context.Context, db *sql.DB, email string) (AuthUser, error) {
	var user AuthUser
	err := db.QueryRowContext(ctx, `
SELECT id, email, password_hash
FROM auth.users
WHERE email = $1`, email).Scan(&user.ID, &user.Email, &user.PasswordHash)
	if err != nil {
		return AuthUser{}, err
	}
	return user, nil
}

func BootstrapLocalUser(ctx context.Context, db *sql.DB, email, passwordHash string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin local account bootstrap: %w", err)
	}
	defer tx.Rollback()

	var userID string
	err = tx.QueryRowContext(ctx, `
INSERT INTO auth.users (email, password_hash)
VALUES ($1, $2)
ON CONFLICT (singleton) DO UPDATE
SET email = EXCLUDED.email,
    password_hash = EXCLUDED.password_hash,
    updated_at = now()
RETURNING id`, email, passwordHash).Scan(&userID)
	if err != nil {
		return fmt.Errorf("save local account: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM auth.sessions WHERE user_id = $1", userID); err != nil {
		return fmt.Errorf("revoke local account sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit local account bootstrap: %w", err)
	}
	return nil
}

func CreateAuthSession(ctx context.Context, db *sql.DB, userID string, tokenHash []byte, expiresAt time.Time) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM auth.sessions WHERE expires_at <= now()"); err != nil {
		return fmt.Errorf("remove expired auth sessions: %w", err)
	}
	_, err := db.ExecContext(ctx, `
INSERT INTO auth.sessions (token_hash, user_id, expires_at)
VALUES ($1, $2, $3)`, tokenHash, userID, expiresAt)
	if err != nil {
		return fmt.Errorf("create auth session: %w", err)
	}
	return nil
}

func AuthUserBySession(ctx context.Context, db *sql.DB, tokenHash []byte) (AuthUser, error) {
	var user AuthUser
	err := db.QueryRowContext(ctx, `
SELECT u.id, u.email
FROM auth.sessions s
JOIN auth.users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash).
		Scan(&user.ID, &user.Email)
	if err != nil {
		return AuthUser{}, err
	}
	return user, nil
}

func DeleteAuthSession(ctx context.Context, db *sql.DB, tokenHash []byte) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM auth.sessions WHERE token_hash = $1", tokenHash); err != nil {
		return fmt.Errorf("delete auth session: %w", err)
	}
	return nil
}
