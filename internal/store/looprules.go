package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazanindev/defensiverenting/internal/voice"
)

// The rules of the page loop's gate (ADR-037 D12), one named piece each.
//
// An agent hands in a change and gets one answer. Inside, the gate runs in
// stages, and each rule belongs to one of them:
//
//	who    who is asking, before anything is read
//	form   is the change well formed, with the page read and nothing written
//	fix    what fix the check it names accepts
//	judge  with the change applied, did the page get better
//
// Two more stages are outside the gate: taking a page for a run, and the
// reader's stamp. Their rules are listed here too, so the list of what the
// loop holds is in one place and the authoring app prints it from here.
//
// A rule is a name, one sentence a person can read, and the code that
// holds it. To add a rule, add an entry; the gate itself does not change.

// The stages, in the order the loop runs them.
const (
	StageRun   = "run"
	StageWho   = "who"
	StageForm  = "form"
	StageFix   = "fix"
	StageJudge = "judge"
	StageRead  = "read"
)

// LoopStage names a stage for a person.
type LoopStage struct {
	Key   string
	Title string
	Asks  string
}

// LoopStages is the stages in order.
var LoopStages = []LoopStage{
	{StageRun, "Taking a page", "May this run work this page?"},
	{StageWho, "Who is asking", "May this agent make this kind of change?"},
	{StageForm, "Is it well formed", "Does the change aim at a real problem, in the right order?"},
	{StageFix, "The fix each check accepts", "Is this the fix the named problem allows?"},
	{StageJudge, "Did the page get better", "With the change applied, is the page better and nothing worse?"},
	{StageRead, "The reader", "May this statement be stamped?"},
}

// LoopRule is one rule: where it runs and what it says.
type LoopRule struct {
	Stage string
	Name  string
	Says  string
}

// gate is one change on its way through: what the rules read.
type gate struct {
	ctx     context.Context
	tx      pgx.Tx
	c       Change
	closing bool // a to-do closed with no move

	status    string
	claimedBy string
	claimedAt *time.Time
	retryAt   *time.Time

	before   pageAudit
	todos    map[string]bool
	unlocked map[string]bool
	lang     string

	// stop is set when the agent should stop working this check.
	stop bool
	// rewrites are statements whose words a claim move changed.
	rewrites []rewrite
}

// triesUsed counts this job's discarded page moves for a check since the
// last retry a person asked for.
func (g *gate) triesUsed(check string) (int, error) {
	// Every to-do shares the check "todo". A try discarded for an older
	// to-do is not a try at the ones this change does: count from when the
	// newest of them was filed.
	var todoSince *time.Time
	if check == CheckTodo && len(g.c.Resolves)+len(g.c.ResolvesFlags) > 0 {
		if err := g.tx.QueryRow(g.ctx, `
			SELECT max(at) FROM (
				SELECT created_at AS at FROM statement_proposals WHERE id = ANY($1)
				UNION ALL
				SELECT created_at FROM page_flags WHERE id = ANY($2)) t`,
			g.c.Resolves, g.c.ResolvesFlags).Scan(&todoSince); err != nil {
			return 0, err
		}
	}
	var used int
	err := g.tx.QueryRow(g.ctx, `
		SELECT count(DISTINCT change_id) FROM page_steps
		WHERE playbook_id = $1 AND check_code = $2 AND NOT kept AND role = $5
		  AND kind = ANY($3) AND created_at > COALESCE($4, '-infinity'::timestamptz)
		  AND created_at > COALESCE($6, '-infinity'::timestamptz)`,
		g.c.PlaybookID, check, []string{MoveAdd, MoveRemove, MoveMerge, MoveOrder}, g.retryAt, g.c.Role, todoSince).Scan(&used)
	return used, err
}

func removals(c Change) int {
	n := 0
	for _, m := range c.Moves {
		if m.Kind == MoveRemove {
			n++
		}
	}
	return n
}

// ── who is asking ───────────────────────────────────────────────────────

// whoRule refuses a change before anything is read. Its error goes back to
// the agent as a refusal of the command, not as a discarded try.
type whoRule struct {
	LoopRule
	check func(c Change, closing bool) error
}

