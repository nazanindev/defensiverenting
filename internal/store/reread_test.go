package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// An approval from before the reader's present rules does not count once the
// loop takes the page. A later one does, and a live page keeps all of its own.
func TestPageLoop_oldApprovalsAreReadAgain(t *testing.T) {
	pg, page, keys := sectionPage(t)
	ctx := context.Background()
	stamp := func(key string, at time.Time) {
		t.Helper()
		if _, err := pg.Pool().Exec(ctx, `
			UPDATE statements s SET last_reviewed_at = $3, reviewed_by = 'test', reviewed_hash = h.hash
			FROM statement_review_hash h, playbook_statements ps
			WHERE h.statement_id = s.id AND ps.statement_id = s.id AND ps.playbook_id = $1 AND s.key = $2::uuid`, page, key, at); err != nil {
			t.Fatal(err)
		}
	}
	read := func() map[string]bool {
		t.Helper()
		rows, err := pg.Pool().Query(ctx, `
			SELECT s.key::text, s.last_reviewed_at IS NOT NULL AND s.reviewed_hash = h.hash
			FROM statements s JOIN statement_review_hash h ON h.statement_id = s.id
			JOIN playbook_statements ps ON ps.statement_id = s.id WHERE ps.playbook_id = $1`, page)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var k string
			var ok bool
			if err := rows.Scan(&k, &ok); err != nil {
				t.Fatal(err)
			}
			out[k] = ok
		}
		return out
	}
	stamp(keys[0], store.LoopReadSince.Add(-time.Hour))
	stamp(keys[1], store.LoopReadSince.Add(time.Hour))
	if got := read(); !got[keys[0]] || !got[keys[1]] {
		t.Fatalf("stamps = %v; both count before the page is taken", got)
	}

	if _, err := pg.Pool().Exec(ctx, `UPDATE playbooks SET status = 'published' WHERE id = $1`, page); err != nil {
		t.Fatal(err)
	}
	if n, err := pg.RereadPage(ctx, page); err != nil || n != 0 {
		t.Fatalf("n = %d err = %v; a live page keeps its approvals", n, err)
	}
	if _, err := pg.Pool().Exec(ctx, `UPDATE playbooks SET status = 'draft' WHERE id = $1`, page); err != nil {
		t.Fatal(err)
	}

	if err := pg.ClaimPage(ctx, page, "test-run"); err != nil {
		t.Fatal(err)
	}
	if got := read(); got[keys[0]] || !got[keys[1]] {
		t.Fatalf("stamps = %v; only the old one is read again", got)
	}
	var by string
	if err := pg.Pool().QueryRow(ctx, `
		SELECT s.reviewed_by FROM statements s JOIN playbook_statements ps ON ps.statement_id = s.id
		WHERE ps.playbook_id = $1 AND s.key = $2::uuid`, page, keys[0]).Scan(&by); err != nil || by != "test" {
		t.Fatalf("by = %q err = %v; who approved it stays", by, err)
	}
}

// A statement can hold a question and not answer it. Once the section reader
// has said so, the research agent may propose that no law answers it.
func TestPageLoop_noLawWhereTheReaderFailedTheAnswer(t *testing.T) {
	pg, page, keys := sectionPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE statements s SET concept_id = (SELECT id FROM concepts WHERE slug = 'duty-to-mitigate')
		FROM playbook_statements ps WHERE ps.statement_id = s.id AND ps.playbook_id = $1 AND s.key = $2::uuid`, page, keys[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO citations (statement_id, source_id, locator, quote)
		SELECT ps.statement_id, src.id, '1', 'a statute' FROM playbook_statements ps
		JOIN statements s ON s.id = ps.statement_id, (SELECT id FROM sources WHERE kind = 'statute' ORDER BY id DESC LIMIT 1) src
		WHERE ps.playbook_id = $1 AND s.key = $2::uuid`, page, keys[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer)
		SELECT pb.topic_id, c.id, 'must', $2, 10, '' FROM playbooks pb, concepts c
		WHERE pb.id = $1 AND c.slug = 'duty-to-mitigate'`, page, secLeave); err != nil {
		t.Fatal(err)
	}
	research, err := pg.MintAgent(ctx, "test-run", store.RoleResearch, page)
	if err != nil {
		t.Fatal(err)
	}
	propose := func() error {
		return pg.ProposeNoLaw(ctx, page, research, "duty-to-mitigate", []string{"the rental act"})
	}
	if err := propose(); err == nil || !strings.Contains(err.Error(), "still has to answer") {
		t.Fatalf("err = %v; an answered question takes no proposal", err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO section_reads (playbook_id, stage, verdict, reason, section_hash, read_by)
		VALUES ($1, $2, 'fail', 'does not answer it', 'x', 'test')`, page, secLeave); err != nil {
		t.Fatal(err)
	}
	if err := propose(); err != nil {
		t.Fatalf("err = %v; the reader said the statement does not answer it", err)
	}
}

