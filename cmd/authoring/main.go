// cmd/authoring is a small internal service for authoring new city playbooks.
// It writes directly to the shared Postgres DB.
// Auth: HTTP Basic Auth, one login per person. Set AUTHORING_USERS to
// comma-separated "Name:password" pairs (e.g. "Nazanin:...,Cameron:..."). The old
// AUTHORING_USER/AUTHORING_PASSWORD pair is still accepted as one extra login
// while it remains set. The signed-in name is stamped into updated_by and
// checked_by on every write.
// Run: authoring -addr :8081 -db $DATABASE_URL
package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	dbpkg "github.com/nazanindev/defensiverenting/db"
	"github.com/nazanindev/defensiverenting/internal/codewatch"
	"github.com/nazanindev/defensiverenting/internal/discover"
	"github.com/nazanindev/defensiverenting/internal/draftagent"
	"github.com/nazanindev/defensiverenting/internal/drafting"
	sitehandlers "github.com/nazanindev/defensiverenting/internal/http/handlers"
	"github.com/nazanindev/defensiverenting/internal/sourcecheck"
	"github.com/nazanindev/defensiverenting/internal/store"
	"github.com/nazanindev/defensiverenting/internal/voice"
	webstatic "github.com/nazanindev/defensiverenting/web/static"
	sitetmpl "github.com/nazanindev/defensiverenting/web/templates"
)

//go:embed templates/*.html
var templateFS embed.FS

type srv struct {
	pg          *store.PG
	log         *slog.Logger
	tmpl        *template.Template
	jobs        *jobSet
	sourceCache *sourceFetchCache
	bulk        *bulkRun
	// siteURL is the public site's origin, for "view live" links.
	siteURL string
	// topicBoard is the topics table, kept for a minute (ADR-037 D6).
	topicBoard boardCache
}

// jobSet tracks in-flight AI draft generations by "city/topic" key, so the
// dashboard can show what's running and duplicate triggers are ignored.
type jobSet struct {
	mu sync.Mutex
	m  map[string]bool
}

func newJobSet() *jobSet { return &jobSet{m: map[string]bool{}} }

// start marks a job running; it returns false if one is already in flight.
func (j *jobSet) start(key string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.m[key] {
		return false
	}
	j.m[key] = true
	return true
}

func (j *jobSet) done(key string) {
	j.mu.Lock()
	delete(j.m, key)
	j.mu.Unlock()
}

func (j *jobSet) has(key string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.m[key]
}

func (j *jobSet) list() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]string, 0, len(j.m))
	for k := range j.m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func noindex(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		next.ServeHTTP(w, r)
	})
}

// portalUser is one person's login. name is the short handle ("Nazanin",
// "Cameron") that auth puts in the request context and every write stamps into
// updated_by and checked_by. First names or role names only, never full
// names: these strings end up in the database and on the dashboard.
type portalUser struct {
	name string
	pass string
}

// parsePortalUsers reads AUTHORING_USERS: comma-separated "Name:password"
// pairs. A password may contain a colon (only the first one splits) but not a
// comma. A malformed entry is an error rather than a skip, because a login
// that silently fails to parse looks identical to a wrong password.
func parsePortalUsers(env string) ([]portalUser, error) {
	var out []portalUser
	for _, pair := range strings.Split(env, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		name, pass, ok := strings.Cut(pair, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "" || pass == "" {
			return nil, fmt.Errorf("AUTHORING_USERS entry %q is not Name:password", pair)
		}
		out = append(out, portalUser{name: name, pass: pass})
	}
	return out, nil
}

// actorCtxKey carries the signed-in name from basicAuth to the handlers.
type actorCtxKey struct{}

// actor returns the signed-in person's name. Every handler runs behind
// basicAuth, so this is always set; the empty fallback exists so a
// misconfiguration stamps nothing rather than something invented.
func actor(r *http.Request) string {
	name, _ := r.Context().Value(actorCtxKey{}).(string)
	return name
}

func basicAuth(users []portalUser, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		matched := ""
		if ok {
			// Every candidate is compared on both fields so a request with a
			// known name and a wrong password takes the same time as one with
			// an unknown name.
			for _, cand := range users {
				nameOK := subtle.ConstantTimeCompare([]byte(u), []byte(cand.name)) == 1
				passOK := subtle.ConstantTimeCompare([]byte(p), []byte(cand.pass)) == 1
				if nameOK && passOK && matched == "" {
					matched = cand.name
				}
			}
		}
		if matched == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="Defensive Renting Authoring"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, matched)))
	})
}

func main() {
	addr := flag.String("addr", ":8081", "listen address")
	dsn := flag.String("db", os.Getenv("DATABASE_URL"), "Postgres DSN")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if *dsn == "" {
		log.Error("DATABASE_URL or -db flag required")
		os.Exit(1)
	}

	users, err := parsePortalUsers(os.Getenv("AUTHORING_USERS"))
	if err != nil {
		log.Error("parse AUTHORING_USERS", slog.Any("err", err))
		os.Exit(1)
	}
	// The old shared credential stays valid while its env vars remain set, so
	// the check-sources workflow that authenticates with it keeps working
	// through the changeover. Its writes stamp whatever AUTHORING_USER says.
	if u, p := os.Getenv("AUTHORING_USER"), os.Getenv("AUTHORING_PASSWORD"); u != "" && p != "" {
		users = append(users, portalUser{name: u, pass: p})
	}
	if len(users) == 0 {
		log.Error(`no logins configured — set AUTHORING_USERS to "Name:password,Name:password"`)
		os.Exit(1)
	}

	ctx := context.Background()
	pg, err := store.New(ctx, *dsn)
	if err != nil {
		log.Error("connect db", slog.Any("err", err))
		os.Exit(2)
	}
	defer pg.Close()

	if err := dbpkg.Migrate(ctx, pg.Pool()); err != nil {
		log.Error("migrate", slog.Any("err", err))
		os.Exit(2)
	}

	tmpl, err := template.New("").Funcs(templateFuncs).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		log.Error("parse templates", slog.Any("err", err))
		os.Exit(1)
	}

	siteURL := strings.TrimRight(os.Getenv("SITE_URL"), "/")
	if siteURL == "" {
		siteURL = "https://renterlaw.org"
	}
	s := &srv{pg: pg, log: log, tmpl: tmpl, jobs: newJobSet(), sourceCache: newSourceFetchCache(2 * time.Minute), bulk: &bulkRun{}, siteURL: siteURL}

	// Warm the quality map's per-page memo, so the first click after a
	// deploy is as quick as the rest.
	go func() {
		if _, err := pg.AuthorQuality(context.Background()); err != nil {
			log.Warn("quality warm-up", "err", err)
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.dashboard)
	mux.HandleFunc("GET /guidelines", s.guidelines)
	mux.HandleFunc("GET /copy", s.copyList)
	mux.HandleFunc("GET /copy/{slug}", s.copyEdit)
	mux.HandleFunc("POST /copy/{slug}", s.copySave)
	mux.HandleFunc("GET /new", s.showForm)
	mux.HandleFunc("POST /new", s.submitForm)
	mux.HandleFunc("GET /edit/{id}", s.showEditForm)
	mux.HandleFunc("POST /edit/{id}", s.submitEditForm)
	mux.HandleFunc("GET /view/{id}", s.viewPlaybook)
	mux.HandleFunc("GET /preview/{id}", s.previewPlaybook)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(webstatic.Files))))
	mux.HandleFunc("POST /generate", s.generateDraft)
	mux.HandleFunc("POST /check-sources", s.checkSources)
	mux.HandleFunc("POST /publish/{id}", s.publish)
	mux.HandleFunc("GET /statements", s.statements)
	mux.HandleFunc("POST /statement/done", s.statementDone)
	mux.HandleFunc("POST /statement/save", s.statementSave)
	mux.HandleFunc("POST /statement/flag", s.statementFlag)
	mux.HandleFunc("POST /page/flag/done", s.pageFlagDone)
	mux.HandleFunc("POST /statement/change", s.statementChange)
	mux.HandleFunc("POST /statements/source/{id}/recheck", s.sourceRecheck)
	mux.HandleFunc("POST /publish-ready", s.publishReady)
	mux.HandleFunc("POST /unpublish/{id}", s.unpublish)
	mux.HandleFunc("GET /api/sources/{id}", s.sourcesJSON)
	mux.HandleFunc("POST /api/check-quote", s.checkQuoteLive)
	mux.HandleFunc("GET /api/source-text", s.sourceText)
	mux.HandleFunc("POST /delete/{id}", s.delete)
	mux.HandleFunc("POST /discover", s.discover)
	mux.HandleFunc("GET /candidates", s.candidates)
	mux.HandleFunc("POST /candidates/{id}/approve", s.approveCandidate)
	mux.HandleFunc("POST /candidates/{id}/reject", s.rejectCandidate)
	mux.HandleFunc("POST /candidates/{id}/snooze", s.snoozeCandidate)
	mux.HandleFunc("GET /queue", s.queue)
	mux.HandleFunc("POST /queue/bulk", s.bulkApprove)
	mux.HandleFunc("POST /queue/{id}/approve", s.approveProposal)
	mux.HandleFunc("POST /queue/{id}/reject", s.rejectProposal)
	mux.HandleFunc("POST /queue/{id}/snooze", s.snoozeProposal)
	mux.HandleFunc("GET /topics", s.topics)
	mux.HandleFunc("GET /topics/{slug}", s.topic)
	mux.HandleFunc("POST /topics/{slug}/publish", s.topicPublish)
	mux.HandleFunc("POST /topics/{slug}/propose", s.topicPropose)
	mux.HandleFunc("POST /topics/{slug}/pilot", s.topicPilot)
	mux.HandleFunc("GET /page/{id}", s.loopPage)
	mux.HandleFunc("POST /page/{id}/publish", s.pagePublish)
	mux.HandleFunc("POST /page/{id}/retry", s.pageRetry)
	mux.HandleFunc("POST /page/{id}/hold", s.pageHold)
	mux.HandleFunc("POST /page/{id}/flag/close", s.pageFlagClose)
	mux.HandleFunc("POST /page/{id}/todo", s.pageTodo)
	mux.HandleFunc("POST /page/{id}/note", s.pageNote)
	mux.HandleFunc("POST /page/{id}/note/remove", s.pageNoteRemove)
	mux.HandleFunc("POST /page/{id}/confirm", s.pageConfirm)
	mux.HandleFunc("GET /coverage", s.coverage)
	mux.HandleFunc("GET /quality", s.quality)
	mux.HandleFunc("GET /orgs", s.orgs)
	mux.HandleFunc("POST /orgs/contact", s.orgContact)
	mux.HandleFunc("POST /orgs/type", s.orgType)
	mux.HandleFunc("POST /orgs/hiding", s.orgHiding)
	mux.HandleFunc("GET /orgs/script", s.orgScript)
	mux.HandleFunc("POST /orgs/channel", s.orgChannel)
	mux.HandleFunc("POST /orgs/channel/remove", s.orgChannelRemove)

	// /healthz is outside the auth wrapper so Fly's health check can reach it.
	outer := http.NewServeMux()
	outer.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	// This is an internal tool on a public hostname: refuse indexing outright.
	outer.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})
	outer.Handle("/", noindex(basicAuth(users, mux)))

	httpSrv := &http.Server{Addr: *addr, Handler: outer, ReadHeaderTimeout: 5 * time.Second}

	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
		<-sig
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	log.Info("authoring started", slog.String("addr", *addr))
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("serve", slog.Any("err", err))
		os.Exit(1)
	}
}

// ---- handlers ---------------------------------------------------------------

func (s *srv) guidelines(w http.ResponseWriter, r *http.Request) {
	s.render(w, "guidelines.html", nil)
}

// issueBadge is one draft's issue rollup for the dashboard list: the count in
// the badge, every detail in the hover.
type issueBadge struct {
	N       int
	Tooltip string
	// PageFlag says an open page flag is among the issues, so the row's
	// blocked label can name it without a hover.
	PageFlag bool
}

// newIssueBadge rolls one page's gate issues into its badge.
func newIssueBadge(issues []store.PageIssue) *issueBadge {
	b := &issueBadge{N: len(issues), Tooltip: strings.Join(issueDetails(issues), "\n")}
	for _, is := range issues {
		if is.Code == "page-flag" {
			b.PageFlag = true
		}
	}
	return b
}

