package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nazanindev/defensiverenting/internal/drafting"
	"github.com/nazanindev/defensiverenting/internal/store"
)

// loop is the page loop's seat at the command line (ADR-037). An agent in a
// local session reads what fails, decides what to try, and hands in one
// change at a time. This command decides what is kept: it judges the page
// before and after each change and rolls back any change that leaves the
// page worse or the named check still failing.
//
//	triage loop <topic> [-pilot] [-place <slug>,...] [-state <state>] [-json]
//	                          the topic's table: every place and its page's state
//	triage loop page <page-id>
//	                          one page as the agent works it: statements, which are
//	                          locked, the failing checks, the to-dos, the tips
//	triage loop claim <page-id> -session <name>
//	                          take a page for this run; a live page gets a draft
//	                          revision first, and the draft's id is printed
//	triage loop change <changes.json> -session <name> [-apply]
//	                          try each change; without -apply nothing is written
//	triage loop start <topic> -session <name> [-pilot] [-place <slug>,...]
//	triage loop stuck <page-id> -token <token> -reason <why>
//	                          stop on a page and say why, for a person
//	triage loop release <page-id> -session <name>
//	triage loop hold <page-id> -reason <why> [-until YYYY-MM-DD] -by <name>
//	triage loop reread <draft-id>...                  statements approved before the reader's present rules are read again
//	triage loop reset <draft-id>                      throw away a draft only the loop wrote; the next run starts from the live page
//

func loop(ctx context.Context, pg *store.PG, args []string) {
	if len(args) == 0 {
		usage()
	}
	switch args[0] {
	case "page":
		loopPage(ctx, pg, args[1:])
	case "start":
		loopStart(ctx, pg, args[1:])
	case "claim":
		loopClaim(ctx, pg, args[1:])
	case "change":
		loopChange(ctx, pg, args[1:])
	case "stuck":
		loopStuck(ctx, pg, args[1:])
	case "release":
		loopRelease(ctx, pg, args[1:])
	case "hold":
		loopHold(ctx, pg, args[1:])
	case "todo":
		// A to-do the session leaves for the loop on a draft: work a check
		// cannot see, such as a merged statement that dropped a fact. The
		// loop does it by a change that names it.
		fs := flag.NewFlagSet("loop todo", flag.ExitOnError)
		keys := fs.String("keys", "", "the statements it is about, separated by commas")
		note := fs.String("note", "", "what to do")
		id := idAndFlags(fs, args[1:])
		if strings.TrimSpace(*note) == "" {
			fatal(errors.New("loop todo: say what to do, with -note"))
		}
		var ks []string
		for _, k := range strings.Split(*keys, ",") {
			if k = strings.TrimSpace(k); k != "" {
				ks = append(ks, k)
			}
		}
		flagID, _, err := pg.FilePageFlag(ctx, id, store.PageFlagTodo, *note, ks, store.ActorPageLoop)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("page %d: to-do %d filed on %d statement(s)\n", id, flagID, len(ks))
	case "reread":
		// A draft with nothing failing, whose statements were approved
		// under older rules: they count as unread again.
		if len(args) < 2 {
			fatal(errors.New("loop reread: name the draft ids"))
		}
		for _, a := range args[1:] {
			id, err := strconv.ParseInt(a, 10, 64)
			if err != nil {
				fatal(fmt.Errorf("loop reread: page id: %w", err))
			}
			n, err := pg.RereadPage(ctx, id)
			if err != nil {
				fatal(err)
			}
			fmt.Printf("page %d: %d statement(s) to read again\n", id, n)
		}
	case "retry":
		fs := flag.NewFlagSet("loop retry", flag.ExitOnError)
		reason := fs.String("reason", "", "what was fixed in the command since the page stuck")
		id := idAndFlags(fs, args[1:])
		if err := pg.RetryAfterFix(ctx, id, *reason); err != nil {
			fatal(err)
		}
		fmt.Printf("page %d is no longer stuck; the next run can take it\n", id)
	case "nolaw":
		loopNoLaw(ctx, pg, args[1:])
	case "nolaw-check":
		loopNoLawCheck(ctx, pg, args[1:])
	case "nostep":
		// The research agent's finding that the law lets the renter act
		// and sets no step. A second search confirms it (loop nolaw-check).
		fs := flag.NewFlagSet("loop nostep", flag.ExitOnError)
		token := fs.String("token", "", "the research token")
		concept := fs.String("concept", "", "the question's concept slug")
		searched := fs.String("searched", "", "every place searched, separated by semicolons")
		id := idAndFlags(fs, args[1:])
		if err := pg.ProposeNoStep(ctx, id, *token, *concept, strings.Split(*searched, ";")); err != nil {
			fatal(err)
		}
		fmt.Printf("page %d: the finding that the law sets no step for %s waits for a second search\n", id, *concept)
	case "settle":
		// A person's decision on a second search that came back in doubt.
		fs := flag.NewFlagSet("loop settle", flag.ExitOnError)
		concept := fs.String("concept", "", "the question's concept slug")
		as := fs.String("as", "", "no-step or guide")
		by := fs.String("by", "", "the reviewer who decided")
		note := fs.String("note", "", "why")
		todo := fs.Int64("todo", 0, "the to-do the second search filed, closed with the decision")
		id := idAndFlags(fs, args[1:])
		if err := pg.SettleSearch(ctx, id, *concept, *as, *by, *note); err != nil {
			fatal(err)
		}
		if *todo != 0 {
			if err := pg.ClosePageFlag(ctx, *todo, *by, *note); err != nil {
				fatal(err)
			}
		}
		fmt.Printf("page %d: %s settled as %s by %s\n", id, *concept, *as, *by)
	case "sections":
		loopSections(ctx, pg, args[1:])
	case "reset":
		fs := flag.NewFlagSet("loop reset", flag.ExitOnError)
		id := idAndFlags(fs, args[1:])
		if err := pg.ResetLoopDraft(ctx, id); err != nil {
			fatal(err)
		}
		fmt.Printf("draft %d is gone; the next run starts from the live page\n", id)
	default:
		loopTopic(ctx, pg, args)
	}
}

