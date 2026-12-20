package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// sectionPage is loopPage on a topic that takes a section read, with its
// three statements in two sections.
func sectionPage(t *testing.T) (*store.PG, int64, []string) {
	t.Helper()
	pg, page, keys, _ := loopPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE topics SET section_read = true WHERE id = (SELECT topic_id FROM playbooks WHERE id = $1)`, page); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE playbook_statements ps SET stage = CASE
			WHEN position < (SELECT max(position) FROM playbook_statements WHERE playbook_id = $1) THEN 'When you can leave early'
			ELSE 'After you move out' END
		WHERE playbook_id = $1`, page); err != nil {
		t.Fatal(err)
	}
	return pg, page, keys
}

func sectionStatesOf(t *testing.T, pg *store.PG, page int64) map[string]string {
	t.Helper()
	ss, err := pg.PageSections(context.Background(), page)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range ss {
		out[s.Stage] = s.State
	}
	return out
}

const (
	secLeave = "When you can leave early"
	secAfter = "After you move out"
)

func TestSectionRead_aVerdictStandsOnlyForThePageAsRead(t *testing.T) {
	pg, page, _ := sectionPage(t)
	ctx := context.Background()

	if got := sectionStatesOf(t, pg, page); len(got) != 2 || got[secLeave] != store.SectionUnread || got[secAfter] != store.SectionUnread {
		t.Fatalf("sections = %v; both start unread", got)
	}
	if p := rowFor(t, pg, "rev-topic-"+t.Name(), page); p.SectionsUnread != 2 {
		t.Fatalf("sections unread = %d, want 2", p.SectionsUnread)
	}

	// A read covers every section that has not passed.
	pass := func(stage string) store.SectionVerdict { return store.SectionVerdict{Stage: stage, Verdict: "pass"} }
	if _, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, []store.SectionVerdict{pass(secLeave)}); err == nil ||
		!strings.Contains(err.Error(), "every section") {
		t.Fatalf("err = %v; a read with a section missing is refused", err)
	}
	if _, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, []store.SectionVerdict{pass(secLeave), pass(secAfter), pass("Nowhere")}); err == nil {
		t.Fatal("a verdict for a section the page does not have was taken")
	}
	if _, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop,
		[]store.SectionVerdict{pass(secLeave), {Stage: secAfter, Verdict: "fail"}}); err == nil {
		t.Fatal("a failure with no reason was taken")
	}

	res, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, []store.SectionVerdict{pass(secLeave), pass(secAfter)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Passed) != 2 || len(res.Failed) != 0 {
		t.Fatalf("res = %+v", res)
	}
	if got := sectionStatesOf(t, pg, page); got[secLeave] != store.SectionPassed || got[secAfter] != store.SectionPassed {
		t.Fatalf("sections = %v; both passed", got)
	}

	// A change to one section voids that section's verdict. The other
	// section did not change: it keeps its pass and is not read again.
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE statements SET body_md = body_md || ' Keep a copy.'
		WHERE id = (SELECT statement_id FROM playbook_statements WHERE playbook_id = $1 ORDER BY position DESC LIMIT 1)`, page); err != nil {
		t.Fatal(err)
	}
	if got := sectionStatesOf(t, pg, page); got[secLeave] != store.SectionPassed || got[secAfter] != store.SectionUnread {
		t.Fatalf("sections = %v; only the changed section is unread", got)
	}
	if _, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, []store.SectionVerdict{pass(secLeave), pass(secAfter)}); err == nil ||
		!strings.Contains(err.Error(), "not read again") {
		t.Fatalf("err = %v; a section that passed and has not changed is not read again", err)
	}
	if _, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, []store.SectionVerdict{pass(secAfter)}); err != nil {
		t.Fatal(err)
	}

	// A statement moved to another section voids both: the one it left and
	// the one it joined.
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE playbook_statements SET stage = $2
		WHERE playbook_id = $1 AND position = (SELECT min(position) + 1 FROM playbook_statements WHERE playbook_id = $1)`, page, secAfter); err != nil {
		t.Fatal(err)
	}
	if got := sectionStatesOf(t, pg, page); got[secLeave] != store.SectionUnread || got[secAfter] != store.SectionUnread {
		t.Fatalf("sections = %v; a move voids the section it left and the one it joined", got)
	}

	// A note placed under a statement changes what the section says.
	if _, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, []store.SectionVerdict{pass(secLeave), pass(secAfter)}); err != nil {
		t.Fatal(err)
	}
}

