package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// The page loop (ADR-037): an agent hands in one change aimed at one failing
// check, and the checks decide whether it is kept. These tests pin down the
// lock, the limits of each kind of move, the keep-or-discard rule, the
// two-tries stop, the claim, and the page states.

const (
	loopLocked = "Give the landlord your new address in writing."
	loopHard   = "The landlord shall remit the security deposit to the tenant within thirty days notwithstanding any provision herein to the contrary."
	loopNoFrom = "The landlord has 30 days to return your deposit."
)

// loopPage seeds a draft with three statements: one that passes every
// check, one that fails the voice checks, and one that fails deadline-shape.
func loopPage(t *testing.T) (*store.PG, int64, []string, store.IngestCitationParams) {
	t.Helper()
	pg, id, keys, cite := loopDraft(t)
	passPilot(t, pg, id)
	if err := pg.ClaimPage(context.Background(), id, "test-run"); err != nil {
		t.Fatal(err)
	}
	return pg, id, keys, cite
}

// passPilot marks the pilot of a page's topic as passed, as a person does
// in the authoring app.
func passPilot(t *testing.T, pg *store.PG, page int64) {
	t.Helper()
	if _, err := pg.Pool().Exec(context.Background(), `
		INSERT INTO topic_pilots (topic_id, passed_by) SELECT topic_id, 'Tester' FROM playbooks WHERE id = $1
		ON CONFLICT DO NOTHING`, page); err != nil {
		t.Fatal(err)
	}
}

// loopDraft is loopPage before any run has claimed it, on a topic whose
// pilot is not passed.
func loopDraft(t *testing.T) (*store.PG, int64, []string, store.IngestCitationParams) {
	t.Helper()
	pg, jID, tID := revisionFixture(t)
	ctx := context.Background()
	src, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: "https://example.gov/law-" + t.Name(), Publisher: "Example", Kind: "statute"})
	if err != nil {
		t.Fatal(err)
	}
	cite := store.IngestCitationParams{SourceID: src.ID, Locator: "§ 1", Quote: "verbatim", CheckedNow: true, CheckedBy: "test"}
	stmt := func(body string) store.IngestStatementParams {
		return store.IngestStatementParams{BodyMD: body, Language: "en", Sources: []store.IngestCitationParams{cite}}
	}
	if err := pg.IngestPlaybook(ctx, store.IngestPlaybookParams{
		JurisdictionID: jID, TopicID: tID, Language: "en", Slug: "slug-" + t.Name(),
		Title: "How do I get my deposit back?", IntroMD: "intro", Status: "draft", UpdatedBy: store.ActorDraftingAgent,
		Statements: []store.IngestStatementParams{stmt(loopLocked), stmt(loopHard), stmt(loopNoFrom)},
	}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM playbooks WHERE jurisdiction_id=$1 AND topic_id=$2 AND status='draft'`, jID, tID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return pg, id, statementKeys(t, pg, id), cite
}

func words(page int64, check, key, body string) store.Change {
	return store.Change{PlaybookID: page, Check: check, CheckKey: key, By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch,
		Moves: []store.Move{{Kind: store.MoveWords, Key: key, Statement: store.IngestStatementParams{BodyMD: body}}}}
}

func TestPageLoop_passingStatementIsLocked(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	a, err := pg.AuditPage(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	if a.Unlocked[keys[0]] || !a.Unlocked[keys[1]] || !a.Unlocked[keys[2]] {
		t.Fatalf("unlocked = %v; want only the two failing statements", a.Unlocked)
	}
	c := words(page, "voice", keys[1], "Send the landlord your new address.")
	c.Moves[0].Key = keys[0]
	res, err := pg.ApplyChange(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "locked") {
		t.Fatalf("kept=%v why=%q; a change to a passing statement is discarded as locked", res.Kept, res.Why)
	}
	if got := bodies(t, pg, page); got[0] != loopLocked {
		t.Errorf("locked statement changed to %q", got[0])
	}
	steps, err := pg.PageSteps(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Kept || steps[0].Check != "voice" {
		t.Errorf("steps = %+v; want one discarded attempt on record", steps)
	}
}

func TestPageLoop_wordingFixIsKeptWhenTheCheckPasses(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	plain := "The landlord must send your deposit back within 30 days after you move out."
	res, err := pg.ApplyChange(ctx, words(page, "voice", keys[1], plain))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("discarded: %s", res.Why)
	}
	if res.FailsAfter >= res.FailsBefore {
		t.Errorf("fails %d -> %d; a kept change lowers the count", res.FailsBefore, res.FailsAfter)
	}
	if got := bodies(t, pg, page); got[1] != plain {
		t.Errorf("statement 2 = %q", got[1])
	}
	// The statement keeps its key and its citation.
	if got := statementKeys(t, pg, page); got[1] != keys[1] {
		t.Errorf("key changed: %s -> %s", keys[1], got[1])
	}
	a, err := pg.AuditPage(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	if a.Unlocked[keys[1]] {
		t.Errorf("the fixed statement is still unlocked: %+v", a.Findings)
	}
}

func TestPageLoop_changeThatAddsAFailureIsDiscarded(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	// Fixes deadline-shape on statement 3 and brings in a banned word.
	res, err := pg.ApplyChange(ctx, words(page, "deadline-shape", keys[2], "The landlord shall return your deposit within 30 days after you move out."))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "would add") {
		t.Fatalf("kept=%v why=%q; a change that adds a failing check is discarded", res.Kept, res.Why)
	}
	if got := bodies(t, pg, page); got[2] != loopNoFrom {
		t.Errorf("a discarded change wrote %q", got[2])
	}
}

func TestPageLoop_changeMustNameACheckThatFails(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	res, err := pg.ApplyChange(context.Background(), words(page, "over-statements", "", "Anything."))
	_ = keys
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "does not fail") {
		t.Fatalf("kept=%v why=%q", res.Kept, res.Why)
	}
}

func TestPageLoop_quoteFixCannotBringANewSource(t *testing.T) {
	pg, page, keys, cite := loopPage(t)
	ctx := context.Background()
	other, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: "https://example.org/other-" + t.Name(), Publisher: "Other", Kind: "nonprofit"})
	if err != nil {
		t.Fatal(err)
	}
	swap := cite
	swap.SourceID = other.ID
	res, err := pg.ApplyChange(ctx, store.Change{PlaybookID: page, Check: "voice", CheckKey: keys[1], By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch,
		Moves: []store.Move{{Kind: store.MoveQuote, Key: keys[1], Statement: store.IngestStatementParams{Sources: []store.IngestCitationParams{swap}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "same sources") {
		t.Fatalf("kept=%v why=%q", res.Kept, res.Why)
	}
}

// overSize sets the page's topic to two statements, so the three-statement
// page fails over-statements.
func overSize(t *testing.T, pg *store.PG, page int64) {
	t.Helper()
	if _, err := pg.Pool().Exec(context.Background(), `
		UPDATE topics SET max_statements = 2, max_words = 600 WHERE id = (SELECT topic_id FROM playbooks WHERE id = $1)`, page); err != nil {
		t.Fatal(err)
	}
}

func pageMove(page int64, role, check string, m store.Move) store.Change {
	return store.Change{PlaybookID: page, Check: check, By: store.ActorPageLoop, Session: "test-run", Role: role, Moves: []store.Move{m}}
}

func TestPageLoop_removeIsAPageMoveAndTwoTriesStop(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	overSize(t, pg, page)
	bad := pageMove(page, store.RoleResearch, "over-statements", store.Move{Kind: store.MoveOrder, Order: []string{keys[0]}})
	for i := 0; i < 2; i++ {
		res, err := pg.ApplyChange(ctx, bad)
		if err != nil {
			t.Fatal(err)
		}
		if res.Kept || res.Stop {
			t.Fatalf("try %d: kept=%v stop=%v", i+1, res.Kept, res.Stop)
		}
	}
	remove := pageMove(page, store.RoleResearch, "over-statements", store.Move{Kind: store.MoveRemove, Key: keys[1]})
	res, err := pg.ApplyChange(ctx, remove)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !res.Stop {
		t.Fatalf("third page move: kept=%v stop=%v why=%q; two discarded tries stop the agent", res.Kept, res.Stop, res.Why)
	}
	// A person asks for another try: the count starts again.
	if err := pg.RequestRetry(ctx, page, "Remove the hard statement.", "Tester"); err != nil {
		t.Fatal(err)
	}
	res, err = pg.ApplyChange(ctx, remove)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("remove after a retry was discarded: %s", res.Why)
	}
	if got := bodies(t, pg, page); len(got) != 2 || got[0] != loopLocked || got[1] != loopNoFrom {
		t.Errorf("page after remove = %q", got)
	}
}

func TestPageLoop_eachJobHasItsOwnTries(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	overSize(t, pg, page)
	bad := pageMove(page, store.RoleFixer, "over-statements", store.Move{Kind: store.MoveOrder, Order: []string{keys[0]}})
	for i := 0; i < 2; i++ {
		if _, err := pg.ApplyChange(ctx, bad); err != nil {
			t.Fatal(err)
		}
	}
	// With the fixer's tries at the cut used, the cap no longer holds back
	// a statement fix.
	fix := words(page, "voice", keys[1], "The landlord must send your deposit back within 30 days after you move out.")
	fix.Role = store.RoleFixer
	if res, err := pg.ApplyChange(ctx, fix); err != nil || !res.Kept {
		t.Fatalf("statement fix after the cut's tries were used: kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
	remove := store.Move{Kind: store.MoveRemove, Key: keys[2]}
	if res, err := pg.ApplyChange(ctx, pageMove(page, store.RoleFixer, "over-statements", remove)); err != nil || res.Kept || !res.Stop {
		t.Fatalf("the fixer's third page move: kept=%v stop=%v err=%v", res.Kept, res.Stop, err)
	}
	if res, err := pg.ApplyChange(ctx, pageMove(page, store.RoleResearch, "over-statements", remove)); err != nil || !res.Kept {
		t.Fatalf("the research agent's first try: kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
}

func TestPageLoop_aStatementLeavesOnlyToMeetACap(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	// Removing the failing statement would clear its check. It is refused.
	gone := pageMove(page, store.RoleResearch, "voice", store.Move{Kind: store.MoveRemove, Key: keys[1]})
	gone.CheckKey = keys[1]
	if _, err := pg.ApplyChange(ctx, gone); err == nil || !strings.Contains(err.Error(), "under a cap") {
		t.Fatalf("err = %v; a failing statement is not removed to clear its check", err)
	}
	overSize(t, pg, page)
	two := pageMove(page, store.RoleResearch, "over-statements", store.Move{Kind: store.MoveRemove, Key: keys[1]})
	two.Moves = append(two.Moves, store.Move{Kind: store.MoveRemove, Key: keys[2]})
	if _, err := pg.ApplyChange(ctx, two); err == nil || !strings.Contains(err.Error(), "one statement") {
		t.Fatalf("err = %v; a change removes one statement", err)
	}
	if got := bodies(t, pg, page); len(got) != 3 {
		t.Fatalf("page has %d statements; nothing was removed", len(got))
	}
	// Over the cap by two: the first cut is kept though the cap still fails.
	if _, err := pg.Pool().Exec(ctx, `UPDATE topics SET max_statements = 1 WHERE id = (SELECT topic_id FROM playbooks WHERE id = $1)`, page); err != nil {
		t.Fatal(err)
	}
	one := pageMove(page, store.RoleResearch, "over-statements", store.Move{Kind: store.MoveRemove, Key: keys[2]})
	if res, err := pg.ApplyChange(ctx, one); err != nil || !res.Kept {
		t.Fatalf("one cut of two: kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
}

func TestPageLoop_toDoUnlocksAndClosesWithTheChange(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.FileReviewerNote(ctx, page, keys[0], "Say this in fewer words.", "Tester"); err != nil {
		t.Fatal(err)
	}
	var todo int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM statement_proposals WHERE statement_key = $1::uuid AND status = 'pending'`, keys[0]).Scan(&todo); err != nil {
		t.Fatal(err)
	}
	a, err := pg.AuditPage(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Unlocked[keys[0]] {
		t.Fatal("a to-do did not unlock its statement")
	}
	c := words(page, store.CheckTodo, "", "Send the landlord your new address in writing.")
	c.Moves[0].Key = keys[0]
	c.Resolves = []int64{todo}
	res, err := pg.ApplyChange(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("discarded: %s", res.Why)
	}
	var status string
	if err := pg.Pool().QueryRow(ctx, `SELECT status FROM statement_proposals WHERE id = $1`, todo).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status == "pending" {
		t.Error("the to-do is still open after the change that did it")
	}
}