// idAndFlags reads a leading page id and parses the rest as flags.
func idAndFlags(fs *flag.FlagSet, args []string) int64 {
	if len(args) == 0 {
		fatal(fmt.Errorf("%s: name a page id", fs.Name()))
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		fatal(fmt.Errorf("%s: page id: %w", fs.Name(), err))
	}
	if err := fs.Parse(args[1:]); err != nil {
		fatal(err)
	}
	return id
}

type loopRow struct {
	Place         string `json:"place"`
	PlaceSlug     string `json:"place_slug"`
	PageID        int64  `json:"page_id,omitempty"`
	LiveID        int64  `json:"live_id,omitempty"`
	Status        string `json:"status,omitempty"`
	State         string `json:"state"`
	Why           string `json:"why,omitempty"`
	Fails         int    `json:"fails"`
	Unread        int    `json:"unread,omitempty"`
	Gaps          int    `json:"gaps,omitempty"`
	ClaimsChanged int    `json:"claims_changed,omitempty"`
	LawChanged    bool   `json:"law_changed,omitempty"`
	ClaimedBy     string `json:"claimed_by,omitempty"`
	Kept          int    `json:"kept,omitempty"`
	Discarded     int    `json:"discarded,omitempty"`
}

func loopTopic(ctx context.Context, pg *store.PG, args []string) {
	topic := args[0]
	fs := flag.NewFlagSet("loop", flag.ExitOnError)
	pilot := fs.Bool("pilot", false, "only the three pilot states")
	place := fs.String("place", "", "only these places, comma separated slugs")
	state := fs.String("state", "", "only pages in this state: done, ready, fixing, stuck, confirm, held, none")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args[1:]); err != nil {
		fatal(err)
	}
	pages, err := pg.TopicPages(ctx, topic)
	if err != nil {
		fatal(err)
	}
	var want []string
	if *pilot {
		want = store.PilotPlaces
	}
	if *place != "" {
		want = strings.Split(*place, ",")
	}
	var rows []loopRow
	seen := map[string]bool{}
	for _, p := range pages {
		seen[p.PlaceSlug] = true
		if len(want) > 0 && !slices.Contains(want, p.PlaceSlug) {
			continue
		}
		if *state != "" && p.State != *state {
			continue
		}
		rows = append(rows, loopRow{Place: p.Place, PlaceSlug: p.PlaceSlug, PageID: p.PageID, LiveID: p.LiveID, Status: p.Status,
			State: p.State, Why: p.Why, Fails: p.Fails, Unread: p.Unread, Gaps: len(p.Gaps), ClaimsChanged: p.ClaimsChanged,
			LawChanged: p.LawChanged, ClaimedBy: p.ClaimedBy, Kept: p.Kept, Discarded: p.Discarded})
	}
	for _, w := range want {
		if !seen[w] {
			fmt.Fprintf(os.Stderr, "note: no place %q on this topic\n", w)
		}
	}
	if *asJSON {
		emit(rows)
		return
	}
	c := store.CountTopic(topic, topic, pages)
	fmt.Printf("%s: %d of %d done · %d ready · %d being fixed · %d stuck · %d to confirm · %d held · %d law changed\n",
		topic, c.Done, c.Places, c.Ready, c.Fixing, c.Stuck, c.Confirm, c.Held, c.LawChanged)
	passed, err := pg.PilotOf(ctx, topic)
	if err != nil {
		fatal(err)
	}
	if passed.At == nil {
		fmt.Printf("pilot not passed: only %s can be claimed\n\n", strings.Join(store.PilotPlaces, ", "))
	} else {
		fmt.Printf("pilot passed by %s on %s\n\n", passed.By, passed.At.Format("2006-01-02"))
	}
	for _, r := range rows {
		id := "-"
		if r.PageID != 0 {
			id = strconv.FormatInt(r.PageID, 10)
			if r.Status == "published" {
				id += " live"
			}
		}
		line := fmt.Sprintf("%-22s %-7s %-12s", r.Place, r.State, id)
		switch {
		case r.Why != "":
			line += " " + r.Why
		case r.State == store.PageFixing && r.PageID != 0:
			line += fmt.Sprintf(" %d fail, %d unread, %d gaps", r.Fails, r.Unread, r.Gaps)
		case r.State == store.PageReady && r.ClaimsChanged > 0:
			line += fmt.Sprintf(" %d claims changed", r.ClaimsChanged)
		}
		if r.ClaimedBy != "" {
			line += " [claimed by " + r.ClaimedBy + "]"
		}
		fmt.Println(strings.TrimRight(line, " "))
	}
}

