package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Four states publish their official code only on a LexisNexis site whose
// terms do not allow software to read it (ADR-038). A statement there may
// cite the code by section, on the state's public-access page. No command
// fetches that page. The quote waits for a person, who opens the section in
// a browser and confirms the words. Until then the page cannot be published.

// PersonReadCodes is each such state's public-access page, by place slug.
var PersonReadCodes = map[string]string{
	"arkansas":    "https://www.lexisnexis.com/hottopics/arcode/",
	"georgia":     "https://www.lexisnexis.com/hottopics/gacode/",
	"mississippi": "https://www.lexisnexis.com/hottopics/mscode/",
	"tennessee":   "https://www.lexisnexis.com/hottopics/tncode/",
}

// personReadLike matches a person-read source in SQL.
const personReadLike = `https://www.lexisnexis.com/hottopics/%`

// PersonReadEvery is how long a person's read of a code section stands
// before it is read again. Nothing watches these sections for changes.
const PersonReadEvery = 180 * 24 * time.Hour

// toConfirmCode is the finding for a quote that waits for a person's read.
// Like an unread statement, it is not the agent's to fix: it never counts
// for or against a change and it does not unlock a statement.
const toConfirmCode = "to-confirm"

// PersonReadSource reports a source only a person reads.
func PersonReadSource(url string) bool {
	u := strings.TrimSpace(url)
	for _, code := range PersonReadCodes {
		if u == code {
			return true
		}
	}
	// Any other LexisNexis address is not a source at all, but software
	// must not fetch it either.
	return strings.Contains(u, "lexisnexis.com/") || strings.Contains(u, "advance.lexis.com/")
}

// PersonReadWaiting reports a code quote that waits for a person's read:
// never confirmed, or last read longer ago than PersonReadEvery.
func PersonReadWaiting(url, quote string, checkedAt *time.Time) bool {
	if !PersonReadSource(url) || strings.TrimSpace(quote) == "" {
		return false
	}
	return checkedAt == nil || time.Since(*checkedAt) > PersonReadEvery
}

// PersonReadCode returns the public-access page of a place's code, or ""
// when the place publishes its code where software can read it.
func PersonReadCode(placeSlug string) string { return PersonReadCodes[placeSlug] }

// ConfirmPersonRead records a person's read of the code quotes on one
// statement of a page: they opened each section on the state's own
// public-access page and found the words. It stamps quotes never confirmed
// and quotes whose last read is older than PersonReadEvery. Returns how many
// were stamped.
func (pg *PG) ConfirmPersonRead(ctx context.Context, playbookID int64, key, by string) (int, error) {
	if !isReviewer(by) {
		return 0, fmt.Errorf("%q cannot confirm a quote: the read is a person's", by)
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if !uuidRE.MatchString(key) {
		return 0, fmt.Errorf("%q is not a statement key", key)
	}
	tag, err := pg.pool.Exec(ctx, `
		UPDATE citations c
		   SET manually_verified = true, checked_at = NOW(), checked_by = $3, checked_via = 'person'
		  FROM playbook_statements ps, statements s, sources src
		 WHERE ps.playbook_id = $1 AND s.id = ps.statement_id AND s.key = $2::uuid
		   AND c.statement_id = s.id AND src.id = c.source_id
		   AND btrim(c.quote) <> '' AND src.url LIKE $4
		   AND (c.checked_at IS NULL OR c.checked_at < NOW() - $5::interval OR `+codeChangedSQL+`)`,
		playbookID, key, by, personReadLike, personReadWindow())
	if err != nil {
		return 0, fmt.Errorf("confirm quotes: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func personReadWindow() string { return fmt.Sprintf("%d seconds", int(PersonReadEvery.Seconds())) }
