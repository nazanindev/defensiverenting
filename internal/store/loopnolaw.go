package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// "No law found" from the page loop (ADR-037 D12). One agent's failed
// search is not a finding. The research agent proposes the record with
// where it looked. A second agent, which is given the place and the
// question and nothing else, searches again. The record is filed only when
// the second search also finds nothing. If it finds a law, that goes on the
// page as a to-do and nothing is filed.
//
// A third outcome (2026-12-09): the second search also finds no law, and
// the state's own guide for renters answers the question. Then the guide is
// recorded for the place, and the page may say what the guide says, with
// the site's note under it that no law was found.

// NoLawProposal is a research agent's finding that waits for the second
// search.
type NoLawProposal struct {
	ID       int64
	Concept  string
	Searched []string
	// About is "law" for no law found, "step" for no step in the law.
	About string
}

func cleanList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// pagePlace returns the slug of a page's place and of the state it is in.
func (pg *PG) pagePlace(ctx context.Context, playbookID int64) (place, state string, err error) {
	var kind, parent string
	err = pg.pool.QueryRow(ctx, `
		SELECT j.slug, j.kind, COALESCE(p.slug, '')
		FROM playbooks pb JOIN jurisdictions j ON j.id = pb.jurisdiction_id
		LEFT JOIN jurisdictions p ON p.id = j.parent_id
		WHERE pb.id = $1`, playbookID).Scan(&place, &kind, &parent)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	state = place
	if kind == "city" {
		state = parent
	}
	return place, state, err
}

// ProposeNoLaw records the research agent's finding that a place has no law
// for one of the page's unanswered questions.
func (pg *PG) ProposeNoLaw(ctx context.Context, playbookID int64, token, concept string, searched []string) error {
	a, err := pg.AgentOf(ctx, token)
	if err != nil {
		return err
	}
	if a.Role != RoleResearch || a.Page != playbookID {
		return fmt.Errorf("the token is for the %s of page %d; the research agent of page %d proposes this", a.Role, a.Page, playbookID)
	}
	concept = strings.TrimSpace(concept)
	searched = cleanList(searched)
	if len(searched) == 0 {
		return errors.New("name every place you searched, with -searched")
	}
	_, state, err := pg.pagePlace(ctx, playbookID)
	if err != nil {
		return err
	}
	// Where the code is only on a site software cannot read, a search by
	// software that finds nothing proves nothing (ADR-038).
	if PersonReadCode(state) != "" {
		return fmt.Errorf("%s publishes its code where no command can read it, so a search here cannot show there is no law; record the page as stuck and say where you looked", state)
	}
	pa, err := pg.auditPage(ctx, pg.pool, playbookID)
	if err != nil {
		return err
	}
	// The question is open, or the page answers it only from a guide or a
	// legal aid page and no law backs the answer (decided 2026-12-10).
	open := slices.ContainsFunc(pa.Input.Gaps(), func(g AuditConcept) bool { return g.Slug == concept })
	weak := pa.Input.isCore(concept) && pa.Input.Guide[concept] == "" && pa.Input.WeakOnly(concept)
	// Or the record is filed and the page says nothing: the search now is
	// for what a guide says (decided 2026-12-13).
	// Or a statement holds the question and the section reader said it does
	// not answer it: the search is for the answer the page lacks (decided
	// 2026-12-17).
	missed := false
	if !open && !weak && pa.Input.isCore(concept) {
		if missed, err = pg.readerFailedAnswer(ctx, playbookID, concept); err != nil {
			return err
		}
	}
	// Or the only law the answer cites is a court ruling, and an open to-do
	// on that statement is there to take the ruling off (decided
	// 2026-12-23). Taking it off first would leave the statement on a guide
	// alone, which fails until this finding is on record, so the search
	// goes first.
	leaving := false
	if !open && !weak && !missed && pa.Input.isCore(concept) && pa.Input.Guide[concept] == "" {
		flags, err := pg.OpenPageFlags(ctx, playbookID)
		if err != nil {
			return err
		}
		todo := map[string]bool{}
		for _, f := range flags {
			if f.Kind == PageFlagTodo {
				for _, k := range f.Keys {
					todo[k] = true
				}
			}
		}
		leaving = pa.Input.weakButForRuling(concept, todo)
	}
	if !open && !weak && !missed && !leaving && !pa.Input.Silent(concept) {
		return fmt.Errorf("%q is not a question this page still has to answer, and its answer does not rest on a guide or legal aid alone", concept)
	}
	_, err = pg.pool.Exec(ctx, `
		INSERT INTO nolaw_proposals (playbook_id, concept_slug, searched, proposed_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT (playbook_id, concept_slug) WHERE outcome = ''
		DO UPDATE SET searched = EXCLUDED.searched, proposed_by = EXCLUDED.proposed_by, created_at = NOW()`,
		playbookID, concept, searched, tokenHash(token))
	return err
}