type loopStatement struct {
	Position  int           `json:"position"`
	Key       string        `json:"key"`
	Locked    bool          `json:"locked"`
	BodyMD    string        `json:"body_md"`
	Concept   string        `json:"concept,omitempty"`
	Stage     string        `json:"stage,omitempty"`
	Citations []citationOut `json:"citations"`
	Fails     []loopFinding `json:"fails,omitempty"`
	Todos     []noteOut     `json:"todos,omitempty"`
	Notes     []string      `json:"notes,omitempty"`
	Tips      []string      `json:"tips,omitempty"`
}

type loopFinding struct {
	Check  string `json:"check"`
	Group  string `json:"group"`
	Part   string `json:"shape_part,omitempty"`
	Detail string `json:"detail"`
	Hint   bool   `json:"hint,omitempty"`
}

type loopPageOut struct {
	PageID int64  `json:"page_id"`
	Status string `json:"status"`
	Topic  string `json:"topic"`
	Place  string `json:"place"`
	Title  string `json:"title"`
	// IntroTopicOpens and IntroTopicCloses are the lines the topic says on
	// every page, before and after the page's own. Intro is the page's
	// own lines, the only ones an intro move changes. IntroRule is what
	// the topic asks of them.
	IntroTopicOpens  string `json:"intro_topic_opens,omitempty"`
	Intro            string `json:"intro"`
	IntroTopicCloses string `json:"intro_topic_closes,omitempty"`
	IntroRule        string `json:"intro_rule,omitempty"`
	// Short says the place has little law on the topic: the page is a
	// short one, with a lower cap.
	Short       bool                 `json:"short,omitempty"`
	LiveID      int64                `json:"live_id,omitempty"`
	ClaimedBy   string               `json:"claimed_by,omitempty"`
	StuckReason string               `json:"stuck_reason,omitempty"`
	PageFails   []loopFinding        `json:"page_fails,omitempty"`
	Gaps        []store.AuditConcept `json:"gaps,omitempty"`
	PageTodos   []pageFlagOut        `json:"page_todos,omitempty"`
	PageNotes   []string             `json:"page_notes,omitempty"`
	// NoLawWaiting is the questions a research agent found no law for, each
	// waiting for a second search.
	NoLawWaiting []string `json:"nolaw_waiting,omitempty"`
	// Sections is each section with its standing verdict from the section
	// read, on a topic that takes one.
	Sections      []store.PageSection `json:"sections,omitempty"`
	Statements    []loopStatement     `json:"statements"`
	RecentDiscard []string            `json:"recent_discards,omitempty"`
}

func finding(f store.AuditFinding) loopFinding {
	out := loopFinding{Check: f.Code, Group: f.Group, Part: f.Part, Detail: f.Detail, Hint: f.Hint}
	// A code quote waiting for a person's read (ADR-038) is not the
	// agent's to fix: it is shown as a hint.
	if f.Code == "to-confirm" {
		out.Hint = true
	}
	return out
}

