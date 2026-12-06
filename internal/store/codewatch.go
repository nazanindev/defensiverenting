package store

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The watcher's records for the states whose code only a person can read
// (ADR-038 D7). The reading of each legislature's site is in
// internal/codewatch; this file is what it stores and what the gate reads.

// CodeChange is an act that names a code section one of our pages cites.
type CodeChange struct {
	CodeURL string
	Section string
	Act     string
	ActURL  string
	// FoundAt is when the watcher first saw the act; nil for one that was
	// already there when the state was first watched.
	FoundAt *time.Time
}

// codeSectionRe is a code section as these four states number them:
// 66-28-507, 44-7-30.1, 89-8-19, 18-17-704.
var codeSectionRe = regexp.MustCompile(`\b\d{1,3}-\d{1,3}-\d{1,4}(?:\.\d+)?\b`)

// CodeSections returns the code sections a text names.
func CodeSections(text string) []string {
	var out []string
	for _, m := range codeSectionRe.FindAllString(text, -1) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// codeChangedSQL is true when an act found after the quote's last read
// names the quote's section. Expects citations as c and sources as src.
const codeChangedSQL = `EXISTS (SELECT 1 FROM code_changes cc
	WHERE cc.code_url = src.url AND cc.found_at > c.checked_at
	  AND c.locator ~ ('(^|[^0-9.-])' || replace(cc.section, '.', '[.]') || '([^0-9.-]|$)'))`

// CitedCodeSections lists, for each state code page, the sections cited on
// a draft or live page.
func (pg *PG) CitedCodeSections(ctx context.Context) (map[string][]string, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT DISTINCT src.url, c.locator
		FROM citations c JOIN sources src ON src.id = c.source_id
		WHERE src.url LIKE $1
		  AND EXISTS (SELECT 1 FROM playbook_statements ps JOIN playbooks pb ON pb.id = ps.playbook_id
		              WHERE ps.statement_id = c.statement_id AND pb.status IN ('draft', 'published'))`, personReadLike)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var url, locator string
		if err := rows.Scan(&url, &locator); err != nil {
			return nil, err
		}
		for _, sec := range CodeSections(locator) {
			if !slices.Contains(out[url], sec) {
				out[url] = append(out[url], sec)
			}
		}
	}
	return out, rows.Err()
}

// CodeWatch is where the watcher stands for one state.
type CodeWatch struct {
	// Watched is false before the first successful run.
	Watched   bool
	CheckedAt *time.Time
	Note      string
	// Seen is the acts already read, so a run reads only new ones.
	Seen []string
}

// CodeWatchOf returns the watcher's state for a code page.
func (pg *PG) CodeWatchOf(ctx context.Context, codeURL string) (CodeWatch, error) {
	var w CodeWatch
	err := pg.pool.QueryRow(ctx, `SELECT checked_at, note, seen FROM code_watch WHERE code_url = $1`, codeURL).
		Scan(&w.CheckedAt, &w.Note, &w.Seen)
	if err == pgx.ErrNoRows {
		return w, nil
	}
	w.Watched = err == nil && w.CheckedAt != nil
	return w, err
}

// SaveCodeWatch records one successful run for a state: the acts it has
// now seen and the changes it found. On the first run for a state the
// changes are kept as already there, so an act older than our watching is
// never held against a quote. It returns how many changes are new.
func (pg *PG) SaveCodeWatch(ctx context.Context, codeURL string, seen []string, changes []CodeChange) (int, error) {
	added := 0
	err := pgx.BeginTxFunc(ctx, pg.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var first bool
		if err := tx.QueryRow(ctx, `
			SELECT NOT EXISTS (SELECT 1 FROM code_watch WHERE code_url = $1 AND checked_at IS NOT NULL)`, codeURL).Scan(&first); err != nil {
			return err
		}
		for _, ch := range changes {
			tag, err := tx.Exec(ctx, `
				INSERT INTO code_changes (code_url, section, act, act_url, found_at)
				VALUES ($1, $2, $3, $4, CASE WHEN $5 THEN NULL ELSE NOW() END)
				ON CONFLICT (code_url, section, act) DO NOTHING`,
				codeURL, ch.Section, strings.TrimSpace(ch.Act), ch.ActURL, first)
			if err != nil {
				return err
			}
			if !first {
				added += int(tag.RowsAffected())
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO code_watch (code_url, checked_at, note, seen) VALUES ($1, NOW(), '', $2)
			ON CONFLICT (code_url) DO UPDATE SET checked_at = NOW(), note = '', seen = EXCLUDED.seen`, codeURL, seen)
		return err
	})
	return added, err
}

// FailCodeWatch records why a run could not read a state's list. The date
// of the last good run is left alone.
func (pg *PG) FailCodeWatch(ctx context.Context, codeURL, note string) error {
	_, err := pg.pool.Exec(ctx, `
		INSERT INTO code_watch (code_url, note) VALUES ($1, $2)
		ON CONFLICT (code_url) DO UPDATE SET note = EXCLUDED.note`, codeURL, note)
	return err
}

// PageCodeChanges lists the acts found for the code sections a page cites,
// newest first.
func (pg *PG) PageCodeChanges(ctx context.Context, playbookID int64) ([]CodeChange, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT DISTINCT cc.code_url, cc.section, cc.act, cc.act_url, cc.found_at
		FROM playbook_statements ps
		JOIN citations c ON c.statement_id = ps.statement_id
		JOIN sources src ON src.id = c.source_id
		JOIN code_changes cc ON cc.code_url = src.url AND cc.found_at IS NOT NULL
		 AND c.locator ~ ('(^|[^0-9.-])' || replace(cc.section, '.', '[.]') || '([^0-9.-]|$)')
		WHERE ps.playbook_id = $1
		ORDER BY cc.found_at DESC`, playbookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CodeChange
	for rows.Next() {
		var ch CodeChange
		if err := rows.Scan(&ch.CodeURL, &ch.Section, &ch.Act, &ch.ActURL, &ch.FoundAt); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// ChangedSince returns the act, among changes, that names a section of the
// locator and was found after the quote's last read; nil when none.
func ChangedSince(changes []CodeChange, codeURL, locator string, checkedAt *time.Time) *CodeChange {
	if checkedAt == nil {
		return nil
	}
	secs := CodeSections(locator)
	for i, ch := range changes {
		if ch.CodeURL == codeURL && ch.FoundAt != nil && ch.FoundAt.After(*checkedAt) && slices.Contains(secs, ch.Section) {
			return &changes[i]
		}
	}
	return nil
}
