package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/nazanindev/defensiverenting/internal/content"
	"github.com/nazanindev/defensiverenting/internal/store"
	"github.com/nazanindev/defensiverenting/internal/voice"
	tmpl "github.com/nazanindev/defensiverenting/web/templates"
)

type browseStore interface {
	ListPublishedCityJurisdictions(ctx context.Context) ([]store.Jurisdiction, error)
	ListPublishedStateJurisdictions(ctx context.Context) ([]store.Jurisdiction, error)
	ListPublishedHubJurisdictions(ctx context.Context) ([]store.Jurisdiction, error)
	ListPublishedChildCities(ctx context.Context, parentID int64) ([]store.Jurisdiction, error)
	GetJurisdictionBySlug(ctx context.Context, slug string) (store.Jurisdiction, error)
	GetNearestTopicJurisdiction(ctx context.Context, jurisdictionID, topicID int64, lang string) (store.Jurisdiction, error)
	ListTopicsByJurisdiction(ctx context.Context, id int64, lang string) ([]store.Topic, error)
	ListNearestTopicGuides(ctx context.Context, id int64, lang string) ([]store.TopicGuide, error)
	GetPlaybook(ctx context.Context, jurisdictionSlug, topicSlug, language string) (store.PlaybookWithStatements, error)
	GetTopicBySlug(ctx context.Context, slug string) (store.Topic, error)
	ListPublishedTopics(ctx context.Context, language string) ([]store.Topic, error)
	ListJurisdictionsByTopic(ctx context.Context, topicID int64, language string) ([]store.Jurisdiction, error)
	ResolveJurisdictionAlias(ctx context.Context, alias string) (store.Jurisdiction, error)
	ResolveTopicAlias(ctx context.Context, alias string) (store.Topic, error)
	ConceptHubTopics(ctx context.Context, language string) (map[string]string, error)
	ListTerms(ctx context.Context, language string) ([]store.Term, error)
	GetConceptPage(ctx context.Context, slug, language string) (store.ConceptPageData, error)
	HiddenStatements(ctx context.Context, ids []int64) (map[int64]string, error)
	RulesAnswers(ctx context.Context, jurisdictionID int64, rulesTopicSlug, language string, drafts bool) ([]store.RulesAnswer, error)
}

// The authoring team, surfaced in the byline and as editor in JSON-LD.
// Both review guides; the split between them is everything before a guide
// exists (Nazanin builds and runs the pipeline) and both bios live on the
// team page at AuthorsPath. PublisherName is deliberately a first name only.
// ReviewerPath is the reviewer's old bio URL, kept as a permanent redirect
// because it is linked from published JSON-LD and old sitemaps.
const (
	PublisherName = "Nazanin"
	ReviewerName  = "Cameron Monteith"
	AuthorsPath   = "/authors"
	ReviewerPath  = "/authors/cameron-monteith"
)

// reviewerDisplay maps an updated_by stamp (a portal login, see cmd/authoring)
// to the public "Published by" name. The byline follows the last save on
// purpose: an edit to a live page moves the credit to whoever made it, not
// whoever published first. Nazanin appears first-name-only by request. Every
// other stamp — Cameron's login, the legacy shared credential, or the empty
// stamp on pages untouched since per-person logins — shows the site's
// historical reviewer claim, which is what those pages said all along.
func reviewerDisplay(stamp string) string {
	if stamp == PublisherName {
		return PublisherName
	}
	return ReviewerName
}

// Browse wires the browse routes onto a chi.Router.
//
// URLs are hierarchical (ADR-005 D2): /j/{state}/{city}/{topic}. Two segments
// are ambiguous in shape between a state playbook (/j/texas/security-deposits)
// and a city hub (/j/texas/austin), so segment two is classified with one
// indexed lookup. That cost buys collision-free city slugs: Portland OR and
// Portland ME are distinct without either carrying a state suffix.
//
// The flat routes this replaces are not aliased. A flat URL redirects because
// the handler can read the parent off the jurisdiction row, so moving 19 live
// URLs under their states needed no migration data at all — only the topic
// renames do.
//
// Language (ADR-007 D1/D2): every /j/* and /t/* pattern above is registered
// once per voice.Supported() language, bare for English and under a literal
// "/es" (etc.) prefix otherwise — not a {lang} wildcard, so a typo'd or
// unsupported code 404s instead of silently resolving. Everything else
// (/, /search, /locations, the static pages) stays English-only: ADR-007 D2
// explains why that is the right scope, not a shortcut.
func Browse(r chi.Router, db browseStore, logger *slog.Logger) {
	places := &placeCache{db: db, logger: logger}
	tmpl.PlaceList = places.get
	r.Get("/", index(db, logger))
	r.Get("/locations", locations(db, logger))
	r.Get("/go", goPlace(db, logger))
	// The reference layer (ADR-012): English-only like the rest of the site
	// chrome (ADR-007 D2); Spanish pages assemble themselves the same way
	// once Spanish statements carry tags.
	r.Get("/terms", termsIndex(db, logger))
	r.Get("/c/{concept}", conceptPage(db, logger))
	r.Get("/api/coverage", coverage(db, logger))
	r.Get(AuthorsPath, authors)
	r.Get(ReviewerPath, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, AuthorsPath, http.StatusMovedPermanently)
	})

	for _, lang := range voice.Supported() {
		prefix := store.LangPrefix(lang)
		r.Get(prefix+"/j/{a}", oneSegment(db, logger, lang))
		r.Get(prefix+"/j/{a}/{b}", twoSegment(db, logger, lang))
		r.Get(prefix+"/j/{a}/{b}/{c}", cityPlaybook(db, logger, lang))
		r.Get(prefix+"/t/{topic}", topicHub(db, logger, lang))
	}
}

// oneSegment serves /j/{a} (or /es/j/{a}, ...): a state or country hub. A city
// here is a flat URL from before the hierarchy and redirects to its full
// address, in the same language.
func oneSegment(db browseStore, logger *slog.Logger, lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := chi.URLParam(r, "a")
		j, err := db.GetJurisdictionBySlug(r.Context(), slug)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				if moved, aerr := db.ResolveJurisdictionAlias(r.Context(), slug); aerr == nil {
					// Not an open redirect: the destination is built by PathIn()
					// from a slug the database returned and the language this
					// route was registered under. The request supplies only the
					// lookup key, never the target.
					http.Redirect(w, r, moved.PathIn(lang), http.StatusMovedPermanently) // #nosec G710
					return
				}
				render(w, r, http.StatusNotFound, tmpl.NotFoundPage{UncoveredPlace: true, Language: lang})
				return
			}
			logger.ErrorContext(r.Context(), "get jurisdiction", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if j.Kind == "city" && j.ParentSlug != "" {
			// Not an open redirect: j came from the database.
			http.Redirect(w, r, j.PathIn(lang), http.StatusMovedPermanently) // #nosec G710
			return
		}
		renderJurisdiction(w, r, db, logger, j, lang)
	}
}

