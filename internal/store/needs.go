package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// What a page needs from a person (decided 2026-12-11). The dashboard shows
// it as one short label per page, from a fixed list, so an editor can scan
// and filter. Pages the loop is still working, and pages that are ready,
// need nothing here: a ready topic is published together from its topic
// page.
const (
	// NeedLive is a page renters can read now that fails the checks.
	NeedLive = "live"
	// NeedReadLaw is stored quotes to check at a source only a browser reads.
	NeedReadLaw = "read-law"
	// NeedAddSource is a statute to cite by hand.
	NeedAddSource = "add-source"
	// NeedDecide is a question the loop could not settle.
	NeedDecide = "decide"
	// NeedConfirm is code quotes that wait for a person's read (ADR-038).
	NeedConfirm = "confirm-quotes"
)

// NeedOrder is the labels, most urgent first.
var NeedOrder = []string{NeedLive, NeedReadLaw, NeedAddSource, NeedDecide, NeedConfirm}

// NeedLabels is each need in the editor's words.
var NeedLabels = map[string]string{
	NeedLive:      "Live page needs work",
	NeedReadLaw:   "Read the law",
	NeedAddSource: "Add a source",
	NeedDecide:    "Decide",
	NeedConfirm:   "Confirm quotes",
}

// holdActions is the needs a hold may name.
var holdActions = map[string]bool{NeedReadLaw: true, NeedAddSource: true, NeedDecide: true, NeedConfirm: true}

// PageNeed is what one page needs from a person.
type PageNeed struct {
	Need string
	Note string
}

// Label is the need in the editor's words.
func (n PageNeed) Label() string { return NeedLabels[n.Need] }

// ReadyTopic is a topic with pages that wait to be published together.
type ReadyTopic struct {
	Slug, Name string
	Ready      int
}

// NeedOf says what a topic's page needs from a person, or a zero PageNeed
// when it needs nothing: the loop still has work on it, it is ready, or it
// is done.
func NeedOf(p TopicPage) PageNeed {
	if p.PageID == 0 {
		return PageNeed{}
	}
	setAside := PersonReadCode(p.PlaceSlug) != ""
	var n PageNeed
	switch p.State {
	case PageHeld:
		n = PageNeed{Need: p.Action, Note: p.Why}
		if n.Need == "" {
			n.Need = NeedDecide
			if setAside {
				n.Need = NeedConfirm
			}
		}
	case PageStuck:
		n = PageNeed{Need: NeedDecide, Note: p.Why}
	case PageConfirm:
		n = PageNeed{Need: NeedConfirm, Note: fmt.Sprintf("%d code quote(s) wait for a person's read.", p.ToConfirm)}
	case PageFixing:
		if setAside {
			n = PageNeed{Need: NeedConfirm, Note: "Set aside. The state's code is only on a site software may not read, so a person confirms each quote. It runs as its own batch."}
		}
	}
	// A page renters can read now that fails the checks leads the list,
	// whatever else it waits for.
	if p.Status == "published" && p.Fails > 0 && (n.Need != "" || p.State == PageFixing) {
		note := fmt.Sprintf("Renters can read this page now and it fails %d check(s).", p.Fails)
		if n.Note != "" {
			note += " " + n.Note
		} else {
			note += " The loop has not fixed it yet."
		}
		n = PageNeed{Need: NeedLive, Note: note}
	}
	return n
}

// PeopleWork returns what each page needs from a person, by page id, and
// the topics with pages ready to publish. It covers the topics whose pilot
// has passed: before that, a failing page is the backlog, not a leftover.
func (pg *PG) PeopleWork(ctx context.Context) (map[int64]PageNeed, []ReadyTopic, error) {
	rows, err := pg.pool.Query(ctx, `
		SELECT t.slug, t.name FROM topic_pilots tp JOIN topics t ON t.id = tp.topic_id
		WHERE tp.passed_at IS NOT NULL ORDER BY t.name`)
	if err != nil {
		return nil, nil, err
	}
	type topic struct{ slug, name string }
	var topics []topic
	for rows.Next() {
		var t topic
		if err := rows.Scan(&t.slug, &t.name); err != nil {
			rows.Close()
			return nil, nil, err
		}
		topics = append(topics, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	needs := map[int64]PageNeed{}
	var ready []ReadyTopic
	for _, t := range topics {
		pages, err := pg.TopicPages(ctx, t.slug)
		if err != nil {
			return nil, nil, fmt.Errorf("topic %s: %w", t.slug, err)
		}
		n := 0
		for _, p := range pages {
			if p.State == PageReady {
				n++
			}
			if need := NeedOf(p); need.Need != "" {
				needs[p.PageID] = need
			}
		}
		if n > 0 {
			ready = append(ready, ReadyTopic{Slug: t.slug, Name: t.name, Ready: n})
		}
	}
	return needs, ready, nil
}

// SetHoldAction names what a held page needs from a person. The page must
// be held.
func (pg *PG) SetHoldAction(ctx context.Context, playbookID int64, action string) error {
	action = strings.TrimSpace(action)
	if !holdActions[action] {
		return errors.New("a hold needs one of: read-law, add-source, decide, confirm-quotes")
	}
	tag, err := pg.pool.Exec(ctx, `
		UPDATE page_flags SET action = $2 WHERE playbook_id = $1 AND kind = $3 AND status = 'open'`,
		playbookID, action, PageFlagHeld)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("page %d is not held", playbookID)
	}
	return nil
}