var whoRules = []whoRule{
	{LoopRule{StageWho, "A change says what it is", "It names who made it, the one failing check it fixes, and at least one move."},
		func(c Change, closing bool) error {
			switch {
			case c.By == "":
				return errors.New("a change names who made it")
			case c.Check == "":
				return errors.New("a change names the failing check it fixes, or \"todo\"")
			case len(c.Moves) == 0 && !closing:
				return errors.New("a change has at least one move")
			}
			return nil
		}},
	{LoopRule{StageWho, "An agent's own to-do", "A to-do an agent filed may be closed with no move when the page already does it. Only the research agent may, with a reason. A person's to-do is never closed this way."},
		func(c Change, closing bool) error {
			if closing && (c.Role != RoleResearch || strings.TrimSpace(c.Why) == "") {
				return errors.New("a to-do is closed with no move only by the research agent, and \"why\" says how the page already does it")
			}
			return nil
		}},
	{LoopRule{StageWho, "Each agent has one job", "A change comes from the fixer or the research agent. The fixer works with the sources the page has: a new source or a new statement is research."},
		func(c Change, _ bool) error {
			switch c.Role {
			case RoleResearch:
			case RoleFixer:
				for _, m := range c.Moves {
					if m.Kind == MoveClaim || m.Kind == MoveAdd {
						return fmt.Errorf("the fixer does not make a %s move; a new source goes to the research agent, so return what is missing to the run", m.Kind)
					}
				}
			default:
				return errors.New("a change comes from the fixer or the research agent")
			}
			return nil
		}},
	{LoopRule{StageWho, "A statement leaves only to meet a cap", "A removal names a size check, or does a to-do. A statement that fails a check is fixed, never removed to clear it. One exception: a statement that answers another topic's question fails off-subject, and removing it is the fix."},
		func(c Change, _ bool) error {
			if c.Check == OffSubject {
				// A statement on another topic's question leaves the page
				// (decided 2026-12-21). The removal names the statement the
				// check sits on and takes out no other.
				for _, m := range c.Moves {
					if m.Kind == MoveRemove && normKey(m.Key) != c.CheckKey {
						return errors.New("an off-subject removal takes out the statement the check names, and no other")
					}
				}
				return nil
			}
			if removals(c) > 0 && c.Check != CheckTodo && !cutChecks[c.Check] {
				return fmt.Errorf("a statement is removed only to bring the page under a cap (%s) or to do a to-do; a statement that fails %s is fixed, or the page is recorded as stuck", cutCheckList(), c.Check)
			}
			return nil
		}},
	{LoopRule{StageWho, "One removal at a time", "A change removes one statement. The page is judged again before the next one goes."},
		func(c Change, _ bool) error {
			if removals(c) > 1 {
				return errors.New("a change removes one statement; the page is judged again before the next one goes")
			}
			return nil
		}},
}

// ── is it well formed ───────────────────────────────────────────────────

// formRule looks at the change against the page as it is, before anything
// is written. It returns a discard (the try is recorded) or a plain error
// (the command refuses).
type formRule struct {
	LoopRule
	check func(g *gate) error
}

