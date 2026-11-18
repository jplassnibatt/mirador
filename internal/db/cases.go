package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func scanCase(row interface{ Scan(dest ...any) error }) (Case, error) {
	var t Case
	var ticket, notes, dueDate, completedAt, deleted, sfdcCaseID sql.NullString
	var completed int
	err := row.Scan(
		&t.ID, &t.AccountID, &t.Title, &ticket, &notes, &dueDate,
		&completed, &completedAt, &t.SortOrder, &deleted,
		&t.CreatedAt, &t.UpdatedAt, &t.AccountName, &t.CategoryID, &t.CategoryName,
		&sfdcCaseID,
	)
	if err != nil {
		return Case{}, err
	}
	t.Ticket = stringValue(ticket)
	t.Details = stringValue(notes)
	t.DueDate = stringValue(dueDate)
	t.Completed = completed != 0
	t.CompletedAt = nullString(completedAt)
	t.DeletedAt = nullString(deleted)
	t.SFDCCaseID = stringValue(sfdcCaseID)
	t.Overdue = !t.Completed && t.DueDate != "" && t.DueDate < Today()
	return t, nil
}

func caseSelect() string {
	return `
		SELECT t.id, t.account_id, t.title, t.ticket, t.notes, t.due_date,
		       t.completed, t.completed_at, t.sort_order, t.deleted_at,
		       t.created_at, t.updated_at, a.name, c.id, c.name, t.sfdc_case_id
		FROM cases t
		JOIN accounts a ON a.id = t.account_id
		JOIN categories c ON c.id = a.category_id`
}

