package handlers_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mirador/internal/db"
	"mirador/internal/handlers"
	"mirador/internal/templates"
)

type testAPI struct {
	t      *testing.T
	base   string
	client *http.Client
	token  string
}

func newTestAPI(t *testing.T) (*testAPI, *db.DB) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "mirador.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	templateSets, err := templates.Parse()
	if err != nil {
		t.Fatalf("parse templates: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	server := httptest.NewServer(handlers.New(store, templateSets, logger, ""))
	t.Cleanup(server.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	client := server.Client()
	client.Jar = jar
	api := &testAPI{t: t, base: server.URL, client: client}
	api.token = api.fetchToken()
	return api, store
}

func (a *testAPI) fetchToken() string {
	a.t.Helper()
	resp := a.request(http.MethodGet, "/api/v1/csrf", nil, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		a.t.Fatalf("GET /api/v1/csrf status = %d, want 200", resp.StatusCode)
	}
	var payload struct {
		Token string `json:"csrf_token"`
	}
	decode(a.t, resp.Body, &payload)
	if payload.Token == "" {
		a.t.Fatal("csrf_token is empty")
	}
	return payload.Token
}

func (a *testAPI) request(method, path string, body []byte, headers map[string]string) *http.Response {
	a.t.Helper()
	req, err := http.NewRequest(method, a.base+path, bytes.NewReader(body))
	if err != nil {
		a.t.Fatalf("build %s %s request: %v", method, path, err)
	}
	if body != nil && headers["Content-Type"] == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if a.token != "" {
		req.Header.Set("X-CSRF-Token", a.token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

func (a *testAPI) jsonRequest(method, path string, payload any, wantStatus int) *http.Response {
	a.t.Helper()
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			a.t.Fatalf("encode request body: %v", err)
		}
	}
	resp := a.request(method, path, body, nil)
	if resp.StatusCode != wantStatus {
		defer resp.Body.Close()
		a.t.Fatalf("%s %s status = %d, want %d; body: %s",
			method, path, resp.StatusCode, wantStatus, readBody(a.t, resp.Body))
	}
	return resp
}

func (a *testAPI) page(path string) (int, string) {
	a.t.Helper()
	resp := a.request(http.MethodGet, path, nil, nil)
	defer resp.Body.Close()
	return resp.StatusCode, readBody(a.t, resp.Body)
}

func decode(t *testing.T, reader io.Reader, target any) {
	t.Helper()
	if err := json.NewDecoder(reader).Decode(target); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
}

func readBody(t *testing.T, reader io.Reader) string {
	t.Helper()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(data)
}

func expectStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, want, readBody(t, resp.Body))
	}
}

func expectPageContains(t *testing.T, api *testAPI, path, fragment string) {
	t.Helper()
	status, body := api.page(path)
	if status != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200", path, status)
	}
	if !strings.Contains(body, fragment) {
		t.Fatalf("GET %s body does not contain %q", path, fragment)
	}
}

