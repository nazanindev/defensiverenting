package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Concepts — ADR-011. The registry itself is written only by migration; these
// queries read it and answer the two questions it exists for: "who localized
// this claim" (D4's links) and "who hasn't yet" (D3's coverage).

func (pg *PG) ListConcepts(ctx context.Context) ([]Concept, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT c.id, c.slug, c.name, c.topic_id, t.slug, c.question, c.position
		FROM concepts c
		JOIN topics t ON t.id = c.topic_id
		ORDER BY t.slug, c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Concept
	for rows.Next() {
		var c Concept
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name, &c.TopicID, &c.TopicSlug, &c.Question, &c.Position); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListSourceUsage returns each source's citation structure across live pages
// (ADR-011 D6): distinct statements, distinct pages, and the distinct locators
// — so three sections of one statute page read as one source cited three ways,
// not as apparent duplicates.
func (pg *PG) ListSourceUsage(ctx context.Context) ([]SourceUsage, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT c.source_id,
		       count(DISTINCT c.statement_id),
		       count(DISTINCT ps.playbook_id),
		       COALESCE(array_agg(DISTINCT c.locator) FILTER (WHERE btrim(c.locator) <> ''), '{}')
		FROM citations c
		JOIN playbook_statements ps ON ps.statement_id = c.statement_id
		GROUP BY c.source_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceUsage
	for rows.Next() {
		var u SourceUsage
		if err := rows.Scan(&u.SourceID, &u.Statements, &u.Pages, &u.Locators); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ConceptHubTopics maps each concept to the topic hub that answers "where is
// this claim localized": the topic whose published, non-national pages carry
// tagged statements for it, in that language. Usually that is the concept's
// own topic, but a cross-cutting concept tagged on a national fundamentals
// page has its local instances on other topics' pages entirely — retaliation
// lives on eviction and repairs pages — and linking the fundamentals reader
// to a fundamentals hub no city will ever have would be a link to nowhere.
// When instances span topics the one covering the most places wins, with the
// topic slug as a deterministic tie-break. A concept with no published local
// instance is absent from the map, and its statements get no link — the
// original D4 rule, kept: never render an empty shell of the feature.
func (pg *PG) ConceptHubTopics(ctx context.Context, language string) (map[string]string, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT co.slug, t.slug, count(DISTINCT pb.jurisdiction_id) AS places
		FROM statements s
		JOIN concepts co ON co.id = s.concept_id
		JOIN playbook_statements ps ON ps.statement_id = s.id
		JOIN playbooks pb ON pb.id = ps.playbook_id
		JOIN topics t ON t.id = pb.topic_id
		JOIN jurisdictions j ON j.id = pb.jurisdiction_id
		WHERE pb.status = 'published' AND pb.language = $1 AND j.kind <> 'country'
		GROUP BY co.slug, t.slug
		ORDER BY co.slug, places DESC, t.slug`, language)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var conceptSlug, topicSlug string
		var places int
		if err := rows.Scan(&conceptSlug, &topicSlug, &places); err != nil {
			return nil, err
		}
		if _, seen := out[conceptSlug]; !seen {
			out[conceptSlug] = topicSlug
		}
	}
	return out, rows.Err()
}

// conceptTopicSQL picks the topic page that answers for the concept aliased co,
// in the language $2: the concept's own topic when a published page there
// carries it, else the topic where it is published for the most places. NULL
// when nothing published carries the concept.
const conceptTopicSQL = `(
	SELECT t.slug
	FROM statements s
	JOIN playbook_statements ps ON ps.statement_id = s.id
	JOIN playbooks pb ON pb.id = ps.playbook_id
	JOIN topics t ON t.id = pb.topic_id
	WHERE s.concept_id = co.id AND pb.status = 'published' AND pb.language = $2
	  AND NOT statement_hidden(s.id)
	GROUP BY t.id, t.slug
	ORDER BY (t.id = co.topic_id) DESC, count(DISTINCT pb.jurisdiction_id) DESC, t.slug
	LIMIT 1)`

// ConceptTopic is the slug of the topic page an old /c/{slug} address redirects
// to (ADR-020, 2026-12-15). ErrNotFound both for an unknown slug and for a
// concept nothing published carries.
func (pg *PG) ConceptTopic(ctx context.Context, slug, language string) (string, error) {
	var topic *string
	err := pg.pool.QueryRow(ctx, `SELECT `+conceptTopicSQL+` FROM concepts co WHERE co.slug = $1`,
		slug, language).Scan(&topic)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && topic == nil) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return *topic, nil
}