// dashboardView is the sort and filter state of the page list.
//
// It is remembered in a cookie because the review loop constantly leaves and
// comes back: publishing, deleting and saving all redirect to "/", and losing
// the sort on every action makes working steadily through one slice of the
// queue impossible. An explicit query parameter always beats the remembered
// value, so a link still means exactly what it says.
type dashboardView struct {
	Status string
	Sort   string
	Dir    string
	// Place is a jurisdiction slug at any level. Selecting a state shows the
	// cities under it, not just pages scoped to the state itself, because
	// "show me Massachusetts" means the work for Massachusetts.
	Place string
	// Lang narrows to one language ("" means every language). It exists so a
	// review pass can ignore the Spanish translations until an editor who
	// reads Spanish is doing that pass, without hiding them from the counts.
	Lang string
	// Kind narrows to one page kind ("" means every kind), so a pass over the
	// rules pages or the directories does not scroll past the playbooks.
	Kind string
	// Q is free text matched against the title, place name and topic slug,
	// case-insensitively. It is the "find the deposit pages" filter.
	Q string
	// Topic narrows to one topic slug; By to the person or agent who last
	// touched the page; Helpful to pages with ("answered") or without
	// ("unanswered") reader answers. Each is one column's filter.
	Topic   string
	By      string
	Helpful string
	// Needs narrows to pages that need one kind of work from a person, or
	// "any" for every page that needs something.
	Needs string
}

// pageKinds is the allowlist for Kind. It mirrors Playbook.PageKind; a value
// off the list is cleared rather than trusted, like the sort key.
var pageKinds = map[string]bool{"playbook": true, "directory": true, "faq": true, "checklist": true, "rules": true}

// maxQueryLen bounds the remembered text filter so a cookie cannot carry an
// arbitrarily long value.
const maxQueryLen = 100

const viewCookie = "authoring_view"

// sortableColumns is the allowlist. The sort key reaches a switch rather than
// any query, but it also round-trips through a cookie, so it is bounded here
// instead of trusted.
var sortableColumns = map[string]bool{
	"city": true, "title": true, "topic": true, "kind": true,
	"status": true, "updated": true, "created": true, "size": true,
	"helpful": true,
}

func (v dashboardView) normalize() dashboardView {
	if !statusFilters[v.Status] {
		v.Status = "all"
	}
	if !sortableColumns[v.Sort] {
		v.Sort = "updated"
	}
	if v.Lang != "en" && v.Lang != "es" {
		v.Lang = ""
	}
	if !pageKinds[v.Kind] {
		v.Kind = ""
	}
	if v.Helpful != "answered" && v.Helpful != "unanswered" {
		v.Helpful = ""
	}
	if v.Needs != "any" && store.NeedLabels[v.Needs] == "" {
		v.Needs = ""
	}
	v.Topic = strings.TrimSpace(v.Topic)
	v.By = strings.TrimSpace(v.By)
	v.Q = strings.TrimSpace(v.Q)
	if len(v.Q) > maxQueryLen {
		v.Q = v.Q[:maxQueryLen]
	}
	if v.Dir != "asc" && v.Dir != "desc" {
		// Dates default newest-first, which is what "what moved lately" means.
		// Everything else defaults A to Z.
		v.Dir = "asc"
		if v.Sort == "updated" || v.Sort == "created" {
			v.Dir = "desc"
		}
	}
	return v
}

func (v dashboardView) query() string {
	q := url.Values{"status": {v.Status}, "sort": {v.Sort}, "dir": {v.Dir}}
	if v.Place != "" {
		q.Set("place", v.Place)
	}
	if v.Lang != "" {
		q.Set("lang", v.Lang)
	}
	if v.Kind != "" {
		q.Set("kind", v.Kind)
	}
	if v.Q != "" {
		q.Set("q", v.Q)
	}
	if v.Topic != "" {
		q.Set("topic", v.Topic)
	}
	if v.By != "" {
		q.Set("by", v.By)
	}
	if v.Helpful != "" {
		q.Set("helpful", v.Helpful)
	}
	if v.Needs != "" {
		q.Set("needs", v.Needs)
	}
	return q.Encode()
}

// Link returns the href for the view with one filter field set to value,
// keeping everything else. An empty value clears that field. Field names are
// the query parameter names; an unknown field returns the view unchanged.
func (v dashboardView) Link(field, value string) template.URL {
	next := v
	switch field {
	case "place":
		next.Place = value
	case "lang":
		next.Lang = value
	case "kind":
		next.Kind = value
	case "q":
		next.Q = value
	case "topic":
		next.Topic = value
	case "by":
		next.By = value
	case "helpful":
		next.Helpful = value
	case "needs":
		next.Needs = value
	case "status":
		next.Status = value
	}
	return template.URL("/?" + next.normalize().query()) // #nosec G203
}

// Filtered says whether anything beyond the status tab narrows the list, so
// the publish-ready button can say it follows the filter.
func (v dashboardView) Filtered() bool {
	return v.Place != "" || v.Lang != "" || v.Kind != "" || v.Q != "" || v.Topic != "" || v.By != "" || v.Helpful != "" || v.Needs != ""
}

// PublishScoped says whether the publish-ready button covers fewer drafts
// than every ready one: a filter, or the revision status. Draft and All are
// not a narrowing, since "ready" already means drafts.
func (v dashboardView) PublishScoped() bool {
	return v.Filtered() || v.Status == "revision"
}

// KindLink returns the href for narrowing to one page kind, keeping every
// other part of the view. An empty kind clears the filter.
func (v dashboardView) KindLink(kind string) template.URL { return v.Link("kind", kind) }

// QLink returns the href for the text filter set to q, keeping the rest of the
// view. An empty q clears it.
func (v dashboardView) QLink(q string) template.URL { return v.Link("q", q) }

// matches reports whether a row passes the kind and text filters. Place and
// language need lookups the view does not hold, so they live in filterRows.
func (v dashboardView) matches(p store.AuthorPlaybookRow) bool {
	if v.Kind != "" && p.PageKind != v.Kind {
		return false
	}
	if v.Topic != "" && p.TopicSlug != v.Topic {
		return false
	}
	if v.By != "" && p.UpdatedBy != v.By {
		return false
	}
	answered := p.HelpfulYes+p.HelpfulNo > 0
	if (v.Helpful == "answered" && !answered) || (v.Helpful == "unanswered" && answered) {
		return false
	}
	if v.Q == "" {
		return true
	}
	q := strings.ToLower(v.Q)
	return strings.Contains(strings.ToLower(p.Title), q) ||
		strings.Contains(strings.ToLower(p.JurisdictionName), q) ||
		strings.Contains(p.TopicSlug, q)
}

// PlaceLink returns the href for filtering to one location, keeping the current
// status and sort. An empty slug clears the filter.
func (v dashboardView) PlaceLink(slug string) template.URL { return v.Link("place", slug) }

// LangLink returns the href for narrowing to one language, keeping the current
// status, sort and place. An empty code clears the filter.
func (v dashboardView) LangLink(lang string) template.URL { return v.Link("lang", lang) }

// StatusLink returns the href for one status tab, carrying sort, place and
// language along: switching to Drafts must not silently widen the list.
func (v dashboardView) StatusLink(status string) template.URL { return v.Link("status", status) }

// SortLink returns the full href for sorting by col: the same column reversed,
// or a fresh column at its natural direction.
//
// It returns template.URL rather than a string because html/template treats a
// bare value after "/?" as a single query parameter and escapes the "=" and "&"
// inside it, which silently turns every sort link into one meaningless
// parameter. Marking it trusted is safe because status, sort and dir come from
// fixed allowlists in normalize(), and place — which is a slug, so no allowlist
// can be written here — is percent-encoded by url.Values.Encode before it
// reaches the URL. The dashboard also drops a place it does not recognise.
//
// Place is carried through: sorting a filtered list must not silently widen it
// back to every city.
func (v dashboardView) SortLink(col string) template.URL {
	next := v
	next.Sort, next.Dir = col, ""
	if v.Sort == col {
		next.Dir = "asc"
		if v.Dir == "asc" {
			next.Dir = "desc"
		}
	}
	return template.URL("/?" + next.normalize().query()) // #nosec G203
}

// Arrow marks the sorted column in the header.
func (v dashboardView) Arrow(col string) string {
	if v.Sort != col {
		return ""
	}
	if v.Dir == "asc" {
		return "▲"
	}
	return "▼"
}

func readView(r *http.Request) dashboardView {
	q := r.URL.Query()
	v := viewFromValues(q)
	if v == (dashboardView{}) {
		if c, err := r.Cookie(viewCookie); err == nil {
			if remembered, err := url.ParseQuery(c.Value); err == nil {
				v = viewFromValues(remembered)
			}
		}
	}
	return v.normalize()
}

func viewFromValues(q url.Values) dashboardView {
	return dashboardView{
		Status: q.Get("status"), Sort: q.Get("sort"), Dir: q.Get("dir"),
		Place: q.Get("place"), Lang: q.Get("lang"), Kind: q.Get("kind"), Q: q.Get("q"),
		Topic: q.Get("topic"), By: q.Get("by"), Helpful: q.Get("helpful"),
		Needs: q.Get("needs"),
	}
}

// filterState is what the dashboard needs to show and re-run the filters:
// the view with unknown values cleared, the jurisdiction tree, and whether
// more than one language has pages.
type filterState struct {
	view         dashboardView
	parentOf     map[string]string
	meta         map[string]store.Jurisdiction
	showLanguage bool
}

// prepareFilters validates the view against the pages that exist: any filter
// value that matches no page at all is cleared, so a stale cookie or a
// hand-edited URL never hides everything. Validation looks at every page,
// not the filtered list, so one filter never clears another.
func (s *srv) prepareFilters(ctx context.Context, view dashboardView, all []store.AuthorPlaybookRow) filterState {
	parentOf, meta := s.jurisdictionTree(ctx)
	langs, topics, bys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, p := range all {
		langs[p.Language] = true
		topics[p.TopicSlug] = true
		bys[p.UpdatedBy] = true
	}
	if _, ok := meta[view.Place]; !ok {
		view.Place = ""
	}
	if !langs[view.Lang] {
		view.Lang = ""
	}
	if !topics[view.Topic] {
		view.Topic = ""
	}
	if !bys[view.By] {
		view.By = ""
	}
	return filterState{view: view, parentOf: parentOf, meta: meta, showLanguage: len(langs) > 1}
}

// apply returns the rows that pass every filter in the view except the
// status tab when withStatus is false. It is pure so the dashboard can run it
// once per picker with that picker's own field cleared.
func (v dashboardView) apply(rows []store.AuthorPlaybookRow, parentOf map[string]string, withStatus bool) []store.AuthorPlaybookRow {
	kept := make([]store.AuthorPlaybookRow, 0, len(rows))
	for _, p := range rows {
		switch {
		// Location: a page belongs to a place if that place is anywhere in
		// its jurisdiction's ancestry, so Massachusetts shows Boston's pages.
		case v.Place != "" && !underPlace(p.JurisdictionSlug, v.Place, parentOf):
		// Content in a deferred language (ADR-015 D3) is out of the working
		// set: it shows only when the filter names that language.
		case v.Lang != "" && p.Language != v.Lang:
		case v.Lang == "" && !store.LanguageActive(p.Language):
		case !v.matches(p):
		case withStatus && !statusMatches(v.Status, p):
		default:
			kept = append(kept, p)
		}
	}
	return kept
}

// statusFilters are the values the status picker accepts. "revision" is not
// a stored status: it is the drafts that replace a page already live, which
// the list otherwise only marks with a badge, so a revision pass meant
// hunting through every draft.
var statusFilters = map[string]bool{"all": true, "draft": true, "revision": true, "published": true, "superseded": true}

// statusMatches reports whether a row belongs under the status filter.
func statusMatches(status string, p store.AuthorPlaybookRow) bool {
	switch status {
	case "all":
		return true
	case "revision":
		return p.Status == "draft" && p.RevisesPublished
	default:
		return p.Status == status
	}
}

func underPlace(slug, place string, parentOf map[string]string) bool {
	for ; slug != ""; slug = parentOf[slug] {
		if slug == place {
			return true
		}
	}
	return false
}

// without returns the view with one filter field cleared, for a picker's
// counts: the City picker counts pages that pass every filter but City.
func (v dashboardView) without(field string) dashboardView {
	switch field {
	case "place":
		v.Place = ""
	case "kind":
		v.Kind = ""
	case "topic":
		v.Topic = ""
	case "by":
		v.By = ""
	}
	return v
}

// filterRows is prepareFilters followed by apply without the status tab: the
// list the tabs count, and the drafts the publish-ready button scopes to.
func (s *srv) filterRows(ctx context.Context, view dashboardView, all []store.AuthorPlaybookRow) ([]store.AuthorPlaybookRow, filterState) {
	st := s.prepareFilters(ctx, view, all)
	return st.view.apply(all, st.parentOf, false), st
}

