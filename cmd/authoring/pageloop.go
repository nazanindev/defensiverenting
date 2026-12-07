package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// The page loop's three screens (ADR-037 D6): the topics table, one topic's
// places, and one page. They only read what the loop wrote from a local
// session, and take a person's decisions: publish, hold, a to-do, a note, a
// request for another try. Nothing here runs the agent.

type topicsView struct {
	Actor  string
	Topics []store.TopicCount
	Done   int
	Places int
}

// boardCache holds the topics table for ten minutes. Drawing it judges every
// page of every topic, and the table is opened far more often than a page
// changes. Any decision made on these screens clears it.
type boardCache struct {
	mu    sync.Mutex
	at    time.Time
	board []store.TopicCount
}

const boardTTL = 10 * time.Minute

func (c *boardCache) clear() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

func (s *srv) board(r *http.Request) ([]store.TopicCount, error) {
	s.topicBoard.mu.Lock()
	defer s.topicBoard.mu.Unlock()
	if time.Since(s.topicBoard.at) < boardTTL && r.FormValue("fresh") == "" {
		return s.topicBoard.board, nil
	}
	board, err := s.pg.TopicBoard(r.Context())
	if err != nil {
		return nil, err
	}
	s.topicBoard.board, s.topicBoard.at = board, time.Now()
	return board, nil
}

// loopStageView is one stage of the loop with its rules, as the code holds
// them.
type loopStageView struct {
	store.LoopStage
	// InGate marks a stage inside the change command.
	InGate bool
	Rules  []store.LoopRule
}

type loopRulesView struct {
	Actor  string
	Total  int
	Stages []loopStageView
}

// loopRules shows the page loop: its stages and every rule each one
// holds. Nothing here is written by hand; the list comes from the code
// that enforces it (store.LoopRules).
func (s *srv) loopRules(w http.ResponseWriter, r *http.Request) {
	rules := store.LoopRules()
	v := loopRulesView{Actor: actor(r), Total: len(rules)}
	for _, st := range store.LoopStages {
		sv := loopStageView{LoopStage: st, InGate: st.Key != store.StageRun && st.Key != store.StageRead}
		for _, rule := range rules {
			if rule.Stage == st.Key {
				sv.Rules = append(sv.Rules, rule)
			}
		}
		v.Stages = append(v.Stages, sv)
	}
	s.render(w, "loop.html", v)
}

func (s *srv) topics(w http.ResponseWriter, r *http.Request) {
	board, err := s.board(r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	v := topicsView{Actor: actor(r), Topics: board}
	for _, t := range board {
		v.Done += t.Done
		v.Places += t.Places
	}
	s.render(w, "topics.html", v)
}

type topicView struct {
	Actor string
	Slug  string
	Name  string
	Count store.TopicCount
	Pages []store.TopicPage
	// PilotPages is the pilot places' rows while the pilot is not passed.
	// They are shown first, apart from the places that wait for it.
	PilotPages []store.TopicPage
	Shape      *store.TopicShape
	Proposals  []store.ShapeProposal
	Pilot      store.Pilot
	ShowShape  bool
	Msg        string
}

func (s *srv) topic(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	shapes, err := s.pg.TopicShapes(ctx, slug)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if len(shapes) == 0 {
		http.NotFound(w, r)
		return
	}
	pages, err := s.pg.TopicPages(ctx, slug)
	if err != nil {
		s.serverError(w, err)
		return
	}
	props, err := s.pg.OpenShapeProposals(ctx, slug)
	if err != nil {
		s.serverError(w, err)
		return
	}
	pilot, err := s.pg.PilotOf(ctx, slug)
	if err != nil {
		s.serverError(w, err)
		return
	}
	count := store.CountTopic(slug, shapes[0].Name, pages)
	var inPilot []store.TopicPage
	if pilot.At == nil {
		var rest []store.TopicPage
		for _, p := range pages {
			if slices.Contains(store.PilotPlaces, p.PlaceSlug) {
				inPilot = append(inPilot, p)
			} else {
				rest = append(rest, p)
			}
		}
		pages = rest
	}
	s.render(w, "topic.html", topicView{
		Pilot: pilot, PilotPages: inPilot,
		Actor: actor(r), Slug: slug, Name: shapes[0].Name, Count: count,
		Pages: pages, Shape: &shapes[0], Proposals: props, ShowShape: r.FormValue("shape") != "", Msg: r.FormValue("msg"),
	})
}

// topicPath is a topic's screen with a message. The slug comes from the
// route and is escaped; the message is ours.
func topicPath(slug, msg string) string {
	p := "/topics/" + url.PathEscape(slug)
	if msg != "" {
		p += "?msg=" + url.QueryEscape(msg)
	}
	return p
}

// topicPublish publishes every ready page of one topic (D6). Each goes
// through the ordinary publish gate under the person's name; a page that
// stopped being ready since the table was drawn is refused there.
func (s *srv) topicPublish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	pages, err := s.pg.TopicPages(ctx, slug)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var ids []int64
	for _, p := range pages {
		if p.State == store.PageReady {
			ids = append(ids, p.PageID)
		}
	}
	if len(ids) == 0 {
		http.Redirect(w, r, topicPath(slug, "No page is ready."), http.StatusSeeOther) //nolint:gosec // see topicPath
		return
	}
	s.topicBoard.clear()
	out, err := s.pg.PublishReadyDraftsByID(ctx, actor(r), ids)
	if err != nil {
		s.serverError(w, err)
		return
	}
	published := 0
	for _, o := range out {
		if o.Published {
			published++
		}
	}
	msg := fmt.Sprintf("Published %d of %d.", published, len(ids))
	http.Redirect(w, r, topicPath(slug, msg), http.StatusSeeOther) //nolint:gosec // see topicPath
}