func TestPageLoop_claimKeepsASecondRunOut(t *testing.T) {
	pg, page, keys, _ := loopDraft(t)
	passPilot(t, pg, page)
	ctx := context.Background()
	if err := pg.ClaimPage(ctx, page, "run-a"); err != nil {
		t.Fatal(err)
	}
	if err := pg.ClaimPage(ctx, page, "run-a"); err != nil {
		t.Fatalf("renewing a claim: %v", err)
	}
	if err := pg.ClaimPage(ctx, page, "run-b"); !errors.Is(err, store.ErrPageClaimed) {
		t.Fatalf("second claim: %v; want ErrPageClaimed", err)
	}
	c := words(page, "voice", keys[1], "The landlord must send your deposit back within 30 days after you move out.")
	c.Session = "run-b"
	if _, err := pg.ApplyChange(ctx, c); !errors.Is(err, store.ErrPageClaimed) {
		t.Fatalf("change by the other run: %v; want ErrPageClaimed", err)
	}
	// A page with work left is not released; the run fixes it or says why
	// it stopped.
	if err := pg.ReleasePage(ctx, page, "run-a"); err == nil {
		t.Fatal("a page with failing checks was released")
	}
	if err := pg.MarkPageStuck(ctx, page, "run-b", store.RoleResearch, "Not mine."); err == nil {
		t.Fatal("a run that does not hold the page recorded it as stuck")
	}
	if err := pg.MarkPageStuck(ctx, page, "run-a", store.RoleResearch, "No readable source."); err != nil {
		t.Fatal(err)
	}
	if err := pg.ClaimPage(ctx, page, "run-b"); err != nil {
		t.Fatalf("claim after the first run stopped: %v", err)
	}
}

func TestPageLoop_changeNeedsAClaim(t *testing.T) {
	pg, page, keys, _ := loopDraft(t)
	passPilot(t, pg, page)
	_, err := pg.ApplyChange(context.Background(), words(page, "voice", keys[1], "The landlord must send your deposit back within 30 days after you move out."))
	if err == nil || !strings.Contains(err.Error(), "claim it first") {
		t.Fatalf("err = %v; a change comes only from the run that holds the page", err)
	}
}

func TestPageLoop_onlyPilotStatesBeforeThePilotIsPassed(t *testing.T) {
	pg, page, _, _ := loopDraft(t)
	ctx := context.Background()
	if err := pg.ClaimPage(ctx, page, "run-a"); !errors.Is(err, store.ErrPilotNotPassed) {
		t.Fatalf("claim outside the pilot: %v; want ErrPilotNotPassed", err)
	}
	topic := "rev-topic-" + t.Name()
	if err := pg.PassPilot(ctx, topic, store.ActorPageLoop); err == nil {
		t.Fatal("the loop passed its own pilot")
	}
	if err := pg.PassPilot(ctx, topic, "Tester"); err == nil {
		t.Fatal("a pilot with no pilot page worked was passed")
	}
	// The page's place becomes a pilot state: it can be claimed, and the
	// pilot cannot be passed while it is being fixed.
	var old string
	if err := pg.Pool().QueryRow(ctx, `
		SELECT j.slug FROM jurisdictions j JOIN playbooks pb ON pb.jurisdiction_id = j.id WHERE pb.id = $1`, page).Scan(&old); err != nil {
		t.Fatal(err)
	}
	store.PilotPlaces = append(store.PilotPlaces, old)
	t.Cleanup(func() { store.PilotPlaces = store.PilotPlaces[:len(store.PilotPlaces)-1] })
	if err := pg.ClaimPage(ctx, page, "run-a"); err != nil {
		t.Fatalf("claim of a pilot state: %v", err)
	}
	if err := pg.PassPilot(ctx, topic, "Tester"); err == nil || !strings.Contains(err.Error(), "still being fixed") {
		t.Fatalf("err = %v; a pilot page being fixed holds the pilot", err)
	}
	if err := pg.MarkPageStuck(ctx, page, "run-a", store.RoleResearch, "No readable source."); err != nil {
		t.Fatal(err)
	}
	if err := pg.PassPilot(ctx, topic, "Tester"); err != nil {
		t.Fatal(err)
	}
	if p, err := pg.PilotOf(ctx, topic); err != nil || p.By != "Tester" || p.At == nil {
		t.Fatalf("pilot = %+v, %v", p, err)
	}
	if err := pg.WithdrawPilot(ctx, topic); err != nil {
		t.Fatal(err)
	}
	if p, _ := pg.PilotOf(ctx, topic); p.At != nil {
		t.Fatal("the pilot was not taken back")
	}
}

func TestPageLoop_livePageIsRefused(t *testing.T) {
	pg, jID, tID := revisionFixture(t)
	live := seedPlaybook(t, pg, jID, tID, "published", "Live")
	_, err := pg.ApplyChange(context.Background(), words(live, "voice", firstKey(t, pg, live), "New words."))
	if err == nil || !strings.Contains(err.Error(), "drafts only") {
		t.Fatalf("err = %v; the loop never changes a live page", err)
	}
}

func rowFor(t *testing.T, pg *store.PG, topic string, page int64) store.TopicPage {
	t.Helper()
	pages, err := pg.TopicPages(context.Background(), topic)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if p.PageID == page {
			return p
		}
	}
	t.Fatalf("page %d is not on topic %s", page, topic)
	return store.TopicPage{}
}

