// Package drafting is the shared tool layer for AI-assisted playbook drafting.
// It holds the research + draft operations (find sources, fetch source text,
// save a draft playbook) as plain-Go methods with no dependency on any specific
// front-end. Two adapters wrap it: internal/mcpserver exposes it as MCP tools
// (for Claude Code), and cmd/draft drives it from an Anthropic API tool-use loop
// (the production worker).
//
// The trust anchor lives here: SaveDraft rejects any citation whose quote is not
// a verbatim (whitespace-normalized) substring of the text FetchSource fetched,
// so a fabricated citation cannot be saved. There is no publish operation — every
// write is status="draft".
package drafting

import (
	"errors"
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/nazanindev/defensiverenting/internal/store"
	"github.com/nazanindev/defensiverenting/internal/voice"
)

const draftLanguage = "en"

// Toolbelt bundles the dependencies the drafting operations share.
type Toolbelt struct {
	db          store.Store
	cache       *fetchCache
	fetch       func(url string) (Receipt, error) // overridable in tests
	extract     textExtractor
	archiveBase string                           // Internet Archive fallback prefix, overridable in tests
	render      func(url string) (string, error) // headless-render fallback, overridable in tests; nil skips the tier
}

// New builds a Toolbelt backed by a store, an HTTP fetcher, and the default
// HTML→text extractor.
func New(db store.Store) *Toolbelt {
	tb := &Toolbelt{db: db, cache: newFetchCache(), extract: htmlStripper{}, archiveBase: defaultArchiveBase}
	tb.fetch = tb.httpFetch
	tb.render = tb.chromeRender
	return tb
}

// RejectionError is an agent-visible, fixable failure (bad input, failed
// guardrail). Adapters surface its message to the model rather than treating it
// as a hard error, so the agent can correct and retry.
type RejectionError struct{ Msg string }

func (e *RejectionError) Error() string { return e.Msg }

func reject(format string, args ...any) error {
	return &RejectionError{Msg: fmt.Sprintf(format, args...)}
}

// ---- fetch cache -----------------------------------------------------------

// fetchCache stores the receipt of every URL fetched this session, keyed by
// URL. SaveDraft checks citation quotes against these entries, and the
// receipt's tier decides whether a match may be recorded as a confirmation.
type fetchCache struct {
	mu sync.Mutex
	m  map[string]Receipt
}

func newFetchCache() *fetchCache { return &fetchCache{m: map[string]Receipt{}} }

func (c *fetchCache) put(url string, r Receipt) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[url] = r
}

func (c *fetchCache) get(url string) (Receipt, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.m[url]
	return r, ok
}

// ---- HTTP fetch + text extraction ------------------------------------------

const (
	fetchTimeout  = 20 * time.Second
	maxBodyBytes  = 8 << 20 // 8 MiB read cap
	maxReturnRune = 60_000  // truncate the text returned to the agent (full text is still cached)
	userAgent     = "defensiverenting-drafting/0.1 (+https://defensiverenting.com)"
	// browserAgent is the last try at a host that refuses both our name and
	// Go's default with 403 (decided 2026-12-05). Tennessee's acts site
	// serves its public chapters only to a browser's name.
	browserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"

	// defaultArchiveBase is the Internet Archive's newest-snapshot endpoint;
	// the id_ flag returns the original page without archive chrome.
	defaultArchiveBase = "https://web.archive.org/web/2id_/"

	// minUsableChars is the least extracted text a page can have and still be
	// quotable. Below it, the fetch is treated as blocked (a JS-only shell or
	// a bot-block page) and the archive fallback kicks in. JS shells carry up
	// to ~1.5k chars of nav text, so this sits above that; a legitimately
	// short page just falls back to its direct text when the archive is no
	// richer.
	minUsableChars = 2000
)

