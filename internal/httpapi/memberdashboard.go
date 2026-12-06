package httpapi

// The member dashboard: burrow's answer to the /dashboard/* links the desktop
// client opens in a browser. The client builds them as new URL(path, baseUrl)
// from its settings, so "My Model Connections", the AI Providers "Open in Den"
// button and the Library "Open in Den" link all land here, and every one of
// those paths must answer a page rather than a 404.
//
// Two pages carry real content, because two things exist to show: the model
// connections the member's app actually receives, and the Library skills their
// groups unlock. Both go through the same runtime and visibility code the
// client's own requests do, so a page cannot disagree with what the app was
// handed. Every other /dashboard/* path the client can link to belongs to a
// stage burrow has not built, and answers a notice page that says which, the
// way a closed admin surface does (ADR-0007): nothing is wrong with the
// visitor, the deployment simply does not have it.
//
// /v1/me/desktop-config keeps dashboardEnabled false. That flag gates the
// client's in-app Dashboard, which speaks the Stage D routes burrow does not
// serve; the links above are plain browser navigations and ignore the flag, so
// turning it on would only open a broken pane.
//
// Governing: SPEC-0001 REQ "Browser sign-in" (the session cookie these pages
// read), SPEC-0003 (visibility: a member sees exactly their own rows and
// skills), SPEC-0004 REQ "Admin console" (the cross-origin check these routes
// sit behind, and the notice-page precedent).

import (
	"context"
	"errors"
	"html/template"
	"net/http"

	"gitea.stump.rocks/stump.wtf/burrow/internal/store"
)

// memberCtxKey distinguishes the dashboard's member id from the API's
// userIDKey. Both carry a user id; the keys differ because the dashboard's is
// set from the session cookie and the API's from a bearer, and a handler must
// not be able to read the wrong one.
type memberCtxKey int

const memberUserIDKey memberCtxKey = 0

// requireMemberPage gates the member dashboard: any member with a live browser
// session, admin or not. It is requireAdminPage with the group check dropped —
// these pages read only what that member can already read through the API, so
// there is nothing here for a non-admin to be fenced off from. A missing or
// expired cookie goes to sign-in; a store failure is reported as a store
// failure, never as a session problem, so a browser is not signed out of a
// healthy session.
func (s *Server) requireMemberPage(next func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		token := adminSessionCookie(r)
		if token == "" {
			http.Redirect(w, r, "/?mode=sign-in", http.StatusFound)
			return
		}
		uid, err := s.store.LookupSession(r.Context(), token)
		if err != nil {
			if errors.Is(err, store.ErrExpired) || errors.Is(err, store.ErrNotFound) {
				http.Redirect(w, r, "/?mode=sign-in", http.StatusFound)
				return
			}
			s.renderMemberError(w, http.StatusInternalServerError, "the session store is unavailable")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), memberUserIDKey, uid)))
	}
}

// memberPage is the data for every dashboard page. One template; a section
// renders when its flag is set, so an empty page still shows its heading and a
// line saying why it is empty rather than a bare navigation bar.
type memberPage struct {
	Title   string
	OrgName string
	Member  string
	// Groups are the member's OIDC groups, carried so a page that lists
	// group-filtered content needs no second read of the user.
	Groups         []string
	IsHome         bool
	HasConnections bool
	IsConnections  bool
	Connections    []memberConnection
	IsLibrary      bool
	Skills         []memberSkill
	NoticeTitle    string
	Notice         string
	NoticeHints    []string
	Errors         []string
	ShowAdminLink  bool
}

// memberConnection is one provider row as its member sees it: the row the
// client is handed, the gateway it points at, and the models that row serves
// this member.
type memberConnection struct {
	Name       string
	ProviderID string
	BaseURL    string
	HasAPIKey  bool
	Models     []memberModel
}

type memberModel struct {
	ID   string
	Name string
}

type memberSkill struct {
	Name        string
	Title       string
	Description string
}

