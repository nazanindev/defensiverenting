package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// The page loop's read side (ADR-037 D1, D5, D6). Nothing here stores a work
// item. A page's state is computed from the checks, the drafts, the open
// to-dos and holds, and the little that cannot be computed: who holds the
// page and why the agent stopped on it.

// The states of a page (D5), and the one for a place with no page.
const (
	PageDone    = "done"    // the live page passes every check
	PageReady   = "ready"   // a draft passes every check and waits to be published
	PageFixing  = "fixing"  // the agent has work left
	PageStuck   = "stuck"   // the agent stopped and said why
	PageConfirm = "confirm" // the agent is done; quotes wait for a person's read (ADR-038)
	PageHeld    = "held"    // left alone on purpose
	PageNone    = "none"    // the place has no page for this topic
)

// Page flag kinds the loop adds (D5, D7). Like every open page flag they
// hold the page from publishing.
const (
	PageFlagHeld = "held"
	PageFlagTodo = "todo"
)

// TopicPage is one place's row on a topic's table.
type TopicPage struct {
	AuditRow
	State string
	// Why is the reason a person needs: the agent's reason on a stuck page,
	// the hold's note on a held one. Empty otherwise.
	Why string
	// LookAgain is a held page's date to look again.
	LookAgain *time.Time
	// Action is what a held page needs from a person, when its hold names
	// it (see NeedOf).
	Action string
	// Fails counts the failing checks, hints and unread statements left out.
	// Unread counts the statements waiting for the reader pass.
	Fails  int
	Unread int
	// SectionsUnread counts the sections that have not passed the section
	// read for the page as it is now, on a topic that takes one.
	SectionsUnread int
	// ToConfirm counts the code quotes waiting for a person's read
	// (ADR-038).
	ToConfirm int
	// ClaimsChanged counts the statements of a draft whose claim differs
	// from the live page: new, removed, or backed by different sources (D6).
	ClaimsChanged int
	// LawChanged says the source check found a changed source under the
	// live page and nobody has settled it.
	LawChanged bool
	// ClaimedBy is the run working the page now, "" for none.
	ClaimedBy string
	// WorkedAt is when the loop last tried a change; Kept and Discarded
	// count its changes.
	WorkedAt  *time.Time
	Kept      int
	Discarded int
	UpdatedAt *time.Time
}

// Revision reports a draft that would replace a live page.
func (p TopicPage) Revision() bool { return p.Status == "draft" && p.LiveID != 0 }

// NeedsPerson reports a state a person acts on.
func (p TopicPage) NeedsPerson() bool {
	return p.State == PageStuck || p.State == PageReady || p.State == PageConfirm
}

// TopicPages is a topic's table: every place with its page's state. Rows a
// person has to act on come first: stuck, held, ready, then the rest.
func (pg *PG) TopicPages(ctx context.Context, topicSlug string) ([]TopicPage, error) {
	audit, err := pg.AuditTopic(ctx, topicSlug)
	if err != nil {
		return nil, err
	}
	return pg.pagesOf(ctx, audit.Rows)
}

// TopicPageOf is one row of a topic's table: the page with this id, or the
// draft that would replace it. It judges that one page only, so a page
// screen does not wait on the rest of its topic.
func (pg *PG) TopicPageOf(ctx context.Context, id int64) (TopicPage, error) {
	var r AuditRow
	var other int64
	var otherStatus string
	err := pg.pool.QueryRow(ctx, `
		SELECT j.name, j.slug, j.kind, pb.status, COALESCE(o.id, 0), COALESCE(o.status, '')
		FROM playbooks pb
		JOIN jurisdictions j ON j.id = pb.jurisdiction_id
		LEFT JOIN playbooks o ON o.topic_id = pb.topic_id AND o.jurisdiction_id = pb.jurisdiction_id
		     AND o.language = pb.language AND o.id <> pb.id AND o.status IN ('draft', 'published')
		WHERE pb.id = $1
		ORDER BY (o.status = 'draft') DESC LIMIT 1`, id).Scan(&r.Place, &r.PlaceSlug, &r.PlaceKind, &r.Status, &other, &otherStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return TopicPage{}, ErrNotFound
	}
	if err != nil {
		return TopicPage{}, err
	}
	// The row is the draft when there is one, with the live page behind it.
	r.PageID = id
	switch {
	case r.Status == "published" && otherStatus == "draft":
		r.PageID, r.Status, r.LiveID = other, "draft", id
	case r.Status == "draft" && otherStatus == "published":
		r.LiveID = other
	}
	pa, err := pg.auditPage(ctx, pg.pool, r.PageID)
	if err != nil {
		return TopicPage{}, err
	}
	r.Statements = len(pa.Input.Statements)
	for _, st := range pa.Input.Statements {
		r.Words += len(strings.Fields(st.Body))
	}
	r.Gaps, r.Findings = pa.Input.Gaps(), pa.Findings
	pages, err := pg.pagesOf(ctx, []AuditRow{r})
	if err != nil {
		return TopicPage{}, err
	}
	return pages[0], nil
}