func loopPage(ctx context.Context, pg *store.PG, args []string) {
	id := idAndFlags(flag.NewFlagSet("loop page", flag.ExitOnError), args)
	pw, err := pg.AuthorGetPlaybook(ctx, id)
	if err != nil {
		fatal(err)
	}
	audit, err := pg.AuditPage(ctx, id)
	if err != nil {
		fatal(err)
	}
	work, err := pg.PageWork(ctx, id)
	if err != nil {
		fatal(err)
	}
	out := loopPageOut{PageID: id, Status: pw.Status, Topic: pw.Topic.Slug, Place: pw.Jurisdiction.Slug, Title: pw.Title,
		ClaimedBy: work.ClaimedBy, StuckReason: work.StuckReason, Gaps: audit.Gaps,
		IntroTopicOpens: pw.Topic.IntroBefore, Intro: pw.IntroMD, IntroTopicCloses: pw.Topic.IntroAfter}
	out.IntroRule = audit.IntroRule
	out.Short = audit.Short
	byKey := map[string][]loopFinding{}
	for _, f := range audit.Findings {
		if f.Key == "" {
			out.PageFails = append(out.PageFails, finding(f))
			continue
		}
		byKey[f.Key] = append(byKey[f.Key], finding(f))
	}
	waiting, err := pg.OpenNoLawProposals(ctx, id)
	if err != nil {
		fatal(err)
	}
	for _, w := range waiting {
		out.NoLawWaiting = append(out.NoLawWaiting, w.Concept)
	}
	flags, err := pg.OpenPageFlags(ctx, id)
	if err != nil {
		fatal(err)
	}
	for _, f := range flags {
		out.PageTodos = append(out.PageTodos, pageFlagOut{ID: f.ID, PlaybookID: f.PlaybookID, Kind: f.Kind, Note: f.Note, Keys: f.Keys, FiledBy: f.FiledBy})
	}
	todoRows, err := pg.ListProposalsByReason(ctx, "pending", "note")
	if err != nil {
		fatal(err)
	}
	todos := map[string][]noteOut{}
	for _, r := range todoRows {
		if r.TargetPlaybookID != id {
			continue
		}
		var f store.ReviewerFlagEvidence
		if json.Unmarshal(r.Evidence, &f) == nil {
			todos[r.StatementKey] = append(todos[r.StatementKey], noteOut{ID: r.ID, Note: f.Note})
		}
	}
	refs, err := pg.ReferenceNotes(ctx, audit.Keys)
	if err != nil {
		fatal(err)
	}
	tips := map[string][]string{}
	for _, a := range pw.Advice {
		if a.StatementKey == "" {
			out.PageNotes = append(out.PageNotes, a.Slug)
			continue
		}
		tips[a.StatementKey] = append(tips[a.StatementKey], a.Slug)
	}
	for i, st := range pw.Statements {
		so := loopStatement{Position: i + 1, Key: st.Key, Locked: !audit.Unlocked[st.Key], BodyMD: st.BodyMD, Concept: st.ConceptSlug,
			Stage: st.Stage, Fails: byKey[st.Key], Todos: todos[st.Key], Tips: tips[st.Key]}
		for _, n := range refs[st.Key] {
			so.Notes = append(so.Notes, n.Body)
		}
		for _, c := range st.Citations {
			so.Citations = append(so.Citations, citationOut{URL: c.SourceURL, Publisher: c.Publisher, Kind: c.SourceKind, Locator: c.Locator, Quote: c.Quote})
		}
		out.Statements = append(out.Statements, so)
	}
	if out.Sections, err = pg.PageSections(ctx, id); err != nil {
		fatal(err)
	}
	steps, err := pg.PageSteps(ctx, id)
	if err != nil {
		fatal(err)
	}
	seen := map[int64]bool{}
	for _, s := range steps {
		if s.Kept || seen[s.ChangeID] || len(out.RecentDiscard) >= 5 {
			continue
		}
		seen[s.ChangeID] = true
		out.RecentDiscard = append(out.RecentDiscard, fmt.Sprintf("%s for %s: %s", s.Kind, s.Check, s.Why))
	}
	emit(out)
}

func loopClaim(ctx context.Context, pg *store.PG, args []string) {
	fs := flag.NewFlagSet("loop claim", flag.ExitOnError)
	session := fs.String("session", "", "the name of this run")
	codeStates := fs.Bool("code-states", false, "also take pages in Arkansas, Georgia, Mississippi and Tennessee, which are set aside for their own batch")
	id := idAndFlags(fs, args)
	if *session == "" {
		fatal(errors.New("loop claim: -session names this run"))
	}
	store.CodeStatesOpen = *codeStates
	draft, err := claimDraft(ctx, pg, id, *session)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("claimed %d for %s\n", draft, *session)
}

// claimDraft claims a page for a run and returns the draft the run works: the
// page itself, or the draft revision of a live page, opened when there is
// none. The claim is asked before a revision is opened, so a refused claim
// leaves nothing behind.
func claimDraft(ctx context.Context, pg *store.PG, id int64, session string) (int64, error) {
	if err := pg.CheckClaim(ctx, id, session); err != nil {
		return 0, err
	}
	pb, err := pg.AuthorGetPlaybook(ctx, id)
	if err != nil {
		return 0, err
	}
	draft := id
	switch pb.Status {
	case "draft":
	case "published":
		if draft, err = pg.DraftInSlot(ctx, pb.Jurisdiction.Slug, pb.Topic.Slug, pb.Language); err != nil {
			return 0, err
		}
		if draft == 0 {
			if err := pg.IngestPlaybook(ctx, revisionOf(pb, store.ActorPageLoop)); err != nil {
				return 0, fmt.Errorf("open a revision of page %d: %w", id, err)
			}
			if draft, err = pg.DraftInSlot(ctx, pb.Jurisdiction.Slug, pb.Topic.Slug, pb.Language); err != nil {
				return 0, err
			}
		}
	default:
		return 0, fmt.Errorf("page %d is %s; the loop works drafts and live pages", id, pb.Status)
	}
	return draft, pg.ClaimPage(ctx, draft, session)
}