// topicPilot passes a topic's pilot, or takes it back. A run may claim only
// the pilot states until a person has passed it here; no command does it.
func (s *srv) topicPilot(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if r.FormValue("undo") != "" {
		if err := s.pg.WithdrawPilot(r.Context(), slug); err != nil {
			s.serverError(w, err)
			return
		}
		http.Redirect(w, r, topicPath(slug, "Pilot taken back."), http.StatusSeeOther) //nolint:gosec // see topicPath
		return
	}
	if err := s.pg.PassPilot(r.Context(), slug, actor(r)); err != nil {
		http.Redirect(w, r, topicPath(slug, "Not passed: "+err.Error()+"."), http.StatusSeeOther) //nolint:gosec // see topicPath
		return
	}
	http.Redirect(w, r, topicPath(slug, "Pilot passed."), http.StatusSeeOther) //nolint:gosec // see topicPath
}

func (s *srv) topicPropose(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	body := strings.TrimSpace(r.FormValue("body"))
	if body == "" {
		http.Redirect(w, r, topicPath(slug, "Write the change first."), http.StatusSeeOther) //nolint:gosec // see topicPath
		return
	}
	if _, err := s.pg.FileShapeProposal(r.Context(), slug, body, actor(r)); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, topicPath(slug, "Proposed. The change is made in a session."), http.StatusSeeOther) //nolint:gosec // see topicPath
}

// loopStatement is one statement on the page screen.
type loopStatement struct {
	N        int
	Key      string
	Body     string
	Question string
	Sources  []loopSource
	Tips     []store.Advice
	Todos    []store.StatementNote
	Notes    []store.ReferenceNote
	Fails    []string
	// Confirm says a code quote on the statement waits for a person's read
	// (ADR-038).
	Confirm bool
}

type loopSource struct {
	Publisher, Locator, Quote, URL string
	// Waiting marks a code quote that waits for a person's read. ReadBy and
	// ReadAt say who last read one and when.
	Waiting bool
	ReadBy  string
	ReadAt  *time.Time
	// Changed is the act found since the last read that names the quote's
	// section; nil when none.
	Changed *store.CodeChange
}

// loopRow is one line of the page: a statement, with the live one beside it
// when the page is a revision.
type loopRow struct {
	// Kind is how the draft statement differs from the live one. Marked
	// rows change the claim and carry a label.
	Kind   string
	Marked bool
	Label  string
	// Split shows two columns: the row differs in a way worth seeing.
	Split bool
	Draft *loopStatement
	Live  *loopStatement
}

type pageView struct {
	Actor     string
	Page      store.PlaybookWithStatements
	Row       store.TopicPage
	Revision  bool
	LiveID    int64
	Rows      []loopRow
	TopNotes  []store.Advice
	PageTodos []store.PageFlag
	Hold      *store.PageFlag
	Discarded []store.PageStep
	// NoLaw is the "searched, no law found" records behind the page.
	NoLaw []noLawView
	Msg   string
}

type noLawView struct {
	Question string
	Record   store.CoverageRecord
}

