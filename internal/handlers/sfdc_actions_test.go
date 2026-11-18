package handlers_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mirador/internal/db"
)

// fakeSF logs every argument of every sf invocation, one per line, and answers
// "sf org display --json" with an API version.
func fakeSF(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "sf.log")
	script := filepath.Join(dir, "sf")
	body := `#!/bin/sh
{
  echo "CMD"
  for a in "$@"; do printf '%s\n' "$a"; done
  echo "END"
} >> "$MIRADOR_TEST_SF_LOG"
if [ "$1" = "org" ] && [ "$2" = "display" ]; then
  printf '{"status":0,"result":{"apiVersion":"62.0"}}\n'
fi
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake sf: %v", err)
	}
	t.Setenv("MIRADOR_SF_PATH", script)
	t.Setenv("MIRADOR_SF_TARGET_ORG", "user@example.com")
	t.Setenv("MIRADOR_TEST_SF_LOG", logPath)
	return logPath
}

func sfLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read sf log: %v", err)
	}
	return string(data)
}

func newSFDCCase(t *testing.T, store *db.DB) db.Case {
	t.Helper()
	category, err := store.CreateCategory("Work", "#3b82f6", 0, false)
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	account, err := store.CreateAccount(category.ID, "Acme", "", "", "", "", "", "", "", "", nil, "", "", nil)
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	caseRow, err := store.CreateCase(account.ID, "Case one", "", "", "2030-01-02", "500V400000wyfYLIAY")
	if err != nil {
		t.Fatalf("create case: %v", err)
	}
	return caseRow
}

func TestSFDCRejectSendsFreeTextReason(t *testing.T) {
	logPath := fakeSF(t)
	api, store := newTestAPI(t)
	caseRow := newSFDCCase(t, store)

	const reason = `Can't reproduce; still waiting on the "customer"`
	resp := api.jsonRequest(http.MethodPost, fmt.Sprintf("/api/v1/cases/%d/sfdc-reject", caseRow.ID),
		map[string]string{"reason": reason}, http.StatusOK)
	resp.Body.Close()

	log := sfLog(t, logPath)
	if strings.Contains(log, "data update record") {
		t.Fatalf("reject still uses the --values tokenizer:\n%s", log)
	}
	for _, want := range []string{
		"\napi\nrequest\nrest\n",
		"\n/services/data/v62.0/sobjects/Case/500V400000wyfYLIAY\n",
		"\nPATCH\n",
		`Can't reproduce; still waiting on the \"customer\"`,
		`"Rejected_Reason__c":"Other"`,
		`"Status":"Rejected"`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("sf invocation missing %q:\n%s", want, log)
		}
	}
}

func TestSFDCInternalPostSendsFreeTextBody(t *testing.T) {
	logPath := fakeSF(t)
	api, store := newTestAPI(t)
	caseRow := newSFDCCase(t, store)

	const post = `Customer's "urgent" note; still waiting`
	resp := api.jsonRequest(http.MethodPost, fmt.Sprintf("/api/v1/cases/%d/sfdc-internal-post", caseRow.ID),
		map[string]string{"internal_post": post}, http.StatusOK)
	resp.Body.Close()

	log := sfLog(t, logPath)
	if strings.Contains(log, "data create record") {
		t.Fatalf("internal post still uses the --values tokenizer:\n%s", log)
	}
	for _, want := range []string{
		"\napi\nrequest\nrest\n",
		"\n/services/data/v62.0/sobjects/CaseComment\n",
		"\nPOST\n",
		`Customer's \"urgent\" note; still waiting`,
		`"ParentId":"500V400000wyfYLIAY"`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("sf invocation missing %q:\n%s", want, log)
		}
	}
}
