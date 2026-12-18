package store

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The authoring portal separates capture from guarantee (ADR-013). Saving a
// draft records whatever the author has, complete or not: a half-written page
// lost to a validation error is work destroyed, and an author who cannot save
// keeps their work in a browser tab instead of the database. The invariants
// that protect renters — every claim cited, every citation carrying a verbatim
// quote that was actually confirmed at its source, every statute naming its
// provision — are enforced where content crosses to the public site: publishing
// a draft, or saving a page that is already live.
//
// This file is that boundary's single implementation. The dashboard's issue
// badges, the view page's issue list, and the publish gate all read the same
// checks, so what the author is shown is exactly what publishing will refuse.

// Page caps on a plain-layout topic (ADR-016 as amended; Nazanin 2026-10-11).
const (
	PlainMaxStatements = 12
	PlainMaxPageWords  = 650
)

// PageIssue is one violation of the publish invariants on one page.
type PageIssue struct {
	// Code names the invariant, stable across wording changes:
	// no-title, no-statements, empty-statement, uncited-statement,
	// missing-quote, unverified-quote, source-unreachable, statute-locator,
	// source-no-publisher, language-deferred, unreviewed-statement,
	// undecided-item, page-flag, local-help-public, advice-unbacked,
	// advice-retired, tip-orphan, page-too-many-statements, page-too-long.
	Code string
	// Detail is the reviewer-facing sentence, naming the statement or source.
	Detail string
	// Stmt is the 1-based position of the statement the issue sits on, so the
	// editor can scroll to it; 0 for page-level issues.
	Stmt int
}

// NotPublishableError reports why a page may not cross to the public site. It
// is returned by AuthorPublishPlaybook, and by AuthorUpdatePlaybook when the
// save would rewrite a page that is already live.
type NotPublishableError struct {
	Issues []PageIssue
}

func (e *NotPublishableError) Error() string {
	details := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		details[i] = is.Detail
	}
	return fmt.Sprintf("cannot publish: %d critical issue(s) — %s",
		len(e.Issues), strings.Join(details, "; "))
}

// rowQuerier is the one thing the issue checks need, satisfied by both a pool
// and a transaction so the publish gate can run inside the publishing tx.
type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// AuthorPlaybookIssues returns one page's critical issues, in the order the
// page reads: page-level problems first, then per-statement ones by position.
func (pg *PG) AuthorPlaybookIssues(ctx context.Context, id int64) ([]PageIssue, error) {
	m, err := collectIssues(ctx, pg.pool, "pb.id = $1", id)
	if err != nil {
		return nil, err
	}
	return m[id], nil
}

// AuthorDraftIssues returns critical issues for every draft, keyed by playbook
// id, for the dashboard's issue badges. Drafts only: a published page is
// checked when it is saved or re-published, and a superseded page is history.
func (pg *PG) AuthorDraftIssues(ctx context.Context) (map[int64][]PageIssue, error) {
	return collectIssues(ctx, pg.pool, "pb.status = 'draft'")
}

// validatePublishable is the publish gate: it refuses when the page carries
// any critical issue. Run inside the transaction that publishes, so a refused
// page changes nothing.
func validatePublishable(ctx context.Context, q rowQuerier, playbookID int64, approval bool) error {
	issues, err := gateIssues(ctx, q, playbookID, approval)
	if err != nil {
		return err
	}
	if len(issues) > 0 {
		return &NotPublishableError{Issues: issues}
	}
	return nil
}

// gateIssues is one page's issues as the gate counts them. approval says the
// save applies one decided proposal, in which case undecided-item is not
// counted (ADR-021 D6): the queue's other open items are not published over
// by an edit to one statement, they stay pending and keep blocking publish.
func gateIssues(ctx context.Context, q rowQuerier, playbookID int64, approval bool) ([]PageIssue, error) {
	m, err := collectIssues(ctx, q, "pb.id = $1", playbookID)
	if err != nil {
		return nil, err
	}
	issues := m[playbookID]
	if approval {
		kept := issues[:0]
		for _, is := range issues {
			if is.Code != "undecided-item" {
				kept = append(kept, is)
			}
		}
		issues = kept
	}
	return issues, nil
}

