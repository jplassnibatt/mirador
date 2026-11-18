package db

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador/internal/migrations"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "mirador.db"))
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

func mustCategory(t *testing.T, d *DB, name string) Category {
	t.Helper()
	category, err := d.CreateCategory(name, "#3b82f6", 0, true)
	if err != nil {
		t.Fatalf("create category %q: %v", name, err)
	}
	return category
}

func mustTag(t *testing.T, d *DB, name, color string) Tag {
	t.Helper()
	tag, err := d.CreateTag(name, color)
	if err != nil {
		t.Fatalf("create tag %q: %v", name, err)
	}
	return tag
}

func mustAccount(t *testing.T, d *DB, categoryID int64, name string, tagIDs ...int64) Account {
	t.Helper()
	sfdc := "https://example.com/" + name
	subdomain := ""
	csmName := ""
	csmLink := ""
	aeName := ""
	aeLink := ""
	slackChannel := ""
	notes := "notes for " + name
	account, err := d.CreateAccount(categoryID, name, sfdc, subdomain, csmName, csmLink, aeName, aeLink, slackChannel, "", nil, "", notes, tagIDs)
	if err != nil {
		t.Fatalf("create account %q: %v", name, err)
	}
	return account
}

func mustCase(t *testing.T, d *DB, accountID int64, title, dueDate string) Case {
	t.Helper()
	caseRow, err := d.CreateCase(accountID, title, "TICKET-"+title, "notes for "+title, dueDate, "")
	if err != nil {
		t.Fatalf("create case %q: %v", title, err)
	}
	return caseRow
}

func countRows(t *testing.T, d *DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := d.SQL().QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return count
}

func TestOpenMigratesAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "mirador.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("open fresh database: %v", err)
	}

	var version int
	if err := d.SQL().QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&version); err != nil {
		t.Fatalf("read schema version: %v", err)
	}
	if version != 1 {
		t.Fatalf("schema version = %d, want 1", version)
	}
	var userVersion int
	if err := d.SQL().QueryRow(`PRAGMA user_version`).Scan(&userVersion); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if userVersion != version {
		t.Fatalf("user_version = %d, want %d", userVersion, version)
	}
	var journalMode string
	if err := d.SQL().QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
	for _, table := range []string{"categories", "accounts", "cases", "tags", "account_tags", "case_notes", "api_keys", "settings"} {
		if got := countRows(t, d, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table); got != 1 {
			t.Errorf("table %q not created", table)
		}
	}

	category := mustCategory(t, d, "Persisted")
	if category.ID == 0 {
		t.Fatal("created category has zero id")
	}
	if err := d.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer reopened.Close()
	categories, err := reopened.ListCategories(false)
	if err != nil {
		t.Fatalf("list categories after reopen: %v", err)
	}
	if len(categories) != 1 || categories[0].Name != "Persisted" {
		t.Fatalf("categories after reopen = %+v, want one Persisted row", categories)
	}
	if rows := countRows(t, reopened, `SELECT COUNT(*) FROM schema_version`); rows != 1 {
		t.Fatalf("schema_version rows = %d, want 1 (migrations must not rerun)", rows)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "backups")); !os.IsNotExist(err) {
		t.Fatalf("fresh database should not create a backup directory, stat error = %v", err)
	}
}

func TestBackupCopiesDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mirador.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer d.Close()
	mustCategory(t, d, "Before backup")

	if err := d.backup(); err != nil {
		t.Fatalf("backup: %v", err)
	}
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(path), "backups", "mirador-*.db"))
	if err != nil {
		t.Fatalf("find backups: %v", err)
	}
	if len(backups) != 1 {
		t.Fatalf("backup count = %d, want 1", len(backups))
	}
	copied, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(backups[0])+"?mode=ro")
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer copied.Close()
	var name string
	if err := copied.QueryRow(`SELECT name FROM categories`).Scan(&name); err != nil {
		t.Fatalf("read backup category: %v", err)
	}
	if name != "Before backup" {
		t.Fatalf("backup category = %q, want Before backup", name)
	}
}

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 7; i++ {
		name := fmt.Sprintf("mirador-20260101-00000%d.000000000.db", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("backup"), 0o600); err != nil {
			t.Fatalf("write backup: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "other.db"), []byte("keep"), 0o600); err != nil {
		t.Fatalf("write unrelated file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mirador-notes.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatalf("write unrelated note: %v", err)
	}

	if err := pruneBackups(dir, "mirador", 5); err != nil {
		t.Fatalf("prune backups: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read backup directory: %v", err)
	}
	var backups []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "mirador-") && strings.HasSuffix(name, ".db") {
			backups = append(backups, name)
		}
	}
	if len(backups) != 5 {
		t.Fatalf("backups after prune = %d, want 5", len(backups))
	}
	if _, err := os.Stat(filepath.Join(dir, "mirador-20260101-000000.000000000.db")); !os.IsNotExist(err) {
		t.Fatalf("oldest backup was not pruned, stat error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mirador-20260101-000006.000000000.db")); err != nil {
		t.Fatalf("newest backup was pruned: %v", err)
	}
	for _, name := range []string{"other.db", "mirador-notes.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("unrelated file %q was removed: %v", name, err)
		}
	}
}

