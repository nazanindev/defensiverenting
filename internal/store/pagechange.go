package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nazanindev/defensiverenting/internal/voice"
)

// The page loop's one write (ADR-037 D2 to D4). An agent hands in a change:
// one or more moves on one draft page, aimed at one failing check. The page
// is judged before and after inside one transaction. The change is kept only
// if the check it names got better and no other check got worse. Otherwise
// the transaction rolls back and the attempt is recorded as discarded.
//
// The agent decides what to try. This code decides what is kept.

// The kinds of move. The first four change one statement and need it
// unlocked (D3). The rest are page moves: they treat statements as whole
// blocks and may act on a locked one.
const (
	MoveWords  = "words"  // new wording; citations and tags stay
	MoveQuote  = "quote"  // new quotes or locators from the same sources; wording stays
	MoveLabel  = "label"  // question or section; wording and citations stay
	MoveClaim  = "claim"  // the statement replaced: wording and citations
	MoveAdd    = "add"    // a new statement
	MoveRemove = "remove" // a statement leaves the page
	MoveMerge  = "merge"  // two statements become one that keeps both sets of citations
	MoveOrder  = "order"  // the page's statements in a new order
	MoveTip    = "tip"    // a registry entry attached under a statement
	MoveUntip  = "untip"  // a registry entry detached
)

// CheckTodo is the check a change names when it does a person's to-do
// instead of fixing a computed check.
const CheckTodo = "todo"

// pageMoveTries is how many discarded page moves one check gets on a page
// before the agent has to stop and say why (D4).
const pageMoveTries = 2

// claimTTL is how long a claim holds a page with no further work.
const claimTTL = 2 * time.Hour

// Move is one move of a change.
type Move struct {
	Kind string
	// Key is the statement the move is about. For add it is empty.
	Key string
	// Statement carries what the move writes: the body for words, the
	// citations for quote, the question and section for label, everything
	// for claim, add and merge. Sources are already resolved to source rows
	// and their quotes checked by the caller.
	Statement IngestStatementParams
	// Followers are statements inserted after a claim or a merge: a split.
	Followers []IngestStatementParams
	// MergeKey is the statement a merge folds in.
	MergeKey string
	// After is the key a new statement follows. Empty puts it last.
	After string
	// Order is every key on the page in the new order.
	Order []string
	// Advice is the registry slug of a tip or note.
	Advice string
}

// sizeChecks are the page checks a cut or a merge fixes.
var sizeChecks = map[string]bool{"over-statements": true, "over-words": true}

// repeatChecks are the checks for a registry entry's words written into a
// statement.
var repeatChecks = map[string]bool{"warning-in-statement": true, "advice-in-statement": true}

// cutChecks are the checks a removal may name: the page is over one of its
// caps. A statement never leaves the page to clear a check on itself, since
// removing a failing statement always lowers the count of failures and says
// nothing about what the page lost.
var cutChecks = map[string]bool{"over-statements": true, "over-words": true, "over-extras": true}

// statementFix says whether a move rewrites a statement in place.
func (m Move) statementFix() bool {
	switch m.Kind {
	case MoveWords, MoveQuote, MoveLabel, MoveClaim:
		return true
	}
	return false
}

func (m Move) pageMove() bool {
	switch m.Kind {
	case MoveAdd, MoveRemove, MoveMerge, MoveOrder:
		return true
	}
	return false
}

// Change is one or more moves on one draft page, judged together.
type Change struct {
	PlaybookID int64
	// Check is the code of the failing check the change fixes, or CheckTodo.
	// CheckKey is the statement the check sits on, empty for a page check.
	Check    string
	CheckKey string
	Moves    []Move
	// Resolves are the statement to-dos the change does, by id.
	// ResolvesFlags are the page to-dos.
	Resolves      []int64
	ResolvesFlags []int64
	// By is the actor recorded on the save. Session names the run that holds
	// the page's claim.
	By      string
	Session string
	// Why is the agent's one line on what it did, kept with the record.
	Why string
	// DryRun judges the change and writes nothing, not even the record of
	// the attempt, so an agent can test a change before it spends a try.
	DryRun bool
	// Role is the job of the agent that made the change: RoleFixer or
	// RoleResearch.
	Role string
}

// ChangeResult says what happened to a change.
type ChangeResult struct {
	ChangeID int64
	Kept     bool
	// Why says why a change was discarded, in words an agent can act on.
	Why string
	// Fails counts the failing checks on the page before and after. After
	// equals Before when the change was discarded.
	FailsBefore int
	FailsAfter  int
	// Stop is set when the agent should stop working this check on this page
	// and record the page as stuck: its tries at a page move are used.
	Stop bool
}

// errDryRun rolls back a change that would have been kept.
var errDryRun = errors.New("dry run")

// errDiscard rolls a change back. It is not a failure of the command.
type errDiscard struct{ why string }

func (e errDiscard) Error() string { return e.why }

func discardf(format string, args ...any) error {
	return errDiscard{why: fmt.Sprintf(format, args...)}
}

