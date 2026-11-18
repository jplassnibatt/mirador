package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"mirador/internal/db"
)

func openTestDB(t *testing.T, name string) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), name+".db"))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	return d
}

type seed struct {
	category      db.Category
	deletedCat    db.Category
	tagA          db.Tag
	tagB          db.Tag
	unusedTag     db.Tag
	account       db.Account
	otherAccount  db.Account
	deletedAcct   db.Account
	activeCase    db.Case
	completedCase db.Case
	deletedCase   db.Case
	archivedCase  db.Case
}

func seedDatabase(t *testing.T, d *db.DB) seed {
	t.Helper()
	var s seed
	var err error

	s.category, err = d.CreateCategory("Work", "#3b82f6", 0, true)
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	s.deletedCat, err = d.CreateCategory("Old", "#111111", 1, false)
	if err != nil {
		t.Fatalf("create deleted category: %v", err)
	}
	if err := d.SoftDeleteCategory(s.deletedCat.ID); err != nil {
		t.Fatalf("soft delete category: %v", err)
	}
	s.tagA, err = d.CreateTag("Urgent", "#ff0000")
	if err != nil {
		t.Fatalf("create tag A: %v", err)
	}
	s.tagB, err = d.CreateTag("Waiting", "#00ff00")
	if err != nil {
		t.Fatalf("create tag B: %v", err)
	}
	s.unusedTag, err = d.CreateTag("Unused", "#0000ff")
	if err != nil {
		t.Fatalf("create unused tag: %v", err)
	}

	s.account, err = d.CreateAccount(s.category.ID, "Acme", "https://acme.example", "phone", "", "", "email", "", "", "", nil, "2031-03-15", "Line one\nLine two", []int64{s.tagA.ID, s.tagB.ID})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	s.otherAccount, err = d.CreateAccount(s.category.ID, "Beta", "", "", "", "", "", "", "", "", nil, "", "Line two", []int64{s.tagB.ID})
	if err != nil {
		t.Fatalf("create other account: %v", err)
	}
	s.deletedAcct, err = d.CreateAccount(s.category.ID, "Gone", "", "", "", "", "", "", "", "", nil, "", "archived", []int64{s.tagA.ID})
	if err != nil {
		t.Fatalf("create deleted account: %v", err)
	}

	s.activeCase, err = d.CreateCase(s.account.ID, "Active case", "", "active notes", "2030-01-02", "")
	if err != nil {
		t.Fatalf("create active case: %v", err)
	}
	s.completedCase, err = d.CreateCase(s.account.ID, "Completed case", "", "done notes", "2030-01-03", "")
	if err != nil {
		t.Fatalf("create completed case: %v", err)
	}
	s.completedCase, err = d.UpdateCase(s.completedCase.ID, s.completedCase.Title, s.completedCase.Ticket, s.completedCase.Details, s.completedCase.DueDate, true)
	if err != nil {
		t.Fatalf("complete case: %v", err)
	}
	s.deletedCase, err = d.CreateCase(s.otherAccount.ID, "Deleted case", "", "delete me", "2030-01-04", "")
	if err != nil {
		t.Fatalf("create deleted case: %v", err)
	}
	if err := d.SoftDeleteCase(s.deletedCase.ID); err != nil {
		t.Fatalf("soft delete case: %v", err)
	}
	s.archivedCase, err = d.CreateCase(s.deletedAcct.ID, "Archived with account", "", "", "2030-01-05", "")
	if err != nil {
		t.Fatalf("create archived case: %v", err)
	}
	if err := d.SoftDeleteAccount(s.deletedAcct.ID); err != nil {
		t.Fatalf("soft delete account: %v", err)
	}
	return s
}

