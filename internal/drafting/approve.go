package drafting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nazanindev/defensiverenting/internal/discover"
	"github.com/nazanindev/defensiverenting/internal/store"
)

// QuoteVerdict is what a quote check answers for one citation of a
// replacement being approved: Verified when the live source was read and
// the quote found in it, with the receipt; Overridable when the source
// could not be read at all, so a proposer's own confirmation may stand in.
// Neither set means the source was read and the quote is not there.
type QuoteVerdict struct {
	Verified    bool
	Overridable bool
	// PersonRead says the source is a code only a person reads (ADR-038).
	// The quote is stored unconfirmed and waits for that read.
	PersonRead bool
	Receipt    store.CheckReceipt
}

// QuoteCheck confirms one quote against its source. stmtNo is the
// statement's position on the page, for messages.
type QuoteCheck func(ctx context.Context, stmtNo int, url, quote string) QuoteVerdict

// ApprovalStore is the slice of the store an approval needs.
type ApprovalStore interface {
	GetEditorialSource(ctx context.Context) (store.Source, error)
	AuthorGetPlaybook(ctx context.Context, id int64) (store.PlaybookWithStatements, error)
	UpsertSource(ctx context.Context, p store.UpsertSourceParams) (store.Source, error)
	ApproveProposal(ctx context.Context, p store.ApproveProposalParams) error
}

// ApplyProposal resolves a replacement's sources, checks its quotes, and
// approves it under an actor's name: the one path an approval takes,
// whether a person clicks Apply on the queue or the statement card, or the
// review agent decides by rule (ADR-021). body overrides the proposed text
// when a reviewer edited it first; note is the decision's record.
//
// Every quote is fetched live. Only when the source cannot be read from
// here does a quote the proposer confirmed in the live page (Checked) go
// through on the proposer's word; a readable page that lacks the quote
// leaves it unverified, and the publish gate says so.
func ApplyProposal(ctx context.Context, pg ApprovalStore, check QuoteCheck, p store.ProposalRow, body, by, note string) error {
	if p.Proposed == nil {
		return fmt.Errorf("proposal #%d carries no replacement", p.ID)
	}
	if body == "" {
		body = p.Proposed.BodyMD
	}
	editorial, err := pg.GetEditorialSource(ctx)
	if err != nil {
		return err
	}
	pw, err := pg.AuthorGetPlaybook(ctx, p.TargetPlaybookID)
	if err != nil {
		return err
	}
	resolve := func(ps store.ProposedStatement, body string) (store.IngestStatementParams, error) {
		return ResolveStatement(ctx, pg, check, ps, body, editorial.ID, &pw.JurisdictionID, p.Position, by, p.ProposedBy)
	}
	stmt, err := resolve(*p.Proposed, body)
	if err != nil {
		return err
	}
	var followers []store.IngestStatementParams
	for i, f := range p.Proposed.Followers {
		fs, err := resolve(f, f.BodyMD)
		if err != nil {
			return fmt.Errorf("follower %d: %w", i+1, err)
		}
		followers = append(followers, fs)
	}
	return pg.ApproveProposal(ctx, store.ApproveProposalParams{
		ID: p.ID, By: by, Statement: stmt, Followers: followers, Note: note,
		Action: p.Proposed.Action, MergeKey: p.Proposed.MergeKey, Order: p.Proposed.Order,
	})
}

// SourceStore is the slice of the store that turns a cited URL into a
// source row.
type SourceStore interface {
	UpsertSource(ctx context.Context, p store.UpsertSourceParams) (store.Source, error)
}

// ResolveStatement turns a statement written with source URLs into the
// form a save takes: each source upserted, each quote fetched live and
// checked. It is the one place a quote is confirmed for an approval or a
// page loop change. by is who is saving; proposedBy is who read the page
// when this machine cannot.
func ResolveStatement(ctx context.Context, pg SourceStore, check QuoteCheck, ps store.ProposedStatement, body string, editorialID int64, jurisdictionID *int64, position int, by, proposedBy string) (store.IngestStatementParams, error) {
	stmt := store.IngestStatementParams{BodyMD: body, ConceptSlug: ps.Concept, TopicRefSlug: ps.TopicRef, Stage: ps.Stage}
	for i, c := range ps.Citations {
		if c.Editorial || c.Kind == "editorial" || strings.TrimSpace(c.URL) == "/editorial" {
			stmt.Sources = append(stmt.Sources, store.IngestCitationParams{SourceID: editorialID})
			continue
		}
		u := strings.TrimSpace(c.URL)
		if u == "" {
			return stmt, fmt.Errorf("citation %d has no URL; sources are stored by URL", i+1)
		}
		if discover.ReferenceOnly(u) {
			return stmt, fmt.Errorf("citation %d (%s) is reference-only and can never become a source; reject this proposal or edit the page by hand", i+1, u)
		}
		kind := SourceKindOrDefault(c.Kind)
		if store.PersonReadSource(u) {
			// A code only a person reads (ADR-038) is cited at the state's
			// public-access page, by section, with the words.
			if !slices.Contains(personReadPages(), u) {
				return stmt, fmt.Errorf("citation %d (%s): a LexisNexis address is cited only as the state's public-access code page (%s)", i+1, u, strings.Join(personReadPages(), ", "))
			}
			if strings.TrimSpace(c.Locator) == "" || strings.TrimSpace(c.Quote) == "" {
				return stmt, fmt.Errorf("citation %d: a code citation names its section and carries the words to confirm", i+1)
			}
			kind = "statute"
		}
		src, err := pg.UpsertSource(ctx, store.UpsertSourceParams{
			URL: u, Publisher: strings.TrimSpace(c.Publisher), Kind: kind, JurisdictionID: jurisdictionID,
		})
		if err != nil {
			return stmt, fmt.Errorf("citation %d: %w", i+1, err)
		}
		cite := store.IngestCitationParams{SourceID: src.ID, Locator: c.Locator, Quote: c.Quote}
		if strings.TrimSpace(c.Quote) != "" {
			v := check(ctx, position, u, c.Quote)
			switch {
			case v.Verified:
				cite.CheckedNow, cite.CheckedBy, cite.Checked = true, by, v.Receipt
			case c.Checked && v.Overridable:
				// This machine could not read the page; the proposer did.
				cite.CheckedNow, cite.CheckedBy = true, proposedBy
				cite.Checked = store.CheckReceipt{Via: c.CheckedVia}
			}
		}
		stmt.Sources = append(stmt.Sources, cite)
	}
	return stmt, nil
}