// startRow is one page a run has taken, with the token of each of its three
// agents.
type startRow struct {
	Place    string `json:"place"`
	Page     int64  `json:"page"`
	Fixer    string `json:"fixer"`
	Research string `json:"research"`
	Reader   string `json:"reader"`
	Checker  string `json:"checker"`
	Section  string `json:"section"`
	// Session is the run's name. An agent that finds the page given back
	// claims it again under this name.
	Session string `json:"session"`
	// Unread counts the statements the reader has not passed.
	Unread int `json:"unread"`
	// Short says the page is a short one: the workflow tells its agents
	// what a short page holds.
	Short bool `json:"short,omitempty"`
}

// loopStart takes the pages of a topic that have work left, as many as a
// run may hold, and gives out one token for each agent of each page. Its
// output is the input of the page-loop workflow. A place it could not take
// is printed with the reason.
func loopStart(ctx context.Context, pg *store.PG, args []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fatal(errors.New("loop start: name a topic"))
	}
	topic := args[0]
	fs := flag.NewFlagSet("loop start", flag.ExitOnError)
	session := fs.String("session", "", "the name of this run")
	codeStates := fs.Bool("code-states", false, "also take pages in Arkansas, Georgia, Mississippi and Tennessee, which are set aside for their own batch")
	pilot := fs.Bool("pilot", false, "only the three pilot states")
	place := fs.String("place", "", "only these places, comma separated slugs")
	read := fs.Bool("read", false, "take the pages where no check fails and a read is left: statements the reader has not passed, or sections not read")
	if err := fs.Parse(args[1:]); err != nil {
		fatal(err)
	}
	if *session == "" {
		fatal(errors.New("loop start: -session names this run"))
	}
	store.CodeStatesOpen = *codeStates
	pages, err := pg.TopicPages(ctx, topic)
	if err != nil {
		fatal(err)
	}
	var want []string
	if *pilot {
		want = store.PilotPlaces
	}
	if *place != "" {
		want = strings.Split(*place, ",")
	}
	out := []startRow{}
	for _, p := range pages {
		if p.PageID == 0 || p.State != store.PageFixing || (len(want) > 0 && !slices.Contains(want, p.PlaceSlug)) {
			continue
		}
		if (p.Fails == 0) != *read {
			// With nothing failing, only a read is left: the statements the
			// reader has not passed, or the sections. That is a -read run.
			continue
		}
		draft, err := claimDraft(ctx, pg, p.PageID, *session)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: not taken: %v\n", p.Place, err)
			if errors.Is(err, store.ErrSetAside) {
				continue
			}
			if strings.Contains(err.Error(), "already holds") {
				break
			}
			continue
		}
		row := startRow{Place: p.Place, Page: draft, Session: *session, Unread: p.Unread}
		if a, err := pg.AuditPage(ctx, draft); err == nil {
			row.Short = a.Short
		}
		for role, into := range map[string]*string{store.RoleFixer: &row.Fixer, store.RoleResearch: &row.Research, store.RoleReader: &row.Reader, store.RoleChecker: &row.Checker, store.RoleSection: &row.Section} {
			if *into, err = pg.MintAgent(ctx, *session, role, draft); err != nil {
				fatal(err)
			}
		}
		out = append(out, row)
	}
	emit(out)
	fmt.Fprintf(os.Stderr, "%d page(s) taken for %s\n", len(out), *session)
}

// changeFile is one change as an agent writes it: sources by URL, as on a
// propose file.
type changeFile struct {
	Page          int64      `json:"page"`
	Check         string     `json:"check"`
	Key           string     `json:"key,omitempty"`
	Why           string     `json:"why,omitempty"`
	Resolves      []int64    `json:"resolves,omitempty"`
	ResolvesFlags []int64    `json:"resolves_page_todos,omitempty"`
	Moves         []moveFile `json:"moves"`
}

