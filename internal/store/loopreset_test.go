package store_test

import (
	"context"
	"strings"
	"testing"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// A run that opens a draft and keeps no change leaves a plain copy of the
// live page. The reset takes that copy away. A draft that differs from the
// live page and has no step on record is someone's work, and stays.
func TestResetLoopDraft_unworkedDraftGoesOnlyWhenSameAsLive(t *testing.T) {
	pg, jID, tID := revisionFixture(t)
	ctx := context.Background()
	live := seedPlaybook(t, pg, jID, tID, "published", "Live version")
	draft := seedPlaybook(t, pg, jID, tID, "draft", "Another version")
	if _, err := pg.Pool().Exec(ctx, `UPDATE playbooks SET updated_by = $2 WHERE id = $1`, draft, store.ActorPageLoop); err != nil {
		t.Fatal(err)
	}

	err := pg.ResetLoopDraft(ctx, draft)
	if err == nil || !strings.Contains(err.Error(), "differs from the live page") {
		t.Fatalf("a draft that differs was reset, or refused for another reason: %v", err)
	}

	// Make the draft hold the live page's own statements.
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM playbook_statements WHERE playbook_id = $1`, draft); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO playbook_statements (playbook_id, statement_id, position, stage)
		SELECT $1, statement_id, position, stage FROM playbook_statements WHERE playbook_id = $2`, draft, live); err != nil {
		t.Fatal(err)
	}
	if err := pg.ResetLoopDraft(ctx, draft); err != nil {
		t.Fatalf("a plain copy of the live page was not reset: %v", err)
	}
	var n int
	if err := pg.Pool().QueryRow(ctx, `SELECT count(*) FROM playbooks WHERE id = ANY($1)`, []int64{live, draft}).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("pages left = %d, want only the live page", n)
	}
}
