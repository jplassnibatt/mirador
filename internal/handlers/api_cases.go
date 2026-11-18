package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"mirador/internal/db"
)

type caseRequest struct {
	AccountID  *int64  `json:"account_id"`
	Title      *string `json:"title"`
	Ticket     *string `json:"ticket"`
	Details    *string `json:"details"`
	DueDate    *string `json:"due_date"`
	Completed  *bool   `json:"completed"`
	SFDCCaseID *string `json:"sfdc_case_id"`
}

type reorderRequest struct {
	DueDate   string   `json:"due_date"`
	SortOrder *float64 `json:"sort_order"`
	BeforeID  *int64   `json:"before_id"`
	AfterID   *int64   `json:"after_id"`
}

type caseNoteRequest struct {
	Note *string `json:"note"`
}

func (s *Server) listCases(w http.ResponseWriter, r *http.Request) {
	completedOnly := queryBool(r, "completed")
	// The case list hides completed work by default, matching the due-date
	// view. include_done=1 returns everything; completed=1 selects only done
	// cases and therefore overrides the default.
	hideDone := !queryBool(r, "include_done") && !completedOnly
	cases, err := s.store.ListCases(db.CaseFilter{
		AccountID:      queryID(r, "account_id"),
		CategoryIDs:    queryIDs(r, "category_id"),
		TagIDs:         queryIDs(r, "tag"),
		Search:         strings.TrimSpace(r.URL.Query().Get("q")),
		CSMNames:       queryStrings(r, "csm"),
		AENames:        queryStrings(r, "ae"),
		ChurnRisks:     parseChurnFilters(queryStrings(r, "churn")),
		HideDone:       hideDone,
		CompletedOnly:  completedOnly,
		Overdue:        queryBool(r, "overdue"),
		IncludeDeleted: queryBool(r, "include_deleted"),
	})
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	if cases == nil {
		cases = []db.Case{}
	}
	s.writeJSON(w, http.StatusOK, cases)
}

func (s *Server) getCase(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	caseRow, err := s.store.GetCase(id)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, caseRow)
}

func (s *Server) createCase(w http.ResponseWriter, r *http.Request) {
	var request caseRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	if request.AccountID == nil || *request.AccountID <= 0 {
		s.writeError(w, http.StatusBadRequest, "account_id is required")
		return
	}
	if request.Title == nil {
		s.writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	title, err := cleanTitle(*request.Title)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	ticket, err := cleanText(stringOrDefault(request.Ticket, ""), 200)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	details, err := cleanText(stringOrDefault(request.Details, ""), 10000)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	// An omitted due_date keeps the old default (today); an explicit empty
	// string means the case has no due date.
	dueDate := db.Today()
	if request.DueDate != nil {
		dueDate, err = validateOptionalDate(*request.DueDate, "due_date")
		if err != nil {
			s.handleDBError(w, err)
			return
		}
	}
	sfdcCaseID := stringOrDefault(request.SFDCCaseID, "")
	caseRow, err := s.store.CreateCase(*request.AccountID, title, ticket, details, dueDate, sfdcCaseID)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusCreated, caseRow)
}

func (s *Server) updateCase(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	current, err := s.store.GetCase(id)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	var request caseRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	title := current.Title
	if request.Title != nil {
		title, err = cleanTitle(*request.Title)
		if err != nil {
			s.handleDBError(w, err)
			return
		}
	}
	ticket, err := cleanText(stringOrDefault(request.Ticket, current.Ticket), 200)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	details, err := cleanText(stringOrDefault(request.Details, current.Details), 10000)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	dueDate := current.DueDate
	if request.DueDate != nil {
		dueDate, err = validateOptionalDate(*request.DueDate, "due_date")
		if err != nil {
			s.handleDBError(w, err)
			return
		}
	}
	completed := boolOrDefault(request.Completed, current.Completed)

	caseRow, err := s.store.UpdateCase(id, title, ticket, details, dueDate, completed)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, caseRow)
}