func TestCategoryAccountCaseFlow(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	otherCategory := mustCategory(t, d, "Home")

	tagA := mustTag(t, d, "Urgent", "#ff0000")
	tagB := mustTag(t, d, "Waiting", "#00ff00")
	account := mustAccount(t, d, category.ID, "Acme", tagA.ID, tagB.ID)
	otherAccount := mustAccount(t, d, otherCategory.ID, "Beta")

	if len(account.Tags) != 2 {
		t.Fatalf("account tags = %+v, want 2", account.Tags)
	}
	if account.Tags[0].Name != "Urgent" || account.Tags[1].Name != "Waiting" {
		t.Fatalf("account tags not sorted by name: %+v", account.Tags)
	}
	if account.SFDC != "https://example.com/Acme" {
		t.Fatalf("sfdc = %q", account.SFDC)
	}

	if _, err := d.CreateAccount(category.ID, "Acme", "sfdc", "subdomain", "csmName", "csmLink", "aeName", "aeLink", "slackChannel", "", nil, "", "notes", []int64{}); !IsConflict(err) {
		t.Fatalf("duplicate account name error = %v, want unique conflict", err)
	}
	if _, err := d.CreateCategory("Work", "#000000", 0, true); !IsConflict(err) {
		t.Fatalf("duplicate category name error = %v, want unique conflict", err)
	}
	if _, err := d.CreateTag("Urgent", "#000000"); !IsConflict(err) {
		t.Fatalf("duplicate tag name error = %v, want unique conflict", err)
	}

	today := Today()
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	caseA := mustCase(t, d, account.ID, "First", today)
	caseB := mustCase(t, d, account.ID, "Second", today)
	caseC := mustCase(t, d, account.ID, "Overdue", yesterday)
	otherCase := mustCase(t, d, otherAccount.ID, "Other", today)

	if caseB.SortOrder <= caseA.SortOrder {
		t.Fatalf("second case sort order = %v, want after %v", caseB.SortOrder, caseA.SortOrder)
	}
	if caseA.Ticket != "TICKET-First" {
		t.Fatalf("case ticket = %q, want TICKET-First", caseA.Ticket)
	}
	if !caseC.Overdue {
		t.Fatalf("case due %s should be overdue", yesterday)
	}
	if caseA.Overdue {
		t.Fatal("case due today should not be overdue")
	}

	cases, err := d.ListCases(CaseFilter{})
	if err != nil {
		t.Fatalf("list cases: %v", err)
	}
	if len(cases) != 4 {
		t.Fatalf("list cases returned %d, want 4", len(cases))
	}
	if cases[0].Title != "Overdue" || cases[0].DueDate != yesterday {
		t.Fatalf("cases not sorted by due date: %+v", cases)
	}

	completed, err := d.UpdateCase(caseA.ID, caseA.Title, caseA.Ticket, caseA.Details, caseA.DueDate, true)
	if err != nil {
		t.Fatalf("complete case: %v", err)
	}
	if !completed.Completed || completed.CompletedAt == nil {
		t.Fatalf("completed case = %+v, want completed_at set", completed)
	}
	firstCompletedAt := *completed.CompletedAt

	again, err := d.UpdateCase(caseA.ID, caseA.Title, caseA.Ticket, caseA.Details, caseA.DueDate, true)
	if err != nil {
		t.Fatalf("re-save completed case: %v", err)
	}
	if again.CompletedAt == nil || *again.CompletedAt != firstCompletedAt {
		t.Fatalf("completed_at changed on re-save: %v -> %v", firstCompletedAt, again.CompletedAt)
	}

	reopened, err := d.UpdateCase(caseA.ID, caseA.Title, caseA.Ticket, caseA.Details, caseA.DueDate, false)
	if err != nil {
		t.Fatalf("uncomplete case: %v", err)
	}
	if reopened.Completed || reopened.CompletedAt != nil {
		t.Fatalf("uncompleted case = %+v, want completed_at cleared", reopened)
	}

	hidden, err := d.ListCases(CaseFilter{HideDone: true})
	if err != nil {
		t.Fatalf("list cases hiding done: %v", err)
	}
	if len(hidden) != 4 {
		t.Fatalf("hide-done returned %d, want 4", len(hidden))
	}
	completedOnly, err := d.ListCases(CaseFilter{CompletedOnly: true})
	if err != nil {
		t.Fatalf("list completed cases: %v", err)
	}
	if len(completedOnly) != 0 {
		t.Fatalf("completed filter returned %d, want 0", len(completedOnly))
	}
	overdue, err := d.ListCases(CaseFilter{Overdue: true})
	if err != nil {
		t.Fatalf("list overdue cases: %v", err)
	}
	if len(overdue) != 1 || overdue[0].ID != caseC.ID {
		t.Fatalf("overdue filter = %+v, want only case %d", overdue, caseC.ID)
	}
	byTag, err := d.ListCases(CaseFilter{TagIDs: []int64{tagA.ID}})
	if err != nil {
		t.Fatalf("list cases by tag: %v", err)
	}
	if len(byTag) != 3 {
		t.Fatalf("tag filter returned %d cases, want 3", len(byTag))
	}
	byAccount, err := d.ListCases(CaseFilter{AccountID: otherAccount.ID})
	if err != nil {
		t.Fatalf("list cases by account: %v", err)
	}
	if len(byAccount) != 1 || byAccount[0].ID != otherCase.ID {
		t.Fatalf("account filter = %+v, want only case %d", byAccount, otherCase.ID)
	}

	// Moving a case to another due date appends it to that date's section.
	moved, err := d.UpdateCase(caseB.ID, caseB.Title, "TICKET-B-moved", caseB.Details, yesterday, false)
	if err != nil {
		t.Fatalf("move case to another date: %v", err)
	}
	if moved.DueDate != yesterday || moved.SortOrder <= caseC.SortOrder {
		t.Fatalf("moved case = %+v, want appended after case with sort %v", moved, caseC.SortOrder)
	}
	if moved.Ticket != "TICKET-B-moved" {
		t.Fatalf("moved case ticket = %q, want TICKET-B-moved", moved.Ticket)
	}

	// Reorder only within the same due-date section.
	reordered, err := d.ReorderCase(caseB.ID, yesterday, caseC.SortOrder-1)
	if err != nil {
		t.Fatalf("reorder case: %v", err)
	}
	if reordered.SortOrder >= caseC.SortOrder {
		t.Fatalf("reordered sort order = %v, want before %v", reordered.SortOrder, caseC.SortOrder)
	}
	if _, err := d.ReorderCase(caseB.ID, today, 0); !errors.Is(err, ErrCrossDate) {
		t.Fatalf("cross-date reorder error = %v, want ErrCrossDate", err)
	}
	if _, err := d.ReorderCase(caseB.ID, yesterday, math.NaN()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("NaN sort order error = %v, want ErrInvalid", err)
	}

	// Deleting a tag removes it from accounts and cases.
	if err := d.DeleteTag(tagB.ID); err != nil {
		t.Fatalf("delete tag: %v", err)
	}
	account, err = d.GetAccount(account.ID, false)
	if err != nil {
		t.Fatalf("get account after tag delete: %v", err)
	}
	if len(account.Tags) != 1 || account.Tags[0].ID != tagA.ID {
		t.Fatalf("account tags after delete = %+v, want only tag %d", account.Tags, tagA.ID)
	}
	if _, err := d.GetCase(caseC.ID); err != nil {
		t.Fatalf("get case after tag delete: %v", err)
	}
}