// validateNoWorse is the gate for saving a page that is already live: the
// save may not add a problem the page did not have before it. A live page
// published before the gate existed can carry old problems; those still
// block any new publish, but they do not block an unrelated fix, because
// refusing a good edit leaves renters reading the same problems anyway.
// Run after the write and inside the save's transaction, so a refusal rolls
// the whole save back. before is gateIssues read in the same transaction
// before the write.
func validateNoWorse(ctx context.Context, q rowQuerier, playbookID int64, approval bool, before []PageIssue) error {
	after, err := gateIssues(ctx, q, playbookID, approval)
	if err != nil {
		return err
	}
	if added := addedIssues(before, after); len(added) > 0 {
		return &NotPublishableError{Issues: added}
	}
	return nil
}

// stmtRefs matches the statement numbers an issue's detail names, "statement
// 3" or "statement(s) 2, 4", which shift when a save adds or removes
// statements above them.
var stmtRefs = regexp.MustCompile(`(?i)statement(?:\(s\))? \d+(?:, \d+)*`)

// addedIssues returns the issues in after that before did not have. Issues
// are compared by what they say with the statement numbers taken out, and
// weighed by how many statements they name, so moving a statement does not
// read as a new problem but a second statement with the same problem does.
func addedIssues(before, after []PageIssue) []PageIssue {
	norm := func(is PageIssue) (string, int) {
		n := 0
		key := stmtRefs.ReplaceAllStringFunc(is.Detail, func(m string) string {
			n += strings.Count(m, ",") + 1
			return "statement #"
		})
		return is.Code + "|" + key, max(n, 1)
	}
	had := map[string]int{}
	for _, is := range before {
		k, n := norm(is)
		had[k] += n
	}
	var out []PageIssue
	for _, is := range after {
		k, n := norm(is)
		if n > had[k] {
			out = append(out, is)
		}
		had[k] -= min(n, had[k])
	}
	return out
}

