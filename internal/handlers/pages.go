package handlers

import (
	"net/http"
	"sort"
	"strings"

	"mirador/internal/db"
)

type pageData struct {
	Title            string
	Nav              string
	Path             string
	CSRFToken        string
	Today            string
	Tags             []db.Tag
	TagFilters       []int64
	Search           string
	CategoryFilters  []int64
	CSMFilters       []string
	AEFilters        []string
	ChurnFilters     []bool
	FilterCategories []db.Category
	CSMOptions       []string
	AEOptions        []string
	Compact          bool
	Terminal         bool
	Nintendish       bool
	Opencodish       bool
	ShowDone         bool
	AIStale          int
	Status           string
	Categories       []categoryView
	DateGroups       []dateGroup
	Calendar         calendarView
	Trash            trashView
	APIKeys          []db.APIKey
	APISections      []apiSection
	Error            string

	Version string

	AccountCount int
	CaseCount    int
	TagCount     int

	OpenCaseCount      int
	CompletedCaseCount int
	NoDueDateCaseCount int
}

type categoryView struct {
	Category db.Category
	Accounts []accountView
}

type accountView struct {
	Account db.Account
	Cases   []caseView
}

type dateGroup struct {
	Date  string
	Cases []caseView
}

type caseView struct {
	Case            db.Case
	ShowAccount     bool
	Draggable       bool
	OpenDetails     bool
	MatchingFilters []matchingFilter
}

// matchingFilter is one applied facet filter shown next to a case's Category /
// Account crumb. Tags render as colored pills; CSM/AE/churn render as text.
type matchingFilter struct {
	Label string
	IsTag bool
	Color string
}

type trashView struct {
	Categories []db.Category
	Accounts   []db.Account
	Cases      []db.Case
}

type apiEndpoint struct {
	Method      string
	Path        string
	Params      string
	Required    []string
	Description string
}

type apiSection struct {
	Title       string
	Description string
	Endpoints   []apiEndpoint
}

func (s *Server) baseData(r *http.Request, title, nav string) (pageData, error) {
	tags, err := s.store.ListTags(false)
	if err != nil {
		return pageData{}, err
	}
	if tags == nil {
		tags = []db.Tag{}
	}
	data := pageData{
		Title:     title,
		Nav:       nav,
		Path:      r.URL.Path,
		CSRFToken: csrfToken(r),
		Today:     db.Today(),
		Version:   s.version,
		Tags:      tags,
		// TagFilters and Search are shared across all list views.
		TagFilters: queryIDs(r, "tag"),
		Search:     strings.TrimSpace(r.URL.Query().Get("q")),
		ShowDone:   queryBool(r, "show_done"),
		AIStale:    queryPositiveInt(r, "ai_stale"),
		Status:     strings.TrimSpace(r.URL.Query().Get("status")),
	}

	// Only the pages that render the filter bar need its option lists.
	switch nav {
	case "accounts", "cases", "completed":
		categories, err := s.store.ListCategories(false)
		if err != nil {
			return pageData{}, err
		}
		if categories == nil {
			categories = []db.Category{}
		}
		csmNames, err := s.store.ListCSMNames()
		if err != nil {
			return pageData{}, err
		}
		aeNames, err := s.store.ListAENames()
		if err != nil {
			return pageData{}, err
		}
		data.FilterCategories = categories
		data.CategoryFilters = queryIDs(r, "category_id")
		data.CSMFilters = canonicalFoldAll(queryStrings(r, "csm"), csmNames)
		data.AEFilters = canonicalFoldAll(queryStrings(r, "ae"), aeNames)
		data.ChurnFilters = parseChurnFilters(queryStrings(r, "churn"))
		data.CSMOptions = csmNames
		data.AEOptions = aeNames
	}

	// Compact mode affects the shared layout on every page.
	if cookie, err := r.Cookie("mirador_compact"); err == nil {
		data.Compact = queryBoolFromValue(cookie.Value)
	}

	// Theme family affects the shared layout on every page. mirador_theme
	// (corporate|terminal|nintendish|opencodish) is authoritative; mirador_terminal is
	// the legacy boolean cookie, kept as a fallback for older clients.
	theme := "corporate"
	if cookie, err := r.Cookie("mirador_theme"); err == nil {
		theme = strings.ToLower(strings.TrimSpace(cookie.Value))
	} else if cookie, err := r.Cookie("mirador_terminal"); err == nil && queryBoolFromValue(cookie.Value) {
		theme = "terminal"
	}
	data.Terminal = theme == "terminal"
	data.Nintendish = theme == "nintendish"
	data.Opencodish = theme == "opencodish"

	// Section counts shown next to page titles. The account count respects the
	// active filters so it matches the displayed list rather than the total.
	data.AccountCount, _ = s.store.CountAccounts(data.accountFilter())
	data.CaseCount, _ = s.store.CountCases()
	data.TagCount = len(tags)

	// Case completion counts for the status pills.
	data.OpenCaseCount, data.CompletedCaseCount, _ = s.store.CountCasesByCompletion()

	return data, nil
}