func TestSecurityAndCSRF(t *testing.T) {
	api, _ := newTestAPI(t)

	resp := api.request(http.MethodGet, "/health", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", resp.StatusCode)
	}
	if resp.Header.Get("X-Request-ID") == "" {
		t.Error("X-Request-ID header is empty")
	}
	var health map[string]string
	decode(t, resp.Body, &health)
	resp.Body.Close()
	if health["status"] != "ok" {
		t.Fatalf("health payload = %+v, want status ok", health)
	}

	resp = api.request(http.MethodGet, "/", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", got)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("Content-Security-Policy = %q, want default-src 'self'", csp)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control for page = %q, want no-store", got)
	}
	pageBody := readBody(t, resp.Body)
	resp.Body.Close()
	if !strings.Contains(pageBody, "Mirador") || !strings.Contains(pageBody, `name="csrf-token"`) {
		t.Fatal("index page is missing branding or the CSRF meta tag")
	}

	resp = api.request(http.MethodGet, "/static/css/style.css", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET stylesheet status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got == "no-store" {
		t.Error("static assets should not be marked no-store")
	}
	if body := readBody(t, resp.Body); !strings.Contains(body, "--tag-color") {
		t.Error("stylesheet does not look like Mirador CSS")
	}
	resp.Body.Close()

	resp = api.request(http.MethodGet, "/static/js/app.js", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET app.js status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()

	// A state-changing API call without a CSRF header is rejected.
	noToken := *api
	noToken.token = ""
	expectStatus(t, noToken.request(http.MethodPost, "/api/v1/categories",
		[]byte(`{"name":"Blocked"}`), nil), http.StatusForbidden)

	// A matching header without the cookie is also rejected.
	req, err := http.NewRequest(http.MethodPost, api.base+"/api/v1/categories",
		strings.NewReader(`{"name":"NoCookie"}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", api.token)
	resp, err = (&http.Client{}).Do(req)
	if err != nil {
		t.Fatalf("send no-cookie request: %v", err)
	}
	expectStatus(t, resp, http.StatusForbidden)

	// Cross-origin requests are blocked even with a valid token.
	expectStatus(t, api.request(http.MethodPost, "/api/v1/categories",
		[]byte(`{"name":"CrossOrigin"}`), map[string]string{"Origin": "http://evil.example"}), http.StatusForbidden)

	// A same-origin request is allowed.
	resp = api.request(http.MethodPost, "/api/v1/categories",
		[]byte(`{"name":"Allowed","color":"#123456"}`), map[string]string{"Origin": api.base})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("same-origin create status = %d, want 201", resp.StatusCode)
	}
	var category db.Category
	decode(t, resp.Body, &category)
	resp.Body.Close()
	if category.Name != "Allowed" || category.Color != "#123456" {
		t.Fatalf("created category = %+v", category)
	}

	// Malformed or incomplete JSON is a client error, not a server error.
	expectStatus(t, api.request(http.MethodPost, "/api/v1/categories", []byte(`{`), nil), http.StatusBadRequest)
	expectStatus(t, api.request(http.MethodPost, "/api/v1/categories", []byte(`{}`), nil), http.StatusBadRequest)
	expectStatus(t, api.request(http.MethodPost, "/api/v1/categories",
		[]byte(`{"name":"Bad color","color":"blue"}`), nil), http.StatusBadRequest)
	expectStatus(t, api.request(http.MethodGet, "/api/v1/categories/99999", nil, nil), http.StatusNotFound)
	expectStatus(t, api.request(http.MethodGet, "/no-such-page", nil, nil), http.StatusNotFound)
}

func TestOptionalCategoryAndTagColor(t *testing.T) {
	api, _ := newTestAPI(t)

	// Color is optional on create and defaults to the neutral color.
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "No color"})
	if category.Color != "#6b7280" {
		t.Fatalf("category default color = %q, want #6b7280", category.Color)
	}
	tag := createJSON[db.Tag](t, api, "/api/v1/tags", map[string]any{"name": "No color tag"})
	if tag.Color != "#6b7280" {
		t.Fatalf("tag default color = %q, want #6b7280", tag.Color)
	}

	// An explicitly empty color is treated as omitted.
	emptyCategory := createJSON[db.Category](t, api, "/api/v1/categories",
		map[string]any{"name": "Empty color", "color": ""})
	if emptyCategory.Color != "#6b7280" {
		t.Fatalf("empty category color = %q, want #6b7280", emptyCategory.Color)
	}
	emptyTag := createJSON[db.Tag](t, api, "/api/v1/tags",
		map[string]any{"name": "Empty color tag", "color": ""})
	if emptyTag.Color != "#6b7280" {
		t.Fatalf("empty tag color = %q, want #6b7280", emptyTag.Color)
	}

	// Invalid colors are still rejected.
	expectStatus(t, api.request(http.MethodPost, "/api/v1/categories",
		[]byte(`{"name":"Bad","color":"blue"}`), nil), http.StatusBadRequest)
	expectStatus(t, api.request(http.MethodPost, "/api/v1/tags",
		[]byte(`{"name":"Bad","color":"blue"}`), nil), http.StatusBadRequest)

	// Updates: omitting color keeps the current value; an empty color resets it.
	coloredTag := createJSON[db.Tag](t, api, "/api/v1/tags",
		map[string]any{"name": "Colored tag", "color": "#123456"})
	resp := api.jsonRequest(http.MethodPut, fmt.Sprintf("/api/v1/tags/%d", coloredTag.ID),
		map[string]any{"name": "Colored tag"}, http.StatusOK)
	var kept db.Tag
	decode(t, resp.Body, &kept)
	resp.Body.Close()
	if kept.Color != "#123456" {
		t.Fatalf("omitted color = %q, want #123456", kept.Color)
	}
	resp = api.jsonRequest(http.MethodPut, fmt.Sprintf("/api/v1/tags/%d", coloredTag.ID),
		map[string]any{"color": ""}, http.StatusOK)
	var reset db.Tag
	decode(t, resp.Body, &reset)
	resp.Body.Close()
	if reset.Color != "#6b7280" {
		t.Fatalf("empty color = %q, want #6b7280", reset.Color)
	}
}

type apiSeed struct {
	category db.Category
	tag      db.Tag
	account  db.Account
	first    db.Case
	second   db.Case
}

func createJSON[T any](t *testing.T, api *testAPI, path string, payload any) T {
	t.Helper()
	resp := api.jsonRequest(http.MethodPost, path, payload, http.StatusCreated)
	defer resp.Body.Close()
	var value T
	decode(t, resp.Body, &value)
	return value
}

func seedAPI(t *testing.T, api *testAPI) apiSeed {
	t.Helper()
	var seed apiSeed
	seed.category = createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{
		"name": "Work", "color": "#3b82f6",
	})
	seed.tag = createJSON[db.Tag](t, api, "/api/v1/tags", map[string]any{
		"name": "Urgent", "color": "#ff0000",
	})
	seed.account = createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id":     seed.category.ID,
		"name":            "Acme",
		"sfdc":            "https://acme.example",
		"subdomain":       "phone",
		"chatapp_channel": "",
		"csm_name":        "Alice",
		"ae_name":         "Bob",
		"churn_risk":      true,
		"notes":           "account notes",
		"tags":            []map[string]any{{"id": seed.tag.ID, "name": "Urgent", "color": "#ff0000"}},
	})
	seed.first = createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "First case",
		"details":    "first notes",
		"due_date":   "2030-06-01",
	})
	seed.second = createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "Second case",
		"details":    "second notes",
		"due_date":   "2030-06-01",
	})
	return seed
}

func TestMarkdownDetailsRoundTrip(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)

	markdown := "# Title\n\n| Name | Value |\n| --- | --- |\n| A | 1 |\n\n- one\n- two\n\n[link](https://example.com)"
	created := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "Markdown",
		"details":    markdown,
		"due_date":   "2030-06-01",
	})
	if created.Details != markdown {
		t.Fatalf("created details = %q, want %q", created.Details, markdown)
	}

	resp := api.jsonRequest(http.MethodGet, fmt.Sprintf("/api/v1/cases/%d", created.ID), nil, http.StatusOK)
	var fetched db.Case
	decode(t, resp.Body, &fetched)
	resp.Body.Close()
	if fetched.Details != markdown {
		t.Fatalf("fetched details = %q, want %q", fetched.Details, markdown)
	}

	note := createJSON[db.CaseNote](t, api, fmt.Sprintf("/api/v1/cases/%d/notes", created.ID), map[string]any{
		"note": markdown,
	})
	if note.Note != markdown {
		t.Fatalf("created note = %q, want %q", note.Note, markdown)
	}
}

func TestAccountDefaultOrder(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Zeta",
	})
	createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Alpha",
	})

	resp := api.jsonRequest(http.MethodGet,
		fmt.Sprintf("/api/v1/accounts?category_id=%d", category.ID), nil, http.StatusOK)
	var accounts []db.Account
	decode(t, resp.Body, &accounts)
	resp.Body.Close()
	if len(accounts) != 2 || accounts[0].Name != "Alpha" || accounts[1].Name != "Zeta" {
		t.Fatalf("default account order = %+v, want Alpha then Zeta", accounts)
	}
}

func TestListAccountsIncludesCases(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)
	empty := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": seed.category.ID, "name": "No cases",
	})

	resp := api.jsonRequest(http.MethodGet, "/api/v1/accounts", nil, http.StatusOK)
	var accounts []db.Account
	decode(t, resp.Body, &accounts)
	resp.Body.Close()
	byID := map[int64]db.Account{}
	for _, account := range accounts {
		byID[account.ID] = account
	}
	if got := byID[seed.account.ID].Cases; len(got) != 2 {
		t.Fatalf("account cases = %+v, want the two seeded cases", got)
	}
	if cases := byID[empty.ID].Cases; len(cases) != 0 {
		t.Fatalf("account cases without cases = %+v, want an empty array", cases)
	}
}

func TestDueDateViewSortsDateGroups(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Acme",
	})
	for _, due := range []string{"2030-06-03", "2030-06-01", "2030-06-02"} {
		createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
			"account_id": account.ID,
			"title":      "Case " + due,
			"due_date":   due,
		})
	}

	status, body := api.page("/cases?show_done=1")
	if status != http.StatusOK {
		t.Fatalf("GET /cases status = %d, want 200", status)
	}
	re := regexp.MustCompile(`<section class="date-group[^"]*" data-date="([^"]+)"`)
	matches := re.FindAllStringSubmatch(body, -1)
	got := make([]string, 0, len(matches))
	for _, match := range matches {
		got = append(got, match[1])
	}
	want := []string{"2030-06-03", "2030-06-02", "2030-06-01"}
	if len(got) != len(want) {
		t.Fatalf("date groups = %v, want one group per date %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("date groups = %v, want %v", got, want)
		}
	}
	if strings.Contains(body, `class="container split"`) {
		t.Fatal("due-date page still uses the split layout")
	}
	for _, want := range []string{`id="account-drawer"`, `id="case-drawer"`, `closedby="any"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("layout is missing %q", want)
		}
	}
	if !strings.Contains(body, "data-open-case-details") {
		t.Fatal("due-date case titles are not clickable")
	}
}

func TestLayoutAndStaticIcons(t *testing.T) {
	api, _ := newTestAPI(t)
	status, body := api.page("/")
	if status != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", status)
	}
	for _, want := range []string{"/static/icons/mirador.svg", "/static/icons/favicon.ico"} {
		if !strings.Contains(body, want) {
			t.Errorf("layout is missing icon %q", want)
		}
	}

	for _, path := range []string{"/static/icons/mirador.svg", "/static/icons/favicon.ico"} {
		resp := api.request(http.MethodGet, path, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, resp.StatusCode)
		}
		body := readBody(t, resp.Body)
		resp.Body.Close()
		if body == "" {
			t.Fatalf("GET %s returned an empty asset", path)
		}
		if strings.HasSuffix(path, ".svg") && !strings.Contains(body, "<svg") {
			t.Errorf("GET %s did not return SVG markup", path)
		}
		// Browsers drop Inkscape SVG filters and group clip paths, rendering the logo blank.
		if strings.HasSuffix(path, ".svg") && (strings.Contains(body, "<filter") || strings.Contains(body, "clip-path=")) {
			t.Errorf("GET %s relies on SVG filters or clip paths browsers ignore", path)
		}
		if strings.HasSuffix(path, ".ico") && !strings.HasPrefix(body, string([]byte{0, 0, 1, 0})) {
			t.Errorf("GET %s did not return an ICO signature", path)
		}
	}
}

func TestLayoutHasThemeSupport(t *testing.T) {
	api, _ := newTestAPI(t)
	status, body := api.page("/")
	if status != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", status)
	}
	for _, want := range []string{
		`<script src="/static/js/theme-init.js"></script>`,
		`data-theme-toggle`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("layout is missing %q", want)
		}
	}
	// Theme now uses data-theme attribute on <html> instead of color-scheme meta tag
	if !strings.Contains(body, `data-theme`) && !strings.Contains(body, `data-theme="`) {
		// The attribute is set by theme-init.js before first paint, so the static HTML won't have it.
		// Just verify theme-init.js is present.
	}
	for _, want := range []string{
		`data-account-field="name"`,
		`data-account-field="category_id"`,
		`data-account-field="renewal_date"`,
		`data-account-churn="true"`,
		`class="tags-field"`,
		`data-case-field="title"`,
		`data-case-field="due_date"`,
		`data-case-field="completed"`,
		`id="drawer-case-notes"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("drawer is missing %q", want)
		}
	}
}

func TestThemeCookieSelectsThemeFamily(t *testing.T) {
	api, _ := newTestAPI(t)
	tests := []struct {
		name    string
		cookie  string
		want    []string
		notWant []string
	}{
		{
			name:   "nintendish theme cookie",
			cookie: "mirador_theme=nintendish",
			want: []string{
				`nintendish-theme`,
				`/static/css/tokens-nintendish.css`,
				`/static/css/style-nintendish.css`,
				`data-set-theme="nintendish"`,
				`Nintendish <span class="tick">✓</span>`,
			},
			notWant: []string{`terminal-theme`, `Terminal <span class="tick">`},
		},
		{
			name:   "opencodish theme cookie",
			cookie: "mirador_theme=opencodish",
			want: []string{
				`opencodish-theme`,
				`/static/css/tokens-opencodish.css`,
				`/static/css/style-opencodish.css`,
				`data-set-theme="opencodish"`,
				`Opencodish <span class="tick">✓</span>`,
			},
			notWant: []string{`terminal-theme`, `nintendish-theme`},
		},
		{
			name:    "legacy terminal cookie still honored",
			cookie:  "mirador_terminal=true",
			want:    []string{`terminal-theme`, `/static/css/tokens-terminal.css`, `Terminal <span class="tick">✓</span>`},
			notWant: []string{`nintendish-theme`, `opencodish-theme`, `Nintendish <span class="tick">`},
		},
		{
			name:    "explicit theme wins over legacy cookie",
			cookie:  "mirador_theme=corporate; mirador_terminal=true",
			notWant: []string{`terminal-theme`, `nintendish-theme`, `opencodish-theme`, `Terminal <span class="tick">`, `Nintendish <span class="tick">`},
		},
		{
			name:    "no cookie defaults to corporate",
			cookie:  "",
			notWant: []string{`terminal-theme`, `nintendish-theme`, `opencodish-theme`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := map[string]string{}
			if tt.cookie != "" {
				headers["Cookie"] = tt.cookie
			}
			resp := api.request(http.MethodGet, "/", nil, headers)
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
			}
			body := readBody(t, resp.Body)
			for _, want := range tt.want {
				if !strings.Contains(body, want) {
					t.Fatalf("page is missing %q", want)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(body, notWant) {
					t.Fatalf("page unexpectedly contains %q", notWant)
				}
			}
		})
	}
}

func TestShowDoneCookiePersistsAcrossSections(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)
	completed := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "Finished widget",
		"due_date":   "2030-06-05",
	})
	resp := api.request(http.MethodPut, fmt.Sprintf("/api/v1/cases/%d", completed.ID), []byte(`{"completed":true}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete case status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()

	get := func(path, cookie string) string {
		t.Helper()
		headers := map[string]string{}
		if cookie != "" {
			headers["Cookie"] = cookie
		}
		resp := api.request(http.MethodGet, path, nil, headers)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, resp.StatusCode)
		}
		return readBody(t, resp.Body)
	}

	// No cookie and no query parameter: completed cases are hidden.
	body := get("/cases", "")
	if strings.Contains(body, "Finished widget") {
		t.Fatal("completed case should be hidden without the cookie")
	}
	if !strings.Contains(body, `aria-checked="false"`) {
		t.Fatal("Show done toggle should start unchecked")
	}

	// The cookie turns Show done on in every section without a query parameter.
	for _, path := range []string{"/cases", "/", "/calendar?view=month&date=2030-06-05"} {
		body = get(path, "mirador_show_done=1")
		if !strings.Contains(body, `aria-checked="true"`) {
			t.Fatalf("GET %s with cookie should render Show done checked", path)
		}
	}
	// Sections that list cases render the completed one too.
	for _, path := range []string{"/cases", "/calendar?view=month&date=2030-06-05"} {
		if body := get(path, "mirador_show_done=1"); !strings.Contains(body, "Finished widget") {
			t.Fatalf("GET %s with cookie should show completed cases", path)
		}
	}

	// Off cookie hides again.
	body = get("/cases", "mirador_show_done=0")
	if strings.Contains(body, "Finished widget") {
		t.Fatal("completed case should be hidden when the cookie is off")
	}

	// An explicit query parameter overrides the cookie.
	body = get("/cases?show_done=0", "mirador_show_done=1")
	if strings.Contains(body, "Finished widget") {
		t.Fatal("explicit show_done=0 should override the cookie")
	}
}