func (s *Server) reorderCase(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	current, err := s.store.GetCase(id)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	var request reorderRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	dueDate := request.DueDate
	if dueDate == "" {
		dueDate = current.DueDate
	}
	dueDate, err = validateOptionalDate(dueDate, "due_date")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	if dueDate != current.DueDate {
		s.handleDBError(w, db.ErrCrossDate)
		return
	}

	sortOrder := current.SortOrder
	if request.SortOrder != nil {
		sortOrder = *request.SortOrder
	} else if request.BeforeID != nil || request.AfterID != nil {
		sortOrder, err = s.sortOrderBetween(request, current.DueDate)
		if err != nil {
			s.handleDBError(w, err)
			return
		}
	}

	caseRow, err := s.store.ReorderCase(id, dueDate, sortOrder)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, caseRow)
}

func (s *Server) sortOrderBetween(request reorderRequest, dueDate string) (float64, error) {
	var before, after *db.Case
	if request.BeforeID != nil {
		caseRow, err := s.store.GetCase(*request.BeforeID)
		if err != nil {
			return 0, err
		}
		if caseRow.DueDate != dueDate {
			return 0, fmt.Errorf("%w: before_id is in a different due-date section", db.ErrCrossDate)
		}
		before = &caseRow
	}
	if request.AfterID != nil {
		caseRow, err := s.store.GetCase(*request.AfterID)
		if err != nil {
			return 0, err
		}
		if caseRow.DueDate != dueDate {
			return 0, fmt.Errorf("%w: after_id is in a different due-date section", db.ErrCrossDate)
		}
		after = &caseRow
	}
	switch {
	case before != nil && after != nil:
		return (before.SortOrder + after.SortOrder) / 2, nil
	case before != nil:
		return before.SortOrder + 1, nil
	case after != nil:
		return after.SortOrder - 1, nil
	default:
		return 0, nil
	}
}

func (s *Server) deleteCase(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	if queryBool(r, "permanent") {
		err = s.store.HardDeleteCase(id)
	} else {
		err = s.store.SoftDeleteCase(id)
	}
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) restoreCase(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	if err := s.store.RestoreCase(id); err != nil {
		s.handleDBError(w, err)
		return
	}
	// GetCaseAny is used instead of GetCase because the restored case's account
	// (and possibly its category) may still be archived; GetCase requires all
	// three to be active and would wrongly return "not found".
	caseRow, err := s.store.GetCaseAny(id)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, caseRow)
}

func (s *Server) duplicateCase(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	caseRow, err := s.store.DuplicateCase(id)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusCreated, caseRow)
}

func (s *Server) listCaseNotes(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	notes, err := s.store.ListCaseNotes(id)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, notes)
}

func (s *Server) addCaseNote(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	var request caseNoteRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	if request.Note == nil {
		s.writeError(w, http.StatusBadRequest, "note is required")
		return
	}
	note, err := cleanText(*request.Note, 10000)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	caseNote, err := s.store.AddCaseNote(id, note)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	s.writeJSON(w, http.StatusCreated, caseNote)
}

func (s *Server) editCaseNote(w http.ResponseWriter, r *http.Request) {
	caseID, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	noteID, err := pathID(r, "noteId")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	var request caseNoteRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	if request.Note == nil {
		s.writeError(w, http.StatusBadRequest, "note is required")
		return
	}
	note, err := cleanText(*request.Note, 10000)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	caseNote, err := s.store.UpdateCaseNote(noteID, note)
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	_ = caseID
	s.writeJSON(w, http.StatusOK, caseNote)
}