// httpFetch reads a source in three tiers: a direct static fetch; if that
// fails or returns a page too thin to quote from (JS-only shells, Cloudflare
// blocks), a headless-Chrome render of the same live URL; and if that also
// fails or is unavailable (no local Chrome), the newest Internet Archive
// snapshot. The render tier is tried before the archive because it reflects
// current law, where a snapshot may be stale. The citation always points at
// the original URL; the Receipt records which tier and extractor supplied
// the text so the agent, the checker and the human reviewer can see how it
// was obtained.
func (tb *Toolbelt) httpFetch(url string) (Receipt, error) {
	direct, err := tb.fetchDirect(url, TierDirect)
	if err == nil && !direct.Thin {
		return direct, nil
	}
	rendered, haveRender := tb.renderTier(url)
	if haveRender && !rendered.Thin {
		return rendered, nil
	}
	archive, aerr := tb.fetchDirect(tb.archiveBase+url, TierArchive)
	if aerr == nil && !archive.Thin {
		archive.URL = url
		return archive, nil
	}
	if haveRender {
		return rendered, nil // thin too, but a rendered section beats a script shell
	}
	if err == nil {
		return direct, nil // direct was thin, but neither fallback was better
	}
	return Receipt{}, err
}

// renderGate serialises headless renders across every Toolbelt in the
// process; see renderTier.
var renderGate sync.Mutex

// renderTier runs the headless-render fallback when one is configured. ok
// means a page rendered; the receipt says whether the text is thin. A thin
// render still beats a thin direct fetch: on a script-driven statute page
// the direct body is a shell and the render is the section, which may be
// short. Callers return a thin render last, never a shell over it.
// reports whether it produced a page worth quoting from.
func (tb *Toolbelt) renderTier(url string) (Receipt, bool) {
	if tb.render == nil {
		return Receipt{}, false
	}
	// One headless Chrome at a time. Each render launches a browser, and the
	// authoring machine has 512 MB; a check run fetching several sources at
	// once (sourcecheck.Run) may overlap its direct fetches freely but must
	// queue here.
	if store.PersonReadSource(url) {
		return Receipt{}, false
	}
	renderGate.Lock()
	defer renderGate.Unlock()
	rtext, rerr := tb.render(url)
	if rerr != nil {
		return Receipt{}, false
	}
	r := newReceipt(url, rtext, TierRender, ExtractorRender)
	return r, true
}

// FetchRaw performs one GET and returns the status and the body as served,
// with the same tries at a refusing host as fetchDirect. It is for pages
// read for their links or their markup (a legislature's list of acts), not
// for a source's words. It refuses a source no command may fetch.
func FetchRaw(url string) (int, []byte, error) {
	if store.PersonReadSource(url) {
		return 0, nil, ErrPersonRead
	}
	status, _, body, err := get(url, userAgent)
	if err != nil {
		return 0, nil, err
	}
	for _, ua := range []string{"", browserAgent} {
		if status != http.StatusForbidden {
			break
		}
		if s2, _, b2, err2 := get(url, ua); err2 == nil {
			status, body = s2, b2
		}
	}
	return status, body, nil
}

// TextOf turns a served document into its words: PDF extraction for a PDF,
// HTML stripping otherwise.
func TextOf(body []byte) (string, error) {
	if isPDF("", body) {
		text, _, err := pdfExtract(body)
		return text, err
	}
	return htmlStripper{}.extract(decodeHTML(body)), nil
}

// ErrPersonRead is returned for a source no command may fetch: a state code
// published only on a site whose terms do not allow software to read it
// (ADR-038). A person reads it in a browser.
var ErrPersonRead = errors.New("this site's terms do not allow software to read it; a person reads it in a browser")