// canonicalFoldAll maps query values to the option spelling used in the UI so
// case-insensitive filters still show the selected option.
func canonicalFoldAll(values, options []string) []string {
	folded := make([]string, 0, len(values))
	for _, value := range values {
		folded = append(folded, canonicalFold(value, options))
	}
	return folded
}

// canonicalFold maps one query value to the option spelling used in the UI.
func canonicalFold(value string, options []string) string {
	for _, option := range options {
		if strings.EqualFold(value, option) {
			return option
		}
	}
	return value
}

// TagSelected reports whether a tag chip should be active.
func (d pageData) TagSelected(id int64) bool {
	return containsID(d.TagFilters, id)
}

// CategorySelected reports whether a category chip should be active.
func (d pageData) CategorySelected(id int64) bool {
	return containsID(d.CategoryFilters, id)
}

// CSMSelected reports whether a CSM chip should be active.
func (d pageData) CSMSelected(name string) bool {
	return containsFold(d.CSMFilters, name)
}

// AESelected reports whether an AE chip should be active.
func (d pageData) AESelected(name string) bool {
	return containsFold(d.AEFilters, name)
}

// ChurnSelected reports whether a churn chip should be active.
func (d pageData) ChurnSelected(value bool) bool {
	return containsBool(d.ChurnFilters, value)
}

func containsID(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func containsFold(values []string, value string) bool {
	for _, candidate := range values {
		if strings.EqualFold(candidate, value) {
			return true
		}
	}
	return false
}

func containsBool(values []bool, value bool) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// parseChurnFilters converts query values to booleans. It accepts true/1 for
// true and false/0 for false; anything else is skipped.
func parseChurnFilters(values []string) []bool {
	out := make([]bool, 0, len(values))
	for _, v := range values {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1":
			out = append(out, true)
		case "false", "0":
			out = append(out, false)
		}
	}
	return out
}

// accountFilter returns the account-level filters shared by all list views.
func (d pageData) accountFilter() db.AccountFilter {
	return db.AccountFilter{
		CategoryIDs: d.CategoryFilters,
		TagIDs:      d.TagFilters,
		Name:        d.Search,
		CSMNames:    d.CSMFilters,
		AENames:     d.AEFilters,
		ChurnRisks:  d.ChurnFilters,
		AIStaleDays: d.AIStale,
	}
}

// caseFilter returns the case filters shared by all list views. Case search is
// opt-in because the accounts page searches account names, not case text.
func (d pageData) caseFilter() db.CaseFilter {
	return db.CaseFilter{
		CategoryIDs: d.CategoryFilters,
		TagIDs:      d.TagFilters,
		CSMNames:    d.CSMFilters,
		AENames:     d.AEFilters,
		ChurnRisks:  d.ChurnFilters,
	}
}

// AccountFiltered reports whether any account-level filter is active. Used to
// hide empty category groups after filtering.
func (d pageData) AccountFiltered() bool {
	return len(d.TagFilters) > 0 || len(d.CategoryFilters) > 0 || d.Search != "" ||
		len(d.CSMFilters) > 0 || len(d.AEFilters) > 0 || len(d.ChurnFilters) > 0 || d.AIStale > 0
}