// ErrPageClaimed reports a page another run is working.
var ErrPageClaimed = errors.New("the page is claimed by another run")

// ApplyChange tries one change on a draft page and keeps it only if the
// page is no worse and the named check got better.
func (pg *PG) ApplyChange(ctx context.Context, c Change) (ChangeResult, error) {
	var res ChangeResult
	c.By, c.Check, c.CheckKey = strings.TrimSpace(c.By), strings.TrimSpace(c.Check), normKey(c.CheckKey)
	if c.By == "" {
		return res, errors.New("a change names who made it")
	}
	if c.Check == "" {
		return res, errors.New("a change names the failing check it fixes, or \"todo\"")
	}
	// A to-do an agent filed can be closed with no move when the page
	// already does what it asks (the reader's to-do on a statement that a
	// later check fix reworded). A person's to-do is never closed this way.
	closing := len(c.Moves) == 0 && c.Check == CheckTodo && len(c.Resolves) > 0 && len(c.ResolvesFlags) == 0
	if len(c.Moves) == 0 && !closing {
		return res, errors.New("a change has at least one move")
	}
	if closing && (c.Role != RoleResearch || strings.TrimSpace(c.Why) == "") {
		return res, errors.New("a to-do is closed with no move only by the research agent, and \"why\" says how the page already does it")
	}
	switch c.Role {
	case RoleResearch:
	case RoleFixer:
		// A new source is research (D12): the fixer works with the sources
		// the page has.
		for _, m := range c.Moves {
			if m.Kind == MoveClaim || m.Kind == MoveAdd {
				return res, fmt.Errorf("the fixer does not make a %s move; a new source goes to the research agent, so return what is missing to the run", m.Kind)
			}
		}
	default:
		return res, errors.New("a change comes from the fixer or the research agent")
	}
	removes := 0
	for _, m := range c.Moves {
		if m.Kind == MoveRemove {
			removes++
		}
	}
	if removes > 0 && c.Check != CheckTodo && !cutChecks[c.Check] {
		return res, fmt.Errorf("a statement is removed only to bring the page under a cap (%s) or to do a to-do; a statement that fails %s is fixed, or the page is recorded as stuck", cutCheckList(), c.Check)
	}
	if removes > 1 {
		return res, errors.New("a change removes one statement; the page is judged again before the next one goes")
	}
	if err := pg.pool.QueryRow(ctx, `SELECT nextval('page_change_seq')`).Scan(&res.ChangeID); err != nil {
		return res, err
	}

	err := pgx.BeginTxFunc(ctx, pg.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var status, claimedBy string
		var claimedAt, retryAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT pb.status, COALESCE(w.claimed_by, ''), w.claimed_at, w.retry_at
			FROM playbooks pb LEFT JOIN page_work w ON w.playbook_id = pb.id
			WHERE pb.id = $1 FOR UPDATE OF pb`, c.PlaybookID).Scan(&status, &claimedBy, &claimedAt, &retryAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "draft" {
			return fmt.Errorf("page %d is %s; the loop changes drafts only, open a revision first", c.PlaybookID, status)
		}
		live := claimedBy != "" && claimedAt != nil && time.Since(*claimedAt) < claimTTL
		if live && claimedBy != c.Session {
			return fmt.Errorf("%w: %s", ErrPageClaimed, claimedBy)
		}
		// A change comes only from the run that holds the page, so every
		// rule of a claim (the pilot, one run in a state) holds for it too.
		if !live || c.Session == "" {
			return fmt.Errorf("page %d is not claimed by this run; claim it first", c.PlaybookID)
		}

		before, err := pg.auditPage(ctx, tx, c.PlaybookID)
		if err != nil {
			return err
		}
		res.FailsBefore = countFails(before.Findings)
		res.FailsAfter = res.FailsBefore
		todos, err := openTodoKeys(ctx, tx, c.PlaybookID)
		if err != nil {
			return err
		}
		if c.Check == CheckTodo {
			if len(c.Resolves) == 0 && len(c.ResolvesFlags) == 0 {
				return discardf("a to-do change names the to-dos it does")
			}
		} else if countCheck(before.Findings, c.Check, c.CheckKey) == 0 {
			return discardf("check %s does not fail here%s; read the page's failing checks again", c.Check, onKey(c.CheckKey))
		} else if !slices.ContainsFunc(before.Findings, func(f AuditFinding) bool {
			return f.Code == c.Check && (c.CheckKey == "" || f.Key == c.CheckKey) && counted(f)
		}) {
			// A hint is for a person to read. In the pilots the fixer cut a
			// quote down to clear one, and broke what the quote backed.
			return discardf("check %s is a hint here%s, not a failing check; a hint is left for a person", c.Check, onKey(c.CheckKey))
		}

		// A page move gets two tries per check and per job (D4): the research
		// agent's tries are its own, so a cut the fixer could not make is
		// still open to it.
		triesUsed := func(check string) (int, error) {
			var used int
			err := tx.QueryRow(ctx, `
				SELECT count(DISTINCT change_id) FROM page_steps
				WHERE playbook_id = $1 AND check_code = $2 AND NOT kept AND role = $5
				  AND kind = ANY($3) AND created_at > COALESCE($4, '-infinity'::timestamptz)`,
				c.PlaybookID, check, []string{MoveAdd, MoveRemove, MoveMerge, MoveOrder}, retryAt, c.Role).Scan(&used)
			return used, err
		}

		// Cuts come before polish (D4): while the page is over its size, a
		// statement fix for another check is not tried, since the statement
		// may be the one that goes. Once the tries at a cut are used the
		// rule yields, so one cap that cannot be met does not hold every
		// other fix on the page.
		if c.Check != CheckTodo && !sizeChecks[c.Check] && slices.ContainsFunc(c.Moves, Move.statementFix) {
			for code := range sizeChecks {
				if countCheck(before.Findings, code, "") == 0 {
					continue
				}
				used, err := triesUsed(code)
				if err != nil {
					return err
				}
				if used < pageMoveTries {
					return discardf("the page fails %s; cut or merge to size before fixing a statement", code)
				}
			}
		}

		hasPageMove := slices.ContainsFunc(c.Moves, Move.pageMove)
		if hasPageMove {
			used, err := triesUsed(c.Check)
			if err != nil {
				return err
			}
			if used >= pageMoveTries {
				res.Stop = true
				return discardf("%d page moves for %s were already discarded on this page; stop working this check", used, c.Check)
			}
		}

		params, current, err := pageParamsTx(ctx, tx, c.PlaybookID, c.By, false)
		if err != nil {
			return err
		}
		unlocked := unlockedKeys(before, todos)
		var tips, untips []AdviceRef
		var gone []string
		var rewrites []rewrite
		for n, m := range c.Moves {
			m.Key, m.MergeKey, m.After = normKey(m.Key), normKey(m.MergeKey), normKey(m.After)
			at := func(k string) int {
				return slices.IndexFunc(current, func(s IngestStatementParams) bool { return s.Key == k })
			}
			i := at(m.Key)
			switch m.Kind {
			case MoveWords, MoveQuote, MoveLabel, MoveClaim:
				if i < 0 {
					return discardf("move %d: statement %s is not on the page", n+1, m.Key)
				}
				if !unlocked[m.Key] {
					return discardf("move %d: statement %s passes every check and has no to-do, so it is locked", n+1, m.Key)
				}
				if m.Kind == MoveClaim && collapseWS(m.Statement.BodyMD) != collapseWS(current[i].BodyMD) {
					why, err := rewriteRefused(ctx, tx, c, m, current[i])
					if err != nil {
						return err
					}
					if why != "" {
						return discardf("move %d: %s", n+1, why)
					}
					rewrites = append(rewrites, rewrite{key: m.Key, before: current[i].BodyMD})
				}
				// A warning or a tip written into a statement is fixed by
				// taking out that sentence and nothing else. In the pilot
				// the fixer cleared the check by cutting the fact the
				// warning was about.
				// Taking the source out of a statement's words changes how
				// it is said, not what it says: no number comes in that the
				// statement did not have.
				if m.Kind == MoveWords && c.Check == "source-in-text" {
					had := map[string]bool{}
					for _, num := range bodyNumber.FindAllString(current[i].BodyMD, -1) {
						had[num] = true
					}
					for _, num := range bodyNumber.FindAllString(m.Statement.BodyMD, -1) {
						if !had[num] {
							return discardf("move %d: source-in-text is fixed by saying the same rule without naming the source; the number %s is not in the statement now", n+1, num)
						}
					}
				}
				// A shared statement takes the topic's words exactly.
				if m.Kind == MoveWords && c.Check == "shared-wording" {
					if want := SharedWording(current[i].BodyMD); collapseWS(m.Statement.BodyMD) != want {
						return discardf("move %d: shared-wording is fixed by these words exactly: %q", n+1, want)
					}
				}
				if m.Kind == MoveWords && repeatChecks[c.Check] {
					want := voice.StripRepeated(params.Language, current[i].BodyMD)
					if collapseWS(m.Statement.BodyMD) != collapseWS(want) {
						return discardf("move %d: %s is fixed by taking out only the sentence the registry entry says, and attaching the entry in the same change if the page does not carry it. The statement then reads: %q", n+1, c.Check, want)
					}
				}
				next, err := statementMove(m, current[i])
				if err != nil {
					return discardf("move %d: %s", n+1, err)
				}
				next.Key, next.Language = m.Key, params.Language
				tail := slices.Clone(current[i+1:])
				current = append(current[:i], next)
				if len(m.Followers) > 0 {
					if m.Kind != MoveClaim {
						return discardf("move %d: only a claim or a merge may split into followers", n+1)
					}
					stage, err := stageOfKeyTx(ctx, tx, c.PlaybookID, m.Key)
					if err != nil {
						return err
					}
					current = append(current, followersOf(m.Followers, params.Language, stage)...)
				}
				current = append(current, tail...)
			case MoveAdd:
				if strings.TrimSpace(m.Statement.BodyMD) == "" || len(m.Statement.Sources) == 0 {
					return discardf("move %d: a new statement needs a body and a citation", n+1)
				}
				st := m.Statement
				st.Key, st.Language = "", params.Language
				pos := len(current)
				if m.After != "" {
					j := at(m.After)
					if j < 0 {
						return discardf("move %d: statement %s is not on the page", n+1, m.After)
					}
					pos = j + 1
				}
				current = slices.Insert(current, pos, st)
			case MoveRemove:
				if i < 0 {
					return discardf("move %d: statement %s is not on the page", n+1, m.Key)
				}
				if len(current) < 2 {
					return discardf("move %d: a page keeps at least one statement", n+1)
				}
				gone = append(gone, m.Key)
				current = slices.Delete(current, i, i+1)
			case MoveMerge:
				j := at(m.MergeKey)
				if i < 0 || j < 0 || i == j {
					return discardf("move %d: a merge names two statements on the page", n+1)
				}
				if why := mergeDrops(m, current[i], current[j]); why != "" {
					return discardf("move %d: %s", n+1, why)
				}
				stage, err := stageOfKeyTx(ctx, tx, c.PlaybookID, m.Key)
				if err != nil {
					return err
				}
				st := m.Statement
				st.Key, st.Language = m.Key, params.Language
				merged := append([]IngestStatementParams{st}, followersOf(m.Followers, params.Language, stage)...)
				next := make([]IngestStatementParams, 0, len(current)+len(m.Followers))
				for k, s := range current {
					switch k {
					case i:
						next = append(next, merged...)
					case j:
					default:
						next = append(next, s)
					}
				}
				gone = append(gone, m.MergeKey)
				current = next
			case MoveOrder:
				if len(m.Order) != len(current) {
					return discardf("move %d: the order lists %d keys and the page has %d statements", n+1, len(m.Order), len(current))
				}
				next := make([]IngestStatementParams, 0, len(current))
				used := map[string]bool{}
				for _, k := range m.Order {
					k = normKey(k)
					j := at(k)
					if j < 0 || used[k] {
						return discardf("move %d: %s is not on the page, or is listed twice", n+1, k)
					}
					used[k] = true
					next = append(next, current[j])
				}
				current = next
			case MoveTip:
				tips = append(tips, AdviceRef{PlaybookID: c.PlaybookID, Slug: strings.TrimSpace(m.Advice), StatementKey: m.Key})
			case MoveUntip:
				untips = append(untips, AdviceRef{PlaybookID: c.PlaybookID, Slug: strings.TrimSpace(m.Advice), StatementKey: m.Key})
			default:
				return fmt.Errorf("move %d: %q is not a kind of move", n+1, m.Kind)
			}
		}

		// Tips that leave go before the save and tips that arrive go after
		// it, so a tip can move off a statement that is being removed and
		// onto one that is being added.
		if len(untips) > 0 {
			if err := removePageAdviceTx(ctx, tx, untips); err != nil {
				return discardErr(err)
			}
		}
		if closing {
			var byPerson []string
			rows, err := tx.Query(ctx, `SELECT proposed_by FROM statement_proposals WHERE id = ANY($1)`, c.Resolves)
			if err != nil {
				return err
			}
			for rows.Next() {
				var by string
				if err := rows.Scan(&by); err != nil {
					rows.Close()
					return err
				}
				if isReviewer(by) {
					byPerson = append(byPerson, by)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(byPerson) > 0 {
				return discardf("a to-do filed by a person (%s) is done by a change or closed by a person, not closed by the loop", strings.Join(byPerson, ", "))
			}
		} else {
			params.Statements = current
			if err := authorUpdatePlaybookTx(ctx, tx, params); err != nil {
				return discardErr(err)
			}
		}
		if len(tips) > 0 {
			if err := setPageAdviceTx(ctx, tx, tips, c.By); err != nil {
				return discardErr(err)
			}
		}
		note := "Done by the page loop"
		if w := strings.TrimSpace(c.Why); w != "" {
			note += ": " + w
		}
		if len(gone) > 0 {
			if _, err := tx.Exec(ctx, `
				UPDATE statement_proposals
				   SET status = 'superseded', decided_by = $2, decided_at = NOW(), snoozed_until = NULL,
				       decision_note = 'The statement left the page in a page loop change'
				 WHERE statement_key = ANY($1::uuid[]) AND status IN ('pending', 'snoozed')`, gone, c.By); err != nil {
				return err
			}
		}
		if len(c.Resolves) > 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE statement_proposals sp
				   SET status = 'superseded', decided_by = $2, decided_at = NOW(), snoozed_until = NULL, decision_note = $3
				 WHERE sp.id = ANY($1) AND sp.reason = $4 AND sp.status IN ('pending', 'snoozed')
				   AND EXISTS (SELECT 1 FROM playbook_statements ps JOIN statements s ON s.id = ps.statement_id
				               WHERE ps.playbook_id = $5 AND s.key = sp.statement_key)`,
				c.Resolves, c.By, note, ReasonReviewerFlag, c.PlaybookID)
			if err != nil {
				return err
			}
			if int(tag.RowsAffected()) != len(c.Resolves) {
				return discardf("the change names %d to-dos and %d are open on this page's statements", len(c.Resolves), tag.RowsAffected())
			}
		}
		if len(c.ResolvesFlags) > 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE page_flags SET status = 'closed', closed_by = $2, closed_at = NOW(), close_note = $3
				WHERE id = ANY($1) AND playbook_id = $4 AND status = 'open' AND kind = $5`,
				c.ResolvesFlags, c.By, note, c.PlaybookID, PageFlagTodo)
			if err != nil {
				return err
			}
			if int(tag.RowsAffected()) != len(c.ResolvesFlags) {
				return discardf("the change names %d page to-dos and %d are open on this page", len(c.ResolvesFlags), tag.RowsAffected())
			}
		}

		// A rewrite leaves a note on its statement: what it said before and
		// why it changed. The page screen shows it under the statement.
		for _, rw := range rewrites {
			if _, err := tx.Exec(ctx, `
				INSERT INTO statement_notes (statement_key, body, filed_by) VALUES ($1::uuid, $2, $3)`,
				rw.key, fmt.Sprintf("Rewritten to the law's words. Before: \"%s\" Why: %s", collapseWS(rw.before), strings.TrimSpace(c.Why)), c.By); err != nil {
				return fmt.Errorf("note the rewrite: %w", err)
			}
		}

		after, err := pg.auditPage(ctx, tx, c.PlaybookID)
		if err != nil {
			return err
		}
		if added := addedFindings(before.Findings, after.Findings); len(added) > 0 {
			return discardf("it would add %d failing check(s): %s", len(added), findingList(added))
		}
		fails := countFails(after.Findings)
		better := fails < res.FailsBefore
		// A statement leaves only to meet a cap, so a removal is judged on
		// that cap alone. Removing a statement also removes the failures
		// on it; that is not a reason to keep the cut.
		removing := slices.ContainsFunc(c.Moves, func(m Move) bool { return m.Kind == MoveRemove })
		if removing && cutChecks[c.Check] {
			better = false
		}
		if c.Check == CheckTodo {
			better = true
		} else if countCheck(after.Findings, c.Check, c.CheckKey) < countCheck(before.Findings, c.Check, c.CheckKey) {
			better = true
		} else if cutChecks[c.Check] && capMeasure(after.Findings, c.Check) < capMeasure(before.Findings, c.Check) {
			// A page over a cap by two comes down one statement at a time:
			// it is progress while the cap still fails, as long as the cut
			// brings down what that cap counts. A cut that only makes the
			// page smaller is not (a must-answer statement removed under
			// the extras cap, in the pilot).
			better = true
		}
		if !better {
			return discardf("check %s still fails%s and nothing else improved", c.Check, onKey(c.CheckKey))
		}
		res.FailsAfter = fails
		if c.DryRun {
			return errDryRun
		}

		if err := recordSteps(ctx, tx, res.ChangeID, c, true, c.Why); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO page_work (playbook_id, claimed_by, claimed_at) VALUES ($1, $2, NOW())
			ON CONFLICT (playbook_id) DO UPDATE
			   SET claimed_by = EXCLUDED.claimed_by, claimed_at = NOW(), stuck_reason = '', stuck_at = NULL`,
			c.PlaybookID, c.Session)
		return err
	})

	if errors.Is(err, errDryRun) {
		res.Kept = true
		return res, nil
	}
	var d errDiscard
	if errors.As(err, &d) {
		res.Why = d.why
		if c.DryRun {
			return res, nil
		}
		if rerr := recordSteps(ctx, pg.pool, res.ChangeID, c, false, d.why); rerr != nil {
			return res, rerr
		}
		return res, nil
	}
	if err != nil {
		return res, err
	}
	res.Kept = true
	return res, nil
}

