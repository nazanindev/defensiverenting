package store

import (
	"context"
	"fmt"
)

// The audit of one page (ADR-037 D1, D4). AuditTopic judges a whole topic
// for the grid; the page loop judges one page before and after each change,
// inside the change's own transaction, so a change that makes the page worse
// is rolled back with nothing written. Both read the same checks through
// the helpers here.

// fillAuditInputs loads the statements, citations and notes of the pages in
// ids into inputs, which must already hold an entry for each id.
func fillAuditInputs(ctx context.Context, q rowQuerier, inputs map[int64]*AuditInput, ids []int64) error {
	irows, err := q.Query(ctx, `SELECT id, intro_md FROM playbooks WHERE id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	for irows.Next() {
		var pid int64
		var intro string
		if err := irows.Scan(&pid, &intro); err != nil {
			irows.Close()
			return err
		}
		if in := inputs[pid]; in != nil {
			in.Intro = intro
		}
	}
	irows.Close()
	if err := irows.Err(); err != nil {
		return err
	}
	srows, err := q.Query(ctx, `
		SELECT ps.playbook_id, ps.position, s.key::text, s.body_md, ps.stage, COALESCE(co.slug, ''),
		       COALESCE(src.kind, ''), COALESCE(src.url, ''), COALESCE(c.locator, ''),
		       COALESCE(c.quote, ''),
		       COALESCE(c.checked_at IS NOT NULL OR c.manually_verified, false),
		       COALESCE(c.checked_via, ''),
		       CASE WHEN (SELECT hiding FROM help_hiding) THEN COALESCE(statement_held_by(s.id), '') ELSE '' END
		FROM playbook_statements ps
		JOIN statements s ON s.id = ps.statement_id
		LEFT JOIN concepts co ON co.id = s.concept_id
		LEFT JOIN citations c ON c.statement_id = s.id
		LEFT JOIN sources src ON src.id = c.source_id
		WHERE ps.playbook_id = ANY($1)
		ORDER BY ps.playbook_id, ps.position, c.id`, ids)
	if err != nil {
		return err
	}
	lastPage, lastPos := int64(-1), -1
	for srows.Next() {
		var pid int64
		var pos int
		var st AuditStatement
		var c QualityCitation
		if err := srows.Scan(&pid, &pos, &st.Key, &st.Body, &st.Stage, &st.Concept, &c.SourceKind, &c.URL, &c.Locator, &c.Quote, &c.Checked, &c.CheckedVia, &st.HeldBy); err != nil {
			srows.Close()
			return err
		}
		in := inputs[pid]
		if pid != lastPage || pos != lastPos {
			in.Statements = append(in.Statements, st)
			lastPage, lastPos = pid, pos
		}
		if c.SourceKind != "" {
			last := &in.Statements[len(in.Statements)-1]
			last.Citations = append(last.Citations, c)
		}
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		return err
	}

	nrows, err := q.Query(ctx, `
		SELECT pa.playbook_id, a.slug, a.kind, COALESCE(a.warns, ''), COALESCE(pa.statement_key::text, ''),
		       a.body_md LIKE '%](/local-help)%'
		FROM playbook_advice pa
		JOIN advice a ON a.id = pa.advice_id
		WHERE pa.playbook_id = ANY($1) AND a.retired_at IS NULL
		ORDER BY pa.playbook_id, pa.position, a.id`, ids)
	if err != nil {
		return err
	}
	for nrows.Next() {
		var pid int64
		var n AuditNote
		if err := nrows.Scan(&pid, &n.Slug, &n.Kind, &n.Warns, &n.StatementKey, &n.LinksHelp); err != nil {
			nrows.Close()
			return err
		}
		inputs[pid].Notes = append(inputs[pid].Notes, n)
	}
	nrows.Close()
	return nrows.Err()
}

// gateFindings turns what the publish gate holds against a page into audit
// findings, in the "finished" group.
func gateFindings(in AuditInput, issues []PageIssue) []AuditFinding {
	var out []AuditFinding
	for _, is := range issues {
		key := ""
		if is.Stmt > 0 && is.Stmt <= len(in.Statements) {
			key = in.Statements[is.Stmt-1].Key
		}
		out = append(out, AuditFinding{Group: AuditFinished, Code: is.Code, Stmt: is.Stmt, Key: key, Detail: is.Detail})
	}
	return out
}

// pageAudit is one page judged against its topic's shape: the page as the
// checks see it, and every finding. The topic-wide length hints are left
// out; they compare pages with each other and no change to one page settles
// them.
type pageAudit struct {
	Status   string
	Topic    string
	Input    AuditInput
	Findings []AuditFinding
}

// auditPage judges one page through q, which is a transaction when the loop
// is deciding whether to keep a change.
func (pg *PG) auditPage(ctx context.Context, q rowQuerier, pageID int64) (pageAudit, error) {
	var out pageAudit
	var topicID int64
	var placeSlug, placeKind string
	in := &AuditInput{}
	rows, err := q.Query(ctx, `
		SELECT pb.status, pb.title, pb.page_kind, pb.language, t.id, t.slug, t.stages, t.plain_layout,
		       j.name, j.slug, j.kind
		FROM playbooks pb
		JOIN topics t ON t.id = pb.topic_id
		JOIN jurisdictions j ON j.id = pb.jurisdiction_id
		WHERE pb.id = $1`, pageID)
	if err != nil {
		return out, err
	}
	found := false
	for rows.Next() {
		found = true
		if err := rows.Scan(&out.Status, &in.Title, &in.PageKind, &in.Language, &topicID, &out.Topic, &in.Stages, &in.Plain,
			&in.Place, &placeSlug, &placeKind); err != nil {
			rows.Close()
			return out, err
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if !found {
		return out, ErrNotFound
	}
	in.City = placeKind != "country" && placeKind != "state"
	if placeKind == "country" {
		in.Place = ""
	}

	shapes, err := topicShapes(ctx, q, out.Topic)
	if err != nil {
		return out, err
	}
	if len(shapes) == 0 {
		return out, fmt.Errorf("no topic %q", out.Topic)
	}
	in.Shape = &shapes[0]
	for _, sq := range in.Shape.Questions {
		in.Core = append(in.Core, AuditConcept{Slug: sq.Slug, Question: sq.Question})
	}
	in.NoLaw = map[string]bool{}
	lrows, err := q.Query(ctx, `
		SELECT c.slug FROM coverage_records r
		JOIN jurisdictions j ON j.id = r.jurisdiction_id
		JOIN concepts c ON c.id = r.concept_id
		JOIN topic_questions tq ON tq.concept_id = c.id AND tq.topic_id = $1 AND tq.role = 'must'
		WHERE j.slug = $2`, topicID, placeSlug)
	if err != nil {
		return out, err
	}
	for lrows.Next() {
		var concept string
		if err := lrows.Scan(&concept); err != nil {
			lrows.Close()
			return out, err
		}
		in.NoLaw[concept] = true
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return out, err
	}
	in.Guide, in.NoStep = map[string]string{}, map[string]bool{}
	grows, err := q.Query(ctx, `
		SELECT c.slug, g.guide, g.kind FROM guide_answers g
		JOIN jurisdictions j ON j.id = g.jurisdiction_id
		JOIN concepts c ON c.id = g.concept_id
		WHERE j.slug = $1`, placeSlug)
	if err != nil {
		return out, err
	}
	for grows.Next() {
		var concept, guide, kind string
		if err := grows.Scan(&concept, &guide, &kind); err != nil {
			grows.Close()
			return out, err
		}
		if kind == "no_step" {
			in.NoStep[concept] = true
			continue
		}
		in.Guide[concept] = guide
	}
	grows.Close()
	if err := grows.Err(); err != nil {
		return out, err
	}

	if err := fillAuditInputs(ctx, q, map[int64]*AuditInput{pageID: in}, []int64{pageID}); err != nil {
		return out, err
	}
	gate, err := collectIssues(ctx, q, "pb.id = $1", pageID)
	if err != nil {
		return out, err
	}
	out.Input = *in
	out.Findings = append(PageAuditChecks(*in), gateFindings(*in, gate[pageID])...)
	return out, nil
}