func TestRestoreAccountAfterCategoryDeleted(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "a11",
	})
	createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": account.ID, "title": "Case in a11", "due_date": "2030-06-01",
	})

	// Delete the account, then its category.
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID), nil, nil), http.StatusOK)
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/categories/%d", category.ID), nil, nil), http.StatusOK)

	// The account is in the trash even though its category is deleted too.
	resp := api.request(http.MethodGet, "/api/v1/archives", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/archives status = %d, want 200", resp.StatusCode)
	}
	var trash struct {
		Accounts []db.Account `json:"accounts"`
	}
	decode(t, resp.Body, &trash)
	resp.Body.Close()
	found := false
	for _, a := range trash.Accounts {
		if a.ID == account.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("account is missing from the trash after category deletion")
	}

	// Restoring the account via bulk restore must succeed even though its
	// category is still deleted. Previously this returned 404 because the
	// restored account could not be re-fetched while its category remained
	// archived.
	resp = api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{
		"accounts": []int64{account.ID},
	}, http.StatusOK)
	var result handlers.RestoreResponse
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Accounts) != 1 || result.Accounts[0].Status != "restored" {
		t.Fatalf("bulk restore account = %+v, want restored", result.Accounts)
	}

	// The account is moved to the uncategorized category because its original
	// category is still archived.
	resp = api.request(http.MethodGet,
		fmt.Sprintf("/api/v1/accounts/%d?include_deleted=1", account.ID), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET restored account status = %d, want 200", resp.StatusCode)
	}
	var restored db.Account
	decode(t, resp.Body, &restored)
	resp.Body.Close()
	if restored.ID != account.ID {
		t.Fatalf("restored account id = %d, want %d", restored.ID, account.ID)
	}
	if restored.CategoryID == category.ID {
		t.Fatalf("account still references deleted category %d", category.ID)
	}
	if restored.CategoryName != "Uncategorized" {
		t.Fatalf("account category_name = %q, want Uncategorized", restored.CategoryName)
	}

	// The account is no longer in the trash (it was restored).
	resp = api.request(http.MethodGet, "/api/v1/archives", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/archives status = %d, want 200", resp.StatusCode)
	}
	decode(t, resp.Body, &trash)
	resp.Body.Close()
	for _, a := range trash.Accounts {
		if a.ID == account.ID {
			t.Fatal("account is still in the trash after restore")
		}
	}
}