func (s *Server) deleteCaseNote(w http.ResponseWriter, r *http.Request) {
	caseID, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	noteID, err := pathID(r, "noteId")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	if err := s.store.DeleteCaseNote(noteID); err != nil {
		s.handleDBError(w, err)
		return
	}
	_ = caseID
	s.writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// SFDC Internal Post Request
type sfdcInternalPostRequest struct {
	InternalPost string `json:"internal_post"`
}

// SFDC Reject Request
type sfdcRejectRequest struct {
	Reason string `json:"reason"`
}

// requireSFDCCaseID resolves the Salesforce Case ID for a case and writes a
// 400 when it cannot. A case's own SFDC Case ID wins, then a Case link in its
// ticket, then its details, then the account's SFDC field.
func (s *Server) requireSFDCCaseID(w http.ResponseWriter, id int64) (string, bool) {
	caseRow, err := s.store.GetCase(id)
	if err != nil {
		s.handleDBError(w, err)
		return "", false
	}
	accountField, err := s.store.GetCaseSFDCCaseID(id)
	if err != nil {
		s.handleDBError(w, err)
		return "", false
	}
	hasField := false
	for _, field := range []string{caseRow.SFDCCaseID, caseRow.Ticket, caseRow.Details, accountField} {
		if strings.TrimSpace(field) == "" {
			continue
		}
		hasField = true
		if caseID := extractCaseID(field); caseID != "" {
			return caseID, true
		}
	}
	if !hasField {
		s.writeError(w, http.StatusBadRequest, "case has no SFDC Case ID (add a Salesforce Case link to the ticket or details, or set it on the account)")
		return "", false
	}
	s.writeError(w, http.StatusBadRequest, "could not extract Case ID from SFDC field")
	return "", false
}

// sfdcAddInternalPost adds an internal post (CaseComment) to the linked SFDC Case.
func (s *Server) sfdcAddInternalPost(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}
	var request sfdcInternalPostRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	if request.InternalPost == "" {
		s.writeError(w, http.StatusBadRequest, "internal_post is required")
		return
	}

	caseID, ok := s.requireSFDCCaseID(w, id)
	if !ok {
		return
	}

	org, ok := s.requireSFTargetOrg(w)
	if !ok {
		return
	}

	body, _ := json.Marshal(map[string]any{
		"ParentId":    caseID,
		"CommentBody": request.InternalPost,
		"IsPublished": false,
	})
	output, err := s.sfREST("POST", "/sobjects/CaseComment", string(body), org)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, sfErrorMessage(err, output))
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "internal post added", "output": output})
}

// sfdcComplete marks the linked SFDC Case as Completed and also marks the local case as completed.
func (s *Server) sfdcComplete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}

	caseID, ok := s.requireSFDCCaseID(w, id)
	if !ok {
		return
	}

	org, ok := s.requireSFTargetOrg(w)
	if !ok {
		return
	}

	// Execute sf CLI command to update Case status to Completed
	output, err := s.runSFCommand("data", "update", "record",
		"--sobject", "Case",
		"--record-id", caseID,
		"--values", "Status='Completed'",
		"--target-org", org)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, sfErrorMessage(err, output))
		return
	}

	// Also mark the local case as completed
	caseRow, err := s.store.SetCaseCompleted(id, true)
	if err != nil {
		s.handleDBError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "output": output, "case": caseRow})
}

// sfdcReject marks the linked SFDC Case as Rejected with a reason and marks
// the local case as completed.
func (s *Server) sfdcReject(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		s.handleDBError(w, err)
		return
	}

	var request sfdcRejectRequest
	if err := decodeJSON(w, r, &request); err != nil {
		s.handleDBError(w, err)
		return
	}
	if request.Reason == "" {
		s.writeError(w, http.StatusBadRequest, "reason is required")
		return
	}

	caseID, ok := s.requireSFDCCaseID(w, id)
	if !ok {
		return
	}

	org, ok := s.requireSFTargetOrg(w)
	if !ok {
		return
	}

	body, _ := json.Marshal(map[string]string{
		"Status":                      "Rejected",
		"Rejected_Reason__c":          "Other",
		"Rejected_Reason_if_Other__c": request.Reason,
	})
	output, err := s.sfREST("PATCH", "/sobjects/Case/"+caseID, string(body), org)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, sfErrorMessage(err, output))
		return
	}

	// The case is closed either way, so close the local case too.
	caseRow, err := s.store.SetCaseCompleted(id, true)
	if err != nil {
		s.handleDBError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{"status": "rejected", "output": output, "case": caseRow})
}

// extractCaseID extracts the 15- or 18-character Salesforce Case ID from a
// plain ID, a URL, or a Markdown link such as
// [00866951](https://example.lightning.force.com/lightning/r/Case/500V400001kcYwwIAa/view).
// Case IDs always start with 500.
func extractCaseID(sfdc string) string {
	re := regexp.MustCompile(`\b(500[A-Za-z0-9]{12,15})\b`)
	if match := re.FindStringSubmatch(sfdc); len(match) > 1 {
		return match[1]
	}
	return ""
}

// getSFTargetOrg returns the sf target org: the MIRADOR_SF_TARGET_ORG
// override, otherwise the About-you email (the Salesforce org username).
// Empty means no org is configured.
func (s *Server) getSFTargetOrg() string {
	if org := os.Getenv("MIRADOR_SF_TARGET_ORG"); org != "" {
		return org
	}
	email, err := s.store.GetSetting(db.SettingUserEmail)
	if err != nil {
		return ""
	}
	return email
}

