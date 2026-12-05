-- Mirador baseline schema. A fresh database is created from this file in one
-- step; later schema changes are added as new numbered migrations.
-- The schema_version table itself is created by the migration runner before
-- this file is applied.

CREATE TABLE categories (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    color TEXT NOT NULL DEFAULT '#000000',
    sort_order INTEGER NOT NULL DEFAULT 0,
    expanded INTEGER NOT NULL DEFAULT 1 CHECK (expanded IN (0, 1)),
    deleted_at TEXT,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Partial unique indexes let a name be reused after a soft delete while still
-- giving import conflict handling a reliable active-name match.
CREATE UNIQUE INDEX idx_categories_name_active
    ON categories(name) WHERE deleted_at IS NULL;
CREATE INDEX idx_categories_sort_order ON categories(sort_order, name);
CREATE INDEX idx_categories_deleted_at ON categories(deleted_at);

CREATE TABLE tags (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    color TEXT NOT NULL DEFAULT '#000000',
    deleted_at TEXT,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX idx_tags_name_active ON tags(name) WHERE deleted_at IS NULL;
CREATE INDEX idx_tags_deleted_at ON tags(deleted_at);

CREATE TABLE accounts (
    id INTEGER PRIMARY KEY,
    category_id INTEGER NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    sfdc TEXT,
    subdomain TEXT,
    csm_name TEXT,
    csm_link TEXT,
    ae_name TEXT,
    ae_link TEXT,
    chatapp_channel TEXT,
    arr TEXT,
    churn_risk BOOL NULL,
    renewal_date TEXT,
    notes TEXT,
    ai_updated_at TEXT,
    deleted_at TEXT,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX idx_accounts_category_name_active
    ON accounts(category_id, name) WHERE deleted_at IS NULL;
CREATE INDEX idx_accounts_category_name ON accounts(category_id, name);
CREATE INDEX idx_accounts_deleted_at ON accounts(deleted_at);

CREATE TABLE account_tags (
    account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (account_id, tag_id)
);

CREATE INDEX idx_account_tags_tag ON account_tags(tag_id);

CREATE TABLE cases (
    id INTEGER PRIMARY KEY,
    account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    ticket TEXT,
    sfdc_case_id TEXT,
    notes TEXT,
    -- NULL means the case has no due date.
    due_date TEXT CHECK (due_date IS NULL OR due_date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    completed INTEGER NOT NULL DEFAULT 0 CHECK (completed IN (0, 1)),
    completed_at TEXT,
    sort_order REAL NOT NULL DEFAULT 0,
    deleted_at TEXT,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_cases_due_order ON cases(due_date, sort_order, id);
CREATE INDEX idx_cases_account ON cases(account_id);
CREATE INDEX idx_cases_deleted_at ON cases(deleted_at);
CREATE INDEX idx_cases_completed ON cases(completed, completed_at);
CREATE INDEX idx_cases_sfdc_case_id ON cases(sfdc_case_id);

CREATE TABLE case_notes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    case_id INTEGER NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
    note TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_case_notes_case_id ON case_notes(case_id);
CREATE INDEX idx_case_notes_created_at ON case_notes(created_at);

CREATE TABLE api_keys (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    key_prefix TEXT NOT NULL,
    key_hash TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_used_at TEXT,
    expires_at TEXT
);

CREATE INDEX idx_api_keys_prefix ON api_keys(key_prefix);

CREATE TABLE settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