type moveFile struct {
	Kind string `json:"kind"`
	Key  string `json:"key,omitempty"`
	// Body, Concept, Stage and Citations are the short forms for words,
	// label and quote moves. Statement carries a whole statement for claim,
	// add and merge, followers included.
	Body      string                   `json:"body,omitempty"`
	Concept   string                   `json:"concept,omitempty"`
	Stage     string                   `json:"stage,omitempty"`
	Citations []store.ProposedCitation `json:"citations,omitempty"`
	Statement *store.ProposedStatement `json:"statement,omitempty"`
	MergeKey  string                   `json:"merge_key,omitempty"`
	After     string                   `json:"after,omitempty"`
	Order     []string                 `json:"order,omitempty"`
	Advice    string                   `json:"advice,omitempty"`
	// Explain: a words move that adds a sentence on what the rule means
	// for the renter. The statement then also cites the site.
	Explain bool `json:"explain,omitempty"`
}

func loopChange(ctx context.Context, pg *store.PG, args []string) {
	if len(args) == 0 {
		fatal(errors.New("loop change: name a changes file"))
	}
	path := args[0]
	fs := flag.NewFlagSet("loop change", flag.ExitOnError)
	token := fs.String("token", "", "the token this agent was given")
	apply := fs.Bool("apply", false, "write the kept changes; default judges them and writes nothing")
	if err := fs.Parse(args[1:]); err != nil {
		fatal(err)
	}
	agent, err := pg.AgentOf(ctx, *token)
	if err != nil {
		fatal(err)
	}
	raw, err := os.ReadFile(path) // #nosec G304 G703 -- the file named on the command line is the job
	if err != nil {
		fatal(err)
	}
	var changes []changeFile
	if err := json.Unmarshal(raw, &changes); err != nil {
		fatal(fmt.Errorf("decode %s: %w", path, err))
	}
	editorial, err := pg.GetEditorialSource(ctx)
	if err != nil {
		fatal(err)
	}
	var urls []string
	for _, c := range changes {
		for _, m := range c.Moves {
			for _, pc := range m.Citations {
				urls = append(urls, pc.URL)
			}
			if m.Statement != nil {
				urls = append(urls, proposedURLs(*m.Statement)...)
			}
		}
	}
	// Every quote is read against the live source from this machine. No
	// agent's word stands in for the read (ADR-037 D12): a quote that is not
	// found, or whose source cannot be read from here, is not tried.
	live := drafting.NoOverride(drafting.PrefetchedQuoteCheck(urls, fetchWorkers))
	var missed []string
	check := func(ctx context.Context, n int, url, quote string) drafting.QuoteVerdict {
		v := live(ctx, n, url, quote)
		// A code only a person reads is stored unconfirmed and waits for
		// that read (ADR-038). Every other quote is read now.
		if !v.Verified && !v.PersonRead {
			missed = append(missed, url)
		}
		return v
	}

	kept, discarded := 0, 0
	for n, cf := range changes {
		if cf.Page != agent.Page {
			fatal(fmt.Errorf("change %d is for page %d; this token works page %d only", n+1, cf.Page, agent.Page))
		}
		pb, err := pg.AuthorGetPlaybook(ctx, cf.Page)
		if err != nil {
			fatal(fmt.Errorf("change %d: page %d: %w", n+1, cf.Page, err))
		}
		resolve := func(ps store.ProposedStatement) (store.IngestStatementParams, error) {
			// The code page of another state is not this page's law.
			for _, pc := range ps.Citations {
				if u := strings.TrimSpace(pc.URL); store.PersonReadSource(u) && u != store.PersonReadCode(statePlace(pb.Jurisdiction)) {
					return store.IngestStatementParams{}, fmt.Errorf("%s is not the code page of %s; only Arkansas, Georgia, Mississippi and Tennessee pages cite their code this way", u, pb.Jurisdiction.Name)
				}
			}
			return drafting.ResolveStatement(ctx, pg, check, ps, ps.BodyMD, editorial.ID, &pb.Jurisdiction.ID, 0, store.ActorPageLoop, store.ActorPageLoop)
		}
		c := store.Change{PlaybookID: cf.Page, Check: cf.Check, CheckKey: cf.Key, Resolves: cf.Resolves, ResolvesFlags: cf.ResolvesFlags,
			By: store.ActorPageLoop, Session: agent.Session, Role: agent.Role, Why: cf.Why, DryRun: !*apply}
		var bad error
		for i, mf := range cf.Moves {
			m := store.Move{Kind: mf.Kind, Key: mf.Key, MergeKey: mf.MergeKey, After: mf.After, Order: mf.Order, Advice: mf.Advice}
			if mf.Explain {
				if mf.Kind != store.MoveWords {
					bad = fmt.Errorf("move %d: \"explain\" goes on a words move only", i+1)
					break
				}
				m.Explain = true
				mf.Citations = []store.ProposedCitation{{URL: "/editorial", Kind: "editorial", Editorial: true}}
			}
			if mf.Kind == store.MoveIntro {
				// The page's own intro lines carry no citation.
				m.Statement.BodyMD = mf.Body
				c.Moves = append(c.Moves, m)
				continue
			}
			ps := store.ProposedStatement{BodyMD: mf.Body, Concept: mf.Concept, Stage: mf.Stage, Citations: mf.Citations}
			if mf.Statement != nil {
				ps = *mf.Statement
			}
			missed = nil
			if m.Statement, err = resolve(ps); err != nil {
				bad = fmt.Errorf("move %d: %w", i+1, err)
				break
			}
			for j, f := range ps.Followers {
				fs, err := resolve(f)
				if err != nil {
					bad = fmt.Errorf("move %d, follower %d: %w", i+1, j+1, err)
					break
				}
				m.Followers = append(m.Followers, fs)
			}
			// A merge carries quotes that were read when they were stored.
			// A move that brings a quote has it read now.
			if bad == nil && len(missed) > 0 && (m.Kind == store.MoveQuote || m.Kind == store.MoveClaim || m.Kind == store.MoveAdd) {
				bad = fmt.Errorf("move %d: a quote was not found in the live source, or the source could not be read from here (%s); the quote is stored word for word from a source this command can read", i+1, strings.Join(slices.Compact(missed), ", "))
				break
			}
			c.Moves = append(c.Moves, m)
		}
		label := fmt.Sprintf("change %d · page %d · %s", n+1, cf.Page, cf.Check)
		if bad != nil {
			discarded++
			fmt.Printf("%s\n    not tried: %v\n", label, bad)
			continue
		}
		res, err := pg.ApplyChange(ctx, c)
		if err != nil {
			fatal(fmt.Errorf("%s: %w", label, err))
		}
		switch {
		case res.Kept && *apply:
			kept++
			fmt.Printf("%s\n    kept: failing checks %d -> %d\n", label, res.FailsBefore, res.FailsAfter)
		case res.Kept:
			kept++
			fmt.Printf("%s\n    would be kept: failing checks %d -> %d\n", label, res.FailsBefore, res.FailsAfter)
		default:
			discarded++
			fmt.Printf("%s\n    discarded: %s\n", label, res.Why)
			if res.Stop {
				fmt.Printf("    STOP: record page %d as stuck (triage loop stuck %d -token ... -reason ...)\n", cf.Page, cf.Page)
			}
		}
	}
	if *apply {
		fmt.Printf("%d changes; %d kept; %d discarded\n", len(changes), kept, discarded)
	} else {
		fmt.Printf("%d changes; %d would be kept; %d would be discarded; nothing written (add -apply)\n", len(changes), kept, discarded)
	}
}

