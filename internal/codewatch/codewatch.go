// Package codewatch watches the four legislatures whose code only a person
// can read (ADR-038 D7). No command may read the code, so nothing can see
// a section change there. What software can read is each legislature's own
// list of new acts. Every week this package reads those lists and records
// each act that names a code section one of our pages cites. The gate then
// puts a quote read before that act back to "to confirm".
//
// An act that names a section does not always change it. The cost of a
// false alarm is one more read by a person. The cost of a miss is a wrong
// page, so the readers here err toward naming too many.
package codewatch

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// Web is how the watcher reads the legislatures' sites. Raw returns a page
// as served. Text turns a served document (a PDF act, an HTML bill) into
// its words.
type Web struct {
	Raw  func(url string) (status int, body []byte, err error)
	Text func(body []byte) (string, error)
}

// doc fetches a document and returns its words. found is false when the
// site has no such document.
func (w Web) doc(u string) (text string, found bool, err error) {
	status, body, err := w.Raw(u)
	if err != nil {
		return "", false, err
	}
	if status < 200 || status > 299 {
		return "", false, nil
	}
	text, err = w.Text(body)
	return text, true, err
}

// Store is what the watcher needs from the database.
type Store interface {
	CitedCodeSections(ctx context.Context) (map[string][]string, error)
	CodeWatchOf(ctx context.Context, codeURL string) (store.CodeWatch, error)
	SaveCodeWatch(ctx context.Context, codeURL string, seen []string, changes []store.CodeChange) (int, error)
	FailCodeWatch(ctx context.Context, codeURL, note string) error
}

// reader finds, for one state, the acts that name any of the cited
// sections. seen is the acts read on earlier runs; it returns seen with
// this run's acts added. first is the first run for the state: nothing
// found then is ever held against a quote, so a reader that would have to
// read a whole session's acts only notes how far the session has got.
type reader func(w Web, now time.Time, cited, seen []string, first bool) (changes []store.CodeChange, nowSeen []string, err error)

var readers = map[string]reader{
	"arkansas":    arkansas,
	"georgia":     georgia,
	"mississippi": mississippi,
	"tennessee":   tennessee,
}

// Result counts one run.
type Result struct {
	States  int // states with a cited section
	New     int // acts newly found that name a cited section
	Failed  int // states whose list could not be read
	Skipped int // states with nothing cited
}

// Run reads each state's new acts once and records what it finds. A state
// whose list cannot be read is recorded as failed and the others still
// run; the returned error is nil unless the database fails.
func Run(ctx context.Context, db Store, w Web, now time.Time, logf func(string, ...any)) (Result, error) {
	var res Result
	if logf == nil {
		logf = func(string, ...any) {}
	}
	cited, err := db.CitedCodeSections(ctx)
	if err != nil {
		return res, err
	}
	places := make([]string, 0, len(readers))
	for place := range readers {
		places = append(places, place)
	}
	slices.Sort(places)
	for _, place := range places {
		codeURL := store.PersonReadCode(place)
		secs := cited[codeURL]
		if len(secs) == 0 {
			res.Skipped++
			continue
		}
		res.States++
		state, err := db.CodeWatchOf(ctx, codeURL)
		if err != nil {
			return res, err
		}
		changes, seen, err := readers[place](w, now, secs, state.Seen, !state.Watched)
		if err != nil {
			res.Failed++
			logf("⚠ %s: new acts could not be read: %v", place, err)
			if ferr := db.FailCodeWatch(ctx, codeURL, err.Error()); ferr != nil {
				return res, ferr
			}
			continue
		}
		for i := range changes {
			changes[i].CodeURL = codeURL
		}
		added, err := db.SaveCodeWatch(ctx, codeURL, seen, changes)
		if err != nil {
			return res, err
		}
		res.New += added
		switch {
		case !state.Watched:
			logf("%s: first read of the acts; %d cited section(s) watched from now", place, len(secs))
		case added > 0:
			logf("%s: %d new act(s) name a cited section; those quotes wait for a person's read", place, added)
		default:
			logf("%s: no new act names a cited section", place)
		}
	}
	return res, nil
}

func get(w Web, u string) (string, error) {
	status, body, err := w.Raw(u)
	if err != nil {
		return "", err
	}
	if status < 200 || status > 299 {
		return "", fmt.Errorf("%s: status %d", u, status)
	}
	return string(body), nil
}

// named returns the cited sections a text names.
func named(text string, cited []string) []string {
	var out []string
	for _, sec := range store.CodeSections(text) {
		if slices.Contains(cited, sec) && !slices.Contains(out, sec) {
			out = append(out, sec)
		}
	}
	return out
}

