package handlers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/nazanindev/defensiverenting/internal/http/handlers"
	"github.com/nazanindev/defensiverenting/internal/store"
	"log/slog"
	"os"
)

// stubStore implements browseStore with in-memory data for handler tests.
type stubStore struct {
	jurisdictions []store.Jurisdiction
	// stateHubs are the states with published statewide playbooks of their
	// own, as ListPublishedStateJurisdictions would report them.
	stateHubs   []store.Jurisdiction
	topics      []store.Topic
	playbook    store.PlaybookWithStatements
	playbookErr error
	// rulesAnswers is what RulesAnswers reports for a rules page.
	rulesAnswers []store.RulesAnswer
	// retired slug -> live slug, for the alias-driven 301s
	jurisdictionAliases map[string]string
	topicAliases        map[string]string

	// otherLangPlaybooks, when non-nil, makes GetPlaybook answer per the
	// requested language (keyed by language code; a miss is store.ErrNotFound)
	// instead of the single playbook/playbookErr every other test in this
	// package relies on regardless of what language is asked. Nil (the zero
	// value) is the pre-existing behavior — only set this in a test that
	// specifically probes language-toggle/hreflang logic.
	otherLangPlaybooks map[string]store.PlaybookWithStatements

	// conceptHubTopics is returned by ConceptHubTopics: concept slug -> the
	// topic hub where that claim is localized (ADR-011 D4, amended).
	conceptHubTopics map[string]string

	// conceptTopics is where each retired /c/ address redirects.
	conceptTopics map[string]string

	// topicCoverage, when non-nil, restricts which jurisdiction IDs
	// GetNearestTopicJurisdiction treats as having a published guide. Nil (the
	// zero value) means every jurisdiction in the stub has one, which keeps
	// the ?j= redirect resolving to the selected city itself, the behavior
	// every pre-existing test relies on.
	topicCoverage map[int64]bool

	// hidden is what HiddenStatements reports: statement id -> the org host
	// that holds it off the live site (ADR-029). Nil hides nothing.
	hidden map[int64]string
}

func (s *stubStore) HiddenStatements(_ context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for _, id := range ids {
		if h, ok := s.hidden[id]; ok {
			out[id] = h
		}
	}
	return out, nil
}

func (s *stubStore) ResolveJurisdictionAlias(_ context.Context, alias string) (store.Jurisdiction, error) {
	live, ok := s.jurisdictionAliases[alias]
	if !ok {
		return store.Jurisdiction{}, store.ErrNotFound
	}
	for _, j := range s.jurisdictions {
		if j.Slug == live {
			return j, nil
		}
	}
	return store.Jurisdiction{Slug: live}, nil
}

func (s *stubStore) ResolveTopicAlias(_ context.Context, alias string) (store.Topic, error) {
	live, ok := s.topicAliases[alias]
	if !ok {
		return store.Topic{}, store.ErrNotFound
	}
	for _, t := range s.topics {
		if t.Slug == live {
			return t, nil
		}
	}
	return store.Topic{Slug: live}, nil
}

func (s *stubStore) ConceptHubTopics(_ context.Context, _ string) (map[string]string, error) {
	return s.conceptHubTopics, nil
}

func (s *stubStore) ConceptTopic(_ context.Context, slug, _ string) (string, error) {
	if topic, ok := s.conceptTopics[slug]; ok {
		return topic, nil
	}
	return "", store.ErrNotFound
}

func (s *stubStore) RulesAnswers(context.Context, int64, string, string, bool) ([]store.RulesAnswer, error) {
	return s.rulesAnswers, nil
}

func (s *stubStore) ListPublishedCityJurisdictions(_ context.Context) ([]store.Jurisdiction, error) {
	return s.jurisdictions, nil
}

// stateHubs backs ListPublishedStateJurisdictions: only states with published
// statewide pages of their own belong here, mirroring the real query.
func (s *stubStore) ListPublishedStateJurisdictions(_ context.Context) ([]store.Jurisdiction, error) {
	return s.stateHubs, nil
}

func (s *stubStore) ListPublishedHubJurisdictions(_ context.Context) ([]store.Jurisdiction, error) {
	return s.jurisdictions, nil
}

func (s *stubStore) GetNearestTopicJurisdiction(_ context.Context, jurisdictionID, _ int64, _ string) (store.Jurisdiction, error) {
	byID := make(map[int64]store.Jurisdiction, len(s.jurisdictions))
	for _, j := range s.jurisdictions {
		byID[j.ID] = j
	}
	j, ok := byID[jurisdictionID]
	for ok {
		if s.topicCoverage == nil || s.topicCoverage[j.ID] {
			return j, nil
		}
		if j.ParentID == nil {
			break
		}
		j, ok = byID[*j.ParentID]
	}
	return store.Jurisdiction{}, store.ErrNotFound
}

