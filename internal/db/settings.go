package db

import (
	"database/sql"
	"errors"
)

// SettingUserEmail holds the user's Salesforce login email. The sf CLI uses it
// as the default --target-org.
const SettingUserEmail = "user_email"

// GetSetting returns the stored value for key, or "" when it is unset.
func (d *DB) GetSetting(key string) (string, error) {
	var value string
	err := d.sql.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// SetSetting inserts or updates a key/value pair.
func (d *DB) SetSetting(key, value string) error {
	_, err := d.sql.Exec(`
		INSERT INTO settings(key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value)
	return err
}
