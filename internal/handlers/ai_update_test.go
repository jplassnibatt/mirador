package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mirador/internal/db"
)

func TestAccountAIUpdatedHeader(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID,
		"name":        "Acme",
	})
	if account.AIUpdatedAt != nil {
		t.Fatalf("new account ai_updated_at = %q, want nil", *account.AIUpdatedAt)
	}

	path := fmt.Sprintf("/api/v1/accounts/%d", account.ID)

	// A human edit (no header) leaves the AI marker unset.
	putAccount(t, api, path, nil, "Acme Human")
	if got := getAccount(t, api, path); got.AIUpdatedAt != nil {
		t.Fatalf("human update set ai_updated_at = %q, want nil", *got.AIUpdatedAt)
	}

	// The Mirador-Ai header marks the write as AI-originated.
	putAccount(t, api, path, map[string]string{"Mirador-Ai": "1"}, "Acme AI")
	if got := getAccount(t, api, path); got.AIUpdatedAt == nil || *got.AIUpdatedAt == "" {
		t.Fatal("ai_updated_at not set after Mirador-Ai update")
	}

	// A later human edit keeps the last AI update marker.
	putAccount(t, api, path, nil, "Acme Again")
	if got := getAccount(t, api, path); got.AIUpdatedAt == nil || *got.AIUpdatedAt == "" {
		t.Fatal("human update cleared ai_updated_at")
	}
}

func TestListAccountsAIStale(t *testing.T) {
	api, store := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	create := func(name string) db.Account {
		return createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
			"category_id": category.ID,
			"name":        name,
		})
	}
	never := create("StaleNever")
	fresh := create("StaleFresh")
	old := create("StaleOld")

	if err := store.MarkAccountAIUpdated(fresh.ID); err != nil {
		t.Fatalf("mark fresh account: %v", err)
	}
	if err := store.MarkAccountAIUpdated(old.ID); err != nil {
		t.Fatalf("mark old account: %v", err)
	}
	if _, err := store.SQL().Exec(
		`UPDATE accounts SET ai_updated_at = datetime('now', '-60 days') WHERE id = ?`, old.ID); err != nil {
		t.Fatalf("backdate old account: %v", err)
	}

	resp := api.jsonRequest(http.MethodGet, "/api/v1/accounts?ai_stale=30", nil, http.StatusOK)
	var accounts []db.Account
	decode(t, resp.Body, &accounts)
	resp.Body.Close()
	got := make(map[string]bool, len(accounts))
	for _, account := range accounts {
		got[account.Name] = true
	}
	if !got[never.Name] || !got[old.Name] || got[fresh.Name] {
		t.Fatalf("stale accounts = %v, want %q and %q but not %q", got, never.Name, old.Name, fresh.Name)
	}

	status, page := api.page("/?ai_stale=30")
	if status != http.StatusOK {
		t.Fatalf("GET /?ai_stale=30 status = %d, want 200", status)
	}
	if !strings.Contains(page, old.Name) || strings.Contains(page, fresh.Name) {
		t.Fatalf("stale page filter did not show %q / hide %q", old.Name, fresh.Name)
	}
}

func putAccount(t *testing.T, api *testAPI, path string, headers map[string]string, name string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		t.Fatalf("encode account body: %v", err)
	}
	resp := api.request(http.MethodPut, path, body, headers)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT %s status = %d, want 200; body: %s", path, resp.StatusCode, readBody(t, resp.Body))
	}
}

func getAccount(t *testing.T, api *testAPI, path string) db.Account {
	t.Helper()
	resp := api.jsonRequest(http.MethodGet, path, nil, http.StatusOK)
	defer resp.Body.Close()
	var account db.Account
	decode(t, resp.Body, &account)
	return account
}