func (s *srv) loopPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	pw, err := s.pg.AuthorGetPlaybook(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	v := pageView{Actor: actor(r), Page: pw, Msg: r.FormValue("msg")}

	if v.Row, err = s.pg.TopicPageOf(ctx, id); err != nil {
		s.serverError(w, err)
		return
	}
	// A live page with a draft beside it is read on the draft's screen.
	if v.Row.PageID != 0 && v.Row.PageID != id {
		http.Redirect(w, r, "/page/"+strconv.FormatInt(v.Row.PageID, 10), http.StatusSeeOther)
		return
	}

	shapes, err := s.pg.TopicShapes(ctx, pw.Topic.Slug)
	if err != nil {
		s.serverError(w, err)
		return
	}
	question := map[string]string{}
	if len(shapes) > 0 {
		for _, q := range append(shapes[0].Questions, shapes[0].Size.Extras...) {
			question[q.Slug] = q.Question
		}
	}
	codeChanges, err := s.pg.PageCodeChanges(ctx, v.Row.PageID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	records, err := s.pg.PageCoverageRecords(ctx, v.Row.PageID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	for _, rec := range records {
		q := question[rec.ConceptSlug]
		if q == "" {
			q = rec.ConceptSlug
		}
		v.NoLaw = append(v.NoLaw, noLawView{Question: q, Record: rec})
	}
	fails := map[string][]string{}
	for _, f := range v.Row.Findings {
		if f.Key != "" && !f.Hint && f.Code != "unreviewed-statement" && f.Code != "to-confirm" {
			fails[f.Key] = append(fails[f.Key], f.Detail)
		}
	}
	var keys []string
	for _, st := range pw.Statements {
		keys = append(keys, st.Key)
	}
	refs, err := s.pg.ReferenceNotes(ctx, keys)
	if err != nil {
		s.serverError(w, err)
		return
	}
	tips := map[string][]store.Advice{}
	for _, a := range pw.Advice {
		if a.StatementKey == "" {
			v.TopNotes = append(v.TopNotes, a)
			continue
		}
		tips[a.StatementKey] = append(tips[a.StatementKey], a)
	}
	view := func(n int, st store.CitedStatement, draft bool) *loopStatement {
		ls := &loopStatement{N: n, Key: st.Key, Body: st.BodyMD, Question: question[st.ConceptSlug]}
		for _, c := range st.Citations {
			src := loopSource{Publisher: c.Publisher, Locator: c.Locator, Quote: c.Quote, URL: c.SourceURL}
			if store.PersonReadSource(c.SourceURL) {
				src.Changed = store.ChangedSince(codeChanges, c.SourceURL, c.Locator, c.CheckedAt)
				src.Waiting = store.PersonReadWaiting(c.SourceURL, c.Quote, c.CheckedAt) || src.Changed != nil
				if !src.Waiting {
					src.ReadBy, src.ReadAt = c.CheckedBy, c.CheckedAt
				}
				ls.Confirm = ls.Confirm || (draft && src.Waiting)
			}
			ls.Sources = append(ls.Sources, src)
		}
		if draft {
			ls.Tips, ls.Todos, ls.Notes, ls.Fails = tips[st.Key], st.Notes, refs[st.Key], fails[st.Key]
		}
		return ls
	}

	var live store.PlaybookWithStatements
	if v.Row.Revision() {
		v.Revision, v.LiveID = true, v.Row.LiveID
		if live, err = s.pg.AuthorGetPlaybook(ctx, v.Row.LiveID); err != nil {
			s.serverError(w, err)
			return
		}
	}
	if v.Revision {
		rows, _ := store.DiffRows(pw.Statements, live.Statements)
		labels := map[string]string{store.DiffNew: "New", store.DiffRemoved: "Removed", store.DiffSource: "Source changed"}
		for _, d := range rows {
			row := loopRow{Kind: d.Kind, Marked: store.ClaimChanged(d.Kind), Label: labels[d.Kind]}
			if d.Draft >= 0 {
				row.Draft = view(d.Draft+1, pw.Statements[d.Draft], true)
			}
			if d.Live >= 0 {
				row.Live = view(d.Live+1, live.Statements[d.Live], false)
			}
			row.Split = row.Marked || d.Kind == store.DiffWords || d.Kind == store.DiffQuote
			v.Rows = append(v.Rows, row)
		}
	} else {
		for i, st := range pw.Statements {
			v.Rows = append(v.Rows, loopRow{Draft: view(i+1, st, true)})
		}
	}

	flags, err := s.pg.OpenPageFlags(ctx, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	for i, f := range flags {
		if f.Kind == store.PageFlagHeld {
			v.Hold = &flags[i]
			continue
		}
		v.PageTodos = append(v.PageTodos, f)
	}
	steps, err := s.pg.PageSteps(ctx, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	seen := map[int64]bool{}
	for _, st := range steps {
		if !st.Kept && !seen[st.ChangeID] {
			seen[st.ChangeID] = true
			v.Discarded = append(v.Discarded, st)
		}
	}
	s.render(w, "page.html", v)
}

// pagePath is a page's screen with a message. The id is a number; the
// message is ours or a store error, and is escaped.
func pagePath(id int64, msg string) string {
	p := "/page/" + strconv.FormatInt(id, 10)
	if msg != "" {
		p += "?msg=" + url.QueryEscape(msg)
	}
	return p
}

// pageAct runs one decision on a page and returns to its screen.
func (s *srv) pageAct(w http.ResponseWriter, r *http.Request, done string, act func(id int64) error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	msg := done
	s.topicBoard.clear()
	if err := act(id); err != nil {
		msg = "Not saved: " + err.Error()
	}
	http.Redirect(w, r, pagePath(id, msg), http.StatusSeeOther) //nolint:gosec // see pagePath
}

// pageRetry asks the agent to try a page again (D10). The note, when there
// is one, is a to-do for the whole page. The agent picks both up on its
// next local run; nothing runs now.
func (s *srv) pageRetry(w http.ResponseWriter, r *http.Request) {
	s.pageAct(w, r, "Queued for the next run.", func(id int64) error {
		return s.pg.RequestRetry(r.Context(), id, r.FormValue("note"), actor(r))
	})
}

func (s *srv) pageHold(w http.ResponseWriter, r *http.Request) {
	s.pageAct(w, r, "Held.", func(id int64) error {
		var again *time.Time
		if d := strings.TrimSpace(r.FormValue("until")); d != "" {
			t, err := time.Parse("2006-01-02", d)
			if err != nil {
				return errors.New("the date reads as year-month-day")
			}
			again = &t
		}
		return s.pg.HoldPage(r.Context(), id, r.FormValue("reason"), again, actor(r))
	})
}

// pageFlagClose closes a hold or a page to-do from the page screen.
func (s *srv) pageFlagClose(w http.ResponseWriter, r *http.Request) {
	s.pageAct(w, r, "Closed.", func(int64) error {
		flag, err := strconv.ParseInt(r.FormValue("flag"), 10, 64)
		if err != nil {
			return errors.New("no flag named")
		}
		return s.pg.ClosePageFlag(r.Context(), flag, actor(r), r.FormValue("note"))
	})
}

// pageTodo files a to-do on one statement (D7): it holds the page until it
// is closed, and unlocks the statement for the agent.
func (s *srv) pageTodo(w http.ResponseWriter, r *http.Request) {
	s.pageAct(w, r, "To-do filed.", func(id int64) error {
		if strings.TrimSpace(r.FormValue("note")) == "" {
			return errors.New("write the to-do first")
		}
		return s.pg.FlagStatement(r.Context(), id, r.FormValue("key"), r.FormValue("note"), actor(r))
	})
}

// pageNote leaves a reference note on one statement (D7). It never blocks.
func (s *srv) pageNote(w http.ResponseWriter, r *http.Request) {
	s.pageAct(w, r, "Note saved.", func(int64) error {
		_, err := s.pg.FileReferenceNote(r.Context(), r.FormValue("key"), r.FormValue("note"), actor(r))
		return err
	})
}

func (s *srv) pageNoteRemove(w http.ResponseWriter, r *http.Request) {
	s.pageAct(w, r, "Note removed.", func(int64) error {
		note, err := strconv.ParseInt(r.FormValue("note_id"), 10, 64)
		if err != nil {
			return errors.New("no note named")
		}
		return s.pg.RemoveReferenceNote(r.Context(), note, actor(r))
	})
}

// pageConfirm records a person's read of the code quotes on one statement
// (ADR-038): they opened each section on the state's own page and found the
// words.
func (s *srv) pageConfirm(w http.ResponseWriter, r *http.Request) {
	s.pageAct(w, r, "Confirmed.", func(id int64) error {
		n, err := s.pg.ConfirmPersonRead(r.Context(), id, r.FormValue("key"), actor(r))
		if err == nil && n == 0 {
			return errors.New("no quote on that statement waits for a read")
		}
		return err
	})
}

// pagePublish publishes one page from its screen and returns to its topic.
func (s *srv) pagePublish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	pw, err := s.pg.AuthorGetPlaybook(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.topicBoard.clear()
	err = s.pg.AuthorPublishPlaybook(ctx, id, actor(r))
	var npe *store.NotPublishableError
	switch {
	case err == nil:
		http.Redirect(w, r, topicPath(pw.Topic.Slug, "Published "+pw.Jurisdiction.Name+"."), http.StatusSeeOther) //nolint:gosec // see topicPath
	case errors.As(err, &npe):
		http.Redirect(w, r, pagePath(id, fmt.Sprintf("Not published: %d thing(s) still hold this page.", len(npe.Issues))), http.StatusSeeOther) //nolint:gosec // see pagePath
	default:
		s.serverError(w, err)
	}
}