func TestSoftDeleteCascadeAndRestore(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	tag := mustTag(t, d, "Client", "#123456")
	account := mustAccount(t, d, category.ID, "Acme", tag.ID)
	caseRow := mustCase(t, d, account.ID, "Call", "2030-01-02")

	if err := d.SoftDeleteCategory(category.ID); err != nil {
		t.Fatalf("soft delete category: %v", err)
	}
	if _, err := d.GetCategory(category.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("active category lookup error = %v, want ErrNotFound", err)
	}
	if _, err := d.GetAccount(account.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("active account lookup error = %v, want ErrNotFound", err)
	}
	if _, err := d.GetCase(caseRow.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("active case lookup error = %v, want ErrNotFound", err)
	}

	deletedCategories, err := d.ListDeletedCategories()
	if err != nil {
		t.Fatalf("list deleted categories: %v", err)
	}
	deletedAccounts, err := d.ListDeletedAccounts()
	if err != nil {
		t.Fatalf("list deleted accounts: %v", err)
	}
	deletedCases, err := d.ListDeletedCases()
	if err != nil {
		t.Fatalf("list deleted cases: %v", err)
	}
	if len(deletedCategories) != 1 || len(deletedAccounts) != 1 || len(deletedCases) != 1 {
		t.Fatalf("trash counts = %d/%d/%d, want 1/1/1", len(deletedCategories), len(deletedAccounts), len(deletedCases))
	}
	if deletedCategories[0].DeletedAt == nil || deletedAccounts[0].DeletedAt == nil || deletedCases[0].DeletedAt == nil {
		t.Fatal("cascaded rows must carry deleted_at")
	}
	if *deletedCategories[0].DeletedAt != *deletedAccounts[0].DeletedAt ||
		*deletedCategories[0].DeletedAt != *deletedCases[0].DeletedAt {
		t.Fatalf("cascade timestamps differ: category %q account %q case %q",
			*deletedCategories[0].DeletedAt, *deletedAccounts[0].DeletedAt, *deletedCases[0].DeletedAt)
	}

	if err := d.RestoreCategory(category.ID, true); err != nil {
		t.Fatalf("restore category with children: %v", err)
	}
	if _, err := d.GetCategory(category.ID, false); err != nil {
		t.Fatalf("category not restored: %v", err)
	}
	if _, err := d.GetAccount(account.ID, false); err != nil {
		t.Fatalf("account not restored with category: %v", err)
	}
	if _, err := d.GetCase(caseRow.ID); err != nil {
		t.Fatalf("case not restored with category: %v", err)
	}

	// Restore without children leaves descendants in the trash.
	if err := d.SoftDeleteCategory(category.ID); err != nil {
		t.Fatalf("soft delete category again: %v", err)
	}
	if err := d.RestoreCategory(category.ID, false); err != nil {
		t.Fatalf("restore category without children: %v", err)
	}
	if _, err := d.GetAccount(account.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("account should remain deleted, got %v", err)
	}
	if _, err := d.GetCase(caseRow.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("case should remain deleted, got %v", err)
	}
	if err := d.RestoreAccount(account.ID, true); err != nil {
		t.Fatalf("restore account with children: %v", err)
	}
	if _, err := d.GetCase(caseRow.ID); err != nil {
		t.Fatalf("case not restored with account: %v", err)
	}
	if err := d.RestoreCategory(category.ID, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("restoring an active category error = %v, want ErrConflict", err)
	}

	// Account-only cascade and restore.
	other := mustAccount(t, d, category.ID, "Beta")
	otherCase := mustCase(t, d, other.ID, "Send invoice", "2030-02-03")
	if err := d.SoftDeleteAccount(other.ID); err != nil {
		t.Fatalf("soft delete account: %v", err)
	}
	if _, err := d.GetCase(otherCase.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("case should be archived with account, got %v", err)
	}
	if err := d.RestoreAccount(other.ID, false); err != nil {
		t.Fatalf("restore account without children: %v", err)
	}
	if _, err := d.GetCase(otherCase.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("case should remain archived, got %v", err)
	}
	if err := d.RestoreCase(otherCase.ID); err != nil {
		t.Fatalf("restore case: %v", err)
	}
	if _, err := d.GetCase(otherCase.ID); err != nil {
		t.Fatalf("case not restored: %v", err)
	}
}