// ---- Mississippi ------------------------------------------------------------
//
// The legislature's bill status site answers one question directly: which
// measures of a session touch a code section, and what became of each.

var msGroup = regexp.MustCompile(`(?s)<MSRGROUP>.*?<MEASURE>\s*(.*?)\s*</MEASURE>.*?<MEASURELINK>\s*(.*?)\s*</MEASURELINK>.*?<ACTION>\s*(.*?)\s*</ACTION>.*?</MSRGROUP>`)

// msBecameLaw reports a last action that made the measure law.
func msBecameLaw(action string) bool {
	a := strings.ToLower(action)
	return strings.Contains(a, "approved by governor") || strings.Contains(a, "law w/o") || strings.Contains(a, "without governor")
}

func mississippi(w Web, now time.Time, cited, seen []string, _ bool) ([]store.CodeChange, []string, error) {
	var out []store.CodeChange
	// This year's session and last year's: a measure signed late in a
	// session is still found after the new year.
	for _, year := range []int{now.Year() - 1, now.Year()} {
		for _, sec := range cited {
			parts := strings.Split(sec, "-")
			if len(parts) != 3 {
				continue
			}
			base := fmt.Sprintf("https://billstatus.ls.state.ms.us/perl/%dp_cs.pl", year)
			page, err := get(w, base+"?"+url.Values{"title": {parts[0]}, "chapter": {parts[1]}, "section": {parts[2]}}.Encode())
			if err != nil {
				return nil, seen, err
			}
			for _, m := range msGroup.FindAllStringSubmatch(page, -1) {
				if !msBecameLaw(m[3]) {
					continue
				}
				link := m[2]
				if i := strings.Index(link, "documents/"); i >= 0 {
					link = "https://billstatus.ls.state.ms.us/" + link[i:]
				}
				out = append(out, store.CodeChange{Section: sec, Act: fmt.Sprintf("%s (%d)", strings.Join(strings.Fields(m[1]), " "), year), ActURL: link})
			}
		}
	}
	return out, seen, nil
}

// ---- Arkansas ---------------------------------------------------------------
//
// The General Assembly publishes, per session and per title of the code,
// a table of the code sections its acts amended.

var (
	arRow  = regexp.MustCompile(`(?s)Arkansas Code Number:</b>\s*([0-9][0-9.\-]*)(.*?)(?:role="row"|\z)`)
	arAct  = regexp.MustCompile(`href="(/Acts/FTPDocument[^"]+)"[^>]*>\s*(\d+)\s*</a>`)
	arLive = regexp.MustCompile(`Arkansas Code Number`)
)

// arSessions is the sessions a year can have: the regular one in an odd
// year, the fiscal one in an even year, and any special ones.
func arSessions(year int) []string {
	y := strconv.Itoa(year)
	return []string{y + "/" + y + "R", y + "/" + y + "F", y + "/" + y + "S1", y + "/" + y + "S2"}
}

func arkansas(w Web, now time.Time, cited, seen []string, _ bool) ([]store.CodeChange, []string, error) {
	titles := []string{}
	for _, sec := range cited {
		if t := strings.SplitN(sec, "-", 2)[0]; !slices.Contains(titles, t) {
			titles = append(titles, t)
		}
	}
	var out []store.CodeChange
	read := 0
	for _, session := range append(arSessions(now.Year()-1), arSessions(now.Year())...) {
		year := session[:4]
		for _, title := range titles {
			page, err := get(w, "https://arkleg.state.ar.us/Acts/CodeSection?"+url.Values{"section": {title}, "ddBienniumSession": {session}}.Encode())
			if err != nil {
				// A session that was never held has no table.
				continue
			}
			read++
			if !arLive.MatchString(page) {
				continue
			}
			for _, m := range arRow.FindAllStringSubmatch(page, -1) {
				secs := named(m[1], cited)
				if len(secs) == 0 {
					continue
				}
				act := arAct.FindStringSubmatch(m[2])
				if act == nil {
					continue
				}
				out = append(out, store.CodeChange{Section: secs[0], Act: fmt.Sprintf("Act %s of %s (%s)", act[2], year, session[5:]),
					ActURL: "https://arkleg.state.ar.us" + html.UnescapeString(act[1])})
			}
		}
	}
	if read == 0 {
		return nil, seen, fmt.Errorf("no session table of %d or %d could be read on arkleg.state.ar.us", now.Year()-1, now.Year())
	}
	return out, seen, nil
}

// ---- Georgia ----------------------------------------------------------------
//
// The governor's office lists every bill signed in a year, with the text
// as signed. Each new one is read for the code sections it names.