// collectIssues runs every invariant check over the playbooks selected by
// cond (a WHERE fragment over alias pb, e.g. "pb.id = $1"). One implementation
// serves both shapes — one page inside a tx, every draft for the dashboard —
// so the two can never disagree about what an issue is.
func collectIssues(ctx context.Context, q rowQuerier, cond string, args ...any) (map[int64][]PageIssue, error) {
	out := map[int64][]PageIssue{}
	add := func(id int64, stmt int, code, detail string) {
		out[id] = append(out[id], PageIssue{Code: code, Detail: detail, Stmt: stmt})
	}
	// Positions arrive as text columns; they are always digits.
	pos := func(f string) int { n, _ := strconv.Atoi(f); return n }

	// A page with no title has no headline, no <title>, and no search result.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id FROM playbooks pb
		WHERE `+cond+` AND btrim(pb.title) = ''`, args,
		func(id int64, _ []string) { add(id, 0, "no-title", "the page has no title") },
	); err != nil {
		return nil, err
	}

	// A page with no statements would publish as an empty shell.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id FROM playbooks pb
		WHERE `+cond+` AND NOT EXISTS
			(SELECT 1 FROM playbook_statements ps WHERE ps.playbook_id = pb.id)`, args,
		func(id int64, _ []string) { add(id, 0, "no-statements", "the page has no statements") },
	); err != nil {
		return nil, err
	}

	// An empty statement card is a placeholder the author meant to come back to.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, (ps.position + 1)::text
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN statements s ON s.id = ps.statement_id
		WHERE `+cond+` AND btrim(s.body_md) = ''
		ORDER BY pb.id, ps.position`, args,
		func(id int64, f []string) {
			add(id, pos(f[0]), "empty-statement", fmt.Sprintf("statement %s has no text", f[0]))
		},
	); err != nil {
		return nil, err
	}

	// Every claim must be traceable to a source (ADR-003).
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, (ps.position + 1)::text
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		WHERE `+cond+` AND NOT EXISTS
			(SELECT 1 FROM citations c WHERE c.statement_id = ps.statement_id)
		ORDER BY pb.id, ps.position`, args,
		func(id int64, f []string) {
			add(id, pos(f[0]), "uncited-statement", fmt.Sprintf("statement %s has no citation — cite a source or mark it editorial guidance", f[0]))
		},
	); err != nil {
		return nil, err
	}

	// The verbatim quote is what makes a citation checkable (ADR-003): without
	// one, the source checker can never verify the claim, which is how 17 of 19
	// legacy pages reached production carrying citations nobody could check.
	// Editorial sources are exempt as everywhere else: they cite no external
	// text by design, so there is nothing to quote.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, (ps.position + 1)::text, src.url
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN citations c ON c.statement_id = ps.statement_id
		JOIN sources src ON src.id = c.source_id
		WHERE `+cond+` AND src.kind <> 'editorial' AND btrim(c.quote) = ''
		ORDER BY pb.id, ps.position, src.url`, args,
		func(id int64, f []string) {
			add(id, pos(f[0]), "missing-quote", fmt.Sprintf("statement %s cites %s with no verbatim quote", f[0], f[1]))
		},
	); err != nil {
		return nil, err
	}

	// A quote that was typed but never confirmed at its source is exactly what
	// the old save-time check refused. Saving it is capture; publishing it
	// would put unverified words in front of renters. checked_at is stamped by
	// every path that actually looks (a live fetch that found the quote, a
	// reviewer's attestation, a check-sources run), so NULL here is honest.
	//
	// Reported per SOURCE, not per statement: one blocked source behind five
	// statements used to read as five separate complaints the reviewer had to
	// work backwards from. A source the checker has never managed to examine
	// (last_checked_at NULL, despite the periodic runs) gets its own code —
	// the fix there is opening the source yourself, not re-checking.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, src.url,
		       string_agg((ps.position + 1)::text, ', ' ORDER BY ps.position),
		       (src.last_checked_at IS NULL)::text, src.last_fetch_note,
		       (src.url LIKE '`+personReadLike+`')::text
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN citations c ON c.statement_id = ps.statement_id
		JOIN sources src ON src.id = c.source_id
		WHERE `+cond+` AND src.kind <> 'editorial'
		  AND btrim(c.quote) <> ''
		  AND ((c.checked_at IS NULL AND NOT c.manually_verified)
		       OR (src.url LIKE '`+personReadLike+`' AND c.checked_at < NOW() - '`+personReadWindow()+`'::interval)
		       OR (src.url LIKE '`+personReadLike+`' AND `+codeChangedSQL+`))
		GROUP BY pb.id, src.url, src.last_checked_at, src.last_fetch_note
		ORDER BY pb.id, src.url`, args,
		func(id int64, f []string) {
			first := pos(strings.SplitN(f[1], ",", 2)[0])
			// A code only a person reads (ADR-038): the quote waits for
			// that read, or the last read is old.
			if f[4] == "true" {
				add(id, first, toConfirmCode, fmt.Sprintf("quotes from the state's code wait for a person's read (statement(s) %s): open each section on %s and confirm the words", f[1], f[0]))
				return
			}
			if f[2] == "true" {
				why := "it may block automated fetching"
				if f[3] != "" {
					why = "last attempt: " + f[3]
				}
				add(id, first, "source-unreachable", fmt.Sprintf("the checker has never managed to read %s (%s). Statement(s) %s cite it with unconfirmed quotes — open the source yourself and attest each quote in the editor", f[0], why, f[1]))
				return
			}
			add(id, first, "unverified-quote", fmt.Sprintf("quotes from %s were never confirmed at the source (statement(s) %s) — re-check them in the editor, or attest by hand", f[0], f[1]))
		},
	); err != nil {
		return nil, err
	}

	// A statute citation must name its provision (see locator.go): a locator
	// that names none is a pointer at a document that merely discusses the law.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, (ps.position + 1)::text, src.url, c.locator
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN citations c ON c.statement_id = ps.statement_id
		JOIN sources src ON src.id = c.source_id
		WHERE `+cond+` AND src.kind = 'statute'
		ORDER BY pb.id, ps.position, src.url`, args,
		func(id int64, f []string) {
			if looksLikeSection(f[2]) {
				return
			}
			add(id, pos(f[0]), "statute-locator", fmt.Sprintf("statement %s cites %s as a statute but its locator %q does not name a provision (for example %q or %q)", f[0], f[1], f[2], "§ 15B", "RCW 59.18.060"))
		},
	); err != nil {
		return nil, err
	}

	// Content in a deferred language is parked (ADR-015 D2): it can be edited
	// but not published, since nobody can review what it says. The registry
	// is passed as a parameter so the switch lives in one Go variable.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, pb.language FROM playbooks pb
		WHERE `+cond+` AND NOT (pb.language = ANY($`+strconv.Itoa(len(args)+1)+`))`, append(append([]any{}, args...), ContentLanguages),
		func(id int64, f []string) {
			add(id, 0, "language-deferred", fmt.Sprintf("content in %q is deferred (ADR-015): the page can be edited but not published until that language is active again", f[0]))
		},
	); err != nil {
		return nil, err
	}

	// Review is per statement (ADR-018 D2, D3, amended 2026-09-12): a page
	// cannot publish while any statement lacks a valid stamp, one by a
	// person over the content as it reads now. Directory entries included:
	// they are read under their organisation heading either way, and a
	// stamp on each costs nothing. One issue per page, listing the
	// positions, so fourteen unread statements are one line, not fourteen.
	// The positions follow "statement(s)" so addedIssues can weigh them: a
	// save that stamps one of two unread statements is fewer, not new.
	// A statement the page loop asked the reader to read again counts as
	// unread on that draft, though its approval still stands for the live
	// page that shares it.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, string_agg((ps.position + 1)::text, ', ' ORDER BY ps.position)
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN statements s ON s.id = ps.statement_id
		JOIN statement_review_hash h ON h.statement_id = s.id
		WHERE `+cond+`
		  AND (NOT (s.last_reviewed_at IS NOT NULL AND s.reviewed_hash = h.hash)
		       OR EXISTS (SELECT 1 FROM statement_rereads rr
		                  WHERE rr.playbook_id = pb.id AND rr.statement_id = s.id AND rr.read_at IS NULL))
		GROUP BY pb.id`, args,
		func(id int64, f []string) {
			first := pos(strings.SplitN(f[0], ",", 2)[0])
			add(id, first, "unreviewed-statement", fmt.Sprintf("statement(s) %s have not been reviewed — read each with its citations and mark it reviewed", f[0]))
		},
	); err != nil {
		return nil, err
	}

	// An undecided queue item is an open question about a claim: the
	// drafting agent's doubt, or a quote the checker could not find. Nothing
	// publishes over it. Snoozing is how a reviewer defers one on purpose.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, string_agg(DISTINCT (ps.position + 1)::text, ', ')
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN statements s ON s.id = ps.statement_id
		JOIN statement_proposals sp ON sp.statement_key = s.key AND sp.status = 'pending'
		WHERE `+cond+`
		GROUP BY pb.id`, args,
		func(id int64, f []string) {
			first := pos(strings.SplitN(f[0], ",", 2)[0])
			add(id, first, "undecided-item", fmt.Sprintf("statement(s) %s have an undecided item in the queue — decide it there first", f[0]))
		},
	); err != nil {
		return nil, err
	}

	// An open page flag is a doubt about the page as a whole (ADR-025,
	// amended 2026-10-03): it holds the page the way an open note holds a
	// statement. One issue per flag, so each reads in its own words.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, f.kind, f.note, f.filed_by
		FROM page_flags f
		JOIN playbooks pb ON pb.id = f.playbook_id
		WHERE `+cond+` AND f.status = 'open'
		ORDER BY pb.id, f.created_at, f.id`, args,
		func(id int64, f []string) {
			add(id, 0, "page-flag", fmt.Sprintf("page flag (%s) from %s: %s", f[0], f[2], f[1]))
		},
	); err != nil {
		return nil, err
	}

	// ADR-029 D8: a Local Help page must leave a renter somewhere public to
	// turn, even while every small local org on it is hidden. A statement
	// counts when every source it cites is public: not a `nonprofit`, or a
	// nonprofit whose org is typed public.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, (SELECT count(*) FROM playbook_statements ps
		               WHERE ps.playbook_id = pb.id
		                 AND EXISTS (SELECT 1 FROM citations c WHERE c.statement_id = ps.statement_id)
		                 AND NOT EXISTS (
		                     SELECT 1 FROM citations c
		                     JOIN sources src ON src.id = c.source_id
		                     LEFT JOIN help_orgs o ON o.host = source_host(src.url)
		                     WHERE c.statement_id = ps.statement_id
		                       AND src.kind = 'nonprofit'
		                       AND coalesce(o.type, 'contact_first') <> 'public'))::text
		FROM playbooks pb
		JOIN topics t ON t.id = pb.topic_id
		WHERE `+cond+` AND t.slug = '`+LocalHelpTopic+`'`, args,
		func(id int64, f []string) {
			if n := pos(f[0]); n < LocalHelpPublicMin {
				add(id, 0, "local-help-public", fmt.Sprintf(
					"the page has %d statement(s) of public help and needs %d: add 211, the court self-help center, a housing office, or the state's LawHelp site (ADR-029 D8)",
					n, LocalHelpPublicMin))
			}
		},
	); err != nil {
		return nil, err
	}

	// A source with no publisher renders a citation chip with no name.
	if err := scanIssueRows(ctx, q, `
		SELECT DISTINCT pb.id, src.url
		FROM playbook_statements ps
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN citations c ON c.statement_id = ps.statement_id
		JOIN sources src ON src.id = c.source_id
		WHERE `+cond+` AND src.kind <> 'editorial' AND btrim(src.publisher) = ''
		ORDER BY pb.id, src.url`, args,
		func(id int64, f []string) {
			add(id, 0, "source-no-publisher", fmt.Sprintf("the source %s has no publisher name", f[0]))
		},
	); err != nil {
		return nil, err
	}

	// Advice (ADR-016, amended 2026-10-09). An entry publishes only when the
	// site speaks for itself or a government or nonprofit quote backs it and
	// the checker has found that quote at its source and not since lost it.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, a.slug
		FROM playbook_advice pa
		JOIN playbooks pb ON pb.id = pa.playbook_id
		JOIN advice a ON a.id = pa.advice_id
		WHERE `+cond+` AND NOT a.site_voice AND NOT EXISTS (
			SELECT 1 FROM advice_citations c JOIN sources s ON s.id = c.source_id
			WHERE c.advice_id = a.id AND c.checked_at IS NOT NULL AND c.drift_at IS NULL
			  AND s.kind IN ('gov_guidance', 'nonprofit') AND `+adviceAppliesSQL+`)
		ORDER BY pb.id, a.slug`, args,
		func(id int64, f []string) {
			add(id, 0, "advice-unbacked", fmt.Sprintf("the advice %q has no confirmed government or nonprofit quote from this place or national; add one, run check-sources, or remove it from the page", f[0]))
		},
	); err != nil {
		return nil, err
	}
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, a.slug
		FROM playbook_advice pa
		JOIN playbooks pb ON pb.id = pa.playbook_id
		JOIN advice a ON a.id = pa.advice_id
		WHERE `+cond+` AND a.retired_at IS NOT NULL
		ORDER BY pb.id, a.slug`, args,
		func(id int64, f []string) {
			add(id, 0, "advice-retired", fmt.Sprintf("the advice %q is retired; remove it from the page", f[0]))
		},
	); err != nil {
		return nil, err
	}
	// A tip follows its statement by key. If the statement left the page, the
	// tip has nothing to sit under.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, a.slug
		FROM playbook_advice pa
		JOIN playbooks pb ON pb.id = pa.playbook_id
		JOIN advice a ON a.id = pa.advice_id
		WHERE `+cond+` AND pa.statement_key IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM playbook_statements ps JOIN statements s ON s.id = ps.statement_id
			WHERE ps.playbook_id = pb.id AND s.key = pa.statement_key)
		ORDER BY pb.id, a.slug`, args,
		func(id int64, f []string) {
			add(id, 0, "tip-orphan", fmt.Sprintf("the tip %q sits under a statement that is no longer on the page; attach it to another statement or remove it", f[0]))
		},
	); err != nil {
		return nil, err
	}

	// A plain-layout topic holds a page to PlainMaxStatements statements and
	// PlainMaxPageWords words (the Arizona pattern, 2026-10-11), so a
	// statement cap is met by merging or cutting, never by splitting. The
	// statements every state page shares, which cite only the CFPB (debt
	// collectors, pay garnishment), are not counted.
	if err := scanIssueRows(ctx, q, `
		SELECT pb.id, count(*)::text, COALESCE(sum(array_length(regexp_split_to_array(btrim(s.body_md), '\s+'), 1)), 0)::text
		FROM playbooks pb
		JOIN topics t ON t.id = pb.topic_id
		JOIN playbook_statements ps ON ps.playbook_id = pb.id
		JOIN statements s ON s.id = ps.statement_id
		WHERE `+cond+` AND t.plain_layout
		  AND EXISTS (SELECT 1 FROM citations c JOIN sources src ON src.id = c.source_id
		              WHERE c.statement_id = s.id AND src.kind <> 'editorial'
		                AND src.url NOT LIKE 'https://www.consumerfinance.gov/%')
		GROUP BY pb.id
		ORDER BY pb.id`, args,
		func(id int64, f []string) {
			if n := pos(f[0]); n > PlainMaxStatements {
				add(id, 0, "page-too-many-statements", fmt.Sprintf("the page has %d statements (max %d on a plain-layout page, not counting the shared collector and pay statements): merge statements that repeat a rule, or cut what a renter cannot act on", n, PlainMaxStatements))
			}
			if w := pos(f[1]); w > PlainMaxPageWords {
				add(id, 0, "page-too-long", fmt.Sprintf("the page runs %d words (max %d on a plain-layout page, not counting the shared collector and pay statements): cut or merge", w, PlainMaxPageWords))
			}
		},
	); err != nil {
		return nil, err
	}

	return out, nil
}

// scanIssueRows runs one check query and hands each row — the playbook id plus
// any further text columns — to emit.
func scanIssueRows(ctx context.Context, q rowQuerier, sql string, args []any, emit func(id int64, fields []string)) error {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("check page issues: %w", err)
	}
	defer rows.Close()
	n := len(rows.FieldDescriptions()) - 1
	for rows.Next() {
		var id int64
		fields := make([]string, n)
		dest := make([]any, 0, n+1)
		dest = append(dest, &id)
		for i := range fields {
			dest = append(dest, &fields[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return fmt.Errorf("scan page issue: %w", err)
		}
		emit(id, fields)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("check page issues: %w", err)
	}
	return nil
}