func TestRestoreAccountMovesToUncategorizedWhenCategoryDeleted(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	account := mustAccount(t, d, category.ID, "a11")
	mustCase(t, d, account.ID, "Call", "2030-01-02")

	// Delete the account, then its category.
	if err := d.SoftDeleteAccount(account.ID); err != nil {
		t.Fatalf("soft delete account: %v", err)
	}
	if err := d.SoftDeleteCategory(category.ID); err != nil {
		t.Fatalf("soft delete category: %v", err)
	}

	if err := d.RestoreAccount(account.ID, false); err != nil {
		t.Fatalf("restore account: %v", err)
	}

	restored, err := d.GetAccount(account.ID, false)
	if err != nil {
		t.Fatalf("get restored account: %v", err)
	}
	if restored.CategoryID == category.ID {
		t.Fatalf("account still references deleted category %d", category.ID)
	}
	uncategorized, err := d.EnsureUncategorizedCategory()
	if err != nil {
		t.Fatalf("ensure uncategorized: %v", err)
	}
	if restored.CategoryID != uncategorized.ID {
		t.Fatalf("account category_id = %d, want uncategorized %d", restored.CategoryID, uncategorized.ID)
	}
	if restored.CategoryName != "Uncategorized" {
		t.Fatalf("account category_name = %q, want Uncategorized", restored.CategoryName)
	}

	// The uncategorized category can be archived like any other category.
	// Archiving it archives its accounts too (cascade).
	if err := d.SoftDeleteCategory(uncategorized.ID); err != nil {
		t.Fatalf("soft delete uncategorized: %v", err)
	}
	// The account in uncategorized should also be archived.
	if _, err := d.GetAccount(account.ID, false); err == nil {
		t.Fatal("account in uncategorized should be archived after category archive")
	}
	// The category itself is archived.
	if _, err := d.GetCategory(uncategorized.ID, false); err == nil {
		t.Fatal("uncategorized category should be archived")
	}

	// Hard delete also works.
	if err := d.HardDeleteCategory(uncategorized.ID); err != nil {
		t.Fatalf("hard delete uncategorized: %v", err)
	}
	if _, err := d.GetCategory(uncategorized.ID, true); err == nil {
		t.Fatal("uncategorized category should be hard deleted")
	}
}

func TestHardDeleteCascades(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	tag := mustTag(t, d, "Client", "#123456")
	account := mustAccount(t, d, category.ID, "Acme", tag.ID)
	mustCase(t, d, account.ID, "Call", "2030-01-02")

	if err := d.HardDeleteCategory(category.ID); err != nil {
		t.Fatalf("hard delete category: %v", err)
	}
	for _, query := range []string{
		`SELECT COUNT(*) FROM categories`,
		`SELECT COUNT(*) FROM accounts`,
		`SELECT COUNT(*) FROM cases`,
		`SELECT COUNT(*) FROM account_tags`,
	} {
		if count := countRows(t, d, query); count != 0 {
			t.Fatalf("%s = %d after hard delete, want 0", query, count)
		}
	}
	if count := countRows(t, d, `SELECT COUNT(*) FROM tags`); count != 1 {
		t.Fatalf("tags = %d after category delete, want 1", count)
	}
}