// discardErr turns a refusal by the save or the advice rules into a
// discard: the change was not allowed, which is an answer, not a failure.
func discardErr(err error) error {
	var np *NotPublishableError
	if errors.Is(err, ErrAdviceRef) || errors.As(err, &np) {
		return errDiscard{why: err.Error()}
	}
	// A save that breaks a rule of the page (an unknown concept, a stage the
	// topic does not have) is the agent's to fix, so it is told and the
	// attempt is recorded.
	return errDiscard{why: "the save refused it: " + err.Error()}
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func recordSteps(ctx context.Context, q execer, changeID int64, c Change, kept bool, why string) error {
	if len(c.Moves) == 0 {
		// A to-do closed with no move still leaves its record.
		_, err := q.Exec(ctx, `
			INSERT INTO page_steps (change_id, playbook_id, kind, check_code, kept, why, made_by, role)
			VALUES ($1, $2, 'close', $3, $4, $5, $6, $7)`,
			changeID, c.PlaybookID, c.Check, kept, strings.TrimSpace(why), c.By, c.Role)
		return err
	}
	for _, m := range c.Moves {
		var key any
		if k := normKey(m.Key); k != "" {
			key = k
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO page_steps (change_id, playbook_id, statement_key, kind, check_code, kept, why, made_by, role)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			changeID, c.PlaybookID, key, m.Kind, c.Check, kept, strings.TrimSpace(why), c.By, c.Role); err != nil {
			return fmt.Errorf("record the change: %w", err)
		}
	}
	return nil
}

// statementMove returns cur as a statement move leaves it, holding the move
// to what its kind may touch (D4): a wording fix cannot change a citation or
// a tag, a quote fix cannot change the sentence or bring a new source, a
// label fix changes nothing a reader sees.
func statementMove(m Move, cur IngestStatementParams) (IngestStatementParams, error) {
	next := cur
	next.ReviewerNote = ""
	switch m.Kind {
	case MoveWords:
		body := strings.TrimSpace(m.Statement.BodyMD)
		if body == "" || collapseWS(body) == collapseWS(cur.BodyMD) {
			return next, errors.New("a wording fix carries new words")
		}
		next.BodyMD = body
	case MoveQuote:
		if len(m.Statement.Sources) == 0 {
			return next, errors.New("a quote fix carries the citations")
		}
		if !sameSourceSet(cur.Sources, m.Statement.Sources) {
			return next, errors.New("a quote fix keeps the same sources; a new source is a claim move")
		}
		if sameCitations(cur.Sources, m.Statement.Sources) {
			return next, errors.New("a quote fix changes a quote or a locator")
		}
		// A quote cut down to pass a check must still back the sentence
		// (both pilots: a quote narrowed to its day count lost the words
		// behind the rest of the sentence, and only the reader saw it).
		if lost := QuoteWordsLost(cur.BodyMD, cur.Sources, m.Statement.Sources); len(lost) > 0 {
			return next, fmt.Errorf("the new quotes drop words the sentence uses (%s): keep the part of the quote that backs them. To leave out a clause in the middle of a quote, cite the source twice with one piece each", strings.Join(lost, ", "))
		}
		next.Sources = m.Statement.Sources
	case MoveLabel:
		if m.Statement.ConceptSlug == cur.ConceptSlug && m.Statement.TopicRefSlug == cur.TopicRefSlug && m.Statement.Stage == "" {
			return next, errors.New("a label fix changes the question or the section")
		}
		next.ConceptSlug, next.TopicRefSlug = m.Statement.ConceptSlug, m.Statement.TopicRefSlug
		next.Stage = m.Statement.Stage
	case MoveClaim:
		if strings.TrimSpace(m.Statement.BodyMD) == "" || len(m.Statement.Sources) == 0 {
			return next, errors.New("a claim move carries a body and a citation")
		}
		// New words in a claim move are a rewrite. ApplyChange holds a
		// rewrite to its guardrails before this runs (rewriteRefused).
		next = m.Statement
	}
	return next, nil
}

// rewrite is a statement whose words a claim move changed.
type rewrite struct{ key, before string }

var (
	bodyNumber  = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)
	numberWords = map[string]string{
		"1": "one", "2": "two", "3": "three", "4": "four", "5": "five", "6": "six", "7": "seven", "8": "eight", "9": "nine",
		"10": "ten", "11": "eleven", "12": "twelve", "13": "thirteen", "14": "fourteen", "15": "fifteen", "16": "sixteen",
		"17": "seventeen", "18": "eighteen", "19": "nineteen", "20": "twenty", "21": "twenty-one", "24": "twenty-four",
		"30": "thirty", "45": "forty-five", "48": "forty-eight", "60": "sixty", "72": "seventy-two", "90": "ninety",
		"100": "one hundred", "120": "one hundred twenty", "180": "one hundred eighty",
	}
)

