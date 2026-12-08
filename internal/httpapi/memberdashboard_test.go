package httpapi_test

// The member dashboard: the /dashboard/* pages the desktop client opens in a
// browser from its settings. What these tests hold is the contract the client
// implies — every path it can build answers a page, a member sees exactly the
// rows and skills their groups already unlock in the app, and a feature
// burrow has not built says so instead of 404ing.

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"gitea.stump.rocks/stump.wtf/burrow/internal/httpapi"
	"gitea.stump.rocks/stump.wtf/burrow/internal/providers"
	"gitea.stump.rocks/stump.wtf/burrow/internal/skills"
	"gitea.stump.rocks/stump.wtf/burrow/internal/store"
)

// newDashboardEnv serves the store's rows through the runtime the app would
// see: one row every member gets, one restricted to a group alice does not
// hold, and a gateway that lists each row's models for its own key.
func newDashboardEnv(t *testing.T) *testEnv {
	t.Helper()

	gw := newFakeLLMGateway(t, map[string][]string{
		"sk-dashboard-household": {"gpt-5", "claude"},
		"sk-dashboard-admins":    {"o4-mini"},
	})
	t.Setenv("LLM_DASHBOARD_HOUSEHOLD", "sk-dashboard-household")
	t.Setenv("LLM_DASHBOARD_ADMINS", "sk-dashboard-admins")

	e := newTestEnv(t)
	seedProviders(t, e,
		store.ProviderRow{
			ID: "lpr_household", ProviderID: "litellm", Name: "Household Gateway",
			BaseURL: gw.baseURL(), APIKeyEnv: "LLM_DASHBOARD_HOUSEHOLD",
			NameOverrides: map[string]string{"gpt-5": "GPT-5"},
		},
		store.ProviderRow{
			ID: "lpr_admins", ProviderID: "litellm", Name: "Admins Only Gateway",
			BaseURL: gw.baseURL(), APIKeyEnv: "LLM_DASHBOARD_ADMINS",
			Groups: []string{"burrow-admins"},
		},
	)
	return withProviderRuntime(e)
}

// dashboardGet is a browser GET with the session cookie and no redirect
// following, so a page's own answer is what the test reads.
func dashboardGet(t *testing.T, e *testEnv, path string, cookie string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "burrow_session", Value: cookie})
	}
	client := e.srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer func() { client.CheckRedirect = nil }()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(body)
}

// TestDashboardReplacesTheNotFoundPage covers the reported failure: the links
// the desktop client builds from its settings answered 404, which reads as a
// broken deployment rather than as a feature burrow does not have.
func TestDashboardReplacesTheNotFoundPage(t *testing.T) {
	e := newDashboardEnv(t)

	for _, path := range []string{
		"/dashboard",
		"/dashboard/model-connections",
		"/dashboard/gateway-providers",
		"/dashboard/library",
		"/dashboard/mcp-connections",
		"/dashboard/your-connections",
		"/dashboard/plugins/new",
		"/dashboard/plugins/import",
		"/dashboard/inference",
		"/dashboard/custom-llm-providers",
		"/dashboard/web",
		"/dashboard/something-the-client-invents",
	} {
		resp, body := dashboardGet(t, e, path, e.token)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, want 200", path, resp.StatusCode)
		}
		if !strings.Contains(body, "</html>") {
			t.Errorf("%s: not a page (status %d):\n%s", path, resp.StatusCode, body)
		}
	}
}