func TestTagUsageCounts(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	tag := mustTag(t, d, "Client", "#123456")
	first := mustAccount(t, d, category.ID, "Acme", tag.ID)
	second := mustAccount(t, d, category.ID, "Beta", tag.ID)

	tags, err := d.ListTags(false)
	if err != nil {
		t.Fatalf("list tags: %v", err)
	}
	if len(tags) != 1 || tags[0].UsageCount != 2 {
		t.Fatalf("tag usage = %+v, want 2", tags)
	}
	if err := d.SoftDeleteAccount(first.ID); err != nil {
		t.Fatalf("soft delete account: %v", err)
	}
	tags, err = d.ListTags(false)
	if err != nil {
		t.Fatalf("list tags after delete: %v", err)
	}
	if tags[0].UsageCount != 1 {
		t.Fatalf("tag usage after soft delete = %d, want 1", tags[0].UsageCount)
	}
	if err := d.DeleteTag(tag.ID); err != nil {
		t.Fatalf("delete tag: %v", err)
	}
	if _, err := d.GetTag(tag.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted tag lookup error = %v, want ErrNotFound", err)
	}
	second, err = d.GetAccount(second.ID, false)
	if err != nil {
		t.Fatalf("get account after tag delete: %v", err)
	}
	if len(second.Tags) != 0 {
		t.Fatalf("account tags after tag delete = %+v, want none", second.Tags)
	}
}