// rewriteRefused holds a claim move that changes a statement's words to its
// guardrails (D12). The first pilot showed an agent bending a claim to fit
// a weak source, so a rewrite is allowed only toward the law itself: the
// new source is a statute or a regulation, the statement answers the same
// question, it is the only move of the change, every number in the new
// words is in a stored quote, and the agent says why. It returns why the
// rewrite is refused, or "".
func rewriteRefused(ctx context.Context, tx pgx.Tx, c Change, m Move, cur IngestStatementParams) (string, error) {
	const lead = "a claim move that changes the words is a rewrite, and "
	if len(c.Moves) != 1 {
		return lead + "a rewrite is the only move of its change", nil
	}
	if strings.TrimSpace(c.Why) == "" {
		return lead + "a rewrite says in \"why\" what the statement said and what the law says", nil
	}
	if len(m.Followers) > 0 {
		return lead + "a rewrite does not split the statement", nil
	}
	if m.Statement.ConceptSlug != cur.ConceptSlug || m.Statement.TopicRefSlug != cur.TopicRefSlug ||
		(m.Statement.Stage != "" && cur.Stage != "" && m.Statement.Stage != cur.Stage) {
		return lead + "a rewrite keeps the statement's question and section", nil
	}
	var ids []int64
	for _, src := range m.Statement.Sources {
		ids = append(ids, src.SourceID)
	}
	law := map[int64]bool{}
	rows, err := tx.Query(ctx, `SELECT id FROM sources WHERE id = ANY($1) AND kind IN ('statute', 'regulation')`, ids)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return "", err
		}
		law[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	var quotes strings.Builder
	hasLaw := false
	for _, src := range m.Statement.Sources {
		if law[src.SourceID] && strings.TrimSpace(src.Quote) != "" {
			hasLaw = true
		}
		quotes.WriteString(strings.ToLower(src.Quote))
		quotes.WriteString("\n")
	}
	if !hasLaw {
		return lead + "the words change only to say what a statute or a regulation says: cite the section and quote it. Guidance, a booklet or a court opinion does not allow a rewrite; leave the statement and say so when the page is recorded as stuck", nil
	}
	q := strings.ReplaceAll(quotes.String(), ",", "")
	for _, num := range bodyNumber.FindAllString(m.Statement.BodyMD, -1) {
		num = strings.TrimSuffix(strings.ReplaceAll(num, ",", ""), ".")
		if regexp.MustCompile(`(^|[^\d.])` + regexp.QuoteMeta(num) + `([^\d]|$)`).MatchString(q) {
			continue
		}
		if w, ok := numberWords[num]; ok && strings.Contains(q, w) {
			continue
		}
		return lead + fmt.Sprintf("the number %s in the new words is in none of the stored quotes", num), nil
	}
	return "", nil
}