// fetchDirect performs one GET and extracts readable text: PDF extraction for
// PDF responses, HTML stripping otherwise. Non-2xx statuses are errors. tier
// labels the receipt: the same GET serves the direct tier and the archive
// tier, which differ only in what the URL points at.
func (tb *Toolbelt) fetchDirect(url, tier string) (Receipt, error) {
	if store.PersonReadSource(strings.TrimPrefix(url, tb.archiveBase)) {
		return Receipt{}, ErrPersonRead
	}
	status, ctype, body, err := get(url, userAgent)
	if err != nil {
		return Receipt{}, err
	}
	// Some government hosts answer our named user agent with 403 but serve
	// Go's default one (mass.gov serves its regulation PDFs this way). One
	// retry without our header is still a plain request, not a browser
	// disguise; a host that blocks both falls through to the render tier.
	if status == http.StatusForbidden {
		if s2, c2, b2, err2 := get(url, ""); err2 == nil {
			status, ctype, body = s2, c2, b2
		}
	}
	if status == http.StatusForbidden {
		if s3, c3, b3, err3 := get(url, browserAgent); err3 == nil {
			status, ctype, body = s3, c3, b3
		}
	}
	if status < 200 || status > 299 {
		return Receipt{}, fmt.Errorf("status %d", status)
	}
	if isPDF(ctype, body) {
		text, extractor, err := pdfExtract(body)
		if err != nil {
			return Receipt{}, err
		}
		return newReceipt(url, text, tier, extractor), nil
	}
	return newReceipt(url, tb.extract.extract(decodeHTML(body)), tier, ExtractorHTML), nil
}

// decodeHTML returns an HTML body as UTF-8 text. A body that is not valid
// UTF-8 is read as Windows-1252, the fallback browsers use: the Nevada
// Legislature serves its NRS chapters that way, and reading those bytes as
// UTF-8 turned every curly quote into U+FFFD, so quotes stopped matching.
func decodeHTML(body []byte) string {
	if utf8.Valid(body) {
		return string(body)
	}
	if out, err := charmap.Windows1252.NewDecoder().Bytes(body); err == nil {
		return string(out)
	}
	return string(body)
}

// get performs one GET and returns the status, content type and body. An
// empty ua leaves Go's default User-Agent in place.
func get(url, ua string) (int, string, []byte, error) {
	// context.Background rather than a caller's context: fetchDirect is reached
	// through FetchExtract, whose signature carries no context, so there is no
	// real one to thread yet. Making that explicit beats an implicit nil.
	// Threading a context from sourcecheck.Run would let a long check be
	// cancelled and is worth doing separately.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return 0, "", nil, err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	resp, err := fetchClient(fetchTimeout).Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return 0, "", nil, err
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), body, nil
}

// FetchExtract fetches a URL and returns its extracted readable text using the
// same direct HTTP fetch + extraction pipeline as the drafting tools, falling
// back to a headless-Chrome render when the direct fetch is blocked (a
// Cloudflare-style 403) or too thin to quote from (a JS-only shell) — the same
// class of problem httpFetch's render tier solves for fetch_source. It never
// falls back to the Internet Archive, unlike httpFetch: the source-change
// checker compares cited quotes against this text to detect upstream drift,
// and the quote verifier checks a reviewer's pasted text against it, so both
// need the live page, not a snapshot that could be stale.
//
// The receipt says what came back. A thin receipt (Readable() false) is the
// live page answering with a script shell or a bot-check interstitial, and
// callers must treat a quote missing from it as "could not check here".
func FetchExtract(url string) (Receipt, error) {
	tb := &Toolbelt{extract: htmlStripper{}}
	tb.render = tb.chromeRender
	return tb.fetchNoArchive(url)
}

// fetchNoArchive is httpFetch without the archive tier: direct fetch, then a
// headless render if that's blocked or too thin. Split out so FetchExtract's
// render fallback is testable without a real Chrome (see fetch_test.go).
func (tb *Toolbelt) fetchNoArchive(url string) (Receipt, error) {
	direct, err := tb.fetchDirect(url, TierDirect)
	if err == nil && !direct.Thin {
		return direct, nil
	}
	if r, ok := tb.renderTier(url); ok {
		return r, nil // even thin: a rendered section beats a script shell
	}
	if err == nil {
		return direct, nil // direct was thin and nothing rendered; the receipt says so
	}
	return Receipt{}, err
}

// textExtractor turns a fetched document body into readable text. Kept behind an
// interface so a sturdier extractor (readability, PDF) can swap in later.
type textExtractor interface {
	extract(body string) string
}

type htmlStripper struct{}

