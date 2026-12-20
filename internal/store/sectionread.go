package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The section read (ADR-037, amended 2026-12-11). The statement reader asks
// whether a stored quote backs a sentence. Nothing asked whether a section
// answers the question in its heading: a section could hold two true,
// well-sourced statements about something else. After every statement has
// passed, a second reader takes each section as a renter would and gives one
// verdict for it.
//
// What the command holds:
//   - A verdict stands only for the section as it was read. A change to a
//     section's statements, their order or their notes voids that section's
//     verdict. A statement moved from one section to another voids both.
//     A section that passed and has not changed is not read again: a second
//     reader could disagree with the first about the same words.
//   - A page is ready only when every section has a standing pass.
//   - A failed section becomes a to-do on its statements, which the loop
//     works like any other. The fix gets two tries. A third failure holds
//     the page for a person.

// RoleSection is the agent that reads sections. It changes nothing.
const RoleSection = "section"

// sectionTries is how many times a failed section goes back to be fixed
// before the page is held for a person.
const sectionTries = 2

const (
	SectionPassed = "passed"
	SectionFailed = "failed"
	SectionUnread = "unread"
)

// sectionHashSQL gives one row per section of each page whose topic takes a
// section read, in page order: a hash of what the read judges. It covers the
// section's statements in order, each with its key, its words and the notes
// and tips under it, and the notes at the top of the page. Sources are left
// out: whether a quote backs a sentence is the statement reader's question.
const sectionHashSQL = `
	SELECT ps.playbook_id, ps.stage,
	       md5(string_agg(s.key::text || '|' || s.body_md || '|' || COALESCE(n.slugs, ''), E'\n' ORDER BY ps.position)
	           || E'\n--\n' || COALESCE(top.slugs, ''))
	FROM playbook_statements ps
	JOIN statements s ON s.id = ps.statement_id
	JOIN playbooks pb ON pb.id = ps.playbook_id
	JOIN topics t ON t.id = pb.topic_id AND t.section_read
	LEFT JOIN LATERAL (
		SELECT string_agg(a.slug, ',' ORDER BY a.slug) AS slugs
		FROM playbook_advice pa JOIN advice a ON a.id = pa.advice_id
		WHERE pa.playbook_id = ps.playbook_id AND pa.statement_key = s.key) n ON true
	LEFT JOIN LATERAL (
		SELECT string_agg(a.slug, ',' ORDER BY a.slug) AS slugs
		FROM playbook_advice pa JOIN advice a ON a.id = pa.advice_id
		WHERE pa.playbook_id = ps.playbook_id AND pa.statement_key IS NULL) top ON true
	WHERE ps.playbook_id = ANY($1) AND ps.stage <> ''
	GROUP BY ps.playbook_id, ps.stage, top.slugs
	ORDER BY ps.playbook_id, min(ps.position)`

// SectionReadSince is when the section reader's present rules began for a
// topic. A verdict given before it does not stand: the section shows as
// unread and is read again, and an older failure does not count toward the
// hold. Move a topic's time forward when the section reader is given a rule
// that would have failed a section it passed. On 2026-12-19 the reader of
// landlord entry began to read each statement beside its stored quotes
// (one place given as general, wider than its quote, a legal claim on the
// site's guidance alone, a risky step with no warning), after a fresh reader
// failed pages it had passed.
var SectionReadSince = map[string]time.Time{
	"landlord-entry": time.Date(2026, 12, 20, 1, 12, 0, 0, time.UTC),
}

// PageSection is one section of a page as the section read sees it.
type PageSection struct {
	Stage string `json:"section"`
	// Questions are the questions the topic puts under this heading.
	Questions []string `json:"questions,omitempty"`
	// State is passed, failed or unread, for the section as it is now.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Tries counts the times this section has failed since a person last
	// asked for another try.
	Tries int `json:"failed_before,omitempty"`
	hash  string
}