// sortPlaybooks orders rows in place. SliceStable so that re-sorting on a
// column with many equal values (status, kind) keeps the previous order inside
// each group rather than reshuffling rows the author was reading.
func sortPlaybooks(rows []store.AuthorPlaybookRow, key, dir string) {
	// Drafts first: the list is a review queue, so "status ascending" should
	// mean most-needing-attention rather than alphabetical.
	rank := map[string]int{"draft": 0, "published": 1, "superseded": 2}
	less := func(a, b store.AuthorPlaybookRow) bool {
		switch key {
		case "city":
			return strings.ToLower(a.JurisdictionName) < strings.ToLower(b.JurisdictionName)
		case "title":
			return strings.ToLower(a.Title) < strings.ToLower(b.Title)
		case "topic":
			return a.TopicSlug < b.TopicSlug
		case "kind":
			return a.PageKind < b.PageKind
		case "status":
			return rank[a.Status] < rank[b.Status]
		case "created":
			return a.CreatedAt.Before(b.CreatedAt)
		case "size":
			return a.StatementCount < b.StatementCount
		case "helpful":
			return helpfulShare(a) < helpfulShare(b)
		default:
			return a.UpdatedAt.Before(b.UpdatedAt)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if dir == "desc" {
			return less(rows[j], rows[i])
		}
		return less(rows[i], rows[j])
	})
}

// helpfulShare is the part of a page's answers that said yes. Sorted
// ascending, the pages readers found least helpful come first, and pages
// nobody has answered for go last rather than reading as 0% helpful.
func helpfulShare(r store.AuthorPlaybookRow) float64 {
	n := r.HelpfulYes + r.HelpfulNo
	if n == 0 {
		return 2
	}
	return float64(r.HelpfulYes) / float64(n)
}

