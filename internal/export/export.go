// Package export implements Mirador's versioned JSON export and import.
//
// The file carries format_version=1. IDs in the file are local to the file;
// import builds a mapping to database IDs, which makes the format portable
// between machines.
package export

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"mirador/internal/db"
)

// FormatVersion is the current export format version.
const FormatVersion = 1

// Sections selects which record types are exported or imported.
// A nil or empty map means all sections.
type Sections map[string]bool

var validSections = map[string]bool{
	"categories": true,
	"tags":       true,
	"accounts":   true,
	"cases":      true,
}

// ParseSections parses a comma-separated section list like
// "categories,tags,accounts,cases". Empty or omitted means all sections.
// Unknown section names return an error.
func ParseSections(s string) (Sections, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	sections := make(Sections)
	for _, part := range strings.Split(s, ",") {
		name := strings.TrimSpace(strings.ToLower(part))
		if name == "" {
			continue
		}
		if !validSections[name] {
			return nil, fmt.Errorf("%w: unknown section %q", db.ErrInvalid, name)
		}
		sections[name] = true
	}
	return sections, nil
}

// has reports whether a section is selected. Nil means all sections.
func (s Sections) has(section string) bool {
	if s == nil {
		return true
	}
	return s[section]
}

const defaultColor = "#6b7280"

var hexColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// Bundle is the in-memory form of an export.
type Bundle struct {
	Categories  []db.Category
	Tags        []db.Tag
	Accounts    []db.Account
	Cases       []db.Case
	AccountTags map[int64][]string
}

// Load reads all requested rows from the database.
func Load(d *db.DB, includeDeleted bool, sections Sections) (Bundle, error) {
	var categories []db.Category
	var err error

	if sections.has("categories") {
		categories, err = d.ListCategories(includeDeleted)
		if err != nil {
			return Bundle{}, err
		}
	}
	var tags []db.Tag
	if sections.has("tags") {
		tags, err = d.ListTags(includeDeleted)
		if err != nil {
			return Bundle{}, err
		}
	}
	var accounts []db.Account
	if sections.has("accounts") {
		accounts, err = d.ListAccounts(db.AccountFilter{IncludeDeleted: includeDeleted})
		if err != nil {
			return Bundle{}, err
		}
	}
	var cases []db.Case
	if sections.has("cases") {
		cases, err = d.ListCases(db.CaseFilter{IncludeDeleted: includeDeleted})
		if err != nil {
			return Bundle{}, err
		}
	}
	accountTags, err := d.AllAccountTags()
	if err != nil {
		return Bundle{}, err
	}
	return Bundle{
		Categories:  categories,
		Tags:        tags,
		Accounts:    accounts,
		Cases:       cases,
		AccountTags: accountTags,
	}, nil
}

// ExportJSON reads and renders a complete JSON export.
func ExportJSON(d *db.DB, includeDeleted bool, sections Sections) ([]byte, error) {
	bundle, err := Load(d, includeDeleted, sections)
	if err != nil {
		return nil, err
	}
	return JSON(bundle, sections)
}

// JSON renders a bundle as JSON.
func JSON(bundle Bundle, sections Sections) ([]byte, error) {
	type exportBundle struct {
		FormatVersion int            `json:"format_version"`
		Categories    *[]db.Category `json:"categories,omitempty"`
		Tags          *[]db.Tag      `json:"tags,omitempty"`
		Accounts      *[]db.Account  `json:"accounts,omitempty"`
		Cases         *[]db.Case     `json:"cases,omitempty"`
	}
	b := exportBundle{
		FormatVersion: FormatVersion,
	}
	if sections.has("categories") {
		b.Categories = &bundle.Categories
	}
	if sections.has("tags") {
		b.Tags = &bundle.Tags
	}
	if sections.has("accounts") {
		b.Accounts = &bundle.Accounts
	}
	if sections.has("cases") {
		b.Cases = &bundle.Cases
	}
	return json.MarshalIndent(b, "", "  ")
}