func (s *stubStore) ListNearestTopicGuides(ctx context.Context, jurisdictionID int64, lang string) ([]store.TopicGuide, error) {
	var out []store.TopicGuide
	for _, t := range s.topics {
		if j, err := s.GetNearestTopicJurisdiction(ctx, jurisdictionID, t.ID, lang); err == nil {
			out = append(out, store.TopicGuide{Topic: t, Jurisdiction: j})
		}
	}
	return out, nil
}

func (s *stubStore) ListPublishedChildCities(_ context.Context, parentID int64) ([]store.Jurisdiction, error) {
	var out []store.Jurisdiction
	for _, j := range s.jurisdictions {
		if j.Kind == "city" && j.ParentID != nil && *j.ParentID == parentID {
			out = append(out, j)
		}
	}
	return out, nil
}

func (s *stubStore) GetJurisdictionBySlug(_ context.Context, slug string) (store.Jurisdiction, error) {
	for _, j := range s.jurisdictions {
		if j.Slug == slug {
			return j, nil
		}
	}
	return store.Jurisdiction{}, store.ErrNotFound
}

func (s *stubStore) ListTopicsByJurisdiction(_ context.Context, _ int64, _ string) ([]store.Topic, error) {
	return s.topics, nil
}

func (s *stubStore) GetPlaybook(_ context.Context, _, _, lang string) (store.PlaybookWithStatements, error) {
	if s.otherLangPlaybooks != nil {
		pb, ok := s.otherLangPlaybooks[lang]
		if !ok {
			return store.PlaybookWithStatements{}, store.ErrNotFound
		}
		return pb, nil
	}
	return s.playbook, s.playbookErr
}

func (s *stubStore) GetTopicBySlug(_ context.Context, slug string) (store.Topic, error) {
	for _, t := range s.topics {
		if t.Slug == slug {
			return t, nil
		}
	}
	return store.Topic{}, store.ErrNotFound
}

func (s *stubStore) ListPublishedTopics(_ context.Context, _ string) ([]store.Topic, error) {
	return s.topics, nil
}

func (s *stubStore) ListJurisdictionsByTopic(_ context.Context, _ int64, _ string) ([]store.Jurisdiction, error) {
	return s.jurisdictions, nil
}

func logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, nil))
}

// The homepage reaches every covered city through the location scope rather
// than a link per city. See TestIndex_citiesAreScopeOptionsNotCards for the
// shape that assertion depends on.
func TestIndexHandler_offersJurisdictionAsScope(t *testing.T) {
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{
			{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts", ParentName: "Massachusetts"},
		},
	}
	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<option value="boston">Boston</option>`) {
		t.Error("homepage should offer Boston as a location scope option")
	}
}

func TestJurisdictionHandler_notFound(t *testing.T) {
	stub := &stubStore{}
	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())

	req := httptest.NewRequest(http.MethodGet, "/j/nowhere", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestPlaybookHandler_citationChips(t *testing.T) {
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts"}},
		topics:        []store.Topic{{ID: 1, Slug: "heat-not-working", Name: "Heat Not Working"}},
		playbook: store.PlaybookWithStatements{
			Playbook: store.Playbook{
				ID: 1, Title: "Heat Not Working",
				Slug: "heat-not-working", Language: "en",
			},
			Jurisdiction: store.Jurisdiction{Name: "Boston", Slug: "boston"},
			Topic:        store.Topic{Name: "Heat Not Working", Slug: "heat-not-working"},
			Statements: []store.CitedStatement{
				{
					ID:     1,
					BodyMD: "Massachusetts requires heat of at least 68°F.",
					Citations: []store.CitationWithSource{
						{
							SourceID:   1,
							SourceURL:  "https://www.mass.gov/regulations/105-CMR-41000",
							Publisher:  "Massachusetts DPH",
							SourceKind: "regulation",
							Locator:    "§ 410.200",
						},
					},
				},
			},
		},
	}

	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())

	req := httptest.NewRequest(http.MethodGet, "/j/massachusetts/boston/heat-not-working", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Massachusetts DPH") {
		t.Error("response should contain citation publisher")
	}
	if !strings.Contains(body, "105-CMR") {
		t.Error("response should contain citation URL fragment")
	}
}

// Two citations of the same document are one link on the page: a chip goes to
// the source, not to a line in it, so a second chip for the same source would
// be the same link twice. The first citation keeps the chip; both stay stored.
func TestPlaybookHandler_oneChipPerSource(t *testing.T) {
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts"}},
		topics:        []store.Topic{{ID: 1, Slug: "heat-not-working", Name: "Heat Not Working"}},
		playbook: store.PlaybookWithStatements{
			Playbook:     store.Playbook{ID: 1, Title: "Heat Not Working", Slug: "heat-not-working", Language: "en"},
			Jurisdiction: store.Jurisdiction{Name: "Boston", Slug: "boston"},
			Topic:        store.Topic{Name: "Heat Not Working", Slug: "heat-not-working"},
			Statements: []store.CitedStatement{{
				ID:     1,
				BodyMD: "Massachusetts requires heat of at least 68°F.",
				Citations: []store.CitationWithSource{
					{SourceID: 1, SourceURL: "https://www.mass.gov/regulations/105-CMR-41000", Publisher: "Massachusetts DPH", SourceKind: "regulation", Locator: "§ 410.200"},
					{SourceID: 1, SourceURL: "https://www.mass.gov/regulations/105-CMR-41000", Publisher: "Massachusetts DPH", SourceKind: "regulation", Locator: "§ 410.201"},
					{SourceID: 2, SourceURL: "https://www.boston.gov/heat", Publisher: "City of Boston", SourceKind: "gov_guidance"},
				},
			}},
		},
	}

	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())
	req := httptest.NewRequest(http.MethodGet, "/j/massachusetts/boston/heat-not-working", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	body := rec.Body.String()
	if got := strings.Count(body, `href="https://www.mass.gov/regulations/105-CMR-41000`); got != 1 {
		t.Errorf("same source cited twice rendered %d chips, want 1", got)
	}
	if !strings.Contains(body, "§ 410.200") {
		t.Error("the first citation's locator should be the one shown")
	}
	if strings.Contains(body, "§ 410.201") {
		t.Error("the second citation of the same source should not render a chip")
	}
	if !strings.Contains(body, "City of Boston") {
		t.Error("a different source still gets its own chip")
	}
}