var formRules = []formRule{
	{LoopRule{StageForm, "Drafts only", "The loop changes a draft. A live page gets a revision first."},
		func(g *gate) error {
			if g.status != "draft" {
				return fmt.Errorf("page %d is %s; the loop changes drafts only, open a revision first", g.c.PlaybookID, g.status)
			}
			return nil
		}},
	{LoopRule{StageForm, "The run that holds the page", "A change comes only from the run that claimed the page, so every rule of taking a page holds for it too."},
		func(g *gate) error {
			live := g.claimedBy != "" && g.claimedAt != nil && time.Since(*g.claimedAt) < claimTTL
			if live && g.claimedBy != g.c.Session {
				return fmt.Errorf("%w: %s", ErrPageClaimed, g.claimedBy)
			}
			if !live || g.c.Session == "" {
				return fmt.Errorf("page %d is not claimed by this run; claim it first", g.c.PlaybookID)
			}
			return nil
		}},
	{LoopRule{StageForm, "A real problem", "The check a change names must fail on the page, on the statement it names. A to-do change names the to-dos it does."},
		func(g *gate) error {
			c := g.c
			if c.Check == CheckTodo {
				if len(c.Resolves) == 0 && len(c.ResolvesFlags) == 0 {
					return discardf("a to-do change names the to-dos it does")
				}
				return nil
			}
			if countCheck(g.before.Findings, c.Check, c.CheckKey) == 0 {
				return discardf("check %s does not fail here%s; read the page's failing checks again", c.Check, onKey(c.CheckKey))
			}
			return nil
		}},
	{LoopRule{StageForm, "A hint is left for a person", "A check that is only a hint on the page is not the agent's to fix."},
		func(g *gate) error {
			c := g.c
			if c.Check == CheckTodo {
				return nil
			}
			if !slices.ContainsFunc(g.before.Findings, func(f AuditFinding) bool {
				return f.Code == c.Check && (c.CheckKey == "" || f.Key == c.CheckKey) && counted(f)
			}) {
				return discardf("check %s is a hint here%s, not a failing check; a hint is left for a person", c.Check, onKey(c.CheckKey))
			}
			return nil
		}},
	{LoopRule{StageForm, "Cuts before fixes", "While the page is over its size, a statement is not fixed for another check: it may be the one that goes. The rule yields once the tries at the cut are used."},
		func(g *gate) error {
			c := g.c
			if c.Check == CheckTodo || sizeChecks[c.Check] || !slices.ContainsFunc(c.Moves, Move.statementFix) {
				return nil
			}
			for code := range sizeChecks {
				if countCheck(g.before.Findings, code, "") == 0 {
					continue
				}
				used, err := g.triesUsed(code)
				if err != nil {
					return err
				}
				if used < pageMoveTries {
					return discardf("the page fails %s; cut or merge to size before fixing a statement", code)
				}
			}
			return nil
		}},
	{LoopRule{StageForm, "Two tries, per job", "A page move (add, remove, merge, reorder) gets two discarded tries for one check. The fixer's tries and the research agent's are counted apart."},
		func(g *gate) error {
			if !slices.ContainsFunc(g.c.Moves, Move.pageMove) {
				return nil
			}
			used, err := g.triesUsed(g.c.Check)
			if err != nil {
				return err
			}
			if used >= pageMoveTries {
				g.stop = true
				return discardf("%d page moves for %s were already discarded on this page; stop working this check", used, g.c.Check)
			}
			return nil
		}},
}

// ── the fix each check accepts ──────────────────────────────────────────

// moveRule looks at one move on one statement. It returns why the move is
// refused, or "".
type moveRule struct {
	LoopRule
	kinds []string
	check func(g *gate, m Move, cur IngestStatementParams) (string, error)
}