var gaBill = regexp.MustCompile(`href="(/document/(\d{4})-signed-legislation/([a-z]+-\d+)/download)"`)

func georgia(w Web, now time.Time, cited, seen []string, first bool) ([]store.CodeChange, []string, error) {
	page, err := get(w, fmt.Sprintf("https://gov.georgia.gov/executive-action/legislation/signed-legislation/%d", now.Year()))
	if err != nil {
		return nil, seen, err
	}
	year := strconv.Itoa(now.Year())
	// Only this year's bills are remembered.
	seen = slices.DeleteFunc(slices.Clone(seen), func(id string) bool { return !strings.HasPrefix(id, year+" ") })
	var out []store.CodeChange
	for _, m := range gaBill.FindAllStringSubmatch(page, -1) {
		id := m[2] + " " + m[3]
		if slices.Contains(seen, id) {
			continue
		}
		if first {
			seen = append(seen, id)
			continue
		}
		link := "https://gov.georgia.gov" + m[1]
		text, found, err := w.doc(link)
		if err != nil || !found {
			// Left unseen, so the next run tries it again.
			continue
		}
		seen = append(seen, id)
		for _, sec := range named(text, cited) {
			out = append(out, store.CodeChange{Section: sec, Act: strings.ToUpper(strings.Replace(m[3], "-", " ", 1)) + " (" + m[2] + ")", ActURL: link})
		}
	}
	return out, seen, nil
}

// ---- Tennessee --------------------------------------------------------------
//
// The Secretary of State publishes each public chapter of a General
// Assembly as a numbered PDF. New numbers are read in order until several
// in a row are missing.

// tnAssembly is the General Assembly sitting in a year: the 114th sat in
// 2025 and 2026.
func tnAssembly(year int) int { return 114 + (year-2025)/2 }

// tnGap is how many missing chapters in a row end the reading.
const tnGap = 5

func tnChapter(ga, n int) string {
	return fmt.Sprintf("https://publications.tnsosfiles.com/acts/%d/pub/pc%04d.pdf", ga, n)
}

func tennessee(w Web, now time.Time, cited, seen []string, first bool) ([]store.CodeChange, []string, error) {
	ga := tnAssembly(now.Year())
	prefix := strconv.Itoa(ga) + " pc "
	exists := func(ga, n int) (bool, error) {
		status, _, err := w.Raw(tnChapter(ga, n))
		return err == nil && status >= 200 && status <= 299, err
	}
	last := 0
	for _, s := range seen {
		if n, err := strconv.Atoi(strings.TrimPrefix(s, prefix)); err == nil && strings.HasPrefix(s, prefix) && n > last {
			last = n
		}
	}
	if first {
		// Find how far the session has got without reading every chapter:
		// double until a chapter is missing, then close in.
		ok, err := exists(ga, 1)
		if err != nil {
			return nil, seen, err
		}
		if !ok {
			return nil, seen, tnNothingYet(exists, ga)
		}
		lo, hi := 1, 2
		for {
			ok, err := exists(ga, hi)
			if err != nil {
				return nil, seen, err
			}
			if !ok {
				break
			}
			lo, hi = hi, hi*2
		}
		for hi-lo > 1 {
			mid := (lo + hi) / 2
			ok, err := exists(ga, mid)
			if err != nil {
				return nil, seen, err
			}
			if ok {
				lo = mid
			} else {
				hi = mid
			}
		}
		last = lo
	}
	var out []store.CodeChange
	missing := 0
	for n := last + 1; missing < tnGap; n++ {
		link := tnChapter(ga, n)
		text, found, err := w.doc(link)
		if err != nil {
			return nil, seen, fmt.Errorf("public chapter %d: %w", n, err)
		}
		if !found {
			missing++
			continue
		}
		missing, last = 0, n
		for _, sec := range named(text, cited) {
			out = append(out, store.CodeChange{Section: sec, Act: fmt.Sprintf("Public Chapter %d of the %dth General Assembly", n, ga), ActURL: link})
		}
	}
	if last == 0 {
		if err := tnNothingYet(exists, ga); err != nil {
			return nil, seen, err
		}
		return nil, nil, nil
	}
	// Only the high-water mark is kept: chapters are numbered in order.
	return out, []string{prefix + strconv.Itoa(last)}, nil
}

// tnNothingYet tells a new General Assembly with no chapter yet from a site
// that is not answering: the first chapter of the one before must be there.
func tnNothingYet(exists func(ga, n int) (bool, error), ga int) error {
	ok, err := exists(ga-1, 1)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the public chapters of the %dth and %dth General Assembly could not be read", ga, ga-1)
	}
	return nil
}
