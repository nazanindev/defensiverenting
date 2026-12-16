package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// An old /c/ address goes to the concept's own topic when a published page
// there carries it, and otherwise to the topic that does (ADR-020). A draft
// does not count, and search sends the reader to the same topic page.
func TestConceptTopic(t *testing.T) {
	pg, jID, tID := revisionFixture(t)
	ctx := context.Background()

	var page, stmt, home int64
	var word, topicSlug string
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO playbooks (jurisdiction_id, topic_id, language, slug, title, intro_md, status)
		VALUES ($1, $2, 'en', 'concept-topic-page', 'Concept topic page', 'Intro.', 'published')
		RETURNING id, 'zzterm' || id`, jID, tID).Scan(&page, &word); err != nil {
		t.Fatal(err)
	}
	if err := pg.Pool().QueryRow(ctx, `SELECT slug FROM topics WHERE id = $1`, tID).Scan(&topicSlug); err != nil {
		t.Fatal(err)
	}
	other, err := pg.UpsertTopic(ctx, store.UpsertTopicParams{Slug: word + "-home", Name: "Home"})
	if err != nil {
		t.Fatal(err)
	}
	home = other.ID
	var concept int64
	if err := pg.Pool().QueryRow(ctx, `INSERT INTO concepts (slug, name, topic_id) VALUES ($1, $1, $2) RETURNING id`,
		word, home).Scan(&concept); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(ctx, `UPDATE statements SET concept_id = NULL WHERE concept_id = $1`, concept)
		_, _ = pg.Pool().Exec(ctx, `DELETE FROM concepts WHERE id = $1`, concept)
	})

	if _, err := pg.ConceptTopic(ctx, word, "en"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("nothing carries it: err = %v, want ErrNotFound", err)
	}
	if _, err := pg.ConceptTopic(ctx, word+"-no", "en"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown slug: err = %v, want ErrNotFound", err)
	}

	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO statements (jurisdiction_id, body_md, language, concept_id)
		VALUES ($1, 'A claim.', 'en', $2) RETURNING id`, jID, concept).Scan(&stmt); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `INSERT INTO playbook_statements (playbook_id, statement_id, position) VALUES ($1, $2, 1)`, page, stmt); err != nil {
		t.Fatal(err)
	}
	if got, err := pg.ConceptTopic(ctx, word, "en"); err != nil || got != topicSlug {
		t.Fatalf("carried elsewhere: %q, %v, want %q", got, err, topicSlug)
	}
	res, err := pg.Search(ctx, word, nil, "en")
	if err != nil || len(res) == 0 || res[0].Type != "term" || res[0].TopicSlug != topicSlug {
		t.Fatalf("search: %+v, %v", res, err)
	}

	if _, err := pg.Pool().Exec(ctx, `UPDATE playbooks SET status = 'draft' WHERE id = $1`, page); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.ConceptTopic(ctx, word, "en"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("draft only: err = %v, want ErrNotFound", err)
	}
}