func TestJSONRoundTrip(t *testing.T) {
	source := openTestDB(t, "source")
	seedDatabase(t, source)

	data, err := ExportJSON(source, true, nil)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	var exported struct {
		FormatVersion int           `json:"format_version"`
		Categories    []db.Category `json:"categories"`
		Tags          []db.Tag      `json:"tags"`
		Accounts      []db.Account  `json:"accounts"`
		Cases         []db.Case     `json:"cases"`
	}
	if err := json.Unmarshal(data, &exported); err != nil {
		t.Fatalf("parse export: %v", err)
	}
	if exported.FormatVersion != FormatVersion {
		t.Fatalf("format_version = %d, want %d", exported.FormatVersion, FormatVersion)
	}
	// headerless JSON: count records directly
	if len(exported.Categories) != 2 || len(exported.Tags) != 3 || len(exported.Accounts) != 3 || len(exported.Cases) != 4 {
		t.Fatalf("export counts = %d/%d/%d/%d, want 2/3/3/4", len(exported.Categories), len(exported.Tags), len(exported.Accounts), len(exported.Cases))
	}
	// Check tags are embedded on accounts
	acme := findAccountInSlice(exported.Accounts, "Acme")
	if acme == nil {
		t.Fatal("acme account not found in export")
	}
	if len(acme.Tags) != 2 || acme.Tags[0].Name != "Urgent" || acme.Tags[1].Name != "Waiting" {
		t.Fatalf("acme tags = %+v", acme.Tags)
	}
	if acme.RenewalDate != "2031-03-15" {
		t.Fatalf("acme renewal date = %q, want 2031-03-15", acme.RenewalDate)
	}

	target := openTestDB(t, "target")
	result, err := ImportJSON(target, bytes.NewReader(data), "duplicate", nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	want := ImportResult{Categories: 2, Tags: 3, Accounts: 3, Cases: 4}
	if result != want {
		t.Fatalf("import result = %+v, want %+v", result, want)
	}

	// Verify round-trip data integrity
	categories, err := target.ListCategories(false)
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	if len(categories) != 1 || categories[0].Name != "Work" || !categories[0].Expanded {
		t.Fatalf("active categories = %+v, want one expanded Work", categories)
	}

	allCategories, err := target.ListCategories(true)
	if err != nil {
		t.Fatalf("list all categories: %v", err)
	}
	if len(allCategories) != 2 {
		t.Fatalf("all categories = %d, want 2", len(allCategories))
	}

	tags, err := target.ListTags(false)
	if err != nil {
		t.Fatalf("list tags: %v", err)
	}
	if len(tags) != 3 {
		t.Fatalf("tags = %d, want 3", len(tags))
	}

	accounts, err := target.ListAccounts(db.AccountFilter{})
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accounts) != 2 {
		t.Fatalf("active accounts = %d, want 2", len(accounts))
	}
	byName := map[string]db.Account{}
	for _, account := range accounts {
		byName[account.Name] = account
	}
	acme2 := byName["Acme"]
	if acme2.SFDC != "https://acme.example" || acme2.Subdomain != "phone" {
		t.Fatalf("acme info fields = %+v", acme2)
	}
	if acme2.Notes != "Line one\nLine two" {
		t.Fatalf("acme notes = %q", acme2.Notes)
	}
	if acme2.RenewalDate != "2031-03-15" {
		t.Fatalf("acme renewal date = %q, want 2031-03-15", acme2.RenewalDate)
	}
	if len(acme2.Tags) != 2 || acme2.Tags[0].Name != "Urgent" || acme2.Tags[1].Name != "Waiting" {
		t.Fatalf("acme tags = %+v", acme2.Tags)
	}

	cases, err := target.ListCases(db.CaseFilter{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("list cases: %v", err)
	}
	if len(cases) != 4 {
		t.Fatalf("cases = %d, want 4", len(cases))
	}
}

func findAccountInSlice(accounts []db.Account, name string) *db.Account {
	for i := range accounts {
		if accounts[i].Name == name {
			return &accounts[i]
		}
	}
	return nil
}

func TestJSONImportPreservesSFDCCaseID(t *testing.T) {
	data := []byte(`{
		"format_version": 1,
		"categories": [{"id": 1, "name": "Work", "color": "#3b82f6"}],
		"accounts": [{"id": 1, "category_id": 1, "name": "Acme"}],
		"cases": [{"id": 1, "account_id": 1, "title": "Case one", "due_date": "2030-01-02", "sfdc_case_id": "500V400000wyfYLIAY"}]
	}`)
	target := openTestDB(t, "target")
	if _, err := ImportJSON(target, bytes.NewReader(data), "override", nil); err != nil {
		t.Fatalf("import: %v", err)
	}
	cases, err := target.ListCases(db.CaseFilter{})
	if err != nil {
		t.Fatalf("list cases: %v", err)
	}
	if len(cases) != 1 || cases[0].SFDCCaseID != "500V400000wyfYLIAY" {
		t.Fatalf("cases = %+v, want sfdc_case_id preserved", cases)
	}
}

func TestJSONImportOverrideUpdatesMatchingCase(t *testing.T) {
	data := []byte(`{
		"format_version": 1,
		"categories": [{"id": 1, "name": "Work", "color": "#3b82f6"}],
		"accounts": [{"id": 1, "category_id": 1, "name": "Acme"}],
		"cases": [{"id": 1, "account_id": 1, "title": "Kickoff", "due_date": "2030-01-02", "details": "first"}]
	}`)
	target := openTestDB(t, "target")
	for i := 0; i < 2; i++ {
		if _, err := ImportJSON(target, bytes.NewReader(data), "override", nil); err != nil {
			t.Fatalf("import %d: %v", i, err)
		}
	}
	cases, err := target.ListCases(db.CaseFilter{})
	if err != nil {
		t.Fatalf("list cases: %v", err)
	}
	if len(cases) != 1 || cases[0].Details != "first" {
		t.Fatalf("cases = %+v, want one updated case", cases)
	}
}

func TestJSONImportSectionsRequireParents(t *testing.T) {
	target := openTestDB(t, "target")
	data := []byte(`{"format_version":1}`)
	for _, sections := range []Sections{
		{"accounts": true},
		{"cases": true},
	} {
		_, err := ImportJSON(target, bytes.NewReader(data), "override", sections)
		if !errors.Is(err, db.ErrInvalid) {
			t.Fatalf("sections %v error = %v, want ErrInvalid", sections, err)
		}
	}
}

func TestJSONImportInvalidFormat(t *testing.T) {
	target := openTestDB(t, "target")
	data := []byte(`{"format_version":99,"categories":[]}`)
	_, err := ImportJSON(target, bytes.NewReader(data), "duplicate", nil)
	if !errors.Is(err, db.ErrInvalid) {
		t.Fatalf("invalid format error = %v, want ErrInvalid", err)
	}
}

func TestJSONImportInvalidJSON(t *testing.T) {
	target := openTestDB(t, "target")
	_, err := ImportJSON(target, strings.NewReader("not json"), "duplicate", nil)
	if !errors.Is(err, db.ErrInvalid) {
		t.Fatalf("invalid json error = %v, want ErrInvalid", err)
	}
}

func TestJSONImportDefaultsColor(t *testing.T) {
	target := openTestDB(t, "target")
	data := []byte(`{"format_version":1,"categories":[{"name":"No color"}],"tags":[{"name":"No color tag"}]}`)
	if _, err := ImportJSON(target, bytes.NewReader(data), "duplicate", nil); err != nil {
		t.Fatalf("import json: %v", err)
	}
	categories, err := target.ListCategories(false)
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	if len(categories) != 1 || categories[0].Color != "#6b7280" {
		t.Fatalf("category colors = %+v, want #6b7280", categories)
	}
	tags, err := target.ListTags(false)
	if err != nil {
		t.Fatalf("list tags: %v", err)
	}
	if len(tags) != 1 || tags[0].Color != "#6b7280" {
		t.Fatalf("tag colors = %+v, want #6b7280", tags)
	}
}

func TestValidColorDefaults(t *testing.T) {
	color, err := validColor("")
	if err != nil || color != defaultColor {
		t.Fatalf("blank color = %q, %v; want %q", color, err, defaultColor)
	}
	if _, err := validColor("blue"); err == nil {
		t.Fatal("invalid color should be rejected")
	}
}

func TestJSONImportRestoresCaseNotes(t *testing.T) {
	data := []byte(`{
		"format_version": 1,
		"categories": [{"id": 1, "name": "Work", "color": "#3b82f6"}],
		"accounts": [{"id": 1, "category_id": 1, "name": "Acme"}],
		"cases": [{"id": 1, "account_id": 1, "title": "Kickoff", "due_date": "2030-01-02",
			"notes": [{"id": 7, "case_id": 1, "note": "Left voicemail", "created_at": "2026-01-02 03:04:05"}]}]
	}`)
	target := openTestDB(t, "target")
	// Override mode matches the case on the second run; notes must not duplicate.
	for i := 0; i < 2; i++ {
		if _, err := ImportJSON(target, bytes.NewReader(data), "override", nil); err != nil {
			t.Fatalf("import %d: %v", i, err)
		}
	}
	cases, err := target.ListCases(db.CaseFilter{})
	if err != nil {
		t.Fatalf("list cases: %v", err)
	}
	if len(cases) != 1 || len(cases[0].Notes) != 1 || cases[0].Notes[0].Note != "Left voicemail" {
		t.Fatalf("cases = %+v, want one case with one restored note", cases)
	}
	if cases[0].Notes[0].CreatedAt != "2026-01-02 03:04:05" {
		t.Fatalf("note created_at = %q, want exported timestamp", cases[0].Notes[0].CreatedAt)
	}
}