var (
	wordRe     = regexp.MustCompile(`[a-z]+`)
	plainWords = map[string]bool{
		"that": true, "this": true, "with": true, "your": true, "from": true, "have": true, "will": true, "they": true,
		"them": true, "their": true, "does": true, "than": true, "only": true, "what": true, "when": true, "which": true,
		"after": true, "before": true, "must": true, "shall": true, "been": true, "were": true, "also": true, "into": true,
		"other": true, "such": true, "more": true, "some": true, "each": true, "about": true, "under": true, "there": true,
	}
)

// sentenceWords is the content words of a text, crudely stemmed: lower
// case, four letters or more, a plural or verb ending dropped.
func sentenceWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(text), -1) {
		if len(w) < 4 || plainWords[w] {
			continue
		}
		for _, end := range []string{"ing", "ed", "es", "s"} {
			if len(w)-len(end) >= 4 && strings.HasSuffix(w, end) {
				w = strings.TrimSuffix(w, end)
				break
			}
		}
		out[w] = true
	}
	return out
}

// QuoteWordsLost returns the words a statement shares with its old quotes
// that none of its new quotes has. It is a word-level floor under the
// reader, not a judgement of meaning: the reader still decides whether the
// quote backs the sentence.
func QuoteWordsLost(body string, before, after []IngestCitationParams) []string {
	quoted := func(cs []IngestCitationParams) map[string]bool {
		var all strings.Builder
		for _, c := range cs {
			all.WriteString(c.Quote)
			all.WriteString(" ")
		}
		return sentenceWords(all.String())
	}
	had, has := quoted(before), quoted(after)
	var lost []string
	for w := range sentenceWords(body) {
		if had[w] && !has[w] {
			lost = append(lost, w)
		}
	}
	slices.Sort(lost)
	return lost
}