// readerFailedAnswer says the last section read of the section that holds
// the concept's statement failed it.
func (pg *PG) readerFailedAnswer(ctx context.Context, playbookID int64, concept string) (bool, error) {
	var failed bool
	err := pg.pool.QueryRow(ctx, `
		SELECT COALESCE(bool_or(last.verdict = 'fail'), false)
		FROM (
			SELECT DISTINCT ON (r.stage) r.stage, r.verdict FROM section_reads r
			WHERE r.playbook_id = $1 ORDER BY r.stage, r.created_at DESC, r.id DESC) last
		WHERE last.stage IN (
			SELECT ps.stage FROM playbook_statements ps
			JOIN statements s ON s.id = ps.statement_id
			JOIN concepts c ON c.id = s.concept_id
			WHERE ps.playbook_id = $1 AND c.slug = $2)`, playbookID, concept).Scan(&failed)
	return failed, err
}

// ProposeNoStep records the research agent's finding that the law lets the
// renter act and sets no step for it: no notice, nothing to send, no time
// for the landlord (decided 2026-12-10). Like "no law found", it waits for
// a second, separate search. The page must fail the step check on that
// question's section.
func (pg *PG) ProposeNoStep(ctx context.Context, playbookID int64, token, concept string, searched []string) error {
	a, err := pg.AgentOf(ctx, token)
	if err != nil {
		return err
	}
	if a.Role != RoleResearch || a.Page != playbookID {
		return fmt.Errorf("the token is for the %s of page %d; the research agent of page %d proposes this", a.Role, a.Page, playbookID)
	}
	concept = strings.TrimSpace(concept)
	searched = cleanList(searched)
	if len(searched) == 0 {
		return errors.New("name every place you searched, with -searched")
	}
	if !NeedsStepSearch(concept) {
		return fmt.Errorf("%q is not a question whose section needs a step from a source", concept)
	}
	_, state, err := pg.pagePlace(ctx, playbookID)
	if err != nil {
		return err
	}
	if PersonReadCode(state) != "" {
		return fmt.Errorf("%s publishes its code where no command can read it, so a search here cannot show the law sets no step; record the page as stuck and say where you looked", state)
	}
	pa, err := pg.auditPage(ctx, pg.pool, playbookID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(pa.Findings, func(f AuditFinding) bool { return (f.Code == "section-no-step" || f.Code == "court-first") && !f.Hint }) {
		return errors.New("this page does not fail the step check")
	}
	_, err = pg.pool.Exec(ctx, `
		INSERT INTO nolaw_proposals (playbook_id, concept_slug, searched, proposed_by, about) VALUES ($1, $2, $3, $4, 'step')
		ON CONFLICT (playbook_id, concept_slug) WHERE outcome = ''
		DO UPDATE SET searched = EXCLUDED.searched, proposed_by = EXCLUDED.proposed_by, about = 'step', created_at = NOW()`,
		playbookID, concept, searched, tokenHash(token))
	return err
}

// OpenNoLawProposals lists a page's findings that wait for the second
// search.
func (pg *PG) OpenNoLawProposals(ctx context.Context, playbookID int64) ([]NoLawProposal, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT id, concept_slug, searched, about FROM nolaw_proposals
		WHERE playbook_id = $1 AND outcome = '' ORDER BY id`, playbookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NoLawProposal
	for rows.Next() {
		var p NoLawProposal
		if err := rows.Scan(&p.ID, &p.Concept, &p.Searched, &p.About); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CheckNoLaw records the second search. found says the second agent found
// law on the question: then nothing is filed and what it found becomes a
// to-do on the page. Otherwise the coverage record is filed with both
// searches. It reports whether a record was filed.
func (pg *PG) CheckNoLaw(ctx context.Context, playbookID int64, token, concept string, found bool, searched []string, note string) (bool, error) {
	result := "none"
	if found {
		result = "found"
	}
	return pg.checkNoLaw(ctx, playbookID, token, concept, result, searched, note)
}

// CheckNoLawGuide records a second search that found no law either and
// names the state's own guide that answers the question. guide says which
// guide, its address and the words that answer. Nothing is filed as "no law
// found": the question is still open, and the page may now answer it from
// the guide.
func (pg *PG) CheckNoLawGuide(ctx context.Context, playbookID int64, token, concept string, searched []string, guide string) error {
	_, err := pg.checkNoLaw(ctx, playbookID, token, concept, "guide", searched, guide)
	return err
}

func (pg *PG) checkNoLaw(ctx context.Context, playbookID int64, token, concept, result string, searched []string, note string) (bool, error) {
	found := result != "none"
	a, err := pg.AgentOf(ctx, token)
	if err != nil {
		return false, err
	}
	if a.Role != RoleChecker || a.Page != playbookID {
		return false, fmt.Errorf("the token is for the %s of page %d; the second search is the checker's", a.Role, a.Page)
	}
	concept, note = strings.TrimSpace(concept), strings.TrimSpace(note)
	searched = cleanList(searched)
	if len(searched) == 0 {
		return false, errors.New("name every place you searched, with -searched")
	}
	if found && note == "" {
		return false, errors.New("say what you found and where, with -note")
	}
	var id int64
	var first []string
	var proposer, about string
	err = pg.pool.QueryRow(ctx, `
		SELECT id, searched, proposed_by, about FROM nolaw_proposals
		WHERE playbook_id = $1 AND concept_slug = $2 AND outcome = ''`, playbookID, concept).Scan(&id, &first, &proposer, &about)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("no finding for %q waits on page %d", concept, playbookID)
	}
	if err != nil {
		return false, err
	}
	me := tokenHash(token)
	if proposer == me {
		return false, errors.New("the second search is made by another agent than the first")
	}
	outcome := "filed"
	if about == "step" {
		// The finding is that the law sets no step. The second search
		// agrees, or it found one.
		switch result {
		case "none":
			place, _, err := pg.pagePlace(ctx, playbookID)
			if err != nil {
				return false, err
			}
			if _, err := pg.pool.Exec(ctx, `
				INSERT INTO guide_answers (jurisdiction_id, concept_id, kind, guide, searched, checked_by)
				SELECT j.id, c.id, 'no_step', 'Two separate searches found the law sets no step.', $3, $4
				FROM jurisdictions j, concepts c WHERE j.slug = $1 AND c.slug = $2
				ON CONFLICT (jurisdiction_id, concept_id, kind) DO UPDATE
				SET searched = EXCLUDED.searched, checked_by = EXCLUDED.checked_by, checked_at = NOW()`,
				place, concept, cleanList(append(slices.Clone(first), searched...)), ActorPageLoop); err != nil {
				return false, err
			}
		case "found":
			outcome = "found"
			if _, _, err := pg.FilePageFlag(ctx, playbookID, PageFlagTodo,
				fmt.Sprintf("A second search found a step in the law for the question %q: %s", concept, note), nil, ActorPageLoop); err != nil {
				return false, err
			}
		default:
			return false, errors.New("this finding is that the law sets no step: the second search answers none or found")
		}
		_, err = pg.pool.Exec(ctx, `
			UPDATE nolaw_proposals SET outcome = $2, checked_by = $3, checked_at = NOW(), check_note = $4 WHERE id = $1`,
			id, outcome, me, note)
		return result == "none", err
	}
	if result == "none" {
		// The page already answers from a guide or legal aid. A second
		// search that finds no law is then not "no law found" with nothing
		// to say: the answer stays, on the source the page cites.
		pa, err := pg.auditPage(ctx, pg.pool, playbookID)
		if err != nil {
			return false, err
		}
		if pa.Input.WeakOnly(concept) {
			result, note, found = "guide", "The guide or legal aid page the statement already cites.", true
		}
	}
	if result == "guide" {
		outcome = "guide"
		place, _, err := pg.pagePlace(ctx, playbookID)
		if err != nil {
			return false, err
		}
		tag, err := pg.pool.Exec(ctx, `
			INSERT INTO guide_answers (jurisdiction_id, concept_id, kind, guide, searched, checked_by)
			SELECT j.id, c.id, 'near', $3, $4, $5 FROM jurisdictions j, concepts c WHERE j.slug = $1 AND c.slug = $2
			ON CONFLICT (jurisdiction_id, concept_id, kind) DO UPDATE
			SET guide = EXCLUDED.guide, searched = EXCLUDED.searched, checked_by = EXCLUDED.checked_by, checked_at = NOW()`,
			place, concept, note, cleanList(append(slices.Clone(first), searched...)), ActorPageLoop)
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() == 0 {
			return false, fmt.Errorf("no place %q or no concept %q: %w", place, concept, ErrNotFound)
		}
	} else if found {
		outcome = "found"
		if _, _, err := pg.FilePageFlag(ctx, playbookID, PageFlagTodo,
			fmt.Sprintf("A second search found law for the question %q: %s", concept, note), nil, ActorPageLoop); err != nil {
			return false, err
		}
	} else {
		place, _, err := pg.pagePlace(ctx, playbookID)
		if err != nil {
			return false, err
		}
		// A search made again that finds nothing takes back what an
		// earlier one recorded as found: the question is then closed by
		// the bare record.
		if _, err := pg.pool.Exec(ctx, `
			DELETE FROM guide_answers g USING jurisdictions j, concepts c
			WHERE g.jurisdiction_id = j.id AND g.concept_id = c.id AND g.kind = 'near'
			  AND j.slug = $1 AND c.slug = $2`, place, concept); err != nil {
			return false, err
		}
		if err := pg.FileCoverageRecord(ctx, FileCoverageParams{
			JurisdictionSlug: place, ConceptSlug: concept,
			SourcesChecked: cleanList(append(slices.Clone(first), searched...)),
			Note:           "Two separate searches by the page loop found no law for a renter's home.",
			By:             ActorPageLoop,
		}); err != nil {
			return false, err
		}
	}
	_, err = pg.pool.Exec(ctx, `
		UPDATE nolaw_proposals SET outcome = $2, checked_by = $3, checked_at = NOW(), check_note = $4 WHERE id = $1`,
		id, outcome, me, note)
	return !found, err
}

// PageCoverageRecords lists the "no law found" records behind a page: its
// place, and the questions its topic must answer.
func (pg *PG) PageCoverageRecords(ctx context.Context, playbookID int64) ([]CoverageRecord, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT c.slug, r.sources_checked, r.note, r.checked_by, r.checked_at
		FROM playbooks pb
		JOIN coverage_records r ON r.jurisdiction_id = pb.jurisdiction_id
		JOIN concepts c ON c.id = r.concept_id
		JOIN topic_questions tq ON tq.concept_id = c.id AND tq.topic_id = pb.topic_id
		WHERE pb.id = $1 ORDER BY tq.position`, playbookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CoverageRecord
	for rows.Next() {
		var r CoverageRecord
		if err := rows.Scan(&r.ConceptSlug, &r.SourcesChecked, &r.Note, &r.CheckedBy, &r.CheckedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SettleSearch records a person's decision on a second search that came
// back in doubt (decided 2026-12-10). The second agent says "found" when it
// is not sure, and files a to-do for a person. When the person reads what
// it found and decides the law sets no step, or that no law answers and
// the guide stands, this writes the same record an agreeing second search
// would have. as is "no-step" or "guide". Only a reviewer may settle, a
// finding must have come back "found" for the page and question, and why
// is kept with the record.
func (pg *PG) SettleSearch(ctx context.Context, playbookID int64, concept, as, by, why string) error {
	concept, by, why = strings.TrimSpace(concept), strings.TrimSpace(by), strings.TrimSpace(why)
	if !isReviewer(by) {
		return errors.New("a second search in doubt is settled by a person: name the reviewer with -by")
	}
	if why == "" {
		return errors.New("say why, with -note")
	}
	about, kind := "", ""
	switch as {
	case "no-step":
		about, kind = "step", "no_step"
	case "guide":
		about, kind = "law", "near"
	default:
		return errors.New("settle as no-step or guide")
	}
	var searched []string
	err := pg.pool.QueryRow(ctx, `
		SELECT searched FROM nolaw_proposals
		WHERE playbook_id = $1 AND concept_slug = $2 AND about = $3 AND outcome = 'found'
		ORDER BY checked_at DESC LIMIT 1`, playbookID, concept, about).Scan(&searched)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("no second search came back in doubt for %q on page %d", concept, playbookID)
	}
	if err != nil {
		return err
	}
	place, _, err := pg.pagePlace(ctx, playbookID)
	if err != nil {
		return err
	}
	tag, err := pg.pool.Exec(ctx, `
		INSERT INTO guide_answers (jurisdiction_id, concept_id, kind, guide, searched, checked_by)
		SELECT j.id, c.id, $3, $4, $5, $6 FROM jurisdictions j, concepts c WHERE j.slug = $1 AND c.slug = $2
		ON CONFLICT (jurisdiction_id, concept_id, kind) DO UPDATE
		SET guide = EXCLUDED.guide, searched = EXCLUDED.searched, checked_by = EXCLUDED.checked_by, checked_at = NOW()`,
		place, concept, kind, why, searched, by)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("no place %q or no concept %q: %w", place, concept, ErrNotFound)
	}
	return nil
}
