package db

import (
	"database/sql"
	"math"
	"strings"
	"time"
)

// Category is a top-level grouping of accounts.
type Category struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Color     string  `json:"color"`
	SortOrder float64 `json:"sort_order"`
	Expanded  bool    `json:"expanded"`
	DeletedAt *string `json:"deleted_at,omitempty"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// Tag is a reusable label with a color fixed at creation.
type Tag struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Color      string  `json:"color"`
	DeletedAt  *string `json:"deleted_at,omitempty"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
	UsageCount int     `json:"usage_count"`
}

// Account is a customer/account that belongs to exactly one category.
type Account struct {
	ID           int64   `json:"id"`
	CategoryID   int64   `json:"category_id"`
	Name         string  `json:"name"`
	SFDC         string  `json:"sfdc"`
	Subdomain    string  `json:"subdomain"`
	CSMName      string  `json:"csm_name"`
	CSMLink      string  `json:"csm_link"`
	AEName       string  `json:"ae_name"`
	AELink       string  `json:"ae_link"`
	SlackChannel string  `json:"chatapp_channel"`
	Arr          string  `json:"arr"`
	ChurnRisk    *bool   `json:"churn_risk"`
	RenewalDate  string  `json:"renewal_date"`
	Notes        string  `json:"details"`
	DeletedAt    *string `json:"deleted_at,omitempty"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
	AIUpdatedAt  *string `json:"ai_updated_at,omitempty"`
	CategoryName string  `json:"category_name"`
	Tags         []Tag   `json:"tags"`
	Cases        []Case  `json:"cases,omitempty"`
}

// Case is a single to-do item belonging to an account.
type Case struct {
	ID           int64      `json:"id"`
	AccountID    int64      `json:"account_id"`
	Title        string     `json:"title"`
	Ticket       string     `json:"ticket"`
	Details      string     `json:"details"`
	NotesCount   int        `json:"notes_count"`
	Notes        []CaseNote `json:"notes"`
	DueDate      string     `json:"due_date"`
	Completed    bool       `json:"completed"`
	CompletedAt  *string    `json:"completed_at,omitempty"`
	SortOrder    float64    `json:"sort_order"`
	DeletedAt    *string    `json:"deleted_at,omitempty"`
	CreatedAt    string     `json:"created_at"`
	UpdatedAt    string     `json:"updated_at"`
	AccountName  string     `json:"account_name"`
	CategoryID   int64      `json:"category_id"`
	CategoryName string     `json:"category_name"`
	Overdue      bool       `json:"overdue"`

	// SFDC Case ID for Salesforce integration. Can be set on the case directly
	// or inherited from the parent account's SFDC field.
	SFDCCaseID string `json:"sfdc_case_id,omitempty"`

	// Inherited from the parent account, displayed on the cases page.
}

// CaseNote is a timestamped note attached to a case.
type CaseNote struct {
	ID        int64  `json:"id"`
	CaseID    int64  `json:"case_id"`
	Note      string `json:"note"`
	CreatedAt string `json:"created_at"`
}

// CaseFilter narrows a case list query. Slice fields match any of their
// values; slices are combined with AND.
type CaseFilter struct {
	AccountID      int64
	CategoryIDs    []int64
	TagIDs         []int64
	Search         string
	CSMNames       []string
	AENames        []string
	ChurnRisks     []bool
	HideDone       bool
	CompletedOnly  bool
	Overdue        bool
	HasDueDate     bool
	NoDueDate      bool
	IncludeDeleted bool
}

// AccountFilter narrows an account list query. Slice fields match any of their
// values; slices are combined with AND.
type AccountFilter struct {
	CategoryIDs    []int64
	TagIDs         []int64
	Name           string
	CSMNames       []string
	AENames        []string
	ChurnRisks     []bool
	IncludeDeleted bool
	// AIStaleDays keeps accounts never updated by AI or last updated by AI
	// more than this many days ago. Zero disables the filter.
	AIStaleDays int
}

// placeholders returns a comma-separated list of n SQL bind markers.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// anySlice widens a typed slice for use as SQL arguments.
func anySlice[T any](values []T) []any {
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return args
}

// APIKey is a credential for script/automation access to the API.
// The full key value is only returned once at creation; afterwards only the
// prefix is stored and displayed.
type APIKey struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	KeyPrefix  string  `json:"key_prefix"`
	KeyHash    string  `json:"-"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
	ExpiresAt  *string `json:"expires_at,omitempty"`
}

// Today returns the local date in the date-only format used by due_date.
func Today() string { return time.Now().Format("2006-01-02") }

func nullString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	s := value.String
	return &s
}

func stringValue(value sql.NullString) string {
	if !value.Valid {
		return ""
	}
	return value.String
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