// caseMatchingFilters returns the labels of the active facet filters that
// actually match this case's account, in a stable order: CSM, AE, churn risk,
// then tags. Category is intentionally omitted because it is already shown in
// the Category / Account crumb. Empty when nothing matches. Tags carry their
// color so they can render as pills in the template.
func caseMatchingFilters(data pageData, caseRow db.Case, info db.AccountFilterInfo) []matchingFilter {
	var out []matchingFilter

	// CSM: the account's CSM must be one of the selected values.
	if len(data.CSMFilters) > 0 {
		for _, f := range data.CSMFilters {
			if info.CSMName == f {
				out = append(out, matchingFilter{Label: f})
				break
			}
		}
	}
	// AE: same as CSM.
	if len(data.AEFilters) > 0 {
		for _, f := range data.AEFilters {
			if info.AEName == f {
				out = append(out, matchingFilter{Label: f})
				break
			}
		}
	}
	// Churn risk.
	for _, v := range data.ChurnFilters {
		label := "Not at risk"
		if v {
			label = "At risk"
		}
		if info.ChurnRisk != nil && *info.ChurnRisk == v {
			out = append(out, matchingFilter{Label: label})
		}
	}
	return out
}

func (s *Server) pageIndex(w http.ResponseWriter, r *http.Request) {
	data, err := s.baseData(r, "Accounts", "accounts")
	if err != nil {
		s.pageError(w, err)
		return
	}

	categories := data.FilterCategories
	accounts, err := s.store.ListAccounts(data.accountFilter())
	if err != nil {
		s.pageError(w, err)
		return
	}
	caseFilter := data.caseFilter()
	caseFilter.HideDone = !data.ShowDone
	cases, err := s.store.ListCases(caseFilter)
	if err != nil {
		s.pageError(w, err)
		return
	}

	casesByAccount := make(map[int64][]caseView, len(accounts))
	for _, caseRow := range cases {
		casesByAccount[caseRow.AccountID] = append(casesByAccount[caseRow.AccountID], caseView{
			Case:      caseRow,
			Draggable: true,
		})
	}
	accountsByCategory := make(map[int64][]accountView, len(categories))
	for _, account := range accounts {
		accountsByCategory[account.CategoryID] = append(accountsByCategory[account.CategoryID], accountView{
			Account: account,
			Cases:   casesByAccount[account.ID],
		})
	}
	for _, category := range categories {
		views := accountsByCategory[category.ID]
		if data.AccountFiltered() && len(views) == 0 {
			continue
		}
		data.Categories = append(data.Categories, categoryView{
			Category: category,
			Accounts: views,
		})
	}
	s.render(w, "index.html", data)
}

