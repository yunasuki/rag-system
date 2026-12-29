package auth

import "testing"

func TestNormalizeEmail(t *testing.T) {
	got, err := NormalizeEmail("  USER@example.com ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "user@example.com" {
		t.Fatalf("normalized email = %q", got)
	}

	for _, input := range []string{"", "not-an-email", "Name <user@example.com>"} {
		if _, err := NormalizeEmail(input); err == nil {
			t.Errorf("NormalizeEmail(%q) succeeded, want error", input)
		}
	}
}

func TestHashPasswordAndVerifyPassword(t *testing.T) {
	password := []byte("correct horse battery staple")
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(string(hash), password) {
		t.Fatal("VerifyPassword rejected the matching password")
	}
	if VerifyPassword(string(hash), []byte("incorrect")) {
		t.Fatal("VerifyPassword accepted a different password")
	}
	if _, err := HashPassword([]byte("short")); err == nil {
		t.Fatal("HashPassword accepted a short password")
	}
	if _, err := HashPassword(make([]byte, 73)); err == nil {
		t.Fatal("HashPassword accepted a password longer than bcrypt's limit")
	}
}
