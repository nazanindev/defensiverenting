// Package templates renders HTML pages using html/template.
// Each page type is a distinct Go struct, enforcing compile-time type safety
// over the data passed to templates. The citation invariant (every RenderedStatement
// must have non-empty Citations) is enforced by the browse handler before reaching here.
package templates

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nazanindev/defensiverenting/internal/store"
)

//go:embed *.html
var tmplFS embed.FS

var tmpl *template.Template

// baseURL is the canonical site origin (no trailing slash) used for absolute
// canonical/og:url links and JSON-LD. Overridden at startup via SetBaseURL.
var baseURL = "https://renterlaw.org"

// SetBaseURL sets the canonical site origin, e.g. from the SITE_URL env var.
func SetBaseURL(u string) {
	baseURL = strings.TrimRight(u, "/")
}

// BaseURL returns the canonical site origin with no trailing slash.
func BaseURL() string { return baseURL }

// analyticsToken is the Cloudflare Web Analytics beacon token. Empty means the
// footer renders no analytics script at all.
var analyticsToken string

// SetAnalyticsToken sets the beacon token, e.g. from the CF_ANALYTICS_TOKEN
// env var.
func SetAnalyticsToken(t string) { analyticsToken = strings.TrimSpace(t) }

func init() {
	var err error
	tmpl, err = template.New("").Funcs(funcMap()).ParseFS(tmplFS, "*.html")
	if err != nil {
		panic(fmt.Sprintf("parse templates: %v", err))
	}
}

func funcMap() template.FuncMap {
	return template.FuncMap{
		"sourceList": SourceListFor,
		"sourceLine": SourceLineFor,
		"sourceFrom": SourceFromFor,
		"noteIn":     NoteFor,
		"noteGroups": NoteGroups,
		"mod":        func(a, b int) int { return a % b },
		"add":        func(a, b int) int { return a + b },
		"absURL": func(path string) string {
			return baseURL + path
		},
		"analyticsToken": func() string { return analyticsToken },
		"year":           func() int { return time.Now().Year() },
		"groupByOrg":     groupByOrg,
		"langPrefix":     store.LangPrefix,
		"ui":             UIString,
		"uif":            UIStringf,
		"pageLang":       pageLang,
		"headerFor":      headerFor,
		"placeCount":     PlaceCount,
		"placeName":      PlaceName,
	}
}

// SourceKinds is every value the sources.kind column permits, mirroring the
// CHECK constraint in migration 000006. SourceKindWords must say something
// distinct for each one: the words after a citation are the only thing
// telling a reader what kind of authority backs a statement (ADR-003, render
// layer; ADR-032 D2), so a kind that falls through to another kind's words
// misrepresents that authority. A test in this package fails if any kind here
// loses its own words.
var SourceKinds = []string{
	"statute", "regulation", "gov_guidance", "nonprofit", "editorial", "court_ruling",
}

// SourceKindWords says, in the page's language, what kind of document a
// source is: "Law", "A government guide", "A court decision". Plain words
// after the citation, not a colored label with a glyph (ADR-032 D2).
//
// Every kind is listed explicitly and the default is deliberately its own
// neutral wording rather than an alias for a real one. Until 2026-08-09 the
// default rendered as the government kind, so every legal-aid organisation
// on the site claimed an authority it did not have.
func SourceKindWords(lang, kind string) string {
	switch kind {
	case "statute":
		return UIString(lang, "kind-statute")
	case "regulation":
		return UIString(lang, "kind-regulation")
	case "gov_guidance":
		return UIString(lang, "kind-gov")
	case "nonprofit":
		return UIString(lang, "kind-nonprofit")
	case "court_ruling":
		return UIString(lang, "kind-court")
	case "editorial":
		return UIString(lang, "editorial-rules")
	default:
		return UIString(lang, "kind-other")
	}
}

// SourceLine is one citation written out under a statement (ADR-032 D2):
// the locator and publisher as one link, then what kind of document it is.
type SourceLine struct {
	SourceID int64
	URL      string
	// Text is the link: "68 P.S. § 250.512(a), Pennsylvania General
	// Assembly", or the publisher alone, or "Our editorial rules".
	Text string
	// Kind is the plain-words kind after the link. Empty for the editorial
	// source, whose link text already says what it is.
	Kind string
	// External is false for the editorial page, which opens in the same tab.
	External bool
	// Note follows the line for a state code only a person can read: who
	// read it and when, and that nothing checks it automatically.
	Note string
}

// SourceList is the "Source:" or "Sources:" block under a statement.
type SourceList struct {
	Lead  string
	Lines []SourceLine
}