// sectionStates reads the sections of each page whose topic takes a section
// read, in page order, with the standing verdict of each. A page of a topic
// without the read is left out.
func sectionStates(ctx context.Context, q rowQuerier, ids []int64) (map[int64][]PageSection, error) {
	out := map[int64][]PageSection{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, sectionHashSQL, ids)
	if err != nil {
		return nil, err
	}
	var read []int64
	for rows.Next() {
		var id int64
		var stage, hash string
		if err := rows.Scan(&id, &stage, &hash); err != nil {
			rows.Close()
			return nil, err
		}
		if len(out[id]) == 0 {
			read = append(read, id)
		}
		out[id] = append(out[id], PageSection{Stage: stage, State: SectionUnread, hash: hash})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(read) == 0 {
		return out, nil
	}

	// The questions the topic puts under each heading.
	qrows, err := q.Query(ctx, `
		SELECT pb.id, tq.stage, COALESCE(c.question, '')
		FROM playbooks pb
		JOIN topic_questions tq ON tq.topic_id = pb.topic_id AND tq.role = 'must' AND tq.stage <> ''
		JOIN concepts c ON c.id = tq.concept_id
		WHERE pb.id = ANY($1)
		ORDER BY pb.id, tq.position`, read)
	if err != nil {
		return nil, err
	}
	for qrows.Next() {
		var id int64
		var stage, question string
		if err := qrows.Scan(&id, &stage, &question); err != nil {
			qrows.Close()
			return nil, err
		}
		for i := range out[id] {
			if out[id][i].Stage == stage && question != "" {
				out[id][i].Questions = append(out[id][i].Questions, question)
			}
		}
	}
	qrows.Close()
	if err := qrows.Err(); err != nil {
		return nil, err
	}

	// The latest verdict of each section, and how often it has failed since
	// the last retry a person asked for.
	vrows, err := q.Query(ctx, `
		SELECT DISTINCT ON (r.playbook_id, r.stage)
		       r.playbook_id, r.stage, r.verdict, r.reason, r.section_hash, r.created_at, t.slug,
		       COALESCE((SELECT array_agg(f.created_at) FROM section_reads f
		        LEFT JOIN page_work w ON w.playbook_id = f.playbook_id
		        WHERE f.playbook_id = r.playbook_id AND f.stage = r.stage AND f.verdict = 'fail'
		          AND f.created_at > COALESCE(w.retry_at, '-infinity'::timestamptz)), '{}')
		FROM section_reads r
		JOIN playbooks pb ON pb.id = r.playbook_id
		JOIN topics t ON t.id = pb.topic_id
		WHERE r.playbook_id = ANY($1)
		ORDER BY r.playbook_id, r.stage, r.created_at DESC, r.id DESC`, read)
	if err != nil {
		return nil, err
	}
	for vrows.Next() {
		var id int64
		var stage, verdict, reason, hash, topic string
		var readAt time.Time
		var failedAt []time.Time
		if err := vrows.Scan(&id, &stage, &verdict, &reason, &hash, &readAt, &topic, &failedAt); err != nil {
			vrows.Close()
			return nil, err
		}
		// A read made under the section reader's older rules does not
		// stand, and its failures do not count toward the hold.
		since := SectionReadSince[topic]
		fails := 0
		for _, at := range failedAt {
			if at.After(since) {
				fails++
			}
		}
		for i := range out[id] {
			s := &out[id][i]
			if s.Stage != stage {
				continue
			}
			s.Tries = fails
			if hash != s.hash {
				continue // the section changed since: the verdict no longer stands
			}
			if !readAt.After(since) {
				continue // read under older rules: the section is read again
			}
			if verdict == "pass" {
				s.State = SectionPassed
			} else {
				s.State, s.Reason = SectionFailed, reason
			}
		}
	}
	vrows.Close()
	return out, vrows.Err()
}

// PageSections is the sections of one page with their standing verdicts.
// It is empty for a topic that takes no section read.
func (pg *PG) PageSections(ctx context.Context, playbookID int64) ([]PageSection, error) {
	all, err := sectionStates(ctx, pg.pool, []int64{playbookID})
	if err != nil {
		return nil, err
	}
	return all[playbookID], nil
}

// sectionsLeft counts the sections of a page with no standing pass.
func sectionsLeft(ss []PageSection) int {
	n := 0
	for _, s := range ss {
		if s.State != SectionPassed {
			n++
		}
	}
	return n
}

// SectionReaderMayRead says whether a token may give section verdicts on a
// page: it is the page's section reader, nothing on the page fails, and
// every statement has passed its own read.
func (pg *PG) SectionReaderMayRead(ctx context.Context, playbookID int64, token string) (LoopAgent, error) {
	a, err := pg.AgentOf(ctx, token)
	if err != nil {
		return a, err
	}
	if a.Role != RoleSection || a.Page != playbookID {
		return a, fmt.Errorf("the token is for the %s of page %d, not the section reader of page %d", a.Role, a.Page, playbookID)
	}
	pa, err := pg.auditPage(ctx, pg.pool, playbookID)
	if err != nil {
		return a, err
	}
	fails, unread := 0, 0
	for _, f := range pa.Findings {
		switch {
		case f.Code == unreviewedCode:
			unread++
		case counted(f):
			fails++
		}
	}
	if fails > 0 {
		return a, fmt.Errorf("page %d still has %d failing check(s) or open to-do(s); its sections are read once nothing fails", playbookID, fails)
	}
	if unread > 0 {
		return a, fmt.Errorf("page %d has statements the reader has not passed; its sections are read after every statement has passed", playbookID)
	}
	return a, nil
}

// SectionVerdict is the section reader's verdict on one section.
type SectionVerdict struct {
	Stage   string   `json:"section"`
	Verdict string   `json:"verdict"` // pass or fail
	Reason  string   `json:"reason,omitempty"`
	Keys    []string `json:"keys,omitempty"` // the statements a failure is about; the whole section when empty
}

// SectionReadResult says what a read left behind.
type SectionReadResult struct {
	Passed []string `json:"passed"`
	Failed []string `json:"failed"`
	// Todos are the to-dos filed for failed sections.
	Todos []int64 `json:"todos,omitempty"`
	// Held is set when a section failed again after its two tries: the page
	// now waits for a person.
	Held bool `json:"held,omitempty"`
}

// sectionFixOrder is what a to-do for a failed section tells the agent. It
// is written by the command so every agent reads the same order.
const sectionFixOrder = `Fix it in this order and stop at the first that works. ` +
	`1. If a statement in this section already answers the question, put it first in the section with an order move. ` +
	`2. If a statement's stored quote answers the question and the statement talks around it, reword it to say the answer first; say only what the quote backs. ` +
	`3. A statement that answers another section's question belongs there: move it with a label move, and merge it into the statement there that already says it. Each fact has one home. ` +
	`4. If nothing on the page answers the question, find the law: a statute, or a ruling on a rented home (a ruling says "a court said"). ` +
	`5. If two searches find no law, propose that with loop nolaw; the "No law found." note then leads the section. ` +
	`Never write an answer no source backs. Close this to-do in the change that fixes it, with "resolves_page_todos".`

// RecordSectionReads files one read of a page: a verdict for every section
// with no standing pass, and none for a section that has one. A failed
// section becomes a to-do on its statements, and the
// page goes back to the run that read it. A section that fails after its
// two tries holds the page for a person instead.
func (pg *PG) RecordSectionReads(ctx context.Context, playbookID int64, session, by string, verdicts []SectionVerdict) (SectionReadResult, error) {
	var res SectionReadResult
	by, session = strings.TrimSpace(by), strings.TrimSpace(session)
	if by == "" {
		return res, errors.New("a section read names who made it")
	}
	err := pgx.BeginTxFunc(ctx, pg.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		res = SectionReadResult{}
		all, err := sectionStates(ctx, tx, []int64{playbookID})
		if err != nil {
			return err
		}
		sections := all[playbookID]
		if len(sections) == 0 {
			return fmt.Errorf("page %d has no sections to read, or its topic takes no section read", playbookID)
		}
		// One verdict for every section that waits for a read. A section
		// that passed and has not changed keeps its verdict: it is not read
		// again.
		given := map[string]SectionVerdict{}
		for _, v := range verdicts {
			v.Stage, v.Reason = strings.TrimSpace(v.Stage), strings.TrimSpace(v.Reason)
			at := slices.IndexFunc(sections, func(s PageSection) bool { return s.Stage == v.Stage })
			if at < 0 {
				return fmt.Errorf("page %d has no section %q", playbookID, v.Stage)
			}
			if sections[at].State == SectionPassed {
				return fmt.Errorf("section %q has passed and has not changed since; it is not read again", v.Stage)
			}
			if _, dup := given[v.Stage]; dup {
				return fmt.Errorf("section %q has two verdicts", v.Stage)
			}
			switch v.Verdict {
			case "pass":
			case "fail":
				if v.Reason == "" {
					return fmt.Errorf("section %q fails with no reason; say what a renter does not learn", v.Stage)
				}
			default:
				return fmt.Errorf("section %q: the verdict is pass or fail", v.Stage)
			}
			given[v.Stage] = v
		}
		for _, s := range sections {
			if _, ok := given[s.Stage]; !ok && s.State != SectionPassed {
				return fmt.Errorf("no verdict for section %q; a read covers every section that has not passed", s.Stage)
			}
		}

		// The statements of each section, for a failure that names none.
		inSection := map[string][]string{}
		onPage := map[string]bool{}
		krows, err := tx.Query(ctx, `
			SELECT s.key::text, ps.stage FROM playbook_statements ps
			JOIN statements s ON s.id = ps.statement_id
			WHERE ps.playbook_id = $1 ORDER BY ps.position`, playbookID)
		if err != nil {
			return err
		}
		for krows.Next() {
			var key, stage string
			if err := krows.Scan(&key, &stage); err != nil {
				krows.Close()
				return err
			}
			inSection[stage] = append(inSection[stage], key)
			onPage[key] = true
		}
		krows.Close()
		if err := krows.Err(); err != nil {
			return err
		}

		var holds []string
		for _, s := range sections {
			v, ok := given[s.Stage]
			if !ok {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO section_reads (playbook_id, stage, verdict, reason, section_hash, read_by)
				VALUES ($1, $2, $3, $4, $5, $6)`, playbookID, s.Stage, v.Verdict, v.Reason, s.hash, by); err != nil {
				return err
			}
			if v.Verdict == "pass" {
				res.Passed = append(res.Passed, s.Stage)
				continue
			}
			res.Failed = append(res.Failed, s.Stage)
			// s.Tries counts the failures before this one.
			if s.Tries >= sectionTries {
				holds = append(holds, fmt.Sprintf("%q: %s", s.Stage, v.Reason))
				continue
			}
			keys := v.Keys
			for _, k := range keys {
				if !onPage[strings.ToLower(strings.TrimSpace(k))] {
					return fmt.Errorf("section %q: statement %s is not on page %d", s.Stage, k, playbookID)
				}
			}
			if len(keys) == 0 {
				keys = inSection[s.Stage]
			}
			note := fmt.Sprintf("The section %q does not answer its question (failure %d of %d before the page is held). The reader says: %s %s",
				s.Stage, s.Tries+1, sectionTries+1, v.Reason, sectionFixOrder)
			flag, filed, err := insertPageFlag(ctx, tx, playbookID, PageFlagTodo, note, keys, by)
			if err != nil {
				return err
			}
			if filed {
				res.Todos = append(res.Todos, flag)
			}
		}

		if len(holds) > 0 {
			reason := "A section still does not answer its question after two fixes. " + strings.Join(holds, " ") +
				" Decide what the section should say, or that it may stand, then lift this hold."
			flag, _, err := insertPageFlag(ctx, tx, playbookID, PageFlagHeld, reason, nil, by)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE page_flags SET action = $2 WHERE id = $1 AND status = 'open'`, flag, NeedDecide); err != nil {
				return err
			}
			res.Held = true
			return nil
		}

		// A page with a section to fix goes back to the run that read it,
		// unless another run holds it now.
		if len(res.Todos) > 0 && session != "" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO page_work (playbook_id, claimed_by, claimed_at) VALUES ($1, $2, NOW())
				ON CONFLICT (playbook_id) DO UPDATE SET claimed_by = EXCLUDED.claimed_by, claimed_at = NOW()
				WHERE page_work.claimed_by IN ('', EXCLUDED.claimed_by)
				   OR page_work.claimed_at IS NULL
				   OR page_work.claimed_at < NOW() - $3::interval`, playbookID, session, claimWindow()); err != nil {
				return err
			}
		}
		return nil
	})
	return res, err
}
