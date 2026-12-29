package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yunasuki/rag-system/packages/go/config"
	"github.com/yunasuki/rag-system/packages/go/storage"
	authcredentials "github.com/yunasuki/rag-system/services/api-gateway/internal/auth"
)

type memoryAuthRepository struct {
	user     storage.AuthUser
	sessions map[string]time.Time
}

func (r *memoryAuthRepository) UserByEmail(_ context.Context, email string) (storage.AuthUser, error) {
	if email != r.user.Email {
		return storage.AuthUser{}, sql.ErrNoRows
	}
	return r.user, nil
}

func (r *memoryAuthRepository) CreateSession(_ context.Context, userID string, tokenHash []byte, expiresAt time.Time) error {
	if userID != r.user.ID {
		return errors.New("unknown user")
	}
	r.sessions[string(tokenHash)] = expiresAt
	return nil
}

func (r *memoryAuthRepository) UserBySession(_ context.Context, tokenHash []byte) (storage.AuthUser, error) {
	expiresAt, ok := r.sessions[string(tokenHash)]
	if !ok || !expiresAt.After(time.Now()) {
		return storage.AuthUser{}, sql.ErrNoRows
	}
	return storage.AuthUser{ID: r.user.ID, Email: r.user.Email}, nil
}

func (r *memoryAuthRepository) DeleteSession(_ context.Context, tokenHash []byte) error {
	delete(r.sessions, string(tokenHash))
	return nil
}

func newAuthTestServer(t *testing.T) *server {
	t.Helper()
	hash, err := authcredentials.HashPassword([]byte("correct horse battery staple"))
	if err != nil {
		t.Fatal(err)
	}
	return &server{
		cfg: config.Config{WebOrigin: "http://localhost:5173"},
		auth: &memoryAuthRepository{
			user: storage.AuthUser{
				ID:           "user-1",
				Email:        "user@example.test",
				PasswordHash: string(hash),
			},
			sessions: make(map[string]time.Time),
		},
	}
}

func TestSessionLoginProtectsRoutesAndLogoutRevokesSession(t *testing.T) {
	s := newAuthTestServer(t)
	login := httptest.NewRequest(http.MethodPost, "/auth/session", strings.NewReader(
		`{"email":" USER@example.test ","password":"correct horse battery staple"}`,
	))
	login.Header.Set("Origin", s.cfg.WebOrigin)
	loginResponse := httptest.NewRecorder()
	s.createSession(loginResponse, login)
	if loginResponse.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", loginResponse.Code, loginResponse.Body.String())
	}
	var response map[string]string
	if err := json.Unmarshal(loginResponse.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["email"] != "user@example.test" {
		t.Fatalf("login response = %v", response)
	}
	cookie := loginResponse.Result().Cookies()[0]
	if cookie.Name != sessionCookieName || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %+v", cookie)
	}
	if _, err := base64.RawURLEncoding.DecodeString(cookie.Value); err != nil {
		t.Fatalf("session cookie is not URL-safe base64: %v", err)
	}

	protected := s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	unauthenticated := httptest.NewRecorder()
	protected.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/documents", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauthenticated.Code)
	}

	authenticated := httptest.NewRequest(http.MethodGet, "/documents", nil)
	authenticated.AddCookie(cookie)
	authenticatedResponse := httptest.NewRecorder()
	protected.ServeHTTP(authenticatedResponse, authenticated)
	if authenticatedResponse.Code != http.StatusNoContent {
		t.Fatalf("authenticated status = %d, want 204", authenticatedResponse.Code)
	}

	token, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	tokenHash := sha256.Sum256(token)
	logout := httptest.NewRequest(http.MethodDelete, "/auth/session", nil)
	logout.AddCookie(cookie)
	logoutResponse := httptest.NewRecorder()
	s.deleteSession(logoutResponse, logout)
	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d: %s", logoutResponse.Code, logoutResponse.Body.String())
	}
	if _, exists := s.auth.(*memoryAuthRepository).sessions[string(tokenHash[:])]; exists {
		t.Fatal("logout did not remove the persisted session")
	}
}

func TestSessionLoginRejectsBadCredentialsAndOrigin(t *testing.T) {
	for _, test := range []struct {
		name   string
		origin string
		body   string
		want   int
	}{
		{name: "wrong password", origin: "http://localhost:5173", body: `{"email":"user@example.test","password":"wrong"}`, want: http.StatusUnauthorized},
		{name: "foreign origin", origin: "http://attacker.example", body: `{"email":"user@example.test","password":"correct horse battery staple"}`, want: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newAuthTestServer(t)
			request := httptest.NewRequest(http.MethodPost, "/auth/session", strings.NewReader(test.body))
			request.Header.Set("Origin", test.origin)
			response := httptest.NewRecorder()
			s.checkOrigin(http.HandlerFunc(s.createSession)).ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.want, response.Body.String())
			}
			if len(response.Result().Cookies()) != 0 {
				t.Fatal("rejected login set a session cookie")
			}
		})
	}
}
