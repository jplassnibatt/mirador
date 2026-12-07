package handlers

import (
	"testing"
	"time"

	"mirador/internal/db"
)

func TestBuildCalendarMonthGrid(t *testing.T) {
	anchor := time.Date(2026, 12, 7, 0, 0, 0, 0, time.Local) // Monday
	cases := []db.Case{
		{ID: 1, Title: "Due Monday", AccountID: 3, DueDate: "2026-12-07"},
		{ID: 2, Title: "Due Saturday", DueDate: "2026-12-05"},
	}
	got := buildCalendar("month", anchor, cases, "2026-12-07")

	if got.View != "month" {
		t.Fatalf("view = %q, want month", got.View)
	}
	if len(got.Weeks) != 5 {
		t.Fatalf("weeks = %d, want 5", len(got.Weeks))
	}
	for _, week := range got.Weeks {
		if len(week.Days) != 7 {
			t.Fatalf("week has %d days, want 7", len(week.Days))
		}
	}

	if first := got.Weeks[0].Days[0]; first.Date != "2026-11-30" || first.InMonth {
		t.Fatalf("first cell = %+v, want Monday 2026-11-30 padding", first)
	}
	if last := got.Weeks[len(got.Weeks)-1].Days[6]; last.Date != "2027-01-03" || last.InMonth {
		t.Fatalf("last cell = %+v, want Sunday 2027-01-03 padding", last)
	}
	monday := got.Weeks[1].Days[0]
	if monday.Date != "2026-12-07" || !monday.IsToday || len(monday.Cases) != 1 || monday.Cases[0].Title != "Due Monday" {
		t.Fatalf("Monday cell = %+v", monday)
	}
	saturday := got.Weeks[0].Days[5]
	if saturday.Date != "2026-12-05" || !saturday.IsWeekend || len(saturday.Cases) != 1 || saturday.Cases[0].Title != "Due Saturday" {
		t.Fatalf("Saturday cell = %+v", saturday)
	}
	if got.CaseCount != 2 {
		t.Fatalf("case count = %d, want both cases", got.CaseCount)
	}
	if got.Label != "December 2026" {
		t.Fatalf("label = %q", got.Label)
	}
	if got.PrevURL != "/calendar?view=month&date=2026-11-01" || got.NextURL != "/calendar?view=month&date=2027-01-01" {
		t.Fatalf("navigation = %q / %q", got.PrevURL, got.NextURL)
	}
}

func TestBuildCalendarWeekLayout(t *testing.T) {
	anchor := time.Date(2026, 12, 9, 0, 0, 0, 0, time.Local) // Wednesday
	got := buildCalendar("week", anchor, nil, "2026-12-07")

	if len(got.Weeks) != 1 || len(got.Weeks[0].Days) != 7 {
		t.Fatalf("week layout = %+v", got.Weeks)
	}
	if got.Weeks[0].Days[0].Date != "2026-12-07" || got.Weeks[0].Days[6].Date != "2026-12-13" {
		t.Fatalf("week days = %+v", got.Weeks[0].Days)
	}
	if !got.Weeks[0].Days[5].IsWeekend || !got.Weeks[0].Days[6].IsWeekend {
		t.Fatal("Saturday and Sunday should be weekend days")
	}
	if got.PrevURL != "/calendar?view=week&date=2026-11-30" || got.NextURL != "/calendar?view=week&date=2026-12-14" {
		t.Fatalf("navigation = %q / %q", got.PrevURL, got.NextURL)
	}
	if got.TodayURL != "/calendar?view=week&date=2026-12-07" {
		t.Fatalf("today url = %q", got.TodayURL)
	}
	if got.Label != "December 7–13, 2026" {
		t.Fatalf("label = %q", got.Label)
	}
}

func TestBuildCalendarDefaultsToWeek(t *testing.T) {
	anchor := time.Date(2026, 12, 9, 0, 0, 0, 0, time.Local)
	for _, view := range []string{"", "nonsense"} {
		got := buildCalendar(view, anchor, nil, "2026-12-07")
		if got.View != "week" || len(got.Weeks) != 1 {
			t.Fatalf("view %q = %q with %d weeks, want one week", view, got.View, len(got.Weeks))
		}
	}
}
