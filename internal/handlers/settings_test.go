package handlers_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mirador/internal/db"
)

func TestSettingsAPI(t *testing.T) {
	api, _ := newTestAPI(t)

	resp := api.jsonRequest(http.MethodGet, "/api/v1/settings", nil, http.StatusOK)
	var got struct {
		UserEmail string `json:"user_email"`
	}
	decode(t, resp.Body, &got)
	resp.Body.Close()
	if got.UserEmail != "" {
		t.Fatalf("initial user_email = %q, want empty", got.UserEmail)
	}

	resp = api.jsonRequest(http.MethodPut, "/api/v1/settings", map[string]string{"user_email": "user@example.com"}, http.StatusOK)
	decode(t, resp.Body, &got)
	resp.Body.Close()
	if got.UserEmail != "user@example.com" {
		t.Fatalf("saved user_email = %q, want user@example.com", got.UserEmail)
	}

	api.jsonRequest(http.MethodPut, "/api/v1/settings", map[string]string{"user_email": "not-an-email"}, http.StatusBadRequest)
}

func TestSFDCRequiresSavedEmail(t *testing.T) {
	t.Setenv("MIRADOR_SF_TARGET_ORG", "")
	api, _ := newTestAPI(t)

	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work", "color": "#3b82f6"})
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Acme",
	})
	caseRow := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": account.ID, "title": "Case", "due_date": "2030-01-02", "sfdc_case_id": "500V400000wyfYLIAY",
	})

	resp := api.jsonRequest(http.MethodPost, fmt.Sprintf("/api/v1/cases/%d/sfdc-complete", caseRow.ID), map[string]any{}, http.StatusBadRequest)
	defer resp.Body.Close()
	var got struct {
		Error string `json:"error"`
	}
	decode(t, resp.Body, &got)
	if !strings.Contains(got.Error, "About you") {
		t.Fatalf("error = %q, want About you hint", got.Error)
	}
}