// The tip that sends the renter to their lease sits in the page's first
// section.
func TestPageAudit_leaseTipSitsInTheFirstSection(t *testing.T) {
	in := store.AuditInput{
		Language: "en", PageKind: "situation", Shape: &store.TopicShape{},
		Statements: []store.AuditStatement{
			{Key: "a", Stage: "When your landlord can come in", Body: "Your landlord must give you 24 hours' notice in writing before coming in."},
			{Key: "b", Stage: "Can you say no", Body: "You can say no to an entry at night."},
		},
	}
	misplaced := func(key string) int {
		in.Notes = []store.AuditNote{{Slug: "lease-entry-rules", Kind: "tip", StatementKey: key}}
		n := 0
		for _, f := range store.PageAuditChecks(in) {
			if f.Code == "note-misplaced" && strings.Contains(f.Detail, "first section") {
				n++
			}
		}
		return n
	}
	if got := misplaced("a"); got != 0 {
		t.Fatalf("the tip under a first-section statement: %d findings, want 0", got)
	}
	if got := misplaced("b"); got != 1 {
		t.Fatalf("the tip under a later section: %d findings, want 1", got)
	}
}

// A page whose notice answer rests on no statute is a short page with a
// lower cap. One that cites a statute keeps the topic's cap.
func TestPageAudit_shortPageWhereNoLawAnswersTheFirstQuestion(t *testing.T) {
	shape := &store.TopicShape{Slug: "landlord-entry"}
	shape.Size.MaxStatements, shape.Size.MaxWords = 12, 650
	page := func(kind string, n int) store.AuditInput {
		in := store.AuditInput{Language: "en", PageKind: "situation", Place: "Texas", Shape: shape}
		in.Statements = append(in.Statements, store.AuditStatement{Key: "k0", Concept: "entry-notice-period", Body: "Your lease decides how much notice you get.",
			Citations: []store.QualityCitation{{SourceKind: kind}}})
		for i := 1; i < n; i++ {
			in.Statements = append(in.Statements, store.AuditStatement{Key: fmt.Sprintf("k%d", i), Body: "Write to your landlord and keep a copy."})
		}
		return in
	}
	over := func(in store.AuditInput) bool {
		for _, f := range store.PageAuditChecks(in) {
			if f.Code == "over-statements" {
				return true
			}
		}
		return false
	}
	if _, short := page("gov_guidance", 9).Short(); !short {
		t.Fatal("a notice answer that rests on a guide: want a short page")
	}
	if !over(page("gov_guidance", 9)) {
		t.Fatal("a short page with 9 statements: want over-statements")
	}
	if over(page("gov_guidance", 8)) {
		t.Fatal("a short page with 8 statements: want no over-statements")
	}
	country := page("gov_guidance", 9)
	country.Place = ""
	if _, short := country.Short(); short {
		t.Fatal("the page for the country is not a short page")
	}
	if _, short := page("statute", 9).Short(); short {
		t.Fatal("a notice answer that cites a statute: not a short page")
	}
	if over(page("statute", 9)) {
		t.Fatal("a page with a statute and 9 statements is under the topic's cap")
	}
}