var (
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	// Struck text is words a bill deletes from the law. Mississippi bill
	// pages mark deletions with <s>; kept as plain text, a quote could carry
	// words that are no longer law. Underlined additions stay.
	reStruck = regexp.MustCompile(`(?is)<(s|strike|del)(\s[^>]*)?>.*?</(s|strike|del)\s*>`)
	reBlockTag    = regexp.MustCompile(`(?i)</?(p|div|br|li|tr|h[1-6]|section|article|ul|ol|table|thead|tbody|blockquote|header|footer)[^>]*>`)
	reAnyTag      = regexp.MustCompile(`<[^>]+>`)
	reInlineWS    = regexp.MustCompile(`[ \t\f\v]+`)
	reBlankLines  = regexp.MustCompile(`\n{3,}`)
)

func (htmlStripper) extract(body string) string {
	s := reScriptStyle.ReplaceAllString(body, " ")
	s = reStruck.ReplaceAllString(s, "")
	s = reBlockTag.ReplaceAllString(s, "\n")
	s = reAnyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = strings.TrimSpace(reInlineWS.ReplaceAllString(ln, " "))
	}
	s = strings.Join(lines, "\n")
	s = reBlankLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// QuoteAppearsIn reports whether quote is present verbatim in text.
//
// This is the verbatim check itself, exported because two callers now need it:
// save_draft_playbook, which verifies what the drafting agent produced, and the
// authoring form, which verifies a quote a reviewer pasted by hand. A second
// implementation would be a second thing to keep in step, and this codebase has
// already been bitten twice by a guardrail existing in more than one place.
//
// Matching is whitespace-insensitive in two directions. See normalizeForMatch
// and stripAllWS; the requirement that every word appear in order is
// unchanged either way. Typography is folded first (FoldTypography): a curly
// apostrophe, a straight one, or none at all read as the same word, and so
// do the dash variants. Two of the drift items the checker filed in
// September were "tenants" against "tenant’s", which is not the law changing.
//
// A quote may also run across a page break of a PDF. The extractor then puts
// the page's running header or footer ("Oklahoma Statutes - Title 41.
// Landlord and Tenant   Page 23") between two lines of the same sentence.
// When the plain match fails, the text is matched again with those lines
// taken out (see dropPageFurniture). Only a line that repeats down the
// document with a page number is taken out, so the words of the law and
// their order are still what is matched.
func QuoteAppearsIn(text, quote string) bool {
	text, quote = FoldTypography(text), FoldTypography(quote)
	if strings.Contains(normalizeForMatch(text), normalizeForMatch(quote)) ||
		strings.Contains(stripAllWS(text), stripAllWS(quote)) {
		return true
	}
	bare := dropPageFurniture(text)
	if bare == text {
		return false
	}
	return strings.Contains(normalizeForMatch(bare), normalizeForMatch(quote)) ||
		strings.Contains(stripAllWS(bare), stripAllWS(quote))
}

// rePageLine is a line that ends in a page number: "Title 41   Page 23",
// "Page 4 of 60".
var rePageLine = regexp.MustCompile(`^(.*?)\s*\bPage\s+\d+(\s+of\s+\d+)?\s*$`)

// dropPageFurniture removes the running header or footer of a paginated
// document: a line that ends in a page number and whose other words appear
// on at least three such lines. A single line that happens to end in
// "Page 3" stays, since nothing repeats it. Form feeds go too.
func dropPageFurniture(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\f", "\n"), "\n")
	seen := map[string]int{}
	label := make([]string, len(lines))
	for i, ln := range lines {
		m := rePageLine.FindStringSubmatch(strings.TrimSpace(ln))
		if m == nil {
			continue
		}
		label[i] = "p|" + normalizeForMatch(m[1])
		seen[label[i]]++
	}
	out := lines[:0:0]
	dropped := false
	for i, ln := range lines {
		if label[i] != "" && seen[label[i]] >= 3 {
			dropped = true
			continue
		}
		out = append(out, ln)
	}
	if !dropped {
		return text
	}
	return strings.Join(out, "\n")
}