var moveRules = []moveRule{
	{LoopRule{StageFix, "A passing statement is locked", "Its words and citations are frozen. A failing check or a person's to-do unlocks it. Its question may still be set to one the page has not answered, when the statement already answers it: the words do not change."},
		[]string{MoveWords, MoveQuote, MoveLabel, MoveClaim},
		func(g *gate, m Move, _ IngestStatementParams) (string, error) {
			// A page often holds a statement that already answers an open
			// question under another label. Adding a second statement
			// beside it repeats it. Relabelling it changes no words.
			if m.Kind == MoveLabel && g.c.Check == "gap" && m.Statement.ConceptSlug != "" &&
				slices.ContainsFunc(g.before.Input.Gaps(), func(c AuditConcept) bool { return c.Slug == m.Statement.ConceptSlug }) {
				return "", nil
			}
			if !g.unlocked[m.Key] {
				return fmt.Sprintf("statement %s passes every check and has no to-do, so it is locked", m.Key), nil
			}
			return "", nil
		}},
	{LoopRule{StageFix, "A new source keeps the words", "A claim move brings the source that backs the statement as written. The words may change only toward the law: a statute or regulation is cited and quoted, the question stays, it is the only move, every number is in a quote, and the agent says what changed."},
		[]string{MoveClaim},
		func(g *gate, m Move, cur IngestStatementParams) (string, error) {
			if collapseWS(m.Statement.BodyMD) == collapseWS(cur.BodyMD) {
				return "", nil
			}
			why, err := rewriteRefused(g.ctx, g.tx, g.c, m, cur)
			if err != nil || why != "" {
				return why, err
			}
			g.rewrites = append(g.rewrites, rewrite{key: m.Key, before: cur.BodyMD})
			return "", nil
		}},
	{LoopRule{StageFix, "A step before court is added, not worded away", "A section that sends the renter to court and gives no step first is fixed by adding the step, or by a tip once two searches found none. The statement about court keeps its words: taking the court out of it hides what the renter must do."},
		[]string{MoveWords, MoveRemove, MoveMerge, MoveLabel},
		func(g *gate, m Move, cur IngestStatementParams) (string, error) {
			if g.c.Check == "court-first" {
				return "court-first is fixed by adding the step a source gives before the statement about court, or by a tip after two searches found none. Do not change or remove the statement about court", nil
			}
			return "", nil
		}},
	{LoopRule{StageFix, "A question the topic never cuts", "The topic's shape names questions a page keeps when it has them. The only statement on one is not removed, for any cap. A to-do from a reader or a person may still take it out."},
		[]string{MoveRemove},
		func(g *gate, m Move, cur IngestStatementParams) (string, error) {
			// The rule guards against the caps. A to-do is a reader's or a
			// person's finding about this statement (Ohio's record
			// statement only repeated the entry log tip), not a cut to fit.
			if g.c.Check == CheckTodo {
				return "", nil
			}
			// The special protections cap is met by merging. A protection
			// is not cut to make room.
			if g.c.Check == "over-special" {
				return fmt.Sprintf("the cap on %q is met by merging statements on the same protection, not by cutting one", StageSpecial), nil
			}
			sh := g.before.Input.Shape
			if sh == nil || cur.ConceptSlug == "" {
				return "", nil
			}
			kept := slices.ContainsFunc(sh.Size.Extras, func(q ShapeQuestion) bool { return q.NeverCut && q.Slug == cur.ConceptSlug })
			if !kept {
				return "", nil
			}
			n := 0
			for _, s := range g.before.Input.Statements {
				if s.Concept == cur.ConceptSlug {
					n++
				}
			}
			if n <= 1 {
				return fmt.Sprintf("statement %s is the page's only statement on %q, which this topic never cuts: cut something else", m.Key, cur.ConceptSlug), nil
			}
			return "", nil
		}},
}

// fixRule is the fix a check accepts for a words move: it returns why the
// new words are refused, or "".
type fixRule struct {
	LoopRule
	checks []string
	words  func(lang, old, new string) string
}

var fixRules = []fixRule{
	{LoopRule{StageFix, "A tip written into a statement", "A warning, tip or note is attached, never written into the text. The fix takes out that sentence and nothing else, so the fact it was about stays."},
		[]string{"warning-in-statement", "advice-in-statement"},
		func(lang, old, new string) string {
			want := voice.StripRepeated(lang, old)
			if collapseWS(new) != collapseWS(want) {
				return fmt.Sprintf("it is fixed by taking out only the sentence the registry entry says, and attaching the entry in the same change if the page does not carry it. The statement then reads: %q", want)
			}
			return ""
		}},
	{LoopRule{StageFix, "The law sets no step", "Where two searches found the law sets no step, the statement says so in the topic's words, added at its end. Nothing else in it changes."},
		[]string{"section-no-step"},
		func(_, old, new string) string {
			if want := collapseWS(old) + " " + NoStepSentence; collapseWS(new) != want {
				return fmt.Sprintf("it is fixed by adding this sentence at the end and changing nothing else: %q", NoStepSentence)
			}
			return ""
		}},
	{LoopRule{StageFix, "A shared statement", "A statement every page shares takes the topic's words exactly."},
		[]string{"shared-wording"},
		func(_, old, new string) string {
			if want := SharedWording(old); collapseWS(new) != want {
				return fmt.Sprintf("it is fixed by these words exactly: %q", want)
			}
			return ""
		}},
	{LoopRule{StageFix, "A source named in the text", "Taking a booklet out of a statement's words changes how it is said, not what it says. No number comes in that the statement did not have."},
		[]string{"source-in-text"},
		func(_, old, new string) string {
			had := map[string]bool{}
			for _, num := range bodyNumber.FindAllString(old, -1) {
				had[num] = true
			}
			for _, num := range bodyNumber.FindAllString(new, -1) {
				if !had[num] {
					return fmt.Sprintf("it is fixed by saying the same rule without naming the source; the number %s is not in the statement now", num)
				}
			}
			return ""
		}},
}