// pagesOf turns audited rows into the rows of a topic's table.
func (pg *PG) pagesOf(ctx context.Context, audited []AuditRow) ([]TopicPage, error) {
	out := make([]TopicPage, len(audited))
	var ids, lives, drafts []int64
	at := map[int64]int{}
	for i, r := range audited {
		out[i].AuditRow = r
		if r.PageID == 0 {
			continue
		}
		at[r.PageID] = i
		ids = append(ids, r.PageID)
		if r.LiveID != 0 {
			at[r.LiveID] = i
			lives = append(lives, r.LiveID)
			drafts = append(drafts, r.PageID)
		}
	}
	if len(ids) == 0 {
		for i := range out {
			out[i].State = PageNone
		}
		return out, nil
	}

	rows, err := pg.pool.Query(ctx, `
		SELECT pb.id, pb.updated_at, COALESCE(w.claimed_by, ''), w.claimed_at, COALESCE(w.stuck_reason, ''),
		       st.worked_at, COALESCE(st.kept, 0), COALESCE(st.discarded, 0)
		FROM playbooks pb
		LEFT JOIN page_work w ON w.playbook_id = pb.id
		LEFT JOIN LATERAL (
			SELECT max(created_at) AS worked_at,
			       count(DISTINCT change_id) FILTER (WHERE kept) AS kept,
			       count(DISTINCT change_id) FILTER (WHERE NOT kept) AS discarded
			FROM page_steps ps WHERE ps.playbook_id = pb.id
		) st ON true
		WHERE pb.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	stuck := map[int64]string{}
	for rows.Next() {
		var id int64
		var updated time.Time
		var claimedBy, reason string
		var claimedAt, workedAt *time.Time
		var kept, discarded int
		if err := rows.Scan(&id, &updated, &claimedBy, &claimedAt, &reason, &workedAt, &kept, &discarded); err != nil {
			rows.Close()
			return nil, err
		}
		p := &out[at[id]]
		p.UpdatedAt, p.WorkedAt, p.Kept, p.Discarded = &updated, workedAt, kept, discarded
		if claimedBy != "" && claimedAt != nil && time.Since(*claimedAt) < claimTTL {
			p.ClaimedBy = claimedBy
		}
		stuck[id] = reason
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Holds, on the page judged or on the live page behind a draft.
	type hold struct {
		note   string
		again  *time.Time
		action string
	}
	held := map[int]hold{}
	hrows, err := pg.pool.Query(ctx, `
		SELECT playbook_id, note, look_again, action FROM page_flags
		WHERE playbook_id = ANY($1) AND status = 'open' AND kind = $2
		ORDER BY created_at`, append(slices.Clone(ids), lives...), PageFlagHeld)
	if err != nil {
		return nil, err
	}
	for hrows.Next() {
		var id int64
		var h hold
		if err := hrows.Scan(&id, &h.note, &h.again, &h.action); err != nil {
			hrows.Close()
			return nil, err
		}
		held[at[id]] = h
	}
	hrows.Close()
	if err := hrows.Err(); err != nil {
		return nil, err
	}

	// A changed source under a live page: an open drift finding on one of
	// its statements.
	drows, err := pg.pool.Query(ctx, `
		SELECT DISTINCT ps.playbook_id
		FROM statement_proposals sp
		JOIN statements s ON s.key = sp.statement_key
		JOIN playbook_statements ps ON ps.statement_id = s.id
		JOIN playbooks pb ON pb.id = ps.playbook_id AND pb.status = 'published'
		WHERE sp.reason = 'source-drift' AND sp.status = 'pending' AND ps.playbook_id = ANY($1)`,
		append(slices.Clone(ids), lives...))
	if err != nil {
		return nil, err
	}
	for drows.Next() {
		var id int64
		if err := drows.Scan(&id); err != nil {
			drows.Close()
			return nil, err
		}
		out[at[id]].LawChanged = true
	}
	drows.Close()
	if err := drows.Err(); err != nil {
		return nil, err
	}

	if len(lives) > 0 {
		sides, err := loadDiffStatements(ctx, pg.pool, append(slices.Clone(lives), drafts...))
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].Revision() {
				_, out[i].ClaimsChanged = diffStatements(sides[out[i].PageID], sides[out[i].LiveID])
			}
		}
	}

	sections, err := sectionStates(ctx, pg.pool, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		p := &out[i]
		p.SectionsUnread = sectionsLeft(sections[p.PageID])
		for _, f := range p.Findings {
			switch {
			case f.Code == unreviewedCode:
				// One finding names every unread statement.
				n := 0
				for _, ref := range stmtRefs.FindAllString(f.Detail, -1) {
					n += strings.Count(ref, ",") + 1
				}
				p.Unread += max(n, 1)
			case f.Code == toConfirmCode:
				// One finding per source names every waiting statement.
				n := 0
				for _, ref := range stmtRefs.FindAllString(f.Detail, -1) {
					n += strings.Count(ref, ",") + 1
				}
				p.ToConfirm += max(n, 1)
			case counted(f):
				p.Fails++
			}
		}
		h, isHeld := held[i]
		switch {
		case isHeld:
			p.State, p.Why, p.LookAgain, p.Action = PageHeld, h.note, h.again, h.action
		case p.PageID == 0:
			p.State = PageNone
		case p.Fails == 0 && p.Unread == 0 && p.ToConfirm == 0 && p.Status == "published":
			// A live page is not read again section by section: the read
			// belongs to the draft that would replace it.
			p.State = PageDone
		case p.Fails == 0 && p.Unread == 0 && p.ToConfirm == 0 && p.SectionsUnread == 0:
			p.State = PageReady
		case stuck[p.PageID] != "":
			p.State, p.Why = PageStuck, stuck[p.PageID]
		case p.Fails == 0 && p.Unread == 0 && p.SectionsUnread == 0:
			// Nothing is left for the agent. The planned next step is a
			// person's read of the code quotes.
			p.State = PageConfirm
			p.Why = fmt.Sprintf("%d quotes to confirm", p.ToConfirm)
			if p.ToConfirm == 1 {
				p.Why = "1 quote to confirm"
			}
		default:
			p.State = PageFixing
		}
	}
	rank := map[string]int{PageStuck: 0, PageConfirm: 1, PageHeld: 2, PageReady: 3, PageFixing: 4, PageNone: 5, PageDone: 6}
	slices.SortStableFunc(out, func(a, b TopicPage) int {
		if d := rank[a.State] - rank[b.State]; d != 0 {
			return d
		}
		// Among ready pages, the ones with claims to look at come first.
		if a.State == PageReady {
			return b.ClaimsChanged - a.ClaimsChanged
		}
		return 0
	})
	return out, nil
}

// TopicCount is one topic's row on the dashboard (D6): how many of its
// places are in each state.
type TopicCount struct {
	Slug, Name string
	Places     int
	LawChanged int
	Done       int
	Ready      int
	Fixing     int
	Stuck      int
	Confirm    int
	Held       int
	// LawChangedPage is the page to open when exactly one page has a changed
	// law, 0 otherwise.
	LawChangedPage int64
}

// CountTopic folds a topic's table into its dashboard row. A place with no
// page counts as being fixed: the loop has a page to draft there.
func CountTopic(slug, name string, pages []TopicPage) TopicCount {
	c := TopicCount{Slug: slug, Name: name, Places: len(pages)}
	for _, p := range pages {
		if p.LawChanged {
			c.LawChanged++
			c.LawChangedPage = p.PageID
		}
		switch p.State {
		case PageDone:
			c.Done++
		case PageReady:
			c.Ready++
		case PageStuck:
			c.Stuck++
		case PageConfirm:
			c.Confirm++
		case PageHeld:
			c.Held++
		default:
			c.Fixing++
		}
	}
	if c.LawChanged != 1 {
		c.LawChangedPage = 0
	}
	return c
}

// TopicBoard is the dashboard: every topic that has a page, with its counts.
func (pg *PG) TopicBoard(ctx context.Context) ([]TopicCount, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT t.slug, t.name FROM topics t
		WHERE EXISTS (SELECT 1 FROM playbooks pb WHERE pb.topic_id = t.id
		              AND pb.status IN ('draft', 'published') AND pb.language = ANY($1))
		ORDER BY (t.rules_for IS NOT NULL), t.national_only, t.is_core DESC, t.name`, ContentLanguages)
	if err != nil {
		return nil, err
	}
	type topic struct{ slug, name string }
	var topics []topic
	for rows.Next() {
		var t topic
		if err := rows.Scan(&t.slug, &t.name); err != nil {
			rows.Close()
			return nil, err
		}
		topics = append(topics, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Each topic is a full audit of its pages. Four run at a time.
	out := make([]TopicCount, len(topics))
	errs := make([]error, len(topics))
	var wg sync.WaitGroup
	gate := make(chan struct{}, 4)
	for i, t := range topics {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gate <- struct{}{}
			defer func() { <-gate }()
			pages, err := pg.TopicPages(ctx, t.slug)
			if err != nil {
				errs[i] = fmt.Errorf("topic %s: %w", t.slug, err)
				return
			}
			out[i] = CountTopic(t.slug, t.name, pages)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

// ResetLoopDraft throws away a draft revision the loop made, so the next run
// starts again from the live page. It is for a run whose rules changed
// under it. It is refused unless the draft stands beside a live page, only
// the loop has written to it, and no run holds it. A draft the loop recorded
// no step on goes only when it is the same as the live page.
func (pg *PG) ResetLoopDraft(ctx context.Context, id int64) error {
	var status, by string
	var live, claimed bool
	err := pg.pool.QueryRow(ctx, `
		SELECT pb.status, pb.updated_by,
		       EXISTS (SELECT 1 FROM playbooks o WHERE o.topic_id = pb.topic_id AND o.jurisdiction_id = pb.jurisdiction_id
		               AND o.language = pb.language AND o.status = 'published'),
		       COALESCE(w.claimed_by <> '' AND w.claimed_at > NOW() - $2::interval, false)
		FROM playbooks pb LEFT JOIN page_work w ON w.playbook_id = pb.id
		WHERE pb.id = $1`, id, claimWindow()).Scan(&status, &by, &live, &claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	switch {
	case status != "draft":
		return fmt.Errorf("page %d is %s; only a draft is reset", id, status)
	case !live:
		return fmt.Errorf("page %d has no live page behind it; a reset would lose the page", id)
	case by != ActorPageLoop:
		return fmt.Errorf("page %d was last changed by %s, not the loop; it is not reset", id, by)
	case claimed:
		return fmt.Errorf("page %d is held by a run; it is not reset", id)
	}
	var stamped int
	if err := pg.pool.QueryRow(ctx, `
		SELECT count(*) FROM page_steps WHERE playbook_id = $1`, id).Scan(&stamped); err != nil {
		return err
	}
	if stamped == 0 {
		// A run that opened the draft and kept no change leaves a plain copy
		// of the live page. That copy holds nothing, so it may go too.
		same, err := pg.draftSameAsLive(ctx, id)
		if err != nil {
			return err
		}
		if !same {
			return fmt.Errorf("the loop has no record of work on page %d and it differs from the live page; it is not reset", id)
		}
	}
	return pg.AuthorDeletePlaybook(ctx, id)
}

// draftSameAsLive reports whether a draft's statements match the live page
// of its slot in every respect the before and after compares.
func (pg *PG) draftSameAsLive(ctx context.Context, id int64) (bool, error) {
	var liveID int64
	err := pg.pool.QueryRow(ctx, `
		SELECT o.id FROM playbooks pb
		JOIN playbooks o ON o.topic_id = pb.topic_id AND o.jurisdiction_id = pb.jurisdiction_id
		                AND o.language = pb.language AND o.status = 'published'
		WHERE pb.id = $1`, id).Scan(&liveID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	by, err := loadDiffStatements(ctx, pg.pool, []int64{id, liveID})
	if err != nil {
		return false, err
	}
	draft, live := by[id], by[liveID]
	if len(draft) != len(live) {
		return false, nil
	}
	rows, _ := diffStatements(draft, live)
	for _, r := range rows {
		if r.Kind != DiffSame {
			return false, nil
		}
	}
	return true, nil
}

// ── the before and after ────────────────────────────────────────────────

// The kinds of difference between a draft statement and the live one (D6).
// The first three change the claim and are marked on the page screen.
const (
	DiffNew     = "new"     // not on the live page
	DiffRemoved = "removed" // on the live page, not in the draft
	DiffSource  = "source"  // backed by different sources
	DiffWords   = "words"   // reworded; same sources
	DiffQuote   = "quote"   // a quote or locator changed; same sources and words
	DiffLabel   = "label"   // question or section changed
	DiffSame    = ""
)

// ClaimChanged reports a difference that changes what the page claims.
func ClaimChanged(kind string) bool {
	return kind == DiffNew || kind == DiffRemoved || kind == DiffSource
}

// DiffStatement is one statement as the before and after compares it.
type DiffStatement struct {
	Key     string
	Body    string
	Label   string  // question and section
	Sources []int64 // source ids, sorted, no repeats
	Cites   string  // every locator and quote, for telling a quote change
}

// DiffRow is one line of the before and after: a draft statement, the live
// statement with the same key, or both. Draft and Live index the two lists
// handed to DiffRows, -1 for none.
type DiffRow struct {
	Kind  string
	Draft int
	Live  int
}

// diffStatements lines a draft's statements up with the live page's by key,
// in the draft's order, with each removed statement after the one it
// followed on the live page. It returns the rows and how many change the
// claim.
func diffStatements(draft, live []DiffStatement) ([]DiffRow, int) {
	liveAt := map[string]int{}
	for i, s := range live {
		liveAt[s.Key] = i
	}
	inDraft := map[string]bool{}
	for _, s := range draft {
		inDraft[s.Key] = true
	}
	// removedAfter[k] lists the removed live statements that followed live
	// statement k; "" holds those that led the page.
	removedAfter := map[string][]int{}
	last := ""
	for i, s := range live {
		if inDraft[s.Key] {
			last = s.Key
			continue
		}
		removedAfter[last] = append(removedAfter[last], i)
	}
	var rows []DiffRow
	changed := 0
	add := func(r DiffRow) {
		if ClaimChanged(r.Kind) {
			changed++
		}
		rows = append(rows, r)
	}
	for _, i := range removedAfter[""] {
		add(DiffRow{Kind: DiffRemoved, Draft: -1, Live: i})
	}
	for i, s := range draft {
		j, ok := liveAt[s.Key]
		if !ok {
			add(DiffRow{Kind: DiffNew, Draft: i, Live: -1})
			continue
		}
		l := live[j]
		kind := DiffSame
		switch {
		case !slices.Equal(s.Sources, l.Sources):
			kind = DiffSource
		case collapseWS(s.Body) != collapseWS(l.Body):
			kind = DiffWords
		case s.Cites != l.Cites:
			kind = DiffQuote
		case s.Label != l.Label:
			kind = DiffLabel
		}
		add(DiffRow{Kind: kind, Draft: i, Live: j})
		for _, k := range removedAfter[s.Key] {
			add(DiffRow{Kind: DiffRemoved, Draft: -1, Live: k})
		}
	}
	return rows, changed
}

// DiffOf turns a page's statements into the form the before and after
// compares.
func DiffOf(stmts []CitedStatement) []DiffStatement {
	out := make([]DiffStatement, 0, len(stmts))
	for _, s := range stmts {
		d := DiffStatement{Key: s.Key, Body: s.BodyMD, Label: s.ConceptSlug + "|" + s.TopicRefSlug + "|" + s.Stage}
		var cites []string
		for _, c := range s.Citations {
			d.Sources = append(d.Sources, c.SourceID)
			cites = append(cites, fmt.Sprintf("%d|%s|%s", c.SourceID, strings.TrimSpace(c.Locator), strings.TrimSpace(c.Quote)))
		}
		slices.Sort(d.Sources)
		d.Sources = slices.Compact(d.Sources)
		slices.Sort(cites)
		d.Cites = strings.Join(cites, "\n")
		out = append(out, d)
	}
	return out
}

// DiffRows is the before and after of a draft and the live page it would
// replace, and how many statements change the claim.
func DiffRows(draft, live []CitedStatement) ([]DiffRow, int) {
	return diffStatements(DiffOf(draft), DiffOf(live))
}

func loadDiffStatements(ctx context.Context, q rowQuerier, ids []int64) (map[int64][]DiffStatement, error) {
	rows, err := q.Query(ctx, `
		SELECT ps.playbook_id, s.key::text, s.body_md,
		       COALESCE(co.slug, '') || '|' || COALESCE(tr.slug, '') || '|' || ps.stage,
		       COALESCE(array_agg(DISTINCT c.source_id ORDER BY c.source_id) FILTER (WHERE c.source_id IS NOT NULL), '{}'),
		       COALESCE(string_agg(c.source_id::text || '|' || btrim(c.locator) || '|' || btrim(c.quote), E'\n'
		                           ORDER BY c.source_id::text || '|' || btrim(c.locator) || '|' || btrim(c.quote)), '')
		FROM playbook_statements ps
		JOIN statements s ON s.id = ps.statement_id
		LEFT JOIN concepts co ON co.id = s.concept_id
		LEFT JOIN topics tr ON tr.id = s.topic_ref
		LEFT JOIN citations c ON c.statement_id = s.id
		WHERE ps.playbook_id = ANY($1)
		GROUP BY ps.playbook_id, ps.position, s.key, s.body_md, co.slug, tr.slug, ps.stage
		ORDER BY ps.playbook_id, ps.position`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]DiffStatement{}
	for rows.Next() {
		var id int64
		var d DiffStatement
		if err := rows.Scan(&id, &d.Key, &d.Body, &d.Label, &d.Sources, &d.Cites); err != nil {
			return nil, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}

// ── claim, stuck, retry, hold ───────────────────────────────────────────

// PilotPlaces is the three states every topic is tried on first (D11): one
// with a lot of law, one with little, one with no free copy of its code.
var PilotPlaces = []string{"california", "wyoming", "ohio"}

// maxClaims is how many pages one run may hold at once.
const maxClaims = 5

// ErrSetAside reports a page in a state the loop leaves for its own batch.
var ErrSetAside = errors.New("set aside")

// CodeStatesOpen lets a run claim pages in the states whose code only a
// person can read. A run sets it on purpose; it is off otherwise.
var CodeStatesOpen = false

// ErrPilotNotPassed is returned for a claim outside the pilot states on a
// topic whose pilot no person has passed.
var ErrPilotNotPassed = errors.New("the pilot is not passed")

// oneRower is the pool or a transaction, for a query of one row.
type oneRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func claimWindow() string { return fmt.Sprintf("%d seconds", int(claimTTL.Seconds())) }

// claimAllowed holds a claim to the rules of a run (D10, D11): only the
// pilot states until a person has passed the topic's pilot, one run in a
// state at a time, and no more than maxClaims pages held by one run. It is
// asked of the live page too, before a revision is opened for it.
func claimAllowed(ctx context.Context, q oneRower, playbookID int64, session string) error {
	var topicID, placeID int64
	var place, state string
	err := q.QueryRow(ctx, `
		SELECT pb.topic_id, pb.jurisdiction_id, j.slug,
		       CASE WHEN j.kind = 'city' THEN COALESCE(p.slug, '') ELSE j.slug END
		FROM playbooks pb JOIN jurisdictions j ON j.id = pb.jurisdiction_id
		LEFT JOIN jurisdictions p ON p.id = j.parent_id
		WHERE pb.id = $1`, playbookID).Scan(&topicID, &placeID, &place, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	// The four states whose code only a person can read are set aside
	// (2026-12-06). Their pages were written from booklets and need
	// rewriting more than fixing, and each one ends waiting on a person.
	// They run as their own batch, opened on purpose.
	if PersonReadCode(state) != "" && !CodeStatesOpen {
		return fmt.Errorf("%w: %s is set aside with the other states whose code only a person can read; they run as their own batch (open it with -code-states)", ErrSetAside, place)
	}
	if !slices.Contains(PilotPlaces, place) {
		var passed bool
		if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM topic_pilots WHERE topic_id = $1)`, topicID).Scan(&passed); err != nil {
			return err
		}
		if !passed {
			return fmt.Errorf("%w: %s is not a pilot state, and a person passes the pilot in the authoring app before the rest run", ErrPilotNotPassed, place)
		}
	}
	var other string
	err = q.QueryRow(ctx, `
		SELECT w.claimed_by FROM page_work w JOIN playbooks pb ON pb.id = w.playbook_id
		WHERE pb.jurisdiction_id = $1 AND pb.id <> $2 AND pb.status = 'draft'
		  AND w.claimed_by <> '' AND w.claimed_at > NOW() - $3::interval
		LIMIT 1`, placeID, playbookID, claimWindow()).Scan(&other)
	if err == nil {
		return fmt.Errorf("%w: %s holds another page in %s, and one state is worked by one agent at a time", ErrPageClaimed, other, place)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var held int
	if err := q.QueryRow(ctx, `
		SELECT count(*) FROM page_work
		WHERE claimed_by = $1 AND playbook_id <> $2 AND claimed_at > NOW() - $3::interval`,
		session, playbookID, claimWindow()).Scan(&held); err != nil {
		return err
	}
	if held >= maxClaims {
		return fmt.Errorf("run %s already holds %d pages; finish one first", session, held)
	}
	return nil
}

// CheckClaim says whether a run may claim a page, without claiming it.
func (pg *PG) CheckClaim(ctx context.Context, playbookID int64, session string) error {
	return claimAllowed(ctx, pg.pool, playbookID, strings.TrimSpace(session))
}

// ClaimPage takes a page for one run, so two runs do not work it at once
// (D10). A claim the same session already holds is renewed. A claim older
// than two hours is stale and is taken. The claim is refused when the run's
// rules do not allow it (claimAllowed).
func (pg *PG) ClaimPage(ctx context.Context, playbookID int64, session string) error {
	session = strings.TrimSpace(session)
	if session == "" {
		return errors.New("a claim names the session that holds it")
	}
	return pgx.BeginTxFunc(ctx, pg.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// One claim at a time per run, so the count of held pages is true.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "page-loop:"+session); err != nil {
			return err
		}
		if err := claimAllowed(ctx, tx, playbookID, session); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO page_work (playbook_id, claimed_by, claimed_at) VALUES ($1, $2, NOW())
			ON CONFLICT (playbook_id) DO UPDATE SET claimed_by = EXCLUDED.claimed_by, claimed_at = NOW()
			WHERE page_work.claimed_by IN ('', EXCLUDED.claimed_by)
			   OR page_work.claimed_at IS NULL OR page_work.claimed_at < NOW() - $3::interval`,
			playbookID, session, claimWindow())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var by string
			_ = tx.QueryRow(ctx, `SELECT claimed_by FROM page_work WHERE playbook_id = $1`, playbookID).Scan(&by)
			return fmt.Errorf("%w: %s", ErrPageClaimed, by)
		}
		if _, err = dropOldStamps(ctx, tx, playbookID); err != nil {
			return err
		}
		_, err = askRereads(ctx, tx, playbookID)
		return err
	})
}

// LoopReadSince is when the reader's present rules began. A statement on a
// draft that was approved before it is read again: its approval was given
// under older rules, and the loop would otherwise skip it for good
// (decided 2026-12-17, after pages passed with statements no quote backed).
// Move it forward only when the reader's rules change in a way that old
// approvals do not meet.
var LoopReadSince = time.Date(2026, 12, 17, 21, 30, 0, 0, time.UTC)

// dropOldStamps makes every statement of a draft that was approved before
// LoopReadSince unread. Who approved it and when stay on the statement. It
// touches drafts only, on a topic the loop reads section by section, and
// never a statement a published page also holds.
func dropOldStamps(ctx context.Context, tx pgx.Tx, playbookID int64) (int, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE statements s SET reviewed_hash = ''
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id AND pb.status = 'draft'
		JOIN topics t ON t.id = pb.topic_id AND t.section_read
		WHERE ps.playbook_id = $1 AND s.id = ps.statement_id
		  AND s.last_reviewed_at < $2 AND s.reviewed_hash <> ''
		  AND NOT EXISTS (
			SELECT 1 FROM playbook_statements o JOIN playbooks op ON op.id = o.playbook_id
			WHERE o.statement_id = s.id AND op.status = 'published')`, playbookID, LoopReadSince)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// askRereads covers the statements dropOldStamps leaves alone: those a
// published page also holds. The approval stays where it is, for the live
// page. The draft gets a record that the statement is to be read again, and
// it counts as unread on the draft until the reader has (decided
// 2026-12-18, after drafts that revise a live page became ready with
// statements the present rules do not pass). A record the reader answered
// before LoopReadSince moved is asked again.
func askRereads(ctx context.Context, tx pgx.Tx, playbookID int64) (int, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO statement_rereads (playbook_id, statement_id)
		SELECT ps.playbook_id, s.id
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id AND pb.status = 'draft'
		JOIN topics t ON t.id = pb.topic_id AND t.section_read
		JOIN statements s ON s.id = ps.statement_id
		JOIN statement_review_hash h ON h.statement_id = s.id
		WHERE ps.playbook_id = $1
		  AND s.last_reviewed_at < $2 AND s.reviewed_hash = h.hash
		  AND EXISTS (
			SELECT 1 FROM playbook_statements o JOIN playbooks op ON op.id = o.playbook_id
			WHERE o.statement_id = s.id AND op.status = 'published')
		ON CONFLICT (playbook_id, statement_id) DO UPDATE SET asked_at = NOW(), read_at = NULL, read_by = ''
		WHERE statement_rereads.read_at < $2`, playbookID, LoopReadSince)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// RereadPending is the keys of the statements of a draft that wait for the
// reader to read them again.
func (pg *PG) RereadPending(ctx context.Context, playbookID int64) (map[string]bool, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT s.key::text FROM statement_rereads rr
		JOIN playbook_statements ps ON ps.playbook_id = rr.playbook_id AND ps.statement_id = rr.statement_id
		JOIN statements s ON s.id = rr.statement_id
		WHERE rr.playbook_id = $1 AND rr.read_at IS NULL`, playbookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// RereadPage makes the old approvals of a draft count as unread, for a page
// with nothing failing that a run would not take otherwise.
func (pg *PG) RereadPage(ctx context.Context, playbookID int64) (int, error) {
	n := 0
	err := pgx.BeginTxFunc(ctx, pg.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var err error
		n, err = dropOldStamps(ctx, tx, playbookID)
		if err != nil {
			return err
		}
		m, err := askRereads(ctx, tx, playbookID)
		n += m
		return err
	})
	return n, err
}

// openWork counts what is left for the agent on a page: failing checks,
// statement to-dos and page to-dos. An unread statement is not counted; the
// reader pass does those.
func (pg *PG) openWork(ctx context.Context, playbookID int64) (int, error) {
	pa, err := pg.auditPage(ctx, pg.pool, playbookID)
	if err != nil {
		return 0, err
	}
	todos, err := openTodoKeys(ctx, pg.pool, playbookID)
	if err != nil {
		return 0, err
	}
	var pageTodos int
	if err := pg.pool.QueryRow(ctx, `
		SELECT count(*) FROM page_flags WHERE playbook_id = $1 AND status = 'open' AND kind = $2`,
		playbookID, PageFlagTodo).Scan(&pageTodos); err != nil {
		return 0, err
	}
	return countFails(pa.Findings) + len(todos) + pageTodos, nil
}

// ReleasePage gives back a page the run has finished. A run leaves a page
// one of two ways: nothing is left to fix and it releases the page, or it
// records the page as stuck. A page with work left is not released.
func (pg *PG) ReleasePage(ctx context.Context, playbookID int64, session string) error {
	left, err := pg.openWork(ctx, playbookID)
	if err != nil {
		return err
	}
	if left > 0 {
		return fmt.Errorf("page %d still has %d thing(s) to fix; fix them or record the page as stuck", playbookID, left)
	}
	_, err = pg.pool.Exec(ctx, `
		UPDATE page_work SET claimed_by = '', claimed_at = NULL
		WHERE playbook_id = $1 AND claimed_by = $2`, playbookID, strings.TrimSpace(session))
	return err
}

// MarkPageStuck records why the agent stopped on a page (D5) and gives the
// page back. Only the run that holds the page records it, and only while
// something on it still fails. The page then shows as stuck until a person
// asks for another try or the page passes.
func (pg *PG) MarkPageStuck(ctx context.Context, playbookID int64, session, role, reason string) error {
	session, reason = strings.TrimSpace(session), strings.TrimSpace(reason)
	if reason == "" {
		return errors.New("a stuck page says why")
	}
	// A page goes to a person only after the research agent has tried it.
	if role != RoleResearch {
		return errors.New("only the research agent records a page as stuck; return what is left to the run")
	}
	if session == "" {
		return errors.New("a stuck page names the run that stopped")
	}
	left, err := pg.openWork(ctx, playbookID)
	if err != nil {
		return err
	}
	if left == 0 {
		return fmt.Errorf("nothing fails on page %d; release it", playbookID)
	}
	tag, err := pg.pool.Exec(ctx, `
		UPDATE page_work SET stuck_reason = $2, stuck_at = NOW(), claimed_by = '', claimed_at = NULL
		WHERE playbook_id = $1 AND claimed_by = $3 AND claimed_at > NOW() - $4::interval`,
		playbookID, reason, session, claimWindow())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("run %s does not hold page %d; claim it first", session, playbookID)
	}
	return nil
}

// The jobs of a run's agents (D12).
const (
	RoleFixer    = "fixer"    // rewords, relabels, fits quotes, cuts, merges, orders, places tips
	RoleResearch = "research" // every move, new sources included; records a page as stuck
	RoleReader   = "reader"   // stamps statements; changes nothing
	RoleChecker  = "checker"  // makes the second search before "no law found" is filed
	// RoleSection, in sectionread.go, reads each section against its heading.
)

// LoopAgent is one agent of a run: its job and the one page it may work.
type LoopAgent struct {
	Session string
	Role    string
	Page    int64
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

// MintAgent makes the token for one agent of a run. The run must hold the
// page.
func (pg *PG) MintAgent(ctx context.Context, session, role string, playbookID int64) (string, error) {
	session = strings.TrimSpace(session)
	if role != RoleFixer && role != RoleResearch && role != RoleReader && role != RoleChecker && role != RoleSection {
		return "", fmt.Errorf("no such job %q", role)
	}
	var held bool
	if err := pg.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM page_work WHERE playbook_id = $1 AND claimed_by = $2 AND claimed_at > NOW() - $3::interval)`,
		playbookID, session, claimWindow()).Scan(&held); err != nil {
		return "", err
	}
	if !held {
		return "", fmt.Errorf("run %s does not hold page %d; claim it first", session, playbookID)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := role + "-" + hex.EncodeToString(raw)
	_, err := pg.pool.Exec(ctx, `
		INSERT INTO page_agents (token_hash, session, role, playbook_id) VALUES ($1, $2, $3, $4)`,
		tokenHash(token), session, role, playbookID)
	return token, err
}

// AgentOf reads a token. A token is good for a day.
func (pg *PG) AgentOf(ctx context.Context, token string) (LoopAgent, error) {
	var a LoopAgent
	err := pg.pool.QueryRow(ctx, `
		SELECT session, role, playbook_id FROM page_agents
		WHERE token_hash = $1 AND created_at > NOW() - interval '1 day'`, tokenHash(token)).Scan(&a.Session, &a.Role, &a.Page)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, errors.New("the token is not one this run gave out; use the token in your instructions")
	}
	return a, err
}

// ReaderMayStamp says whether a reader may stamp statements on a page. A
// page the loop has changed is read only by that page's reader, and only
// once nothing on it fails. A page the loop never touched needs no token.
func (pg *PG) ReaderMayStamp(ctx context.Context, playbookID int64, token string) error {
	var touched bool
	if err := pg.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM page_steps WHERE playbook_id = $1)
		    OR EXISTS (SELECT 1 FROM page_work WHERE playbook_id = $1)`, playbookID).Scan(&touched); err != nil {
		return err
	}
	if !touched {
		return nil
	}
	if strings.TrimSpace(token) == "" {
		return errors.New("the page loop works this page; its reader stamps it, with -token")
	}
	a, err := pg.AgentOf(ctx, token)
	if err != nil {
		return err
	}
	if a.Role != RoleReader || a.Page != playbookID {
		return fmt.Errorf("the token is for the %s of page %d, not the reader of page %d", a.Role, a.Page, playbookID)
	}
	// The reader reads once no check fails. An open to-do does not stop it:
	// the reader files one for a statement it will not pass, and must still
	// be able to stamp the others (2026-12-06, the Wyoming pilot page).
	pa, err := pg.auditPage(ctx, pg.pool, playbookID)
	if err != nil {
		return err
	}
	left := 0
	for _, f := range pa.Findings {
		if counted(f) && !todoFindings[f.Code] {
			left++
		}
	}
	if left > 0 {
		return fmt.Errorf("page %d still has %d failing check(s); it is read once nothing fails", playbookID, left)
	}
	return nil
}

// todoFindings are the gate's findings for an open to-do, on a statement or
// on the page. They hold a page from publishing. They are not failing
// checks.
var todoFindings = map[string]bool{"undecided-item": true, "page-flag": true}

// Pilot is who passed a topic's pilot and when. The zero value is a pilot
// not passed.
type Pilot struct {
	By string
	At *time.Time
}

// PilotOf returns a topic's pilot.
func (pg *PG) PilotOf(ctx context.Context, topicSlug string) (Pilot, error) {
	var p Pilot
	err := pg.pool.QueryRow(ctx, `
		SELECT tp.passed_by, tp.passed_at FROM topic_pilots tp JOIN topics t ON t.id = tp.topic_id
		WHERE t.slug = $1`, topicSlug).Scan(&p.By, &p.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return Pilot{}, nil
	}
	return p, err
}

// PassPilot records that a person has read a topic's pilot pages, which
// lets a run claim the rest of its places (D11). Only a person passes a
// pilot, and not while a pilot page is still being fixed.
func (pg *PG) PassPilot(ctx context.Context, topicSlug, by string) error {
	by = strings.TrimSpace(by)
	if !isReviewer(by) {
		return errors.New("a person passes the pilot")
	}
	pages, err := pg.TopicPages(ctx, topicSlug)
	if err != nil {
		return err
	}
	worked := 0
	for _, p := range pages {
		if !slices.Contains(PilotPlaces, p.PlaceSlug) {
			continue
		}
		switch p.State {
		case PageFixing:
			return fmt.Errorf("%s is still being fixed", p.Place)
		case PageNone:
		default:
			worked++
		}
	}
	if worked == 0 {
		return errors.New("no pilot page has been worked yet")
	}
	tag, err := pg.pool.Exec(ctx, `
		INSERT INTO topic_pilots (topic_id, passed_by)
		SELECT id, $2 FROM topics WHERE slug = $1
		ON CONFLICT (topic_id) DO UPDATE SET passed_by = EXCLUDED.passed_by, passed_at = NOW()`, topicSlug, by)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// WithdrawPilot takes a pilot back, after a shape or check change that the
// pilot pages have to be run on again.
func (pg *PG) WithdrawPilot(ctx context.Context, topicSlug string) error {
	_, err := pg.pool.Exec(ctx, `
		DELETE FROM topic_pilots WHERE topic_id = (SELECT id FROM topics WHERE slug = $1)`, topicSlug)
	return err
}

// RequestRetry records a person asking the agent to try a page again (D10).
// It clears the stuck reason and gives the page its two tries back. A note
// becomes a page to-do the agent reads on its next run. Nothing runs now:
// the agent works only in a local session.
func (pg *PG) RequestRetry(ctx context.Context, playbookID int64, note, by string) error {
	by = strings.TrimSpace(by)
	if by == "" {
		return errors.New("a retry names who asked")
	}
	return pgx.BeginTxFunc(ctx, pg.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, _, err := insertPageFlag(ctx, tx, playbookID, PageFlagTodo, note, nil, by); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO page_work (playbook_id, retry_at, retry_by) VALUES ($1, NOW(), $2)
			ON CONFLICT (playbook_id) DO UPDATE
			   SET retry_at = NOW(), retry_by = EXCLUDED.retry_by, stuck_reason = '', stuck_at = NULL`,
			playbookID, by)
		return err
	})
}