// A draft that revises a live page shares statements with it. An old
// approval on one stays, for the live page, and the draft still counts the
// statement as unread until the reader has read it again.
func TestPageLoop_sharedOldApprovalIsReadAgainOnTheDraft(t *testing.T) {
	pg, page, keys := sectionPage(t)
	ctx := context.Background()
	if _, err := pg.Pool().Exec(ctx, `
		UPDATE statements s SET last_reviewed_at = $2, reviewed_by = 'test', reviewed_hash = h.hash
		FROM statement_review_hash h, playbook_statements ps
		WHERE h.statement_id = s.id AND ps.statement_id = s.id AND ps.playbook_id = $1`, page, store.LoopReadSince.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// The live page: a copy of the draft's row that holds the first statement.
	var cols string
	if err := pg.Pool().QueryRow(ctx, `
		SELECT string_agg(CASE WHEN column_name = 'status' THEN '''published''' ELSE quote_ident(column_name) END, ', ' ORDER BY ordinal_position)
		       || '|' || string_agg(quote_ident(column_name), ', ' ORDER BY ordinal_position)
		FROM information_schema.columns
		WHERE table_name = 'playbooks' AND table_schema = current_schema() AND is_generated = 'NEVER' AND column_name <> 'id'`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	sel, into, _ := strings.Cut(cols, "|")
	var live int64
	if err := pg.Pool().QueryRow(ctx, `INSERT INTO playbooks (`+into+`) SELECT `+sel+` FROM playbooks WHERE id = $1 RETURNING id`, page).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO playbook_statements (playbook_id, statement_id, position, stage)
		SELECT $2, ps.statement_id, 0, ps.stage FROM playbook_statements ps JOIN statements s ON s.id = ps.statement_id
		WHERE ps.playbook_id = $1 AND s.key = $3::uuid`, page, live, keys[0]); err != nil {
		t.Fatal(err)
	}
	unread := func(id int64) string {
		t.Helper()
		issues, err := pg.AuthorPlaybookIssues(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, is := range issues {
			if is.Code == "unreviewed-statement" {
				return is.Detail
			}
		}
		return ""
	}
	if got := unread(page); got != "" {
		t.Fatalf("unread = %q; nothing is unread before the page is taken", got)
	}
	if err := pg.ClaimPage(ctx, page, "test-run"); err != nil {
		t.Fatal(err)
	}
	pending, err := pg.RereadPending(ctx, page)
	if err != nil || len(pending) != 1 || !pending[keys[0]] {
		t.Fatalf("pending = %v err = %v; the shared statement waits for a second read", pending, err)
	}
	if got := unread(page); got == "" {
		t.Fatal("the draft counts nothing as unread")
	}
	if got := unread(live); got != "" {
		t.Fatalf("live unread = %q; the live page keeps its approval", got)
	}
	var by string
	stampOf := func() string {
		t.Helper()
		if err := pg.Pool().QueryRow(ctx, `
			SELECT s.reviewed_by FROM statements s JOIN statement_review_hash h ON h.statement_id = s.id
			WHERE s.key = $1::uuid AND s.reviewed_hash = h.hash`, keys[0]).Scan(&by); err != nil {
			t.Fatal(err)
		}
		return by
	}
	if stampOf() != "test" {
		t.Fatalf("by = %q; the approval stays as it was", by)
	}
	// The other statements were not shared: their old approvals are dropped
	// the old way. Pass every one, the shared one included.
	for _, k := range keys {
		if err := pg.PassStatement(ctx, page, k, store.PassEvidence{SourceURL: "https://example.org/law", Passage: "the words", Reason: "the quote says it"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := unread(page); got != "" {
		t.Fatalf("unread = %q; the reader read every statement", got)
	}
	if stampOf() != "test" {
		t.Fatalf("by = %q; a second read does not change the live page's approval", by)
	}
	// A second claim does not ask again.
	if err := pg.ClaimPage(ctx, page, "test-run"); err != nil {
		t.Fatal(err)
	}
	if pending, _ := pg.RereadPending(ctx, page); len(pending) != 0 {
		t.Fatalf("pending = %v; a statement read again is not asked twice", pending)
	}
}