func TestSectionRead_aFailedSectionGetsTwoFixesThenAPerson(t *testing.T) {
	pg, page, keys := sectionPage(t)
	ctx := context.Background()
	first := true
	read := func() store.SectionReadResult {
		t.Helper()
		vs := []store.SectionVerdict{{Stage: secLeave, Verdict: "fail", Reason: "It gives a deposit rule and never says when a renter may leave."}}
		if first {
			// The other section passes once and is not read again.
			vs = append(vs, store.SectionVerdict{Stage: secAfter, Verdict: "pass"})
			first = false
		}
		res, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, vs)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// The first failure is a to-do on the section's statements.
	res := read()
	if len(res.Todos) != 1 || res.Held {
		t.Fatalf("res = %+v; one to-do, no hold", res)
	}
	flags, err := pg.OpenPageFlags(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	if len(flags) != 1 || flags[0].Kind != store.PageFlagTodo || len(flags[0].Keys) != 2 ||
		!strings.Contains(flags[0].Note, "never says when a renter may leave") || !strings.Contains(flags[0].Note, "Each fact has one home") {
		t.Fatalf("flags = %+v", flags)
	}
	for _, k := range flags[0].Keys {
		if k != keys[0] && k != keys[1] {
			t.Fatalf("to-do names %s, which is not in the failed section", k)
		}
	}
	if got := sectionStatesOf(t, pg, page); got[secLeave] != store.SectionFailed || got[secAfter] != store.SectionPassed {
		t.Fatalf("sections = %v", got)
	}

	// The second failure is another to-do. The third holds the page.
	if res := read(); len(res.Todos) != 1 || res.Held {
		t.Fatalf("second failure: %+v", res)
	}
	if res := read(); !res.Held || len(res.Todos) != 0 {
		t.Fatalf("third failure: %+v; the page is held for a person", res)
	}
	p, err := pg.TopicPageOf(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	if p.State != store.PageHeld || p.Action != store.NeedDecide || !strings.Contains(p.Why, "after two fixes") {
		t.Fatalf("state=%s action=%q why=%q", p.State, p.Action, p.Why)
	}
}

func TestSectionRead_onlyTheSectionReaderOnceNothingFails(t *testing.T) {
	pg, page, _ := sectionPage(t)
	ctx := context.Background()
	reader, err := pg.MintAgent(ctx, "test-run", store.RoleReader, page)
	if err != nil {
		t.Fatal(err)
	}
	section, err := pg.MintAgent(ctx, "test-run", store.RoleSection, page)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.SectionReaderMayRead(ctx, page, reader); err == nil || !strings.Contains(err.Error(), "not the section reader") {
		t.Fatalf("err = %v; the statement reader's token does not read sections", err)
	}
	// The seeded page has failing checks: its sections are not read yet.
	if _, err := pg.SectionReaderMayRead(ctx, page, section); err == nil || !strings.Contains(err.Error(), "once nothing fails") {
		t.Fatalf("err = %v; sections are read once nothing fails", err)
	}
}

// A topic that takes no section read has no sections to wait for.
func TestSectionRead_offByDefault(t *testing.T) {
	pg, page, _, _ := loopPage(t)
	if ss, err := pg.PageSections(context.Background(), page); err != nil || len(ss) != 0 {
		t.Fatalf("sections = %v err = %v", ss, err)
	}
	if p := rowFor(t, pg, "rev-topic-"+t.Name(), page); p.SectionsUnread != 0 {
		t.Fatalf("sections unread = %d on a topic with no section read", p.SectionsUnread)
	}
}

// When the section reader is given new rules for a topic, a pass it gave
// before does not stand, and an older failure does not count toward the hold.
func TestSectionRead_aVerdictFromOlderRulesDoesNotStand(t *testing.T) {
	pg, page, _ := sectionPage(t)
	ctx := context.Background()
	topic := "rev-topic-" + t.Name()
	if _, err := pg.RecordSectionReads(ctx, page, "test-run", store.ActorPageLoop, []store.SectionVerdict{
		{Stage: secLeave, Verdict: "pass"}, {Stage: secAfter, Verdict: "fail", Reason: "It does not answer."},
	}); err != nil {
		t.Fatal(err)
	}
	if got := sectionStatesOf(t, pg, page); got[secLeave] != store.SectionPassed || got[secAfter] != store.SectionFailed {
		t.Fatalf("sections = %v", got)
	}

	store.SectionReadSince[topic] = time.Now().Add(time.Hour)
	t.Cleanup(func() { delete(store.SectionReadSince, topic) })
	ss, err := pg.PageSections(ctx, page)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ss {
		if s.State != store.SectionUnread || s.Tries != 0 {
			t.Fatalf("%s: state %s, failed before %d; an older verdict stands", s.Stage, s.State, s.Tries)
		}
	}
}