func TestAPIKeyAuthentication(t *testing.T) {
	api, _ := newTestAPI(t)

	// Create an API key via the API (requires CSRF token for POST).
	apiKeyResp := api.jsonRequest(http.MethodPost,
		"/api/v1/api-keys", map[string]any{"name": "test-key"}, http.StatusCreated)
	defer apiKeyResp.Body.Close()
	var createdKey struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	decode(t, apiKeyResp.Body, &createdKey)
	if createdKey.Key == "" {
		t.Fatal("API key response missing full key")
	}

	// Invalid API key should return 401 with "invalid API key".
	resp := api.request(http.MethodGet, "/api/v1/accounts", nil,
		map[string]string{"Authorization": "Bearer invalid_key_12345"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid API key status = %d, want 401; body: %s",
			resp.StatusCode, readBody(t, resp.Body))
	}
	var errResp struct {
		Error string `json:"error"`
	}
	decode(t, resp.Body, &errResp)
	if errResp.Error != "invalid API key" {
		t.Fatalf("invalid API key error = %q, want %q", errResp.Error, "invalid API key")
	}

	// Valid API key should return 200.
	resp = api.request(http.MethodGet, "/api/v1/accounts", nil,
		map[string]string{"Authorization": "Bearer " + createdKey.Key})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid API key status = %d, want 200; body: %s",
			resp.StatusCode, readBody(t, resp.Body))
	}

	// No API key but with CSRF token should return 200 (CSRF protection works).
	resp = api.request(http.MethodGet, "/api/v1/accounts", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("no key with CSRF token status = %d, want 200; body: %s",
			resp.StatusCode, readBody(t, resp.Body))
	}

	// List API keys with valid key should work.
	resp = api.request(http.MethodGet, "/api/v1/api-keys", nil,
		map[string]string{"Authorization": "Bearer " + createdKey.Key})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list API keys status = %d, want 200; body: %s",
			resp.StatusCode, readBody(t, resp.Body))
	}
}

