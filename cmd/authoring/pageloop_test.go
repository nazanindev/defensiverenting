package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// The page loop's screens (ADR-037 D6) render from the loop's computed
// state. These pin the words a reviewer acts on.

func TestTopicsTable_marksWhatNeedsAPerson(t *testing.T) {
	var buf bytes.Buffer
	v := topicsView{Done: 12, Places: 51, Topics: []store.TopicCount{
		{Slug: "deposits", Name: "Deposits", Places: 51, LawChanged: 1, LawChangedPage: 7, Done: 12, Ready: 26, Fixing: 9, Stuck: 3, Held: 1},
	}}
	if err := parseTemplates(t).ExecuteTemplate(&buf, "topics.html", v); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		`<b>12</b> of 51 pages are done`,
		`<a class="pill bad" href="/page/7">1</a>`,
		`<span class="pill good">26</span>`,
		`<span class="pill bad">3</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("topics table lacks %q", want)
		}
	}
}

func TestTopicTable_rowsSayWhy(t *testing.T) {
	var buf bytes.Buffer
	now := time.Now()
	row := func(place, state string) store.TopicPage {
		return store.TopicPage{AuditRow: store.AuditRow{Place: place, PageID: 9, Status: "draft", LiveID: 3}, State: state, UpdatedAt: &now}
	}
	stuck := row("Louisiana", store.PageStuck)
	stuck.Why = "2 statements over the cap."
	ready := row("Ohio", store.PageReady)
	ready.ClaimsChanged = 3
	v := topicView{Slug: "deposits", Name: "Deposits", Shape: &store.TopicShape{},
		Pages: []store.TopicPage{stuck, ready}, Count: store.TopicCount{Places: 2, Ready: 1, Stuck: 1}}
	if err := parseTemplates(t).ExecuteTemplate(&buf, "topic.html", v); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"2 statements over the cap.", "3 claims changed", "Publish 1 ready", "Before and after"} {
		if !strings.Contains(out, want) {
			t.Errorf("topic table lacks %q", want)
		}
	}
}

func TestPageScreen_revisionShowsBothSidesOfAChangedClaim(t *testing.T) {
	var buf bytes.Buffer
	v := pageView{
		Page:     store.PlaybookWithStatements{Playbook: store.Playbook{ID: 9, Title: "How do I get my deposit back?"}},
		Row:      store.TopicPage{State: store.PageReady, ClaimsChanged: 1},
		Revision: true,
		Rows: []loopRow{
			{Draft: &loopStatement{N: 1, Key: "k1", Body: "Unchanged."}},
			{Kind: store.DiffSource, Marked: true, Label: "Source changed", Split: true,
				Live:  &loopStatement{N: 2, Body: "The landlord has 30 days.", Sources: []loopSource{{Publisher: "Legal aid"}}},
				Draft: &loopStatement{N: 2, Key: "k2", Body: "The landlord has 30 days.", Sources: []loopSource{{Publisher: "Ohio Rev. Code", Locator: "5321.16(B)"}}}},
			{Kind: store.DiffRemoved, Marked: true, Label: "Removed", Split: true, Live: &loopStatement{N: 3, Body: "A duplicate."}},
		},
	}
	if err := parseTemplates(t).ExecuteTemplate(&buf, "page.html", v); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"Live now", "After", "Source changed", "Legal aid", "5321.16(B)", "Removed", "Gone.", `action="/page/9/publish"`, "<b>1</b> claim changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("page screen lacks %q", want)
		}
	}
	if strings.Contains(out, "Queue a retry") && !strings.Contains(out, "To do for the whole page") {
		t.Error("the retry button lost its label")
	}
}