func (s *srv) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	playbooks, err := s.pg.AuthorListPlaybooks(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cities, err := s.pg.ListCityJurisdictions(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	counts, err := s.pg.CandidateCounts(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	proposals, err := s.pendingProposalCount(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	draftIssues, err := s.pg.AuthorDraftIssues(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	// Pointer values so the template's {{with}} skips clean rows; a zero
	// struct would count as truthy and badge every draft.
	issueBadges := make(map[int64]*issueBadge, len(draftIssues))
	for pid, issues := range draftIssues {
		issueBadges[pid] = newIssueBadge(issues)
	}
	// Standing per draft (ADR-019): every draft statement folded through the
	// one rule the cards use, so the worklist row and the cards agree.
	// Pointers for the same reason as the issue badges: a missing row must
	// read as absent, not as zero of zero.
	draftRows, err := s.pg.ReviewStatementsOnDrafts(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	standing := map[int64]*store.PageStanding{}
	for _, row := range draftRows {
		ps := standing[row.PlaybookID]
		if ps == nil {
			ps = &store.PageStanding{}
			standing[row.PlaybookID] = ps
		}
		ps.Aggregate(row.Stmt.Standing())
	}
	// What each page needs from a person, and the topics ready to publish
	// together (decided 2026-12-11).
	needs, readyTopics, err := s.people(r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	all := playbooks
	playbooks, st := s.filterRows(ctx, readView(r), all)
	view := st.view
	needCounts := map[string]int{}
	for _, p := range playbooks {
		if n, ok := needs[p.ID]; ok {
			needCounts[n.Need]++
			needCounts["any"]++
		}
	}
	if view.Needs != "" {
		kept := make([]store.AuthorPlaybookRow, 0, len(playbooks))
		for _, p := range playbooks {
			if n, ok := needs[p.ID]; ok && (view.Needs == "any" || n.Need == view.Needs) {
				kept = append(kept, p)
			}
		}
		playbooks = kept
	}

	// Picker counts follow every other filter on the page, status tab
	// included: on Drafts in Texas, the Topic picker counts Texas drafts per
	// topic. Each picker's own field is left out so it still offers every
	// value the other filters allow, including the one selected.
	facet := func(field string) []store.AuthorPlaybookRow {
		return view.without(field).apply(all, st.parentOf, true)
	}
	places := placeOptionsFrom(facet("place"), st.parentOf, st.meta)
	kinds := kindOptions(facet("kind"))
	topics := countBy(facet("topic"), func(p store.AuthorPlaybookRow) string { return p.TopicSlug })
	bys := countBy(facet("by"), func(p store.AuthorPlaybookRow) string { return p.UpdatedBy })

	// Drafts and published pages share one table, so a review pass through a
	// batch of drafts otherwise means scrolling past every live page. The tab
	// counts are taken after the place and language filters so that they
	// describe the list the tabs switch between, not the whole queue.
	var draftCount, publishedCount, supersededCount int
	for _, p := range playbooks {
		switch p.Status {
		case "draft":
			draftCount++
		case "superseded":
			supersededCount++
		default:
			publishedCount++
		}
	}
	if view.Status != "all" {
		kept := make([]store.AuthorPlaybookRow, 0, len(playbooks))
		for _, p := range playbooks {
			if statusMatches(view.Status, p) {
				kept = append(kept, p)
			}
		}
		playbooks = kept
	}
	sortPlaybooks(playbooks, view.Sort, view.Dir)
	// Pages that need a person lead the list, most urgent label first,
	// whatever the chosen sort orders within them.
	needRank := map[string]int{}
	for i, n := range store.NeedOrder {
		needRank[n] = i + 1
	}
	rankOf := func(p store.AuthorPlaybookRow) int {
		if n, ok := needs[p.ID]; ok {
			return needRank[n.Need]
		}
		return len(store.NeedOrder) + 1
	}
	sort.SliceStable(playbooks, func(i, j int) bool { return rankOf(playbooks[i]) < rankOf(playbooks[j]) })
	type needOption struct {
		Value, Label string
		Count        int
	}
	needOptions := []needOption{{"any", "Anything", needCounts["any"]}}
	for _, n := range store.NeedOrder {
		needOptions = append(needOptions, needOption{n, store.NeedLabels[n], needCounts[n]})
	}

	// Drafts the gate would pass right now, for the publish-ready button.
	// Counted after every filter, the status picker included, so that the
	// button offers what the list shows: narrowing to one state, or to
	// revisions, and pressing Publish must not publish the rest too.
	readyCount := 0
	for _, pb := range playbooks {
		if pb.Status == "draft" && len(draftIssues[pb.ID]) == 0 {
			readyCount++
		}
	}

	// Secure is set unconditionally rather than sniffed from the request: Fly
	// terminates TLS upstream, so r.TLS is nil in production and any check
	// based on it would disable the flag exactly where it matters. Browsers
	// treat http://localhost as a secure context, so local development still
	// stores it.
	http.SetCookie(w, &http.Cookie{
		Name: viewCookie, Value: view.query(), Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: 30 * 24 * 3600,
	})

	s.render(w, "dashboard.html", map[string]any{
		"Actor":           actor(r),
		"Issues":          issueBadges,
		"Standing":        standing,
		"Needs":           needs,
		"NeedOptions":     needOptions,
		"ReadyTopics":     readyTopics,
		"ReadyCount":      readyCount,
		"Playbooks":       playbooks,
		"Cities":          cities,
		"ReviewCounts":    counts,
		"Generating":      s.jobs.list(),
		"Proposals":       proposals,
		"View":            view,
		"Places":          places.Opts(),
		"Status":          view.Status,
		"ShowLanguage":    st.showLanguage,
		"Kinds":           kinds,
		"Topics":          topics,
		"Bys":             bys,
		"DraftCount":      draftCount,
		"PublishedCount":  publishedCount,
		"TotalCount":      draftCount + publishedCount + supersededCount,
		"SupersededCount": supersededCount,
		"Msg":             r.URL.Query().Get("msg"),
		"Err":             r.URL.Query().Get("err"),
	})
}

// generateDraft kicks off an AI drafting run for a city+topic in a background
// goroutine (it takes minutes) and returns immediately. The draft appears in the
// dashboard when the run finishes; progress is logged server-side.
func (s *srv) generateDraft(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	topic := toSlug(strings.TrimSpace(r.FormValue("topic_slug")))

	redirect := func(param, msg string) {
		http.Redirect(w, r, "/?"+param+"="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	if topic == "" {
		redirect("err", "enter a topic slug")
		return
	}
	// Topics are a closed registry; drafting may not invent one.
	registryTopic, err := s.pg.GetTopicBySlug(r.Context(), topic)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			redirect("err", "unknown topic "+topic+" — pick one that already exists")
			return
		}
		s.serverError(w, err)
		return
	}
	topicName := registryTopic.Name
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		redirect("err", "ANTHROPIC_API_KEY is not set on the authoring server — cannot generate")
		return
	}

	jur, userErr, err := s.resolveCity(r.Context(), r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if userErr != "" {
		redirect("err", userErr)
		return
	}
	city := jur.Slug

	key := city + "/" + topic
	if !s.jobs.start(key) {
		redirect("msg", "already generating "+key)
		return
	}
	// A drafting run outlives the request that started it, so binding it to the
	// request context would cancel the job the moment the browser got its
	// redirect. context.Background is deliberate here.
	go func() { // #nosec G118
		defer s.jobs.done(key)
		report, err := draftagent.Run(context.Background(), drafting.New(s.pg), draftagent.Options{
			JurisdictionSlug: city,
			TopicSlug:        topic,
			TopicName:        topicName,
			Log: func(format string, a ...any) {
				s.log.Info("draftgen", slog.String("job", key), slog.String("msg", fmt.Sprintf(format, a...)))
			},
		})
		if err != nil {
			s.log.Error("draftgen failed", slog.String("job", key), slog.Any("err", err), slog.Int("steps", report.Steps))
			return
		}
		s.log.Info("draftgen saved", slog.String("job", key),
			slog.Int("steps", report.Steps),
			slog.Int64("input_tokens", report.Usage.InputTokens),
			slog.Int64("output_tokens", report.Usage.OutputTokens))
	}()
	redirect("msg", "generating draft for "+key+" — refresh in a minute to see it")
}

// checkSources re-fetches every cited source in the background and flags any
// whose content changed since last review. No AI, no cost.
func (s *srv) checkSources(w http.ResponseWriter, r *http.Request) {
	key := "sources-check"
	if !s.jobs.start(key) {
		http.Redirect(w, r, "/queue?msg="+url.QueryEscape("a source check is already running"), http.StatusSeeOther)
		return
	}
	go func() {
		defer s.jobs.done(key)
		// The states whose code only a person can read (ADR-038 D7): their
		// legislatures' new acts are read first. It is quick, and it does
		// not depend on the source check that follows.
		acts, err := codewatch.Run(context.Background(), s.pg, codewatch.Web{Raw: drafting.FetchRaw, Text: drafting.TextOf}, time.Now(), func(format string, a ...any) {
			s.log.Info("codewatch", slog.String("msg", fmt.Sprintf(format, a...)))
		})
		if err != nil {
			s.log.Error("codewatch failed", slog.Any("err", err))
		} else {
			s.log.Info("codewatch done", slog.Int("states", acts.States), slog.Int("new_acts", acts.New), slog.Int("failed", acts.Failed))
		}
		res, err := sourcecheck.Run(context.Background(), s.pg, drafting.FetchExtract, func(format string, a ...any) {
			s.log.Info("sourcecheck", slog.String("msg", fmt.Sprintf(format, a...)))
		})
		if err != nil {
			s.log.Error("sourcecheck failed", slog.Any("err", err))
			return
		}
		s.log.Info("sourcecheck done",
			slog.Int("sources", res.Sources), slog.Int("drifted", res.Drifted), slog.Int("proposals", res.Proposed),
			slog.Int("failed", res.Failed), slog.Int("unreadable", res.Unreadable),
			slog.Int("errored", res.Errored))
	}()
	http.Redirect(w, r, "/queue?msg="+url.QueryEscape("re-checking sources for changes — drift is filed as each fetch finishes; refresh in a moment"), http.StatusSeeOther)
}

// ---- source discovery -------------------------------------------------------

// discover resolves the target jurisdiction (an existing city, or a new
// city+state typed into the form), runs the registry providers, and stores the
// resulting candidates for the author to triage. Discovery only seeds the
// research shelf — nothing here writes statements or citations.
func (s *srv) discover(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	j, userErr, err := s.resolveCity(ctx, r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if userErr != "" {
		http.Error(w, userErr, http.StatusBadRequest)
		return
	}
	cands := discover.Run(j.Slug, discover.DefaultProviders()...)
	if _, err := s.pg.InsertCandidates(ctx, j.ID, cands); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, "/candidates?j="+url.QueryEscape(j.Slug), http.StatusSeeOther)
}

// resolveCity returns the target city jurisdiction from the form: an existing
// city (jurisdiction_select), or a new city+state (new_city_name/new_state_name)
// that it creates. A non-empty userErr is a bad-input message for the caller to
// surface; err is a real failure.
func (s *srv) resolveCity(ctx context.Context, r *http.Request) (store.Jurisdiction, string, error) {
	newCity := strings.TrimSpace(r.FormValue("new_city_name"))
	newState := strings.TrimSpace(r.FormValue("new_state_name"))
	if newCity != "" {
		if newState == "" {
			return store.Jurisdiction{}, "State name is required for a new city.", nil
		}
		state, err := s.pg.UpsertJurisdiction(ctx, store.UpsertJurisdictionParams{
			Kind: "state", Name: newState, Slug: toSlug(newState),
		})
		if err != nil {
			return store.Jurisdiction{}, "", err
		}
		city, err := s.pg.UpsertJurisdiction(ctx, store.UpsertJurisdictionParams{
			ParentID: &state.ID, Kind: "city", Name: newCity, Slug: toSlug(newCity),
		})
		return city, "", err
	}
	slug := strings.TrimSpace(r.FormValue("jurisdiction_select"))
	if slug == "" || slug == "new" {
		return store.Jurisdiction{}, "Select a city or enter a new one.", nil
	}
	city, err := s.pg.GetJurisdictionBySlug(ctx, slug)
	return city, "", err
}

// candidateView decorates a stored candidate with display-only fields.
type candidateView struct {
	store.SourceCandidate
	ConfidencePct int
}

func (s *srv) candidates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.URL.Query().Get("j")
	if slug == "" {
		http.Error(w, "missing ?j=<city-slug>", http.StatusBadRequest)
		return
	}
	j, err := s.pg.GetJurisdictionBySlug(ctx, slug)
	if err != nil {
		s.serverError(w, err)
		return
	}
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	cands, err := s.pg.ListCandidates(ctx, j.ID, status)
	if err != nil {
		s.serverError(w, err)
		return
	}
	views := make([]candidateView, len(cands))
	for i, c := range cands {
		views[i] = candidateView{SourceCandidate: c, ConfidencePct: int(c.Confidence*100 + 0.5)}
	}
	s.render(w, "candidates.html", map[string]any{
		"City":       j,
		"Status":     status,
		"Candidates": views,
	})
}

// approveCandidate promotes a candidate into a real (uncited) sources row, ready
// to attach when the author writes statements, then marks it approved.
func (s *srv) approveCandidate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	c, err := s.pg.GetCandidate(ctx, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	src, err := s.pg.UpsertSource(ctx, store.UpsertSourceParams{
		URL:            c.URL,
		Publisher:      c.Publisher,
		JurisdictionID: c.JurisdictionID,
		Kind:           c.KindGuess,
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	if err := s.pg.SetCandidateStatus(ctx, id, "approved", &src.ID); err != nil {
		s.serverError(w, err)
		return
	}
	s.redirectToCandidates(w, r)
}

func (s *srv) rejectCandidate(w http.ResponseWriter, r *http.Request) {
	s.triageCandidate(w, r, "rejected")
}

func (s *srv) snoozeCandidate(w http.ResponseWriter, r *http.Request) {
	s.triageCandidate(w, r, "snoozed")
}

func (s *srv) triageCandidate(w http.ResponseWriter, r *http.Request, status string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if err := s.pg.SetCandidateStatus(r.Context(), id, status, nil); err != nil {
		s.serverError(w, err)
		return
	}
	s.redirectToCandidates(w, r)
}

// redirectToCandidates returns to the candidate queue for the city carried in
// the form's hidden "j" field (falls back to the dashboard).
func (s *srv) redirectToCandidates(w http.ResponseWriter, r *http.Request) {
	slug := r.FormValue("j")
	if slug == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/candidates?j="+url.QueryEscape(slug), http.StatusSeeOther)
}

func (s *srv) showForm(w http.ResponseWriter, r *http.Request) {
	jurisdictions, err := s.pg.ListAuthorableJurisdictions(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	topics, err := s.pg.ListTopicRegistry(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := map[string]any{
		"Jurisdictions": jurisdictions, "Topics": topics, "Error": "",
		"PreloadJSON":      template.JS("null"),
		"ConceptsJSON":     s.conceptsJSON(r.Context()),
		"IssuesJSON":       template.JS("[]"), // a new page has no stored issues yet
		"TopicSlug":        "",
		"ImportGroups":     s.importablePages(r.Context(), 0, ""),
		"Languages":        languageOptions(),
		"SelectedLanguage": "en",
	}

	// ?from=<id> pre-fills the form from an existing playbook as a reference
	if fromID := r.URL.Query().Get("from"); fromID != "" {
		id, err := strconv.ParseInt(fromID, 10, 64)
		if err == nil {
			if pw, err := s.pg.AuthorGetPlaybook(r.Context(), id); err == nil {
				editorial, _ := s.pg.GetEditorialSource(r.Context())
				pj, _ := json.Marshal(buildPreload(pw, editorial.ID))
				//nolint:gosec // pj is json.Marshal output of an internal struct, not user input
				data["PreloadJSON"] = template.JS(pj)
			}
		}
	}

	s.render(w, "form.html", data)
}

// conceptsJSON renders both tag registries (ADR-011) for the form's
// per-statement selects: {"concepts": [{slug, name, topic}], "topics":
// [{slug, name}]}. A read failure degrades to empty lists — the form then
// simply offers no tag select — rather than blocking authoring on a registry
// lookup.
func (s *srv) conceptsJSON(ctx context.Context) template.JS {
	type conceptRow struct {
		Slug  string `json:"slug"`
		Name  string `json:"name"`
		Topic string `json:"topic"`
	}
	type topicRow struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	payload := struct {
		Concepts []conceptRow `json:"concepts"`
		Topics   []topicRow   `json:"topics"`
	}{Concepts: []conceptRow{}, Topics: []topicRow{}}
	if concepts, err := s.pg.ListConcepts(ctx); err == nil {
		for _, c := range concepts {
			payload.Concepts = append(payload.Concepts, conceptRow{Slug: c.Slug, Name: c.Name, Topic: c.TopicSlug})
		}
	} else {
		s.log.Error("list concepts", slog.Any("err", err))
	}
	if topics, err := s.pg.ListTopicRegistry(ctx); err == nil {
		for _, t := range topics {
			payload.Topics = append(payload.Topics, topicRow{Slug: t.Slug, Name: t.Name})
		}
	} else {
		s.log.Error("list topic registry", slog.Any("err", err))
	}
	b, _ := json.Marshal(payload)
	//nolint:gosec // json.Marshal output of registry rows, not user input
	return template.JS(b)
}

// parseStatementTag splits the form's combined tag value — "c:{slug}" for a
// concept, "t:{slug}" for a whole-topic reference (ADR-011 D7), "" for
// neither — into the two store params.
func parseStatementTag(v string) (conceptSlug, topicRefSlug string) {
	v = strings.TrimSpace(v)
	switch {
	case strings.HasPrefix(v, "c:"):
		return v[2:], ""
	case strings.HasPrefix(v, "t:"):
		return "", v[2:]
	}
	return "", ""
}

// fmtDate renders a timestamp (time.Time or *time.Time) for the authoring UI;
// nil/zero shows an em dash.
// templateFuncs is shared with the template tests so that a helper added here
// cannot be missing where the templates are parsed for rendering checks.
var templateFuncs = template.FuncMap{
	"date":      fmtDate,
	"join":      strings.Join,
	"datetime":  fmtDateTime,
	"inc":       func(i int) int { return i + 1 }, // 1-based row numbers
	"dec":       func(i int) int { return i - 1 }, // back to a 0-based card id
	"highlight": highlight,
	"wordDiff":  wordDiff,
	// dict builds the argument of a nested template from key/value pairs,
	// so a cell template can take its row and its column.
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			if k, ok := kv[i].(string); ok {
				m[k] = kv[i+1]
			}
		}
		return m
	},
}

// highlight renders a passage with one quote marked inside it, both escaped.
// The passage is the checker's context window and the quote is the cited
// text (or the nearest passage found now); marking it is what lets a reviewer
// see at a glance which words moved.
func highlight(passage, quote string) template.HTML {
	passage, quote = strings.TrimSpace(passage), strings.TrimSpace(quote)
	if quote == "" {
		return template.HTML(template.HTMLEscapeString(passage)) //nolint:gosec // escaped
	}
	at := strings.Index(passage, quote)
	if at < 0 {
		return template.HTML(template.HTMLEscapeString(passage)) //nolint:gosec // escaped
	}
	return template.HTML( //nolint:gosec // every segment is escaped
		template.HTMLEscapeString(passage[:at]) + "<mark>" + template.HTMLEscapeString(quote) + "</mark>" + template.HTMLEscapeString(passage[at+len(quote):]))
}

func fmtDate(v any) string {
	var t time.Time
	switch x := v.(type) {
	case time.Time:
		t = x
	case *time.Time:
		if x == nil {
			return "—"
		}
		t = *x
	default:
		return "—"
	}
	if t.IsZero() {
		return "—"
	}
	return t.Format("Jan 2, 2006")
}

// portalZone is where the people using the portal are; the server runs in
// UTC and a bare "17:58" would mislead.
var portalZone = func() *time.Location {
	if loc, err := time.LoadLocation("America/New_York"); err == nil {
		return loc
	}
	return time.UTC
}()

// fmtDateTime is fmtDate with the time of day, for stamps where "when today"
// matters: a Done, a save, a confirmation.
func fmtDateTime(v any) string {
	var t time.Time
	switch x := v.(type) {
	case time.Time:
		t = x
	case *time.Time:
		if x == nil {
			return "—"
		}
		t = *x
	default:
		return "—"
	}
	if t.IsZero() {
		return "—"
	}
	return t.In(portalZone).Format("Jan 2, 2006 15:04 MST")
}

// viewPlaybook is the page's statements screen: the one statements list
// filtered to this page (ADR-019).
func (s *srv) viewPlaybook(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	q := "/statements?page=" + strconv.FormatInt(id, 10)
	if msg := r.URL.Query().Get("msg"); msg != "" {
		q += "&msg=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, q, http.StatusSeeOther)
}

// previewPlaybook renders a playbook (draft or published) through the live
// site's own template, so the author sees exactly what publishing would produce.
func (s *srv) previewPlaybook(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	pw, err := s.pg.AuthorGetPlaybook(r.Context(), id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	// Match the live renderer: a national page previews with its topic-hub
	// links on tagged statements (ADR-011 D4, amended), so publishing holds
	// no surprises.
	var hubByConcept, publishedTopics map[string]string
	if pw.Jurisdiction.Kind == "country" {
		hubByConcept, _ = s.pg.ConceptHubTopics(r.Context(), pw.Playbook.Language)
		if pts, terr := s.pg.ListPublishedTopics(r.Context(), pw.Playbook.Language); terr == nil {
			publishedTopics = map[string]string{}
			for _, pt := range pts {
				publishedTopics[pt.Slug] = pt.Name
			}
		}
	}
	page := sitehandlers.BuildPlaybookPage(r.Context(), pw, hubByConcept, publishedTopics, s.log)
	page.Preview = true
	// A preview has no Local Help path, so a note's link to it shows as
	// plain words.
	page.LinkLocalHelp()
	// A rules page previews with drafts counted, so the editor sees what
	// it will show once the pages it borrows from publish.
	if pw.Playbook.PageKind == "rules" {
		answers, err := s.pg.RulesAnswers(r.Context(), pw.Jurisdiction.ID, pw.Topic.Slug, pw.Playbook.Language, true)
		if err != nil {
			s.log.Error("rules answers", slog.Any("err", err))
		}
		page.Rules = sitehandlers.BuildRulesEntries(pw.Playbook.Language, pw.Jurisdiction, answers)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := sitetmpl.Render(w, page); err != nil {
		s.log.Error("render preview", slog.Any("err", err))
	}
}

// isAutosave reports whether this save was posted by the form's autosave
// timer rather than the Save button. An autosave answers JSON instead of
// redirecting, and never fetches sources to check quotes — it fires every
// minute, and hammering a slow or blocked source once a minute would turn
// the safety net into a load test.
func isAutosave(r *http.Request) bool { return r.FormValue("autosave") == "1" }

// writeJSON answers an autosave request.
func (s *srv) writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.log.Error("encode autosave response", slog.Any("err", err))
	}
}

func (s *srv) autosaveError(w http.ResponseWriter, msg string) {
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": msg})
}

// issueDetails flattens page issues to the strings the form and the action
// pages show.
func issueDetails(issues []store.PageIssue) []string {
	out := make([]string, len(issues))
	for i, is := range issues {
		out[i] = is.Detail
	}
	return out
}

// issueJSON is one publish blocker in the shape the editor's live panel
// reads; Stmt lets it scroll to the statement the issue sits on.
type issueJSON struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
	Stmt   int    `json:"stmt"` // 1-based statement position; 0 = page-level
}

func issuesAsJSON(issues []store.PageIssue) []issueJSON {
	out := make([]issueJSON, len(issues))
	for i, is := range issues {
		out[i] = issueJSON{Code: is.Code, Detail: is.Detail, Stmt: is.Stmt}
	}
	return out
}

// issuesJS marshals issues for embedding in the form template. json.Marshal
// escapes <, > and & by default, so the result is safe inside a script block.
func issuesJS(issues []store.PageIssue) template.JS {
	b, _ := json.Marshal(issuesAsJSON(issues))
	//nolint:gosec // json.Marshal output with default HTML escaping, see above
	return template.JS(b)
}

// parsePageContent reads the form's sources and statements without refusing
// any of it (ADR-013): saving captures what is there, and what is wrong with
// it surfaces as page issues after the save. The returned notes name anything
// that could not be captured at all — a source card with no URL has no row to
// store, and a reference-only domain may never become a source — so the
// author is told rather than left to notice.
//
// verifyQuotes controls whether new quotes are checked against the live
// source right now (stamping checked_at when they match). Manual saves check;
// autosaves skip the fetch and leave new quotes unverified until a manual
// save or a live blur-check confirms them.
func (s *srv) parsePageContent(ctx context.Context, r *http.Request, lang, actorName string, verifyQuotes bool) ([]store.IngestStatementParams, []string, error) {
	var notes []string

	srcIndices := parseIndices(r.FormValue("active_sources"))
	sourceByIdx := make(map[int]store.Source, len(srcIndices))
	srcLocatorByIdx := make(map[int]string, len(srcIndices))
	for _, i := range srcIndices {
		u := strings.TrimSpace(r.FormValue(fmt.Sprintf("src_url_%d", i)))
		pub := strings.TrimSpace(r.FormValue(fmt.Sprintf("src_pub_%d", i)))
		knd := r.FormValue(fmt.Sprintf("src_kind_%d", i))
		loc := r.FormValue(fmt.Sprintf("src_loc_%d", i))
		if u == "" {
			notes = append(notes, fmt.Sprintf("source %d has no URL yet, so it was not kept — sources are stored by URL", i+1))
			continue
		}
		if discover.ReferenceOnly(u) {
			notes = append(notes, fmt.Sprintf("source %d (%s) is reference-only (lawyer marketing or content mill) and was not kept — cite the primary law it summarizes", i+1, u))
			continue
		}
		src, err := s.pg.UpsertSource(ctx, store.UpsertSourceParams{
			URL: u, Publisher: pub, Kind: knd,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("save source %d (%s): %w", i+1, u, err)
		}
		sourceByIdx[i] = src
		srcLocatorByIdx[i] = loc
	}

	editorialSrc, err := s.pg.GetEditorialSource(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("editorial source not found — run migrations first: %w", err)
	}

	qv := newQuoteVerifier(s.pg, s.sourceCache)
	if !verifyQuotes {
		qv = knownQuoteVerifier(s.pg)
	}
	stmtIndices := parseIndices(r.FormValue("active_stmts"))
	var statements []store.IngestStatementParams
	for _, ji := range stmtIndices {
		// Empty bodies are kept: an empty card is usually exactly what the
		// author means to come back and fill in, and dropping it on save —
		// which autosave now does unasked — would delete it while they look.
		body := strings.TrimSpace(r.FormValue(fmt.Sprintf("stmt_%d", ji)))
		var cites []store.IngestCitationParams
		for _, i := range srcIndices {
			src, kept := sourceByIdx[i]
			if !kept || r.FormValue(fmt.Sprintf("cite_%d_%d", ji, i)) != "on" {
				continue
			}
			loc := r.FormValue(fmt.Sprintf("loc_%d_%d", ji, i))
			if loc == "" {
				loc = srcLocatorByIdx[i]
			}
			quote := r.FormValue(fmt.Sprintf("quote_%d_%d", ji, i))
			overridden := r.FormValue(fmt.Sprintf("verify_override_%d_%d", ji, i)) == "on"
			// The check runs so a confirmable quote gets its stamp. A failure
			// earns no note: the editor already shows it live at the quote box
			// and in its blockers panel, and it lands in the page's issue
			// list — repeating it in the save flash buried the flash.
			res := qv.check(ctx, ji+1, src.URL, quote)
			// Quote is carried through the form read-only. Omitting it here
			// is what rewrote every citation's quote to "" on save.
			cites = append(cites, store.IngestCitationParams{
				SourceID:         src.ID,
				Locator:          loc,
				Quote:            quote,
				ManuallyVerified: overridden,
				// A live fetch confirmed the quote just now, or the
				// reviewer attested to it by hand just now. A known-quote
				// skip is neither, and inherits its earlier stamp.
				CheckedNow: res.Verified || overridden,
				CheckedBy:  actorName,
				Checked:    res.Receipt,
			})
		}
		if r.FormValue(fmt.Sprintf("edit_%d", ji)) == "on" {
			cites = append(cites, store.IngestCitationParams{SourceID: editorialSrc.ID})
		}
		conceptSlug, topicRefSlug := parseStatementTag(r.FormValue(fmt.Sprintf("tag_%d", ji)))
		statements = append(statements, store.IngestStatementParams{
			BodyMD: body, Language: lang,
			Key:          r.FormValue(fmt.Sprintf("key_%d", ji)),
			ConceptSlug:  conceptSlug,
			TopicRefSlug: topicRefSlug,
			Sources:      cites,
		})
	}
	return statements, notes, nil
}

// explainStatements adds the fixed explanation after official terms that
// have one (voice.Explain), in the statements this save wrote or changed. A
// statement whose text matches the stored page is left alone: a save must
// not rewrite text nobody touched, and a changed body voids its review
// stamp. The notes tell the author what was added.
func explainStatements(lang string, statements []store.IngestStatementParams, stored []store.CitedStatement) []string {
	untouched := make(map[string]bool, len(stored))
	for _, st := range stored {
		untouched[strings.TrimSpace(st.BodyMD)] = true
	}
	var notes []string
	for i := range statements {
		if untouched[statements[i].BodyMD] {
			continue
		}
		body, added := voice.Explain(lang, statements[i].BodyMD)
		statements[i].BodyMD = body
		for _, a := range added {
			notes = append(notes, fmt.Sprintf("statement %d: added the explanation %q", i+1, a))
		}
	}
	return notes
}

// saveFlash summarizes a manual save for the redirect's flash message.
func saveFlash(notes []string) string {
	if len(notes) == 0 {
		return "Saved."
	}
	return "Saved. " + strings.Join(notes, " · ")
}

func (s *srv) submitForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	autosave := isAutosave(r)
	// fail reports a problem that stopped the save entirely. Only structural
	// problems do that now (ADR-013): no jurisdiction or topic means no slot
	// to save into. Content problems save anyway and surface as issues.
	fail := func(msg string) {
		if autosave {
			s.autosaveError(w, msg)
			return
		}
		s.formError(w, r, msg)
	}
	if err := r.ParseForm(); err != nil {
		fail("Invalid form data: " + err.Error())
		return
	}

	// Resolve jurisdiction
	jSlug := r.FormValue("jurisdiction_select")
	var j store.Jurisdiction
	var err error
	if jSlug == "new" {
		cityName := strings.TrimSpace(r.FormValue("new_city_name"))
		stateName := strings.TrimSpace(r.FormValue("new_state_name"))
		if cityName == "" || stateName == "" {
			fail("City name and state name are required for a new city")
			return
		}
		state, err := s.pg.UpsertJurisdiction(ctx, store.UpsertJurisdictionParams{
			Kind: "state", Name: stateName, Slug: toSlug(stateName),
		})
		if err != nil {
			fail("Failed to create state: " + err.Error())
			return
		}
		j, err = s.pg.UpsertJurisdiction(ctx, store.UpsertJurisdictionParams{
			ParentID: &state.ID, Kind: "city", Name: cityName, Slug: toSlug(cityName),
		})
		if err != nil {
			fail("Failed to create city: " + err.Error())
			return
		}
	} else {
		j, err = s.pg.GetJurisdictionBySlug(ctx, jSlug)
		if err != nil {
			fail("Unknown jurisdiction selected")
			return
		}
	}

	topic, msg := s.resolveTopic(ctx, r)
	if msg != "" {
		fail(msg)
		return
	}

	lang, err := drafting.ResolveLanguage(r.FormValue("language"))
	if err != nil {
		fail(err.Error())
		return
	}

	// An autosave that would land in a slot whose draft this form did not
	// open must not silently overwrite that draft. A person clicking Save
	// keeps the long-standing upsert semantics; a timer does not get to.
	if autosave {
		if _, err := s.pg.AuthorFindDraft(ctx, j.ID, topic.ID, lang); err == nil {
			s.autosaveError(w, fmt.Sprintf("a draft for %s/%s already exists — open it from the dashboard instead (autosave is off)", j.Slug, topic.Slug))
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			s.autosaveError(w, "could not check the draft slot: "+err.Error())
			return
		}
	}

	statements, notes, err := s.parsePageContent(ctx, r, lang, actor(r), !autosave)
	if err != nil {
		fail(err.Error())
		return
	}
	// Only a person's save adds text. An autosave would change the stored
	// statement under an author who is still typing it.
	if !autosave {
		notes = append(notes, explainStatements(lang, statements, nil)...)
	}

	if err := s.pg.IngestPlaybook(ctx, store.IngestPlaybookParams{
		JurisdictionID:  j.ID,
		TopicID:         topic.ID,
		Language:        lang,
		Slug:            topic.Slug,
		Title:           strings.TrimSpace(r.FormValue("title")),
		IntroMD:         strings.TrimSpace(r.FormValue("intro")),
		PageKind:        r.FormValue("page_kind"),
		Statements:      statements,
		Status:          "draft",
		UpdatedBy:       actor(r),
		AllowIncomplete: true,
	}); err != nil {
		fail("Failed to save playbook: " + err.Error())
		return
	}

	id, err := s.pg.AuthorFindDraft(ctx, j.ID, topic.ID, lang)
	if err != nil {
		fail("saved, but could not find the saved draft: " + err.Error())
		return
	}
	if autosave {
		s.autosaveOK(w, r, id, notes)
		return
	}
	// Fixed "/view/{id}" path; the form-derived notes only reach the
	// query-escaped msg parameter, so the destination cannot be steered.
	http.Redirect(w, r, fmt.Sprintf("/view/%d?msg=%s", id, url.QueryEscape(saveFlash(notes))), http.StatusSeeOther) //nolint:gosec // G710: see above
}

// autosaveOK answers a successful autosave with where the draft lives and what
// the dashboard currently holds against it, so the form can show "saved · N
// issues" without another round trip.
func (s *srv) autosaveOK(w http.ResponseWriter, r *http.Request, id int64, notes []string) {
	issues, err := s.pg.AuthorPlaybookIssues(r.Context(), id)
	if err != nil {
		s.log.Error("autosave issues lookup", slog.Any("err", err))
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"id":      id,
		"editUrl": fmt.Sprintf("/edit/%d", id),
		"issues":  issuesAsJSON(issues),
		"notes":   notes,
	})
}

func (s *srv) publish(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	switch err := s.pg.AuthorPublishPlaybook(r.Context(), id, actor(r)); {
	case err == nil:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		// Publishing is the gate (ADR-013): a refusal is the workflow doing
		// its job, so it reads as a checklist, not as a server error.
		var npe *store.NotPublishableError
		if errors.As(err, &npe) {
			s.actionError(w, id, actionChoice{
				Message: fmt.Sprintf("This page is not ready to go live: %d critical issue(s) must be fixed first. The draft is saved and nothing is lost.", len(npe.Issues)),
				Items:   issueDetails(npe.Issues),
			})
			return
		}
		s.serverError(w, err)
	}
}

// placeOption is one entry in the location filter.
type placeOption struct {
	Slug  string
	Name  string
	Kind  string // country|state|city, used to indent the list
	Count int    // pages at or under this place
}

type placeList struct {
	Options []placeOption
	known   map[string]bool
}

// Opts exposes the options to the template; known is for validation only.
func (p placeList) Opts() []placeOption { return p.Options }

// kindOption is one page kind in the dashboard's kind filter, with how many
// pages of that kind exist in total.
type kindOption struct {
	Kind  string
	Count int
}

// kindOptions lists the page kinds that have pages, in a fixed order, so the
// filter never offers a kind that would empty the list.
func kindOptions(rows []store.AuthorPlaybookRow) []kindOption {
	count := map[string]int{}
	for _, r := range rows {
		count[r.PageKind]++
	}
	var out []kindOption
	for _, k := range []string{"playbook", "rules", "directory", "faq", "checklist"} {
		if count[k] > 0 {
			out = append(out, kindOption{Kind: k, Count: count[k]})
		}
	}
	return out
}

// valueCount is one option in a column filter: the value and how many pages
// carry it in total.
type valueCount struct {
	Value string
	Count int
}

// countBy lists the distinct values of key across rows, A to Z, with counts.
// Empty values are left out: a column filter offers what is there to pick.
func countBy(rows []store.AuthorPlaybookRow, key func(store.AuthorPlaybookRow) string) []valueCount {
	count := map[string]int{}
	for _, r := range rows {
		if k := key(r); k != "" {
			count[k]++
		}
	}
	out := make([]valueCount, 0, len(count))
	for k, n := range count {
		out = append(out, valueCount{Value: k, Count: n})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Value) < strings.ToLower(out[j].Value) })
	return out
}

// jurisdictionTree loads every authorable jurisdiction as parent links and
// metadata. On a store error it returns empty maps, which makes the location
// picker empty rather than the page fail.
func (s *srv) jurisdictionTree(ctx context.Context) (parentOf map[string]string, meta map[string]store.Jurisdiction) {
	parentOf, meta = map[string]string{}, map[string]store.Jurisdiction{}
	all, err := s.pg.ListAuthorableJurisdictions(ctx)
	if err != nil {
		return parentOf, meta
	}
	for _, j := range all {
		parentOf[j.Slug] = j.ParentSlug
		meta[j.Slug] = j
	}
	return parentOf, meta
}

// placeOptionsFrom counts rows into the location picker, ordered
// country → state → city. Only places with pages are offered: the
// jurisdictions table carries rows created for hierarchy repair and for
// cities seeded but never written, and a filter listing options that select
// nothing is worse than no filter.
func placeOptionsFrom(rows []store.AuthorPlaybookRow, parentOf map[string]string, meta map[string]store.Jurisdiction) placeList {
	// Count each page against its own jurisdiction and every ancestor, so a
	// state's number is the work in that state rather than the handful of pages
	// scoped to the state itself.
	count := map[string]int{}
	for _, p := range rows {
		seen := map[string]bool{}
		for slug := p.JurisdictionSlug; slug != "" && !seen[slug]; slug = parentOf[slug] {
			seen[slug] = true
			count[slug]++
		}
	}

	out := placeList{known: map[string]bool{}}
	for slug, n := range count {
		j, ok := meta[slug]
		if !ok {
			continue
		}
		out.known[slug] = true
		out.Options = append(out.Options, placeOption{Slug: slug, Name: j.Name, Kind: j.Kind, Count: n})
	}
	rank := map[string]int{"country": 0, "state": 1, "city": 2}
	sort.SliceStable(out.Options, func(i, j int) bool {
		if rank[out.Options[i].Kind] != rank[out.Options[j].Kind] {
			return rank[out.Options[i].Kind] < rank[out.Options[j].Kind]
		}
		return out.Options[i].Name < out.Options[j].Name
	})
	return out
}

// importPage is one option in the "copy sources from" picker.
type importPage struct {
	ID      int64
	Topic   string
	Sources int
}

// importGroup is the pages for one jurisdiction. The picker is grouped because
// the sources worth copying are nearly always another page for the same city:
// a Pittsburgh page needs PALawHelp and Allegheny County, not Seattle's.
type importGroup struct {
	City  string
	Pages []importPage
}

// importablePages lists pages worth copying sources from, grouped by
// jurisdiction and with the current page's own jurisdiction first.
//
// A page with no sources is left out; offering it would only waste a click.
func (s *srv) importablePages(ctx context.Context, excludeID int64, nearCity string) []importGroup {
	rows, err := s.pg.AuthorListPlaybooks(ctx)
	if err != nil {
		return nil
	}
	byCity := map[string][]importPage{}
	for _, r := range rows {
		if r.ID == excludeID || r.SourceCount == 0 {
			continue
		}
		byCity[r.JurisdictionName] = append(byCity[r.JurisdictionName],
			importPage{ID: r.ID, Topic: r.TopicSlug, Sources: r.SourceCount})
	}
	out := make([]importGroup, 0, len(byCity))
	for city, pages := range byCity {
		sort.SliceStable(pages, func(i, j int) bool { return pages[i].Topic < pages[j].Topic })
		out = append(out, importGroup{City: city, Pages: pages})
	}
	// The city being edited leads: copying from a sibling page is the common
	// case, and scrolling past every other city to reach it is the friction
	// this picker exists to remove.
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].City == nearCity) != (out[j].City == nearCity) {
			return out[i].City == nearCity
		}
		return out[i].City < out[j].City
	})
	return out
}