func TestAccountAndCaseFieldFilters(t *testing.T) {
	d := openTestDB(t)
	churnYes := true
	churnNo := false
	work := mustCategory(t, d, "Work")
	personal := mustCategory(t, d, "Personal")
	tagHot := mustTag(t, d, "Hot", "#ff0000")
	tagCold := mustTag(t, d, "Cold", "#00ff00")

	acme, err := d.CreateAccount(work.ID, "Acme Corp", "", "", "Alice", "", "Bob", "", "", "1200", &churnYes, "", "", []int64{tagHot.ID})
	if err != nil {
		t.Fatalf("create Acme: %v", err)
	}
	beta, err := d.CreateAccount(work.ID, "Beta LLC", "", "", "Carol", "", "Bob", "", "", "2400", &churnNo, "", "", nil)
	if err != nil {
		t.Fatalf("create Beta: %v", err)
	}
	gamma, err := d.CreateAccount(personal.ID, "Gamma Inc", "", "", "Alice", "", "Dan", "", "", "3600", nil, "", "", []int64{tagCold.ID})
	if err != nil {
		t.Fatalf("create Gamma: %v", err)
	}
	archived, err := d.CreateAccount(work.ID, "Old Co", "", "", "Zed", "", "Zed", "", "", "", &churnYes, "", "", nil)
	if err != nil {
		t.Fatalf("create Old Co: %v", err)
	}
	if err := d.SoftDeleteAccount(archived.ID); err != nil {
		t.Fatalf("archive Old Co: %v", err)
	}

	renewal := mustCase(t, d, acme.ID, "Renewal call", "2030-01-02")
	invoice := mustCase(t, d, acme.ID, "Invoice follow-up", "2030-01-02")
	onboarding := mustCase(t, d, beta.ID, "Onboarding", "2030-01-02")

	accountCases := []struct {
		name   string
		filter AccountFilter
		want   []int64
	}{
		{"name substring", AccountFilter{Name: "acme"}, []int64{acme.ID}},
		{"name case-insensitive", AccountFilter{Name: "BETA"}, []int64{beta.ID}},
		{"category", AccountFilter{CategoryIDs: []int64{personal.ID}}, []int64{gamma.ID}},
		{"categories any", AccountFilter{CategoryIDs: []int64{work.ID, personal.ID}}, []int64{acme.ID, beta.ID, gamma.ID}},
		{"tag", AccountFilter{TagIDs: []int64{tagCold.ID}}, []int64{gamma.ID}},
		{"tags any", AccountFilter{TagIDs: []int64{tagHot.ID, tagCold.ID}}, []int64{acme.ID, gamma.ID}},
		{"csm", AccountFilter{CSMNames: []string{"alice"}}, []int64{acme.ID, gamma.ID}},
		{"csms any", AccountFilter{CSMNames: []string{"alice", "carol"}}, []int64{acme.ID, beta.ID, gamma.ID}},
		{"ae", AccountFilter{AENames: []string{"Bob"}}, []int64{acme.ID, beta.ID}},
		{"aes any", AccountFilter{AENames: []string{"bob", "dan"}}, []int64{acme.ID, beta.ID, gamma.ID}},
		{"churn", AccountFilter{ChurnRisks: []bool{true}}, []int64{acme.ID}},
		{"churn any", AccountFilter{ChurnRisks: []bool{true, false}}, []int64{acme.ID, beta.ID}},
		{"combined", AccountFilter{CategoryIDs: []int64{work.ID}, CSMNames: []string{"Alice"}}, []int64{acme.ID}},
	}
	for _, tc := range accountCases {
		accounts, err := d.ListAccounts(tc.filter)
		if err != nil {
			t.Fatalf("%s: list accounts: %v", tc.name, err)
		}
		if len(accounts) != len(tc.want) {
			t.Fatalf("%s: got %d accounts, want %d (%+v)", tc.name, len(accounts), len(tc.want), accounts)
		}
		for i, account := range accounts {
			if account.ID != tc.want[i] {
				t.Fatalf("%s: account %d = %d, want %d", tc.name, i, account.ID, tc.want[i])
			}
		}
	}

	caseCases := []struct {
		name   string
		filter CaseFilter
		want   []int64
	}{
		{"search account", CaseFilter{Search: "acme"}, []int64{renewal.ID, invoice.ID}},
		{"search title", CaseFilter{Search: "invoice"}, []int64{invoice.ID}},
		{"search ticket", CaseFilter{Search: "TICKET-Onboarding"}, []int64{onboarding.ID}},
		{"search notes", CaseFilter{Search: "notes for Onboarding"}, []int64{onboarding.ID}},
		{"csm", CaseFilter{CSMNames: []string{"Alice"}}, []int64{renewal.ID, invoice.ID}},
		{"csms any", CaseFilter{CSMNames: []string{"alice", "carol"}}, []int64{renewal.ID, invoice.ID, onboarding.ID}},
		{"ae", CaseFilter{AENames: []string{"Bob"}}, []int64{renewal.ID, invoice.ID, onboarding.ID}},
		{"churn", CaseFilter{ChurnRisks: []bool{true}}, []int64{renewal.ID, invoice.ID}},
		{"categories any", CaseFilter{CategoryIDs: []int64{work.ID, personal.ID}}, []int64{renewal.ID, invoice.ID, onboarding.ID}},
		{"tags any", CaseFilter{TagIDs: []int64{tagHot.ID, tagCold.ID}}, []int64{renewal.ID, invoice.ID}},
		{"combined", CaseFilter{CategoryIDs: []int64{work.ID}, Search: "invoice"}, []int64{invoice.ID}},
	}
	for _, tc := range caseCases {
		cases, err := d.ListCases(tc.filter)
		if err != nil {
			t.Fatalf("%s: list cases: %v", tc.name, err)
		}
		if len(cases) != len(tc.want) {
			t.Fatalf("%s: got %d cases, want %d (%+v)", tc.name, len(cases), len(tc.want), cases)
		}
		for i, caseRow := range cases {
			if caseRow.ID != tc.want[i] {
				t.Fatalf("%s: case %d = %d, want %d", tc.name, i, caseRow.ID, tc.want[i])
			}
		}
	}

	csmNames, err := d.ListCSMNames()
	if err != nil {
		t.Fatalf("list CSM names: %v", err)
	}
	if len(csmNames) != 2 || csmNames[0] != "Alice" || csmNames[1] != "Carol" {
		t.Fatalf("CSM names = %v, want Alice and Carol", csmNames)
	}
	aeNames, err := d.ListAENames()
	if err != nil {
		t.Fatalf("list AE names: %v", err)
	}
	if len(aeNames) != 2 || aeNames[0] != "Bob" || aeNames[1] != "Dan" {
		t.Fatalf("AE names = %v, want Bob and Dan", aeNames)
	}
}

func TestReorderNormalizesDuplicateSortOrders(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	account := mustAccount(t, d, category.ID, "Acme")
	first := mustCase(t, d, account.ID, "First", "2030-01-02")
	second := mustCase(t, d, account.ID, "Second", "2030-01-02")

	if _, err := d.SQL().Exec(`UPDATE cases SET sort_order = 0 WHERE id IN (?, ?)`, first.ID, second.ID); err != nil {
		t.Fatalf("force duplicate sort orders: %v", err)
	}
	if _, err := d.ReorderCase(first.ID, first.DueDate, 0); err != nil {
		t.Fatalf("reorder case: %v", err)
	}
	cases, err := d.ListCases(CaseFilter{AccountID: account.ID})
	if err != nil {
		t.Fatalf("list cases: %v", err)
	}
	if len(cases) != 2 {
		t.Fatalf("case count = %d, want 2", len(cases))
	}
	if cases[0].SortOrder == cases[1].SortOrder {
		t.Fatalf("duplicate sort orders remain: %v and %v", cases[0].SortOrder, cases[1].SortOrder)
	}
	if cases[0].ID != first.ID || cases[1].ID != second.ID {
		t.Fatalf("normalized order = %d,%d, want %d,%d", cases[0].ID, cases[1].ID, first.ID, second.ID)
	}
}