// statementRules runs the fix-stage rules for one statement move. It
// returns why the move is refused, or "".
func (g *gate) statementRules(m Move, cur IngestStatementParams) (string, error) {
	for _, r := range moveRules {
		if !slices.Contains(r.kinds, m.Kind) {
			continue
		}
		why, err := r.check(g, m, cur)
		if err != nil || why != "" {
			return why, err
		}
	}
	if m.Kind == MoveWords {
		for _, r := range fixRules {
			if !slices.Contains(r.checks, g.c.Check) {
				continue
			}
			if why := r.words(g.lang, cur.BodyMD, m.Statement.BodyMD); why != "" {
				return g.c.Check + ": " + why, nil
			}
		}
	}
	return "", nil
}

// ── did the page get better ─────────────────────────────────────────────

// judge decides whether an applied change is kept. It returns why not, or
// "".
func judge(c Change, before, after []AuditFinding) string {
	// Nothing gets worse.
	added := addedFindings(before, after)
	// One exception. Taking a warning or a tip out of a statement can
	// leave the rest reading too hard: the sentence that left was a short
	// one, and it held the score down. The words that stay did not change.
	// The statement then fails for reading too hard, which unlocks it, and
	// the next change makes it plainer.
	if c.Check == "warning-in-statement" || c.Check == "advice-in-statement" {
		touched := map[string]bool{}
		for _, m := range c.Moves {
			if m.Kind == MoveWords {
				touched[normKey(m.Key)] = true
			}
		}
		added = slices.DeleteFunc(added, func(f AuditFinding) bool {
			return touched[f.Key] && (f.Code == "plainness" || f.Code == "voice") && strings.Contains(f.Detail, "reads too hard")
		})
	}
	// A second exception. A to-do may ask for a statement to leave because
	// it does not answer its question (a law on abuse under a question on
	// locks). The question is then open, and the page says so with a gap.
	// The search for the law, or the finding that there is none, follows:
	// the no-law finding cannot be filed while the statement holds the
	// question.
	if c.Check == CheckTodo && removals(c) > 0 {
		added = slices.DeleteFunc(added, func(f AuditFinding) bool { return f.Code == "gap" })
	}
	// A third. A to-do may ask for the law's citations to come off the
	// statement that answers the topic's first question, because its words
	// no longer say what they back. The page is then a short page: it is
	// over the short cap, and that statement rests on a guide alone. The
	// cuts and the no-law finding follow, and neither can go first: the cap
	// does not fail and the finding is refused while the law is cited.
	if c.Check == CheckTodo {
		claimed := map[string]bool{}
		for _, m := range c.Moves {
			if m.Kind == MoveClaim {
				claimed[normKey(m.Key)] = true
			}
		}
		if len(claimed) > 0 && slices.ContainsFunc(added, func(f AuditFinding) bool {
			return f.Code == "over-statements" && strings.Contains(f.Detail, shortPageWords)
		}) {
			added = slices.DeleteFunc(added, func(f AuditFinding) bool {
				if f.Code == "over-statements" {
					return true
				}
				return claimed[f.Key] && (f.Code == "below-tier" || f.Code == "nonprofit-alone")
			})
		}
	}
	if len(added) > 0 {
		return fmt.Sprintf("it would add %d failing check(s): %s", len(added), findingList(added))
	}
	// A to-do is done by being done.
	if c.Check == CheckTodo {
		return ""
	}
	// The named check improves.
	if countCheck(after, c.Check, c.CheckKey) < countCheck(before, c.Check, c.CheckKey) {
		return ""
	}
	// A cap comes down one statement at a time: a cut is progress while
	// the cap still fails, if it lowers what that cap counts.
	if cutChecks[c.Check] && capMeasure(after, c.Check) < capMeasure(before, c.Check) {
		return ""
	}
	// Fewer failures overall is progress, except for a removal: removing a
	// statement also removes the failures on it.
	if countFails(after) < countFails(before) && (removals(c) == 0 || !cutChecks[c.Check]) {
		return ""
	}
	return fmt.Sprintf("check %s still fails%s and nothing else improved", c.Check, onKey(c.CheckKey))
}