// sourcesJSON returns one page's sources so the form can copy them into
// another page without the reviewer retyping a URL, publisher and kind that
// already exist.
//
// Cities reuse the same handful of authorities across every topic — one state
// code, one legal aid site, one city agency — so a new page for a city that
// already has pages is mostly a re-entry exercise. Getting a URL subtly wrong
// creates a second source row for the same document, which splits the source
// checker's view of it and shows a reader two chips for one authority.
//
// Sources only. Statements are the part that differs between topics, and
// copying those is what ?from= already does when starting a page from another.
func (s *srv) sourcesJSON(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	pw, err := s.pg.AuthorGetPlaybook(r.Context(), id)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	editorial, _ := s.pg.GetEditorialSource(r.Context())

	type srcOut struct {
		URL       string `json:"url"`
		Publisher string `json:"publisher"`
		Kind      string `json:"kind"`
		Locator   string `json:"locator"`
	}
	out := []srcOut{}
	seen := map[string]bool{}
	for _, st := range pw.Statements {
		for _, c := range st.Citations {
			// The editorial source is a site-wide singleton the form adds with
			// its own checkbox, so copying it would produce a duplicate entry
			// for something that is not really a source.
			if c.SourceID == editorial.ID || seen[c.SourceURL] {
				continue
			}
			seen[c.SourceURL] = true
			out = append(out, srcOut{URL: c.SourceURL, Publisher: c.Publisher, Kind: c.SourceKind, Locator: c.Locator})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(out); err != nil {
		s.log.Error("encode sources", slog.Any("err", err))
	}
}

// checkQuoteLive answers the form's live, per-citation check: a reviewer
// leaves a quote field, the browser posts the source URL and what they typed,
// and this runs the exact same check the save path would — so a citation that
// will be refused later shows that now, while it is one field to fix instead
// of a full-page error after writing the rest of the page.
// sourceText returns the readable text of a source URL, fetched through the
// shared source cache, so an author can read the source in the form instead of
// tabbing out to a site that may fight the browser (PDFs, WAF walls). Fetching
// arbitrary URLs server-side is nothing new for this tool — /api/check-quote
// has always done it — and the portal sits behind basic auth.
func (s *srv) sourceText(w http.ResponseWriter, r *http.Request) {
	u := strings.TrimSpace(r.URL.Query().Get("url"))
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		http.Error(w, "url query parameter must be an http(s) URL", http.StatusBadRequest)
		return
	}
	qv := newQuoteVerifier(s.pg, s.sourceCache)
	rc, err := qv.fetchCached(u)
	// Fetched page text is untrusted; text/plain plus nosniff means no browser
	// will ever interpret it as HTML, which is what gosec's XSS taint warning
	// is about.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprintf(w, "Could not fetch %s: %v", u, err) //nolint:gosec // plain text + nosniff, see above
		return
	}
	// The receipt leads so a reader knows what they are looking at: a thin
	// page here is the server seeing a shell, not the statute.
	fmt.Fprintf(w, "[%s]\n\n", rc.Describe()) //nolint:gosec // plain text + nosniff, see above
	_, _ = w.Write([]byte(rc.Text))           //nolint:gosec // plain text + nosniff, see above
}