// twoSegment serves /j/{a}/{b} (or /es/j/{a}/{b}, ...), which is either a
// state playbook or a city hub, or the flat pre-hierarchy form of a city
// playbook.
func twoSegment(db browseStore, logger *slog.Logger, lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, b := chi.URLParam(r, "a"), chi.URLParam(r, "b")

		parent, err := db.GetJurisdictionBySlug(r.Context(), a)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				logger.ErrorContext(r.Context(), "get jurisdiction", slog.Any("err", err))
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			if moved, aerr := db.ResolveJurisdictionAlias(r.Context(), a); aerr == nil {
				// Not an open redirect: both halves of the target are
				// database-resolved, moved from the alias table and the topic
				// from canonicalTopic.
				http.Redirect(w, r, moved.TopicPathIn(lang, canonicalTopic(r.Context(), db, b)), http.StatusMovedPermanently) // #nosec G710
				return
			}
			render(w, r, http.StatusNotFound, tmpl.NotFoundPage{UncoveredPlace: true, Language: lang})
			return
		}

		// /j/{city}/{topic}: the flat form. Redirect to the full address,
		// canonicalising the topic on the way so one hop is always enough.
		if parent.Kind == "city" {
			if target := parent.TopicPathIn(lang, canonicalTopic(r.Context(), db, b)); target != r.URL.Path {
				// Not an open redirect: parent and the canonical topic are both
				// database-resolved.
				http.Redirect(w, r, target, http.StatusMovedPermanently) // #nosec G710
				return
			}
			// Already canonical. A city with no parent addresses itself flatly,
			// so redirecting would send this URL to itself forever.
			servePlaybook(w, r, db, logger, parent, b, lang)
			return
		}

		// /j/{state}/{city}: a city hub.
		if child, cerr := db.GetJurisdictionBySlug(r.Context(), b); cerr == nil && child.Kind == "city" {
			if child.ParentSlug != parent.Slug {
				// Right city, wrong state in the URL. Not an open redirect:
				// child came from the database.
				http.Redirect(w, r, child.PathIn(lang), http.StatusMovedPermanently) // #nosec G710
				return
			}
			renderJurisdiction(w, r, db, logger, child, lang)
			return
		}

		// /j/{state}/{topic}: a state playbook. When b is not in the topic
		// registry and is not a retired topic slug either, the reader more
		// likely asked for a place under this state that we have not covered;
		// tell them that rather than "no such topic".
		if _, terr := db.GetTopicBySlug(r.Context(), b); errors.Is(terr, store.ErrNotFound) {
			if _, aerr := db.ResolveTopicAlias(r.Context(), b); aerr != nil {
				render(w, r, http.StatusNotFound, tmpl.NotFoundPage{UncoveredPlace: true, Parent: parent, Language: lang})
				return
			}
		}
		servePlaybook(w, r, db, logger, parent, b, lang)
	}
}

// cityPlaybook serves /j/{state}/{city}/{topic} (or /es/j/{state}/{city}/{topic}, ...).
func cityPlaybook(db browseStore, logger *slog.Logger, lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		stateSlug, citySlug, topicSlug := chi.URLParam(r, "a"), chi.URLParam(r, "b"), chi.URLParam(r, "c")

		city, err := db.GetJurisdictionBySlug(r.Context(), citySlug)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				logger.ErrorContext(r.Context(), "get jurisdiction", slog.Any("err", err))
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			if moved, aerr := db.ResolveJurisdictionAlias(r.Context(), citySlug); aerr == nil {
				// Not an open redirect: alias target and canonical topic both
				// come from the database.
				http.Redirect(w, r, moved.TopicPathIn(lang, canonicalTopic(r.Context(), db, topicSlug)), http.StatusMovedPermanently) // #nosec G710
				return
			}
			// An unknown city under a known state is an uncovered place; the
			// state hub is the best page we can offer for it.
			page := tmpl.NotFoundPage{UncoveredPlace: true, Language: lang}
			if st, serr := db.GetJurisdictionBySlug(r.Context(), stateSlug); serr == nil {
				page.Parent = st
			}
			render(w, r, http.StatusNotFound, page)
			return
		}
		if city.ParentSlug != stateSlug {
			if target := city.TopicPathIn(lang, canonicalTopic(r.Context(), db, topicSlug)); target != r.URL.Path {
				// Not an open redirect: city and the canonical topic are both
				// database-resolved.
				http.Redirect(w, r, target, http.StatusMovedPermanently) // #nosec G710
				return
			}
			render(w, r, http.StatusNotFound, tmpl.NotFoundPage{Language: lang})
			return
		}
		servePlaybook(w, r, db, logger, city, topicSlug, lang)
	}
}

// canonicalTopic maps a retired topic slug to the live one, so a redirect built
// from it lands on a real page instead of bouncing again.
func canonicalTopic(ctx context.Context, db browseStore, slug string) string {
	if _, err := db.GetTopicBySlug(ctx, slug); err == nil {
		return slug
	}
	if moved, err := db.ResolveTopicAlias(ctx, slug); err == nil {
		return moved.Slug
	}
	return slug
}

// homeTerms is how many legal terms the homepage shows.
const homeTerms = 8