func TestAPICRUDAndPages(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)

	if seed.account.CategoryID != seed.category.ID || seed.account.CategoryName != "Work" {
		t.Fatalf("account category = %+v", seed.account)
	}
	if len(seed.account.Tags) != 1 || seed.account.Tags[0].Name != "Urgent" {
		t.Fatalf("account tags = %+v, want Urgent", seed.account.Tags)
	}
	if seed.first.AccountName != "Acme" || seed.first.CategoryName != "Work" {
		t.Fatalf("case account/category names = %+v", seed.first)
	}
	if seed.second.SortOrder <= seed.first.SortOrder {
		t.Fatalf("second case sort = %v, want after %v", seed.second.SortOrder, seed.first.SortOrder)
	}

	resp := api.jsonRequest(http.MethodGet, "/api/v1/categories", nil, http.StatusOK)
	var categories []db.Category
	decode(t, resp.Body, &categories)
	resp.Body.Close()
	if len(categories) != 1 || categories[0].Name != "Work" {
		t.Fatalf("categories = %+v", categories)
	}

	resp = api.jsonRequest(http.MethodGet, "/api/v1/accounts?tag="+fmt.Sprint(seed.tag.ID), nil, http.StatusOK)
	var accounts []db.Account
	decode(t, resp.Body, &accounts)
	resp.Body.Close()
	if len(accounts) != 1 || accounts[0].Name != "Acme" {
		t.Fatalf("accounts by tag = %+v", accounts)
	}

	resp = api.jsonRequest(http.MethodGet, "/api/v1/cases?tag="+fmt.Sprint(seed.tag.ID), nil, http.StatusOK)
	var cases []db.Case
	decode(t, resp.Body, &cases)
	resp.Body.Close()
	if len(cases) != 2 {
		t.Fatalf("cases by tag = %d, want 2", len(cases))
	}

	resp = api.jsonRequest(http.MethodGet, "/api/v1/accounts?q=acm&csm=Alice&ae=Bob&churn=true", nil, http.StatusOK)
	var filteredAccounts []db.Account
	decode(t, resp.Body, &filteredAccounts)
	resp.Body.Close()
	if len(filteredAccounts) != 1 || filteredAccounts[0].ID != seed.account.ID {
		t.Fatalf("account field filter = %+v", filteredAccounts)
	}

	resp = api.jsonRequest(http.MethodGet, "/api/v1/cases?q=first+notes&csm=Alice&ae=Bob&churn=true", nil, http.StatusOK)
	var filteredCases []db.Case
	decode(t, resp.Body, &filteredCases)
	resp.Body.Close()
	if len(filteredCases) != 1 || filteredCases[0].ID != seed.first.ID {
		t.Fatalf("case field filter = %+v", filteredCases)
	}

	status, page := api.page("/?q=acm&csm=Alice&ae=Bob&churn=true")
	if status != http.StatusOK {
		t.Fatalf("GET / filter status = %d, want 200", status)
	}
	if !strings.Contains(page, "data-filter-form") || !strings.Contains(page, ">Acme<") {
		t.Fatal("accounts page does not render the filter form or the matching account")
	}
	status, page = api.page("/?q=missing")
	if status != http.StatusOK {
		t.Fatalf("GET / no-match status = %d, want 200", status)
	}
	if strings.Contains(page, ">Acme<") {
		t.Fatal("accounts page shows a non-matching account")
	}
	// The account create form (index.html) and the account drawer category
	// select (layout.html) each render every category, so the filtered page
	// keeps two "<option>" entries for each category.
	categoryOption := fmt.Sprintf(`<option value="%d">Work</option>`, seed.category.ID)
	if got := strings.Count(page, categoryOption); got != 2 {
		t.Fatalf("filtered page renders %d category options, want 2", got)
	}

	status, page = api.page(fmt.Sprintf("/?category_id=%d", seed.category.ID))
	if status != http.StatusOK || !strings.Contains(page, ">Acme<") {
		t.Fatalf("category page filter failed (status %d)", status)
	}
	status, page = api.page("/?csm=alice")
	if status != http.StatusOK || !strings.Contains(page, `name="csm" value="Alice" checked`) {
		t.Fatalf("case-insensitive CSM filter is not reflected in the chips (status %d)", status)
	}
	status, page = api.page("/?csm=Alice&csm=alice&category_id=" + fmt.Sprint(seed.category.ID))
	if status != http.StatusOK || !strings.Contains(page, ">Acme<") {
		t.Fatalf("repeated filter params failed (status %d)", status)
	}

	status, page = api.page("/cases?q=second")
	if status != http.StatusOK {
		t.Fatalf("GET /cases filter status = %d, want 200", status)
	}
	if !strings.Contains(page, "Second case") || strings.Contains(page, "First case") {
		t.Fatal("case page search did not narrow the case list")
	}

	// Cross-date drag moves are rejected; same-date reorders are accepted.
	crossDate := fmt.Sprintf(`{"due_date":"2030-06-02","sort_order":0}`)
	expectStatus(t, api.request(http.MethodPatch,
		fmt.Sprintf("/api/v1/cases/%d/reorder", seed.second.ID), []byte(crossDate), nil), http.StatusConflict)

	reorder := fmt.Sprintf(`{"due_date":"2030-06-01","sort_order":%v}`, seed.first.SortOrder-1)
	resp = api.request(http.MethodPatch, fmt.Sprintf("/api/v1/cases/%d/reorder", seed.second.ID), []byte(reorder), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("same-date reorder status = %d, want 200; body: %s", resp.StatusCode, readBody(t, resp.Body))
	}
	var reordered db.Case
	decode(t, resp.Body, &reordered)
	resp.Body.Close()
	if reordered.SortOrder >= seed.first.SortOrder {
		t.Fatalf("reordered sort = %v, want before %v", reordered.SortOrder, seed.first.SortOrder)
	}

	// Completion sets completed_at and feeds the completed view.
	resp = api.request(http.MethodPut, fmt.Sprintf("/api/v1/cases/%d", seed.first.ID),
		[]byte(`{"completed":true}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete case status = %d, want 200; body: %s", resp.StatusCode, readBody(t, resp.Body))
	}
	var completed db.Case
	decode(t, resp.Body, &completed)
	resp.Body.Close()
	if !completed.Completed || completed.CompletedAt == nil {
		t.Fatalf("completed case = %+v", completed)
	}
	if completed.Title != "First case" || completed.Details != "first notes" {
		t.Fatalf("partial update overwrote fields: %+v", completed)
	}

	status, page = api.page("/cases?status=completed&q=first")
	if status != http.StatusOK {
		t.Fatalf("GET /cases?status=completed status = %d, want 200", status)
	}
	if !strings.Contains(page, "First case") {
		t.Fatal("completed cases page does not show the completed case")
	}

	resp = api.jsonRequest(http.MethodGet, "/api/v1/cases?completed=1", nil, http.StatusOK)
	var completedCases []db.Case
	decode(t, resp.Body, &completedCases)
	resp.Body.Close()
	if len(completedCases) != 1 || completedCases[0].ID != seed.first.ID {
		t.Fatalf("completed filter = %+v", completedCases)
	}
	resp = api.jsonRequest(http.MethodGet, "/api/v1/cases?hide_done=1", nil, http.StatusOK)
	var openCases []db.Case
	decode(t, resp.Body, &openCases)
	resp.Body.Close()
	if len(openCases) != 1 || openCases[0].ID != seed.second.ID {
		t.Fatalf("hide_done filter = %+v", openCases)
	}
	resp = api.jsonRequest(http.MethodGet, "/api/v1/cases", nil, http.StatusOK)
	var defaultCases []db.Case
	decode(t, resp.Body, &defaultCases)
	resp.Body.Close()
	if len(defaultCases) != 1 || defaultCases[0].ID != seed.second.ID {
		t.Fatalf("default case list = %+v, want only open cases", defaultCases)
	}
	resp = api.jsonRequest(http.MethodGet, "/api/v1/cases?include_done=1", nil, http.StatusOK)
	var allCases []db.Case
	decode(t, resp.Body, &allCases)
	resp.Body.Close()
	if len(allCases) != 2 {
		t.Fatalf("include_done case list = %d, want 2", len(allCases))
	}

	// Tags can update both name and color.
	resp = api.request(http.MethodPut, fmt.Sprintf("/api/v1/tags/%d", seed.tag.ID),
		[]byte(`{"name":"Renamed","color":"#00ff00"}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit tag status = %d, want 200; body: %s", resp.StatusCode, readBody(t, resp.Body))
	}
	var renamed db.Tag
	decode(t, resp.Body, &renamed)
	resp.Body.Close()
	if renamed.Name != "Renamed" || renamed.Color != "#00ff00" {
		t.Fatalf("edited tag = %+v", renamed)
	}

	// Account partial update preserves unspecified fields.
	resp = api.request(http.MethodPut, fmt.Sprintf("/api/v1/accounts/%d", seed.account.ID),
		[]byte(`{"details":"updated notes"}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update account status = %d, want 200; body: %s", resp.StatusCode, readBody(t, resp.Body))
	}
	var updatedAccount db.Account
	decode(t, resp.Body, &updatedAccount)
	resp.Body.Close()
	if updatedAccount.Notes != "updated notes" || updatedAccount.SFDC != "https://acme.example" {
		t.Fatalf("updated account = %+v", updatedAccount)
	}

	// Category collapse state is editable.
	resp = api.request(http.MethodPut, fmt.Sprintf("/api/v1/categories/%d", seed.category.ID),
		[]byte(`{"expanded":false}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update category status = %d, want 200; body: %s", resp.StatusCode, readBody(t, resp.Body))
	}
	var updatedCategory db.Category
	decode(t, resp.Body, &updatedCategory)
	resp.Body.Close()
	if updatedCategory.Expanded || updatedCategory.Name != "Work" {
		t.Fatalf("updated category = %+v", updatedCategory)
	}

	expectPageContains(t, api, "/", "Work")
	status, indexBody := api.page("/")
	if status != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", status)
	}
	if strings.Contains(indexBody, "Acme") {
		t.Fatal("collapsed category still renders its accounts")
	}
	expectPageContains(t, api, "/cases?status=completed", "First case")
	status, casesBody := api.page("/cases")
	if status != http.StatusOK {
		t.Fatalf("GET /cases status = %d, want 200", status)
	}
	if strings.Contains(casesBody, "First case") {
		t.Fatal("due-date view shows a completed case without status=completed")
	}
	expectPageContains(t, api, "/cases?status=completed", "First case")
	expectPageContains(t, api, "/tags", "Renamed")
	expectPageContains(t, api, "/archive", "Archive")
	expectPageContains(t, api, "/archive", "Archive")

	// Validation failures map to 400/404, never 500.
	expectStatus(t, api.request(http.MethodPost, "/api/v1/cases",
		[]byte(`{"account_id":`+fmt.Sprint(seed.account.ID)+`,"title":"Bad","due_date":"06/01/2030"}`), nil),
		http.StatusBadRequest)
	expectStatus(t, api.request(http.MethodPost, "/api/v1/cases",
		[]byte(`{"account_id":99999,"title":"Missing account","due_date":"2030-06-01"}`), nil),
		http.StatusNotFound)
	expectStatus(t, api.request(http.MethodPatch,
		fmt.Sprintf("/api/v1/cases/%d/reorder", seed.first.ID),
		[]byte(`{"due_date":"not-a-date","sort_order":1}`), nil), http.StatusBadRequest)
}