// ImportJSON imports all data from a JSON reader.
func ImportJSON(d *db.DB, r io.Reader, conflict string, sections Sections) (ImportResult, error) {
	var imp jsonImport
	if err := json.NewDecoder(r).Decode(&imp); err != nil {
		return ImportResult{}, fmt.Errorf("%w: invalid JSON: %v", db.ErrInvalid, err)
	}
	if imp.FormatVersion != FormatVersion {
		return ImportResult{}, fmt.Errorf("%w: unsupported format version %d, want %d", db.ErrInvalid, imp.FormatVersion, FormatVersion)
	}
	// Child rows reference parents by file-local ID; without the parent section
	// those IDs resolve to 0 and the insert fails on a foreign key. Reject the
	// combination up front with a message the UI can show.
	if sections.has("accounts") && !sections.has("categories") {
		return ImportResult{}, fmt.Errorf("%w: importing accounts requires the categories section", db.ErrInvalid)
	}
	if sections.has("cases") && !sections.has("accounts") {
		return ImportResult{}, fmt.Errorf("%w: importing cases requires the accounts section", db.ErrInvalid)
	}

	result := ImportResult{}

	err := d.WithTx(func(tx *sql.Tx) error {
		catIDMap := make(map[int64]int64)
		tagIDMap := make(map[int64]int64)
		acctIDMap := make(map[int64]int64)

		// 1. Categories
		for _, c := range imp.Categories {
			if !sections.has("categories") {
				break
			}
			newID, err := importCategoryJSON(tx, c, conflict)
			if err != nil {
				return err
			}
			catIDMap[c.ID] = newID
			result.Categories++
		}

		// 2. Tags
		for _, t := range imp.Tags {
			if !sections.has("tags") {
				break
			}
			newID, err := importTagJSON(tx, t, conflict)
			if err != nil {
				return err
			}
			tagIDMap[t.ID] = newID
			result.Tags++
		}

		// 3. Accounts
		for _, a := range imp.Accounts {
			if !sections.has("accounts") {
				break
			}
			newID, err := importAccountJSON(tx, a, catIDMap[a.CategoryID], conflict, tagIDMap)
			if err != nil {
				return err
			}
			acctIDMap[a.ID] = newID
			result.Accounts++
		}

		// 4. Cases
		for _, t := range imp.Cases {
			if !sections.has("cases") {
				break
			}
			if _, err := importCaseJSON(tx, t, acctIDMap[t.AccountID], conflict); err != nil {
				return err
			}
			result.Cases++
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return result, nil
}

// jsonImport is the input structure for JSON import.
type jsonImport struct {
	FormatVersion int           `json:"format_version"`
	Categories    []db.Category `json:"categories"`
	Tags          []db.Tag      `json:"tags"`
	Accounts      []db.Account  `json:"accounts"`
	Cases         []db.Case     `json:"cases"`
}

func importCategoryJSON(tx *sql.Tx, c db.Category, conflict string) (int64, error) {
	name := strings.TrimSpace(c.Name)
	if name == "" {
		return 0, fmt.Errorf("%w: category name is required", db.ErrInvalid)
	}
	color, err := validColor(c.Color)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", db.ErrInvalid, err)
	}

	var id int64
	var deleted sql.NullString
	err = tx.QueryRow(`SELECT id, deleted_at FROM categories WHERE name = ?`, name).Scan(&id, &deleted)
	if err == sql.ErrNoRows {
		result, err := tx.Exec(`
			INSERT INTO categories(name, color, sort_order, expanded, deleted_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			name, color, c.SortOrder, c.Expanded, nullString(c.DeletedAt), c.CreatedAt, c.UpdatedAt)
		if err != nil {
			return 0, err
		}
		return result.LastInsertId()
	}
	if err != nil {
		return 0, err
	}

	// Existing category with same name
	switch conflict {
	case "override":
		if deleted.Valid {
			if _, err := tx.Exec(`UPDATE categories SET deleted_at = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(`UPDATE categories SET name = ?, color = ?, sort_order = ?, expanded = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, name, color, c.SortOrder, c.Expanded, id); err != nil {
			return 0, err
		}
		return id, nil
	case "duplicate":
		result, err := tx.Exec(`
			INSERT INTO categories(name, color, sort_order, expanded, deleted_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			name+" (imported)", color, c.SortOrder, c.Expanded, nullString(c.DeletedAt), c.CreatedAt, c.UpdatedAt)
		if err != nil {
			return 0, err
		}
		return result.LastInsertId()
	default:
		return 0, fmt.Errorf("%w: conflict must be override or duplicate", db.ErrInvalid)
	}
}

func importTagJSON(tx *sql.Tx, t db.Tag, conflict string) (int64, error) {
	name := strings.TrimSpace(t.Name)
	if name == "" {
		return 0, fmt.Errorf("%w: tag name is required", db.ErrInvalid)
	}
	color, err := validColor(t.Color)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", db.ErrInvalid, err)
	}

	var id int64
	var deleted sql.NullString
	err = tx.QueryRow(`SELECT id, deleted_at FROM tags WHERE name = ?`, name).Scan(&id, &deleted)
	if err == sql.ErrNoRows {
		result, err := tx.Exec(`
			INSERT INTO tags(name, color, deleted_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?)`,
			name, color, nullString(t.DeletedAt), t.CreatedAt, t.UpdatedAt)
		if err != nil {
			return 0, err
		}
		return result.LastInsertId()
	}
	if err != nil {
		return 0, err
	}

	switch conflict {
	case "override":
		if deleted.Valid {
			if _, err := tx.Exec(`UPDATE tags SET deleted_at = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(`UPDATE tags SET color = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, color, id); err != nil {
			return 0, err
		}
		return id, nil
	case "duplicate":
		result, err := tx.Exec(`
			INSERT INTO tags(name, color, deleted_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?)`,
			name+" (imported)", color, nullString(t.DeletedAt), t.CreatedAt, t.UpdatedAt)
		if err != nil {
			return 0, err
		}
		return result.LastInsertId()
	default:
		return 0, fmt.Errorf("%w: conflict must be override or duplicate", db.ErrInvalid)
	}
}

func importAccountJSON(tx *sql.Tx, a db.Account, categoryID int64, conflict string, tagIDMap map[int64]int64) (int64, error) {
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return 0, fmt.Errorf("%w: account name is required", db.ErrInvalid)
	}

	var id int64
	var deleted sql.NullString
	var err error
	err = tx.QueryRow(`SELECT id, deleted_at FROM accounts WHERE category_id = ? AND name = ?`, categoryID, name).Scan(&id, &deleted)
	if err == sql.ErrNoRows {
		result, err := tx.Exec(`
			INSERT INTO accounts(category_id, name, sfdc, subdomain, csm_name, csm_link, ae_name, ae_link, chatapp_channel, arr, churn_risk, renewal_date, notes, deleted_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			categoryID, name, nullString(&a.SFDC), nullString(&a.Subdomain), nullString(&a.CSMName), nullString(&a.CSMLink), nullString(&a.AEName), nullString(&a.AELink), nullString(&a.SlackChannel), nullString(&a.Arr), nullBool(a.ChurnRisk), nullString(&a.RenewalDate), nullString(&a.Notes), nullString(a.DeletedAt), a.CreatedAt, a.UpdatedAt)
		if err != nil {
			return 0, err
		}
		id, err = result.LastInsertId()
		if err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	} else {
		// Existing account with same name
		switch conflict {
		case "override":
			if deleted.Valid {
				if _, err := tx.Exec(`UPDATE accounts SET deleted_at = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id); err != nil {
					return 0, err
				}
			}
			if _, err := tx.Exec(`UPDATE accounts SET sfdc = ?, subdomain = ?, csm_name = ?, csm_link = ?, ae_name = ?, ae_link = ?, chatapp_channel = ?, arr = ?, churn_risk = ?, renewal_date = ?, notes = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
				nullString(&a.SFDC), nullString(&a.Subdomain), nullString(&a.CSMName), nullString(&a.CSMLink), nullString(&a.AEName), nullString(&a.AELink), nullString(&a.SlackChannel), nullString(&a.Arr), nullBool(a.ChurnRisk), nullString(&a.RenewalDate), nullString(&a.Notes), id); err != nil {
				return 0, err
			}
		case "duplicate":
			result, err := tx.Exec(`
				INSERT INTO accounts(category_id, name, sfdc, subdomain, csm_name, csm_link, ae_name, ae_link, chatapp_channel, arr, churn_risk, renewal_date, notes, deleted_at, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				categoryID, name+" (imported)", nullString(&a.SFDC), nullString(&a.Subdomain), nullString(&a.CSMName), nullString(&a.CSMLink), nullString(&a.AEName), nullString(&a.AELink), nullString(&a.SlackChannel), nullString(&a.Arr), nullBool(a.ChurnRisk), nullString(&a.RenewalDate), nullString(&a.Notes), nullString(a.DeletedAt), a.CreatedAt, a.UpdatedAt)
			if err != nil {
				return 0, err
			}
			id, err = result.LastInsertId()
			if err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("%w: conflict must be override or duplicate", db.ErrInvalid)
		}
	}

	// Recreate account_tags (for both new and existing accounts)
	_, err = tx.Exec(`DELETE FROM account_tags WHERE account_id = ?`, id)
	if err != nil {
		return 0, err
	}
	for _, tag := range a.Tags {
		newTagID, ok := tagIDMap[tag.ID]
		if !ok {
			// Tag not imported; try to find by name
			var foundID int64
			err := tx.QueryRow(`SELECT id FROM tags WHERE name = ?`, tag.Name).Scan(&foundID)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return 0, err
			}
			newTagID = foundID
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO account_tags(account_id, tag_id) VALUES (?, ?)`, id, newTagID); err != nil {
			return 0, err
		}
	}

	return id, nil
}

func importCaseJSON(tx *sql.Tx, t db.Case, accountID int64, conflict string) (int64, error) {
	// Override updates a case with the same account, title and due date instead
	// of appending a duplicate. Duplicate mode always inserts.
	if conflict == "override" {
		var id int64
		err := tx.QueryRow(`
			SELECT id FROM cases
			WHERE account_id = ? AND title = ? AND due_date IS ?`,
			accountID, t.Title, nullString(&t.DueDate)).Scan(&id)
		if err == nil {
			_, err = tx.Exec(`
				UPDATE cases SET ticket = ?, notes = ?, completed = ?, completed_at = ?,
					sort_order = ?, deleted_at = ?, sfdc_case_id = ?, updated_at = CURRENT_TIMESTAMP
				WHERE id = ?`,
				nullString(&t.Ticket), nullString(&t.Details), toInt(t.Completed),
				nullString(t.CompletedAt), t.SortOrder, nullString(t.DeletedAt),
				nullString(&t.SFDCCaseID), id)
			if err != nil {
				return 0, err
			}
			return id, importCaseNotes(tx, id, t.Notes)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}

	result, err := tx.Exec(`
		INSERT INTO cases(account_id, title, ticket, notes, due_date, completed, completed_at, sort_order, deleted_at, created_at, updated_at, sfdc_case_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		accountID, t.Title, nullString(&t.Ticket), nullString(&t.Details), nullString(&t.DueDate), toInt(t.Completed), nullString(t.CompletedAt), t.SortOrder, nullString(t.DeletedAt), t.CreatedAt, t.UpdatedAt, nullString(&t.SFDCCaseID))
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, importCaseNotes(tx, id, t.Notes)
}

// importCaseNotes restores the timestamped notes of an imported case. Notes
// carry file-local IDs, so they are matched by text and timestamp: re-importing
// the same file adds nothing instead of duplicating every note.
func importCaseNotes(tx *sql.Tx, caseID int64, notes []db.CaseNote) error {
	for _, n := range notes {
		if _, err := tx.Exec(`
			INSERT INTO case_notes(case_id, note, created_at)
			SELECT ?, ?, COALESCE(NULLIF(?, ''), CURRENT_TIMESTAMP)
			WHERE NOT EXISTS (
				SELECT 1 FROM case_notes
				WHERE case_id = ? AND note = ? AND created_at = COALESCE(NULLIF(?, ''), CURRENT_TIMESTAMP)
			)`,
			caseID, n.Note, n.CreatedAt, caseID, n.Note, n.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func toInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ImportResult reports how many records were written.
type ImportResult struct {
	Categories int `json:"categories"`
	Tags       int `json:"tags"`
	Accounts   int `json:"accounts"`
	Cases      int `json:"cases"`
}

func validColor(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultColor, nil
	}
	if !hexColorPattern.MatchString(value) {
		return "", fmt.Errorf("invalid color %q", value)
	}
	return strings.ToLower(value), nil
}

func nullString(value *string) any {
	if value == nil {
		return nil
	}
	if strings.TrimSpace(*value) == "" {
		return nil
	}
	return *value
}

func nullBool(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}