// SourceLineFor writes one citation as a source line.
func SourceLineFor(lang string, c CitationChip) SourceLine {
	if c.SourceKind == "editorial" {
		return SourceLine{SourceID: c.SourceID, URL: c.URL, Text: UIString(lang, "editorial-rules")}
	}
	text := c.Label
	if c.Locator != "" {
		text = c.Locator + ", " + c.Label
	}
	line := SourceLine{
		SourceID: c.SourceID,
		URL:      c.URL,
		Text:     text,
		Kind:     SourceKindWords(lang, c.SourceKind),
		External: true,
	}
	if c.ReadAt != nil {
		line.Note = UIStringf(lang, "person-read", UIDate(lang, *c.ReadAt))
	}
	return line
}

// SourceFrom is the "From our editorial rules." tail on a tip or page note.
type SourceFrom struct {
	From string
	Line SourceLine
}

// SourceFromFor writes the citation at the end of a tip or page note.
func SourceFromFor(lang string, c CitationChip) SourceFrom {
	return SourceFrom{From: UIString(lang, "from"), Line: SourceLineFor(lang, c)}
}

// Note is a page note ready to render: its lead and body, and its source
// line when a quote backs it.
type Note struct {
	Lead     string
	BodyHTML template.HTML
	Source   *SourceFrom
}

// NoteGroup is the notes of one tone at the top of a page. Each tone gets
// its own box, so a severe warning is not read as part of an ordinary one.
type NoteGroup struct {
	Tone  string
	Notes []AdviceLine
}