// ListCases returns cases ordered by due date then sort_order.
func (d *DB) ListCases(filter CaseFilter) ([]Case, error) {
	query := caseSelect()
	var conditions []string
	var args []any

	if !filter.IncludeDeleted {
		conditions = append(conditions, "t.deleted_at IS NULL", "a.deleted_at IS NULL", "c.deleted_at IS NULL")
	}
	if filter.AccountID > 0 {
		conditions = append(conditions, "t.account_id = ?")
		args = append(args, filter.AccountID)
	}
	if len(filter.CategoryIDs) > 0 {
		conditions = append(conditions, "a.category_id IN ("+placeholders(len(filter.CategoryIDs))+")")
		args = append(args, anySlice(filter.CategoryIDs)...)
	}
	if len(filter.TagIDs) > 0 {
		conditions = append(conditions, `EXISTS (
			SELECT 1 FROM account_tags at WHERE at.account_id = a.id AND at.tag_id IN (`+placeholders(len(filter.TagIDs))+`)
		)`)
		args = append(args, anySlice(filter.TagIDs)...)
	}
	if filter.Search != "" {
		like := "%" + filter.Search + "%"
		conditions = append(conditions, `(a.name LIKE ? OR t.title LIKE ? OR t.ticket LIKE ? OR t.notes LIKE ?)`)
		args = append(args, like, like, like, like)
	}
	if len(filter.CSMNames) > 0 {
		conditions = append(conditions, "a.csm_name COLLATE NOCASE IN ("+placeholders(len(filter.CSMNames))+")")
		args = append(args, anySlice(filter.CSMNames)...)
	}
	if len(filter.AENames) > 0 {
		conditions = append(conditions, "a.ae_name COLLATE NOCASE IN ("+placeholders(len(filter.AENames))+")")
		args = append(args, anySlice(filter.AENames)...)
	}
	if len(filter.ChurnRisks) > 0 {
		conditions = append(conditions, "a.churn_risk IN ("+placeholders(len(filter.ChurnRisks))+")")
		args = append(args, anySlice(filter.ChurnRisks)...)
	}
	if filter.HideDone {
		conditions = append(conditions, "t.completed = 0")
	}
	if filter.CompletedOnly {
		conditions = append(conditions, "t.completed = 1")
	}
	if filter.Overdue {
		conditions = append(conditions, "t.completed = 0", "t.due_date < ?")
		args = append(args, Today())
	}
	if filter.HasDueDate {
		conditions = append(conditions, "t.due_date IS NOT NULL")
	}
	if filter.NoDueDate {
		conditions = append(conditions, "t.due_date IS NULL")
	}
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY t.due_date IS NULL, t.due_date, t.sort_order, t.id"

	rows, err := d.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cases []Case
	for rows.Next() {
		t, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		cases = append(cases, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if cases == nil {
		cases = []Case{}
	}
	caseIDs := make([]int64, 0, len(cases))
	for _, t := range cases {
		caseIDs = append(caseIDs, t.ID)
	}
	notesByCase, err := d.ListCaseNotesForCases(caseIDs)
	if err != nil {
		return nil, err
	}
	for i := range cases {
		tn := notesByCase[cases[i].ID]
		cases[i].Notes = tn
		cases[i].NotesCount = len(tn)
	}
	return cases, nil
}

// GetCase returns one active case with its account tags.
func (d *DB) GetCase(id int64) (Case, error) {
	t, err := scanCase(d.sql.QueryRow(caseSelect()+`
		WHERE t.id = ? AND t.deleted_at IS NULL AND a.deleted_at IS NULL AND c.deleted_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Case{}, ErrNotFound
	}
	if err != nil {
		return Case{}, err
	}
	cases := []Case{t}
	notesByCase, err := d.ListCaseNotesForCases([]int64{t.ID})
	if err != nil {
		return Case{}, err
	}
	cases[0].Notes = notesByCase[t.ID]
	cases[0].NotesCount = len(cases[0].Notes)
	return cases[0], nil
}

// GetCaseAny returns one case regardless of archive state (used by trash and
// import verification).
func (d *DB) GetCaseAny(id int64) (Case, error) {
	t, err := scanCase(d.sql.QueryRow(caseSelect()+` WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Case{}, ErrNotFound
	}
	return t, err
}

// CreateCase inserts a case at the end of its due-date section.
func (d *DB) CreateCase(accountID int64, title, ticket, notes, dueDate, sfdcCaseID string) (Case, error) {
	var id int64
	err := d.WithTx(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`
			SELECT COUNT(*) FROM accounts a
			JOIN categories c ON c.id = a.category_id
			WHERE a.id = ? AND a.deleted_at IS NULL AND c.deleted_at IS NULL`, accountID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("%w: account not found", ErrNotFound)
		}
		sortOrder, err := nextCaseSortOrder(tx, dueDate)
		if err != nil {
			return err
		}
		result, err := tx.Exec(`
			INSERT INTO cases(account_id, title, ticket, notes, due_date, sort_order, sfdc_case_id)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, accountID, title, nullable(ticket), nullable(notes), nullable(dueDate), sortOrder, nullable(sfdcCaseID))
		if err != nil {
			return err
		}
		id, err = result.LastInsertId()
		return err
	})
	if err != nil {
		return Case{}, err
	}
	return d.GetCase(id)
}

// DuplicateCase copies a case without its notes. The copy is open (not
// completed) and lands at the end of its due-date section.
func (d *DB) DuplicateCase(id int64) (Case, error) {
	current, err := d.GetCase(id)
	if err != nil {
		return Case{}, err
	}
	var newID int64
	err = d.WithTx(func(tx *sql.Tx) error {
		sortOrder, err := nextCaseSortOrder(tx, current.DueDate)
		if err != nil {
			return err
		}
		result, err := tx.Exec(`
			INSERT INTO cases(account_id, title, ticket, sfdc_case_id, notes, due_date, sort_order)
			SELECT account_id, title, ticket, sfdc_case_id, notes, due_date, ?
			FROM cases WHERE id = ?`, sortOrder, id)
		if err != nil {
			return err
		}
		newID, err = result.LastInsertId()
		return err
	})
	if err != nil {
		return Case{}, err
	}
	return d.GetCase(newID)
}

// UpdateCase updates case fields. Changing due_date moves the case to the end
// of the new date section; completion timestamps are maintained here.
func (d *DB) UpdateCase(id int64, title, ticket, notes, dueDate string, completed bool) (Case, error) {
	current, err := d.GetCase(id)
	if err != nil {
		return Case{}, err
	}
	err = d.WithTx(func(tx *sql.Tx) error {
		sortOrder := current.SortOrder
		if dueDate != current.DueDate {
			sortOrder, err = nextCaseSortOrder(tx, dueDate)
			if err != nil {
				return err
			}
		}
		var completedAt any
		switch {
		case completed && !current.Completed:
			completedAt = time.Now().UTC().Format("2006-01-02 15:04:05")
		case !completed:
			completedAt = nil
		default:
			if current.CompletedAt != nil {
				completedAt = *current.CompletedAt
			}
		}
		_, err = tx.Exec(`
			UPDATE cases
			SET title = ?, ticket = ?, notes = ?, due_date = ?, completed = ?, completed_at = ?, sort_order = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND deleted_at IS NULL`,
			title, nullable(ticket), nullable(notes), nullable(dueDate), boolInt(completed), completedAt, sortOrder, id)
		return err
	})
	if err != nil {
		return Case{}, err
	}
	return d.GetCase(id)
}

// SetCaseCompleted marks a case complete or open without touching its other
// fields. Completion timestamps are maintained here.
func (d *DB) SetCaseCompleted(id int64, completed bool) (Case, error) {
	current, err := d.GetCase(id)
	if err != nil {
		return Case{}, err
	}
	var completedAt any
	switch {
	case completed && !current.Completed:
		completedAt = time.Now().UTC().Format("2006-01-02 15:04:05")
	case !completed:
		completedAt = nil
	default:
		if current.CompletedAt != nil {
			completedAt = *current.CompletedAt
		}
	}
	_, err = d.sql.Exec(`
		UPDATE cases
		SET completed = ?, completed_at = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND deleted_at IS NULL`, boolInt(completed), completedAt, id)
	if err != nil {
		return Case{}, err
	}
	return d.GetCase(id)
}

// SetCaseSFDCCaseID updates the SFDC Case ID for a case.
func (d *DB) SetCaseSFDCCaseID(id int64, sfdcCaseID string) (Case, error) {
	_, err := d.sql.Exec(`
		UPDATE cases SET sfdc_case_id = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND deleted_at IS NULL`, nullable(sfdcCaseID), id)
	if err != nil {
		return Case{}, err
	}
	return d.GetCase(id)
}

// GetCaseSFDCCaseID returns the SFDC Case ID for a case (own or inherited from account).
func (d *DB) GetCaseSFDCCaseID(caseID int64) (string, error) {
	// First check if case has its own SFDC Case ID
	var caseSFDCCaseID sql.NullString
	err := d.sql.QueryRow(`SELECT sfdc_case_id FROM cases WHERE id = ? AND deleted_at IS NULL`, caseID).Scan(&caseSFDCCaseID)
	if err != nil {
		return "", err
	}
	if caseSFDCCaseID.Valid && caseSFDCCaseID.String != "" {
		return caseSFDCCaseID.String, nil
	}
	// If not, check the parent account's SFDC field
	var accountSFDC sql.NullString
	err = d.sql.QueryRow(`
		SELECT a.sfdc FROM cases t
		JOIN accounts a ON a.id = t.account_id
		WHERE t.id = ? AND t.deleted_at IS NULL AND a.deleted_at IS NULL`, caseID).Scan(&accountSFDC)
	if err != nil {
		return "", err
	}
	if accountSFDC.Valid && accountSFDC.String != "" {
		return accountSFDC.String, nil
	}
	return "", nil
}

// ReorderCase persists a drag reorder within the same due-date section. A
// different due date is rejected; the user must edit the case to reschedule.
func (d *DB) ReorderCase(id int64, dueDate string, sortOrder float64) (Case, error) {
	if !finite(sortOrder) {
		return Case{}, fmt.Errorf("%w: sort_order must be a finite number", ErrInvalid)
	}
	current, err := d.GetCase(id)
	if err != nil {
		return Case{}, err
	}
	if dueDate != current.DueDate {
		return Case{}, ErrCrossDate
	}
	err = d.WithTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			UPDATE cases SET sort_order = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND deleted_at IS NULL`, sortOrder, id); err != nil {
			return err
		}
		return normalizeCaseOrder(tx, dueDate)
	})
	if err != nil {
		return Case{}, err
	}
	return d.GetCase(id)
}

// dueDateMatch builds the WHERE clause for one due-date section. An empty
// due date means the undated section, stored as NULL.
func dueDateMatch(dueDate string) string {
	if dueDate == "" {
		return "due_date IS NULL"
	}
	return "due_date = ?"
}

func dueDateArgs(dueDate string) []any {
	if dueDate == "" {
		return nil
	}
	return []any{dueDate}
}

func nextCaseSortOrder(tx *sql.Tx, dueDate string) (float64, error) {
	var max sql.NullFloat64
	if err := tx.QueryRow(`
		SELECT MAX(sort_order) FROM cases
		WHERE `+dueDateMatch(dueDate)+` AND deleted_at IS NULL`, dueDateArgs(dueDate)...).Scan(&max); err != nil {
		return 0, err
	}
	if !max.Valid {
		return 0, nil
	}
	return max.Float64 + 1, nil
}

// normalizeCaseOrder renumbers a date section when two cases share the same
// sort_order. Gaps of one are fine because the client sends midpoints; this is
// only a repair for equal values.
func normalizeCaseOrder(tx *sql.Tx, dueDate string) error {
	rows, err := tx.Query(`
		SELECT id, sort_order FROM cases
		WHERE `+dueDateMatch(dueDate)+` AND deleted_at IS NULL
		ORDER BY sort_order, id`, dueDateArgs(dueDate)...)
	if err != nil {
		return err
	}
	var ids []int64
	var values []float64
	for rows.Next() {
		var id int64
		var value float64
		if err := rows.Scan(&id, &value); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	needsRepair := false
	for i := 1; i < len(values); i++ {
		if values[i] == values[i-1] {
			needsRepair = true
			break
		}
	}
	if !needsRepair {
		return nil
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE cases SET sort_order = ? WHERE id = ?`, float64(i), id); err != nil {
			return err
		}
	}
	return nil
}

// CaseNote is a timestamped note attached to a case.
func scanCaseNote(row interface{ Scan(dest ...any) error }) (CaseNote, error) {
	var tn CaseNote
	var createdAt sql.NullString
	err := row.Scan(&tn.ID, &tn.CaseID, &tn.Note, &createdAt)
	if err != nil {
		return CaseNote{}, err
	}
	tn.CreatedAt = stringValue(createdAt)
	return tn, nil
}

// AddCaseNote appends a timestamped note to a case.
func (d *DB) AddCaseNote(caseID int64, note string) (CaseNote, error) {
	var id int64
	err := d.WithTx(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM cases WHERE id = ? AND deleted_at IS NULL`, caseID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("%w: case not found", ErrNotFound)
		}
		result, err := tx.Exec(`
			INSERT INTO case_notes(case_id, note)
			VALUES (?, ?)`, caseID, note)
		if err != nil {
			return err
		}
		id, err = result.LastInsertId()
		return err
	})
	if err != nil {
		return CaseNote{}, err
	}
	return d.GetCaseNote(id)
}