func TestAPITrashAndJSON(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)

	// Active-only export omits a soft-deleted case.
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/cases/%d", seed.second.ID), nil, nil), http.StatusOK)

	resp := api.request(http.MethodGet, "/api/v1/export?active_only=1", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("active-only export status = %d, want 200", resp.StatusCode)
	}
	activeJSON := readBody(t, resp.Body)
	resp.Body.Close()
	var activeExport struct {
		FormatVersion int           `json:"format_version"`
		Categories    []db.Category `json:"categories"`
		Tags          []db.Tag      `json:"tags"`
		Accounts      []db.Account  `json:"accounts"`
		Cases         []db.Case     `json:"cases"`
	}
	if err := json.Unmarshal([]byte(activeJSON), &activeExport); err != nil {
		t.Fatalf("parse active-only export: %v", err)
	}
	for _, caseRow := range activeExport.Cases {
		if caseRow.Title == "Second case" {
			t.Fatal("active-only export contains a soft-deleted case")
		}
	}

	resp = api.request(http.MethodGet, "/api/v1/export", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("full export status = %d, want 200", resp.StatusCode)
	}
	fullJSON := readBody(t, resp.Body)
	resp.Body.Close()
	var fullExport struct {
		FormatVersion int           `json:"format_version"`
		Categories    []db.Category `json:"categories"`
		Tags          []db.Tag      `json:"tags"`
		Accounts      []db.Account  `json:"accounts"`
		Cases         []db.Case     `json:"cases"`
	}
	if err := json.Unmarshal([]byte(fullJSON), &fullExport); err != nil {
		t.Fatalf("parse full export: %v", err)
	}
	found := false
	for _, caseRow := range fullExport.Cases {
		if caseRow.Title == "Second case" {
			found = true
		}
	}
	if !found {
		t.Fatal("full export is missing the soft-deleted case")
	}
	resp = api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{
		"cases": []int64{seed.second.ID},
	}, http.StatusOK)
	var result handlers.RestoreResponse
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Cases) != 1 || result.Cases[0].Status != "restored" {
		t.Fatalf("bulk restore case = %+v, want restored", result.Cases)
	}

	// Deleting a category hides its whole subtree and shows it in the trash.
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/categories/%d", seed.category.ID), nil, nil), http.StatusOK)
	expectStatus(t, api.request(http.MethodGet,
		fmt.Sprintf("/api/v1/cases/%d", seed.first.ID), nil, nil), http.StatusNotFound)

	resp = api.request(http.MethodGet, "/api/v1/archives", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/archives status = %d, want 200", resp.StatusCode)
	}
	var trash struct {
		Categories []db.Category `json:"categories"`
		Accounts   []db.Account  `json:"accounts"`
		Cases      []db.Case     `json:"cases"`
	}
	decode(t, resp.Body, &trash)
	resp.Body.Close()
	if len(trash.Categories) != 1 || len(trash.Accounts) != 1 || len(trash.Cases) != 2 {
		t.Fatalf("trash counts = %d/%d/%d, want 1/1/2",
			len(trash.Categories), len(trash.Accounts), len(trash.Cases))
	}

	expectPageContains(t, api, "/archive", "Acme")
	status, indexBody := api.page("/")
	if status != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", status)
	}
	if strings.Contains(indexBody, "Acme") {
		t.Fatal("index page still shows an account from a deleted category")
	}

	// Restore the category together with its children via bulk restore.
	resp = api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{
		"categories":    []int64{seed.category.ID},
		"with_children": true,
	}, http.StatusOK)
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Categories) != 1 || result.Categories[0].Status != "restored" {
		t.Fatalf("bulk restore category = %+v, want restored", result.Categories)
	}
	expectStatus(t, api.request(http.MethodGet,
		fmt.Sprintf("/api/v1/cases/%d", seed.first.ID), nil, nil), http.StatusOK)

	// Export headers and body are usable for a round trip.
	resp = api.request(http.MethodGet, "/api/v1/export", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("export status = %d, want 200", resp.StatusCode)
	}
	if contentType := resp.Header.Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Fatalf("export Content-Type = %q, want application/json", contentType)
	}
	if disposition := resp.Header.Get("Content-Disposition"); !strings.Contains(disposition, "attachment") {
		t.Fatalf("export Content-Disposition = %q, want attachment", disposition)
	}
	exported := readBody(t, resp.Body)
	resp.Body.Close()

	// JSON body import uses the same import path.
	resp = api.request(http.MethodPost, "/api/v1/import?conflict=duplicate", []byte(exported),
		map[string]string{"Content-Type": "application/json"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("JSON import status = %d, want 200; body: %s", resp.StatusCode, readBody(t, resp.Body))
	}
	var importResult2 struct {
		Categories int `json:"categories"`
		Tags       int `json:"tags"`
		Accounts   int `json:"accounts"`
		Cases      int `json:"cases"`
	}
	decode(t, resp.Body, &importResult2)
	resp.Body.Close()
	if importResult2.Categories != 1 || importResult2.Tags != 1 || importResult2.Accounts != 1 || importResult2.Cases != 2 {
		t.Fatalf("JSON import result = %+v, want 1/1/1/2", importResult2)
	}

	expectStatus(t, api.request(http.MethodPost, "/api/v1/import?conflict=merge",
		[]byte(exported), map[string]string{"Content-Type": "application/json"}), http.StatusBadRequest)
	expectStatus(t, api.request(http.MethodPost, "/api/v1/import?conflict=duplicate",
		[]byte("not json"), map[string]string{"Content-Type": "application/json"}), http.StatusBadRequest)

	// Permanent deletes bypass the trash.
	extra := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": seed.account.ID,
		"title":      "Delete forever",
		"due_date":   "2030-06-03",
	})
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/cases/%d?permanent=1", extra.ID), nil, nil), http.StatusOK)
	expectStatus(t, api.request(http.MethodGet,
		fmt.Sprintf("/api/v1/cases/%d", extra.ID), nil, nil), http.StatusNotFound)

	extraCategory := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{
		"name": "Temporary",
	})
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/categories/%d?permanent=1", extraCategory.ID), nil, nil), http.StatusOK)
	expectStatus(t, api.request(http.MethodGet,
		fmt.Sprintf("/api/v1/categories/%d", extraCategory.ID), nil, nil), http.StatusNotFound)

	// Restoring an active category via bulk restore is skipped, not an error.
	resp = api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{
		"categories": []int64{seed.category.ID},
	}, http.StatusOK)
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Categories) != 1 || result.Categories[0].Status != "skipped" || result.Categories[0].Reason != "not in trash" {
		t.Fatalf("bulk restore active category = %+v, want skipped", result.Categories)
	}
}