func TestPlaybookHandler_playbookNotFound(t *testing.T) {
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts"}},
		playbookErr:   store.ErrNotFound,
	}
	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())

	req := httptest.NewRequest(http.MethodGet, "/j/massachusetts/boston/no-such-topic", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// localHelpStub serves a Boston playbook whose city publishes the topics given.
func localHelpStub(publishedTopics []store.Topic, viewing store.Topic) *stubStore {
	return &stubStore{
		jurisdictions: []store.Jurisdiction{{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts"}},
		topics:        publishedTopics,
		playbook: store.PlaybookWithStatements{
			Playbook: store.Playbook{ID: 1, Title: viewing.Name, Slug: viewing.Slug, Language: "en"},
			// Kind matters: Path() emits the state segment only for a city, so a
			// fixture without it silently produces the pre-hierarchy flat URL.
			Jurisdiction: store.Jurisdiction{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts"},
			Topic:        viewing,
			Statements: []store.CitedStatement{{
				ID: 1, BodyMD: "A claim.",
				Citations: []store.CitationWithSource{{
					SourceID: 1, SourceURL: "https://example.gov/law",
					Publisher: "Example", SourceKind: "statute", Locator: "§ 1",
				}},
			}},
		},
	}
}

func getPlaybookBody(t *testing.T, stub *stubStore, path string) string {
	t.Helper()
	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	return rec.Body.String()
}

var (
	evictionTopic  = store.Topic{ID: 1, Slug: "eviction-defense", Name: "Eviction"}
	localHelpTopic = store.Topic{ID: 2, Slug: "resource-directory", Name: "Local Help"}
)

// Someone reading about eviction may need a phone number more than the next
// paragraph of law, so the link sits above the guide rather than among the
// sibling-topic links at the foot.
func TestPlaybookHandler_linksToLocalHelpWhenTheCityHasOne(t *testing.T) {
	body := getPlaybookBody(t,
		localHelpStub([]store.Topic{evictionTopic, localHelpTopic}, evictionTopic),
		"/j/massachusetts/boston/eviction-defense")

	if !strings.Contains(body, `href="/j/massachusetts/boston/resource-directory"`) {
		t.Error("no link to the city's Local Help page")
	}
	if !strings.Contains(body, "Find free legal and rent help") {
		t.Error("the legal note should link to Local Help")
	}
	// The generic dead-end sentence is replaced by the real link, not doubled up.
	if strings.Contains(body, "legal aid office with free lawyers") {
		t.Error("the generic 'legal aid office with free lawyers' should give way to the link")
	}
}

// A link to a page that does not exist is worse than no link, so the bar only
// renders off the city's own published-topic list.
func TestPlaybookHandler_noLocalHelpLinkWhenTheCityHasNone(t *testing.T) {
	body := getPlaybookBody(t,
		localHelpStub([]store.Topic{evictionTopic}, evictionTopic),
		"/j/massachusetts/boston/eviction-defense")

	if strings.Contains(body, "Find free legal and rent help") {
		t.Error("a city with no Local Help page must not get the Local Help link")
	}
	if !strings.Contains(body, "legal aid office with free lawyers") {
		t.Error("without a link, the generic fallback sentence should remain")
	}
}

func TestPlaybookHandler_localHelpPageDoesNotLinkToItself(t *testing.T) {
	body := getPlaybookBody(t,
		localHelpStub([]store.Topic{evictionTopic, localHelpTopic}, localHelpTopic),
		"/j/massachusetts/boston/resource-directory")

	if strings.Contains(body, "Find free legal and rent help") {
		t.Error("the Local Help page must not link to itself")
	}
}

// A national statement tagged with a concept renders its anchor and points
// the reader at the topic page where the claim is localized (ADR-011 D4).
// The link renders only when the claim is localized somewhere. A
// statement referencing a whole topic (D7) instead links to that topic's hub
// with the full-guides line. A statement with neither gets no link.
func TestPlaybookHandler_nationalStatementTagLinks(t *testing.T) {
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{
			{ID: 9, Kind: "country", Name: "United States", Slug: "united-states"},
			{ID: 2, Kind: "state", Name: "Massachusetts", Slug: "massachusetts"},
		},
		topics: []store.Topic{
			{ID: 4, Slug: "security-deposits", Name: "Security Deposits"},
			{ID: 5, Slug: "repairs-and-habitability", Name: "Repairs and Unsafe Conditions"},
		},
		conceptHubTopics: map[string]string{"retaliation-protection": "security-deposits"},
		playbook: store.PlaybookWithStatements{
			Playbook:     store.Playbook{ID: 1, Title: "Security Deposits", Slug: "security-deposits", Language: "en"},
			Jurisdiction: store.Jurisdiction{ID: 9, Kind: "country", Name: "United States", Slug: "united-states"},
			Topic:        store.Topic{ID: 4, Name: "Security Deposits", Slug: "security-deposits"},
			Statements: []store.CitedStatement{
				{
					ID:          1,
					BodyMD:      "Your landlord cannot punish you for using your rights.",
					ConceptSlug: "retaliation-protection",
					Citations: []store.CitationWithSource{{
						SourceID: 1, SourceURL: "https://example.gov/law", Publisher: "HUD", SourceKind: "gov_guidance",
					}},
				},
				{
					ID:           2,
					BodyMD:       "Your home must be safe and fit to live in.",
					TopicRefSlug: "repairs-and-habitability",
					TopicRefName: "Repairs and Unsafe Conditions",
					Citations: []store.CitationWithSource{{
						SourceID: 1, SourceURL: "https://example.gov/law", Publisher: "HUD", SourceKind: "gov_guidance",
					}},
				},
			},
		},
	}

	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())

	req := httptest.NewRequest(http.MethodGet, "/j/united-states/security-deposits", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `id="retaliation-protection"`) {
		t.Error("concept-tagged statement must render its concept slug as an anchor")
	}
	if !strings.Contains(body, `href="/t/security-deposits"`) {
		t.Error("concept-tagged national statement must link to the topic page that localizes it")
	}
	if !strings.Contains(body, `href="/t/repairs-and-habitability"`) {
		t.Error("topic-referencing statement must link to the referenced topic's hub")
	}
	if !strings.Contains(body, "We have full guides on this.") {
		t.Error("topic-referencing statement must render the full-guides line")
	}
}

// The per-statement trust line is an attestation, so it renders fully earned
// or not at all: every non-editorial citation confirmed live, dated by the
// stalest confirmation. A statement with one unconfirmed quote shows nothing.
func TestPlaybookHandler_statementTrustLine(t *testing.T) {
	older := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts"}},
		topics:        []store.Topic{{ID: 1, Slug: "security-deposits", Name: "Security Deposits"}},
		playbook: store.PlaybookWithStatements{
			Playbook:     store.Playbook{ID: 1, Title: "T", Slug: "security-deposits", Language: "en"},
			Jurisdiction: store.Jurisdiction{Name: "Boston", Slug: "boston"},
			Topic:        store.Topic{Name: "Security Deposits", Slug: "security-deposits"},
			Statements: []store.CitedStatement{
				{
					ID: 1, BodyMD: "Fully confirmed statement.",
					Citations: []store.CitationWithSource{
						{SourceID: 1, SourceURL: "https://a.gov", Publisher: "A", SourceKind: "statute", CheckedAt: &newer},
						{SourceID: 2, SourceURL: "https://b.gov", Publisher: "B", SourceKind: "statute", CheckedAt: &older},
					},
				},
				{
					ID: 2, BodyMD: "Partially confirmed statement.",
					Citations: []store.CitationWithSource{
						{SourceID: 3, SourceURL: "https://c.gov", Publisher: "C", SourceKind: "statute"},
					},
				},
			},
		},
	}

	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())
	req := httptest.NewRequest(http.MethodGet, "/j/massachusetts/boston/security-deposits", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	// ADR-031 D3: one date for the page, in the byline, and only when every
	// statement has earned it. One unconfirmed quote means no date at all.
	body := rec.Body.String()
	if strings.Contains(strings.ToLower(body), "sources checked") {
		t.Error("a page with an unconfirmed quote must show no sources-checked date")
	}

	stub.playbook.Statements = stub.playbook.Statements[:1]
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/j/massachusetts/boston/security-deposits", nil))
	body = rec.Body.String()
	if !strings.Contains(body, "Sources checked August 1, 2026") {
		t.Error("a fully confirmed page must show one date, its stalest confirmation")
	}
	if got := strings.Count(strings.ToLower(body), "sources checked"); got != 1 {
		t.Errorf("sources-checked date rendered %d times, want exactly 1, in the byline", got)
	}
}

// The concept pages came down (ADR-020). An old address goes to the topic page
// that covers the concept, with the reader's place when it is a real one.
func TestConceptRedirect(t *testing.T) {
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{{ID: 1, Kind: "state", Name: "Ohio", Slug: "ohio"}},
		conceptTopics: map[string]string{"deposit-cap": "security-deposits"},
	}
	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())
	for _, c := range []struct {
		path, to string
		code     int
	}{
		{"/c/deposit-cap", "/t/security-deposits", http.StatusMovedPermanently},
		{"/c/deposit-cap?j=ohio", "/t/security-deposits?j=ohio", http.StatusMovedPermanently},
		{"/c/deposit-cap?j=nowhere", "/t/security-deposits", http.StatusMovedPermanently},
		{"/c/no-such-term", "", http.StatusNotFound},
		{"/terms", "/", http.StatusMovedPermanently},
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if rec.Code != c.code || rec.Header().Get("Location") != c.to {
			t.Errorf("%s: got %d to %q, want %d to %q", c.path, rec.Code, rec.Header().Get("Location"), c.code, c.to)
		}
	}
}