func TestPageLoop_states(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	topic := "rev-topic-" + t.Name()

	if p := rowFor(t, pg, topic, page); p.State != store.PageFixing || p.Fails == 0 || p.Unread != 3 {
		t.Fatalf("state=%s fails=%d unread=%d; a draft with failing checks is being fixed", p.State, p.Fails, p.Unread)
	}
	if err := pg.MarkPageStuck(ctx, page, "test-run", store.RoleResearch, "No readable source."); err != nil {
		t.Fatal(err)
	}
	if p := rowFor(t, pg, topic, page); p.State != store.PageStuck || p.Why != "No readable source." {
		t.Fatalf("state=%s why=%q", p.State, p.Why)
	}
	if err := pg.RequestRetry(ctx, page, "", "Tester"); err != nil {
		t.Fatal(err)
	}
	if p := rowFor(t, pg, topic, page); p.State != store.PageFixing {
		t.Fatalf("state=%s; a retry clears stuck", p.State)
	}
	if err := pg.ClaimPage(ctx, page, "test-run"); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.ApplyChange(ctx, words(page, "voice", keys[1], "The landlord must send your deposit back within 30 days after you move out.")); err != nil {
		t.Fatal(err)
	}
	if p := rowFor(t, pg, topic, page); p.Kept != 1 || p.WorkedAt == nil || p.ClaimedBy != "test-run" {
		t.Fatalf("kept=%d worked=%v claimed=%q", p.Kept, p.WorkedAt, p.ClaimedBy)
	}
	if err := pg.HoldPage(ctx, page, "Lawyer question.", nil, "Tester"); err != nil {
		t.Fatal(err)
	}
	p := rowFor(t, pg, topic, page)
	if p.State != store.PageHeld || p.Why != "Lawyer question." {
		t.Fatalf("state=%s why=%q", p.State, p.Why)
	}
	pages, err := pg.TopicPages(ctx, topic)
	if err != nil {
		t.Fatal(err)
	}
	c := store.CountTopic(topic, "Rev Topic", pages)
	if c.Held != 1 || c.Places != len(pages) || c.Done+c.Ready+c.Fixing+c.Stuck+c.Held != c.Places {
		t.Errorf("counts = %+v", c)
	}
}

func TestPageLoop_beforeAndAfter(t *testing.T) {
	cs := func(key, body string, src int64, quote string) store.CitedStatement {
		return store.CitedStatement{Key: key, BodyMD: body, Citations: []store.CitationWithSource{{SourceID: src, Quote: quote}}}
	}
	live := []store.CitedStatement{
		cs("a", "Same.", 1, "q"),
		cs("b", "Old words.", 1, "q"),
		cs("c", "A duplicate.", 1, "q"),
		cs("d", "Better source.", 1, "q"),
		cs("e", "Wider quote.", 1, "q"),
	}
	draft := []store.CitedStatement{
		cs("a", "Same.", 1, "q"),
		cs("b", "New words.", 1, "q"),
		cs("d", "Better source.", 2, "q"),
		cs("e", "Wider quote.", 1, "a wider q"),
		cs("f", "A new claim.", 2, "q"),
	}
	rows, changed := store.DiffRows(draft, live)
	var kinds []string
	for _, r := range rows {
		kinds = append(kinds, r.Kind)
	}
	want := []string{store.DiffSame, store.DiffWords, store.DiffRemoved, store.DiffSource, store.DiffQuote, store.DiffNew}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Errorf("kinds = %q, want %q", kinds, want)
	}
	if changed != 3 {
		t.Errorf("claims changed = %d, want 3: removed, source, new", changed)
	}
}

func TestPageLoop_referenceNotesAndShapeProposals(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	id, err := pg.FileReferenceNote(ctx, keys[0], "Checked with legal aid.", "Tester")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := pg.ReferenceNotes(ctx, keys)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes[keys[0]]) != 1 {
		t.Fatalf("notes = %+v", notes)
	}
	// A reference note never blocks: it adds no page issue.
	for _, code := range pageIssueCodes(t, pg, page) {
		if code == "undecided-item" || code == "page-flag" {
			t.Errorf("a reference note raised %s", code)
		}
	}
	if err := pg.RemoveReferenceNote(ctx, id, "Tester"); err != nil {
		t.Fatal(err)
	}
	if notes, _ := pg.ReferenceNotes(ctx, keys); len(notes[keys[0]]) != 0 {
		t.Errorf("removed note still listed")
	}

	topic := "rev-topic-" + t.Name()
	sp, err := pg.FileShapeProposal(ctx, topic, "Add a question on interest.", "Tester")
	if err != nil {
		t.Fatal(err)
	}
	open, err := pg.OpenShapeProposals(ctx, topic)
	if err != nil || len(open) != 1 || open[0].ID != sp {
		t.Fatalf("open = %+v, err %v", open, err)
	}
	if err := pg.CloseShapeProposal(ctx, sp, "Tester", "Added in a session."); err != nil {
		t.Fatal(err)
	}
	if open, _ := pg.OpenShapeProposals(ctx, topic); len(open) != 0 {
		t.Errorf("closed proposal still open")
	}
}

