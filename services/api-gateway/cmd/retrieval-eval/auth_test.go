package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
)

func TestLoginAPIPersistsSessionCookieForEvaluatorRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/session":
			var credentials map[string]string
			if err := json.NewDecoder(r.Body).Decode(&credentials); err != nil {
				t.Errorf("decode login credentials: %v", err)
				http.Error(w, "invalid body", http.StatusBadRequest)
				return
			}
			if credentials["email"] != "user@example.test" || credentials["password"] != "local-test-password" {
				t.Errorf("login credentials = %v", credentials)
			}
			http.SetCookie(w, &http.Cookie{Name: "rag_session", Value: "session-token", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/protected":
			cookie, err := r.Cookie("rag_session")
			if err != nil || cookie.Value != "session-token" {
				http.Error(w, "missing session", http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	if err := loginAPI(context.Background(), client, server.URL, apiCredentials{
		Email:    "user@example.test",
		Password: "local-test-password",
	}); err != nil {
		t.Fatal(err)
	}
	response, err := client.Get(server.URL + "/protected")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("protected status = %d, want 204", response.StatusCode)
	}
}