// requireSFTargetOrg reports the org for an sf call, or writes the error that
// asks the user to save their email.
func (s *Server) requireSFTargetOrg(w http.ResponseWriter) (string, bool) {
	org := s.getSFTargetOrg()
	if org == "" {
		s.writeError(w, http.StatusBadRequest, "set your email in About you (sidebar) to enable Salesforce actions")
		return "", false
	}
	return org, true
}

// sfExecutable finds the sf CLI. App bundles and desktop launchers start with a
// minimal PATH, so after MIRADOR_SF_PATH and PATH we probe the usual install
// locations (Homebrew, npm global, nvm, Volta, asdf, bun, snap).
func sfExecutable() string {
	if path := os.Getenv("MIRADOR_SF_PATH"); path != "" {
		return path
	}
	if path, err := exec.LookPath("sf"); err == nil {
		return path
	}
	candidates := []string{"/opt/homebrew/bin/sf", "/usr/local/bin/sf", "/snap/bin/sf"}
	if home, err := os.UserHomeDir(); err == nil {
		for _, dir := range []string{".local/bin", "bin", ".volta/bin", ".asdf/shims", ".bun/bin"} {
			candidates = append(candidates, filepath.Join(home, dir, "sf"))
		}
		if matches, err := filepath.Glob(filepath.Join(home, ".nvm/versions/node/*/bin/sf")); err == nil {
			candidates = append(candidates, matches...)
		}
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// sfEnv puts the sf binary's own directory first on PATH. An npm-installed sf
// is a shim with a `#!/usr/bin/env node` shebang, so its node must be findable
// when Mirador's PATH is minimal (GUI launch).
func sfEnv(sf string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "PATH=") {
			env = append(env, entry)
		}
	}
	return append(env, "PATH="+filepath.Dir(sf)+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// runSFCommand executes an sf CLI command and returns its output.
func (s *Server) runSFCommand(args ...string) (string, error) {
	sf := sfExecutable()
	if sf == "" {
		return "", exec.ErrNotFound
	}
	cmd := exec.Command(sf, args...)
	cmd.Env = sfEnv(sf)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

// sfREST issues a REST API request through the sf CLI. The JSON body is a
// single argv element, so free text with quotes and spaces survives intact;
// the `sf data ... --values` tokenizer does not.
func (s *Server) sfREST(method, path, body, org string) (string, error) {
	version, versionOutput, err := s.sfAPIVersion(org)
	if err != nil {
		return versionOutput, err
	}
	return s.runSFCommand("api", "request", "rest", "/services/data/v"+version+path,
		"--method", method, "--body", body, "--target-org", org)
}

// sfAPIVersion reads the org's REST API version from `sf org display`.
func (s *Server) sfAPIVersion(org string) (version, output string, err error) {
	sf := sfExecutable()
	if sf == "" {
		return "", "", exec.ErrNotFound
	}
	cmd := exec.Command(sf, "org", "display", "--target-org", org, "--json")
	cmd.Env = sfEnv(sf)
	// `sf org display` prints the access token, so never pass its stdout
	// through to the client; only stderr is safe to show.
	stdout, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", string(exitErr.Stderr), err
		}
		return "", "", err
	}
	var payload struct {
		Result struct {
			APIVersion string `json:"apiVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal(stdout, &payload); err != nil {
		return "", "could not parse `sf org display --json` output", err
	}
	if payload.Result.APIVersion == "" {
		return "", "`sf org display --json` returned no apiVersion", errors.New("sf org display returned no apiVersion")
	}
	return payload.Result.APIVersion, "", nil
}

// sfErrorMessage adds the fix hint to sf CLI failures. The most common cause
// is a missing or expired login.
func sfErrorMessage(err error, output string) string {
	if errors.Is(err, exec.ErrNotFound) {
		return "sf CLI not found. Install it (`npm i -g @salesforce/cli`) and run `sf login web`, or set MIRADOR_SF_PATH to its full path."
	}
	return fmt.Sprintf("sf CLI error: %v\n%s\nIf authentication failed, run `sf login web`.", err, output)
}