func TestDashboardModelConnectionsShowsTheRowsThisMemberGets(t *testing.T) {
	e := newDashboardEnv(t)

	resp, body := dashboardGet(t, e, "/dashboard/model-connections", e.token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	mustContain(t, body, "Household Gateway")
	mustContain(t, body, "GPT-5")
	mustContain(t, body, "gpt-5")
	mustContain(t, body, "claude")
	// A row gated to a group alice does not hold is not in her app, so it
	// must not appear here either.
	if strings.Contains(body, "Admins Only Gateway") {
		t.Errorf("a row alice cannot reach leaked onto her page:\n%s", body)
	}
}

// TestDashboardGatewayProvidersIsTheSamePage pins the reason two client links
// resolve to one page: the member's connections and the org's gateway
// providers are the same rows in burrow, so the two entries cannot disagree.
func TestDashboardGatewayProvidersIsTheSamePage(t *testing.T) {
	e := newDashboardEnv(t)

	_, connections := dashboardGet(t, e, "/dashboard/model-connections", e.token)
	resp, gateway := dashboardGet(t, e, "/dashboard/gateway-providers", e.token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for _, want := range []string{"Household Gateway", "GPT-5"} {
		if !strings.Contains(gateway, want) {
			t.Fatalf("gateway-providers must show %q:\n%s", want, gateway)
		}
	}
	if strings.Contains(gateway, "Admins Only Gateway") != strings.Contains(connections, "Admins Only Gateway") {
		t.Error("the two entries disagree about what the member can reach")
	}
}

func TestDashboardLibraryListsTheSkillsThisMemberGets(t *testing.T) {
	e := newDashboardEnv(t)

	resp, body := dashboardGet(t, e, "/dashboard/library", e.token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	// No skill pack is declared, so every skill is visible (SPEC-0003).
	mustContain(t, body, "Code Review")
	mustContain(t, body, "Deploy Helper")

	if err := e.st.SetSkillPack(context.Background(), "other-group", []string{"code-review"}); err != nil {
		t.Fatalf("declare a pack: %v", err)
	}
	_, gated := dashboardGet(t, e, "/dashboard/library", e.token)
	if strings.Contains(gated, "Code Review") {
		t.Errorf("a member holding no declared group must see no skills:\n%s", gated)
	}
	mustContain(t, gated, "Nothing yet")
}

func TestDashboardNoticeNamesTheStageThatIsMissing(t *testing.T) {
	e := newDashboardEnv(t)

	tests := []struct {
		path string
		want string
	}{
		{"/dashboard/mcp-connections", "Shared MCP connections are not in burrow yet"},
		{"/dashboard/inference", "Inference providers are not in burrow yet"},
		{"/dashboard/plugins/new", "Publishing to the Library is not in burrow yet"},
		{"/dashboard/whatever", "Not in burrow yet"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			resp, body := dashboardGet(t, e, tc.path, e.token)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d", resp.StatusCode)
			}
			mustContain(t, body, tc.want)
			mustContain(t, body, "/dashboard/model-connections")
		})
	}
}

// TestDashboardTrailingSlashIsHome: "/dashboard/" is the dashboard's own
// address, so it must answer the home page, not the catch-all notice that says
// the page is not built.
func TestDashboardTrailingSlashIsHome(t *testing.T) {
	e := newDashboardEnv(t)

	resp, body := dashboardGet(t, e, "/dashboard/", e.token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	mustContain(t, body, "on burrow")
	if strings.Contains(body, "Not in burrow yet") {
		t.Errorf("/dashboard/ answered the not-built notice:\n%s", body)
	}
}

// TestDashboardCrossSiteNavigationRendersButSignOutDoesNot covers how the pages
// are actually reached and the one write they carry. The desktop app opens
// these links in a browser, which arrives cross-site (or with no initiator), so
// a GET must render; a sign-out POST forged from another site must be refused
// and leave the session alive.
func TestDashboardCrossSiteNavigationRendersButSignOutDoesNot(t *testing.T) {
	e := newDashboardEnv(t)

	for _, site := range []string{"cross-site", "none"} {
		resp, body := e.consoleDo(t, http.MethodGet, "/dashboard/model-connections", nil, e.token,
			map[string]string{"Sec-Fetch-Site": site})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Sec-Fetch-Site %s: a navigation must render, got %d", site, resp.StatusCode)
		}
		mustContain(t, body, "Household Gateway")
	}

	resp, _ := e.consoleDo(t, http.MethodPost, "/dashboard/sign-out", nil, e.token,
		map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a cross-site sign-out must be refused with 403, got %d", resp.StatusCode)
	}
	if _, err := e.st.LookupSession(context.Background(), e.token); err != nil {
		t.Fatalf("a refused cross-site sign-out still ended the session: %v", err)
	}
}

// TestDashboardNeedsASession is the fail-closed half: a browser with no
// session is sent to sign-in rather than handed a page of org content.
func TestDashboardNeedsASession(t *testing.T) {
	e := newDashboardEnv(t)

	for _, path := range []string{"/dashboard", "/dashboard/model-connections", "/dashboard/library"} {
		resp, body := dashboardGet(t, e, path, "")
		if resp.StatusCode != http.StatusFound {
			t.Errorf("%s: status %d, want 302", path, resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/?mode=sign-in" {
			t.Errorf("%s: redirected to %q", path, got)
		}
		if strings.Contains(body, "Household Gateway") {
			t.Errorf("%s: content leaked to an anonymous browser", path)
		}
	}
}

func TestDashboardSignOutEndsTheSessionEverywhere(t *testing.T) {
	e := newDashboardEnv(t)

	resp, _ := e.consolePost(t, "/dashboard/sign-out", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status %d after sign-out", resp.StatusCode)
	}
	if _, err := e.st.LookupSession(context.Background(), e.token); err == nil {
		t.Fatal("the session survived the dashboard's sign-out")
	}
	resp, _ = dashboardGet(t, e, "/dashboard/model-connections", e.token)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("a signed-out browser got status %d", resp.StatusCode)
	}
}

// TestDashboardRendersTheRowsTheAPIserves the same member is the point of
// going through the runtime: the page and the desktop app cannot drift.
func TestDashboardRendersTheRowsTheAPIserves(t *testing.T) {
	e := newDashboardEnv(t)

	var payload struct {
		LLMProviders []struct {
			Name   string `json:"name"`
			Models []struct {
				ID string `json:"id"`
			} `json:"models"`
		} `json:"llmProviders"`
	}
	e.getJSON(t, "/api/den/v1/llm-providers", &payload)
	_, body := dashboardGet(t, e, "/dashboard/model-connections", e.token)

	if len(payload.LLMProviders) == 0 {
		t.Fatal("the app was served no rows, so this test proved nothing")
	}
	for _, row := range payload.LLMProviders {
		mustContain(t, body, row.Name)
		for _, model := range row.Models {
			mustContain(t, body, model.ID)
		}
	}
}

// TestDashboardAdminLinkOnlyForAdmins keeps the dashboard from advertising a
// door a member cannot open.
func TestDashboardAdminLinkOnlyForAdmins(t *testing.T) {
	e := newDashboardEnv(t)

	_, body := dashboardGet(t, e, "/dashboard", e.token)
	if strings.Contains(body, `href="/admin"`) {
		t.Errorf("a non-admin was shown the admin link:\n%s", body)
	}

	e.cfg.AdminGroups = []string{adminGroup}
	if err := e.st.UpsertUser(context.Background(), store.User{
		ID: aliceSub, Email: aliceEmail, Name: "Alice", Groups: []string{adminGroup},
	}); err != nil {
		t.Fatalf("promote alice: %v", err)
	}
	e.srv.Config.Handler = httpapi.New(e.cfg, e.st,
		skills.NewCatalog(skills.Source{Dir: e.cfg.SkillsDir}),
		providers.NewRuntime(e.st, e.cfg.ModelsTTL, providers.Unconstrained()), providers.Unconstrained(), nil).Routes()

	_, body = dashboardGet(t, e, "/dashboard", e.token)
	mustContain(t, body, `href="/admin"`)
}