func personReadPages() []string {
	out := make([]string, 0, len(store.PersonReadCodes))
	for _, u := range store.PersonReadCodes {
		out = append(out, u)
	}
	slices.Sort(out)
	return out
}

// SourceKindOrDefault maps a proposed citation's kind onto the source
// kinds the schema accepts; anything else is government guidance.
func SourceKindOrDefault(k string) string {
	switch k {
	case "statute", "regulation", "gov_guidance", "nonprofit", "court_ruling":
		return k
	}
	return "gov_guidance"
}

// NoOverride is check with the proposer's word taken away: a quote this
// machine cannot read is not verified, whoever says they read it. The page
// loop uses it, since no person stands between its agents and the page.
func NoOverride(check QuoteCheck) QuoteCheck {
	return func(ctx context.Context, stmtNo int, url, quote string) QuoteVerdict {
		v := check(ctx, stmtNo, url, quote)
		v.Overridable = false
		return v
	}
}

// LiveQuoteCheck is a QuoteCheck that fetches each source once per run
// through the same tiers the authoring form uses (direct, then a headless
// render; never an archive snapshot) and matches the quote verbatim.
func LiveQuoteCheck() QuoteCheck { return PrefetchedQuoteCheck(nil, 0) }

type fetched struct {
	rc  Receipt
	err error
}

// PrefetchedQuoteCheck is LiveQuoteCheck with urls fetched up front, workers
// at a time. A bulk decide run cites hundreds of sources, and fetched one by
// one inside the loop they took hours (967 edits, 2026-10-04). The check
// itself is unchanged: every quote is still read against the live page.
func PrefetchedQuoteCheck(urls []string, workers int) QuoteCheck {
	cache := map[string]fetched{}
	if workers < 1 {
		workers = 1
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	jobs := make(chan string)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for u := range jobs {
				rc, err := cachedFetchExtract(u)
				mu.Lock()
				cache[u] = fetched{rc, err}
				mu.Unlock()
			}
		}()
	}
	seen := map[string]bool{}
	for _, u := range urls {
		if u == "" || u == "/editorial" || seen[u] || store.PersonReadSource(u) {
			continue
		}
		seen[u] = true
		jobs <- u
	}
	close(jobs)
	wg.Wait()
	return func(_ context.Context, _ int, url, quote string) QuoteVerdict {
		// A code only a person reads: nothing is fetched and nobody's word
		// stands in. The quote waits for that read.
		if store.PersonReadSource(url) {
			return QuoteVerdict{PersonRead: true}
		}
		g, ok := cache[url]
		if !ok {
			g.rc, g.err = cachedFetchExtract(url)
			cache[url] = g
		}
		if g.err != nil {
			return QuoteVerdict{Overridable: true}
		}
		if QuoteAppearsIn(g.rc.Text, quote) {
			return QuoteVerdict{Verified: true, Receipt: store.CheckReceipt{
				Via: g.rc.Tier, Extractor: g.rc.Extractor, Hash: g.rc.Hash, Context: Context(g.rc.Text, quote),
			}}
		}
		return QuoteVerdict{Overridable: !g.rc.Readable()}
	}
}

// liveFetchTTL is how long a live fetch is reused by the next decide run on
// this machine. An edit run followed by its pass run reads the same sources
// minutes apart; reading them twice doubled a slow bulk run. A day-old page
// is still "live" for a review stamp; the source-change checker does not
// use this cache.
const liveFetchTTL = 12 * time.Hour

type cachedFetch struct {
	At      time.Time `json:"at"`
	Receipt Receipt   `json:"receipt"`
}

// cachedFetchExtract is FetchExtract with a short-lived copy on local disk.
// Failed fetches are not kept, so a site that was down is tried again.
func cachedFetchExtract(url string) (Receipt, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return FetchExtract(url)
	}
	dir = filepath.Join(dir, "defensiverenting", "live-fetch")
	sum := sha256.Sum256([]byte(url))
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	if raw, err := os.ReadFile(path); err == nil { // #nosec G304 -- name is a hash under our cache dir
		var c cachedFetch
		if json.Unmarshal(raw, &c) == nil && time.Since(c.At) < liveFetchTTL && c.Receipt.Readable() {
			return c.Receipt, nil
		}
	}
	rc, err := FetchExtract(url)
	if err != nil {
		return rc, err
	}
	// A page that came back with nothing to read is not kept either: the
	// next check tries the source again.
	if !rc.Readable() {
		return rc, nil
	}
	if raw, err := json.Marshal(cachedFetch{At: time.Now(), Receipt: rc}); err == nil {
		if os.MkdirAll(dir, 0o700) == nil {
			_ = os.WriteFile(path, raw, 0o600)
		}
	}
	return rc, nil
}
