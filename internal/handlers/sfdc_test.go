package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mirador/internal/db"
)

func TestGetSFTargetOrg(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "mirador.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer store.Close()
	s := &Server{store: store}

	t.Setenv("MIRADOR_SF_TARGET_ORG", "")
	if got := s.getSFTargetOrg(); got != "" {
		t.Fatalf("target org = %q, want empty when no email is saved", got)
	}

	if err := store.SetSetting(db.SettingUserEmail, "user@example.com"); err != nil {
		t.Fatalf("set email: %v", err)
	}
	if got := s.getSFTargetOrg(); got != "user@example.com" {
		t.Fatalf("target org = %q, want user@example.com", got)
	}

	t.Setenv("MIRADOR_SF_TARGET_ORG", "prod")
	if got := s.getSFTargetOrg(); got != "prod" {
		t.Fatalf("target org = %q, want env override prod", got)
	}
}

func TestSFErrorMessageMentionsLogin(t *testing.T) {
	if got := sfErrorMessage(exec.ErrNotFound, ""); !strings.Contains(got, "sf login web") {
		t.Fatalf("missing-CLI message = %q, want sf login web hint", got)
	}
	if got := sfErrorMessage(exec.ErrNotFound, "boom"); !strings.Contains(got, "sf login web") {
		t.Fatalf("error message = %q, want sf login web hint", got)
	}
}

func TestExtractCaseID(t *testing.T) {
	const id15 = "500000000000000"
	const id18 = "500000000000000AAA"
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"bare 15", id15, id15},
		{"bare 18", id18, id18},
		{"lightning url", "https://x.lightning.force.com/lightning/r/Case/" + id18 + "/view", id18},
		{"classic url", "https://x.my.salesforce.com/" + id15, id15},
		{"markdown with url", "[My Case](https://x.lightning.force.com/lightning/r/Case/" + id18 + "/view)", id18},
		{"markdown link text is id", "[" + id18 + "](https://x.lightning.force.com/lightning/r/Case/" + id18 + "/view)", id18},
		{"markdown from ticket with case", "[00866951](https://pagerduty.lightning.force.com/lightning/r/Case/500V400001kcYwwIAa/view)", "500V400001kcYwwIAa"},
		{"account url is not a case", "https://pagerduty.lightning.force.com/lightning/r/Account/001E0000016qGwaIAE/view", ""},
		{"id glued to other letters", "x500V400001kcYwwIAay", ""},
		{"no case id", "not a case", ""},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		if got := extractCaseID(tc.in); got != tc.want {
			t.Errorf("%s: extractCaseID(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestRequireSFDCCaseID(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "mirador.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer store.Close()
	category, err := store.CreateCategory("Work", "#3b82f6", 0, false)
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	s := &Server{store: store}

	const caseLink = "[00866951](https://pagerduty.lightning.force.com/lightning/r/Case/500V400001kcYwwIAa/view)"

	newAccount := func(name, sfdc string) db.Account {
		t.Helper()
		account, err := store.CreateAccount(category.ID, name, sfdc, "", "", "", "", "", "", "", nil, "", "", nil)
		if err != nil {
			t.Fatalf("create account %q: %v", name, err)
		}
		return account
	}
	newCase := func(accountID int64, ticket, details string) db.Case {
		t.Helper()
		caseRow, err := store.CreateCase(accountID, "Follow up", ticket, details, "2030-01-02", "")
		if err != nil {
			t.Fatalf("create case: %v", err)
		}
		return caseRow
	}

	cases := []struct {
		name       string
		caseRow    db.Case
		wantID     string
		wantStatus int
		wantBody   string
	}{
		{
			name:    "case link in ticket",
			caseRow: newCase(newAccount("Acme", "").ID, caseLink, ""),
			wantID:  "500V400001kcYwwIAa",
		},
		{
			name:    "case link in details",
			caseRow: newCase(newAccount("Beta", "").ID, "", "related to "+caseLink),
			wantID:  "500V400001kcYwwIAa",
		},
		{
			name:       "account link is not a case",
			caseRow:    newCase(newAccount("Gamma", "https://pagerduty.lightning.force.com/lightning/r/Account/001E0000016qGwaIAE/view").ID, "", ""),
			wantStatus: http.StatusBadRequest,
			wantBody:   "could not extract Case ID",
		},
		{
			name:       "no sfdc fields at all",
			caseRow:    newCase(newAccount("Delta", "").ID, "", ""),
			wantStatus: http.StatusBadRequest,
			wantBody:   "has no SFDC Case ID",
		},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		got, ok := s.requireSFDCCaseID(w, tc.caseRow.ID)
		if tc.wantID != "" {
			if !ok || got != tc.wantID {
				t.Errorf("%s: got (%q, %v), want (%q, true)", tc.name, got, ok, tc.wantID)
			}
			if w.Body.Len() != 0 {
				t.Errorf("%s: unexpected response body %q", tc.name, w.Body.String())
			}
			continue
		}
		if ok {
			t.Errorf("%s: resolved (%q), want failure", tc.name, got)
		}
		if w.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d", tc.name, w.Code, tc.wantStatus)
		}
		if !strings.Contains(w.Body.String(), tc.wantBody) {
			t.Errorf("%s: body = %q, want it to contain %q", tc.name, w.Body.String(), tc.wantBody)
		}
	}
}

func TestSFExecutable(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "sf")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake sf: %v", err)
	}

	t.Setenv("MIRADOR_SF_PATH", fake)
	if got := sfExecutable(); got != fake {
		t.Fatalf("override: sfExecutable() = %q, want %q", got, fake)
	}

	t.Setenv("MIRADOR_SF_PATH", "")
	t.Setenv("PATH", dir)
	if got := sfExecutable(); got != fake {
		t.Fatalf("PATH: sfExecutable() = %q, want %q", got, fake)
	}
}

func TestSFEnvPutsSFDirFirst(t *testing.T) {
	sf := filepath.Join(t.TempDir(), "node", "sf")
	t.Setenv("PATH", "/usr/bin:/bin")

	env := sfEnv(sf)
	var gotPath string
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			if gotPath != "" {
				t.Fatalf("duplicate PATH entries in %v", env)
			}
			gotPath = strings.TrimPrefix(entry, "PATH=")
		}
	}
	want := filepath.Dir(sf) + string(os.PathListSeparator) + "/usr/bin:/bin"
	if gotPath != want {
		t.Fatalf("PATH = %q, want %q", gotPath, want)
	}
}