// FoldTypography removes the punctuation that extractors and editors change
// without changing the words: apostrophes and quotation marks in every
// style are dropped, and every dash becomes a hyphen. The words and their
// order are untouched, so a match after folding is still the same text.
//
// The C1 controls U+0091 to U+0097 are the Windows-1252 quotes and dashes
// as pdftotext passes them through from a PDF whose font encoding it could
// not resolve; the Beacon tenants' rights PDF writes "tenant\x92s".
func FoldTypography(s string) string {
	if !strings.ContainsAny(s, "'’‘`´\"“”„–—‐\u0091\u0092\u0093\u0094\u0096\u0097") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\'', '’', '‘', '`', '´', '"', '“', '”', '„', '\u0091', '\u0092', '\u0093', '\u0094':
		case '–', '—', '‐', '\u0096', '\u0097':
			b.WriteRune('-')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// normalizeForMatch collapses all runs of whitespace (including newlines) to a
// single space, so the verbatim check is robust to layout differences between
// the fetched text and the agent's quote while still requiring the exact words.
func normalizeForMatch(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// stripAllWS removes all whitespace. Some PDFs encode word spacing purely via
// glyph positioning, so their extracted text arrives with words fused together
// ("THELANDLORDANDTENANTACT"). Comparing with whitespace removed lets a
// normally-spaced quote match such text while still requiring every character
// in order — the verbatim invariant is unchanged.
func stripAllWS(s string) string {
	return strings.Join(strings.Fields(s), "")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

var validKinds = map[string]bool{
	"statute": true, "regulation": true, "gov_guidance": true,
	"nonprofit": true, "editorial": true, "court_ruling": true,
}

func defaultKind(k string) string {
	if validKinds[k] {
		return k
	}
	return "gov_guidance"
}

// validPageKinds mirrors the CHECK constraint on playbooks.page_kind.
var validPageKinds = map[string]bool{
	"playbook": true, "directory": true, "faq": true, "checklist": true, "rules": true,
}

// localHelpTopic is the topic whose subject is "where to get help": a list of
// organisations rather than an argument about the law. Its display name is
// "Local Help"; the slug is historical.
const localHelpTopic = "resource-directory"

// checkTopicLayout enforces the one pairing the two axes actually constrain.
//
// A topic and a page_kind are independent: the topic is what a page is about,
// the page_kind is how it is laid out, and most combinations are legitimate.
// Migration 000005 put the directory layout on a cant-pay-rent page precisely
// because a list of organisations can answer any subject, so the reverse
// direction is deliberately left open.
//
// The one combination that is always wrong is Local Help laid out as a
// playbook. The playbook layout renders statements as a numbered argument, so
// a list of organisations comes out as a sequence of legal steps. Nothing
// downstream detects it: the save succeeds, the draft queue shows a normal
// row, and the mistake is only visible as the wrong shape on the live page.
func checkTopicLayout(topicSlug, pageKind string) error {
	if topicSlug == localHelpTopic && pageKind != "directory" {
		return reject("topic %q is the Local Help page, which lists organisations rather than "+
			"explaining law, so it must be saved with page_kind=\"directory\". You sent page_kind=%q, "+
			"which renders the organisations as a numbered legal argument. Note these are separate "+
			"things: the topic is the subject, the page_kind is the layout.",
			topicSlug, pageKind)
	}
	return nil
}

// resolvePageKind defaults to "playbook" and rejects any other unknown value.
//
// Deliberately stricter than defaultKind: a mistyped source kind still cites the
// right document, but a mistyped page_kind silently produces a playbook where a
// directory was meant. That is invisible to the agent, invisible in the draft
// queue, and only shows up as the wrong layout in front of a reader.
func resolvePageKind(k string) (string, error) {
	k = strings.TrimSpace(k)
	if k == "" {
		return "playbook", nil
	}
	if !validPageKinds[k] {
		return "", reject("page_kind %q is not valid. Use \"playbook\" (or omit it), \"directory\" for a list of local organisations and services, \"faq\", \"checklist\", or \"rules\" for a rules topic (ADR-028).", k)
	}
	return k, nil
}

// checkRulesPage enforces what a rules page is (ADR-028 D4): a page on a
// rules topic, laid out as rules, holding one answer per concept homed in
// its situation topic, and only the answers no other page in the place
// already gives. A rules page is a playbook in every other way: the same
// save, loop, stamps and publish gate.
func (tb *Toolbelt) checkRulesPage(ctx context.Context, jur store.Jurisdiction, topic store.Topic, pageKind, lang string, stmts []StatementInput) error {
	isRules := topic.RulesFor != 0
	if isRules != (pageKind == "rules") {
		if isRules {
			return reject("topic %q is a rules topic, so the page must be saved with page_kind=\"rules\"", topic.Slug)
		}
		return reject("page_kind=\"rules\" is only for a rules topic (one ending in -rules). Topic %q is a situation topic", topic.Slug)
	}
	if topic.NationalOnly && jur.Kind != "country" {
		return reject("topic %q is national only: it has one page, on united-states. A state's own rules for it go on a rules page", topic.Slug)
	}
	if !isRules {
		return nil
	}
	concepts, err := tb.db.ListConcepts(ctx)
	if err != nil {
		return err
	}
	home := map[string]bool{}
	var choices []string
	for _, c := range concepts {
		if c.TopicID == topic.RulesFor {
			home[c.Slug] = true
			choices = append(choices, c.Slug)
		}
	}
	seen := map[string]bool{}
	for si, st := range stmts {
		c := strings.TrimSpace(st.Concept)
		if !home[c] {
			return reject("statement %d: every statement on a rules page answers one concept of this topic. Tag it with one of: %s", si+1, strings.Join(choices, ", "))
		}
		if seen[c] {
			return reject("statement %d: concept %q is already answered on this page. A rules page gives one answer per concept; put the rest of the rule in that statement or drop it", si+1, c)
		}
		seen[c] = true
		where, err := tb.db.ConceptAnsweredElsewhere(ctx, jur.ID, topic.ID, c, lang)
		if err != nil {
			return err
		}
		if where != "" {
			return reject("statement %d: concept %q is already answered on %q in this place. The rules page shows that statement from there; do not write a second one", si+1, c, where)
		}
	}
	return nil
}

// ResolveLanguage defaults to English and rejects any code voice has no
// ruleset for, the same closed-registry discipline ADR-005 applies to topic
// and jurisdiction slugs: a typo like "sp" must fail loudly here, rather than
// silently saving under the wrong full-text-search config (see migration
// 000012, lang_regconfig) with no voice lint applied at all.
//
// Exported so cmd/authoring's manual form can apply the identical guardrail
// instead of growing a second copy that could drift from this one.
func ResolveLanguage(lang string) (string, error) {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return draftLanguage, nil
	}
	for _, l := range voice.Supported() {
		if l == lang {
			if !store.LanguageActive(lang) {
				return "", reject("content in %q is deferred (ADR-015): no new pages, drafts, or translations in it until that language is active again. Work in %s.", lang, strings.Join(store.ContentLanguages, ", "))
			}
			return lang, nil
		}
	}
	return "", reject("language %q is not supported. Use one of: %s.", lang, strings.Join(voice.Supported(), ", "))
}

// checkStages refuses a stage the topic does not list (ADR-028 D10): the
// store refuses it too, but here the rejection names the choices.
func checkStages(topic store.Topic, stmts []StatementInput) error {
	ok := map[string]bool{}
	for _, st := range topic.Stages {
		ok[st] = true
	}
	for si, st := range stmts {
		stage := strings.TrimSpace(st.Stage)
		if stage == "" || ok[stage] {
			continue
		}
		if len(topic.Stages) == 0 {
			return reject("statement %d has stage %q, but topic %q has no stage headings. Omit stage", si+1, stage, topic.Slug)
		}
		return reject("statement %d has stage %q, which is not one of topic %q's stages. Copy one exactly: %s",
			si+1, stage, topic.Slug, strings.Join(topic.Stages, " | "))
	}
	return nil
}