func index(db browseStore, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		jurisdictions, err := db.ListPublishedCityJurisdictions(r.Context())
		if err != nil {
			logger.ErrorContext(r.Context(), "list jurisdictions", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		topics, err := db.ListPublishedTopics(r.Context(), "en")
		if err != nil {
			logger.ErrorContext(r.Context(), "list published topics", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		// The reference section lists terms the national pages define
		// (ADR-012 D3), capped at homeTerms so the homepage stays a fixed
		// size as the reference layer grows; /terms has the rest. The ones
		// shown are those the most places give their own answer for. A
		// lookup failure degrades the section away rather than 500ing the
		// homepage.
		var terms []store.Term
		termCount := 0
		if all, terr := db.ListTerms(r.Context(), "en"); terr == nil {
			termCount = len(all)
			for _, t := range all {
				if t.HasNational {
					terms = append(terms, t)
				}
			}
			sort.SliceStable(terms, func(i, j int) bool { return terms[i].Localized > terms[j].Localized })
			if len(terms) > homeTerms {
				terms = terms[:homeTerms]
			}
			sort.SliceStable(terms, func(i, j int) bool { return terms[i].Name < terms[j].Name })
		} else {
			logger.ErrorContext(r.Context(), "list terms", slog.Any("err", terr))
		}
		// States with statewide guides of their own become selectable scope
		// choices. Best-effort like the terms lookup: losing them costs the
		// statewide options, not the homepage.
		groups := tmpl.GroupByState(jurisdictions)
		if states, serr := db.ListPublishedStateJurisdictions(r.Context()); serr == nil {
			groups = tmpl.MarkStatewide(groups, states)
		} else {
			logger.ErrorContext(r.Context(), "list state jurisdictions", slog.Any("err", serr))
		}
		var stateSlugs []string
		for _, g := range groups {
			if g.Selectable {
				stateSlugs = append(stateSlugs, g.Slug)
			}
		}
		render(w, r, http.StatusOK, tmpl.IndexPage{
			LocationGroups: groups,
			CityCount:      len(jurisdictions),
			StateSlugs:     stateSlugs,
			Topics:         topics,
			Terms:          terms,
			TermCount:      termCount,
			StructuredData: siteSchema(),
		})
	}
}

// termsIndex serves /terms: every concept the published corpus carries, with
// its blurb — the crawlable index of the reference layer (ADR-012 D2), as
// /locations is for places.
func termsIndex(db browseStore, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		terms, err := db.ListTerms(r.Context(), "en")
		if err != nil {
			logger.ErrorContext(r.Context(), "list terms", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		render(w, r, http.StatusOK, tmpl.TermsPage{Terms: terms})
	}
}

// conceptPage serves /c/{slug}: the definition of one legal term and every
// covered jurisdiction's own answer, assembled entirely from published,
// verified statements (ADR-012 D1).
func conceptPage(db browseStore, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := chi.URLParam(r, "concept")
		data, err := db.GetConceptPage(r.Context(), slug, "en")
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				render(w, r, http.StatusNotFound, tmpl.NotFoundPage{Language: "en"})
				return
			}
			logger.ErrorContext(r.Context(), "get concept page", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		page := tmpl.ConceptPage{
			Slug:       data.Concept.Slug,
			Name:       data.Concept.Name,
			TopicSlug:  data.Concept.TopicSlug,
			Definition: data.Concept.Definition,
		}
		for i := range data.National {
			page.National = append(page.National, *buildConceptEntry(data.National[i]))
		}
		switch {
		case data.Concept.Definition != "":
			page.Description = data.Concept.Definition + " See the rule in every place we cover."
		case len(data.National) > 0:
			page.Description = metaDescription(data.National[0].Statement.BodyMD, data.Concept.Name, "renters anywhere in the United States")
		default:
			page.Description = data.Concept.Name + ": what it means for renters, with the rule in every place we cover."
		}
		for _, inst := range data.Local {
			page.Local = append(page.Local, *buildConceptEntry(inst))
		}
		// Places searched with no law found answer too (ADR-028 D5): the
		// page keeps its promise of an answer for every place it lists.
		for _, rec := range data.NoLaw {
			page.Local = append(page.Local, tmpl.ConceptEntry{
				PlaceName: rec.JurisdictionName,
				PlaceSlug: rec.JurisdictionSlug,
				PlaceKind: "state",
				NoLaw:     noLawLine("en", rec.JurisdictionName, rec.CheckedAt),
			})
		}
		sort.SliceStable(page.Local, func(i, k int) bool { return page.Local[i].PlaceName < page.Local[k].PlaceName })
		resolveConceptPlace(r, db, &page)
		render(w, r, http.StatusOK, page)
	}
}

// resolveConceptPlace answers the concept page for one place (ADR-020 D3).
// ?j= is resolved server-side because it is a distinct URL and the shared
// cache keys it apart; the bare page never personalises. The walk is the
// same upward-only rule the topic hub uses: the place's own statement, else
// its state's. A place with nothing up its chain, or a state the
// jurisdictions table does not know yet, still gets named so the page can
// say honestly that it has no rule there (D7). An unknown slug is ignored.
func resolveConceptPlace(r *http.Request, db browseStore, page *tmpl.ConceptPage) {
	page.Others = page.Local
	jSlug := r.URL.Query().Get("j")
	stateSlug := ""
	if jSlug != "" {
		if loc, err := db.GetJurisdictionBySlug(r.Context(), jSlug); err == nil && loc.Kind != "country" {
			page.PlaceName, page.PlaceSlug = loc.Name, loc.Slug
			stateSlug = loc.Slug
			if loc.Kind == "city" {
				stateSlug = loc.ParentSlug
			}
			for _, want := range []string{loc.Slug, loc.ParentSlug} {
				if want == "" {
					continue
				}
				for i := range page.Local {
					if page.Local[i].PlaceSlug == want {
						yours := page.Local[i]
						page.Yours = &yours
						page.Others = append(append([]tmpl.ConceptEntry{}, page.Local[:i]...), page.Local[i+1:]...)
						break
					}
				}
				if page.Yours != nil {
					break
				}
			}
			page.Uncovered = page.Yours == nil
		} else if name := tmpl.StateName(jSlug); name != "" {
			page.PlaceName, page.PlaceSlug = name, jSlug
			stateSlug = jSlug
			page.Uncovered = true
		}
	}
	page.States = tmpl.StateOptions(stateSlug)
}

// carriedWarning is the home page's risk note a statement relies on, for a
// page that shows the statement away from home (ADR-016 A3).
func carriedWarning(lang string, s store.CitedStatement) template.HTML {
	if w := voice.NeedsWarning(lang, s.BodyMD); w != "" {
		if body, ok := s.PageWarnings[w]; ok {
			return content.RenderMarkdown(body)
		}
	}
	return ""
}

// buildConceptEntry renders one place's statement for a concept page: body,
// chips, and the same fully-earned-or-absent trust line playbook pages carry.
func buildConceptEntry(inst store.ConceptInstance) *tmpl.ConceptEntry {
	s := inst.Statement
	chips := citationChips(s.Citations)
	_, checkedOn := statementCheckedAt("en", s.Citations)
	return &tmpl.ConceptEntry{
		PlaceName: inst.Jurisdiction.Name,
		PlaceKind: inst.Jurisdiction.Kind,
		PlaceSlug: inst.Jurisdiction.Slug,
		PagePath:  inst.Jurisdiction.TopicPathIn("en", inst.TopicSlug) + "#" + s.ConceptSlug,
		BodyHTML:  content.RenderMarkdown(s.BodyMD),
		Citations: chips,
		CheckedOn: checkedOn,
		Warning:   carriedWarning("en", s),
	}
}

// locations serves /locations: every covered city, grouped by state.
//
// The homepage used to carry this list itself, which meant it grew one card per
// city without bound. Moving it here keeps every city one crawlable link from
// the homepage while the homepage stays a fixed size.
func locations(db browseStore, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hubs, err := db.ListPublishedHubJurisdictions(r.Context())
		if err != nil {
			logger.ErrorContext(r.Context(), "list jurisdictions", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		// National hubs get their own section. A state with guides of its
		// own gets a statewide row at the top of its group, and a group of
		// its own when none of its cities is covered yet: a renter in a town
		// we do not cover should still see that their state is.
		var national, states, cities []store.Jurisdiction
		for _, j := range hubs {
			switch j.Kind {
			case "country":
				national = append(national, j)
			case "state":
				states = append(states, j)
			case "city":
				cities = append(cities, j)
			}
		}
		render(w, r, http.StatusOK, tmpl.LocationsPage{
			National:   national,
			Groups:     tmpl.MarkStatewide(tmpl.GroupByState(cities), states),
			CityCount:  len(cities),
			StateSlugs: stateSlugs(states),
		})
	}
}

// stateSlugs lists the slugs of states, for counting them in words.
func stateSlugs(states []store.Jurisdiction) []string {
	out := make([]string, len(states))
	for i, s := range states {
		out[i] = s.Slug
	}
	return out
}

// coverage serves /api/coverage?j={slug}: the topics that resolve to a
// published guide for that location, walking up its ancestor chain the same
// way the ?j= redirect on /t/{topic} does, with the guide each one lands on and
// whose law it is. The homepage's situation list fetches this after a location
// is chosen: it hides the situations that would fall through to the picker,
// links the rest straight to their guide, and labels any guide that is not the
// place's own. The site header uses the place's name and path. It is a separate request on purpose: browse HTML
// is served from a shared public cache, so the page itself cannot be
// personalised, and shipping every location's coverage with the page would
// grow it with every city (see the scope-script comment in layout.html).
//
// English-only, like the homepage and search page that consume it (ADR-007 D2).
func coverage(db browseStore, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := r.URL.Query().Get("j")
		if slug == "" {
			http.Error(w, "missing j parameter", http.StatusBadRequest)
			return
		}
		j, err := db.GetJurisdictionBySlug(r.Context(), slug)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			logger.ErrorContext(r.Context(), "coverage: get jurisdiction", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		guides, err := db.ListNearestTopicGuides(r.Context(), j.ID, "en")
		if err != nil {
			logger.ErrorContext(r.Context(), "coverage: list guides", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		type guide struct {
			Topic string `json:"topic"`
			Path  string `json:"path"`
			From  string `json:"from,omitempty"`
		}
		slugs := make([]string, 0, len(guides))
		out := make([]guide, 0, len(guides))
		for _, g := range guides {
			slugs = append(slugs, g.Topic.Slug)
			out = append(out, guide{
				Topic: g.Topic.Slug,
				Path:  g.Jurisdiction.TopicPathIn("en", g.Topic.Slug),
				From:  tmpl.GuideFrom("en", j, g.Jurisdiction),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"j": j.Slug, "name": j.Name, "path": j.Path(),
			"topics": slugs, "guides": out,
		})
	}
}

// renderJurisdiction renders a hub page for a state, country, or city, in lang.
func renderJurisdiction(w http.ResponseWriter, r *http.Request, db browseStore, logger *slog.Logger, j store.Jurisdiction, lang string) {
	// Every topic the place resolves to, not only its own pages: a city hub
	// that listed only the city's guides disagreed with the homepage scoped to
	// that same city. Rows for an ancestor's guide say whose law it is.
	guides, err := db.ListNearestTopicGuides(r.Context(), j.ID, lang)
	if err != nil {
		logger.ErrorContext(r.Context(), "list guides", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// A state or country also lists the cities beneath it. Without this the
	// middle of the URL tree was unreachable: /j/massachusetts rendered "no
	// playbooks yet" while Boston sat directly under it. Best-effort, since a
	// missing city list should degrade the page rather than 500 it.
	//
	// Not language-scoped: a jurisdiction hub lists its child cities
	// regardless of what language they have content in yet, same as it always
	// listed them regardless of whether they had ANY playbook at all.
	var cities []store.Jurisdiction
	if j.Kind != "city" {
		if children, cerr := db.ListPublishedChildCities(r.Context(), j.ID); cerr == nil {
			cities = children
		} else {
			logger.ErrorContext(r.Context(), "list child cities", slog.Any("err", cerr))
		}
	}

	render(w, r, http.StatusOK, tmpl.JurisdictionPage{Jurisdiction: j, Guides: tmpl.GuideLinks(lang, j, guides), Cities: cities, Language: lang})
}

// servePlaybook renders one playbook for an already-resolved jurisdiction in
// lang, or redirects when the topic slug was renamed. A translation that does
// not exist yet 404s here rather than falling back to another language — see
// ADR-007 D3.
func servePlaybook(w http.ResponseWriter, r *http.Request, db browseStore, logger *slog.Logger, j store.Jurisdiction, topicSlug, lang string) {
	pb, err := db.GetPlaybook(r.Context(), j.Slug, topicSlug, lang)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if moved, aerr := db.ResolveTopicAlias(r.Context(), topicSlug); aerr == nil {
				// Not an open redirect: j is the resolved jurisdiction and
				// moved.Slug comes from the topic alias table.
				http.Redirect(w, r, j.TopicPathIn(lang, moved.Slug), http.StatusMovedPermanently) // #nosec G710
				return
			}
			// A registry topic this place has no guide for yet gets the
			// explainer 404, offering the nearest ancestor's guide when one
			// exists — an ancestor's law applies here too. It links rather
			// than redirects: this URL may gain its own page later, and a
			// cached redirect would keep stealing its traffic. The self check
			// is defensive only; GetPlaybook and the nearest walk both see
			// published rows only, so they cannot disagree about j itself.
			page := tmpl.NotFoundPage{Language: lang}
			if t, terr := db.GetTopicBySlug(r.Context(), topicSlug); terr == nil {
				page.Place = j
				page.Topic = t
				if dest, derr := db.GetNearestTopicJurisdiction(r.Context(), j.ID, t.ID, lang); derr == nil && dest.ID != j.ID {
					page.NearestPath = dest.TopicPathIn(lang, t.Slug)
					page.NearestName = dest.Name
				}
			}
			render(w, r, http.StatusNotFound, page)
			return
		}
		logger.ErrorContext(r.Context(), "get playbook", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// The playbook query carries the place without its parent's name; j,
	// resolved from the URL, has it. The place line needs it ("For Chicago,
	// Illinois.", ADR-031 D1).
	if pb.Jurisdiction.ParentName == "" && pb.Jurisdiction.Slug == j.Slug {
		pb.Jurisdiction.ParentName = j.ParentName
	}

	// ADR-029 D3: a statement citing a small local org that has not said yes
	// to its listing stays off the live site. Fails closed: if we cannot tell
	// which statements to hide, the page is not served.
	ids := make([]int64, len(pb.Statements))
	for i, s := range pb.Statements {
		ids[i] = s.ID
	}
	hidden, err := db.HiddenStatements(r.Context(), ids)
	if err != nil {
		logger.ErrorContext(r.Context(), "hidden statements", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if len(hidden) > 0 {
		kept := pb.Statements[:0:0]
		for _, s := range pb.Statements {
			if _, held := hidden[s.ID]; !held {
				kept = append(kept, s)
			}
		}
		if len(kept) == 0 {
			render(w, r, http.StatusNotFound, tmpl.NotFoundPage{Language: lang})
			return
		}
		pb.Statements = kept
	}

	// A national page links each tagged statement to a topic hub, where every
	// covered jurisdiction is listed (ADR-011 D4, amended): the reader picks
	// their place rather than scanning a per-place link row that would outgrow
	// the statement it hangs under. The hub is chosen per concept — the topic
	// where the claim is actually localized — because a cross-cutting claim on
	// the fundamentals page has its local instances on other topics' pages,
	// and the fundamentals hub itself will never list a city. A concept
	// localized nowhere gets no link. Best-effort like the cross-links below.
	var hubByConcept map[string]string
	var publishedTopics map[string]string
	if pb.Jurisdiction.Kind == "country" {
		var herr error
		hubByConcept, herr = db.ConceptHubTopics(r.Context(), pb.Playbook.Language)
		if herr != nil {
			logger.ErrorContext(r.Context(), "concept hub topics", slog.Any("err", herr))
		}
		// Whole-topic references (ADR-011 D7) link to the referenced topic's
		// hub, which is only worth offering when that topic has published
		// pages in this language at all.
		if pts, terr := db.ListPublishedTopics(r.Context(), pb.Playbook.Language); terr == nil {
			publishedTopics = map[string]string{}
			for _, pt := range pts {
				publishedTopics[pt.Slug] = pt.Name
			}
		} else {
			logger.ErrorContext(r.Context(), "list published topics", slog.Any("err", terr))
		}
	}

	page := BuildPlaybookPage(r.Context(), pb, hubByConcept, publishedTopics, logger)
	if pb.Playbook.PageKind == "rules" {
		answers, err := db.RulesAnswers(r.Context(), pb.Jurisdiction.ID, pb.Topic.Slug, pb.Playbook.Language, false)
		if err != nil {
			logger.ErrorContext(r.Context(), "rules answers", slog.Any("err", err))
		}
		page.Rules = BuildRulesEntries(pb.Playbook.Language, pb.Jurisdiction, answers)
	}

	// Cross-links: other topics in this jurisdiction, and this topic elsewhere
	// — both scoped to this playbook's own language (ADR-007 D5), so every
	// link built from them is guaranteed to resolve rather than 404.
	// Best-effort; a failure degrades the page rather than 500ing it.
	if topics, terr := db.ListTopicsByJurisdiction(r.Context(), pb.Jurisdiction.ID, pb.Playbook.Language); terr == nil {
		for _, t := range topics {
			if t.ID != pb.Topic.ID {
				page.SiblingTopics = append(page.SiblingTopics, t)
				// Local Help is not just another sibling. Someone reading about
				// eviction at 11pm may need a phone number more than the next
				// paragraph of law, and until now the only way to offer one was
				// to restate the whole referral list on every page. The link is
				// drawn from the same already-loaded list, so it costs no query
				// and cannot point at a page that is not published.
				if t.Slug == tmpl.LocalHelpTopic {
					page.LocalHelpPath = pb.Jurisdiction.TopicPathIn(pb.Playbook.Language, t.Slug)
					page.LocalHelpName = t.Name
				}
			}
		}
	} else {
		logger.ErrorContext(r.Context(), "list sibling topics", slog.Any("err", terr))
	}
	page.LinkLocalHelp()
	if cities, cerr := db.ListJurisdictionsByTopic(r.Context(), pb.Topic.ID, pb.Playbook.Language); cerr == nil {
		for _, c := range cities {
			if c.ID != pb.Jurisdiction.ID {
				page.OtherCities = append(page.OtherCities, c)
			}
		}
	} else {
		logger.ErrorContext(r.Context(), "list other cities", slog.Any("err", cerr))
	}

	// Language alternate: does this exact page exist in the other language?
	// (ADR-007 D6). Best-effort and silent on any error, same as the
	// cross-links above — a reader still gets the page either way.
	if other := otherLanguage(pb.Playbook.Language); other != "" {
		if op, oerr := db.GetPlaybook(r.Context(), j.Slug, topicSlug, other); oerr == nil {
			page.OtherLangPath = pb.Jurisdiction.TopicPathIn(other, op.Topic.Slug)
			page.OtherLangCode = other
			page.OtherLangLabel = otherLangLabel(other)
		}
	}
	switch {
	case pb.Playbook.Language == "en":
		page.XDefaultPath = page.Canonical
	case page.OtherLangPath != "":
		page.XDefaultPath = tmpl.BaseURL() + page.OtherLangPath
	default:
		page.XDefaultPath = page.Canonical
	}

	render(w, r, http.StatusOK, page)
}

// otherLanguage returns lang's counterpart for the language-toggle link,
// assuming exactly two supported languages (voice.Supported() is "en","es"
// today). Revisit this pairing if a third language is ever added.
func otherLanguage(lang string) string {
	switch lang {
	case "en":
		return "es"
	case "es":
		return "en"
	default:
		return ""
	}
}

// otherLangLabel is the toggle-link text, written IN the target language —
// the standard convention for language switchers, so a reader recognizes
// their own language rather than reading a sentence in the one they're
// trying to leave.
func otherLangLabel(lang string) string {
	switch lang {
	case "es":
		return "Ver esta página en español"
	case "en":
		return "Read this page in English"
	default:
		return "View in " + voice.Label(lang)
	}
}

// topicHub serves /t/{topic} (or /es/t/{topic}, ...): every place with a
// published playbook for this topic in lang. Like servePlaybook, a language
// with zero cities is not a public page (ADR-007 D3) — falls out of the
// existing len(cities)==0 check once cities is scoped to lang.
func topicHub(db browseStore, logger *slog.Logger, lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := chi.URLParam(r, "topic")
		t, err := db.GetTopicBySlug(r.Context(), slug)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				// The 2026-08-01 topic cleanup retired slugs like
				// pittsburgh-discrimination; those URLs land here.
				if moved, aerr := db.ResolveTopicAlias(r.Context(), slug); aerr == nil {
					http.Redirect(w, r, store.LangPrefix(lang)+"/t/"+moved.Slug, http.StatusMovedPermanently)
					return
				}
				render(w, r, http.StatusNotFound, tmpl.NotFoundPage{Language: lang})
				return
			}
			logger.ErrorContext(r.Context(), "get topic", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		cities, err := db.ListJurisdictionsByTopic(r.Context(), t.ID, lang)
		if err != nil {
			logger.ErrorContext(r.Context(), "list cities for topic", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if len(cities) == 0 {
			// A topic with no published playbooks in this language is not a
			// public page, but the topic is real, so the 404 says "not written
			// yet" rather than "no such page".
			render(w, r, http.StatusNotFound, tmpl.NotFoundPage{Topic: t, Language: lang})
			return
		}

		// ?j= carries the reader's chosen location. Resolving it here rather
		// than in the browser is what lets the homepage link situations
		// straight into a city without shipping a city×topic map to every
		// visitor to avoid 404s. Resolution walks up the ancestor chain — the
		// city's own guide when it has one, else the state's, else the
		// national guide — the same upward-only rule that scopes search. A
		// location with nothing up its chain falls through to the list
		// instead of erroring. 302, not 301: coverage grows, so this mapping
		// must not be cached in browsers forever.
		if jSlug := r.URL.Query().Get("j"); jSlug != "" {
			if loc, jerr := db.GetJurisdictionBySlug(r.Context(), jSlug); jerr == nil {
				if dest, derr := db.GetNearestTopicJurisdiction(r.Context(), loc.ID, t.ID, lang); derr == nil {
					// Not an open redirect: dest comes from the jurisdictions
					// table and t from the topics table.
					http.Redirect(w, r, dest.TopicPathIn(lang, t.Slug), http.StatusFound) // #nosec G710
					return
				}
			}
		}

		// The query returns anywhere with this topic published, which includes
		// state and national guides. Split them: a state grouped by its parent
		// would file under "United States" and read as a city you could pick,
		// and a national guide labelled "Statewide" is simply wrong.
		var inCities, statewide, national []store.Jurisdiction
		for _, c := range cities {
			switch c.Kind {
			case "city":
				inCities = append(inCities, c)
			case "country":
				national = append(national, c)
			default:
				statewide = append(statewide, c)
			}
		}

		render(w, r, http.StatusOK, tmpl.TopicHubPage{
			Topic:     t,
			Groups:    tmpl.GroupByState(inCities),
			Statewide: statewide,
			National:  national,
			CityCount: len(inCities),
			Language:  lang,
		})
	}
}

func authors(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, tmpl.AuthorsPage{})
}

// NotFound renders the styled 404 for URLs that match no route at all — the
// router's fallback. Browse handlers that know more (an uncovered place, a
// covered place missing one topic) build a richer tmpl.NotFoundPage inline.
func NotFound() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		render(w, r, http.StatusNotFound, tmpl.NotFoundPage{})
	}
}

// BuildPlaybookPage converts a stored playbook into the public page model,
// rendering markdown and enforcing the citation invariant. Shared with the
// authoring tool's draft preview so previews match the live site exactly.
//
// statementCheckedAt derives a statement's public trust stamp: the oldest
// moment at which every one of its quoted sources was confirmed live —
// the statement is only as current as its stalest evidence. Editorial
// citations are out of scope by design (they quote no external text,
// ADR-003); a statement citing only editorial gets no stamp, and so does
// any statement with even one unconfirmed quote. The line is an attestation
// renters are asked to trust, so it renders fully earned or not at all.
func statementCheckedAt(lang string, citations []store.CitationWithSource) (*time.Time, string) {
	var oldest *time.Time
	for _, c := range citations {
		if c.SourceKind == "editorial" {
			continue
		}
		if c.CheckedAt == nil {
			return nil, ""
		}
		if oldest == nil || c.CheckedAt.Before(*oldest) {
			oldest = c.CheckedAt
		}
	}
	if oldest == nil {
		return nil, ""
	}
	return oldest, tmpl.UIDate(lang, *oldest)
}

// framedIntro is the page's intro inside the lines its topic says on every
// page: the topic's opening runs into the page's own sentence, and the
// topic's closing paragraphs follow. The frame is written in English only.
// The page description keeps using the page's own sentence.
func framedIntro(pb store.PlaybookWithStatements) string {
	if pb.Language != "en" {
		return pb.IntroMD
	}
	first := strings.TrimSpace(pb.Topic.IntroBefore + " " + strings.TrimSpace(pb.IntroMD))
	var parts []string
	for _, p := range []string{first, strings.TrimSpace(pb.Topic.IntroAfter)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "\n\n")
}

// hubByConcept maps a concept slug to the topic hub where that claim is
// localized (ADR-011 D4, amended); a national page's tagged statements link
// there. publishedTopics maps topic slug to display name for topics with
// published pages in this language, gating whole-topic reference links
// (ADR-011 D7). Pass nil for both on non-country pages, and no links render.
func BuildPlaybookPage(ctx context.Context, pb store.PlaybookWithStatements, hubByConcept, publishedTopics map[string]string, logger *slog.Logger) tmpl.PlaybookPage {
	// Render markdown intro to HTML, inside the topic's frame.
	introHTML := content.RenderMarkdown(framedIntro(pb))

	pageNotes, placedNotes, tips := adviceLines(pb.Advice)

	// Render each statement's body markdown and validate citation invariant
	statements := make([]tmpl.RenderedStatement, 0, len(pb.Statements))
	var sourceURLs []string
	seenSources := make(map[string]bool)
	// Several statements may share a concept tag (a claim often takes more
	// than one statement to state), but an HTML id must be unique: the first
	// tagged statement owns the anchor, and deep links land there.
	seenAnchors := map[string]bool{}
	for _, s := range pb.Statements {
		if len(s.Citations) == 0 {
			// Log the violation and skip rather than panic in production.
			// Development builds should catch this via tests.
			logger.ErrorContext(ctx, "statement missing citations — invariant violated",
				slog.Int64("statement_id", s.ID))
			continue
		}
		chips := citationChips(s.Citations)
		for _, c := range s.Citations {
			if !seenSources[c.SourceURL] && c.SourceKind != "editorial" {
				seenSources[c.SourceURL] = true
				sourceURLs = append(sourceURLs, c.SourceURL)
			}
		}
		// A tagged statement on a national page points the reader at the
		// term's own reference page, which states the rule per place inline
		// (ADR-012 supersedes the ADR-011 D4 hub link for English: the hub
		// made the reader hunt for the claim inside their city's guide, and
		// its "most-localized topic" pick was arbitrary for cross-cutting
		// claims). The hub map still gates the link — a claim localized
		// nowhere gets none — and Spanish keeps the hub until /c/ pages
		// exist in Spanish.
		stmtSpecifics := ""
		if hubTopic, ok := hubByConcept[s.ConceptSlug]; ok && s.ConceptSlug != "" {
			if pb.Playbook.Language == "en" {
				stmtSpecifics = "/c/" + s.ConceptSlug
			} else {
				stmtSpecifics = store.LangPrefix(pb.Playbook.Language) + "/t/" + hubTopic
			}
		}
		topicRefPath, topicRefName := "", ""
		if s.TopicRefSlug != "" && s.TopicRefSlug != pb.Topic.Slug {
			if name, ok := publishedTopics[s.TopicRefSlug]; ok {
				topicRefPath = store.LangPrefix(pb.Playbook.Language) + "/t/" + s.TopicRefSlug
				topicRefName = name
			}
		}
		anchor := ""
		if s.ConceptSlug != "" && !seenAnchors[s.ConceptSlug] {
			seenAnchors[s.ConceptSlug] = true
			anchor = s.ConceptSlug
		}
		checkedAt, checkedOn := statementCheckedAt(pb.Playbook.Language, s.Citations)
		// A phone tap is counted against the statement's first real source,
		// which on a Local Help page is the org whose number it is.
		var tapSource int64
		for _, c := range chips {
			if c.SourceKind != "editorial" {
				tapSource = c.SourceID
				break
			}
		}
		statements = append(statements, tmpl.RenderedStatement{
			BodyHTML:      content.LinkPhones(content.RenderMarkdown(s.BodyMD), tapSource),
			Key:           s.Key,
			Stage:         s.Stage,
			Anchor:        anchor,
			SpecificsPath: stmtSpecifics,
			TopicRefPath:  topicRefPath,
			TopicRefName:  topicRefName,
			CheckedAt:     checkedAt,
			CheckedOn:     checkedOn,
			Citations:     chips,
			Notes:         placedNotes[s.Key],
			Tips:          tips[s.Key],
		})
		delete(placedNotes, s.Key)
	}
	// A note placed under a statement the page no longer has is a warning
	// all the same: say it at the top rather than lose it.
	for _, lines := range placedNotes {
		pageNotes = append(pageNotes, lines...)
	}

	canonical := tmpl.BaseURL() + pb.Jurisdiction.TopicPathIn(pb.Playbook.Language, pb.Topic.Slug)

	var reviewedOn string
	switch {
	case pb.Playbook.LastReviewedAt != nil:
		reviewedOn = tmpl.UIDate(pb.Playbook.Language, *pb.Playbook.LastReviewedAt)
	case !pb.Playbook.UpdatedAt.IsZero():
		reviewedOn = tmpl.UIDate(pb.Playbook.Language, pb.Playbook.UpdatedAt)
	}

	return tmpl.PlaybookPage{
		Playbook:       pb.Playbook,
		Jurisdiction:   pb.Jurisdiction,
		Topic:          pb.Topic,
		IntroHTML:      introHTML,
		Statements:     statements,
		PageNotes:      pageNotes,
		StageGroups:    stageGroups(statements),
		Description:    playbookDescription(pb.IntroMD, pb.Playbook.Title, pb.Playbook.Language, pb.Jurisdiction),
		Canonical:      canonical,
		StructuredData: playbookSchema(pb, canonical, sourceURLs),
		ReviewedOn:     reviewedOn,
		ReviewedByName: reviewerDisplay(pb.Playbook.UpdatedBy),
	}
}

// adviceLines splits a page's registry references into the notes said once
// at the top, the notes said under one statement, and the tips keyed by the
// statement they sit under (ADR-016, amended 2026-10-09 and 2026-10-13). A retired entry stops showing everywhere at once. A
// tip shows only while a confirmed quote backs it; the publish gate keeps an
// unbacked one off a new page, and one whose quote drifted since is hidden
// until it is fixed. A note that states a risk keeps showing even then,
// because the statements under it no longer carry their own warning.
func adviceLines(advice []store.Advice) (notes []tmpl.AdviceLine, placed, tips map[string][]tmpl.AdviceLine) {
	placed = map[string][]tmpl.AdviceLine{}
	tips = map[string][]tmpl.AdviceLine{}
	for _, a := range advice {
		if a.Retired {
			continue
		}
		line := tmpl.AdviceLine{Lead: a.Lead, Tone: a.Tone, BodyHTML: content.RenderMarkdown(a.BodyMD)}
		for _, c := range a.Citations {
			if c.CheckedAt != nil && c.DriftAt == nil {
				line.Chip = &tmpl.CitationChip{SourceID: c.SourceID, URL: c.URL, Label: c.Publisher, SourceKind: c.Kind}
				break
			}
		}
		switch a.Kind {
		case "page_note":
			switch {
			case !a.Backed() && a.Warns == "":
			case a.StatementKey != "":
				placed[a.StatementKey] = append(placed[a.StatementKey], line)
			default:
				notes = append(notes, line)
			}
		case "tip":
			if a.Backed() {
				tips[a.StatementKey] = append(tips[a.StatementKey], line)
			}
		}
	}
	return notes, placed, tips
}

// stageGroups splits a playbook's statements under their stage headings
// (ADR-028 D10): a heading renders where the stage changes. A stage that
// comes back after another is shown again where it comes back; page review
// flags that as an order finding rather than the renderer hiding it.
func stageGroups(stmts []tmpl.RenderedStatement) []tmpl.StageGroup {
	var out []tmpl.StageGroup
	for i, s := range stmts {
		if len(out) == 0 || out[len(out)-1].Heading != s.Stage {
			out = append(out, tmpl.StageGroup{Heading: s.Stage, Start: i + 1})
		}
		out[len(out)-1].Statements = append(out[len(out)-1].Statements, s)
	}
	return out
}

// BuildRulesEntries turns a rules page's answers into its body (ADR-028 D4):
// each concept's question with the place added, over the statement that
// answers it, or over the dated no-law line. A question with neither is left
// off: a heading over nothing looks forgotten.
func BuildRulesEntries(lang string, j store.Jurisdiction, answers []store.RulesAnswer) []tmpl.RulesEntry {
	var out []tmpl.RulesEntry
	for _, a := range answers {
		if a.Gap() {
			continue
		}
		e := tmpl.RulesEntry{
			Heading:     QuestionIn(a.Concept.Question, a.Concept.Name, j.Name),
			Anchor:      a.Concept.Slug,
			ConceptPath: "/c/" + a.Concept.Slug,
		}
		if a.Statement != nil {
			checkedAt, checkedOn := statementCheckedAt(lang, a.Statement.Citations)
			e.Statement = &tmpl.RenderedStatement{
				BodyHTML:  content.RenderMarkdown(a.Statement.BodyMD),
				Key:       a.Statement.Key,
				CheckedAt: checkedAt,
				CheckedOn: checkedOn,
				Citations: citationChips(a.Statement.Citations),
				Warning:   carriedWarning(lang, *a.Statement),
			}
			if a.PageKind != "rules" {
				e.FromTitle = a.PageTitle
				e.FromPath = j.TopicPathIn(lang, a.TopicSlug) + "#s-" + a.Statement.Key
			}
		} else {
			e.NoLaw = noLawLine(lang, j.Name, a.NoLaw.CheckedAt)
		}
		out = append(out, e)
	}
	return out
}

// noLawLine is the dated line a coverage record renders (ADR-028 D5). It is
// about our search, never a legal claim: never "{State} has no rule".
func noLawLine(lang, place string, checked time.Time) string {
	article := "a"
	if place != "" && strings.ContainsRune("AEIOU", rune(place[0])) {
		article = "an"
	}
	return fmt.Sprintf("We did not find %s %s law on this. Last checked %s.", article, place, tmpl.UIDate(lang, checked))
}

// QuestionIn adds the place to a concept's question: "How much can my
// landlord charge for a deposit?" becomes "... for a deposit in Ohio?". The
// questions are written to take the place at the end (ADR-028 D3). A concept
// with no question falls back to its name.
func QuestionIn(question, name, place string) string {
	q := strings.TrimSpace(question)
	if q == "" {
		return name
	}
	return strings.TrimSuffix(q, "?") + " in " + place + "?"
}

// anchorFragment returns a URL fragment for a locator if non-empty.
// citationChips builds the chips a statement shows, one per source.
//
// A statement may cite the same document more than once (two sections of one
// statute, two lines of one guidance page). Every citation stays stored and
// checked, but a chip links to the page, not to a line, so two chips for one
// source are the same link twice. The first citation of each source keeps the
// chip; its locator is the one shown.
func citationChips(citations []store.CitationWithSource) []tmpl.CitationChip {
	chips := make([]tmpl.CitationChip, 0, len(citations))
	seen := make(map[string]bool, len(citations))
	for _, c := range citations {
		if seen[c.SourceURL] {
			continue
		}
		seen[c.SourceURL] = true
		chip := tmpl.CitationChip{
			SourceID:   c.SourceID,
			URL:        c.SourceURL + anchorFragment(c.Locator),
			Label:      c.Publisher,
			Locator:    c.Locator,
			SourceKind: c.SourceKind,
		}
		// A state code only a person can read links to the state's code
		// page, which has no address for one section.
		if store.PersonReadSource(c.SourceURL) {
			chip.URL, chip.ReadAt = c.SourceURL, c.CheckedAt
		}
		chips = append(chips, chip)
	}
	return chips
}

func anchorFragment(locator string) string {
	if locator == "" {
		return ""
	}
	return "#" + locator
}

const siteName = "RenterLaw"

type schemaOrg struct {
	Type string `json:"@type"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

type breadcrumbItem struct {
	Type     string `json:"@type"`
	Position int    `json:"position"`
	Name     string `json:"name"`
	Item     string `json:"item,omitempty"`
}

// playbookSchema builds a Schema.org @graph (Article + BreadcrumbList) for a
// playbook page. isBasedOn lists the primary sources the playbook cites.
func playbookSchema(pb store.PlaybookWithStatements, canonical string, sourceURLs []string) template.JS {
	article := struct {
		Type          string    `json:"@type"`
		Headline      string    `json:"headline"`
		Description   string    `json:"description"`
		URL           string    `json:"url"`
		MainEntity    string    `json:"mainEntityOfPage"`
		DatePublished string    `json:"datePublished,omitempty"`
		DateModified  string    `json:"dateModified,omitempty"`
		IsBasedOn     []string  `json:"isBasedOn,omitempty"`
		Author        schemaOrg `json:"author"`
		Publisher     schemaOrg `json:"publisher"`
		Editor        schemaOrg `json:"editor"`
	}{
		Type:        "Article",
		Headline:    pb.Playbook.Title,
		Description: playbookDescription(pb.IntroMD, pb.Playbook.Title, pb.Playbook.Language, pb.Jurisdiction),
		URL:         canonical,
		MainEntity:  canonical,
		IsBasedOn:   sourceURLs,
		Author:      schemaOrg{Type: "Organization", Name: siteName, URL: tmpl.BaseURL()},
		Publisher:   schemaOrg{Type: "Organization", Name: siteName, URL: tmpl.BaseURL()},
		Editor:      schemaOrg{Type: "Person", Name: reviewerDisplay(pb.Playbook.UpdatedBy), URL: tmpl.BaseURL() + AuthorsPath},
	}
	if pb.Playbook.PublishedAt != nil {
		article.DatePublished = pb.Playbook.PublishedAt.Format(time.DateOnly)
	}
	switch {
	case pb.Playbook.LastReviewedAt != nil:
		article.DateModified = pb.Playbook.LastReviewedAt.Format(time.DateOnly)
	case !pb.Playbook.UpdatedAt.IsZero():
		article.DateModified = pb.Playbook.UpdatedAt.Format(time.DateOnly)
	}

	breadcrumbs := struct {
		Type  string           `json:"@type"`
		Items []breadcrumbItem `json:"itemListElement"`
	}{
		Type: "BreadcrumbList",
		Items: []breadcrumbItem{
			{Type: "ListItem", Position: 1, Name: "Home", Item: tmpl.BaseURL() + "/"},
			{Type: "ListItem", Position: 2, Name: pb.Jurisdiction.Name, Item: tmpl.BaseURL() + pb.Jurisdiction.PathIn(pb.Playbook.Language)},
			{Type: "ListItem", Position: 3, Name: pb.Topic.Name},
		},
	}

	graph := struct {
		Context string `json:"@context"`
		Graph   []any  `json:"@graph"`
	}{
		Context: "https://schema.org",
		Graph:   []any{article, breadcrumbs},
	}
	data, _ := json.Marshal(graph)
	return template.JS(data) //nolint:gosec // safe: json.Marshal HTML-escapes all string fields; no raw user input reaches this value
}

// siteSchema builds WebSite + Organization JSON-LD for the homepage.
func siteSchema() template.JS {
	base := tmpl.BaseURL()
	graph := struct {
		Context string `json:"@context"`
		Graph   []any  `json:"@graph"`
	}{
		Context: "https://schema.org",
		Graph: []any{
			struct {
				Type        string    `json:"@type"`
				Name        string    `json:"name"`
				URL         string    `json:"url"`
				Description string    `json:"description"`
				Publisher   schemaOrg `json:"publisher"`
			}{
				Type:        "WebSite",
				Name:        siteName,
				URL:         base + "/",
				Description: "Free tenant rights guides backed by primary legal sources, organized by city and situation.",
				Publisher:   schemaOrg{Type: "Organization", Name: siteName, URL: base},
			},
			schemaOrg{Type: "Organization", Name: siteName, URL: base},
		},
	}
	data, _ := json.Marshal(graph)
	return template.JS(data) //nolint:gosec // safe: json.Marshal HTML-escapes all string fields; no raw user input reaches this value
}

var mdLinkRe = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
var mdMarkupRe = regexp.MustCompile("[#*_`>]+")

// playbookDescription is the meta description for a playbook page: the
// opening of the intro, cut at a sentence end, followed by a fixed tail that
// names the place the rules are for.
//
// The intro alone read as an explanation of the law, not an answer to the
// query that surfaced the page. Search Console (2026-09-08) showed the
// searcher almost never types a place, and does not know tenant law is set
// by state; the tail tells them, in the snippet, that this page covers their
// place (or, on a nationwide page, that they will pick it here).
func playbookDescription(introMD, title, lang string, j store.Jurisdiction) string {
	var tail string
	switch {
	case lang == "es" && j.Kind == "country":
		tail = "Las reglas cambian según el estado. Elija el suyo en esta página."
	case lang == "es":
		tail = "Las reglas para " + j.Name + " y qué hacer después."
	case j.Kind == "country":
		tail = "Rules differ by state. Pick yours on this page."
	default:
		tail = "The rules for " + j.Name + " and what to do next."
	}
	const limit = 155
	lead := plainIntro(introMD)
	if lead == "" {
		lead = title
		if !strings.HasSuffix(lead, "?") && !strings.HasSuffix(lead, ".") {
			lead += "."
		}
	}
	room := limit - len(tail) - 1
	if len(lead) > room {
		// A whole sentence, even a short one, reads better in a snippet than
		// a longer one cut mid-clause; fall back to a word boundary.
		if cut := strings.LastIndex(lead[:room], ". "); cut > 20 {
			lead = lead[:cut+1]
		} else if cut := strings.LastIndex(lead[:room], " "); cut > 0 {
			lead = lead[:cut] + "…"
		} else {
			lead = lead[:room] + "…"
		}
	}
	return lead + " " + tail
}

// plainIntro flattens intro markdown to one line of plain text.
func plainIntro(introMD string) string {
	text := mdLinkRe.ReplaceAllString(introMD, "$1")
	text = mdMarkupRe.ReplaceAllString(text, "")
	return strings.Join(strings.Fields(text), " ")
}

// metaDescription derives a plain-text meta description from the playbook
// intro, falling back to a templated line when there is no intro. Truncates
// near 155 characters on a word boundary.
func metaDescription(introMD, title, jurisdiction string) string {
	text := plainIntro(introMD)
	if text == "" {
		return title + ". Free tenant rights guide for " + jurisdiction + ". Every statement links to the law it comes from."
	}
	const limit = 155
	if len(text) <= limit {
		return text
	}
	cut := strings.LastIndex(text[:limit], " ")
	if cut <= 0 {
		cut = limit
	}
	return text[:cut] + "…"
}