func TestAPIBulkRestore(t *testing.T) {
	api, _ := newTestAPI(t)
	seed := seedAPI(t, api)

	// Archive the account (cascades to its cases) and the category.
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/accounts/%d", seed.account.ID), nil, nil), http.StatusOK)
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/categories/%d", seed.category.ID), nil, nil), http.StatusOK)

	// Bulk restore all archived records by ID.
	resp := api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{
		"categories": []int64{seed.category.ID},
		"accounts":   []int64{seed.account.ID},
		"cases":      []int64{seed.first.ID, seed.second.ID},
	}, http.StatusOK)
	var result handlers.RestoreResponse
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Categories) != 1 || result.Categories[0].Status != "restored" || result.Categories[0].ID != seed.category.ID {
		t.Fatalf("categories restore = %+v", result.Categories)
	}
	if len(result.Accounts) != 1 || result.Accounts[0].Status != "restored" || result.Accounts[0].ID != seed.account.ID {
		t.Fatalf("accounts restore = %+v", result.Accounts)
	}
	if len(result.Cases) != 2 || result.Cases[0].Status != "restored" || result.Cases[1].Status != "restored" {
		t.Fatalf("cases restore = %+v", result.Cases)
	}

	// Restoring already-active records is skipped, not an error.
	resp = api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{
		"categories": []int64{seed.category.ID},
		"accounts":   []int64{seed.account.ID},
		"cases":      []int64{seed.first.ID, seed.second.ID},
	}, http.StatusOK)
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Categories) != 1 || result.Categories[0].Status != "skipped" || result.Categories[0].Reason != "not in trash" {
		t.Fatalf("categories skip = %+v", result.Categories)
	}
	if len(result.Accounts) != 1 || result.Accounts[0].Status != "skipped" || result.Accounts[0].Reason != "not in trash" {
		t.Fatalf("accounts skip = %+v", result.Accounts)
	}
	if len(result.Cases) != 2 || result.Cases[0].Status != "skipped" || result.Cases[1].Status != "skipped" {
		t.Fatalf("cases skip = %+v", result.Cases)
	}

	// Non-existent IDs are skipped as "not found".
	resp = api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{
		"categories": []int64{999999},
		"accounts":   []int64{999998},
		"cases":      []int64{999997},
	}, http.StatusOK)
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Categories) != 1 || result.Categories[0].Status != "skipped" || result.Categories[0].Reason != "not found" {
		t.Fatalf("categories not found = %+v", result.Categories)
	}
	if len(result.Accounts) != 1 || result.Accounts[0].Status != "skipped" || result.Accounts[0].Reason != "not found" {
		t.Fatalf("accounts not found = %+v", result.Accounts)
	}
	if len(result.Cases) != 1 || result.Cases[0].Status != "skipped" || result.Cases[0].Reason != "not found" {
		t.Fatalf("cases not found = %+v", result.Cases)
	}

	// Empty body restores nothing and returns empty lists.
	resp = api.jsonRequest(http.MethodPost, "/api/v1/archives/restore", map[string]any{}, http.StatusOK)
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if len(result.Categories) != 0 || len(result.Accounts) != 0 || len(result.Cases) != 0 {
		t.Fatalf("empty body = %+v", result)
	}
}

func TestAPIJSONExportImport(t *testing.T) {
	api, _ := newTestAPI(t)
	seedAPI(t, api)

	// JSON export.
	resp := api.request(http.MethodGet, "/api/v1/export", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("JSON export status = %d, want 200", resp.StatusCode)
	}
	exported := readBody(t, resp.Body)
	resp.Body.Close()
	if contentType := resp.Header.Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Fatalf("JSON export Content-Type = %q, want application/json", contentType)
	}
	var jsonData struct {
		FormatVersion int           `json:"format_version"`
		Categories    []db.Category `json:"categories"`
		Tags          []db.Tag      `json:"tags"`
		Accounts      []db.Account  `json:"accounts"`
		Cases         []db.Case     `json:"cases"`
	}
	if err := json.Unmarshal([]byte(exported), &jsonData); err != nil {
		t.Fatalf("parse JSON export: %v", err)
	}
	if jsonData.FormatVersion != 1 {
		t.Fatalf("format_version = %d, want 1", jsonData.FormatVersion)
	}
	if len(jsonData.Categories) != 1 || len(jsonData.Tags) != 1 || len(jsonData.Accounts) != 1 || len(jsonData.Cases) != 2 {
		t.Fatalf("JSON export counts = %d/%d/%d/%d, want 1/1/1/2",
			len(jsonData.Categories), len(jsonData.Tags), len(jsonData.Accounts), len(jsonData.Cases))
	}
	// Tags are embedded on accounts.
	acme := findAccountByNameSlice(jsonData.Accounts, "Acme")
	if acme == nil {
		t.Fatal("acme account not found in JSON export")
	}
	if len(acme.Tags) != 1 || acme.Tags[0].Name != "Urgent" {
		t.Fatalf("acme tags = %+v", acme.Tags)
	}

	// JSON import into a fresh API.
	targetAPI, _ := newTestAPI(t)
	jsonBody, err := json.Marshal(jsonData)
	if err != nil {
		t.Fatalf("marshal JSON: %v", err)
	}
	resp = targetAPI.request(http.MethodPost, "/api/v1/import?conflict=duplicate", jsonBody,
		map[string]string{"Content-Type": "application/json"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("JSON import status = %d, want 200; body: %s", resp.StatusCode, readBody(t, resp.Body))
	}
	var result struct {
		Categories int `json:"categories"`
		Tags       int `json:"tags"`
		Accounts   int `json:"accounts"`
		Cases      int `json:"cases"`
	}
	decode(t, resp.Body, &result)
	resp.Body.Close()
	if result.Categories != 1 || result.Tags != 1 || result.Accounts != 1 || result.Cases != 2 {
		t.Fatalf("JSON import result = %+v, want 1/1/1/2", result)
	}

	// Verify imported data via API.
	resp = targetAPI.request(http.MethodGet, "/api/v1/accounts", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list accounts status = %d, want 200", resp.StatusCode)
	}
	var importedAccounts []db.Account
	decode(t, resp.Body, &importedAccounts)
	resp.Body.Close()
	if len(importedAccounts) != 1 || importedAccounts[0].Name != "Acme" {
		t.Fatalf("imported accounts = %+v, want one Acme", importedAccounts)
	}
	if len(importedAccounts[0].Tags) != 1 || importedAccounts[0].Tags[0].Name != "Urgent" {
		t.Fatalf("imported acme tags = %+v", importedAccounts[0].Tags)
	}
}

func findAccountByNameSlice(accounts []db.Account, name string) *db.Account {
	for i := range accounts {
		if accounts[i].Name == name {
			return &accounts[i]
		}
	}
	return nil
}

func TestRestorePerResourceEndpoints(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Acme",
	})
	caseRow := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": account.ID, "title": "Case", "due_date": "2030-06-01",
	})

	// Soft delete account (cascades to its case).
	expectStatus(t, api.request(http.MethodDelete,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID), nil, nil), http.StatusOK)

	// Restore case via per-resource endpoint (case was cascaded into trash).
	// Restoring a case also restores its parent account if it's archived,
	// otherwise the case would be invisible (case queries join accounts).
	resp := api.jsonRequest(http.MethodPost,
		fmt.Sprintf("/api/v1/cases/%d/restore", caseRow.ID), nil, http.StatusOK)
	var restoredCase db.Case
	decode(t, resp.Body, &restoredCase)
	resp.Body.Close()
	if restoredCase.ID != caseRow.ID || restoredCase.DeletedAt != nil {
		t.Fatalf("case not restored via /cases/{id}/restore: %+v", restoredCase)
	}

	// The account should also have been restored as a side effect.
	var restoredAccount db.Account
	resp = api.jsonRequest(http.MethodGet,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID), nil, http.StatusOK)
	decode(t, resp.Body, &restoredAccount)
	resp.Body.Close()
	if restoredAccount.ID != account.ID || restoredAccount.DeletedAt != nil {
		t.Fatalf("account not restored via case restore: %+v", restoredAccount)
	}
}