func (s *srv) checkQuoteLive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL   string `json:"url"`
		Quote string `json:"quote"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		http.Error(w, "url is required", http.StatusBadRequest)
		return
	}
	qv := newQuoteVerifier(s.pg, s.sourceCache)
	res := qv.checkQuote(r.Context(), req.URL, req.Quote)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          res.Msg == "",
		"message":     res.Msg,
		"overridable": res.Overridable,
	})
}

// unpublish takes a live page down and leaves its content as the slot's draft.
//
// The collision — a draft already waiting in the same slot — is reported to the
// reviewer rather than resolved here, because both ways of resolving it lose
// someone's work and only a person can weigh that.
func (s *srv) unpublish(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	retire := r.FormValue("retire_draft") == "1"
	switch err := s.pg.AuthorUnpublishPlaybook(r.Context(), id, retire, actor(r)); {
	case err == nil:
		http.Redirect(w, r, fmt.Sprintf("/view/%d", id), http.StatusSeeOther)
	case errors.Is(err, store.ErrDraftExists):
		// Not a dead end: show what will happen and offer to go ahead. A page
		// can only hold one draft, so the waiting one has to move aside — but
		// it is retired, not deleted, and stays readable under Replaced.
		s.actionError(w, id, actionChoice{
			Message: "This page already has a draft revision waiting, and a page can only hold one draft. " +
				"Taking this page down will move that draft to Replaced, where it keeps its statements, " +
				"citations and quotes and can still be read. Nothing is deleted.",
			ConfirmLabel: "Retire that draft and take this page down",
			ConfirmPath:  fmt.Sprintf("/unpublish/%d", id),
			ConfirmField: "retire_draft",
		})
	case errors.Is(err, store.ErrNotPublished):
		s.actionError(w, id, actionChoice{Message: "This page is not live, so there is nothing to take down."})
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		s.serverError(w, err)
	}
}

// actionChoice is a blocked action explained to the reviewer, optionally with
// the button that goes ahead anyway.
type actionChoice struct {
	Message      string
	Items        []string // itemized detail under the message (publish-gate issues)
	ConfirmLabel string   // empty when there is nothing to confirm
	ConfirmPath  string
	ConfirmField string // hidden field set to "1" when confirming
}

// actionError shows a blocked action as a page the reviewer can read and act
// on, rather than a 500 that loses which page they were working with.
func (s *srv) actionError(w http.ResponseWriter, id int64, c actionChoice) {
	w.WriteHeader(http.StatusConflict)
	s.render(w, "actionerror.html", map[string]any{"C": c, "ID": id})
}

func (s *srv) delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if err := s.pg.AuthorDeletePlaybook(r.Context(), id); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// resolveTopic reads the topic selection off the form and resolves it against
// the topic registry, returning the row or a message to show the author.
//
// Topics are a closed set: the form picks one, it never creates one. Adding a
// topic is an editorial decision made in a migration. Both form paths used to
// build the slug as citySlug + "-" + topicKey and upsert it, which fragmented
// topic hubs and cross-city links and produced /j/{city}/{city}-{topic} URLs —
// the incident cleaned up on 2026-08-01. Resolving against the registry makes
// that unrepresentable rather than merely discouraged. See ADR-005 D5.
func (s *srv) resolveTopic(ctx context.Context, r *http.Request) (store.Topic, string) {
	slug := strings.TrimSpace(r.FormValue("topic_key"))
	if slug == "" {
		return store.Topic{}, "Please select a topic"
	}
	t, err := s.pg.GetTopicBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Topic{}, fmt.Sprintf("Topic %q is not in the topic list. Pick an existing topic.", slug)
		}
		return store.Topic{}, "Could not read the topic list: " + err.Error()
	}
	return t, ""
}

// languageOption is one choice in the form's language select.
type languageOption struct{ Code, Label string }

// languageOptions lists the languages the form can save a page in, sourced
// from voice.Supported() so the dropdown can't offer a code the editorial
// lint (and drafting.ResolveLanguage) would reject.
func languageOptions() []languageOption {
	supported := voice.Supported()
	opts := make([]languageOption, 0, len(supported))
	for _, c := range supported {
		opts = append(opts, languageOption{Code: c, Label: voice.Label(c)})
	}
	return opts
}

// editFormData builds the template data map for the edit form.
func (s *srv) editFormData(ctx context.Context, pw store.PlaybookWithStatements, errMsg string) map[string]any {
	editorial, _ := s.pg.GetEditorialSource(ctx)
	pj, _ := json.Marshal(buildPreload(pw, editorial.ID))

	// The stored issues seed the editor's live blockers panel, so what blocks
	// publishing is on screen while editing, not discovered after a save.
	// Best-effort: a lookup failure costs the seed, not the editor.
	issues, err := s.pg.AuthorPlaybookIssues(ctx, pw.Playbook.ID)
	if err != nil {
		s.log.Error("load page issues for editor", slog.Any("err", err))
	}

	citySlug := pw.Jurisdiction.Slug
	topicKey := pw.Topic.Slug
	topics, _ := s.pg.ListTopicRegistry(ctx)

	data := map[string]any{
		"EditMode":              true,
		"EditID":                pw.Playbook.ID,
		"Status":                pw.Playbook.Status,
		"CityName":              pw.Jurisdiction.Name,
		"TopicSlug":             pw.Topic.Slug,
		"SelectedCitySlug":      citySlug,
		"SelectedTopicKey":      topicKey,
		"Topics":                topics,
		"SelectedPageKind":      pw.Playbook.PageKind,
		"Languages":             languageOptions(),
		"SelectedLanguage":      pw.Playbook.Language,
		"SelectedLanguageLabel": voice.Label(pw.Playbook.Language),
		"Title":                 pw.Playbook.Title,
		"Intro":                 pw.Playbook.IntroMD,
		"AuthorNotes":           pw.Playbook.AuthorNotes,
		"UpdatedBy":             pw.Playbook.UpdatedBy,
		"ConceptsJSON":          s.conceptsJSON(ctx),
		"IssuesJSON":            issuesJS(issues),
		"Error":                 errMsg,
		"ImportGroups":          s.importablePages(ctx, pw.Playbook.ID, pw.Jurisdiction.Name),
		//nolint:gosec // pj is json.Marshal output of an internal struct, not user input
		"PreloadJSON": template.JS(pj),
	}
	if pw.Playbook.Status == "draft" {
		jurisdictions, _ := s.pg.ListAuthorableJurisdictions(ctx)
		data["Jurisdictions"] = jurisdictions
	}
	return data
}

func (s *srv) showEditForm(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	pw, err := s.pg.AuthorGetPlaybook(r.Context(), id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, "form.html", s.editFormData(r.Context(), pw, ""))
}

func (s *srv) submitEditForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	existing, err := s.pg.AuthorGetPlaybook(ctx, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	autosave := isAutosave(r)
	// A live page cannot take autosaves: its saves apply straight to the
	// public site, so they run the publish gate and only a person's explicit
	// Save gets to try. The form does not autosave published pages; this is
	// the backstop for a stale tab.
	if autosave && existing.Playbook.Status == "published" {
		s.autosaveError(w, "this page is live — changes apply only when you press Save")
		return
	}

	// editErr re-renders the edit form with the message, showing what was
	// submitted rather than what is stored. Re-reading the playbook here
	// silently reverted the whole session: on a page with a dozen statements,
	// one bad field discarded every other edit the author had made.
	//
	// The stored copy is still the fallback. A request that failed to parse has
	// no usable form values, and handing back an empty form would be a second
	// way to lose the same work.
	editErr := func(msg string) {
		if autosave {
			s.autosaveError(w, msg)
			return
		}
		pw := existing
		if v := r.FormValue("title"); v != "" {
			pw.Playbook.Title = v
		}
		if v := r.FormValue("intro"); v != "" {
			pw.Playbook.IntroMD = v
		}
		data := s.editFormData(context.Background(), pw, msg)
		if submitted := preloadFromForm(r); len(submitted.Stmts) > 0 || len(submitted.Sources) > 0 {
			pj, _ := json.Marshal(submitted)
			//nolint:gosec // pj is json.Marshal output of an internal struct, not user input
			data["PreloadJSON"] = template.JS(pj)
			if existing.Playbook.Status == "draft" {
				data["SelectedCitySlug"] = r.FormValue("jurisdiction_select")
				data["SelectedTopicKey"] = r.FormValue("topic_key")
				data["NewCityName"] = r.FormValue("new_city_name")
				data["NewStateName"] = r.FormValue("new_state_name")
			}
			data["SelectedPageKind"] = r.FormValue("page_kind")
			if existing.Playbook.Status == "draft" {
				data["SelectedLanguage"] = r.FormValue("language")
			}
		}
		s.render(w, "form.html", data)
	}

	if err := r.ParseForm(); err != nil {
		editErr("Invalid form data: " + err.Error())
		return
	}

	// Resolve jurisdiction and topic — editable for drafts, locked for
	// published. A draft whose selection cannot be resolved keeps its stored
	// identity rather than losing the save (ADR-013): the note says what
	// happened, and the statements the author actually wrote are captured.
	jurisdictionID := existing.Playbook.JurisdictionID
	topicID := existing.Playbook.TopicID
	lang := existing.Playbook.Language
	slug := existing.Playbook.Slug
	var notes []string
	if existing.Playbook.Status == "draft" {
		jSlug := r.FormValue("jurisdiction_select")
		if jSlug == "new" {
			cityName := strings.TrimSpace(r.FormValue("new_city_name"))
			stateName := strings.TrimSpace(r.FormValue("new_state_name"))
			if cityName == "" || stateName == "" {
				notes = append(notes, "a new city needs both a city and a state name — the page kept its current location")
			} else {
				state, err := s.pg.UpsertJurisdiction(ctx, store.UpsertJurisdictionParams{
					Kind: "state", Name: stateName, Slug: toSlug(stateName),
				})
				if err != nil {
					editErr("Failed to create state: " + err.Error())
					return
				}
				j, err := s.pg.UpsertJurisdiction(ctx, store.UpsertJurisdictionParams{
					ParentID: &state.ID, Kind: "city", Name: cityName, Slug: toSlug(cityName),
				})
				if err != nil {
					editErr("Failed to create city: " + err.Error())
					return
				}
				jurisdictionID = j.ID
			}
		} else if jSlug != "" {
			j, err := s.pg.GetJurisdictionBySlug(ctx, jSlug)
			if err != nil {
				notes = append(notes, fmt.Sprintf("unknown location %q — the page kept its current location", jSlug))
			} else {
				jurisdictionID = j.ID
			}
		}
		if topic, msg := s.resolveTopic(ctx, r); msg != "" {
			notes = append(notes, msg+" — the page kept its current topic")
		} else {
			topicID = topic.ID
			slug = topic.Slug
		}
		if l, err := drafting.ResolveLanguage(r.FormValue("language")); err != nil {
			notes = append(notes, err.Error()+" — the page kept its current language")
		} else {
			lang = l
		}
	}

	statements, contentNotes, err := s.parsePageContent(ctx, r, lang, actor(r), !autosave)
	if err != nil {
		editErr(err.Error())
		return
	}
	notes = append(notes, contentNotes...)
	if !autosave {
		notes = append(notes, explainStatements(lang, statements, existing.Statements)...)
	}

	if err := s.pg.AuthorUpdatePlaybook(ctx, store.AuthorUpdatePlaybookParams{
		ID:             id,
		JurisdictionID: jurisdictionID,
		TopicID:        topicID,
		Language:       lang,
		Slug:           slug,
		Title:          strings.TrimSpace(r.FormValue("title")),
		IntroMD:        strings.TrimSpace(r.FormValue("intro")),
		PageKind:       r.FormValue("page_kind"),
		AuthorNotes:    strings.TrimSpace(r.FormValue("author_notes")),
		UpdatedBy:      actor(r),
		Statements:     statements,
	}); err != nil {
		var npe *store.NotPublishableError
		if errors.As(err, &npe) {
			// Only a live page's save runs the gate; the refusal names every
			// issue so one round trip shows the whole list.
			editErr("This page is live, so a save may not add a problem it did not have. Nothing was changed. New: " +
				strings.Join(issueDetails(npe.Issues), "; "))
			return
		}
		editErr("Failed to save playbook: " + err.Error())
		return
	}

	if autosave {
		s.autosaveOK(w, r, id, notes)
		return
	}
	// Fixed "/view/{id}" path; the form-derived notes only reach the
	// query-escaped msg parameter, so the destination cannot be steered.
	http.Redirect(w, r, fmt.Sprintf("/view/%d?msg=%s", id, url.QueryEscape(saveFlash(notes))), http.StatusSeeOther) //nolint:gosec // G710: see above
}

// ---- helpers ----------------------------------------------------------------

func (s *srv) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		s.log.Error("render template", slog.String("tmpl", name), slog.Any("err", err))
	}
}

func (s *srv) serverError(w http.ResponseWriter, err error) {
	s.log.Error("server error", slog.Any("err", err))
	http.Error(w, "Internal server error", http.StatusInternalServerError)
}

// quoteVerifier checks pasted quotes against the source they claim to come
// from.
//
// The drafting tools verify a quote when the agent writes it. A reviewer typing
// one into the form had no such check, and until the publish guard landed there
// was nothing downstream either: a hand-added citation reached renters carrying
// whatever text someone typed. This closes that path without making the form
// slower to use than it has to be.
// quoteLookup is the one thing the verifier needs from the database, kept
// narrow so the check can be tested without a Postgres.
type quoteLookup interface {
	CitationQuoteExists(ctx context.Context, url, quote string) (bool, error)
}

type quoteVerifier struct {
	quotes quoteLookup
	fetch  func(string) (drafting.Receipt, error)
	cache  *sourceFetchCache // shared across requests; nil disables caching (tests)
}

func newQuoteVerifier(pg quoteLookup, cache *sourceFetchCache) *quoteVerifier {
	return &quoteVerifier{quotes: pg, fetch: drafting.FetchExtract, cache: cache}
}

// errNoFetch is what an autosave's verifier answers instead of fetching.
var errNoFetch = errors.New("autosave does not fetch sources")

// knownQuoteVerifier checks quotes against stored confirmations only, never
// the live source. Autosave runs once a minute; letting it fetch would hit a
// slow or blocked source sixty times an hour, and caching the refusal would
// poison the shared cache a real save reads. No cache, no fetch: an unknown
// quote simply stays unverified until a manual save or blur-check confirms it.
func knownQuoteVerifier(pg quoteLookup) *quoteVerifier {
	return &quoteVerifier{quotes: pg, fetch: func(string) (drafting.Receipt, error) { return drafting.Receipt{}, errNoFetch }}
}

// quoteCheckResult is check's verdict: Msg is a reviewer-facing message when
// the quote could not be confirmed ("" when it could), and Overridable says
// whether that failure was the source being unreachable — blocked outright,
// e.g. a WAF 403 — rather than a confirmed mismatch. Only an unreachable
// source can be overridden by a reviewer who read it by hand; a mismatch
// means the text was read and it is simply wrong, which no override may pass.
type quoteCheckResult struct {
	Msg         string
	Overridable bool
	// Verified says this call fetched the live source and found the quote in
	// it. False on the known-quote skip: that pass rests on a verification
	// recorded earlier, so the citation's checked_at must inherit that older
	// stamp rather than claim one from a fetch that never happened.
	Verified bool
	// Receipt is how the confirmation was made when Verified is set: the
	// fetch tier and extractor, the text hash, and the passage the quote sat
	// in. Stored with the citation so a later check can compare against it.
	Receipt store.CheckReceipt
}

// check returns a reviewer-facing message when the quote cannot be confirmed,
// and a zero result when it can. It is checkQuote with the statement number
// woven into the message so a save error names the row that failed.
func (qv *quoteVerifier) check(ctx context.Context, stmtNo int, url, quote string) quoteCheckResult {
	res := qv.checkQuote(ctx, url, quote)
	if res.Msg != "" {
		res.Msg = fmt.Sprintf("Statement %d: %s", stmtNo, res.Msg)
	}
	return res
}

// checkQuote is check without a statement number, for callers that have no
// statement to name — the live per-citation check the form fires on blur.
//
// An unchanged quote is skipped: it is already stored, so it was verified when
// it was written. That keeps a save fast, and keeps a source that has since
// gone unreachable from blocking edits to text that does not depend on it.
func (qv *quoteVerifier) checkQuote(ctx context.Context, url, quote string) quoteCheckResult {
	quote = strings.TrimSpace(quote)
	if quote == "" {
		return quoteCheckResult{} // absence is caught at publish, not here: a draft may be part-finished
	}
	if known, err := qv.quotes.CitationQuoteExists(ctx, url, quote); err == nil && known {
		return quoteCheckResult{}
	}
	rc, err := qv.fetchCached(url)
	if err != nil {
		return quoteCheckResult{Overridable: true, Msg: fmt.Sprintf(
			"could not open %s to check the quote (%v). "+
				"The citation saves either way but stays unverified, which blocks publishing — "+
				"check \"I verified this quote myself\" to attest to it.", url, err)}
	}
	if drafting.QuoteAppearsIn(rc.Text, quote) {
		return quoteCheckResult{Verified: true, Receipt: store.CheckReceipt{
			Via: rc.Tier, Extractor: rc.Extractor, Hash: rc.Hash, Context: drafting.Context(rc.Text, quote),
		}}
	}
	if !rc.Readable() {
		// The page answered, but with a script shell or a bot-check
		// interstitial. A quote missing from that is not a mismatch; it is a
		// source this server cannot read, which a person can.
		return quoteCheckResult{Overridable: true, Msg: fmt.Sprintf(
			"%s answered, but with only %d characters of text (%s) — a script-only page or a bot check, which this server cannot read. "+
				"The citation saves either way but stays unverified, which blocks publishing — "+
				"open the source yourself and check \"I verified this quote myself\" to attest to it.", url, rc.Chars, rc.Describe())}
	}
	return quoteCheckResult{Msg: fmt.Sprintf("that quote does not appear in %s (%s). "+
		"Copy the wording from the source exactly, without editing it. "+
		"It saves either way but cannot be published until it matches.", url, rc.Describe())}
}

// fetchCached routes a fetch through the shared source cache when one is set,
// so the live check fired on every blur and the check repeated at save don't
// each pay a slow or blocked source's fetch cost on their own.
func (qv *quoteVerifier) fetchCached(url string) (drafting.Receipt, error) {
	if qv.cache == nil {
		return qv.fetch(url)
	}
	if rc, err, ok := qv.cache.get(url); ok {
		return rc, err
	}
	rc, err := qv.fetch(url)
	qv.cache.put(url, rc, err)
	return rc, err
}

// sourceFetchCache remembers a source fetch's outcome for a short time so
// repeated checks of the same URL — several citations to one source, or a
// live check followed moments later by save — don't each re-fetch it. A
// blocked source's fetch alone can cost tens of seconds (direct timeout plus
// the headless-render fallback), so without this a page citing one such
// source several times would pay that cost once per citation instead of once.
type sourceFetchCache struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]cacheEntry
}

type cacheEntry struct {
	rc  drafting.Receipt
	err error
	at  time.Time
}

func newSourceFetchCache(ttl time.Duration) *sourceFetchCache {
	return &sourceFetchCache{ttl: ttl, m: map[string]cacheEntry{}}
}

func (c *sourceFetchCache) get(url string) (rc drafting.Receipt, err error, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, found := c.m[url]
	if !found || time.Since(e.at) > c.ttl {
		return drafting.Receipt{}, nil, false
	}
	return e.rc, e.err, true
}

func (c *sourceFetchCache) put(url string, rc drafting.Receipt, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[url] = cacheEntry{rc: rc, err: err, at: time.Now()}
}

// formError re-renders the new-playbook form with a validation message, handing
// back everything that was submitted.
//
// Both selects have to be repopulated: without Topics the author lands on a
// form whose topic dropdown is empty and cannot resubmit at all. The statements
// and sources come from the POST, not the database — there is no stored copy of
// a page that has never saved.
func (s *srv) formError(w http.ResponseWriter, r *http.Request, msg string) {
	ctx := context.Background()
	jurisdictions, _ := s.pg.ListAuthorableJurisdictions(ctx)
	topics, _ := s.pg.ListTopicRegistry(ctx)
	pj, _ := json.Marshal(preloadFromForm(r))
	s.render(w, "form.html", map[string]any{
		"Jurisdictions": jurisdictions,
		"Topics":        topics,
		// Without ConceptsJSON the script gets TAGS = null and dies before it
		// can re-render the preserved statements — the exact loss this
		// re-render exists to prevent.
		"ConceptsJSON":     s.conceptsJSON(ctx),
		"IssuesJSON":       template.JS("[]"),
		"SelectedCitySlug": r.FormValue("jurisdiction_select"),
		"SelectedTopicKey": r.FormValue("topic_key"),
		"SelectedPageKind": r.FormValue("page_kind"),
		"Languages":        languageOptions(),
		"SelectedLanguage": r.FormValue("language"),
		"NewCityName":      r.FormValue("new_city_name"),
		"NewStateName":     r.FormValue("new_state_name"),
		"Title":            r.FormValue("title"),
		"Intro":            r.FormValue("intro"),
		"Error":            msg,
		//nolint:gosec // pj is json.Marshal output of an internal struct, not user input
		"PreloadJSON": template.JS(pj),
	})
}

// ---- preload ----------------------------------------------------------------

type preloadData struct {
	Sources []preloadSrc  `json:"sources"`
	Stmts   []preloadStmt `json:"stmts"`
}

type preloadSrc struct {
	ID        int    `json:"id"`
	URL       string `json:"url"`
	Publisher string `json:"publisher"`
	Kind      string `json:"kind"`
	Locator   string `json:"locator"`
}

type preloadStmt struct {
	ID int `json:"id"`
	// Key is the statement's durable identity (ADR-014 D1). It rides along
	// as a hidden field so an edited body keeps its key; a card added on the
	// form has none and the save mints one.
	Key       string `json:"key"`
	Body      string `json:"body"`
	Editorial bool   `json:"editorial"`
	// Notes are the pending reviewer notes on this claim and Reviewed the
	// current stamp line (ADR-018), both read-only in the editor: the queue
	// decides notes, and editing the body voids the stamp on its own.
	Notes    []string          `json:"notes"`
	Reviewed string            `json:"reviewed"`
	Tag      string            `json:"tag"`      // "c:{concept}" | "t:{topic}" | "" (ADR-011)
	Cites    []int             `json:"cites"`    // indices into sources slice
	Locators map[string]string `json:"locators"` // "srcIdx" -> locator override
	// Quotes carries the verbatim source text backing each citation, keyed the
	// same way as Locators. The form never captured it, so every save rewrote
	// citations.quote to "" — a human review pass silently destroyed the
	// evidence the drafting agent had verified. It round-trips read-only.
	Quotes map[string]string `json:"quotes"`
	// Verified marks a citation, keyed the same way as Quotes, whose quote a
	// reviewer attested to by hand because the automated fetch could not reach
	// the source at all. Round-trips so a manual override survives a
	// validation-error re-render and an edit of an already-saved draft.
	Verified map[string]bool `json:"verified"`
	// Checked marks a citation whose quote carries a confirmation stamp
	// (checked_at, or a pre-stamp manual attestation). A stored quote is no
	// longer necessarily verified (ADR-013) — a draft may hold text nobody
	// confirmed — so the form must be told which quotes were, rather than
	// assume storage implies verification. Only buildPreload fills this;
	// a form re-render makes no claim and lets the blur check speak.
	Checked map[string]bool `json:"checked"`
}

// preloadFromForm rebuilds the preload structure from a submitted form rather
// than from the database.
//
// A validation error used to re-render from stored state, which threw away
// every statement and source the author had in the browser — on a page with a
// dozen statements, one missing citation cost the whole session. The form's own
// ids are arbitrary (the JS hands them out as cards are added and removed), so
// they are renumbered to the sequential positions the re-rendered form expects.
//
// Empty statements are deliberately kept: an empty body is often exactly what
// the author has to come back and fill in.
func preloadFromForm(r *http.Request) preloadData {
	srcIDs := parseIndices(r.FormValue("active_sources"))
	position := make(map[int]int, len(srcIDs))
	out := preloadData{Sources: make([]preloadSrc, 0, len(srcIDs))}

	for i, id := range srcIDs {
		position[id] = i
		out.Sources = append(out.Sources, preloadSrc{
			ID:        i,
			URL:       strings.TrimSpace(r.FormValue(fmt.Sprintf("src_url_%d", id))),
			Publisher: strings.TrimSpace(r.FormValue(fmt.Sprintf("src_pub_%d", id))),
			Kind:      r.FormValue(fmt.Sprintf("src_kind_%d", id)),
			Locator:   r.FormValue(fmt.Sprintf("src_loc_%d", id)),
		})
	}

	stmtIDs := parseIndices(r.FormValue("active_stmts"))
	out.Stmts = make([]preloadStmt, 0, len(stmtIDs))
	for i, id := range stmtIDs {
		ps := preloadStmt{
			ID:        i,
			Key:       r.FormValue(fmt.Sprintf("key_%d", id)),
			Body:      r.FormValue(fmt.Sprintf("stmt_%d", id)),
			Editorial: r.FormValue(fmt.Sprintf("edit_%d", id)) == "on",
			Tag:       strings.TrimSpace(r.FormValue(fmt.Sprintf("tag_%d", id))),
			Locators:  map[string]string{},
			Quotes:    map[string]string{},
			Verified:  map[string]bool{},
			Checked:   map[string]bool{},
		}
		for _, srcID := range srcIDs {
			if r.FormValue(fmt.Sprintf("cite_%d_%d", id, srcID)) == "on" {
				ps.Cites = append(ps.Cites, position[srcID])
			}
			if loc := r.FormValue(fmt.Sprintf("loc_%d_%d", id, srcID)); loc != "" {
				ps.Locators[strconv.Itoa(position[srcID])] = loc
			}
			if q := r.FormValue(fmt.Sprintf("quote_%d_%d", id, srcID)); q != "" {
				ps.Quotes[strconv.Itoa(position[srcID])] = q
			}
			if r.FormValue(fmt.Sprintf("verify_override_%d_%d", id, srcID)) == "on" {
				ps.Verified[strconv.Itoa(position[srcID])] = true
			}
		}
		out.Stmts = append(out.Stmts, ps)
	}
	return out
}

// buildPreload converts a stored playbook into the JS-ready preload structure
// so the authoring form can render it as a starting point for a new playbook.
func buildPreload(pw store.PlaybookWithStatements, editorialSourceID int64) preloadData {
	type meta struct {
		idx       int
		url       string
		publisher string
		kind      string
	}
	srcByID := map[int64]meta{}
	var srcOrder []int64

	for _, stmt := range pw.Statements {
		for _, c := range stmt.Citations {
			if c.SourceID == editorialSourceID {
				continue
			}
			if _, ok := srcByID[c.SourceID]; !ok {
				srcByID[c.SourceID] = meta{
					idx:       len(srcOrder),
					url:       c.SourceURL,
					publisher: c.Publisher,
					kind:      c.SourceKind,
				}
				srcOrder = append(srcOrder, c.SourceID)
			}
		}
	}

	sources := make([]preloadSrc, 0, len(srcOrder))
	for i, id := range srcOrder {
		m := srcByID[id]
		sources = append(sources, preloadSrc{ID: i, URL: m.url, Publisher: m.publisher, Kind: m.kind})
	}

	stmts := make([]preloadStmt, 0, len(pw.Statements))
	for i, stmt := range pw.Statements {
		tag := ""
		switch {
		case stmt.ConceptSlug != "":
			tag = "c:" + stmt.ConceptSlug
		case stmt.TopicRefSlug != "":
			tag = "t:" + stmt.TopicRefSlug
		}
		ps := preloadStmt{ID: i, Key: stmt.Key, Body: stmt.BodyMD, Tag: tag, Locators: map[string]string{}, Quotes: map[string]string{}, Verified: map[string]bool{}, Checked: map[string]bool{}}
		for _, n := range stmt.Notes {
			ps.Notes = append(ps.Notes, n.Note)
		}
		if stmt.ReviewedAt != nil {
			ps.Reviewed = "Reviewed " + stmt.ReviewedAt.Format("2006-01-02")
			if stmt.ReviewedBy != "" {
				ps.Reviewed += " by " + stmt.ReviewedBy
			}
		}
		for _, c := range stmt.Citations {
			if c.SourceID == editorialSourceID {
				ps.Editorial = true
			} else if m, ok := srcByID[c.SourceID]; ok {
				ps.Cites = append(ps.Cites, m.idx)
				if c.Locator != "" {
					ps.Locators[strconv.Itoa(m.idx)] = c.Locator
				}
				if c.Quote != "" {
					ps.Quotes[strconv.Itoa(m.idx)] = c.Quote
				}
				if c.ManuallyVerified {
					ps.Verified[strconv.Itoa(m.idx)] = true
				}
				if c.CheckedAt != nil || c.ManuallyVerified {
					ps.Checked[strconv.Itoa(m.idx)] = true
				}
			}
		}
		stmts = append(stmts, ps)
	}

	return preloadData{Sources: sources, Stmts: stmts}
}

func parseIndices(s string) []int {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if n, err := strconv.Atoi(p); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// toSlug converts a human-readable name to a lowercase hyphenated slug.
func toSlug(s string) string {
	s = strings.ToLower(s)
	var sb strings.Builder
	prev := rune('-')
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
			prev = r
		} else if r != '\'' && r != '’' && prev != '-' {
			sb.WriteRune('-')
			prev = '-'
		}
	}
	return strings.Trim(sb.String(), "-")
}