// GetCaseNote returns one case note by ID.
func (d *DB) GetCaseNote(id int64) (CaseNote, error) {
	tn, err := scanCaseNote(d.sql.QueryRow(`SELECT id, case_id, note, created_at FROM case_notes WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return CaseNote{}, ErrNotFound
	}
	return tn, err
}

// ListCaseNotes returns all notes for a case, chronological (oldest first).
func (d *DB) ListCaseNotes(caseID int64) ([]CaseNote, error) {
	rows, err := d.sql.Query(`
		SELECT id, case_id, note, created_at FROM case_notes
		WHERE case_id = ?
		ORDER BY created_at ASC, id ASC`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []CaseNote
	for rows.Next() {
		tn, err := scanCaseNote(rows)
		if err != nil {
			return nil, err
		}
		notes = append(notes, tn)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if notes == nil {
		notes = []CaseNote{}
	}
	return notes, nil
}

// ListCaseNotesForCases returns all notes for the given case IDs, grouped by case ID.
func (d *DB) ListCaseNotesForCases(caseIDs []int64) (map[int64][]CaseNote, error) {
	if len(caseIDs) == 0 {
		return map[int64][]CaseNote{}, nil
	}
	placeholders := make([]string, 0, len(caseIDs))
	args := make([]any, 0, len(caseIDs))
	for _, id := range caseIDs {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	rows, err := d.sql.Query(`
		SELECT id, case_id, note, created_at FROM case_notes
		WHERE case_id IN (`+strings.Join(placeholders, ",")+`)
		ORDER BY case_id ASC, created_at ASC, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[int64][]CaseNote, len(caseIDs))
	for rows.Next() {
		tn, err := scanCaseNote(rows)
		if err != nil {
			return nil, err
		}
		result[tn.CaseID] = append(result[tn.CaseID], tn)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Ensure every case ID has an entry, even if empty
	for _, id := range caseIDs {
		if _, ok := result[id]; !ok {
			result[id] = []CaseNote{}
		}
	}
	return result, nil
}

// CountCaseNotes returns the number of notes for a case.
func (d *DB) CountCaseNotes(caseID int64) (int, error) {
	var count int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM case_notes WHERE case_id = ?`, caseID).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// UpdateCaseNote updates the text of an existing case note.
func (d *DB) UpdateCaseNote(id int64, note string) (CaseNote, error) {
	_, err := d.sql.Exec(`UPDATE case_notes SET note = ? WHERE id = ?`, note, id)
	if err != nil {
		return CaseNote{}, err
	}
	return d.GetCaseNote(id)
}

// DeleteCaseNote removes a case note.
func (d *DB) DeleteCaseNote(id int64) error {
	result, err := d.sql.Exec(`DELETE FROM case_notes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// SoftDeleteCase archives a case.
func (d *DB) SoftDeleteCase(id int64) error {
	result, err := d.sql.Exec(`
		UPDATE cases SET deleted_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// RestoreCase clears the archive flag. If the parent account is also archived,
// it is restored too (along with its category if needed) so the case becomes
// visible again. A case restored without its parent account would be invisible
// because case queries join against accounts and filter out archived ones.
func (d *DB) RestoreCase(id int64) error {
	caseRow, err := d.GetCaseAny(id)
	if err != nil {
		return err
	}
	if caseRow.DeletedAt == nil {
		return fmt.Errorf("%w: case is not in the trash", ErrConflict)
	}

	// Restore the parent account if it's archived, so the case becomes visible.
	// withChildren=false avoids re-restoring this case through the account.
	account, err := d.GetAccount(caseRow.AccountID, true)
	if err == nil && account.DeletedAt != nil {
		if err := d.RestoreAccount(caseRow.AccountID, false); err != nil {
			return err
		}
	}

	result, err := d.sql.Exec(`
		UPDATE cases SET deleted_at = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND deleted_at IS NOT NULL`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// HardDeleteCase permanently removes a case.
func (d *DB) HardDeleteCase(id int64) error {
	result, err := d.sql.Exec(`DELETE FROM cases WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// AllAccountTags returns tag names grouped by account for export.
func (d *DB) AllAccountTags() (map[int64][]string, error) {
	rows, err := d.sql.Query(`
		SELECT at.account_id, t.name
		FROM account_tags at
		JOIN tags t ON t.id = at.tag_id
		ORDER BY t.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[int64][]string)
	for rows.Next() {
		var accountID int64
		var name string
		if err := rows.Scan(&accountID, &name); err != nil {
			return nil, err
		}
		result[accountID] = append(result[accountID], name)
	}
	return result, rows.Err()
}

// CountCases returns the number of active (non-archived) cases.
func (d *DB) CountCases() (int, error) {
	var count int
	err := d.sql.QueryRow(`
		SELECT COUNT(*)
		FROM cases t
		JOIN accounts a ON a.id = t.account_id
		JOIN categories c ON c.id = a.category_id
		WHERE t.deleted_at IS NULL
		  AND a.deleted_at IS NULL
		  AND c.deleted_at IS NULL`).Scan(&count)
	return count, err
}

// CountCasesByCompletion returns the number of active cases that are open
// (completed = 0) and completed (completed = 1).
func (d *DB) CountCasesByCompletion() (open int, completed int, err error) {
	err = d.sql.QueryRow(`
		SELECT
			SUM(CASE WHEN t.completed = 0 THEN 1 ELSE 0 END),
			SUM(CASE WHEN t.completed = 1 THEN 1 ELSE 0 END)
		FROM cases t
		JOIN accounts a ON a.id = t.account_id
		JOIN categories c ON c.id = a.category_id
		WHERE t.deleted_at IS NULL
		  AND a.deleted_at IS NULL
		  AND c.deleted_at IS NULL`).Scan(&open, &completed)
	return open, completed, err
}

// CountOpenCasesWithoutDueDate returns active open cases that have no due
// date. They are listed in their own tab, not under Open.
func (d *DB) CountOpenCasesWithoutDueDate() (int, error) {
	var count int
	err := d.sql.QueryRow(`
		SELECT COUNT(*)
		FROM cases t
		JOIN accounts a ON a.id = t.account_id
		JOIN categories c ON c.id = a.category_id
		WHERE t.deleted_at IS NULL
		  AND a.deleted_at IS NULL
		  AND c.deleted_at IS NULL
		  AND t.completed = 0
		  AND t.due_date IS NULL`).Scan(&count)
	return count, err
}
