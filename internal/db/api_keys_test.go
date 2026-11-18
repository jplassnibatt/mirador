package db

import (
	"errors"
	"testing"
)

func TestAuthenticateAPIKey(t *testing.T) {
	d := openTestDB(t)

	_, key, err := d.CreateAPIKey("cli")
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	ak, err := d.AuthenticateAPIKey(key)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if ak.Name != "cli" || ak.LastUsedAt == nil {
		t.Fatalf("key = %+v, want name cli and last_used_at set", ak)
	}

	// last_used_at is throttled, so immediate reuse does not rewrite it.
	first := *ak.LastUsedAt
	again, err := d.AuthenticateAPIKey(key)
	if err != nil {
		t.Fatalf("authenticate again: %v", err)
	}
	if again.LastUsedAt == nil || *again.LastUsedAt != first {
		t.Fatalf("last_used_at = %v, want unchanged %q", again.LastUsedAt, first)
	}

	if _, err := d.AuthenticateAPIKey(key + "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong key error = %v, want ErrNotFound", err)
	}
}