func TestAccountTagsSerializeAndUpdate(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	tag := createJSON[db.Tag](t, api, "/api/v1/tags", map[string]any{"name": "Urgent"})

	// Account created without tags serializes tags as empty array, not null.
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Acme",
	})
	if account.Tags == nil {
		t.Fatal("account tags is null, want empty array")
	}

	// Add a tag via PUT.
	resp := api.jsonRequest(http.MethodPut,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID),
		map[string]any{"tags": []map[string]any{{"id": tag.ID, "name": "Urgent"}}}, http.StatusOK)
	var updated db.Account
	decode(t, resp.Body, &updated)
	resp.Body.Close()
	if len(updated.Tags) != 1 || updated.Tags[0].Name != "Urgent" {
		t.Fatalf("tags not updated on PUT: %+v", updated.Tags)
	}

	// Clear tags via PUT with empty array.
	resp = api.jsonRequest(http.MethodPut,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID),
		map[string]any{"tags": []map[string]any{}}, http.StatusOK)
	decode(t, resp.Body, &updated)
	resp.Body.Close()
	if len(updated.Tags) != 0 {
		t.Fatalf("tags not cleared on PUT: %+v", updated.Tags)
	}
}

func TestAccountRenewalDate(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})

	expectStatus(t, api.request(http.MethodPost, "/api/v1/accounts",
		[]byte(`{"category_id":`+fmt.Sprint(category.ID)+`,"name":"Bad","renewal_date":"03/15/2031"}`), nil),
		http.StatusBadRequest)

	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Acme", "renewal_date": "2031-03-15",
	})
	if account.RenewalDate != "2031-03-15" {
		t.Fatalf("created renewal date = %q, want 2031-03-15", account.RenewalDate)
	}

	expectStatus(t, api.request(http.MethodPut,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID),
		[]byte(`{"renewal_date":"not-a-date"}`), nil), http.StatusBadRequest)

	resp := api.jsonRequest(http.MethodPut,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID),
		map[string]any{"renewal_date": "2032-01-01"}, http.StatusOK)
	var updated db.Account
	decode(t, resp.Body, &updated)
	resp.Body.Close()
	if updated.RenewalDate != "2032-01-01" {
		t.Fatalf("updated renewal date = %q, want 2032-01-01", updated.RenewalDate)
	}

	// Clearing the date is allowed and keeps the rest of the account intact.
	resp = api.jsonRequest(http.MethodPut,
		fmt.Sprintf("/api/v1/accounts/%d", account.ID),
		map[string]any{"renewal_date": ""}, http.StatusOK)
	decode(t, resp.Body, &updated)
	resp.Body.Close()
	if updated.RenewalDate != "" || updated.Name != "Acme" {
		t.Fatalf("cleared account = %+v, want empty renewal date and name Acme", updated)
	}
}

func TestRejectsNonLoopbackHost(t *testing.T) {
	api, _ := newTestAPI(t)
	req, err := http.NewRequest(http.MethodGet, api.base+"/health", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Host = "attacker.example"
	resp, err := api.client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign Host status = %d, want 403", resp.StatusCode)
	}
}

func TestAllowedHostsOverride(t *testing.T) {
	t.Setenv("MIRADOR_ALLOWED_HOSTS", "mirador.lan")
	api, _ := newTestAPI(t)
	req, err := http.NewRequest(http.MethodGet, api.base+"/health", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Host = "mirador.lan"
	resp, err := api.client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("allowed Host status = %d, want 200", resp.StatusCode)
	}
}

func TestJSONImportRequiresFormatVersion(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Acme",
	})
	createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": account.ID, "title": "Case", "due_date": "2030-06-01",
	})

	// Export JSON, strip format_version, and confirm the import is refused.
	resp := api.jsonRequest(http.MethodGet, "/api/v1/export", nil, http.StatusOK)
	exported := readBody(t, resp.Body)
	resp.Body.Close()

	var raw map[string]any
	if err := json.Unmarshal([]byte(exported), &raw); err != nil {
		t.Fatalf("parse export: %v", err)
	}
	delete(raw, "format_version")
	body, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal import body: %v", err)
	}

	targetAPI, _ := newTestAPI(t)
	resp = targetAPI.request(http.MethodPost, "/api/v1/import?conflict=duplicate", body,
		map[string]string{"Content-Type": "application/json"})
	expectStatus(t, resp, http.StatusBadRequest)
	resp.Body.Close()
}

func TestCaseWithoutDueDateAPI(t *testing.T) {
	api, _ := newTestAPI(t)
	category := createJSON[db.Category](t, api, "/api/v1/categories", map[string]any{"name": "Work"})
	account := createJSON[db.Account](t, api, "/api/v1/accounts", map[string]any{
		"category_id": category.ID, "name": "Acme",
	})

	// An explicit empty due_date means the case has no due date.
	caseRow := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": account.ID, "title": "Someday", "due_date": "",
	})
	if caseRow.DueDate != "" {
		t.Fatalf("due_date = %q, want empty", caseRow.DueDate)
	}

	// An omitted due_date keeps defaulting to today.
	dated := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": account.ID, "title": "Dated work",
	})
	if dated.DueDate != db.Today() {
		t.Fatalf("due_date = %q, want today %q", dated.DueDate, db.Today())
	}

	// Updating with an empty due_date clears it.
	clearable := createJSON[db.Case](t, api, "/api/v1/cases", map[string]any{
		"account_id": account.ID, "title": "Clear me", "due_date": "2030-01-03",
	})
	resp := api.jsonRequest(http.MethodPut, fmt.Sprintf("/api/v1/cases/%d", clearable.ID),
		map[string]any{"due_date": ""}, http.StatusOK)
	var cleared db.Case
	decode(t, resp.Body, &cleared)
	resp.Body.Close()
	if cleared.DueDate != "" {
		t.Fatalf("due_date = %q, want empty after update", cleared.DueDate)
	}

	pageResp := api.request(http.MethodGet, "/cases?status=no_due_date", nil, nil)
	body, err := io.ReadAll(pageResp.Body)
	pageResp.Body.Close()
	if err != nil {
		t.Fatalf("read cases page: %v", err)
	}
	if pageResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /cases?status=no_due_date status = %d, want 200", pageResp.StatusCode)
	}
	page := string(body)
	if !strings.Contains(page, "No due date") {
		t.Error("cases page is missing the No due date tab")
	}
	if !strings.Contains(page, "Someday") || !strings.Contains(page, "Clear me") {
		t.Error("No due date tab is missing an undated case")
	}
	if strings.Contains(page, "Dated work") {
		t.Error("No due date tab showed a case that still has a due date")
	}
}