// Statements may share a concept tag, but an HTML id must be unique: the
// first tagged statement owns the anchor and later ones render without it.
func TestPlaybookHandler_sharedConceptAnchorsOnce(t *testing.T) {
	stub := &stubStore{
		jurisdictions: []store.Jurisdiction{{ID: 1, Kind: "city", Name: "Boston", Slug: "boston", ParentSlug: "massachusetts"}},
		topics:        []store.Topic{{ID: 1, Slug: "security-deposits", Name: "Security Deposits"}},
		playbook: store.PlaybookWithStatements{
			Playbook:     store.Playbook{ID: 1, Title: "T", Slug: "security-deposits", Language: "en"},
			Jurisdiction: store.Jurisdiction{Name: "Boston", Slug: "boston"},
			Topic:        store.Topic{Name: "Security Deposits", Slug: "security-deposits"},
			Statements: []store.CitedStatement{
				{
					ID: 1, BodyMD: "Deposits come back in 30 days.", ConceptSlug: "deposit-return-deadline",
					Citations: []store.CitationWithSource{{SourceID: 1, SourceURL: "https://a.gov", Publisher: "A", SourceKind: "statute"}},
				},
				{
					ID: 2, BodyMD: "The clock starts at key handback.", ConceptSlug: "deposit-return-deadline",
					Citations: []store.CitationWithSource{{SourceID: 1, SourceURL: "https://a.gov", Publisher: "A", SourceKind: "statute"}},
				},
			},
		},
	}
	r := chi.NewRouter()
	handlers.Browse(r, stub, logger())
	req := httptest.NewRequest(http.MethodGet, "/j/massachusetts/boston/security-deposits", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if got := strings.Count(rec.Body.String(), `id="deposit-return-deadline"`); got != 1 {
		t.Errorf("anchor rendered %d times, want exactly 1", got)
	}
}