const memberCSS = `
.member-head{display:flex;justify-content:space-between;align-items:baseline;margin-bottom:20px;gap:16px;flex-wrap:wrap}
.member-head nav a{color:var(--muted);text-decoration:none;font-size:14px}
.member-head nav a:hover{color:var(--ink)}
.member-head nav form{display:inline;margin:0}
.member-head nav button{padding:0;border:none;background:none;cursor:pointer;
  font:inherit;font-size:14px;color:var(--muted)}
.member-head nav button:hover{color:var(--ink)}
.member-head nav button:focus-visible{outline:2px solid var(--ink);outline-offset:2px}
h1.page{font-size:19px;font-weight:600;letter-spacing:-.015em;margin:0 0 6px}
.lede{margin:0 0 20px;color:var(--body)}
.meta{margin:0 0 20px;color:var(--muted);font-size:13.5px}
ul.hints{margin:12px 0 0;padding-left:20px;color:var(--body)}
ul.hints li{margin:4px 0}
`

var memberTmpl = template.Must(template.New("member").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · burrow</title>
<style>` + pageCSS + consoleCSS + memberCSS + `</style></head>
<body class="console">
<main class="shell" style="width:100%">
<header class="member-head">
<div class="wordmark">burrow · {{.OrgName}}</div>
<nav><a href="/dashboard">Home</a> &middot; <a href="/dashboard/model-connections">Model connections</a> &middot; <a href="/dashboard/library">Skills</a>{{if .ShowAdminLink}} &middot; <a href="/admin">Admin</a>{{end}} &middot; <form method="post" action="/dashboard/sign-out"><button type="submit">Sign out</button></form></nav>
</header>
{{range .Errors}}<p class="error">{{.}}</p>{{end}}
<p class="meta">Signed in as {{.Member}}</p>

{{if .IsHome}}
<h1 class="page">{{.OrgName}} on burrow</h1>
<p class="lede">This page is burrow's own, not OpenWork's hosted dashboard. Everything below is what your
organization's control plane actually holds.</p>
<table>
<tbody>
<tr><td><a class="plain" href="/dashboard/model-connections">Model connections</a></td>
<td><span class="sub">{{if .HasConnections}}The model providers your OpenWork app receives from your organization, with the models each serves you.{{else}}The model providers your OpenWork app receives from your organization. None is configured yet.{{end}}</span></td></tr>
<tr><td><a class="plain" href="/dashboard/library">Skills</a></td>
<td><span class="sub">The Library skills your groups unlock.</span></td></tr>
</tbody></table>
{{end}}

{{if .IsConnections}}
<h1 class="page">Model connections</h1>
{{if .Connections}}
<p class="lede">Exactly the provider rows your app pulls from {{.OrgName}}. A row that is not here is not in
your app either.</p>
<table>
<thead><tr><th>Connection</th><th>Gateway</th><th>Key</th><th>Models</th></tr></thead>
<tbody>
{{range .Connections}}
<tr>
<td><strong>{{.Name}}</strong><div class="sub">{{.ProviderID}}</div></td>
<td><span class="sub">{{.BaseURL}}</span></td>
<td>{{if .HasAPIKey}}<span class="badge">available</span>{{else}}<span class="badge warn">not provisioned</span>{{end}}</td>
<td>{{range .Models}}<div><strong>{{.Name}}</strong>{{if ne .Name .ID}}<span class="sub"> · {{.ID}}</span>{{end}}</div>{{else}}<span class="sub">none yet</span>{{end}}</td>
</tr>
{{end}}
</tbody></table>
<p class="meta">One connection carries one gateway key, so every model listed under it is reachable with that
connection. A model missing here means burrow restricted it, not that your app dropped it.</p>
{{else}}
<p class="lede">{{.OrgName}} has no model provider your groups can reach, so your app receives none.</p>
{{end}}
{{end}}

{{if .IsLibrary}}
<h1 class="page">Skills</h1>
{{if .Skills}}
<p class="lede">The Library skills your groups unlock, which your app installs from {{.OrgName}}.</p>
<table>
<thead><tr><th>Skill</th><th>Description</th></tr></thead>
<tbody>
{{range .Skills}}
<tr><td><strong>{{.Title}}</strong><div class="sub">{{.Name}}</div></td>
<td><span class="sub">{{.Description}}</span></td></tr>
{{end}}
</tbody></table>
{{else}}
<p class="lede">Nothing yet: your groups hold no skill pack, or the Library is empty.</p>
{{end}}
{{end}}

{{if .Notice}}
<h1 class="page">{{.NoticeTitle}}</h1>
<p class="lede">{{.Notice}}</p>
{{if .NoticeHints}}<ul class="hints">{{range .NoticeHints}}<li>{{.}}</li>{{end}}</ul>{{end}}
{{end}}
</main>
</body></html>`))

// renderMemberPage executes the dashboard template. privatePage is what the
// console uses for the same reason: the body names the member and their
// connections, so it is never cacheable and never framed by another page.
func renderMemberPage(w http.ResponseWriter, status int, data memberPage) {
	privatePage(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = memberTmpl.Execute(w, data)
}

func (s *Server) renderMemberError(w http.ResponseWriter, status int, msg string) {
	renderMemberPage(w, status, memberPage{
		Title:   "burrow",
		OrgName: s.cfg.OrgName,
		Member:  "an unknown member",
		Errors:  []string{msg},
	})
}

// memberBase fills the fields every dashboard page carries: the org, who is
// looking, and whether they also hold the admin console. One read of the user
// record serves all of it, including the groups the pages filter on, so a
// dashboard page costs the store one lookup.
func (s *Server) memberBase(r *http.Request) (memberPage, error) {
	user, err := s.store.GetUser(r.Context(), memberUserID(r))
	if err != nil {
		return memberPage{}, err
	}
	return memberPage{
		OrgName:       s.cfg.OrgName,
		Member:        firstNonEmpty(user.Name, user.Email, user.ID),
		Groups:        user.Groups,
		ShowAdminLink: len(s.cfg.AdminGroups) > 0 && holdsAny(user.Groups, s.cfg.AdminGroups),
	}, nil
}

func memberUserID(r *http.Request) string {
	id, _ := r.Context().Value(memberUserIDKey).(string)
	return id
}

// handleDashboardHome answers GET /dashboard for a browser, so a member who
// signs in outside the desktop app finds their way around.
func (s *Server) handleDashboardHome(w http.ResponseWriter, r *http.Request) {
	page, err := s.memberBase(r)
	if err != nil {
		s.renderMemberError(w, http.StatusInternalServerError, "could not load the member")
		return
	}
	page.Title = "Dashboard"
	page.IsHome = true
	// The clause about listing models is only true once a row exists, and a
	// row existing is worth one runtime read; the home page shows no rows
	// itself, so this asks for the list and keeps only its length.
	rows, err := s.providers.RowsFor(r.Context(), page.Groups)
	if err == nil {
		page.HasConnections = len(rows) > 0
	}
	renderMemberPage(w, http.StatusOK, page)
}

// handleDashboardConnections answers GET /dashboard/model-connections and
// GET /dashboard/gateway-providers. The client has two names for the same
// thing — the member's own connections, and the org's gateway providers — and
// in burrow they are one list: the rows the member's groups may reach. Going
// through RowsFor rather than the store is the point: the page reads the way
// the client does, audience rules and per-model restrictions included
// (SPEC-0003), and cannot show a row whose key the member was never given.
func (s *Server) handleDashboardConnections(w http.ResponseWriter, r *http.Request) {
	page, err := s.memberBase(r)
	if err != nil {
		s.renderMemberError(w, http.StatusInternalServerError, "could not load the member")
		return
	}
	page.Title = "Model connections"
	page.IsConnections = true
	rows, err := s.providers.RowsFor(r.Context(), page.Groups)
	if err != nil {
		s.renderMemberError(w, http.StatusInternalServerError, "could not load the providers")
		return
	}
	for _, row := range rows {
		conn := memberConnection{
			Name:       row.Name,
			ProviderID: row.ProviderID,
			BaseURL:    baseURLOf(row),
			HasAPIKey:  row.HasAPIKey,
		}
		for _, model := range row.Models {
			conn.Models = append(conn.Models, memberModel{ID: model.ID, Name: model.Name})
		}
		page.Connections = append(page.Connections, conn)
	}
	renderMemberPage(w, http.StatusOK, page)
}

// handleDashboardLibrary answers GET /dashboard/library: the skills this
// member's groups unlock, which is what the client's "Open in Den" link on a
// Library item points at.
func (s *Server) handleDashboardLibrary(w http.ResponseWriter, r *http.Request) {
	page, err := s.memberBase(r)
	if err != nil {
		s.renderMemberError(w, http.StatusInternalServerError, "could not load the member")
		return
	}
	page.Title = "Skills"
	page.IsLibrary = true
	visible, err := s.libraryFor(r, page.Groups)
	if err != nil {
		s.renderMemberError(w, http.StatusInternalServerError, "could not load the Library")
		return
	}
	for _, skill := range visible {
		page.Skills = append(page.Skills, memberSkill{
			Name:        skill.Name,
			Title:       firstNonEmpty(skill.Title, skill.Name),
			Description: skill.Description,
		})
	}
	renderMemberPage(w, http.StatusOK, page)
}

// dashboardNotices names the /dashboard/* paths the client can link to whose
// feature belongs to a stage burrow has not built, each with the page that
// says so. It is keyed on the paths the client actually builds, so a new link
// in the client falls through to the generic notice rather than to a 404.
var dashboardNotices = []struct {
	path  string
	title string
	why   string
}{
	{
		path:  "/dashboard/mcp-connections",
		title: "Shared MCP connections are not in burrow yet",
		why:   "Organization MCP connections are Stage C. Until it lands burrow serves an empty connection list to the desktop app, so nothing is being hidden from you: there is nothing here to manage yet.",
	},
	{
		path:  "/dashboard/your-connections",
		title: "Per-member connections are not in burrow yet",
		why:   "Per-member MCP connections are Stage C, and burrow reports none to the desktop app today.",
	},
	{
		path:  "/dashboard/plugins/new",
		title: "Publishing to the Library is not in burrow yet",
		why:   "burrow reads the Library from a directory or a git checkout the operator controls. Content is added by changing that source, not from this page.",
	},
	{
		path:  "/dashboard/plugins/import",
		title: "Importing plugins is not in burrow yet",
		why:   "Library content arrives through the source burrow is configured to read.",
	},
	{
		path:  "/dashboard/inference",
		title: "Inference providers are not in burrow yet",
		why:   "burrow serves models through organization provider rows, which are listed under model connections. It reports no inference providers to the desktop app.",
	},
	{
		path:  "/dashboard/custom-llm-providers",
		title: "Custom providers live in the app",
		why:   "A provider you add yourself lives in your own OpenWork app, not in burrow. Organization providers are listed under model connections.",
	},
	{
		path:  "/dashboard/web",
		title: "Web access is not in burrow yet",
		why:   "burrow does not front a hosted web app for this organization.",
	},
}

// handleDashboardNotice answers a /dashboard/* path with no page of its own: a
// named notice when the client has a specific route for the path, the generic
// one otherwise. A 404 would read as a broken deployment, and the client's
// links are not ours to change (ADR-0007's reasoning).
func (s *Server) handleDashboardNotice(w http.ResponseWriter, r *http.Request) {
	page, err := s.memberBase(r)
	if err != nil {
		s.renderMemberError(w, http.StatusInternalServerError, "could not load the member")
		return
	}
	page.Title = "Not in burrow yet"
	page.NoticeHints = []string{
		"Model connections — the providers your app receives, with their models.",
		"Skills — the Library skills your groups unlock.",
	}
	for _, notice := range dashboardNotices {
		if r.URL.Path == notice.path {
			page.NoticeTitle = notice.title
			page.Notice = notice.why
			renderMemberPage(w, http.StatusOK, page)
			return
		}
	}
	page.NoticeTitle = "Not in burrow yet"
	page.Notice = "burrow has no page at this address. The desktop app links here for a feature this deployment does not provide."
	renderMemberPage(w, http.StatusOK, page)
}

// handleDashboardSignOut answers POST /dashboard/sign-out. It is the console's
// sign-out under the address the dashboard's own form posts to, so a member
// outside BURROW_ADMIN_GROUPS is not sent through /admin to leave.
func (s *Server) handleDashboardSignOut(w http.ResponseWriter, r *http.Request) {
	s.handleConsoleSignOut(w, r)
}
