package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yunasuki/rag-system/packages/go/storage"
	authcredentials "github.com/yunasuki/rag-system/services/api-gateway/internal/auth"
)

const (
	sessionCookieName = "rag_session"
	sessionDuration   = 12 * time.Hour
)

type authRepository interface {
	UserByEmail(context.Context, string) (storage.AuthUser, error)
	CreateSession(context.Context, string, []byte, time.Time) error
	UserBySession(context.Context, []byte) (storage.AuthUser, error)
	DeleteSession(context.Context, []byte) error
}

type postgresAuthRepository struct {
	db *sql.DB
}

func (r postgresAuthRepository) UserByEmail(ctx context.Context, email string) (storage.AuthUser, error) {
	return storage.AuthUserByEmail(ctx, r.db, email)
}

func (r postgresAuthRepository) CreateSession(ctx context.Context, userID string, tokenHash []byte, expiresAt time.Time) error {
	return storage.CreateAuthSession(ctx, r.db, userID, tokenHash, expiresAt)
}

func (r postgresAuthRepository) UserBySession(ctx context.Context, tokenHash []byte) (storage.AuthUser, error) {
	return storage.AuthUserBySession(ctx, r.db, tokenHash)
}

func (r postgresAuthRepository) DeleteSession(ctx context.Context, tokenHash []byte) error {
	return storage.DeleteAuthSession(ctx, r.db, tokenHash)
}

type sessionCredentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *server) createSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var credentials sessionCredentials
	if err := decoder.Decode(&credentials); err != nil {
		http.Error(w, "invalid login request", http.StatusBadRequest)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		http.Error(w, "login request must contain a single JSON object", http.StatusBadRequest)
		return
	}
	email, err := authcredentials.NormalizeEmail(credentials.Email)
	if err != nil || credentials.Password == "" || len(credentials.Password) > 72 {
		http.Error(w, "invalid email or password", http.StatusUnauthorized)
		return
	}
	user, err := s.auth.UserByEmail(r.Context(), email)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !authcredentials.VerifyPassword(user.PasswordHash, []byte(credentials.Password))) {
		http.Error(w, "invalid email or password", http.StatusUnauthorized)
		return
	}
	if err != nil {
		log.Printf("load local account: %v", err)
		http.Error(w, "authentication unavailable", http.StatusInternalServerError)
		return
	}

	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		log.Printf("generate auth session token: %v", err)
		http.Error(w, "could not create session", http.StatusInternalServerError)
		return
	}
	expiresAt := time.Now().Add(sessionDuration)
	tokenHash := sha256.Sum256(token[:])
	if err := s.auth.CreateSession(r.Context(), user.ID, tokenHash[:], expiresAt); err != nil {
		log.Printf("save auth session: %v", err)
		http.Error(w, "could not create session", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    base64.RawURLEncoding.EncodeToString(token[:]),
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(sessionDuration.Seconds()),
		HttpOnly: true,
		Secure:   strings.HasPrefix(s.cfg.WebOrigin, "https://"),
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]string{"email": user.Email})
}

func (s *server) currentSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, _, err := s.authenticatedUser(r)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, http.ErrNoCookie) {
		s.clearSessionCookie(w)
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	if err != nil {
		log.Printf("load current auth session: %v", err)
		http.Error(w, "authentication unavailable", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"email": user.Email})
}

func (s *server) deleteSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, tokenHash, err := s.authenticatedUser(r)
	if err != nil && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, http.ErrNoCookie) {
		log.Printf("load auth session for logout: %v", err)
		http.Error(w, "could not end session", http.StatusInternalServerError)
		return
	}
	if tokenHash != nil {
		if err := s.auth.DeleteSession(r.Context(), tokenHash); err != nil {
			log.Printf("delete auth session: %v", err)
			http.Error(w, "could not end session", http.StatusInternalServerError)
			return
		}
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		_, _, err := s.authenticatedUser(r)
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, http.ErrNoCookie) {
			s.clearSessionCookie(w)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		if err != nil {
			log.Printf("validate auth session: %v", err)
			http.Error(w, "authentication unavailable", http.StatusInternalServerError)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			origin := r.Header.Get("Origin")
			if origin != "" && origin != s.cfg.WebOrigin {
				http.Error(w, "request origin is not allowed", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) authenticatedUser(r *http.Request) (storage.AuthUser, []byte, error) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return storage.AuthUser{}, nil, err
	}
	token, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || len(token) != 32 {
		return storage.AuthUser{}, nil, sql.ErrNoRows
	}
	tokenHash := sha256.Sum256(token)
	user, err := s.auth.UserBySession(r.Context(), tokenHash[:])
	if err != nil {
		return storage.AuthUser{}, nil, err
	}
	return user, tokenHash[:], nil
}

func (s *server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   strings.HasPrefix(s.cfg.WebOrigin, "https://"),
		SameSite: http.SameSiteStrictMode,
	})
}