func TestActiveNamesCanBeReusedAfterSoftDelete(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	account := mustAccount(t, d, category.ID, "Acme")

	if err := d.SoftDeleteAccount(account.ID); err != nil {
		t.Fatalf("soft delete account: %v", err)
	}
	replacement := mustAccount(t, d, category.ID, "Acme")
	if replacement.ID == account.ID {
		t.Fatal("replacement account reused the deleted row")
	}
	if err := d.SoftDeleteCategory(category.ID); err != nil {
		t.Fatalf("soft delete category: %v", err)
	}
	replacementCategory := mustCategory(t, d, "Work")
	if replacementCategory.ID == category.ID {
		t.Fatal("replacement category reused the deleted row")
	}
}

func TestAccountCreateRollsBackOnInvalidTag(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	if _, err := d.CreateAccount(category.ID, "Acme", "sfdc", "subdomain", "csmName", "csmLink", "aeName", "aeLink", "slackChannel", "", nil, "", "notes", []int64{9999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid tag error = %v, want ErrNotFound", err)
	}
	accounts, err := d.ListAccounts(AccountFilter{})
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accounts) != 0 {
		t.Fatalf("accounts after failed create = %+v, want none", accounts)
	}

	account := mustAccount(t, d, category.ID, "Acme")
	caseRow := mustCase(t, d, account.ID, "Call", "2030-01-02")
	if err := d.SoftDeleteAccount(account.ID); err != nil {
		t.Fatalf("soft delete account: %v", err)
	}
	if _, err := d.CreateCase(account.ID, "Blocked", "", "", "2030-01-02", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("create case on deleted account error = %v, want ErrNotFound", err)
	}
	if _, err := d.GetCase(caseRow.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("archived case lookup error = %v, want ErrNotFound", err)
	}
}

func TestListAccountsSortsByName(t *testing.T) {
	d := openTestDB(t)
	work := mustCategory(t, d, "Work")
	other := mustCategory(t, d, "Play")

	beta := mustAccount(t, d, work.ID, "beta")
	alpha := mustAccount(t, d, work.ID, "Alpha")
	charlie := mustAccount(t, d, work.ID, "Charlie")
	sameOther := mustAccount(t, d, other.ID, "Same")
	sameWork := mustAccount(t, d, work.ID, "Same")

	accounts, err := d.ListAccounts(AccountFilter{})
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	want := []int64{alpha.ID, beta.ID, charlie.ID, sameOther.ID, sameWork.ID}
	if len(accounts) != len(want) {
		t.Fatalf("got %d accounts, want %d (%+v)", len(accounts), len(want), accounts)
	}
	for i, id := range want {
		if accounts[i].ID != id {
			t.Fatalf("account %d = %d (%s), want %d", i, accounts[i].ID, accounts[i].Name, id)
		}
	}
}

func TestDuplicateCaseCopiesFieldsWithoutNotes(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	account := mustAccount(t, d, category.ID, "Acme")
	source := mustCase(t, d, account.ID, "Kickoff", "2030-01-02")

	for _, note := range []string{"first note", "second note"} {
		if _, err := d.AddCaseNote(source.ID, note); err != nil {
			t.Fatalf("add note: %v", err)
		}
	}
	if _, err := d.UpdateCase(source.ID, source.Title, source.Ticket, source.Details, source.DueDate, true); err != nil {
		t.Fatalf("complete source: %v", err)
	}
	mustCase(t, d, account.ID, "Later", "2030-01-02")

	copied, err := d.DuplicateCase(source.ID)
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if copied.ID == source.ID {
		t.Fatal("duplicate reused the source id")
	}
	if copied.Title != source.Title || copied.Ticket != source.Ticket ||
		copied.Details != source.Details || copied.DueDate != source.DueDate {
		t.Fatalf("duplicate = %+v, want fields from %+v", copied, source)
	}
	if copied.Completed {
		t.Fatal("duplicate should be open, not completed")
	}
	if copied.NotesCount != 0 {
		t.Fatalf("duplicate notes = %d, want 0", copied.NotesCount)
	}
	if copied.SortOrder <= source.SortOrder {
		t.Fatalf("duplicate sort_order = %v, want after source %v", copied.SortOrder, source.SortOrder)
	}

	// The source keeps its notes and completion state.
	original, err := d.GetCase(source.ID)
	if err != nil {
		t.Fatalf("reload source: %v", err)
	}
	if !original.Completed || original.NotesCount != 2 {
		t.Fatalf("source changed after duplicate: %+v", original)
	}
}

func TestSetCaseCompletedKeepsOtherFields(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Work")
	account := mustAccount(t, d, category.ID, "Acme")
	caseRow := mustCase(t, d, account.ID, "Kickoff", "2030-01-02")

	done, err := d.SetCaseCompleted(caseRow.ID, true)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if !done.Completed || done.CompletedAt == nil {
		t.Fatalf("completed = %v, completed_at = %v, want true and set", done.Completed, done.CompletedAt)
	}
	if done.Title != caseRow.Title || done.Ticket != caseRow.Ticket ||
		done.Details != caseRow.Details || done.DueDate != caseRow.DueDate {
		t.Fatalf("fields changed: %+v, want %+v", done, caseRow)
	}

	open, err := d.SetCaseCompleted(caseRow.ID, false)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if open.Completed || open.CompletedAt != nil {
		t.Fatalf("reopened = %v, completed_at = %v, want false and nil", open.Completed, open.CompletedAt)
	}
}