func followersOf(fs []IngestStatementParams, lang, stage string) []IngestStatementParams {
	out := make([]IngestStatementParams, 0, len(fs))
	for _, f := range fs {
		f.Key, f.Language = "", lang
		if f.Stage == "" {
			f.Stage = stage
		}
		out = append(out, f)
	}
	return out
}

type citeID struct {
	src            int64
	locator, quote string
}

func citeSet(cs []IngestCitationParams) map[citeID]int {
	out := map[citeID]int{}
	for _, c := range cs {
		out[citeID{c.SourceID, strings.TrimSpace(c.Locator), strings.TrimSpace(c.Quote)}]++
	}
	return out
}

func sameCitations(a, b []IngestCitationParams) bool {
	x, y := citeSet(a), citeSet(b)
	if len(x) != len(y) {
		return false
	}
	for k, n := range x {
		if y[k] != n {
			return false
		}
	}
	return true
}

func sameSourceSet(a, b []IngestCitationParams) bool {
	ids := func(cs []IngestCitationParams) []int64 {
		var out []int64
		for _, c := range cs {
			out = append(out, c.SourceID)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return slices.Equal(ids(a), ids(b))
}

// mergeDrops says which citation a merge would lose, or "" when the merged
// statement and its followers keep every citation of both statements.
func mergeDrops(m Move, a, b IngestStatementParams) string {
	if strings.TrimSpace(m.Statement.BodyMD) == "" {
		return "a merge carries the merged statement"
	}
	type cite struct {
		src   int64
		quote string
	}
	have := map[cite]bool{}
	for _, s := range append([]IngestStatementParams{m.Statement}, m.Followers...) {
		for _, c := range s.Sources {
			have[cite{c.SourceID, strings.TrimSpace(c.Quote)}] = true
		}
	}
	for _, s := range []IngestStatementParams{a, b} {
		for _, c := range s.Sources {
			if !have[cite{c.SourceID, strings.TrimSpace(c.Quote)}] {
				return fmt.Sprintf("the merge drops a citation of statement %s; the merged statement keeps every citation of both", s.Key)
			}
		}
	}
	return ""
}

// unreviewedCode is the gate's finding for a statement no reader has
// stamped. Every change the loop makes leaves its statement unstamped until
// the reader pass, so it never counts for or against a change, and it does
// not unlock a statement: the fix for it is a read, not an edit.
const unreviewedCode = "unreviewed-statement"

func counted(f AuditFinding) bool {
	return !f.Hint && f.Code != unreviewedCode && f.Code != toConfirmCode
}

func countFails(fs []AuditFinding) int {
	n := 0
	for _, f := range fs {
		if counted(f) {
			n++
		}
	}
	return n
}

func countCheck(fs []AuditFinding, code, key string) int {
	n := 0
	for _, f := range fs {
		if f.Code == code && (key == "" || f.Key == key) {
			n++
		}
	}
	return n
}

// addedFindings returns the failing checks in after that before did not
// have. A check on a statement is told apart by its code and the
// statement's key. A page check is told apart by its code alone, so "two
// statements over the cap" turning into "one over" is not a new failure.
func addedFindings(before, after []AuditFinding) []AuditFinding {
	id := func(f AuditFinding) string { return f.Code + "|" + f.Key }
	had := map[string]int{}
	for _, f := range before {
		if counted(f) {
			had[id(f)]++
		}
	}
	var out []AuditFinding
	for _, f := range after {
		// An open to-do is one finding that names every statement with
		// one, keyed by the first. Closing the first re-keys it; that is
		// not a new failure, and no change can add a to-do.
		if !counted(f) || todoFindings[f.Code] {
			continue
		}
		if had[id(f)] > 0 {
			had[id(f)]--
			continue
		}
		out = append(out, f)
	}
	return out
}

var firstNumber = regexp.MustCompile(`\d+`)

// capMeasure is what a size check counted: the first number in its
// finding ("the page has 5 statements beyond ..."), or 0 when the check
// does not fail.
func capMeasure(fs []AuditFinding, code string) int {
	for _, f := range fs {
		if f.Code == code {
			n, _ := strconv.Atoi(firstNumber.FindString(f.Detail))
			return n
		}
	}
	return 0
}

func findingList(fs []AuditFinding) string {
	parts := make([]string, 0, len(fs))
	for _, f := range fs {
		parts = append(parts, f.Code+" ("+f.Detail+")")
	}
	return strings.Join(parts, "; ")
}

// unlockedKeys is the statements a statement move may change (D3): those a
// check fails on, and those a person left a to-do on. A gate finding can
// name several statements in one sentence; each is unlocked.
func unlockedKeys(pa pageAudit, todos map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range todos {
		out[k] = true
	}
	for _, f := range pa.Findings {
		if f.Code == unreviewedCode || f.Code == toConfirmCode {
			continue
		}
		if f.Key != "" {
			out[f.Key] = true
		}
		if f.Group != AuditFinished {
			continue
		}
		for _, ref := range stmtRefs.FindAllString(f.Detail, -1) {
			for _, num := range strings.FieldsFunc(ref, func(r rune) bool { return r < '0' || r > '9' }) {
				if n, err := strconv.Atoi(num); err == nil && n >= 1 && n <= len(pa.Input.Statements) {
					out[pa.Input.Statements[n-1].Key] = true
				}
			}
		}
	}
	return out
}

// openTodoKeys is the statements on a page with an open to-do.
func openTodoKeys(ctx context.Context, q rowQuerier, playbookID int64) (map[string]bool, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT s.key::text
		FROM playbook_statements ps
		JOIN statements s ON s.id = ps.statement_id
		JOIN statement_proposals sp ON sp.statement_key = s.key AND sp.status = 'pending' AND sp.reason = $2
		WHERE ps.playbook_id = $1`, playbookID, ReasonReviewerFlag)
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

func cutCheckList() string {
	codes := make([]string, 0, len(cutChecks))
	for c := range cutChecks {
		codes = append(codes, c)
	}
	slices.Sort(codes)
	return strings.Join(codes, ", ")
}

func normKey(k string) string { return strings.ToLower(strings.TrimSpace(k)) }

func onKey(k string) string {
	if k == "" {
		return ""
	}
	return " on statement " + k
}