func TestPageLoop_cutsComeBeforeStatementFixes(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	overSize(t, pg, page)
	res, err := pg.ApplyChange(ctx, words(page, "voice", keys[1], "The landlord must send your deposit back within 30 days after you move out."))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "cut or merge to size") {
		t.Fatalf("kept=%v why=%q; a page over its size is cut before a statement is fixed", res.Kept, res.Why)
	}
	cut := store.Change{PlaybookID: page, Check: "over-statements", By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch,
		Moves: []store.Move{{Kind: store.MoveRemove, Key: keys[1]}}}
	if res, err = pg.ApplyChange(ctx, cut); err != nil || !res.Kept {
		t.Fatalf("the cut: kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
}

func TestPageLoop_oneRunInAStateAndFivePagesARun(t *testing.T) {
	pg, jID, tID := revisionFixture(t)
	ctx := context.Background()
	other, err := pg.UpsertTopic(ctx, store.UpsertTopicParams{Slug: "rev-topic-" + t.Name() + "-b", Name: "Rev Topic B"})
	if err != nil {
		t.Fatal(err)
	}
	a := seedPlaybook(t, pg, jID, tID, "draft", "A")
	b := seedPlaybook(t, pg, jID, other.ID, "draft", "B")
	passPilot(t, pg, a)
	passPilot(t, pg, b)
	if err := pg.ClaimPage(ctx, a, "run-a"); err != nil {
		t.Fatal(err)
	}
	if err := pg.ClaimPage(ctx, b, "run-b"); !errors.Is(err, store.ErrPageClaimed) {
		t.Fatalf("second page in the state: %v; want ErrPageClaimed", err)
	}
	// The run holds one page; four more are its limit.
	var last error
	for i := 0; i < 5; i++ {
		j, err := pg.UpsertJurisdiction(ctx, store.UpsertJurisdictionParams{
			Kind: "city", Name: "Rev City", Slug: "rev-city-" + t.Name() + "-" + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		last = pg.ClaimPage(ctx, seedPlaybook(t, pg, j.ID, tID, "draft", "More"), "run-a")
		if i < 4 && last != nil {
			t.Fatalf("claim %d: %v", i+2, last)
		}
	}
	if last == nil || !strings.Contains(last.Error(), "already holds") {
		t.Fatalf("sixth claim: %v; a run holds five pages at most", last)
	}
}

func TestPageLoop_eachAgentHasOneJob(t *testing.T) {
	pg, page, keys, cite := loopPage(t)
	ctx := context.Background()

	// The fixer brings no new source and does not send a page to a person.
	add := store.Change{PlaybookID: page, Check: "voice", CheckKey: keys[1], By: store.ActorPageLoop, Session: "test-run", Role: store.RoleFixer,
		Moves: []store.Move{{Kind: store.MoveClaim, Key: keys[1], Statement: store.IngestStatementParams{BodyMD: loopHard, Sources: []store.IngestCitationParams{cite}}}}}
	if _, err := pg.ApplyChange(ctx, add); err == nil || !strings.Contains(err.Error(), "research agent") {
		t.Fatalf("err = %v; a claim move is research", err)
	}
	if err := pg.MarkPageStuck(ctx, page, "test-run", store.RoleFixer, "Gave up."); err == nil {
		t.Fatal("the fixer recorded a page as stuck")
	}
	noRole := words(page, "voice", keys[1], "The landlord must send your deposit back within 30 days after you move out.")
	noRole.Role = ""
	if _, err := pg.ApplyChange(ctx, noRole); err == nil {
		t.Fatal("a change with no job was taken")
	}

	// A token carries the job and the page.
	if _, err := pg.MintAgent(ctx, "other-run", store.RoleFixer, page); err == nil {
		t.Fatal("a run that does not hold the page got a token")
	}
	fixer, err := pg.MintAgent(ctx, "test-run", store.RoleFixer, page)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := pg.MintAgent(ctx, "test-run", store.RoleReader, page)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := pg.AgentOf(ctx, fixer); err != nil || a.Role != store.RoleFixer || a.Page != page || a.Session != "test-run" {
		t.Fatalf("agent = %+v, %v", a, err)
	}
	if _, err := pg.AgentOf(ctx, "fixer-made-up"); err == nil {
		t.Fatal("a made-up token was read")
	}

	// The reader is not the writer, and reads only a page with nothing left
	// to fix.
	if err := pg.ReaderMayStamp(ctx, page, ""); err == nil {
		t.Fatal("a loop page was stamped without a token")
	}
	if err := pg.ReaderMayStamp(ctx, page, fixer); err == nil {
		t.Fatal("the fixer stamped its own page")
	}
	if err := pg.ReaderMayStamp(ctx, page, reader); err == nil || !strings.Contains(err.Error(), "failing check") {
		t.Fatalf("err = %v; a failing page is not read yet", err)
	}
}

// A state code only a person can read (ADR-038): the quote is stored
// unconfirmed, the page waits in its own state, and a person's read moves it
// to ready.
func TestPageLoop_codeQuoteWaitsForAPersonsRead(t *testing.T) {
	pg, jID, tID := revisionFixture(t)
	ctx := context.Background()
	src, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: store.PersonReadCode("tennessee"), Publisher: "Tennessee Code", Kind: "statute"})
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.IngestPlaybook(ctx, store.IngestPlaybookParams{
		JurisdictionID: jID, TopicID: tID, Language: "en", Slug: "slug-" + t.Name(),
		Title: "How do I get my deposit back?", IntroMD: "intro", Status: "draft", UpdatedBy: store.ActorDraftingAgent,
		Statements: []store.IngestStatementParams{{BodyMD: loopLocked + " Call legal aid if you need help.", Language: "en",
			Sources: []store.IngestCitationParams{{SourceID: src.ID, Locator: "T.C.A. § 66-28-301(a)", Quote: "the words of the section"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	var page int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM playbooks WHERE jurisdiction_id=$1 AND topic_id=$2 AND status='draft'`, jID, tID).Scan(&page); err != nil {
		t.Fatal(err)
	}
	key := statementKeys(t, pg, page)[0]
	// The statement is read and stamped. The code quote still waits.
	if err := pg.MarkStatementDone(ctx, page, key, "Tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE citations SET checked_at = NULL, manually_verified = false, checked_by = '' WHERE source_id = $1`, src.ID); err != nil {
		t.Fatal(err)
	}
	p, err := pg.TopicPageOf(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	if p.State != store.PageConfirm || p.ToConfirm != 1 || p.Fails != 0 || p.Why != "1 quote to confirm" {
		t.Fatalf("state=%s to confirm=%d fails=%d why=%q findings=%+v", p.State, p.ToConfirm, p.Fails, p.Why, p.Findings)
	}
	if !p.NeedsPerson() {
		t.Error("a page waiting for a read needs a person")
	}
	if c := store.CountTopic("t", "T", []store.TopicPage{p}); c.Confirm != 1 || c.Stuck != 0 || c.Fixing != 0 {
		t.Errorf("counts = %+v", c)
	}
	// The weekly check never fetches the code page.
	rows, err := pg.ListCitationsForCheck(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if store.PersonReadSource(r.URL) {
			t.Fatalf("the weekly check would fetch %s", r.URL)
		}
	}
	// The read is a person's.
	if _, err := pg.ConfirmPersonRead(ctx, page, key, store.ActorPageLoop); err == nil {
		t.Fatal("the loop confirmed its own quote")
	}
	if n, err := pg.ConfirmPersonRead(ctx, page, key, "Tester"); err != nil || n != 1 {
		t.Fatalf("confirm: n=%d err=%v", n, err)
	}
	if p, err = pg.TopicPageOf(ctx, page); err != nil || p.State != store.PageReady || p.ToConfirm != 0 {
		t.Fatalf("after the read: state=%s to confirm=%d err=%v", p.State, p.ToConfirm, err)
	}
	// A read stands for a while, then the quote waits again.
	if _, err := pg.Pool().Exec(ctx, `UPDATE citations SET checked_at = NOW() - interval '200 days' WHERE source_id = $1`, src.ID); err != nil {
		t.Fatal(err)
	}
	if p, err = pg.TopicPageOf(ctx, page); err != nil || p.State != store.PageConfirm {
		t.Fatalf("after 200 days: state=%s err=%v", p.State, err)
	}
}

// A claim move may change a statement's words only toward the law itself
// (D12): a statute or regulation is cited and quoted, the question stays,
// every number is in a quote, and the agent says why. The rewrite leaves a
// note on the statement.
func TestPageLoop_rewriteOnlyTowardTheLaw(t *testing.T) {
	pg, page, keys, cite := loopPage(t)
	ctx := context.Background()
	body := "The landlord must send your deposit back within 14 days after you move out."
	rewrite := func(src store.IngestCitationParams, why string) store.Change {
		return store.Change{PlaybookID: page, Check: "voice", CheckKey: keys[1], By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch, Why: why,
			Moves: []store.Move{{Kind: store.MoveClaim, Key: keys[1], Statement: store.IngestStatementParams{BodyMD: body, Sources: []store.IngestCitationParams{src}}}}}
	}
	refused := func(c store.Change, want string) {
		t.Helper()
		res, err := pg.ApplyChange(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		if res.Kept || !strings.Contains(res.Why, want) {
			t.Fatalf("kept=%v why=%q; want a refusal about %q", res.Kept, res.Why, want)
		}
	}
	law := cite
	law.Quote = "shall return the deposit within fourteen (14) days"
	refused(rewrite(law, ""), "says in")
	refused(rewrite(cite, "The section says 14 days, not 30."), "number 14")

	guide, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: "https://example.gov/guide-" + t.Name(), Publisher: "Example", Kind: "gov_guidance"})
	if err != nil {
		t.Fatal(err)
	}
	weak := law
	weak.SourceID = guide.ID
	refused(rewrite(weak, "The guide says 14 days."), "statute or a regulation")

	two := rewrite(law, "The section says 14 days, not 30.")
	two.Moves = append(two.Moves, store.Move{Kind: store.MoveTip, Key: keys[0], Advice: "keep-a-record"})
	refused(two, "only move")

	res, err := pg.ApplyChange(ctx, rewrite(law, "The section says 14 days, not 30."))
	if err != nil || !res.Kept {
		t.Fatalf("a rewrite to the statute's words: kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
	notes, err := pg.ReferenceNotes(ctx, []string{keys[1]})
	if err != nil {
		t.Fatal(err)
	}
	if n := notes[keys[1]]; len(n) != 1 || !strings.Contains(n[0].Body, loopHard) || !strings.Contains(n[0].Body, "not 30") {
		t.Fatalf("notes = %+v; a rewrite records what the statement said and why", n)
	}
}

// "No law found" takes two searches by two agents (D12).
func TestPageLoop_noLawTakesTwoSearches(t *testing.T) {
	pg, page, _, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
		SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
		WHERE pb.id = $1 AND c.slug = 'duty-to-mitigate'`, page); err != nil {
		t.Fatal(err)
	}
	mint := func(role string) string {
		t.Helper()
		tok, err := pg.MintAgent(ctx, "test-run", role, page)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	research, checker, fixer := mint(store.RoleResearch), mint(store.RoleChecker), mint(store.RoleFixer)
	gaps := func() int {
		t.Helper()
		p, err := pg.TopicPageOf(ctx, page)
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Gaps)
	}
	if gaps() != 1 {
		t.Fatalf("gaps = %d; the page has one unanswered question", gaps())
	}
	looked := []string{"the rental act", "the court's guides"}
	if err := pg.ProposeNoLaw(ctx, page, fixer, "duty-to-mitigate", looked); err == nil {
		t.Fatal("the fixer proposed a no-law record")
	}
	if err := pg.ProposeNoLaw(ctx, page, research, "pay-and-stay", looked); err == nil {
		t.Fatal("a question the page does not have was proposed")
	}
	if err := pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", nil); err == nil {
		t.Fatal("a finding with no search was taken")
	}
	if err := pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", looked); err != nil {
		t.Fatal(err)
	}
	if gaps() != 1 {
		t.Fatal("one search filed the record")
	}
	// The research agent cannot be its own second search.
	if _, err := pg.CheckNoLaw(ctx, page, research, "duty-to-mitigate", false, looked, ""); err == nil {
		t.Fatal("the research agent checked its own finding")
	}
	if _, err := pg.CheckNoLaw(ctx, page, checker, "duty-to-mitigate", true, []string{"court opinions"}, ""); err == nil {
		t.Fatal("a found law with nothing said about it was taken")
	}
	filed, err := pg.CheckNoLaw(ctx, page, checker, "duty-to-mitigate", false, []string{"court opinions"}, "")
	if err != nil || !filed {
		t.Fatalf("filed=%v err=%v", filed, err)
	}
	if gaps() != 0 {
		t.Fatal("the record does not answer the question")
	}
	recs, err := pg.PageCoverageRecords(ctx, page)
	if err != nil || len(recs) != 1 || len(recs[0].SourcesChecked) != 3 {
		t.Fatalf("records = %+v err=%v; the record lists both searches", recs, err)
	}
}

// When the second search finds law, nothing is filed and the page gets a
// to-do.
func TestPageLoop_secondSearchFindsLaw(t *testing.T) {
	pg, page, _, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
		SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
		WHERE pb.id = $1 AND c.slug = 'duty-to-mitigate'`, page); err != nil {
		t.Fatal(err)
	}
	research, err := pg.MintAgent(ctx, "test-run", store.RoleResearch, page)
	if err != nil {
		t.Fatal(err)
	}
	checker, err := pg.MintAgent(ctx, "test-run", store.RoleChecker, page)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", []string{"the rental act"}); err != nil {
		t.Fatal(err)
	}
	filed, err := pg.CheckNoLaw(ctx, page, checker, "duty-to-mitigate", true, []string{"court opinions"}, "Smith v. Jones says the landlord must try to re-rent.")
	if err != nil || filed {
		t.Fatalf("filed=%v err=%v", filed, err)
	}
	recs, err := pg.PageCoverageRecords(ctx, page)
	if err != nil || len(recs) != 0 {
		t.Fatalf("records = %+v err=%v; nothing is filed when law is found", recs, err)
	}
	flags, err := pg.OpenPageFlags(ctx, page)
	if err != nil || len(flags) != 1 || !strings.Contains(flags[0].Note, "Smith v. Jones") {
		t.Fatalf("flags = %+v err=%v; what was found is a to-do on the page", flags, err)
	}
}

// A quote cut down to pass a check must keep the words the sentence uses.
func TestPageLoop_quoteFixKeepsTheWordsTheSentenceUses(t *testing.T) {
	body := "The law gives your landlord 21 days after you move out to send a list of what was kept and return the rest. Your landlord can use your deposit for unpaid rent."
	full := []store.IngestCitationParams{{SourceID: 1, Quote: "No later than 21 calendar days after the tenant has vacated the premises, but not earlier than 60 calendar days prior to the expiration of a fixed-term lease, the landlord shall furnish the tenant an itemized statement and shall return any remaining portion of the security. The compensation of a landlord for a tenant's default in the payment of rent."}}
	narrow := []store.IngestCitationParams{{SourceID: 1, Quote: "No later than 21 calendar days after the tenant has vacated the premises"}}
	if lost := store.QuoteWordsLost(body, full, narrow); !slices.Contains(lost, "return") || !slices.Contains(lost, "rent") {
		t.Fatalf("lost = %v; the narrowed quote no longer has return or rent", lost)
	}
	// The clause in the middle is left out by citing the source twice.
	pieces := []store.IngestCitationParams{
		{SourceID: 1, Quote: "No later than 21 calendar days after the tenant has vacated the premises"},
		{SourceID: 1, Quote: "the landlord shall furnish the tenant an itemized statement and shall return any remaining portion of the security. The compensation of a landlord for a tenant's default in the payment of rent."},
	}
	if lost := store.QuoteWordsLost(body, full, pieces); len(lost) != 0 {
		t.Fatalf("lost = %v; two pieces keep every word", lost)
	}
}

// A new act that names a code section sends a confirmed quote of that
// section back to a person (ADR-038 D7). An act that was already there
// when the state was first watched does not.
func TestPageLoop_newActReopensAConfirmedCodeQuote(t *testing.T) {
	pg, jID, tID := revisionFixture(t)
	ctx := context.Background()
	code := store.PersonReadCode("tennessee")
	src, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: code, Publisher: "Tennessee Code", Kind: "statute"})
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.IngestPlaybook(ctx, store.IngestPlaybookParams{
		JurisdictionID: jID, TopicID: tID, Language: "en", Slug: "slug-" + t.Name(),
		Title: "How do I get my deposit back?", IntroMD: "intro", Status: "draft", UpdatedBy: store.ActorDraftingAgent,
		Statements: []store.IngestStatementParams{{BodyMD: loopLocked + " Call legal aid if you need help.", Language: "en",
			Sources: []store.IngestCitationParams{{SourceID: src.ID, Locator: "T.C.A. § 66-28-512(b)", Quote: "the words of the section"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	var page int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM playbooks WHERE jurisdiction_id=$1 AND topic_id=$2 AND status='draft'`, jID, tID).Scan(&page); err != nil {
		t.Fatal(err)
	}
	key := statementKeys(t, pg, page)[0]
	if err := pg.MarkStatementDone(ctx, page, key, "Tester"); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		t.Helper()
		p, err := pg.TopicPageOf(ctx, page)
		if err != nil {
			t.Fatal(err)
		}
		return p.State
	}
	if state() != store.PageReady {
		t.Fatalf("state = %s; the quote is confirmed", state())
	}
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM code_changes WHERE code_url = $1; `, code); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM code_watch WHERE code_url = $1`, code); err != nil {
		t.Fatal(err)
	}
	cited, err := pg.CitedCodeSections(ctx)
	if err != nil || !slices.Contains(cited[code], "66-28-512") {
		t.Fatalf("cited = %v err=%v", cited[code], err)
	}
	// The first run: the act was already there. Nothing is held against
	// the quote.
	old := store.CodeChange{Section: "66-28-512", Act: "Public Chapter 12", ActURL: "https://example.gov/pc0012.pdf"}
	if n, err := pg.SaveCodeWatch(ctx, code, []string{"114 pc 12"}, []store.CodeChange{old}); err != nil || n != 0 {
		t.Fatalf("first run: n=%d err=%v", n, err)
	}
	if state() != store.PageReady {
		t.Fatalf("state = %s; an act older than the watching does not reopen a quote", state())
	}
	// A later run finds an act on another section, then one on ours.
	other := store.CodeChange{Section: "66-28-51", Act: "Public Chapter 13", ActURL: "https://example.gov/pc0013.pdf"}
	if _, err := pg.SaveCodeWatch(ctx, code, []string{"114 pc 13"}, []store.CodeChange{other}); err != nil {
		t.Fatal(err)
	}
	if state() != store.PageReady {
		t.Fatalf("state = %s; section 66-28-51 is not section 66-28-512", state())
	}
	fresh := store.CodeChange{Section: "66-28-512", Act: "Public Chapter 14", ActURL: "https://example.gov/pc0014.pdf"}
	if n, err := pg.SaveCodeWatch(ctx, code, []string{"114 pc 14"}, []store.CodeChange{fresh}); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if state() != store.PageConfirm {
		t.Fatalf("state = %s; a new act on the section sends the quote back to a person", state())
	}
	changes, err := pg.PageCodeChanges(ctx, page)
	if err != nil || len(changes) != 1 || changes[0].Act != "Public Chapter 14" {
		t.Fatalf("changes = %+v err=%v", changes, err)
	}
	if n, err := pg.ConfirmPersonRead(ctx, page, key, "Tester"); err != nil || n != 1 {
		t.Fatalf("confirm: n=%d err=%v", n, err)
	}
	if state() != store.PageReady {
		t.Fatalf("state = %s; the person read it again", state())
	}
}

// A to-do an agent filed can be closed with no move when the page already
// does what it asks. A person's to-do cannot.
func TestPageLoop_agentToDoClosesWithNoMove(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	file := func(key, note, by string) int64 {
		t.Helper()
		if _, err := pg.FileReviewerNote(ctx, page, key, note, by); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := pg.Pool().QueryRow(ctx, `
			SELECT id FROM statement_proposals WHERE statement_key = $1::uuid AND proposed_by = $2 AND status = 'pending'
			ORDER BY id DESC LIMIT 1`, key, by).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine := file(keys[0], "The quote says most, the sentence has no hedge.", store.ActorReviewAgent)
	hers := file(keys[2], "Say this in fewer words.", "Tester")
	closeIt := func(id int64, role, why string) (store.ChangeResult, error) {
		return pg.ApplyChange(ctx, store.Change{PlaybookID: page, Check: store.CheckTodo, Resolves: []int64{id},
			By: store.ActorPageLoop, Session: "test-run", Role: role, Why: why})
	}
	if _, err := closeIt(mine, store.RoleFixer, "Already reworded."); err == nil {
		t.Fatal("the fixer closed a to-do with no move")
	}
	if _, err := closeIt(mine, store.RoleResearch, ""); err == nil {
		t.Fatal("a to-do was closed with no reason")
	}
	res, err := closeIt(hers, store.RoleResearch, "Already short.")
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "filed by a person") {
		t.Fatalf("kept=%v why=%q; a person's to-do is not closed by the loop", res.Kept, res.Why)
	}
	res, err = closeIt(mine, store.RoleResearch, "The statement now opens In most cases.")
	if err != nil || !res.Kept {
		t.Fatalf("kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
	if got := bodies(t, pg, page); len(got) != 3 || got[0] != loopLocked {
		t.Errorf("page = %q; closing a to-do changes nothing on the page", got)
	}
	// A page to-do the loop filed closes the same way.
	flag, _, err := pg.FilePageFlag(ctx, page, store.PageFlagTodo, "Say what a guide says on locks.", nil, store.ActorPageLoop)
	if err != nil {
		t.Fatal(err)
	}
	res, err = pg.ApplyChange(ctx, store.Change{PlaybookID: page, Check: store.CheckTodo, ResolvesFlags: []int64{flag},
		By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch, Why: "The page now says it."})
	if err != nil || !res.Kept {
		t.Fatalf("page to-do: kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
}

// The states whose code only a person can read are set aside. A run takes
// their pages only when it opens them on purpose.
func TestPageLoop_codeStatesAreSetAside(t *testing.T) {
	pg, _, tID := revisionFixture(t)
	ctx := context.Background()
	var jID int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM jurisdictions WHERE slug = 'tennessee'`).Scan(&jID); err != nil {
		t.Skip("no Tennessee in this database")
	}
	src, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: "https://example.gov/law-" + t.Name(), Publisher: "Example", Kind: "statute"})
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.IngestPlaybook(ctx, store.IngestPlaybookParams{
		JurisdictionID: jID, TopicID: tID, Language: "en", Slug: "slug-" + t.Name(),
		Title: "How do I get my deposit back?", IntroMD: "intro", Status: "draft", UpdatedBy: store.ActorDraftingAgent,
		Statements: []store.IngestStatementParams{{BodyMD: loopLocked, Language: "en",
			Sources: []store.IngestCitationParams{{SourceID: src.ID, Locator: "§ 1", Quote: "verbatim", CheckedNow: true, CheckedBy: "test"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	var page int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM playbooks WHERE jurisdiction_id=$1 AND topic_id=$2 AND status='draft'`, jID, tID).Scan(&page); err != nil {
		t.Fatal(err)
	}
	passPilot(t, pg, page)
	if err := pg.ClaimPage(ctx, page, "test-run"); !errors.Is(err, store.ErrSetAside) {
		t.Fatalf("err = %v; a Tennessee page is set aside", err)
	}
	store.CodeStatesOpen = true
	defer func() { store.CodeStatesOpen = false }()
	if err := pg.ClaimPage(ctx, page, "test-run"); err != nil {
		t.Fatalf("a run that opened the code states was refused: %v", err)
	}
}

func TestPageLoop_aQuestionTheTopicNeverCutsKeepsItsStatement(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		WITH c AS (
			INSERT INTO concepts (slug, name, topic_id, question)
			SELECT 'kept-`+strings.ToLower(t.Name())+`', 'Kept', topic_id, 'Can I pay to end my lease early?' FROM playbooks WHERE id = $1
			ON CONFLICT (slug) DO UPDATE SET topic_id = EXCLUDED.topic_id
			RETURNING id, topic_id),
		q AS (
			INSERT INTO topic_questions (topic_id, concept_id, role, position, never_cut)
			SELECT topic_id, id, 'extra', 90, true FROM c
			ON CONFLICT DO NOTHING)
		UPDATE statements SET concept_id = (SELECT id FROM c) WHERE key = $2::uuid`, page, keys[0]); err != nil {
		t.Fatal(err)
	}
	overSize(t, pg, page)
	res, err := pg.ApplyChange(ctx, pageMove(page, store.RoleResearch, "over-statements", store.Move{Kind: store.MoveRemove, Key: keys[0]}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "never cuts") {
		t.Fatalf("kept=%v why=%q; the only statement on a never-cut question stays", res.Kept, res.Why)
	}
	if got := bodies(t, pg, page); len(got) != 3 {
		t.Fatalf("page has %d statements; nothing was removed", len(got))
	}
	// Another statement can still be cut for the cap.
	res, err = pg.ApplyChange(ctx, pageMove(page, store.RoleResearch, "over-statements", store.Move{Kind: store.MoveRemove, Key: keys[2]}))
	if err != nil || !res.Kept {
		t.Fatalf("cutting another statement: kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
}

// A change can add a statement and put a note under it: the tip move
// names the new statement with store.KeyAdded, since it has no key yet.
func TestPageLoop_aNoteGoesUnderTheStatementTheChangeAdds(t *testing.T) {
	pg, page, _, cite := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		WITH q AS (
			INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
			SELECT pb.topic_id, c.id, 'must', 'After you move out', 10, '' FROM playbooks pb, concepts c
			WHERE pb.id = $1 AND c.slug = 'deduction-itemization'
			ON CONFLICT DO NOTHING)
		INSERT INTO topic_advice (topic_id, advice_id, use)
		SELECT pb.topic_id, a.id, 'where_it_fits' FROM playbooks pb, advice a
		WHERE pb.id = $1 AND a.slug = 'sue-in-small-claims'
		ON CONFLICT DO NOTHING`, page); err != nil {
		t.Fatal(err)
	}
	body := "Your landlord may take unpaid rent out of your deposit."
	add := store.Move{Kind: store.MoveAdd, Statement: store.IngestStatementParams{
		BodyMD: body, ConceptSlug: "deduction-itemization", Sources: []store.IngestCitationParams{cite}}}
	change := func(moves ...store.Move) store.Change {
		return store.Change{PlaybookID: page, Check: "gap", By: store.ActorPageLoop,
			Session: "test-run", Role: store.RoleResearch, Moves: moves}
	}
	// Alone, the add leaves the note missing.
	res, err := pg.ApplyChange(ctx, change(add))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept {
		t.Fatal("an add that leaves the needed note off the page was kept")
	}
	if !strings.Contains(res.Why, "tip-missing") {
		t.Fatalf("why=%q; the add alone is discarded for the missing note", res.Why)
	}
	res, err = pg.ApplyChange(ctx, change(add, store.Move{Kind: store.MoveTip, Key: store.KeyAdded, Advice: "sue-in-small-claims"}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q; the add and its note go in one change", res.Kept, res.Why)
	}
	var under string
	if err := pg.Pool().QueryRow(ctx, `
		SELECT s.body_md FROM playbook_advice pa
		JOIN advice a ON a.id = pa.advice_id
		JOIN statements s ON s.key = pa.statement_key
		WHERE pa.playbook_id = $1 AND a.slug = 'sue-in-small-claims'`, page).Scan(&under); err != nil {
		t.Fatal(err)
	}
	if under != body {
		t.Fatalf("the note sits under %q; want the new statement", under)
	}
	// With no add in the change there is no new statement to name.
	res, err = pg.ApplyChange(ctx, change(store.Move{Kind: store.MoveTip, Key: store.KeyAdded, Advice: "sue-in-small-claims"}))
	if err == nil && res.Kept {
		t.Fatal("a tip on a new statement was kept with no add in the change")
	}
}

// Two searches find no law and the second names the state's own guide. No
// "no law found" record is filed. The page may then answer from the guide,
// with the site's note under the statement.
func TestPageLoop_theStatesGuideAnswersWhereNoLawDoes(t *testing.T) {
	pg, page, _, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
		SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
		WHERE pb.id = $1 AND c.slug = 'duty-to-mitigate'`, page); err != nil {
		t.Fatal(err)
	}
	research, err := pg.MintAgent(ctx, "test-run", store.RoleResearch, page)
	if err != nil {
		t.Fatal(err)
	}
	checker, err := pg.MintAgent(ctx, "test-run", store.RoleChecker, page)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", []string{"the rental act"}); err != nil {
		t.Fatal(err)
	}
	if err := pg.CheckNoLawGuide(ctx, page, checker, "duty-to-mitigate", []string{"court opinions"}, ""); err == nil {
		t.Fatal("a guide with nothing said about it was taken")
	}
	if err := pg.CheckNoLawGuide(ctx, page, checker, "duty-to-mitigate", []string{"court opinions"}, "The state courts' guide for renters: the landlord has a duty to re-rent."); err != nil {
		t.Fatal(err)
	}
	if recs, err := pg.PageCoverageRecords(ctx, page); err != nil || len(recs) != 0 {
		t.Fatalf("records = %+v err=%v; a guide is not a no-law record", recs, err)
	}
	p, err := pg.TopicPageOf(ctx, page)
	if err != nil || len(p.Gaps) != 1 {
		t.Fatalf("gaps = %+v err=%v; the question is still open", p.Gaps, err)
	}
	src, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: "https://courts.example.gov/guide-" + t.Name(), Publisher: "State courts", Kind: "gov_guidance"})
	if err != nil {
		t.Fatal(err)
	}
	add := store.Move{Kind: store.MoveAdd, Statement: store.IngestStatementParams{
		BodyMD:      "The state courts' guide for renters says your landlord must try to rent the home again as soon as possible.",
		ConceptSlug: "duty-to-mitigate",
		Sources:     []store.IngestCitationParams{{SourceID: src.ID, Locator: "Can I break my lease?", Quote: "the landlord has a duty to re-rent the place as soon as possible", CheckedNow: true, CheckedBy: "test"}}}}
	change := func(moves ...store.Move) store.Change {
		return store.Change{PlaybookID: page, Check: "gap", By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch, Moves: moves}
	}
	res, err := pg.ApplyChange(ctx, change(add))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "below-tier") {
		t.Fatalf("kept=%v why=%q; the guide statement alone still rests on guidance", res.Kept, res.Why)
	}
	res, err = pg.ApplyChange(ctx, change(add, store.Move{Kind: store.MoveTip, Key: store.KeyAdded, Advice: store.NoLawGuideNote}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q; the guide statement with the note answers the question", res.Kept, res.Why)
	}
	// The topic list reads the same record as the page does.
	var topic string
	if err := pg.Pool().QueryRow(ctx, `SELECT t.slug FROM playbooks pb JOIN topics t ON t.id = pb.topic_id WHERE pb.id = $1`, page).Scan(&topic); err != nil {
		t.Fatal(err)
	}
	grid, err := pg.AuditTopic(ctx, topic)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, row := range grid.Rows {
		if row.PageID != page {
			continue
		}
		seen = true
		for _, f := range row.Findings {
			if f.Code == "note-misplaced" || (f.Code == "below-tier" && strings.Contains(f.Detail, "government guidance")) {
				t.Errorf("the topic list fails the guide statement: %s: %s", f.Code, f.Detail)
			}
		}
	}
	if !seen {
		t.Fatal("the page is not in the topic's audit")
	}
}

// Two searches find no law and a legal aid group's guide answers. The
// statement may stand on it with the site's legal aid note under it. A page
// that already answers from legal aid alone can ask for the two searches
// too, and keeps its statement when both find no law.
func TestPageLoop_legalAidAnswersWhereNoLawDoes(t *testing.T) {
	pg, page, _, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
		SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
		WHERE pb.id = $1 AND c.slug = 'duty-to-mitigate'`, page); err != nil {
		t.Fatal(err)
	}
	mint := func(role string) string {
		t.Helper()
		tok, err := pg.MintAgent(ctx, "test-run", role, page)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	research, checker := mint(store.RoleResearch), mint(store.RoleChecker)
	if err := pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", []string{"the rental act"}); err != nil {
		t.Fatal(err)
	}
	if err := pg.CheckNoLawGuide(ctx, page, checker, "duty-to-mitigate", []string{"court opinions"}, "The legal aid guide for renters: the landlord should try to re-rent."); err != nil {
		t.Fatal(err)
	}
	src, err := pg.UpsertSource(ctx, store.UpsertSourceParams{URL: "https://legalaid.example.org/guide-" + t.Name(), Publisher: "State Legal Aid", Kind: "nonprofit"})
	if err != nil {
		t.Fatal(err)
	}
	add := store.Move{Kind: store.MoveAdd, Statement: store.IngestStatementParams{
		BodyMD:      "Your landlord must try to rent the home again as soon as possible.",
		ConceptSlug: "duty-to-mitigate",
		Sources:     []store.IngestCitationParams{{SourceID: src.ID, Locator: "Can I break my lease?", Quote: "the landlord should try to re-rent the place as soon as possible", CheckedNow: true, CheckedBy: "test"}}}}
	change := func(moves ...store.Move) store.Change {
		return store.Change{PlaybookID: page, Check: "gap", By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch, Moves: moves}
	}
	res, err := pg.ApplyChange(ctx, change(add))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "nonprofit-alone") {
		t.Fatalf("kept=%v why=%q; legal aid alone with no note still fails", res.Kept, res.Why)
	}
	res, err = pg.ApplyChange(ctx, change(add, store.Move{Kind: store.MoveTip, Key: store.KeyAdded, Advice: store.NoLawLegalAidNote}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q; the legal aid statement with its note answers the question", res.Kept, res.Why)
	}

	// The same page with no searches on record: the statement is there and
	// rests on legal aid alone.
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM guide_answers`); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM nolaw_proposals`); err != nil {
		t.Fatal(err)
	}
	if err := pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", []string{"the rental act"}); err != nil {
		t.Fatalf("a page that answers from legal aid alone could not ask for the searches: %v", err)
	}
	filed, err := pg.CheckNoLaw(ctx, page, checker, "duty-to-mitigate", false, []string{"court opinions"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if filed {
		t.Fatal("a no-law record was filed beside a cited answer")
	}
	if recs, err := pg.PageCoverageRecords(ctx, page); err != nil || len(recs) != 0 {
		t.Fatalf("records = %+v err=%v; the answer stays, so no no-law record", recs, err)
	}
	p, err := pg.TopicPageOf(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Findings {
		if f.Code == "nonprofit-alone" || f.Code == "note-misplaced" {
			t.Errorf("the page still fails after two searches: %s: %s", f.Code, f.Detail)
		}
	}
	// A question answered from the law cannot ask.
	if err := pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", []string{"the rental act"}); err == nil {
		t.Fatal("a second finding was taken for a question already settled")
	}
}

// An add can go first on the page: a page may have no statement yet in its
// first section.
func TestPageLoop_anAddCanGoFirst(t *testing.T) {
	pg, page, _, cite := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
		SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
		WHERE pb.id = $1 AND c.slug = 'duty-to-mitigate'
		ON CONFLICT DO NOTHING`, page); err != nil {
		t.Fatal(err)
	}
	body := "Your landlord must try to rent the home again."
	res, err := pg.ApplyChange(ctx, store.Change{PlaybookID: page, Check: "gap", By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch,
		Moves: []store.Move{{Kind: store.MoveAdd, After: store.KeyFirst, Statement: store.IngestStatementParams{
			BodyMD: body, ConceptSlug: "duty-to-mitigate", Sources: []store.IngestCitationParams{cite}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q", res.Kept, res.Why)
	}
	if got := bodies(t, pg, page); len(got) != 4 || got[0] != body {
		t.Fatalf("bodies = %q; the new statement is first", got)
	}
}

// A page that stuck on a fault in the command can be taken up again by
// the session once the fault is fixed. It says what was fixed.
func TestPageLoop_retryAfterAFixInTheCommand(t *testing.T) {
	pg, page, _, _ := loopPage(t)
	ctx := context.Background()
	if err := pg.RetryAfterFix(ctx, page, "an add can go first"); err == nil {
		t.Fatal("a page that is not stuck was retried")
	}
	if _, err := pg.Pool().Exec(ctx, `UPDATE page_work SET stuck_reason = 'The add could not be placed.', stuck_at = NOW() WHERE playbook_id = $1`, page); err != nil {
		t.Fatal(err)
	}
	if err := pg.RetryAfterFix(ctx, page, " "); err == nil {
		t.Fatal("a retry with no reason was taken")
	}
	if err := pg.RetryAfterFix(ctx, page, "an add can go first"); err != nil {
		t.Fatal(err)
	}
	var stuck, by string
	if err := pg.Pool().QueryRow(ctx, `SELECT stuck_reason, retry_by FROM page_work WHERE playbook_id = $1`, page).Scan(&stuck, &by); err != nil {
		t.Fatal(err)
	}
	if stuck != "" || !strings.Contains(by, "an add can go first") {
		t.Fatalf("stuck=%q by=%q", stuck, by)
	}
}

// A locked statement that already answers an open question can take that
// question's label. Its words do not change. Any other label move on it is
// still refused.
func TestPageLoop_aLockedStatementCanTakeAnOpenQuestion(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
		SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
		WHERE pb.id = $1 AND c.slug = 'duty-to-mitigate'
		ON CONFLICT DO NOTHING`, page); err != nil {
		t.Fatal(err)
	}
	label := func(check, concept string) store.Change {
		return store.Change{PlaybookID: page, Check: check, By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch,
			Moves: []store.Move{{Kind: store.MoveLabel, Key: keys[0], Statement: store.IngestStatementParams{ConceptSlug: concept}}}}
	}
	res, err := pg.ApplyChange(ctx, label("gap", "forwarding-address"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "locked") {
		t.Fatalf("kept=%v why=%q; a label that answers no open question is refused on a locked statement", res.Kept, res.Why)
	}
	before := bodies(t, pg, page)
	res, err = pg.ApplyChange(ctx, label("gap", "duty-to-mitigate"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q; the locked statement takes the open question", res.Kept, res.Why)
	}
	if after := bodies(t, pg, page); !slices.Equal(before, after) {
		t.Fatalf("the words changed: %q -> %q", before, after)
	}
	if p, err := pg.TopicPageOf(ctx, page); err != nil || len(p.Gaps) != 0 {
		t.Fatalf("gaps = %+v err=%v", p.Gaps, err)
	}
}

// A merge that names no question keeps the question of the statement it
// merges into.
func TestPageLoop_aMergeKeepsTheQuestion(t *testing.T) {
	pg, page, keys, cite := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE statements SET concept_id = (SELECT id FROM concepts WHERE slug = 'forwarding-address')
		WHERE key = ANY($1::uuid[])`, []string{keys[0], keys[2]}); err != nil {
		t.Fatal(err)
	}
	overSize(t, pg, page)
	res, err := pg.ApplyChange(ctx, pageMove(page, store.RoleResearch, "over-statements", store.Move{
		Kind: store.MoveMerge, Key: keys[0], MergeKey: keys[2],
		Statement: store.IngestStatementParams{BodyMD: "Give your landlord your new address in writing. Your landlord must then return your deposit.", Sources: []store.IngestCitationParams{cite}}}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q", res.Kept, res.Why)
	}
	var concept string
	if err := pg.Pool().QueryRow(ctx, `
		SELECT COALESCE(c.slug, '') FROM statements s LEFT JOIN concepts c ON c.id = s.concept_id
		JOIN playbook_statements ps ON ps.statement_id = s.id
		WHERE ps.playbook_id = $1 AND s.key = $2::uuid`, page, keys[0]).Scan(&concept); err != nil {
		t.Fatal(err)
	}
	if concept != "forwarding-address" {
		t.Fatalf("concept = %q; the merged statement keeps its question", concept)
	}
}

// A page to-do opens the statements it names to the change that does it.
func TestPageLoop_aPageToDoOpensItsStatements(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	words := func(flags ...int64) store.Change {
		return store.Change{PlaybookID: page, Check: store.CheckTodo, By: store.ActorPageLoop, Session: "test-run", Role: store.RoleFixer,
			ResolvesFlags: flags,
			Moves:         []store.Move{{Kind: store.MoveWords, Key: keys[0], Statement: store.IngestStatementParams{BodyMD: "Give your landlord your new address in writing. Keep a copy."}}}}
	}
	flag, _, err := pg.FilePageFlag(ctx, page, store.PageFlagTodo, "Say to keep a copy.", []string{keys[0]}, store.ActorPageLoop)
	if err != nil {
		t.Fatal(err)
	}
	res, err := pg.ApplyChange(ctx, words(flag))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q; the to-do names the statement, so the change may reword it", res.Kept, res.Why)
	}
	// With the to-do done, the statement is locked again.
	res, err = pg.ApplyChange(ctx, words(flag))
	if err == nil && res.Kept {
		t.Fatal("a statement with no open to-do was reworded")
	}
}

// Where the law lets a renter act and sets no step, the statement says so,
// but only after a second search agrees.
func TestPageLoop_theLawSetsNoStep(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		WITH q AS (
			INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
			SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
			WHERE pb.id = $1 AND c.slug = 'constructive-eviction'
			ON CONFLICT DO NOTHING)
		UPDATE statements SET concept_id = (SELECT id FROM concepts WHERE slug = 'constructive-eviction')
		WHERE key = $2::uuid`, page, keys[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE playbook_statements ps SET stage = 'Before you move'
		FROM statements s WHERE s.id = ps.statement_id AND ps.playbook_id = $1 AND s.key = $2::uuid`, page, keys[2]); err != nil {
		t.Fatal(err)
	}
	research, err := pg.MintAgent(ctx, "test-run", store.RoleResearch, page)
	if err != nil {
		t.Fatal(err)
	}
	checker, err := pg.MintAgent(ctx, "test-run", store.RoleChecker, page)
	if err != nil {
		t.Fatal(err)
	}
	before := bodies(t, pg, page)
	say := store.Change{PlaybookID: page, Check: "section-no-step", CheckKey: keys[2], By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch,
		Moves: []store.Move{{Kind: store.MoveWords, Key: keys[2], Statement: store.IngestStatementParams{BodyMD: before[2] + " " + store.NoStepSentence}}}}
	// One search is not a finding: the sentence alone does not clear the check.
	res, err := pg.ApplyChange(ctx, say)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "no-step-unconfirmed") {
		t.Fatalf("kept=%v why=%q; the sentence needs a second search on record", res.Kept, res.Why)
	}
	if err := pg.ProposeNoStep(ctx, page, research, "duty-to-mitigate", []string{"the rental act"}); err == nil {
		t.Fatal("a question that needs no step from the law was proposed")
	}
	if err := pg.ProposeNoStep(ctx, page, research, "constructive-eviction", []string{"the rental act"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.CheckNoLaw(ctx, page, research, "constructive-eviction", false, []string{"court opinions"}, ""); err == nil {
		t.Fatal("the research agent checked its own finding")
	}
	if _, err := pg.CheckNoLaw(ctx, page, checker, "constructive-eviction", false, []string{"court opinions"}, ""); err != nil {
		t.Fatal(err)
	}
	if recs, err := pg.PageCoverageRecords(ctx, page); err != nil || len(recs) != 0 {
		t.Fatalf("records = %+v err=%v; no step is not a no-law record", recs, err)
	}
	// Another sentence is refused. The topic's sentence is kept.
	other := say
	other.Moves = []store.Move{{Kind: store.MoveWords, Key: keys[2], Statement: store.IngestStatementParams{BodyMD: before[2] + " The law says nothing about how."}}}
	if res, err = pg.ApplyChange(ctx, other); err != nil || res.Kept {
		t.Fatalf("kept=%v err=%v; only the topic's sentence clears the check", res.Kept, err)
	}
	if res, err = pg.ApplyChange(ctx, say); err != nil || !res.Kept {
		t.Fatalf("kept=%v why=%q err=%v", res.Kept, res.Why, err)
	}
}

// A second search in doubt says "found" and leaves the question for a
// person. The person's decision that the law sets no step does what an
// agreeing second search would have done. An agent cannot settle it.
func TestPageLoop_aPersonSettlesASearchInDoubt(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		WITH q AS (
			INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
			SELECT pb.topic_id, c.id, 'must', 'Before you move', 10, '' FROM playbooks pb, concepts c
			WHERE pb.id = $1 AND c.slug = 'constructive-eviction'
			ON CONFLICT DO NOTHING)
		UPDATE statements SET concept_id = (SELECT id FROM concepts WHERE slug = 'constructive-eviction')
		WHERE key = $2::uuid`, page, keys[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE playbook_statements ps SET stage = 'Before you move'
		FROM statements s WHERE s.id = ps.statement_id AND ps.playbook_id = $1 AND s.key = $2::uuid`, page, keys[2]); err != nil {
		t.Fatal(err)
	}
	research, err := pg.MintAgent(ctx, "test-run", store.RoleResearch, page)
	if err != nil {
		t.Fatal(err)
	}
	checker, err := pg.MintAgent(ctx, "test-run", store.RoleChecker, page)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.SettleSearch(ctx, page, "constructive-eviction", "no-step", "nazanin", "read both statutes"); err == nil {
		t.Fatal("a decision was taken with no second search on record")
	}
	if err := pg.ProposeNoStep(ctx, page, research, "constructive-eviction", []string{"the rental act"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.CheckNoLaw(ctx, page, checker, "constructive-eviction", true, []string{"court opinions"}, "In doubt: a statute sets a notice for another case."); err != nil {
		t.Fatal(err)
	}
	if err := pg.SettleSearch(ctx, page, "constructive-eviction", "no-step", store.ActorPageLoop, "read both statutes"); err == nil {
		t.Fatal("an agent settled a search in doubt")
	}
	if err := pg.SettleSearch(ctx, page, "constructive-eviction", "no-step", "nazanin", ""); err == nil {
		t.Fatal("a decision with no reason was taken")
	}
	if err := pg.SettleSearch(ctx, page, "constructive-eviction", "no-step", "nazanin", "The statute's notice is for another case."); err != nil {
		t.Fatal(err)
	}
	before := bodies(t, pg, page)
	say := store.Change{PlaybookID: page, Check: "section-no-step", CheckKey: keys[2], By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch,
		Moves: []store.Move{{Kind: store.MoveWords, Key: keys[2], Statement: store.IngestStatementParams{BodyMD: before[2] + " " + store.NoStepSentence}}}}
	res, err := pg.ApplyChange(ctx, say)
	if err != nil {
		t.Fatal(err)
	}
	// The second search's to-do is still open and is the person's to close;
	// the sentence itself is now allowed.
	if strings.Contains(res.Why, "no-step-unconfirmed") {
		t.Fatalf("why=%q; the person's decision confirms the finding", res.Why)
	}
}

// An intro move changes the page's own intro lines, and only to fix a
// check on them.
func TestPageLoop_anIntroMoveFixesTheIntro(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE topics SET intro_gives = 'late-rent-notice' WHERE id = (SELECT topic_id FROM playbooks WHERE id = $1)`, page); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `UPDATE playbooks SET intro_md = 'This page covers the deposit and lockouts.' WHERE id = $1`, page); err != nil {
		t.Fatal(err)
	}
	intro := func(check, body string) store.Change {
		return store.Change{PlaybookID: page, Check: check, By: store.ActorPageLoop, Session: "test-run", Role: store.RoleFixer,
			Moves: []store.Move{{Kind: store.MoveIntro, Statement: store.IngestStatementParams{BodyMD: body}}}}
	}
	res, err := pg.ApplyChange(ctx, intro("voice", "This page covers the deposit."))
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept || !strings.Contains(res.Why, "intro move fixes a check on the intro") {
		t.Fatalf("kept=%v why=%q; an intro move names a check on the intro", res.Kept, res.Why)
	}
	res, err = pg.ApplyChange(ctx, intro("intro-off-page", "This page covers the deposit."))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("kept=%v why=%q; the intro no longer names lockouts", res.Kept, res.Why)
	}
	var got string
	if err := pg.Pool().QueryRow(ctx, `SELECT intro_md FROM playbooks WHERE id = $1`, page).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "This page covers the deposit." {
		t.Fatalf("intro = %q", got)
	}
	if now := statementKeys(t, pg, page); !slices.Equal(now, keys) {
		t.Fatalf("an intro move changed the statements: %v, want %v", now, keys)
	}
}

// A change that does a to-do may remove the statement the to-do sits on.
// The to-do it names is done by the change, not superseded with the
// statement. (The query once could not take the list of to-do ids.)
func TestPageLoop_toDoRemovesItsStatement(t *testing.T) {
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.FileReviewerNote(ctx, page, keys[1], "Repeats the tip under it.", store.ActorReviewAgent); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := pg.Pool().QueryRow(ctx, `
		SELECT id FROM statement_proposals WHERE statement_key = $1::uuid AND status = 'pending'
		ORDER BY id DESC LIMIT 1`, keys[1]).Scan(&id); err != nil {
		t.Fatal(err)
	}
	res, err := pg.ApplyChange(ctx, store.Change{PlaybookID: page, Check: store.CheckTodo, Resolves: []int64{id},
		By: store.ActorPageLoop, Session: "test-run", Role: store.RoleResearch, Why: "the tip says it",
		Moves: []store.Move{{Kind: store.MoveRemove, Key: keys[1]}}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Kept {
		t.Fatalf("not kept: %s", res.Why)
	}
	if got := bodies(t, pg, page); len(got) != 2 {
		t.Errorf("page has %d statements, want 2", len(got))
	}
}
