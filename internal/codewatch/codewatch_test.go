package codewatch

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nazanindev/defensiverenting/internal/drafting"
	"github.com/nazanindev/defensiverenting/internal/store"
)

// fakeWeb serves pages by address. A missing address is a 403, as the
// Tennessee site answers.
func fakeWeb(pages map[string]string) Web {
	return Web{
		Raw: func(u string) (int, []byte, error) {
			if body, ok := pages[u]; ok {
				return 200, []byte(body), nil
			}
			return 403, nil, nil
		},
		Text: func(body []byte) (string, error) { return string(body), nil },
	}
}

var at = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

func TestMississippi_onlyMeasuresThatBecameLaw(t *testing.T) {
	page := `<MSRGROUP><MEASURE>HB1061</MEASURE><MEASURELINK>../../../../documents/2026/pdf/HB/1000-1099/HB1061PS.pdf</MEASURELINK>
	<SHORTTITLE>x</SHORTTITLE><ACTION>03/09 (S) Died On Calendar</ACTION></MSRGROUP>
	<MSRGROUP><MEASURE>SB2461</MEASURE><MEASURELINK>../../../../documents/2026/pdf/SB/2400-2499/SB2461SG.pdf</MEASURELINK>
	<SHORTTITLE>y</SHORTTITLE><ACTION>04/21 Approved by Governor</ACTION></MSRGROUP>`
	w := fakeWeb(map[string]string{"https://billstatus.ls.state.ms.us/perl/2026p_cs.pl?chapter=8&section=13&title=89": page,
		"https://billstatus.ls.state.ms.us/perl/2025p_cs.pl?chapter=8&section=13&title=89": "Code Section 089-0008-0013 is not found."})
	got, _, err := mississippi(w, at, []string{"89-8-13"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Act != "SB2461 (2026)" || got[0].Section != "89-8-13" ||
		got[0].ActURL != "https://billstatus.ls.state.ms.us/documents/2026/pdf/SB/2400-2499/SB2461SG.pdf" {
		t.Fatalf("got %+v; only the measure the governor approved", got)
	}
}

func TestArkansas_readsTheAmendedSectionsTable(t *testing.T) {
	row := func(sec, act string) string {
		return `<div role="row"><b class="screenreader">Arkansas Code Number:</b>
<div aria-hidden="true"><b>Arkansas Code Number:</b> ` + sec + `</div><div aria-hidden="true">` + sec + `</div>
<a aria-label="Act` + act + `.PDF" href="/Acts/FTPDocument?path=%2FACTS%2F2026F%2FPublic%2F&amp;file=` + act + `.pdf" target="_blank">` + act + `</a></div>`
	}
	w := fakeWeb(map[string]string{
		"https://arkleg.state.ar.us/Acts/CodeSection?ddBienniumSession=2026%2F2026F&section=18": row("18-10-101", "1020") + row("18-17-704(b)", "77"),
	})
	got, _, err := arkansas(w, at, []string{"18-17-704"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Act != "Act 77 of 2026 (2026F)" || got[0].Section != "18-17-704" || !strings.HasSuffix(got[0].ActURL, "&file=77.pdf") {
		t.Fatalf("got %+v", got)
	}
	if _, _, err := arkansas(fakeWeb(nil), at, []string{"18-17-704"}, nil, false); err == nil {
		t.Fatal("a site that answers nothing was read as no change")
	}
}

func TestGeorgia_readsOnlyNewBills(t *testing.T) {
	list := `<a href="/document/2026-signed-legislation/hb-404/download">HB 404</a> <a href="/document/2026-signed-legislation/sb-9/download">SB 9</a>`
	pages := map[string]string{
		"https://gov.georgia.gov/executive-action/legislation/signed-legislation/2026": list,
		"https://gov.georgia.gov/document/2026-signed-legislation/hb-404/download":     "Said title is amended by revising Code Section 44-7-13 as follows",
		"https://gov.georgia.gov/document/2026-signed-legislation/sb-9/download":       "Code Section 16-1-1 is amended",
	}
	// The first run only notes what is already signed.
	got, seen, err := georgia(fakeWeb(pages), at, []string{"44-7-13"}, nil, true)
	if err != nil || len(got) != 0 || len(seen) != 2 {
		t.Fatalf("first run: got=%+v seen=%v err=%v", got, seen, err)
	}
	got, seen, err = georgia(fakeWeb(pages), at, []string{"44-7-13"}, []string{"2026 sb-9", "2025 hb-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Act != "HB 404 (2026)" || got[0].Section != "44-7-13" {
		t.Fatalf("got %+v", got)
	}
	if len(seen) != 2 {
		t.Fatalf("seen = %v; this year's two bills, last year's dropped", seen)
	}
}

func TestTennessee_readsNewChaptersInOrder(t *testing.T) {
	pages := map[string]string{}
	for n := 1; n <= 606; n++ {
		pages[tnChapter(114, n)] = "AN ACT to amend Tennessee Code Annotated, Title 4"
	}
	// The first run finds how far the session has got and reads nothing.
	fetched := 0
	w := fakeWeb(pages)
	raw := w.Raw
	w.Raw = func(u string) (int, []byte, error) { fetched++; return raw(u) }
	got, seen, err := tennessee(w, at, []string{"66-28-512"}, nil, true)
	if err != nil || len(got) != 0 || len(seen) != 1 || seen[0] != "114 pc 606" {
		t.Fatalf("first run: got=%+v seen=%v err=%v", got, seen, err)
	}
	if fetched > 40 {
		t.Errorf("the first run made %d requests; it closes in on the last chapter, it does not read them all", fetched)
	}
	pages[tnChapter(114, 607)] = "Tennessee Code Annotated, Section 66-28-512, is amended by deleting subsection (b)"
	pages[tnChapter(114, 609)] = "Tennessee Code Annotated, Section 4-1-1"
	got, seen, err = tennessee(fakeWeb(pages), at, []string{"66-28-512"}, seen, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Section != "66-28-512" || !strings.Contains(got[0].Act, "Public Chapter 607") || seen[0] != "114 pc 609" {
		t.Fatalf("got=%+v seen=%v; a gap of one number does not end the reading", got, seen)
	}
	// A new General Assembly with no chapter yet is not a failure.
	next := time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC)
	if got, seen, err = tennessee(fakeWeb(pages), next, []string{"66-28-512"}, seen, false); err != nil || len(got) != 0 {
		t.Fatalf("new assembly: got=%+v seen=%v err=%v", got, seen, err)
	}
	if _, _, err := tennessee(fakeWeb(nil), at, []string{"66-28-512"}, nil, false); err == nil {
		t.Fatal("a site that answers nothing was read as no change")
	}
}

type fakeStore struct {
	cited   map[string][]string
	watch   map[string]store.CodeWatch
	changes map[string][]store.CodeChange
	failed  map[string]string
}

func (f *fakeStore) CitedCodeSections(context.Context) (map[string][]string, error) {
	return f.cited, nil
}
func (f *fakeStore) CodeWatchOf(_ context.Context, u string) (store.CodeWatch, error) {
	return f.watch[u], nil
}
func (f *fakeStore) SaveCodeWatch(_ context.Context, u string, seen []string, ch []store.CodeChange) (int, error) {
	n := 0
	if f.watch[u].Watched {
		n = len(ch)
	}
	now := at
	f.watch[u] = store.CodeWatch{Watched: true, CheckedAt: &now, Seen: seen}
	f.changes[u] = append(f.changes[u], ch...)
	return n, nil
}
func (f *fakeStore) FailCodeWatch(_ context.Context, u, note string) error {
	f.failed[u] = note
	return nil
}

func TestRun_oneStateFailingDoesNotStopTheOthers(t *testing.T) {
	ms, tn := store.PersonReadCode("mississippi"), store.PersonReadCode("tennessee")
	db := &fakeStore{
		cited:   map[string][]string{ms: {"89-8-13"}, tn: {"66-28-512"}},
		watch:   map[string]store.CodeWatch{ms: {Watched: true}},
		changes: map[string][]store.CodeChange{}, failed: map[string]string{},
	}
	w := fakeWeb(map[string]string{
		"https://billstatus.ls.state.ms.us/perl/2025p_cs.pl?chapter=8&section=13&title=89": "not found",
		"https://billstatus.ls.state.ms.us/perl/2026p_cs.pl?chapter=8&section=13&title=89": `<MSRGROUP><MEASURE>SB1</MEASURE><MEASURELINK>documents/2026/pdf/SB1SG.pdf</MEASURELINK><ACTION>04/21 Approved by Governor</ACTION></MSRGROUP>`,
	})
	res, err := Run(context.Background(), db, w, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.States != 2 || res.Failed != 1 || res.New != 1 || res.Skipped != 2 {
		t.Fatalf("res = %+v", res)
	}
	if db.failed[tn] == "" || len(db.changes[ms]) != 1 || db.changes[ms][0].CodeURL != ms {
		t.Fatalf("failed=%v changes=%+v", db.failed, db.changes)
	}
}

// TestLive reads the four real sites. It runs only with CODEWATCH_LIVE=1.
func TestLive(t *testing.T) {
	if os.Getenv("CODEWATCH_LIVE") == "" {
		t.Skip("set CODEWATCH_LIVE=1 to read the legislatures' sites")
	}
	w := Web{Raw: drafting.FetchRaw, Text: drafting.TextOf}
	now := time.Now()
	// CODEWATCH_YEAR reads a past year, to see the readers find real acts.
	if y := os.Getenv("CODEWATCH_YEAR"); y != "" {
		var year int
		if _, err := fmt.Sscan(y, &year); err == nil {
			now = time.Date(year, 12, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	for _, c := range []struct {
		name  string
		read  reader
		cited []string
		seen  []string
		first bool
	}{
		{"mississippi", mississippi, []string{"89-8-3", "89-8-13", "89-8-19"}, nil, false},
		{"arkansas", arkansas, []string{"18-16-105", "18-17-704", "18-16-404"}, nil, false},
		{"georgia", georgia, []string{"44-7-13", "44-7-50"}, nil, true},
		{"tennessee", tennessee, []string{"66-28-512", "66-28-507"}, nil, true},
	} {
		got, seen, err := c.read(w, now, c.cited, c.seen, c.first)
		fmt.Printf("%s: err=%v seen=%d changes=%+v\n", c.name, err, len(seen), got)
		if len(seen) > 0 {
			fmt.Printf("   last seen: %s\n", seen[len(seen)-1])
		}
	}
}