// RetryAfterFix lets the session that runs the loop take a stuck page up
// again when the page stuck on a fault in the command, not on the page
// (decided 2026-12-09). The reason says what was fixed, and it is kept as
// who asked. A page that stuck on its content still waits for a person.
func (pg *PG) RetryAfterFix(ctx context.Context, playbookID int64, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return errors.New("say what was fixed in the command")
	}
	tag, err := pg.pool.Exec(ctx, `
		UPDATE page_work SET retry_at = NOW(), retry_by = $2, stuck_reason = '', stuck_at = NULL
		WHERE playbook_id = $1 AND stuck_reason <> ''`, playbookID, ActorPageLoop+": "+reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("page %d is not recorded as stuck", playbookID)
	}
	return nil
}

// HoldPage parks a page on purpose (D5): a reason, and a date to look again
// when there is one. A hold is a page flag, so it also holds the page from
// publishing and is lifted by closing the flag.
func (pg *PG) HoldPage(ctx context.Context, playbookID int64, reason string, lookAgain *time.Time, by string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("a hold says why")
	}
	return pgx.BeginTxFunc(ctx, pg.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		id, _, err := insertPageFlag(ctx, tx, playbookID, PageFlagHeld, reason, nil, by)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE page_flags SET look_again = $2 WHERE id = $1 AND status = 'open'`, id, lookAgain)
		return err
	})
}

// PageStep is one move the loop tried on a page.
type PageStep struct {
	ChangeID int64
	Key      string
	Kind     string
	Check    string
	Kept     bool
	Why      string
	By       string
	At       time.Time
}

// PageSteps returns what the loop tried on a page, newest first.
func (pg *PG) PageSteps(ctx context.Context, playbookID int64) ([]PageStep, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT change_id, COALESCE(statement_key::text, ''), kind, check_code, kept, why, made_by, created_at
		FROM page_steps WHERE playbook_id = $1 ORDER BY id DESC`, playbookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PageStep
	for rows.Next() {
		var s PageStep
		if err := rows.Scan(&s.ChangeID, &s.Key, &s.Kind, &s.Check, &s.Kept, &s.Why, &s.By, &s.At); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PageWorkState is the stored part of one page's state.
type PageWorkState struct {
	ClaimedBy   string
	StuckReason string
	StuckAt     *time.Time
}

// PageWork returns who holds a page and why the agent stopped on it.
func (pg *PG) PageWork(ctx context.Context, playbookID int64) (PageWorkState, error) {
	var w PageWorkState
	var claimedAt *time.Time
	err := pg.pool.QueryRow(ctx, `
		SELECT claimed_by, claimed_at, stuck_reason, stuck_at FROM page_work WHERE playbook_id = $1`, playbookID).
		Scan(&w.ClaimedBy, &claimedAt, &w.StuckReason, &w.StuckAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, nil
	}
	if claimedAt == nil || time.Since(*claimedAt) >= claimTTL {
		w.ClaimedBy = ""
	}
	return w, err
}

// PageLoopAudit is one page as the loop sees it before a change: every
// finding, and which statements a statement move may touch.
type PageLoopAudit struct {
	// IntroRule is what the topic asks of a page's own intro lines.
	IntroRule string
	// Short says the place has little law on the topic and its page is a
	// short one.
	Short    bool
	Status   string
	Topic    string
	Findings []AuditFinding
	Gaps     []AuditConcept
	Unlocked map[string]bool
	Keys     []string
}

// AuditPage judges one page and says which of its statements are unlocked.
func (pg *PG) AuditPage(ctx context.Context, playbookID int64) (PageLoopAudit, error) {
	pa, err := pg.auditPage(ctx, pg.pool, playbookID)
	if err != nil {
		return PageLoopAudit{}, err
	}
	todos, err := openTodoKeys(ctx, pg.pool, playbookID)
	if err != nil {
		return PageLoopAudit{}, err
	}
	out := PageLoopAudit{Status: pa.Status, Topic: pa.Topic, Findings: pa.Findings, Gaps: pa.Input.Gaps(), Unlocked: unlockedKeys(pa, todos)}
	for _, s := range pa.Input.Statements {
		out.Keys = append(out.Keys, s.Key)
	}
	if sh := pa.Input.Shape; sh != nil {
		out.IntroRule = sh.Scope.IntroOpens
	}
	_, out.Short = pa.Input.Short()
	return out, nil
}

// ── reference notes and shape proposals ─────────────────────────────────

// ReferenceNote is a note on a statement that never blocks (D7).
type ReferenceNote struct {
	ID   int64
	Key  string
	Body string
	By   string
	At   time.Time
}

// FileReferenceNote leaves a reference note on a statement.
func (pg *PG) FileReferenceNote(ctx context.Context, key, body, by string) (int64, error) {
	key, body, by = normKey(key), strings.TrimSpace(body), strings.TrimSpace(by)
	if !uuidRE.MatchString(key) {
		return 0, fmt.Errorf("%q is not a statement key", key)
	}
	if body == "" || by == "" {
		return 0, errors.New("a note has words and a name")
	}
	var id int64
	err := pg.pool.QueryRow(ctx, `
		INSERT INTO statement_notes (statement_key, body, filed_by) VALUES ($1::uuid, $2, $3) RETURNING id`,
		key, body, by).Scan(&id)
	return id, err
}

// RemoveReferenceNote takes a reference note off its statement.
func (pg *PG) RemoveReferenceNote(ctx context.Context, id int64, by string) error {
	tag, err := pg.pool.Exec(ctx, `
		UPDATE statement_notes SET removed_by = $2, removed_at = NOW() WHERE id = $1 AND removed_at IS NULL`,
		id, strings.TrimSpace(by))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ReferenceNotes returns the reference notes on the given statements, by
// key, oldest first.
func (pg *PG) ReferenceNotes(ctx context.Context, keys []string) (map[string][]ReferenceNote, error) {
	out := map[string][]ReferenceNote{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := pg.pool.Query(ctx, `
		SELECT id, statement_key::text, body, filed_by, created_at FROM statement_notes
		WHERE statement_key = ANY($1::uuid[]) AND removed_at IS NULL ORDER BY id`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n ReferenceNote
		if err := rows.Scan(&n.ID, &n.Key, &n.Body, &n.By, &n.At); err != nil {
			return nil, err
		}
		out[n.Key] = append(out[n.Key], n)
	}
	return out, rows.Err()
}

// ShapeProposal is a change to a topic's shape asked for from the authoring
// app (D10).
type ShapeProposal struct {
	ID    int64
	Topic string
	Body  string
	By    string
	At    time.Time
}

// FileShapeProposal records a proposed change to a topic's shape.
func (pg *PG) FileShapeProposal(ctx context.Context, topicSlug, body, by string) (int64, error) {
	body, by = strings.TrimSpace(body), strings.TrimSpace(by)
	if body == "" || by == "" {
		return 0, errors.New("a shape proposal has words and a name")
	}
	var id int64
	err := pg.pool.QueryRow(ctx, `
		INSERT INTO shape_proposals (topic_id, body, filed_by)
		SELECT id, $2, $3 FROM topics WHERE slug = $1 RETURNING id`, topicSlug, body, by).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("no topic %q", topicSlug)
	}
	return id, err
}

// OpenShapeProposals returns the open proposals for a topic, or for every
// topic when slug is "", oldest first.
func (pg *PG) OpenShapeProposals(ctx context.Context, topicSlug string) ([]ShapeProposal, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT sp.id, t.slug, sp.body, sp.filed_by, sp.created_at
		FROM shape_proposals sp JOIN topics t ON t.id = sp.topic_id
		WHERE sp.status = 'open' AND ($1 = '' OR t.slug = $1) ORDER BY sp.id`, topicSlug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShapeProposal
	for rows.Next() {
		var p ShapeProposal
		if err := rows.Scan(&p.ID, &p.Topic, &p.Body, &p.By, &p.At); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CloseShapeProposal closes a proposal with what was done about it.
func (pg *PG) CloseShapeProposal(ctx context.Context, id int64, by, note string) error {
	tag, err := pg.pool.Exec(ctx, `
		UPDATE shape_proposals SET status = 'closed', closed_by = $2, closed_at = NOW(), close_note = $3
		WHERE id = $1 AND status = 'open'`, id, strings.TrimSpace(by), strings.TrimSpace(note))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
