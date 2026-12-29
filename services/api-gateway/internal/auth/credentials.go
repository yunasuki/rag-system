package auth

import (
	"fmt"
	"net/mail"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

func NormalizeEmail(value string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(value))
	if len(email) > 254 {
		return "", fmt.Errorf("email address is too long")
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		return "", fmt.Errorf("enter a valid email address")
	}
	return email, nil
}

func HashPassword(password []byte) ([]byte, error) {
	if len(password) < 12 {
		return nil, fmt.Errorf("password must be at least 12 bytes")
	}
	if len(password) > 72 {
		return nil, fmt.Errorf("password must be at most 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}
	return hash, nil
}

func VerifyPassword(hash string, password []byte) bool {
	if len(password) == 0 || len(password) > 72 {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), password) == nil
}
