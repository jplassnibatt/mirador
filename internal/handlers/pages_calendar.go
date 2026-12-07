package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"mirador/internal/db"
)

// calendarWeekdays are the calendar columns, Monday first.
var calendarWeekdays = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// calendarViewCookie remembers the last view picked when the user navigates
// back to /calendar without a view parameter.
const calendarViewCookie = "mirador_calendar_view"

type calendarDay struct {
	Date      string
	Day       int
	InMonth   bool
	IsToday   bool
	IsPast    bool
	IsWeekend bool
	Cases     []db.Case
}

type calendarWeek struct {
	Days []calendarDay
}

type calendarView struct {
	View      string
	Label     string
	PrevURL   string
	NextURL   string
	TodayURL  string
	WeekURL   string
	MonthURL  string
	Weekdays  []string
	Weeks     []calendarWeek
	CaseCount int
}

func (s *Server) pageCalendar(w http.ResponseWriter, r *http.Request) {
	data, err := s.baseData(r, "Calendar", "calendar")
	if err != nil {
		s.pageError(w, err)
		return
	}
	view := calendarRequestedView(w, r)
	anchor := time.Now().In(time.Local)
	if value := strings.TrimSpace(r.URL.Query().Get("date")); value != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", value, time.Local); err == nil {
			anchor = parsed
		}
	}
	// Completed cases stay off the calendar unless "Show done" is on,
	// matching the Cases view.
	cases, err := s.store.ListCases(db.CaseFilter{HasDueDate: true, HideDone: !data.ShowDone})
	if err != nil {
		s.pageError(w, err)
		return
	}
	data.Calendar = buildCalendar(view, anchor, cases, db.Today())
	s.render(w, "calendar.html", data)
}

// calendarRequestedView picks the view from the query string, falls back to
// the remembered cookie, and defaults to the week. A view chosen in the URL is
// written back to the cookie so a later bare /calendar keeps it.
func calendarRequestedView(w http.ResponseWriter, r *http.Request) string {
	view := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("view")))
	if view == "week" || view == "month" {
		http.SetCookie(w, &http.Cookie{
			Name:     calendarViewCookie,
			Value:    view,
			Path:     "/",
			MaxAge:   365 * 24 * 60 * 60,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
		return view
	}
	if cookie, err := r.Cookie(calendarViewCookie); err == nil {
		if cookie.Value == "week" || cookie.Value == "month" {
			return cookie.Value
		}
	}
	return "week"
}

// buildCalendar lays out days for a week or a month and maps cases onto the
// day they are due.
func buildCalendar(view string, anchor time.Time, cases []db.Case, today string) calendarView {
	if view != "week" && view != "month" {
		view = "week"
	}
	anchor = time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, anchor.Location())

	byDate := make(map[string][]db.Case, len(cases))
	for _, caseRow := range cases {
		if caseRow.DueDate != "" {
			byDate[caseRow.DueDate] = append(byDate[caseRow.DueDate], caseRow)
		}
	}

	start, end := calendarBounds(view, anchor)
	result := calendarView{
		View:     view,
		Weekdays: calendarWeekdays,
		WeekURL:  calendarURL("week", anchor),
		MonthURL: calendarURL("month", anchor),
		TodayURL: calendarURL(view, parseDateOr(today, anchor)),
	}
	if view == "week" {
		if start.Month() == end.Month() {
			result.Label = fmt.Sprintf("%s %d–%d, %d", start.Month(), start.Day(), end.Day(), start.Year())
		} else {
			result.Label = fmt.Sprintf("%s – %s", start.Format("Jan 2, 2006"), end.Format("Jan 2, 2006"))
		}
		result.PrevURL = calendarURL(view, start.AddDate(0, 0, -7))
		result.NextURL = calendarURL(view, start.AddDate(0, 0, 7))
	} else {
		result.Label = anchor.Format("January 2006")
		result.PrevURL = calendarURL(view, shiftMonth(anchor, -1))
		result.NextURL = calendarURL(view, shiftMonth(anchor, 1))
	}

	var week calendarWeek
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		weekday := day.Weekday()
		date := day.Format("2006-01-02")
		dayCases := byDate[date]
		result.CaseCount += len(dayCases)
		week.Days = append(week.Days, calendarDay{
			Date:      date,
			Day:       day.Day(),
			InMonth:   view == "week" || day.Month() == anchor.Month(),
			IsToday:   date == today,
			IsPast:    date < today,
			IsWeekend: weekday == time.Saturday || weekday == time.Sunday,
			Cases:     dayCases,
		})
		if len(week.Days) == len(calendarWeekdays) {
			result.Weeks = append(result.Weeks, week)
			week = calendarWeek{}
		}
	}
	if len(week.Days) > 0 {
		result.Weeks = append(result.Weeks, week)
	}
	return result
}

// calendarBounds returns the first and last day the grid covers: the whole
// Monday-Sunday week for the week view, or whole weeks covering the month.
func calendarBounds(view string, anchor time.Time) (time.Time, time.Time) {
	if view == "week" {
		start := startOfWeek(anchor)
		return start, start.AddDate(0, 0, len(calendarWeekdays)-1)
	}
	first := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, anchor.Location())
	last := first.AddDate(0, 1, -1)
	end := last
	for end.Weekday() != time.Sunday {
		end = end.AddDate(0, 0, 1)
	}
	return startOfWeek(first), end
}

func startOfWeek(t time.Time) time.Time {
	offset := (int(t.Weekday()) + 6) % 7 // Monday = 0
	return t.AddDate(0, 0, -offset)
}

func shiftMonth(t time.Time, delta int) time.Time {
	return time.Date(t.Year(), t.Month()+time.Month(delta), 1, 0, 0, 0, 0, t.Location())
}

func calendarURL(view string, date time.Time) string {
	return "/calendar?view=" + view + "&date=" + date.Format("2006-01-02")
}

func parseDateOr(value string, fallback time.Time) time.Time {
	if parsed, err := time.ParseInLocation("2006-01-02", value, time.Local); err == nil {
		return parsed
	}
	return fallback
}
