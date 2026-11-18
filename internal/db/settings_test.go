package db

import "testing"

func TestSettingsRoundTrip(t *testing.T) {
	d := openTestDB(t)

	value, err := d.GetSetting(SettingUserEmail)
	if err != nil {
		t.Fatalf("get unset setting: %v", err)
	}
	if value != "" {
		t.Fatalf("unset setting = %q, want empty", value)
	}

	if err := d.SetSetting(SettingUserEmail, "user@example.com"); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	value, err = d.GetSetting(SettingUserEmail)
	if err != nil {
		t.Fatalf("get setting: %v", err)
	}
	if value != "user@example.com" {
		t.Fatalf("setting = %q, want user@example.com", value)
	}

	if err := d.SetSetting(SettingUserEmail, ""); err != nil {
		t.Fatalf("clear setting: %v", err)
	}
	value, err = d.GetSetting(SettingUserEmail)
	if err != nil {
		t.Fatalf("get cleared setting: %v", err)
	}
	if value != "" {
		t.Fatalf("cleared setting = %q, want empty", value)
	}
}