// NoteGroups sorts a page's top notes into boxes by tone: severe first, then
// the ordinary warnings, then the notes that only inform. A tone with no
// note gets no box.
func NoteGroups(lines []AdviceLine) []NoteGroup {
	var out []NoteGroup
	for _, tone := range []string{"severe", "", "info"} {
		g := NoteGroup{Tone: tone}
		for _, l := range lines {
			if l.Tone == tone {
				g.Notes = append(g.Notes, l)
			}
		}
		if len(g.Notes) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// NoteFor prepares a page note for the "advice-note" partial.
func NoteFor(lang string, a AdviceLine) Note {
	n := Note{Lead: a.Lead, BodyHTML: a.BodyHTML}
	if a.Chip != nil {
		f := SourceFromFor(lang, *a.Chip)
		n.Source = &f
	}
	return n
}

// SourceListFor writes a statement's citations as its numbered source list.
func SourceListFor(lang string, cits []CitationChip) SourceList {
	out := SourceList{Lead: UIString(lang, "source")}
	if len(cits) > 1 {
		out.Lead = UIString(lang, "sources")
	}
	for _, c := range cits {
		out.Lines = append(out.Lines, SourceLineFor(lang, c))
	}
	return out
}

// Page types ----------------------------------------------------------------

// StateGroup is one state with the covered cities beneath it.
//
// Every city list on the site is grouped through this type. Listing cities flat
// meant the page grew one box per city forever; grouped, it grows one heading
// per state, and a state count is bounded at 51 no matter how many cities ship.
type StateGroup struct {
	Name   string // display name, e.g. "Massachusetts"
	Slug   string // URL slug, e.g. "massachusetts"
	Cities []store.Jurisdiction
	// Selectable marks a state with published statewide pages of its own, so
	// the scope picker offers it as an "All of {state}" choice. A state whose
	// only coverage is its cities stays an unselectable optgroup label:
	// scoping there would search state law only and silently exclude the
	// renter's city.
	Selectable bool
}

// Path is the state hub URL, or empty when the city has no parent state.
func (g StateGroup) Path() string {
	if g.Slug == "" {
		return ""
	}
	return "/j/" + g.Slug
}

// PathIn is Path() prefixed for lang, for a bilingual page (e.g. topichub.html)
// linking a state heading. Templates still check plain Path() for truthiness —
// it and PathIn are empty under exactly the same condition — so the "Other"
// fallback for a parentless city is unaffected by which one builds the href.
func (g StateGroup) PathIn(lang string) string {
	if g.Slug == "" {
		return ""
	}
	return store.LangPrefix(lang) + "/j/" + g.Slug
}

// notStates are places filed as kind "state" that are not states. Counted as
// states they made the homepage say "51 states", so they are named instead:
// "50 states, DC, and 12 cities".
var notStates = map[string]string{
	"washington-dc": "DC",
	"puerto-rico":   "Puerto Rico",
	"guam":          "Guam",
}

// PlaceCount says how many places we cover in words: "5 states and 12
// cities", "1 state", "3 cities", "50 states, DC, and 12 cities". Places are
// counted by kind because a renter reads "12 places" as 12 cities and misses
// that their state is covered too. stateSlugs are the state-kind places with
// guides of their own.
func PlaceCount(stateSlugs []string, cities int) string {
	part := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	var parts, others []string
	states := 0
	for _, s := range stateSlugs {
		if name, ok := notStates[s]; ok {
			others = append(others, name)
		} else {
			states++
		}
	}
	if states > 0 {
		parts = append(parts, part(states, "state", "states"))
	}
	parts = append(parts, others...)
	if cities > 0 || len(parts) == 0 {
		parts = append(parts, part(cities, "city", "cities"))
	}
	switch len(parts) {
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " and " + parts[1]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + ", and " + parts[len(parts)-1]
}

// GroupByState buckets cities under their parent state, preserving the order
// the store returned them in (state name, then city name).
//
// A city with no parent lands in a trailing group with an empty name. The
// templates render that group without a heading rather than dropping the city,
// so a data problem costs a heading instead of hiding a page.
func GroupByState(cities []store.Jurisdiction) []StateGroup {
	var out []StateGroup
	idx := make(map[string]int, len(cities))
	for _, c := range cities {
		i, ok := idx[c.ParentSlug]
		if !ok {
			i = len(out)
			idx[c.ParentSlug] = i
			out = append(out, StateGroup{Name: c.ParentName, Slug: c.ParentSlug})
		}
		out[i].Cities = append(out[i].Cities, c)
	}
	return out
}

// MarkStatewide flags the groups whose state has published statewide pages of
// its own and appends a group for any such state with no covered cities yet,
// which would otherwise never reach the picker at all. Groups come back in
// name order (the order GroupByState preserves from the store), with the
// no-state group, when present, first.
func MarkStatewide(groups []StateGroup, states []store.Jurisdiction) []StateGroup {
	idx := make(map[string]int, len(groups))
	for i, g := range groups {
		idx[g.Slug] = i
	}
	for _, s := range states {
		if i, ok := idx[s.Slug]; ok {
			groups[i].Selectable = true
			continue
		}
		groups = append(groups, StateGroup{Name: s.Name, Slug: s.Slug, Selectable: true})
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups
}

// IndexPage is the landing page: search, situations, and a location scope.
//
// It deliberately does not carry a flat city list. Cities reach the page only
// through LocationGroups, which feeds the scope picker; the full crawlable
// directory lives at /locations.
type IndexPage struct {
	LocationGroups []StateGroup
	CityCount      int
	StateSlugs     []string      // states with statewide guides of their own
	Topics         []store.Topic // topics with >=1 published playbook, shown as situations
	// Terms is the homepage's reference section (ADR-012 D3): concepts the
	// national pages define, so the list grows with editorial output.
	Terms          []store.Term
	TermCount      int         // every term /terms lists, for the "All N terms" link
	StructuredData template.JS // JSON-LD WebSite + Organization schema, pre-marshaled
}

// TermsPage is /terms: the crawlable index of the reference layer (ADR-012 D2).
type TermsPage struct {
	Terms []store.Term
}

// ConceptPage is /c/{slug}: one legal term defined by the national statement
// and answered by every covered place, assembled from published verified
// statements (ADR-012 D1).
type ConceptPage struct {
	Slug      string
	Name      string
	TopicSlug string
	// Definition is the registry's plain-language gloss, shown as the lede.
	Definition  string
	Description string
	// National holds every national statement carrying the concept — tags may
	// be shared, and a second national statement is more of the general rule,
	// never a "where you live" entry.
	National []ConceptEntry
	Local    []ConceptEntry

	// The reader's place (ADR-020 D3), resolved server-side from ?j= and
	// walked up the chain: the city's own statement, else its state's.
	// PlaceName is set whenever ?j= named a real place, covered or not;
	// Yours is nil and Uncovered true when nothing up the chain has a
	// statement. Others is Local minus Yours. States feeds the picker and
	// marks the reader's state when known.
	PlaceName string
	PlaceSlug string
	Yours     *ConceptEntry
	Uncovered bool
	Others    []ConceptEntry
	States    []StateOption
}

// ConceptEntry is one place's statement on a concept page, carrying the same
// chips and trust line the statement shows on its own page, plus the link
// back to it at its anchor.
type ConceptEntry struct {
	PlaceName string
	PlaceKind string // country|state|city
	PlaceSlug string // jurisdiction slug, for the client-side place filter
	PagePath  string // the statement's home page, at its concept anchor
	BodyHTML  template.HTML
	Citations []CitationChip
	CheckedOn string
	// NoLaw is the dated "we did not find a law" line (ADR-028 D5), set
	// instead of a statement when the law was searched and not found.
	NoLaw string
	// Warning is the home page's risk note this statement relies on
	// (ADR-016 A3), shown with it here.
	Warning template.HTML
}

// ScopeSearch is the model for the shared search-with-location control.
//
// Location is a scope on the search, not a browse axis: it rides along as the
// `j` query param the search handler already understood, so choosing a city
// never needs the page to list every city as a link.
type ScopeSearch struct {
	Query     string
	Selected  string // selected city slug; empty means every location
	Groups    []StateGroup
	Autofocus bool
}

// Scope renders the homepage's search control, unscoped and focused.
func (p IndexPage) Scope() ScopeSearch {
	return ScopeSearch{Groups: p.LocationGroups, Autofocus: true}
}

// Scope renders the results page's search control, preserving the query and the
// location the search ran under.
func (p SearchPage) Scope() ScopeSearch {
	return ScopeSearch{Query: p.Query, Selected: p.JurisdictionSlug, Groups: p.LocationGroups}
}

// LocationsPage is the crawlable directory of every covered city, grouped by
// state. It exists so the homepage does not have to enumerate cities to keep
// them linked for search engines.
//
// National carries country-level hubs with published guides of their own,
// listed in a section of their own: bucketed like a city, "United States"
// would render under an empty state heading and read as a city you could pick.
type LocationsPage struct {
	National   []store.Jurisdiction
	Groups     []StateGroup
	CityCount  int
	StateSlugs []string // states with statewide guides of their own
}

// TopicHubPage lists every place that has a published playbook for one topic.
//
// Statewide and National are kept apart from Groups because neither is a
// city: grouped by parent, a state guide would file itself under a "United
// States" heading and read as if the country were a city you could pick, and
// a national guide would land in the statewide bucket labelled "Statewide".
type TopicHubPage struct {
	Topic     store.Topic
	Groups    []StateGroup
	Statewide []store.Jurisdiction
	National  []store.Jurisdiction
	CityCount int
	// Language is the language this hub's cities/statewide guides are
	// filtered to (see ADR-007 D5) — "en" or "es". Drives <html lang> and the
	// language-prefixed links this page renders.
	Language string
}

// AuthorsPage is the authoring team page: the editor and the reviewing
// editor, one page for both.
type AuthorsPage struct{}

// JurisdictionPage lists topics available for a city, state, or country.
//
// Cities is populated only for a parent jurisdiction (a state), listing the
// covered cities beneath it. Without it a state hub rendered as a dead end:
// /j/massachusetts said "no playbooks yet" and never linked to Boston.
type JurisdictionPage struct {
	Jurisdiction store.Jurisdiction
	// Guides is every topic this place resolves to, its own and its
	// ancestors', each linked to the guide it lands on (see GuideLinks).
	Guides []GuideLink
	Cities []store.Jurisdiction
	// Language is the language Topics is filtered to (see ADR-007 D5) — "en"
	// or "es". Drives <html lang> and the language-prefixed links this page
	// renders. Cities is not language-scoped: a jurisdiction hub lists its
	// child cities regardless of what language they have content in yet.
	Language string
}

// GuideLink is one row of a situation list for a chosen place: the topic, the
// guide it lands on, and whose law that guide is when it is not the place's
// own. From is what keeps the list honest. A Boston reader who clicks a topic
// Boston has no page for lands on the Massachusetts guide, and the row says
// "Massachusetts law" before the click instead of surprising them after it.
type GuideLink struct {
	Name string
	Path string
	From string // empty when the guide is the place's own
}

// GuideLinks turns a place's resolved guides into situation rows, in lang.
func GuideLinks(lang string, place store.Jurisdiction, guides []store.TopicGuide) []GuideLink {
	out := make([]GuideLink, 0, len(guides))
	for _, g := range guides {
		out = append(out, GuideLink{
			Name: g.Topic.Name,
			Path: g.Jurisdiction.TopicPathIn(lang, g.Topic.Slug),
			From: GuideFrom(lang, place, g.Jurisdiction),
		})
	}
	return out
}

// GuideFrom names whose law a guide is, for a reader who picked place: empty
// for the place's own guide, "Nationwide" for the national one, and
// "{State} law" for an ancestor state.
func GuideFrom(lang string, place, guide store.Jurisdiction) string {
	switch {
	case guide.ID == place.ID:
		return ""
	case guide.Kind == "country":
		return UIString(lang, "nationwide")
	default:
		return UIStringf(lang, "place-law", guide.Name)
	}
}

// PlaybookPage is a single topic playbook with cited statements.
type PlaybookPage struct {
	Playbook       store.Playbook
	Jurisdiction   store.Jurisdiction
	Topic          store.Topic
	IntroHTML      template.HTML
	Statements     []RenderedStatement
	Description    string      // meta description, derived from the intro when present
	Canonical      string      // absolute canonical URL
	StructuredData template.JS // JSON-LD Article + BreadcrumbList schema, pre-marshaled
	// PageNotes are the registry notes said once at the top of the page
	// (ADR-016 A3): the topic disclaimer and the risk warning.
	PageNotes []AdviceLine
	// StageGroups are the playbook's statements under their stage headings
	// (ADR-028 D10), in order. One group with no heading when the page has
	// no stages.
	StageGroups []StageGroup
	// Rules is a rules page's body (ADR-028 D4): one question per concept,
	// each answered by a statement or by a dated "we did not find a law".
	Rules          []RulesEntry
	Preview        bool                 // authoring-tool draft preview: shows a banner, never set on the live site
	ReviewedOn     string               // human-readable publish date for the byline; empty hides the date
	ReviewedByName string               // byline name of who last saved or published the page; falls back to the historical reviewer
	SiblingTopics  []store.Topic        // other published topics in this city
	OtherCities    []store.Jurisdiction // other cities with this topic published
	// LocalHelpPath links to this city's Local Help page when one is published,
	// and is empty otherwise. It is shown near the top rather than among the
	// sibling topics because a reader who needs a phone number needs it before
	// they read the law, not after.
	LocalHelpPath string
	LocalHelpName string // the topic's display name, e.g. "Local Help"

	// Language-alternate fields (ADR-007 D6). All empty unless a translation
	// of this exact page actually exists, so a toggle link or hreflang tag is
	// never rendered pointing at a URL that would 404 — see ResolveLanguage
	// and voice.Supported for the languages this project trusts at all.
	OtherLangPath  string // relative path to the other language's version, or ""
	OtherLangCode  string // e.g. "es"; "" iff OtherLangPath is ""
	OtherLangLabel string // toggle-link text, written IN the other language
	// XDefaultPath is the absolute URL for hreflang="x-default": the English
	// version when one exists, this page's own Canonical otherwise. Always set.
	XDefaultPath string
}

// PlaceName is how the top of a guide names whose rules it gives: a city with
// its state ("Boston, Massachusetts"), anything else by its own name.
func PlaceName(j store.Jurisdiction) string {
	if j.Kind == "city" && j.ParentName != "" {
		return j.Name + ", " + j.ParentName
	}
	return j.Name
}

// SourcesCheckedOn is the page's one "sources checked" date (ADR-031 D3): the
// oldest source confirmation across its statements, and only when every
// statement has one. The same fully-earned-or-absent rule the per-statement
// line kept, said once instead of under every statement. Rules pages keep
// their per-answer line, since their answers are shown from other guides.
func (p PlaybookPage) SourcesCheckedOn() string {
	if p.Playbook.PageKind == "rules" || len(p.Statements) == 0 {
		return ""
	}
	var oldest *time.Time
	for _, s := range p.Statements {
		if s.CheckedAt == nil {
			return ""
		}
		if oldest == nil || s.CheckedAt.Before(*oldest) {
			oldest = s.CheckedAt
		}
	}
	return UIDate(p.Playbook.Language, *oldest)
}

// IsLocalHelp reports whether this page is a place's Local Help list, where
// the legal note points at the groups below instead of elsewhere.
func (p PlaybookPage) IsLocalHelp() bool { return p.Topic.Slug == LocalHelpTopic }

// LocalHelpHref is the address a note's text gives a link that should go
// to the page's own Local Help page. A note is one text for every place,
// so it cannot name the page itself.
const LocalHelpHref = "/local-help"

var localHelpLink = regexp.MustCompile(`<a href="` + LocalHelpHref + `"[^>]*>(.*?)</a>`)

// LinkLocalHelp points every such link in the page's notes and tips at the
// place's Local Help page. Where the place has none published, the link
// goes and its words stay, so a note never links to a page that is not
// there.
func (p *PlaybookPage) LinkLocalHelp() {
	to := "$1"
	if p.LocalHelpPath != "" {
		to = `<a href="` + template.HTMLEscapeString(p.LocalHelpPath) + `">$1</a>`
	}
	fix := func(lines []AdviceLine) {
		for i := range lines {
			lines[i].BodyHTML = template.HTML(localHelpLink.ReplaceAllString(string(lines[i].BodyHTML), to)) // #nosec G203 -- the note text is the site's own, already rendered
		}
	}
	fix(p.PageNotes)
	for i := range p.Statements {
		fix(p.Statements[i].Notes)
		fix(p.Statements[i].Tips)
	}
	for g := range p.StageGroups {
		for i := range p.StageGroups[g].Statements {
			fix(p.StageGroups[g].Statements[i].Notes)
			fix(p.StageGroups[g].Statements[i].Tips)
		}
	}
}

// LocalHelpTopic is the slug of the topic whose pages list local organisations
// rather than explain law. The slug is historical; its display name is "Local
// Help". It is a topic, not to be confused with the "directory" page_kind,
// which is a layout any topic may use.
const LocalHelpTopic = "resource-directory"

// RenderedStatement is a statement whose body has been converted to HTML.
// Citations is always non-empty; the handler guarantees this before constructing the value.
type RenderedStatement struct {
	BodyHTML template.HTML
	// Key is the statement's durable key (ADR-014 D1), rendered as the
	// element id "s-{key}": a stable link a search result or an AI answer
	// can cite, which survives edits (ADR-028 D11).
	Key string
	// Stage is the statement's stage heading (ADR-028 D10), "" when none.
	Stage string
	// Anchor is the statement's concept slug (ADR-011), rendered as the
	// element id so other pages can deep-link to this exact claim. "" for
	// untagged statements: no id, no links.
	Anchor string
	// SpecificsPath points a reader at their own place's rules, instead of a
	// bare "check your state": the term's /c/ reference page for English
	// (ADR-012), the localized topic hub for other languages (ADR-011 D4).
	// Set only on national pages' tagged statements whose claim is localized
	// somewhere.
	SpecificsPath string
	// TopicRefPath/Name render the whole-topic line (ADR-011 D7): this
	// statement is a one-paragraph summary of a subject the site covers as
	// its own pages, and the link goes to that topic's hub. Set only on
	// national pages' topic-referencing statements.
	TopicRefPath string
	TopicRefName string
	// CheckedOn is the renter-facing trust line: the date this statement's
	// quoted sources were all last confirmed live (the oldest confirmation,
	// since the statement is only as current as its stalest evidence). Empty
	// when any checkable citation lacks a confirmation — the line is an
	// attestation, so it renders fully earned or not at all. CheckedAt is the
	// same instant as a time, for grouped layouts to compare.
	CheckedOn string
	CheckedAt *time.Time
	Citations []CitationChip
	// Notes are page warnings said under this statement instead of at the
	// top, because they are about this step (ADR-016, 2026-10-13).
	Notes []AdviceLine
	// Tips are registry advice lines that sit under this statement
	// (ADR-016 A2), each once per page.
	Tips []AdviceLine
	// Warning is the home page's risk note, shown with the statement where
	// it appears away from that page (a rules page), because the statement
	// no longer says the risk itself (ADR-016 A3).
	Warning template.HTML
}

// AdviceLine is one registry entry as a guide shows it (ADR-016, amended
// 2026-10-09): the text and the source that backs it, nothing else.
type AdviceLine struct {
	// Lead is a note's few bold opening words, "" for none.
	Lead string
	// Tone is a note's colour: "" for an ordinary warning, "severe" for a
	// step that can cost the renter their home, "info" for a note that
	// says how solid an answer is.
	Tone     string
	BodyHTML template.HTML
	// Chip is the backing source; nil for the site's own voice.
	Chip *CitationChip
}

// StageGroup is a run of statements under one stage heading. Start is the
// number of its first statement, so the numbering runs on across headings.
type StageGroup struct {
	Heading    string
	Start      int
	Statements []RenderedStatement
}

// RulesEntry is one question on a rules page (ADR-028 D4, D10).
type RulesEntry struct {
	// Heading is the concept's question with the place added ("How much can
	// my landlord charge for a deposit in Ohio?").
	Heading string
	// Anchor is the concept slug, so /c/ pages and other guides deep-link.
	Anchor      string
	ConceptPath string
	// Statement is the answer, nil when the law was searched and not found.
	Statement *RenderedStatement
	// FromTitle/FromPath name the guide the answer is shown from, when it
	// lives on a situation page rather than on this page.
	FromTitle string
	FromPath  string
	// NoLaw is the dated "we did not find a law" line (ADR-028 D5).
	NoLaw string
}

// CitationChip is a rendered citation link shown inline after each statement.
type CitationChip struct {
	// SourceID lets the page script report a click on the citation (ADR-029 D6).
	SourceID   int64
	URL        string
	Label      string
	Locator    string
	SourceKind string // statute|regulation|gov_guidance|nonprofit|editorial|court_ruling
	// ReadAt is set for a state code only a person can read (ADR-038): when
	// a person last read the section and confirmed the words.
	ReadAt *time.Time
}

// OrgGroup is a run of consecutive directory statements that all cite the same
// source, presented as one entry.
//
// A directory page lists organisations, and one organisation usually needs
// several statements: the phone number, the hours, who qualifies, what the
// organisation will not do. Rendered one statement per card, a single
// organisation became four cards carrying four identical chips, and a reader
// scanning for a phone number had to work out which cards belonged together.
//
// Grouping is by source rather than by any stored field because on a directory
// page the source IS the organisation: each entry cites that organisation's own
// site (see the drafting rules for resource-directory). Runs are consecutive,
// so a page that returns to an organisation later still gets a second entry
// rather than silently reordering what the author wrote.
type OrgGroup struct {
	Chip       CitationChip
	Statements []RenderedStatement
}

// Anchor is the group's element id: the first tagged statement's concept slug.
// A directory entry is one organisation rendered as one card, so the card gets
// one anchor even when several of its statements are tagged.
func (g OrgGroup) Anchor() string {
	for _, s := range g.Statements {
		if s.Anchor != "" {
			return s.Anchor
		}
	}
	return ""
}

// A directory entry shows the organization as a heading (ADR-031 D6). Its
// phone numbers stay in the text as tap-to-call links, where the sentence says
// what each line is for (D6 amended 2026-10-05: call buttons showed only the
// number, so an entry with two lines had two buttons nobody could tell apart).
// The repeated "Name, phone." lead the drafting rules put at the start of an
// entry is hidden when it matches the heading, keeping its numbers.
var (
	telLinkRE = regexp.MustCompile(`<a href="tel:\+?[0-9]+"[^>]*>[^<]+</a>`)
	entryLead = regexp.MustCompile(`^(\s*<p>)\s*<strong>(.*?)</strong>\s*`)
	tagRE     = regexp.MustCompile(`<[^>]+>`)
)

// KindLabel says what kind of group this is, in plain words, from the
// source's kind. Empty for kinds a directory does not list.
func (g OrgGroup) KindLabel(lang string) string {
	switch g.Chip.SourceKind {
	case "gov_guidance", "regulation", "statute":
		return UIString(lang, "org-kind-gov")
	case "nonprofit":
		return UIString(lang, "org-kind-nonprofit")
	}
	return ""
}

// Bodies are the entry's statements with the leading bold "Name, contact."
// removed when it starts with the heading's name: the name is the heading and
// the website is the button below. Any phone number in that lead is kept, as
// "Call <number>." in the page's language, so no number is lost with it.
func (g OrgGroup) Bodies(lang string) []template.HTML {
	name := strings.ToLower(strings.TrimSpace(g.Chip.Label))
	out := make([]template.HTML, 0, len(g.Statements))
	for _, s := range g.Statements {
		body := string(s.BodyHTML)
		if m := entryLead.FindStringSubmatchIndex(body); m != nil && name != "" {
			leadHTML := body[m[4]:m[5]]
			lead := strings.ToLower(strings.TrimSpace(tagRE.ReplaceAllString(leadHTML, "")))
			if strings.HasPrefix(lead, name) {
				keep := ""
				if phones := telLinkRE.FindAllString(leadHTML, -1); len(phones) > 0 {
					keep = strings.Replace(UIString(lang, "call-number"), "%s", strings.Join(phones, " "+UIString(lang, "or")+" "), 1) + ". "
				}
				body = body[m[2]:m[3]] + keep + body[m[1]:]
			}
		}
		if strings.TrimSpace(tagRE.ReplaceAllString(body, "")) == "" {
			continue
		}
		out = append(out, template.HTML(body)) // #nosec G203 -- already-rendered statement HTML, only trimmed
	}
	return out
}

// groupByOrg collapses consecutive statements sharing a first citation into one
// OrgGroup. Statements are guaranteed to have at least one citation, so the
// first is always present.
//
// The group chip drops the per-statement locator: it spans several statements
// whose locators differ, and on a directory page a locator names a section of
// the organisation's site rather than a provision being relied on. The locator
// is still stored on every citation, so nothing the source checker uses is lost.
func groupByOrg(stmts []RenderedStatement) []OrgGroup {
	var groups []OrgGroup
	lastKey := ""
	for _, s := range stmts {
		if len(s.Citations) == 0 {
			continue
		}
		org := orgChip(s.Citations)
		key := sourceKey(org.URL)
		if n := len(groups); n > 0 && key == lastKey {
			groups[n-1].Statements = append(groups[n-1].Statements, s)
			continue
		}
		lastKey = key
		chip := org
		chip.Locator = ""
		chip.URL = key // the group links to the source, not to one statement's anchor
		groups = append(groups, OrgGroup{Chip: chip, Statements: []RenderedStatement{s}})
	}
	return groups
}

// orgChip is the citation that names the organisation a directory statement
// is about: the first one that is not the site's own editorial guidance. A
// statement may carry an editorial citation for a warning (an inspector can
// condemn the home), and when that came first the entry was headed
// "RenterLaw editorial" and its website button linked to /editorial.
func orgChip(cits []CitationChip) CitationChip {
	for _, c := range cits {
		if c.SourceKind != "editorial" {
			return c
		}
	}
	return cits[0]
}

// sourceKey strips the "#locator" anchor a chip URL carries so two citations of
// the same document compare equal.
//
// The chip URL is built as SourceURL + anchorFragment(Locator), which points a
// reader at the right part of a long statute. It also means every statement
// citing one source has a different chip URL, so grouping on it grouped
// nothing: a directory of three organisations rendered as seven entries.
func sourceKey(chipURL string) string {
	if i := strings.IndexByte(chipURL, '#'); i >= 0 {
		return chipURL[:i]
	}
	return chipURL
}

// SearchPage holds search results.
//
// LocationGroups feeds the same scope picker the homepage uses, so the location
// a search was run under can be changed from the results rather than only from
// the page the search started on.
type SearchPage struct {
	Query            string
	JurisdictionSlug string
	JurisdictionName string
	LocationGroups   []StateGroup
	Results          []store.SearchResult
}

// SitePage is one prose page edited as site copy: /about, /editorial,
// /privacy, /support. The text comes from internal/sitecopy (the saved row,
// or the built-in default), rendered from markdown.
type SitePage struct {
	Path        string
	Crumb       string // breadcrumb and <title> label
	Title       string // the h1
	Description string
	BodyHTML    template.HTML
}

// ReportPage is the /report form, where a reader tells us something on the
// site is wrong or an organisation has closed.
//
// The form posts to a Cloudflare Worker rather than to this server, so nothing
// here handles a submission. These fields only build the form: where to send
// it, and what to prefill.
type ReportPage struct {
	FormsURL         string
	TurnstileSiteKey string // empty hides the widget, e.g. in development
	// ErrorMessage is renter-facing text, already resolved from the ?error=
	// code the Worker redirects back with. Empty on a first visit.
	ErrorMessage string
	// PageURL is the site path being reported, carried in from the "Report a
	// problem" link at the foot of a playbook. Empty when the reader arrived
	// from the footer instead, and the form then asks which page they mean.
	PageURL string
	// OrgName prefills the organisation field when the report started from a
	// Local Help entry.
	OrgName string
}

// ContactPage is the /contact form for everything that is not a correction.
type ContactPage struct {
	FormsURL         string
	TurnstileSiteKey string
	ErrorMessage     string
}

// NotFoundPage is the styled 404. Every variant carries the same explanation:
// a person researches and checks every guide before it is published, so
// coverage grows one place and one topic at a time. Which fields are set
// decides the rest of the story:
//
//   - all zero: a plain wrong URL ("we can't find that page")
//   - UncoveredPlace: the URL named a place we have not covered, optionally
//     under a known Parent hub the page can link ("everything we have for
//     Massachusetts")
//   - Place + Topic: a covered place missing this one guide; NearestPath and
//     NearestName link the closest guide up the ancestor chain when one
//     exists, since an ancestor's law applies in the place beneath it
//   - Topic alone: a registry topic with no published guides in this language
//
// The page is always served with a 404 status; the body is helpful, the code
// stays honest so search engines drop the URL.
type NotFoundPage struct {
	Place          store.Jurisdiction
	Topic          store.Topic
	NearestPath    string
	NearestName    string
	UncoveredPlace bool
	Parent         store.Jurisdiction
	// Language is the language of the URL that missed ("en" or "es"), used
	// only to build links back into that language's pages. The chrome stays
	// English like the rest of the non-content pages (ADR-007 D2).
	Language string
}

// ThanksPage confirms a submission. Kind is "report" or "contact" and changes
// only the wording.
type ThanksPage struct {
	Kind string
}

// Reported reports whether the thank-you page is confirming a correction.
func (p ThanksPage) Reported() bool { return p.Kind == "report" }

// AccountPage is /account (ADR-017): the sign-in form when signed out, the
// account when signed in. It is the one page that knows who the reader is,
// and it is served uncached for that reason.
type AccountPage struct {
	SignedIn bool
	Email    string
	// LocationName and LocationSlug are the reader's saved place, empty when
	// none is set.
	LocationName string
	LocationSlug string
	// Notice is reader-facing text resolved from the ?notice= code the
	// previous step redirected with. Empty on a plain visit.
	Notice string
}

// Render dispatches to the correct template based on the concrete page type.
func Render(w io.Writer, page any) error {
	switch p := page.(type) {
	case IndexPage:
		return tmpl.ExecuteTemplate(w, "index.html", p)
	case JurisdictionPage:
		return tmpl.ExecuteTemplate(w, "jurisdiction.html", p)
	case PlaybookPage:
		return tmpl.ExecuteTemplate(w, "playbook.html", p)
	case SearchPage:
		return tmpl.ExecuteTemplate(w, "search.html", p)
	case TermsPage:
		return tmpl.ExecuteTemplate(w, "terms.html", p)
	case ConceptPage:
		return tmpl.ExecuteTemplate(w, "concept.html", p)
	case SitePage:
		return tmpl.ExecuteTemplate(w, "page.html", p)
	case ReportPage:
		return tmpl.ExecuteTemplate(w, "report.html", p)
	case ContactPage:
		return tmpl.ExecuteTemplate(w, "contact.html", p)
	case ThanksPage:
		return tmpl.ExecuteTemplate(w, "thanks.html", p)
	case TopicHubPage:
		return tmpl.ExecuteTemplate(w, "topichub.html", p)
	case LocationsPage:
		return tmpl.ExecuteTemplate(w, "locations.html", p)
	case AuthorsPage:
		return tmpl.ExecuteTemplate(w, "authors.html", p)
	case NotFoundPage:
		return tmpl.ExecuteTemplate(w, "notfound.html", p)
	case AccountPage:
		return tmpl.ExecuteTemplate(w, "account.html", p)
	default:
		return fmt.Errorf("unknown page type %T", page)
	}
}