// loopNoLaw is the research agent's finding that the place has no law for
// one of the page's questions. Nothing is filed until a second agent has
// searched too (loop nolaw-check).
func loopNoLaw(ctx context.Context, pg *store.PG, args []string) {
	fs := flag.NewFlagSet("loop nolaw", flag.ExitOnError)
	token := fs.String("token", "", "the research token")
	concept := fs.String("concept", "", "the question's concept slug, as the page's gaps name it")
	searched := fs.String("searched", "", "every place searched, separated by semicolons")
	id := idAndFlags(fs, args)
	if err := pg.ProposeNoLaw(ctx, id, *token, *concept, strings.Split(*searched, ";")); err != nil {
		fatal(err)
	}
	fmt.Printf("page %d: the finding for %s waits for a second search; nothing is filed yet\n", id, *concept)
}

// loopNoLawCheck records the second search.
func loopNoLawCheck(ctx context.Context, pg *store.PG, args []string) {
	fs := flag.NewFlagSet("loop nolaw-check", flag.ExitOnError)
	token := fs.String("token", "", "the checker token")
	concept := fs.String("concept", "", "the question's concept slug")
	result := fs.String("result", "", "none: you found no law either; found: you found law on the question; guide: you found no law, and the state's own guide for renters answers the question; near: you found no law that answers the question, and a statute or a ruling on a rented home gives the renter something else for the same problem; legalaid: you found no law and no state guide, and a legal aid group's guide for renters of the state answers the question")
	searched := fs.String("searched", "", "every place searched, separated by semicolons")
	note := fs.String("note", "", "with -result found, guide, near or legalaid: the source, its address and what it says")
	id := idAndFlags(fs, args)
	if *result == "guide" || *result == "near" || *result == "legalaid" {
		if err := pg.CheckNoLawGuide(ctx, id, *token, *concept, strings.Split(*searched, ";"), *note); err != nil {
			fatal(err)
		}
		fmt.Printf("page %d: no law found for %s, and what was found is on record; the page may now say what it says\n", id, *concept)
		return
	}
	if *result != "none" && *result != "found" {
		fatal(errors.New("loop nolaw-check: -result is none, found, guide, near or legalaid"))
	}
	filed, err := pg.CheckNoLaw(ctx, id, *token, *concept, *result == "found", strings.Split(*searched, ";"), *note)
	if err != nil {
		fatal(err)
	}
	if filed {
		fmt.Printf("page %d: no law found for %s is on record, with both searches\n", id, *concept)
		return
	}
	fmt.Printf("page %d: nothing filed for %s; what you found is a to-do on the page\n", id, *concept)
}