// judgeRules says what judge holds.
var judgeRules = []LoopRule{
	{StageJudge, "Nothing gets worse", "A change that adds a failing check anywhere on the page is discarded. One exception: taking a warning or a tip out of a statement may leave the rest reading too hard. The words that stay did not change, and the next change makes them plainer. A second: a to-do that removes a statement may leave its question open, and the search for the law follows. A third: a to-do that takes the law's citations off the answer to the topic's first question may make the page a short page, over its cap and resting on a guide. The cuts and the no-law finding follow."},
	{StageJudge, "The named check improves", "The check the change names must fail less than before. Fewer failures overall also counts, except for a removal."},
	{StageJudge, "A cut lowers what its cap counts", "Over a cap by two, the page comes down one statement at a time. Each cut must lower the number that cap counts."},
	{StageJudge, "A removal is judged on its cap alone", "Removing a statement also removes the failures on it. That is not a reason to keep the cut."},
}

// ── rules held outside the gate ─────────────────────────────────────────

// otherRules are held by the claim, the tokens, the change command, the
// reader's command and the move mechanics. They are listed here so the
// whole list is in one place; each names where it is held.
var otherRules = []LoopRule{
	{StageRun, "The pilot goes first", "Only the pilot states can be taken until a person passes the topic's pilot in the app. No command passes it."},
	{StageRun, "One agent in a state", "A page is not taken while a run holds another page in that state."},
	{StageRun, "Five pages a run", "A run holds five pages at most."},
	{StageRun, "The code states are set aside", "Arkansas, Georgia, Mississippi and Tennessee are taken only by a run that opens them on purpose."},
	{StageRun, "A token for one job on one page", "Each agent gets a token for its job (fixer, research, second search, reader, section reader) and its page. A command reads the job from the token."},
	{StageRun, "A page ends one of two ways", "A page with something failing is not released. It is fixed, or the research agent records it as stuck and says why."},

	{StageFix, "Each move touches its own part", "A wording fix keeps the citations. A quote fix keeps the sentence and the sources. A label fix changes nothing a reader sees. A merge keeps every citation of both statements."},
	{StageFix, "A quote fix keeps the sentence backed", "The new quotes keep every word the sentence shared with the old ones."},
	{StageFix, "The command reads every new quote", "A new quote is read from the live source by the command. No agent's word stands in. A source the command cannot read is not a source for a change."},
	{StageFix, "A code only a person reads", "In four states the code is cited by section and never fetched. The quote waits for a person, and the page cannot publish before that."},
	{StageFix, "No law found takes two searches", "The research agent proposes it with where it looked. A second agent, told only the state and the question, searches again. It is filed only when both find nothing."},

	{StageRead, "The reader is not the writer", "A page the loop worked is stamped only with its reader's token."},
	{StageRead, "Read once nothing fails", "The reader stamps only when no check fails. A to-do it filed itself does not stop it."},
	{StageRead, "The stored quote", "A stamp needs the passage that backs the sentence, found word for word in the live source."},
	{StageRead, "Each section answers its question", "After every statement has passed, a second reader takes each section as a renter would and says whether it answers the question in its heading. A page is ready only when every section has passed."},
	{StageRead, "A changed section is read again", "A verdict stands only for the section as it was read. A change to its statements, their order or their notes voids it, and a statement moved between sections voids both. A section that passed and has not changed is not read again."},
	{StageRead, "A failed section gets two fixes", "A failed section becomes a to-do on its statements. If it fails again after two fixes, the page is held for a person."},
}

// LoopRules is every rule the loop holds, by stage, in the order the
// stages run.
func LoopRules() []LoopRule {
	var all []LoopRule
	for _, r := range whoRules {
		all = append(all, r.LoopRule)
	}
	for _, r := range formRules {
		all = append(all, r.LoopRule)
	}
	for _, r := range moveRules {
		all = append(all, r.LoopRule)
	}
	for _, r := range fixRules {
		all = append(all, r.LoopRule)
	}
	all = append(all, judgeRules...)
	all = append(all, otherRules...)
	var out []LoopRule
	for _, st := range LoopStages {
		for _, r := range all {
			if r.Stage == st.Key {
				out = append(out, r)
			}
		}
	}
	return out
}