func (s *Server) pageCases(w http.ResponseWriter, r *http.Request) {
	data, err := s.baseData(r, "Due Date", "cases")
	if err != nil {
		s.pageError(w, err)
		return
	}
	caseFilter := data.caseFilter()
	caseFilter.Search = data.Search
	// Cases without a due date live in their own tab, so they are excluded
	// from the Open count shown on this page.
	data.NoDueDateCaseCount, _ = s.store.CountOpenCasesWithoutDueDate()
	data.OpenCaseCount -= data.NoDueDateCaseCount
	// ShowDone (show_done=1) shows all dated cases including completed.
	// status=completed shows only completed cases.
	// status=no_due_date shows open cases without a due date.
	// Default shows only open cases that have a due date.
	switch data.Status {
	case "completed":
		caseFilter.HideDone = false
		caseFilter.CompletedOnly = true
	case "no_due_date":
		caseFilter.HideDone = true
		caseFilter.NoDueDate = true
	default:
		caseFilter.HideDone = !data.ShowDone
		caseFilter.CompletedOnly = false
		caseFilter.HasDueDate = true
	}
	cases, err := s.store.ListCases(caseFilter)
	if err != nil {
		s.pageError(w, err)
		return
	}
	// Group cases by due date. The date sections are ordered newest first,
	// oldest last. Case order inside a date is preserved from ListCases
	// (sort_order), so drag ordering keeps working.
	casesByDate := make(map[string][]caseView, len(cases))
	dates := make([]string, 0, len(cases))
	// Matching filters are computed per case against that case's account, so a
	// row only shows the filters that actually apply to it (not every active
	// facet filter).
	accountInfos, err := s.store.AccountFilterInfos()
	if err != nil {
		s.pageError(w, err)
		return
	}
	for _, caseRow := range cases {
		if _, seen := casesByDate[caseRow.DueDate]; !seen {
			dates = append(dates, caseRow.DueDate)
		}
		casesByDate[caseRow.DueDate] = append(casesByDate[caseRow.DueDate], caseView{
			Case:            caseRow,
			ShowAccount:     true,
			Draggable:       true,
			OpenDetails:     true,
			MatchingFilters: caseMatchingFilters(data, caseRow, accountInfos[caseRow.AccountID]),
		})
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	for _, date := range dates {
		data.DateGroups = append(data.DateGroups, dateGroup{
			Date:  date,
			Cases: casesByDate[date],
		})
	}
	s.render(w, "cases_due_date.html", data)
}

func (s *Server) pageCompleted(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/cases?status=completed", http.StatusFound)
}

func (s *Server) pageTags(w http.ResponseWriter, r *http.Request) {
	data, err := s.baseData(r, "Tags", "tags")
	if err != nil {
		s.pageError(w, err)
		return
	}
	s.render(w, "tags.html", data)
}

func (s *Server) pageTrash(w http.ResponseWriter, r *http.Request) {
	data, err := s.baseData(r, "Trash", "trash")
	if err != nil {
		s.pageError(w, err)
		return
	}
	categories, err := s.store.ListDeletedCategories()
	if err != nil {
		s.pageError(w, err)
		return
	}
	accounts, err := s.store.ListDeletedAccounts()
	if err != nil {
		s.pageError(w, err)
		return
	}
	cases, err := s.store.ListDeletedCases()
	if err != nil {
		s.pageError(w, err)
		return
	}
	data.Trash = trashView{Categories: categories, Accounts: accounts, Cases: cases}
	s.render(w, "archive.html", data)
}

func (s *Server) pageAPIKeys(w http.ResponseWriter, r *http.Request) {
	data, err := s.baseData(r, "API", "api")
	if err != nil {
		s.pageError(w, err)
		return
	}
	keys, err := s.store.ListAPIKeys()
	if err != nil {
		s.pageError(w, err)
		return
	}
	data.APIKeys = keys
	s.render(w, "api.html", data)
}

func (s *Server) pageAPIDocs(w http.ResponseWriter, r *http.Request) {
	data, err := s.baseData(r, "API documentation", "api")
	if err != nil {
		s.pageError(w, err)
		return
	}
	data.APISections = []apiSection{
		{
			Title:       "Accounts",
			Description: "Create, read, update, and archive accounts.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/accounts", Params: "?category_id=&tag=&q=&csm=&ae=&churn=&ai_stale=30&include_deleted=1", Description: "List accounts with their cases (q searches the account name; repeat category_id, tag, csm, or ae to match any value; ai_stale=N keeps accounts never updated by AI or last updated by AI more than N days ago)"},
				{Method: "POST", Path: "/api/v1/accounts", Params: "{category_id, name, sfdc, subdomain, csm_name, csm_link, ae_name, ae_link, chatapp_channel, arr, churn_risk, renewal_date, details, tags}", Required: []string{"category_id", "name"}, Description: "Create an account"},
				{Method: "GET", Path: "/api/v1/accounts/{id}", Params: "?include_deleted=1", Description: "Get one account (pass include_deleted=1 to read an archived one)"},
				{Method: "PUT", Path: "/api/v1/accounts/{id}", Params: "{category_id, name, sfdc, subdomain, csm_name, csm_link, ae_name, ae_link, chatapp_channel, arr, churn_risk, renewal_date, details, tags}", Description: "Update an account (all fields optional)"},
				{Method: "DELETE", Path: "/api/v1/accounts/{id}", Params: "?permanent=1", Description: "Archive (soft delete) or permanently delete an account"},
				{Method: "POST", Path: "/api/v1/accounts/{id}/restore", Description: "Restore an archived account"},
				{Method: "PATCH", Path: "/api/v1/accounts/{id}/move", Params: "{category_id}", Required: []string{"category_id"}, Description: "Move an account to another category; lists stay alphabetical"},
			},
		},
		{
			Title:       "Categories",
			Description: "Create, read, update, and archive categories.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/categories", Description: "List categories"},
				{Method: "POST", Path: "/api/v1/categories", Params: "{name, color}", Required: []string{"name"}, Description: "Create a category (color defaults to #6b7280)"},
				{Method: "GET", Path: "/api/v1/categories/{id}", Description: "Get one category"},
				{Method: "PUT", Path: "/api/v1/categories/{id}", Params: "{name, color, sort_order, expanded}", Description: "Update a category (all fields optional)"},
				{Method: "DELETE", Path: "/api/v1/categories/{id}", Params: "?permanent=1", Description: "Archive or permanently delete a category (cascades to accounts and cases)"},
				{Method: "POST", Path: "/api/v1/categories/{id}/restore", Params: "?with_children=1", Description: "Restore an archived category (optionally with its accounts and cases)"},
				{Method: "PATCH", Path: "/api/v1/categories/{id}/reorder", Params: "{sort_order}", Required: []string{"sort_order"}, Description: "Reorder a category"},
			},
		},
		{
			Title:       "Cases",
			Description: "Create, read, update, and archive cases.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/cases", Params: "?account_id=&category_id=&tag=&q=&csm=&ae=&churn=&include_done=1&completed=1&overdue=1&include_deleted=1", Description: "List cases (q searches case title, ticket, details, and account name; repeat category_id, tag, csm, or ae to match any value)"},
				{Method: "POST", Path: "/api/v1/cases", Params: "{account_id, title, ticket, details, due_date, completed, sfdc_case_id}", Required: []string{"account_id", "title"}, Description: "Create a case (sfdc_case_id optional; can also inherit from parent account's SFDC field). due_date is optional: omit it to default to today, send an empty string for no due date."},
				{Method: "GET", Path: "/api/v1/cases/{id}", Description: "Get one case"},
				{Method: "PUT", Path: "/api/v1/cases/{id}", Params: "{title, ticket, details, due_date, completed}", Description: "Update a case (all fields optional)"},
				{Method: "DELETE", Path: "/api/v1/cases/{id}", Params: "?permanent=1", Description: "Archive or permanently delete a case"},
				{Method: "POST", Path: "/api/v1/cases/{id}/restore", Description: "Restore an archived case. Also restores the parent account (and its category if needed) so the case becomes visible again."},
				{Method: "POST", Path: "/api/v1/cases/{id}/duplicate", Description: "Duplicate a case. Copies the title, ticket, details and SFDC case ID; notes and due date are not copied. The copy is open and lands at the end of its due-date section."},
				{Method: "PATCH", Path: "/api/v1/cases/{id}/reorder", Params: "{due_date, sort_order, before_id, after_id}", Required: []string{"due_date", "sort_order"}, Description: "Reorder a case within the same due date"},
				// SFDC Integration
				{Method: "POST", Path: "/api/v1/cases/{id}/sfdc-internal-post", Params: "{internal_post}", Required: []string{"internal_post"}, Description: "Add an internal post (CaseComment) to the linked SFDC Case. The Case ID comes from the case's SFDC Case ID, a Salesforce Case link in its ticket or details, or the account's SFDC field. Requires the sf CLI and a target org: your About-you email (the user_email setting) or the MIRADOR_SF_TARGET_ORG override. Set MIRADOR_SF_PATH if sf is not on PATH."},
				{Method: "POST", Path: "/api/v1/cases/{id}/sfdc-complete", Description: "Mark the linked SFDC Case as Completed and also mark the local case as completed. The Case ID comes from the case's SFDC Case ID, a Salesforce Case link in its ticket or details, or the account's SFDC field. Requires the sf CLI and a target org: your About-you email (the user_email setting) or the MIRADOR_SF_TARGET_ORG override. Set MIRADOR_SF_PATH if sf is not on PATH."},
				{Method: "POST", Path: "/api/v1/cases/{id}/sfdc-reject", Params: "{reason}", Required: []string{"reason"}, Description: "Mark the linked SFDC Case as Rejected with a reason and also mark the local case as completed. The Case ID comes from the case's SFDC Case ID, a Salesforce Case link in its ticket or details, or the account's SFDC field. Requires the sf CLI and a target org: your About-you email (the user_email setting) or the MIRADOR_SF_TARGET_ORG override. Set MIRADOR_SF_PATH if sf is not on PATH."},
			},
		},
		{
			Title:       "Case notes",
			Description: "Manage notes attached to cases.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/cases/{id}/notes", Description: "List notes for a case"},
				{Method: "POST", Path: "/api/v1/cases/{id}/notes", Params: "{note}", Required: []string{"note"}, Description: "Add a note to a case"},
				{Method: "PUT", Path: "/api/v1/cases/{id}/notes/{noteId}", Params: "{note}", Required: []string{"note"}, Description: "Edit a case note"},
				{Method: "DELETE", Path: "/api/v1/cases/{id}/notes/{noteId}", Description: "Delete a case note"},
			},
		},
		{
			Title:       "Tags",
			Description: "Manage tags.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/tags", Description: "List tags"},
				{Method: "POST", Path: "/api/v1/tags", Params: "{name, color}", Required: []string{"name"}, Description: "Create a tag (color defaults to #6b7280)"},
				{Method: "GET", Path: "/api/v1/tags/{id}", Description: "Get one tag"},
				{Method: "PUT", Path: "/api/v1/tags/{id}", Params: "{name, color}", Description: "Update a tag (all fields optional)"},
				{Method: "DELETE", Path: "/api/v1/tags/{id}", Description: "Permanently delete a tag"},
			},
		},
		{
			Title:       "Settings",
			Description: "Local user preferences. The email is used as the sf CLI target org for Salesforce actions.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/settings", Description: "Return settings as {\"user_email\": \"...\"}"},
				{Method: "PUT", Path: "/api/v1/settings", Params: "{user_email}", Required: []string{"user_email"}, Description: "Set the user email (empty string clears it)"},
			},
		},
		{
			Title:       "API keys",
			Description: "Create and manage API keys for script access.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/api-keys", Description: "List API keys (prefix only, no full key)"},
				{Method: "GET", Path: "/api/v1/api-keys/{id}", Description: "Get one API key (prefix only, no full key)"},
				{Method: "POST", Path: "/api/v1/api-keys", Params: "{name}", Required: []string{"name"}, Description: "Create an API key (full key returned once)"},
				{Method: "DELETE", Path: "/api/v1/api-keys/{id}", Description: "Revoke an API key"},
			},
		},
		{
			Title:       "Archives",
			Description: "List and restore archived (soft-deleted) records.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/archives", Description: "List archived categories, accounts, and cases"},
				{Method: "GET", Path: "/api/v1/archives/{id}", Description: "Get one archived category, account, or case by ID"},
				{Method: "POST", Path: "/api/v1/archives/restore", Params: "{\"categories\": [1], \"accounts\": [2], \"cases\": [3], \"with_children\": false}", Description: "Bulk-restore archived categories, accounts, and cases via JSON. Restoring a case also restores its parent account (and category if needed)."},
			},
		},
		{
			Title:       "Export / Import",
			Description: "Backup and restore data via JSON. The file carries format_version 1 and holds categories, tags, accounts, cases and their notes; settings and API keys are never included. IDs in the file are local to it, so import assigns new database IDs.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/export", Params: "?active_only=1&sections=categories,tags,accounts,cases", Description: "Download all data as JSON. Includes archived rows unless active_only=1; sections defaults to everything; case notes are embedded in each case."},
				{Method: "POST", Path: "/api/v1/export", Params: "?active_only=1&sections=categories,tags,accounts,cases", Description: "Same as GET, for browser form posts"},
				{Method: "POST", Path: "/api/v1/import", Params: "?conflict=duplicate|override&sections=categories,tags,accounts,cases", Required: []string{"body"}, Description: "Import a JSON body in the same shape returned by export (max 20 MB). conflict defaults to duplicate: duplicate always inserts, override updates a case matching the same account, title and due date. The accounts section requires categories, and cases requires accounts. Case notes are restored with their case; re-importing the same file in override mode does not duplicate them."},
			},
		},
		{
			Title:       "Utility",
			Description: "Session and health helpers.",
			Endpoints: []apiEndpoint{
				{Method: "GET", Path: "/api/v1/csrf", Description: "Return a CSRF token for cookie-based (browser) callers. API keys do not need it."},
				{Method: "GET", Path: "/health", Description: "Health check outside /api/v1. Returns {\"status\":\"ok\"}, or 500 if the database integrity check fails."},
			},
		},
	}
	s.render(w, "api_docs.html", data)
}

func (s *Server) pageError(w http.ResponseWriter, err error) {
	s.logger.Error("render page", "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func (s *Server) render(w http.ResponseWriter, page string, data pageData) {
	tpl, ok := s.templates[page]
	if !ok {
		s.logger.Error("missing template", "page", page)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tpl.ExecuteTemplate(w, "layout", data); err != nil {
		s.logger.Error("execute template", "page", page, "error", err)
	}
}