// statePlace is the slug of the state a page's place is in: the place
// itself for a state, its parent for a city.
func statePlace(j store.Jurisdiction) string {
	if j.Kind == "city" {
		return j.ParentSlug
	}
	return j.Slug
}

// agentFor reads a token and holds it to its page.
func agentFor(ctx context.Context, pg *store.PG, token string, page int64) store.LoopAgent {
	a, err := pg.AgentOf(ctx, token)
	if err != nil {
		fatal(err)
	}
	if a.Page != page {
		fatal(fmt.Errorf("this token works page %d only", a.Page))
	}
	return a
}

func loopStuck(ctx context.Context, pg *store.PG, args []string) {
	fs := flag.NewFlagSet("loop stuck", flag.ExitOnError)
	reason := fs.String("reason", "", "why the agent stopped, for a person: one or two short sentences")
	token := fs.String("token", "", "the token this agent was given")
	id := idAndFlags(fs, args)
	agent := agentFor(ctx, pg, *token, id)
	if err := pg.MarkPageStuck(ctx, id, agent.Session, agent.Role, *reason); err != nil {
		fatal(err)
	}
	fmt.Printf("page %d is stuck: %s\n", id, strings.TrimSpace(*reason))
}

func loopRelease(ctx context.Context, pg *store.PG, args []string) {
	fs := flag.NewFlagSet("loop release", flag.ExitOnError)
	token := fs.String("token", "", "the token this agent was given")
	id := idAndFlags(fs, args)
	if err := pg.ReleasePage(ctx, id, agentFor(ctx, pg, *token, id).Session); err != nil {
		fatal(err)
	}
	fmt.Printf("released %d\n", id)
}

func loopHold(ctx context.Context, pg *store.PG, args []string) {
	fs := flag.NewFlagSet("loop hold", flag.ExitOnError)
	reason := fs.String("reason", "", "why the page is left alone")
	until := fs.String("until", "", "the date to look again, YYYY-MM-DD")
	by := fs.String("by", "", "who holds it")
	kind := fs.String("kind", "", "what the page needs from a person: read-law, add-source, decide or confirm-quotes")
	id := idAndFlags(fs, args)
	// With a kind and no reason, name what a page already held needs.
	if strings.TrimSpace(*reason) == "" && *kind != "" {
		if err := pg.SetHoldAction(ctx, id, *kind); err != nil {
			fatal(err)
		}
		fmt.Printf("page %d needs: %s\n", id, *kind)
		return
	}
	var again *time.Time
	if *until != "" {
		d, err := time.Parse("2006-01-02", *until)
		if err != nil {
			fatal(fmt.Errorf("loop hold: -until: %w", err))
		}
		again = &d
	}
	if err := pg.HoldPage(ctx, id, *reason, again, *by); err != nil {
		fatal(err)
	}
	if *kind != "" {
		if err := pg.SetHoldAction(ctx, id, *kind); err != nil {
			fatal(err)
		}
	}
	fmt.Printf("page %d is held: %s\n", id, strings.TrimSpace(*reason))
}

// sectionsFile is one section read as the reader writes it: a verdict for
// every section of the page.
type sectionsFile struct {
	Page     int64                  `json:"page"`
	Sections []store.SectionVerdict `json:"sections"`
}

// loopSections files the section reader's verdicts on a page. Every rule is
// the command's: who may read, when, that the read covers every section,
// and what a failure leaves behind.
func loopSections(ctx context.Context, pg *store.PG, args []string) {
	if len(args) < 2 {
		fatal(errors.New("loop sections <id> <file.json> -token <section reader's token>"))
	}
	fs := flag.NewFlagSet("loop sections", flag.ExitOnError)
	token := fs.String("token", "", "the section reader's token")
	id := idAndFlags(fs, append([]string{args[0]}, args[2:]...))
	raw, err := os.ReadFile(args[1]) // #nosec G304 G703 -- the file named on the command line is the job
	if err != nil {
		fatal(err)
	}
	var f sectionsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		fatal(fmt.Errorf("%s: %w", args[1], err))
	}
	if f.Page != 0 && f.Page != id {
		fatal(fmt.Errorf("the file is for page %d, not page %d", f.Page, id))
	}
	a, err := pg.SectionReaderMayRead(ctx, id, *token)
	if err != nil {
		fatal(err)
	}
	res, err := pg.RecordSectionReads(ctx, id, a.Session, store.ActorPageLoop, f.Sections)
	if err != nil {
		fatal(err)
	}
	emit(res)
}