func TestCaseWithoutDueDate(t *testing.T) {
	d := openTestDB(t)
	category := mustCategory(t, d, "Undated")
	account := mustAccount(t, d, category.ID, "Acme")

	caseRow, err := d.CreateCase(account.ID, "Someday", "", "", "", "")
	if err != nil {
		t.Fatalf("create undated case: %v", err)
	}
	if caseRow.DueDate != "" {
		t.Fatalf("due_date = %q, want empty", caseRow.DueDate)
	}
	if caseRow.Overdue {
		t.Fatal("undated case must never be overdue")
	}

	dated, err := d.CreateCase(account.ID, "Dated work", "", "", "2030-01-02", "")
	if err != nil {
		t.Fatalf("create dated case: %v", err)
	}

	undated, err := d.ListCases(CaseFilter{NoDueDate: true})
	if err != nil {
		t.Fatalf("list undated: %v", err)
	}
	if len(undated) != 1 || undated[0].ID != caseRow.ID {
		t.Fatalf("undated filter = %+v, want only case %d", undated, caseRow.ID)
	}
	withDate, err := d.ListCases(CaseFilter{HasDueDate: true})
	if err != nil {
		t.Fatalf("list dated: %v", err)
	}
	if len(withDate) != 1 || withDate[0].ID != dated.ID {
		t.Fatalf("dated filter = %+v, want only case %d", withDate, dated.ID)
	}
	if count, err := d.CountOpenCasesWithoutDueDate(); err != nil || count != 1 {
		t.Fatalf("CountOpenCasesWithoutDueDate = %d, %v; want 1", count, err)
	}

	// Dragging inside the undated section works like a dated one.
	if _, err := d.ReorderCase(caseRow.ID, "", 5); err != nil {
		t.Fatalf("reorder undated case: %v", err)
	}
	// Moving in and out of the undated section.
	scheduled, err := d.UpdateCase(caseRow.ID, "Someday", "", "", "2030-01-02", false)
	if err != nil {
		t.Fatalf("schedule undated case: %v", err)
	}
	if scheduled.DueDate != "2030-01-02" {
		t.Fatalf("due_date = %q, want 2030-01-02", scheduled.DueDate)
	}
	cleared, err := d.UpdateCase(caseRow.ID, "Someday", "", "", "", false)
	if err != nil {
		t.Fatalf("clear due date: %v", err)
	}
	if cleared.DueDate != "" {
		t.Fatalf("due_date = %q, want empty after clearing", cleared.DueDate)
	}
}

func TestMigrationKeepsCaseNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	all, err := migrations.All()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	raw, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(path)+"?_foreign_keys=on")
	if err != nil {
		t.Fatalf("open raw database: %v", err)
	}
	seed := []string{
		all[0].SQL,
		`CREATE TABLE schema_version (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`INSERT INTO schema_version(version) VALUES (1)`,
		`INSERT INTO categories(id, name) VALUES (1, 'Work')`,
		`INSERT INTO accounts(id, category_id, name) VALUES (1, 1, 'Acme')`,
		`INSERT INTO cases(id, account_id, title, due_date) VALUES (1, 1, 'Case', '2030-01-02')`,
		`INSERT INTO case_notes(id, case_id, note) VALUES (1, 1, 'keep me')`,
	}
	for _, statement := range seed {
		if _, err := raw.Exec(statement); err != nil {
			raw.Close()
			t.Fatalf("seed v1 database: %v", err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw database: %v", err)
	}

	// Rebuilding cases must not cascade-delete case_notes.
	d, err := Open(path)
	if err != nil {
		t.Fatalf("migrate v1 database: %v", err)
	}
	defer d.Close()
	notes, err := d.ListCaseNotes(1)
	if err != nil {
		t.Fatalf("list notes after migration: %v", err)
	}
	if len(notes) != 1 || notes[0].Note != "keep me" {
		t.Fatalf("notes after migration = %+v, want the seeded note", notes)
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	raw, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatalf("open raw database: %v", err)
	}
	for _, statement := range []string{
		`CREATE TABLE schema_version (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`INSERT INTO schema_version(version) VALUES (99)`,
	} {
		if _, err := raw.Exec(statement); err != nil {
			raw.Close()
			t.Fatalf("seed future database: %v", err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw database: %v", err)
	}

	// Re-baselined or newer databases must not be silently opened.
	_, err = Open(path)
	if err == nil || !strings.Contains(err.Error(), "delete it to start fresh") {
		t.Fatalf("Open error = %v, want a schema-version error", err)
	}
}
