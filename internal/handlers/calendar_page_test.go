package handlers_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mirador/internal/db"
)

func TestCalendarPageRendersDueCases(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)
	createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "Calendar widget",
		"due_date":   "2030-06-03",
	})

	for _, path := range []string{
		"/calendar?view=month&date=2030-06-03",
		"/calendar?view=week&date=2030-06-03",
	} {
		expectPageContains(t, api, path, "Calendar widget")
		expectPageContains(t, api, path, "Mon</th>")
		expectPageContains(t, api, path, "Sun</th>")
	}
}

func TestCalendarViewDefaultsToWeekAndPersists(t *testing.T) {
	api, _ := newTestAPI(t)

	status, body := api.page("/calendar")
	if status != http.StatusOK {
		t.Fatalf("GET /calendar status = %d, want 200", status)
	}
	if !strings.Contains(body, `class="calendar week"`) {
		t.Fatal("bare /calendar should render the week view")
	}

	resp := api.request(http.MethodGet, "/calendar?view=month", nil, nil)
	resp.Body.Close()
	var remembered string
	for _, cookie := range resp.Cookies() {
		if cookie.Name == calendarViewCookieForTest {
			remembered = cookie.Value
		}
	}
	if remembered != "month" {
		t.Fatalf("view cookie = %q, want month", remembered)
	}

	resp = api.request(http.MethodGet, "/calendar", nil, map[string]string{"Cookie": calendarViewCookieForTest + "=month"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /calendar with cookie status = %d, want 200", resp.StatusCode)
	}
	body = readBody(t, resp.Body)
	resp.Body.Close()
	if !strings.Contains(body, `class="calendar month"`) {
		t.Fatal("remembered month view should render after reload")
	}
}

const calendarViewCookieForTest = "mirador_calendar_view"

// Drag-and-drop rescheduling reads these attributes: the day cell is the
// dropzone, the chip carries its current date and order.
func TestCalendarCasesAreDraggable(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)
	createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "Draggable widget",
		"due_date":   "2030-06-04",
	})

	status, body := api.page("/calendar?view=week&date=2030-06-04")
	if status != http.StatusOK {
		t.Fatalf("GET /calendar status = %d, want 200", status)
	}
	for _, want := range []string{
		`data-date="2030-06-04"`,
		`draggable="true"`,
		`data-due-date="2030-06-04"`,
		`data-sort-order="`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("calendar markup missing %s", want)
		}
	}
}

func TestCalendarShowDoneToggle(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)
	finished := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "Finished widget",
		"due_date":   "2030-06-05",
	})
	resp := api.request(http.MethodPut, fmt.Sprintf("/api/v1/cases/%d", finished.ID), []byte(`{"completed":true}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete case status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()

	status, body := api.page("/calendar?view=month&date=2030-06-05")
	if status != http.StatusOK {
		t.Fatalf("GET /calendar status = %d, want 200", status)
	}
	if strings.Contains(body, "Finished widget") {
		t.Fatal("completed case should be hidden until Show done is on")
	}
	if !strings.Contains(body, `aria-checked="false"`) {
		t.Fatal("Show done toggle should start unchecked")
	}

	status, body = api.page("/calendar?view=month&date=2030-06-05&show_done=1")
	if status != http.StatusOK {
		t.Fatalf("GET /calendar?show_done=1 status = %d, want 200", status)
	}
	if !strings.Contains(body, "Finished widget") {
		t.Fatal("completed case should render when Show done is on")
	}
	if !strings.Contains(body, `aria-checked="true"`) {
		t.Fatal("Show done toggle should render checked")
	}
	if !strings.Contains(body, `cal-case done`) {
		t.Fatal("completed case should carry the done marker")
	}
}
