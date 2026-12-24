package store

import (
	"fmt"
	"github.com/nazanindev/defensiverenting/internal/voice"
	"slices"
	"strings"
	"testing"
)

func auditCodes(fs []AuditFinding) map[string]int {
	out := map[string]int{}
	for _, f := range fs {
		out[f.Code]++
	}
	return out
}

func TestPageAuditChecks(t *testing.T) {
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example/1", Locator: "§ 1", Quote: "q", Checked: true}}
	in := AuditInput{
		Language: "en", PageKind: "playbook", Place: "Ohio", Title: "Facing Eviction in Ohio: What Can I Do?",
		Stages: []string{"The notice", "Going to court"},
		Statements: []AuditStatement{
			{Key: "k1", Stage: "Going to court", Citations: law,
				Body: "In Ohio, your landlord must give you a written notice. You have 3 days to move out."},
			{Key: "k2", Stage: "The notice", Citations: law,
				Body: "Go to your hearing. The court clerk can tell you the date. See section 1923.04 for more."},
			{Key: "k3", Stage: "", Citations: law,
				Body: "You can hold back your rent. If a court later disagrees, you can owe the rent and face eviction. Get legal help first."},
		},
		Notes: []AuditNote{
			{Slug: "inspector-may-condemn", Kind: "page_note", Warns: "condemn"},
			{Slug: "withhold-risk-evict", Kind: "page_note", Warns: "evict", StatementKey: "k1"},
		},
	}
	got := auditCodes(PageAuditChecks(in))
	for _, code := range []string{
		"place-in-statement",   // "In Ohio,"
		"deadline-shape",       // 3 days, counted from nothing
		"stage-order",          // The notice after Going to court
		"unstaged",             // k3
		"section-number",       // section 1923.04
		"warning-in-statement", // the evict sentence in k3
		"note-orphan",          // nothing needs the condemn note
		"note-misplaced",       // the evict note sits under k1, k3 needs it
	} {
		if got[code] == 0 {
			t.Errorf("want a %s finding, got %v", code, got)
		}
	}
	if got["first-step"] != 0 {
		t.Errorf("k2 tells a step; got first-step: %v", got)
	}
}

func TestPageAuditChecksClean(t *testing.T) {
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example/1", Locator: "§ 1", Quote: "q", Checked: true}}
	in := AuditInput{
		Language: "en", PageKind: "playbook", Place: "Ohio", Title: "Facing Eviction in Ohio: What Can I Do?",
		Stages: []string{"The notice"},
		Statements: []AuditStatement{{Key: "k1", Stage: "The notice", Citations: law,
			Body: "You have 3 days after you get the notice to pay the rent. Go to your hearing at the court if your landlord files a case."}},
	}
	for _, f := range PageAuditChecks(in) {
		if !f.Hint {
			t.Errorf("clean page failed %s: %s", f.Code, f.Detail)
		}
	}
}

func TestPageAuditTips(t *testing.T) {
	shape := &TopicShape{
		Advice: []ShapeAdvice{
			{Slug: "answer-court-papers", Kind: "tip", Use: "every_page"},
			{Slug: "inspector-may-condemn", Kind: "page_note", Use: "never"},
		},
		Questions: []ShapeQuestion{
			{Slug: "late-rent-notice", Stage: "The notice"},
			{Slug: "eviction-court-process", Stage: "Going to court"},
			{Slug: "default-judgment", Stage: "Going to court"},
			{Slug: "answer-the-case", Stage: "Going to court"},
		},
	}
	shape.Scope.TitlePattern = "Facing Eviction in {Place}: What Can I Do?"
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 4
	shape.Size.Extras = []ShapeQuestion{{Slug: "retaliation-protection", NeverCut: true}}
	in := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape,
		Place: "Ohio", Title: "Facing Eviction in Ohio: What Can I Do?",
		Statements: []AuditStatement{
			{Key: "a", Concept: "late-rent-notice", Body: "Pay all the rent you owe within 7 days after the notice."},
			{Key: "b", Concept: "eviction-court-process", Body: "Go to the hearing. You can file a written answer with the court."},
			{Key: "c", Concept: "retaliation", Body: "A court can order your landlord to pay you 2 months of rent."},
		},
		Notes: []AuditNote{
			{Slug: "keep-a-record", Kind: "tip", StatementKey: "b"},
			{Slug: "ask-for-a-receipt", Kind: "tip", StatementKey: "a"},
		},
	}
	got := map[string]int{}
	for _, f := range PageAuditChecks(in) {
		got[f.Code]++
	}
	for _, code := range []string{"tip-misplaced", "tip-missing", "warning-missing"} {
		if got[code] != 1 {
			t.Errorf("%s: got %d findings, want 1 (all: %v)", code, got[code], got)
		}
	}
	in.Notes = []AuditNote{
		{Slug: "answer-court-papers", Kind: "tip", StatementKey: "b"},
		{Slug: "ask-for-a-receipt", Kind: "tip", StatementKey: "a"},
		{Slug: "award-win-and-pays", Kind: "page_note", Warns: "award", StatementKey: "c"},
	}
	for _, f := range PageAuditChecks(in) {
		if f.Group == AuditWarnings {
			t.Errorf("clean page: unexpected %s: %s", f.Code, f.Detail)
		}
	}
	// Two tips that both fit one statement are fine.
	in.Statements[1].Body = "Go to the hearing. Your landlord may agree to a payment plan there."
	in.Notes = append(in.Notes, AuditNote{Slug: "plan-in-writing", Kind: "tip", StatementKey: "b"})
	for _, f := range PageAuditChecks(in) {
		if f.Group == AuditWarnings {
			t.Errorf("two fitting tips: unexpected %s: %s", f.Code, f.Detail)
		}
	}
	// The shape: a tip the topic never uses, a wrong title, too many extras,
	// a must answer under the wrong stage, and a long statement. A long
	// never-cut defense is a hint.
	long := strings.Repeat("word ", 80)
	sh := in
	sh.Title = "Eviction in Ohio"
	sh.Notes = append(slices.Clone(in.Notes), AuditNote{Slug: "inspector-may-condemn", Kind: "page_note", Warns: "condemn"})
	sh.Statements = append(slices.Clone(in.Statements),
		AuditStatement{Key: "x1", Body: "You can ask for help."}, AuditStatement{Key: "x2", Body: "You can ask for help."},
		AuditStatement{Key: "x3", Body: "You can ask for help."}, AuditStatement{Key: "x4", Body: "You can ask for help."},
		AuditStatement{Key: "x5", Concept: "retaliation-protection", Body: "You can " + long},
		AuditStatement{Key: "x6", Concept: "default-judgment", Stage: "The notice", Body: "You can " + long})
	codes := map[string]int{}
	hints := map[string]int{}
	for _, f := range PageAuditChecks(sh) {
		if f.Hint {
			hints[f.Code]++
		} else {
			codes[f.Code]++
		}
	}
	for _, code := range []string{"advice-not-used", "title-pattern", "over-extras", "question-stage", "statement-over-words"} {
		if codes[code] != 1 {
			t.Errorf("shape: %s: got %d, want 1 (fails %v, hints %v)", code, codes[code], codes, hints)
		}
	}
	if hints["statement-over-words"] != 1 {
		t.Errorf("shape: a long never-cut defense should be a hint (hints %v)", hints)
	}
	if got := len(PageShapeChecks(sh, PartScope)); got != 2 {
		t.Errorf("scope part: got %d findings, want 2 (title pattern, not a question)", got)
	}
	// The court papers tip never sits under the missed-court statement, and
	// sits under the answer statement when the page has one.
	in.Statements = append(in.Statements,
		AuditStatement{Key: "d", Concept: "default-judgment", Body: "If you miss the hearing, the court can rule for your landlord."},
		AuditStatement{Key: "e", Concept: "answer-the-case", Body: "File a written answer within 5 days."})
	for key, want := range map[string]int{"d": 1, "b": 1, "e": 0} {
		in.Notes[0].StatementKey = key
		n := 0
		for _, f := range PageAuditChecks(in) {
			if f.Code == "tip-misplaced" {
				n++
			}
		}
		if n != want {
			t.Errorf("court papers tip under %s: got %d tip-misplaced, want %d", key, n, want)
		}
	}
}

// A named extra the topic never cuts is not one of the open places, and a
// note that goes with one question is carried under its statement.
func TestPageAuditNamedExtrasAndNeededNote(t *testing.T) {
	shape := &TopicShape{
		Advice:    []ShapeAdvice{{Slug: "sue-in-small-claims", Kind: "page_note", Use: "where_it_fits"}},
		Questions: []ShapeQuestion{{Slug: "deduction-itemization", Stage: "After you move out"}},
	}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 1
	shape.Size.Extras = []ShapeQuestion{{Slug: "lease-buyout", NeverCut: true}}
	in := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape,
		Statements: []AuditStatement{
			{Key: "a", Body: "Tell your landlord in writing when you want to leave."},
			{Key: "b", Concept: "lease-buyout", Body: "You can ask your landlord to end the lease early for a payment."},
			{Key: "c", Concept: "deduction-itemization", Stage: "After you move out", Body: "Your landlord can take unpaid rent out of your deposit."},
		},
	}
	count := func(in AuditInput) map[string]int {
		got := map[string]int{}
		for _, f := range PageAuditChecks(in) {
			if !f.Hint {
				got[f.Code]++
			}
		}
		return got
	}
	got := count(in)
	if got["over-extras"] != 0 {
		t.Errorf("one open extra and one never-cut extra: over-extras = %d, want 0", got["over-extras"])
	}
	if got["tip-missing"] != 1 {
		t.Errorf("the deposit statement with no note: tip-missing = %d, want 1 (%v)", got["tip-missing"], got)
	}
	// A second statement on the never-cut question takes an open place.
	two := in
	two.Statements = append(slices.Clone(in.Statements), AuditStatement{Key: "d", Concept: "lease-buyout", Body: "Get the agreement in writing."})
	if got := count(two); got["over-extras"] != 1 {
		t.Errorf("a second buyout statement: over-extras = %d, want 1", got["over-extras"])
	}
	// The note under the wrong statement, then at the top, then in place.
	in.Notes = []AuditNote{{Slug: "sue-in-small-claims", Kind: "page_note", StatementKey: "a"}}
	if got := count(in); got["tip-misplaced"] != 1 || got["tip-missing"] != 0 {
		t.Errorf("note under the wrong statement: %v", got)
	}
	in.Notes[0].StatementKey = ""
	if got := count(in); got["tip-misplaced"] != 1 {
		t.Errorf("note at the top: %v", got)
	}
	in.Notes[0].StatementKey = "c"
	if got := count(in); got["tip-misplaced"] != 0 || got["tip-missing"] != 0 {
		t.Errorf("note in place: %v", got)
	}
	// A page with no deposit statement is not asked for the note.
	none := in
	none.Notes = nil
	none.Statements = in.Statements[:2]
	if got := count(none); got["tip-missing"] != 0 {
		t.Errorf("no deposit statement: tip-missing = %d, want 0", got["tip-missing"])
	}
}

// A warning sits under the first statement that names its step. When no
// statement names it, it sits at the top.
func TestPageAuditWhereAWarningSits(t *testing.T) {
	shape := &TopicShape{Advice: []ShapeAdvice{
		{Slug: "inspector-may-condemn", Kind: "page_note", Use: "every_page"},
		{Slug: "leave-owe-short", Kind: "page_note", Use: "where_it_fits"},
		{Slug: "leave-court-may-disagree", Kind: "page_note", Use: "where_it_fits"},
	}}
	in := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape,
		Statements: []AuditStatement{
			{Key: "a", Body: "Send your landlord a written notice that says what is wrong."},
			{Key: "b", Body: "If they do not fix it and you are current on rent, you may end your lease."},
		},
	}
	if w := voice.NeedsWarning("en", in.Statements[1].Body); w != "owe" {
		t.Fatalf("the statement that ends the lease needs %q, want owe", w)
	}
	misplaced := func(notes ...AuditNote) []string {
		in.Notes = notes
		var out []string
		for _, f := range PageAuditChecks(in) {
			if f.Code == "note-misplaced" {
				out = append(out, f.Detail)
			}
		}
		return out
	}
	owe := AuditNote{Slug: "leave-owe-short", Kind: "page_note", Warns: "owe"}
	court := AuditNote{Slug: "leave-court-may-disagree", Kind: "page_note"}
	inspector := AuditNote{Slug: "inspector-may-condemn", Kind: "page_note", Warns: "condemn"}
	under := func(n AuditNote, key string) AuditNote { n.StatementKey = key; return n }

	// As the pages were: the rent warning at the top, the inspector
	// warning under a statement that names no inspector.
	got := misplaced(owe, court, under(inspector, "b"))
	if len(got) != 2 || !strings.Contains(strings.Join(got, " "), "under statement 2") || !strings.Contains(strings.Join(got, " "), "to the top") {
		t.Errorf("old placement: %v; want the rent warning sent under statement 2 and the inspector warning to the top", got)
	}
	// The rent warning moved alone: the line read with it is now apart.
	if got := misplaced(under(owe, "b"), court, inspector); len(got) != 1 || !strings.Contains(got[0], "read together") {
		t.Errorf("the pair split: %v", got)
	}
	if got := misplaced(under(owe, "b"), under(court, "b"), inspector); len(got) != 0 {
		t.Errorf("in place: %v", got)
	}
	// No statement names the step: the top is right.
	in.Statements = in.Statements[:1]
	if got := misplaced(inspector); len(got) != 0 {
		t.Errorf("nothing names the step, note at the top: %v", got)
	}
}

// Where two searches found no law and the state's own guide answers, a
// statement may rest on the guide, with the site's note under it.
func TestPageAuditGuideWhereNoLaw(t *testing.T) {
	guide := []QualityCitation{{SourceKind: "gov_guidance", URL: "https://courts.example.gov/guide.pdf", Quote: "the landlord has a duty to re-rent the place as soon as possible", Checked: true}}
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example.gov/1", Locator: "§ 1", Quote: "the landlord shall return the deposit", Checked: true}}
	in := AuditInput{
		Language: "en", PageKind: "situation",
		Guide: map[string]string{"duty-to-mitigate": "the state courts' guide"},
		Statements: []AuditStatement{
			{Key: "a", Concept: "duty-to-mitigate", Body: "The state courts' guide for renters says your landlord must try to rent the home again as soon as possible.", Citations: guide},
			{Key: "b", Concept: "deposit-return-deadline", Body: "Your landlord must return your deposit.", Citations: law},
		},
	}
	count := func(in AuditInput) map[string]int {
		got := map[string]int{}
		for _, f := range PageAuditChecks(in) {
			if !f.Hint {
				got[f.Code]++
			}
		}
		return got
	}
	if got := count(in); got["below-tier"] != 1 {
		t.Fatalf("a guide-only rule with no note: below-tier = %d, want 1 (%v)", got["below-tier"], got)
	}
	in.Notes = []AuditNote{{Slug: NoLawGuideNote, Kind: "page_note", StatementKey: "a"}}
	if got := count(in); got["below-tier"] != 0 || got["note-misplaced"] != 0 {
		t.Errorf("the note under the guide statement: %v", got)
	}
	// The note does not excuse a statement with no record behind it.
	none := in
	none.Guide = nil
	if got := count(none); got["below-tier"] != 1 || got["note-misplaced"] != 1 {
		t.Errorf("no record of two searches: %v", got)
	}
	// It sits under no other statement, and not at the top.
	in.Notes[0].StatementKey = "b"
	if got := count(in); got["note-misplaced"] != 1 || got["below-tier"] != 1 {
		t.Errorf("the note under a statement that cites the law: %v", got)
	}
	in.Notes[0].StatementKey = ""
	if got := count(in); got["note-misplaced"] != 1 {
		t.Errorf("the note at the top: %v", got)
	}
}

// Where no law answers a question directly, the page carries the site's
// note for that question: under the statement on what the law does give,
// and no note when the page has none.
func TestPageAuditNoLawNotes(t *testing.T) {
	shape := &TopicShape{Advice: []ShapeAdvice{
		{Slug: "no-law-unsafe-home", Kind: "page_note", Use: "where_it_fits"},
		{Slug: "no-law-new-renter", Kind: "page_note", Use: "where_it_fits"},
	}}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 3
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example.gov/6-320", Locator: "§ 6-320", Quote: "the tenant may proceed to commence an action for damages", Checked: true}}
	count := func(in AuditInput) map[string]int {
		got := map[string]int{}
		for _, f := range PageAuditChecks(in) {
			if !f.Hint {
				got[f.Code]++
			}
		}
		return got
	}
	// Nothing near: the record is filed and the page carries no note. A
	// "no law found" note sits only under a statement.
	none := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape,
		NoLaw:      map[string]bool{"duty-to-mitigate": true},
		Statements: []AuditStatement{{Key: "a", Concept: "deposit-return-deadline", Body: "Your landlord must return your deposit.", Citations: law}},
	}
	if got := count(none); got["tip-missing"] != 0 || got["note-misplaced"] != 0 {
		t.Fatalf("a no-law record and no note: %v", got)
	}
	none.Notes = []AuditNote{{Slug: "no-law-new-renter", Kind: "page_note"}}
	if got := count(none); got["note-misplaced"] != 1 {
		t.Errorf("the note at the top with no statement: %v", got)
	}
	none.Notes[0].StatementKey = "a"
	if got := count(none); got["note-misplaced"] != 1 {
		t.Errorf("the note under a statement on another question: %v", got)
	}
	// Something near: a statement on what the law gives, the note under it.
	near := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape,
		Guide: map[string]string{"constructive-eviction": "the repair statute"},
		Statements: []AuditStatement{
			{Key: "a", Concept: "deposit-return-deadline", Body: "Your landlord must return your deposit.", Citations: law},
			{Key: "b", Concept: "constructive-eviction", Body: "If your home is unsafe, give your landlord a written notice that lists each problem. The law gives your landlord 3 days to fix them. After that you may sue.", Citations: law},
		},
	}
	if got := count(near); got["tip-missing"] != 1 {
		t.Fatalf("a statement on what the law gives and no note: %v", got)
	}
	near.Notes = []AuditNote{{Slug: "no-law-unsafe-home", Kind: "page_note", StatementKey: "b"}}
	if got := count(near); got["tip-missing"] != 0 || got["note-misplaced"] != 0 {
		t.Errorf("the note under that statement: %v", got)
	}
	near.Notes[0].StatementKey = ""
	if got := count(near); got["note-misplaced"] != 1 {
		t.Errorf("the note at the top when a statement is there for it: %v", got)
	}
	// No record of two searches: the note has no place on the page.
	near.Guide = nil
	if got := count(near); got["note-misplaced"] != 1 {
		t.Errorf("the note with no record behind it: %v", got)
	}
}

// Taking a warning out of a statement is kept even when the rest then
// reads too hard. Any other new failure still discards the change.
func TestJudgeWarningOutLeavesHardWords(t *testing.T) {
	warn := AuditFinding{Group: AuditWarnings, Code: "warning-in-statement", Stmt: 2, Key: "k2", Detail: "statement 2 says a warning as a sentence"}
	hard := AuditFinding{Group: AuditVoice, Code: "plainness", Stmt: 2, Key: "k2", Detail: "statement 2 reads too hard (6.6)"}
	voiceHard := AuditFinding{Group: AuditVoice, Code: "voice", Stmt: 2, Key: "k2", Detail: "statement 2: reads too hard (Dale-Chall 6.6, must be under 6.5)"}
	other := AuditFinding{Group: AuditVoice, Code: "voice", Stmt: 3, Key: "k3", Detail: "statement 3: uses an em dash"}
	c := Change{Check: "warning-in-statement", CheckKey: "k2", Moves: []Move{{Kind: MoveWords, Key: "k2"}}}
	if why := judge(c, []AuditFinding{warn}, []AuditFinding{hard, voiceHard}); why != "" {
		t.Errorf("the warning left and the rest reads too hard: %q, want kept", why)
	}
	if why := judge(c, []AuditFinding{warn}, []AuditFinding{hard, other}); why == "" {
		t.Error("a new failure on another statement was kept")
	}
	plain := Change{Check: "voice", CheckKey: "k2", Moves: []Move{{Kind: MoveWords, Key: "k2"}}}
	if why := judge(plain, []AuditFinding{warn}, []AuditFinding{warn, hard}); why == "" {
		t.Error("a wording change that makes a statement harder was kept")
	}
}

// A rewrite to the law may bring a number the statute writes as an ordinal.
func TestNumberOrdinals(t *testing.T) {
	if numberOrdinals["40"] != "fortieth" || numberWords["40"] != "forty" {
		t.Errorf("40 = %q, %q", numberWords["40"], numberOrdinals["40"])
	}
}

// The special protections section holds MaxSpecial statements at most, and
// each section that answers a must question gives the renter something to
// do.
func TestPageAuditSpecialCapAndSectionStep(t *testing.T) {
	shape := &TopicShape{Questions: []ShapeQuestion{
		{Slug: "constructive-eviction", Stage: "When you can leave early"},
		{Slug: "early-termination-rights", Stage: StageSpecial},
	}}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 3
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example.gov/1", Locator: "§ 1", Quote: "the tenant may terminate the rental agreement", Checked: true}}
	in := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape,
		Statements: []AuditStatement{
			{Key: "a", Concept: "constructive-eviction", Stage: "When you can leave early", Body: "Your lease can stop counting when the home is unsafe.", Citations: law},
		},
	}
	for i := 0; i < MaxSpecial+1; i++ {
		in.Statements = append(in.Statements, AuditStatement{Key: fmt.Sprintf("s%d", i), Concept: "early-termination-rights", Stage: StageSpecial,
			Body: "Send your landlord a written notice with a copy of the court order.", Citations: law})
	}
	count := func(in AuditInput) map[string]int {
		got := map[string]int{}
		for _, f := range PageAuditChecks(in) {
			if !f.Hint {
				got[f.Code]++
			}
		}
		return got
	}
	got := count(in)
	if got["over-special"] != 1 {
		t.Errorf("%d special statements: over-special = %d, want 1", MaxSpecial+1, got["over-special"])
	}
	if got["section-no-step"] != 1 {
		t.Errorf("a section with no step and no tip: section-no-step = %d, want 1 (%v)", got["section-no-step"], got)
	}
	// At the cap the section passes. A tip is not a step where the
	// question is whether the renter may leave.
	in.Statements = in.Statements[:len(in.Statements)-1]
	in.Notes = []AuditNote{{Slug: "write-down-the-problem", Kind: "tip", StatementKey: "a"}}
	if got := count(in); got["over-special"] != 0 || got["section-no-step"] != 1 {
		t.Errorf("at the cap with a tip: %v", got)
	}
	// On another question's section a tip is enough.
	other := in
	other.Shape = &TopicShape{Questions: []ShapeQuestion{{Slug: "duty-to-mitigate", Stage: "When you can leave early"}}}
	other.Shape.Size = shape.Size
	if got := count(other); got["section-no-step"] != 0 {
		t.Errorf("a tip under a statement on another question: %v", got)
	}
	// A special protections statement may run to MaxSpecialWords.
	long := in
	long.Statements = slices.Clone(in.Statements)
	long.Statements[1].Body = strings.Repeat("Send your landlord a written notice. ", 16)
	if got := count(long); got["statement-over-words"] != 0 {
		t.Errorf("a %d-word special statement: %v", len(strings.Fields(long.Statements[1].Body)), got)
	}
	long.Statements[0].Body = strings.Repeat("Send your landlord a written notice. ", 16)
	if got := count(long); got["statement-over-words"] != 1 {
		t.Errorf("a long statement outside the section: %v", got)
	}
	// A step in the statement's own words passes too.
	in.Notes = nil
	in.Statements[0].Body = "If the home is unsafe, send your landlord a written notice that says what is wrong."
	if got := count(in); got["section-no-step"] != 0 {
		t.Errorf("a statement that gives a step: %v", got)
	}
}

// The plain-layout word cap gives a special protections statement the same
// room the shape does.
func TestPageAuditSpecialStatementMayRunLong(t *testing.T) {
	shape := &TopicShape{Questions: []ShapeQuestion{{Slug: "early-termination-rights", Stage: StageSpecial}}}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 3
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example.gov/1", Locator: "§ 1", Quote: "the tenant may terminate the rental agreement", Checked: true}}
	body := strings.TrimSpace(strings.Repeat("Send your landlord a written notice. ", 16))
	runs := func(stage string) int {
		in := AuditInput{Language: "en", PageKind: "situation", Plain: true, Shape: shape,
			Statements: []AuditStatement{{Key: "a", Concept: "early-termination-rights", Stage: stage, Body: body, Citations: law}}}
		n := 0
		for _, f := range PageAuditChecks(in) {
			if strings.Contains(f.Detail, "words") && (f.Code == "voice" || f.Code == "statement-over-words") {
				n++
			}
		}
		return n
	}
	if n := runs(StageSpecial); n != 0 {
		t.Errorf("a 96-word special protections statement: %d word-cap failures, want 0", n)
	}
	if n := runs("How to leave"); n == 0 {
		t.Error("a 96-word statement outside the section passed the word caps")
	}
}

// A rule whose strongest source is a court ruling says a court said it, with
// or without a legal aid page beside the ruling. A government guide beside
// the ruling carries the statement, so it is left alone too. A worked example, a ruling
// beside a statute, and a ruling cited because it quotes the statute are left
// alone.
func TestPageAuditRulingSaysSo(t *testing.T) {
	ruling := []QualityCitation{{SourceKind: "court_ruling", URL: "https://cases.example.gov/1", Locator: "74 N.J. 446 (1977)", Quote: "the landlord must make reasonable efforts to re-let", Checked: true}}
	law := QualityCitation{SourceKind: "statute", URL: "https://law.example.gov/1", Locator: "§ 1", Quote: "the landlord shall re-let", Checked: true}
	via := []QualityCitation{{SourceKind: "court_ruling", URL: "https://cases.example.gov/2", Locator: "quoting IC 32-31-3-12(a)", Quote: "the landlord shall return the deposit", Checked: true}}
	aid := QualityCitation{SourceKind: "nonprofit", URL: "https://legalaid.example.org/1", Locator: "You Leave", Quote: "the law requires the landlord to make a reasonable effort", Checked: true}
	in := AuditInput{
		Language: "en", PageKind: "situation",
		Statements: []AuditStatement{
			{Key: "a", Body: "Your landlord must try to rent the home again.", Citations: ruling},
			{Key: "b", Body: "A court said your landlord must try to rent the home again.", Citations: ruling},
			{Key: "c", Body: "For example, say you have 4 months left at $1,000 a month. You may owe about $2,000.", Citations: ruling},
			{Key: "d", Body: "Your landlord must try to rent the home again soon.", Citations: append(slices.Clone(ruling), law)},
			{Key: "e", Body: "Your landlord must return your deposit.", Citations: via},
			{Key: "f", Body: "Say you leave 6 months early at $1,000 a month. You may owe about $2,000.", Citations: ruling},
			{Key: "g", Body: "Your landlord must make a reasonable effort to find a new renter.", Citations: append(slices.Clone(ruling), aid)},
			{Key: "h", Body: "Your landlord must return what is left of your deposit.", Citations: append(slices.Clone(via), aid)},
			{Key: "j", Body: "Send a written repair request. File a complaint with the agency if it is not fixed.", Citations: append(slices.Clone(ruling), QualityCitation{SourceKind: "gov_guidance", URL: "https://agency.example.gov/1", Locator: "How To Report", Quote: "File a complaint", Checked: true})},
			{Key: "i", Body: "Your landlord must return your deposit less what you owe.", Citations: append(slices.Clone(via), ruling...)},
		},
		Notes: []AuditNote{{Slug: "money-example", Kind: "tip", StatementKey: "f"}},
	}
	var at []int
	for _, f := range PageAuditChecks(in) {
		if f.Code == "ruling-unsaid" {
			at = append(at, f.Stmt)
		}
	}
	if !slices.Equal(at, []int{1, 7}) {
		t.Fatalf("ruling-unsaid on statements %v, want 1 and 7", at)
	}
}

// The note on what a renter owes sits under the statement that says what
// they owe, not under one that only says the landlord must rent the home
// again. With no such statement the page does not carry it.
func TestPageAuditOweNoteSitsWhereThePageSaysOwe(t *testing.T) {
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example.gov/1", Locator: "§ 1", Quote: "q", Checked: true}}
	in := AuditInput{
		Language: "en", PageKind: "situation",
		Shape: &TopicShape{Advice: []ShapeAdvice{{Slug: "owe-court-decides", Use: "where_it_fits"}}},
		Statements: []AuditStatement{
			{Key: "a", Stage: "If you leave", Body: "If you leave early, you may owe rent for the rest of the lease.", Citations: law},
			{Key: "b", Stage: "If you leave", Concept: "duty-to-mitigate", Body: "Your landlord must make reasonable efforts to rent the home again.", Citations: law},
			{Key: "c", Stage: "After you move out", Body: "You owe nothing for normal wear.", Citations: law},
		},
	}
	find := func(in AuditInput, code string) string {
		for _, f := range PageAuditChecks(in) {
			if f.Code == code && strings.Contains(f.Detail, "owe-court-decides") {
				return f.Detail
			}
		}
		return ""
	}
	if d := find(in, "tip-missing"); !strings.Contains(d, "under statement 1") {
		t.Fatalf("missing note: %q, want it under statement 1", d)
	}
	in.Notes = []AuditNote{{Slug: "owe-court-decides", Kind: "page_note", StatementKey: "b"}}
	if d := find(in, "tip-misplaced"); !strings.Contains(d, "under statement 1") {
		t.Fatalf("note under the re-rent statement: %q, want a move to statement 1", d)
	}
	in.Notes[0].StatementKey = "a"
	if d := find(in, "tip-misplaced") + find(in, "tip-missing"); d != "" {
		t.Fatalf("note under the statement on what you owe: %q", d)
	}
	// No statement in the section says what the renter owes.
	in.Statements[0].Body = "If you leave early, your lease ends when a new renter moves in."
	if d := find(in, "tip-misplaced"); !strings.Contains(d, "remove it") {
		t.Fatalf("note with nothing to sit under: %q, want remove", d)
	}
	in.Notes = nil
	if d := find(in, "tip-missing"); d != "" {
		t.Fatalf("no statement on what you owe, and the note is asked for: %q", d)
	}
}

// What a page needs from a person: the hold's own label, a question for a
// stuck page, a person's read for a set-aside state, and a live page that
// fails leads them all. A page the loop is working, or a ready one, needs
// nothing.
func TestNeedOf(t *testing.T) {
	page := func(place, status, state string, fails int) TopicPage {
		return TopicPage{AuditRow: AuditRow{PageID: 1, PlaceSlug: place, Status: status}, State: state, Fails: fails}
	}
	held := page("alabama", "draft", PageHeld, 1)
	held.Action, held.Why = NeedReadLaw, "Open the section."
	for _, c := range []struct {
		name string
		p    TopicPage
		want string
	}{
		{"a hold that names its work", held, NeedReadLaw},
		{"a hold that names none", page("indiana", "draft", PageHeld, 1), NeedDecide},
		{"a held set-aside state", page("tennessee", "draft", PageHeld, 1), NeedConfirm},
		{"a stuck page", page("ohio", "draft", PageStuck, 2), NeedDecide},
		{"a set-aside draft", page("georgia", "draft", PageFixing, 21), NeedConfirm},
		{"a set-aside live page", page("arkansas", "published", PageFixing, 12), NeedLive},
		{"a live page the loop has not fixed", page("ohio", "published", PageFixing, 3), NeedLive},
		{"a draft the loop is working", page("ohio", "draft", PageFixing, 3), ""},
		{"a ready page", page("ohio", "draft", PageReady, 0), ""},
		{"a done page", page("ohio", "published", PageDone, 0), ""},
		{"no page", TopicPage{}, ""},
	} {
		if got := NeedOf(c.p); got.Need != c.want {
			t.Errorf("%s: need %q, want %q", c.name, got.Need, c.want)
		}
	}
	if n := NeedOf(page("arkansas", "published", PageFixing, 12)); !strings.Contains(n.Note, "fails 12 check") {
		t.Errorf("a live page's note does not say how much fails: %q", n.Note)
	}
}

// The warning for leaving early sits under a statement in the section that
// says when a renter may leave. Under a special protection, or only at the
// top of the page, it is misplaced. A page with that section and no warning
// is asked for one.
func TestPageAuditLeaveWarningSitsInTheLeaveSection(t *testing.T) {
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example.gov/1", Locator: "§ 1", Quote: "q", Checked: true}}
	in := AuditInput{
		Language: "en", PageKind: "situation",
		Statements: []AuditStatement{
			{Key: "a", Stage: "If you leave without a legal reason", Body: "Your landlord must try to rent the home again.", Citations: law},
			{Key: "b", Stage: StageLeave, Body: "You cannot end your lease over a problem you caused.", Citations: law},
			{Key: "c", Stage: StageLeave, Body: "Send a written notice. If the problem is not fixed in 10 days, your lease ends.", Citations: law},
			{Key: "d", Stage: StageSpecial, Body: "You can end your lease if you fear violence.", Citations: law},
		},
	}
	find := func(in AuditInput, code string) string {
		for _, f := range PageAuditChecks(in) {
			if f.Code == code && strings.Contains(f.Detail, "leave") {
				return f.Detail
			}
		}
		return ""
	}
	if d := find(in, "warning-missing"); !strings.Contains(d, "under statement 3") {
		t.Fatalf("no warning on the page: %q, want one asked for under statement 3", d)
	}
	note := func(key string) []AuditNote {
		return []AuditNote{{Slug: "leave-risk-owe", Kind: "page_note", Warns: "owe", StatementKey: key}}
	}
	in.Notes = note("d")
	if d := find(in, "note-misplaced"); !strings.Contains(d, "move it under statement 3") {
		t.Fatalf("warning under a special protection: %q, want a move to statement 3", d)
	}
	in.Notes = note("")
	if d := find(in, "note-misplaced"); !strings.Contains(d, "move it under statement 3") {
		t.Fatalf("warning only at the top: %q, want a move to statement 3", d)
	}
	in.Notes = note("c")
	if d := find(in, "note-misplaced") + find(in, "warning-missing"); d != "" {
		t.Fatalf("warning under the statement that says the lease ends: %q", d)
	}
}

// Landlord entry: the statement on saying no and the one on locks each
// carry their eviction warning, whatever their words. The warning gives
// the section its step. Where the page says no law was found on locks, the
// lock warning sits at the top beside that note.
func TestPageAuditEntryWarnings(t *testing.T) {
	shape := &TopicShape{
		Advice: []ShapeAdvice{
			{Slug: "refuse-entry-risk", Kind: "page_note", Use: "where_it_fits"},
			{Slug: "change-locks-risk", Kind: "page_note", Use: "where_it_fits"},
			{Slug: "no-law-locks", Kind: "page_note", Use: "where_it_fits"},
		},
		Questions: []ShapeQuestion{
			{Slug: "refuse-entry", Stage: "Can you say no"},
			{Slug: "lock-change-rules", Stage: "Your locks"},
		},
	}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 3
	statute := []QualityCitation{{SourceKind: "statute", Quote: "q", Locator: "l", URL: "https://example.gov/a"}}
	in := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape,
		Stages: []string{"Can you say no", "Your locks"},
		Statements: []AuditStatement{
			// Worded as a bar, not a right: the warning is still asked for.
			{Key: "a", Concept: "refuse-entry", Stage: "Can you say no", Citations: statute,
				Body: "A renter must not refuse an entry the law allows without a good reason."},
			{Key: "b", Concept: "lock-change-rules", Stage: "Your locks", Citations: statute,
				Body: "A renter must give the landlord a key to any new lock."},
		},
	}
	find := func(in AuditInput, code string) []AuditFinding {
		var out []AuditFinding
		for _, f := range PageAuditChecks(in) {
			if f.Code == code && !f.Hint {
				out = append(out, f)
			}
		}
		return out
	}
	if got := find(in, "tip-missing"); len(got) != 2 || got[0].Stmt != 1 || got[1].Stmt != 2 {
		t.Fatalf("no warnings on the page: tip-missing = %+v, want one on each statement", got)
	}
	if got := find(in, "section-no-step"); len(got) != 2 {
		t.Errorf("no warnings on the page: section-no-step = %d, want 2", len(got))
	}
	in.Notes = []AuditNote{
		{Slug: "refuse-entry-risk", Kind: "page_note", StatementKey: "a"},
		{Slug: "change-locks-risk", Kind: "page_note", StatementKey: "b"},
	}
	for _, code := range []string{"tip-missing", "tip-misplaced", "note-orphan", "note-misplaced", "section-no-step"} {
		if got := find(in, code); len(got) != 0 {
			t.Errorf("both warnings in place: %s = %+v, want none", code, got)
		}
	}
	// The lock warning under the wrong statement.
	in.Notes[1].StatementKey = "a"
	if got := find(in, "tip-misplaced"); len(got) != 1 {
		t.Errorf("lock warning under the statement on saying no: tip-misplaced = %+v, want 1", got)
	}
	// No law found on locks: the warning sits at the top, and the page
	// carries no "no law found" note, which sits only under a statement.
	nolaw := in
	nolaw.Statements = in.Statements[:1]
	nolaw.NoLaw = map[string]bool{"lock-change-rules": true}
	nolaw.Notes = []AuditNote{
		{Slug: "refuse-entry-risk", Kind: "page_note", StatementKey: "a"},
	}
	got := find(nolaw, "tip-missing")
	if len(got) != 1 || got[0].Stmt != 0 || !strings.Contains(got[0].Detail, "change-locks-risk") {
		t.Fatalf("no law on locks, no warning: tip-missing = %+v, want the lock warning at the top", got)
	}
	nolaw.Notes = append(nolaw.Notes, AuditNote{Slug: "change-locks-risk", Kind: "page_note"})
	for _, code := range []string{"tip-missing", "tip-misplaced", "note-orphan", "note-misplaced"} {
		if got := find(nolaw, code); len(got) != 0 {
			t.Errorf("no law on locks, warning at the top: %s = %+v, want none", code, got)
		}
	}
	nolaw.Notes = append(nolaw.Notes, AuditNote{Slug: "no-law-locks", Kind: "page_note"})
	if got := find(nolaw, "note-misplaced"); len(got) != 1 {
		t.Errorf("no law on locks, the note with no statement: note-misplaced = %+v, want 1", got)
	}
}

// The one list of what a landlord must keep working may run long. A second
// list, and a statement on another question, may not.
func TestRunsLong(t *testing.T) {
	list := "State law lists what must work:\n\n- Heat.\n- Water."
	ss := []AuditStatement{
		{Concept: "habitability-standard", Body: "Your landlord must keep your home fit to live in."},
		{Concept: "habitability-standard", Body: list},
		{Concept: "habitability-standard", Body: list},
		{Concept: "rent-withholding", Body: list},
		{Stage: StageSpecial, Body: "A renter who faces abuse may leave."},
	}
	want := []bool{false, true, false, false, true}
	for i := range ss {
		if got := runsLong(ss, i); got != want[i] {
			t.Errorf("statement %d: runsLong = %v, want %v", i+1, got, want[i])
		}
	}
}

// A page's own intro lines give the days its notice statement gives, no
// other number of days, and name nothing the page no longer covers.
func TestIntroFindings(t *testing.T) {
	sh := &TopicShape{Scope: ShapeScope{IntroGives: "late-rent-notice"}}
	notice := AuditStatement{Key: "a", Concept: "late-rent-notice", Body: "Your landlord must give you a 3-day notice before filing an eviction case."}
	fee := AuditStatement{Key: "b", Concept: "late-fees", Body: "Your landlord cannot charge a late fee until your rent is 5 days late."}
	codes := func(intro string, ss ...AuditStatement) []string {
		var out []string
		for _, f := range introFindings(AuditInput{Language: "en", Intro: intro, Statements: ss, Shape: sh}) {
			out = append(out, f[0])
		}
		return out
	}
	for _, c := range []struct {
		name  string
		intro string
		ss    []AuditStatement
		want  []string
	}{
		{"gives the days", "Your landlord must wait 3 days before filing an eviction case. This page covers late fees.", []AuditStatement{notice, fee}, nil},
		{"leaves the days out", "This page covers late fees.", []AuditStatement{notice, fee}, []string{"intro-days"}},
		{"another number", "Your landlord must wait 5 days before filing an eviction case.", []AuditStatement{notice, fee}, []string{"intro-days"}},
		{"a number with no notice statement", "Your landlord must wait 3 days before filing.", []AuditStatement{fee}, []string{"intro-days"}},
		{"no number, no notice statement", "This page covers late fees.", []AuditStatement{fee}, nil},
		{"names what left the page", "This page covers late fees and lockouts.", []AuditStatement{fee}, []string{"intro-off-page"}},
		{"names a court order the page left", "This page covers late fees and what happens when a court orders a renter out.", []AuditStatement{fee}, []string{"intro-off-page"}},
		{"names what the page covers", "This page covers late fees and lockouts.", []AuditStatement{fee, {Key: "c", Body: "Your landlord cannot lock you out."}}, nil},
		{"too long", strings.Repeat("word ", 61), []AuditStatement{fee}, []string{"intro-long"}},
		{"no lines of its own", "  ", []AuditStatement{notice, fee}, []string{"intro-missing"}},
	} {
		if got := codes(c.intro, c.ss...); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	// A topic that names no question has no intro checks.
	if got := introFindings(AuditInput{Language: "en", Intro: "It covers lockouts for 9 days.", Shape: &TopicShape{}}); got != nil {
		t.Errorf("a topic with no intro rule: got %v", got)
	}
}

// The statement on saying no may state, from the statute, what a landlord
// can do when a renter refuses. That is not the warning written into a
// statement. The same sentence resting on guidance alone is.
func TestPageAuditLawMaySayTheConsequence(t *testing.T) {
	note := "If you say no to an entry the law allows, your landlord can say you broke your lease and file an eviction case. If you think an entry is not allowed, say so in writing and keep a copy."
	shape := &TopicShape{
		Advice:    []ShapeAdvice{{Slug: "refuse-entry-risk", Kind: "page_note", Use: "where_it_fits", Body: note}},
		Questions: []ShapeQuestion{{Slug: "refuse-entry", Stage: "Can you say no"}},
	}
	body := "You cannot refuse to let your landlord in without a good reason. If you say no to an entry the law allows, your landlord can say you broke your lease and file an eviction case."
	count := func(kind string) int {
		in := AuditInput{
			Language: "en", PageKind: "situation", Shape: shape, Stages: []string{"Can you say no"},
			Statements: []AuditStatement{{Key: "a", Concept: "refuse-entry", Stage: "Can you say no", Body: body,
				Citations: []QualityCitation{{SourceKind: kind, Quote: "q", Locator: "l", URL: "https://example.gov/a"}}}},
			Notes: []AuditNote{{Slug: "refuse-entry-risk", Kind: "page_note", StatementKey: "a"}},
		}
		n := 0
		for _, f := range PageAuditChecks(in) {
			if f.Code == "advice-in-statement" {
				n++
			}
		}
		return n
	}
	if got := count("statute"); got != 0 {
		t.Errorf("the consequence from a statute: advice-in-statement = %d, want 0", got)
	}
	if got := count("gov_guidance"); got != 1 {
		t.Errorf("the note's words on guidance alone: advice-in-statement = %d, want 1", got)
	}
}

// A tip every page carries is not asked for on a page where no statement
// can carry it.
func TestPageAuditEveryPageTipNeedsAHome(t *testing.T) {
	shape := &TopicShape{Advice: []ShapeAdvice{{Slug: "entry-log", Kind: "tip", Use: "every_page"}}}
	missing := func(ss []AuditStatement) int {
		n := 0
		for _, f := range PageAuditChecks(AuditInput{Language: "en", PageKind: "situation", Shape: shape, Statements: ss}) {
			if f.Code == "tip-missing" {
				n++
			}
		}
		return n
	}
	if got := missing([]AuditStatement{{Key: "a", Concept: "entry-notice-period", Body: "Your landlord must give you notice."}}); got != 0 {
		t.Errorf("no statement the log tip fits: tip-missing = %d, want 0", got)
	}
	if got := missing([]AuditStatement{{Key: "a", Concept: "entry-penalties", Body: "You can ask a court to order your landlord to stop."}}); got != 1 {
		t.Errorf("a statement the log tip fits: tip-missing = %d, want 1", got)
	}
}

// A to-do that removes a statement may leave its question open. A removal
// for a cap may not, and a to-do removal may add no other failure.
func TestJudgeToDoRemovalMayOpenAGap(t *testing.T) {
	gap := AuditFinding{Code: "gap", Detail: "no statement answers lock-change-rules"}
	orphan := AuditFinding{Code: "tip-orphan", Detail: "a tip sits under no statement"}
	rm := []Move{{Kind: MoveRemove, Key: "a"}}
	if why := judge(Change{Check: CheckTodo, Moves: rm}, nil, []AuditFinding{gap}); why != "" {
		t.Errorf("to-do removal that opens a gap discarded: %s", why)
	}
	if why := judge(Change{Check: CheckTodo, Moves: rm}, nil, []AuditFinding{gap, orphan}); why == "" {
		t.Error("to-do removal that orphans a tip kept")
	}
	if why := judge(Change{Check: "over-statements", Moves: rm}, nil, []AuditFinding{gap}); why == "" {
		t.Error("a cut for a cap that opens a gap kept")
	}
}

// A section that sends the renter to court gives a step short of court
// first. Where two searches found none, a tip in the section stands in.
func TestPageAuditCourtFirst(t *testing.T) {
	shape := &TopicShape{Questions: []ShapeQuestion{{Slug: "entry-penalties", Stage: "After"}}}
	stat := []QualityCitation{{SourceKind: "statute"}}
	sue := AuditStatement{Key: "s", Stage: "After", Concept: "entry-penalties", Citations: stat,
		Body: "If you win in court, you can get up to $2,000. You can sue in small claims court."}
	step := AuditStatement{Key: "w", Stage: "After", Concept: "records-and-evidence", Citations: stat,
		Body: "Send your landlord a letter that asks them to follow the entry rules. Keep a copy."}
	count := func(in AuditInput) int {
		in.Language, in.PageKind, in.Shape = "en", "situation", shape
		n := 0
		for _, f := range PageAuditChecks(in) {
			if f.Code == "court-first" {
				n++
			}
		}
		return n
	}
	if got := count(AuditInput{Statements: []AuditStatement{sue}}); got != 1 {
		t.Errorf("court with no step first: court-first = %d, want 1", got)
	}
	if got := count(AuditInput{Statements: []AuditStatement{step, sue}}); got != 0 {
		t.Errorf("a letter, then court: court-first = %d, want 0", got)
	}
	if got := count(AuditInput{Statements: []AuditStatement{sue, step}}); got != 1 {
		t.Errorf("court, then a letter: court-first = %d, want 1", got)
	}
	tip := []AuditNote{{Slug: "entry-log", Kind: "tip", StatementKey: "s"}}
	if got := count(AuditInput{Statements: []AuditStatement{sue}, Notes: tip}); got != 1 {
		t.Errorf("a tip with no search on record: court-first = %d, want 1", got)
	}
	none := map[string]bool{"entry-penalties": true}
	// Two searches found no step: a tip under the court statement is not
	// enough. The section opens with the site's own statement, and the tip
	// sits under that.
	if got := count(AuditInput{Statements: []AuditStatement{sue}, Notes: tip, NoStep: none}); got != 1 {
		t.Errorf("no step found, court still leads the section: court-first = %d, want 1", got)
	}
	site := AuditStatement{Key: "n", Stage: "After", Concept: "entry-penalties", Body: NoStepExample,
		Citations: []QualityCitation{{SourceKind: "editorial", URL: "/editorial"}}}
	if got := count(AuditInput{Statements: []AuditStatement{site, sue}, NoStep: none}); got != 1 {
		t.Errorf("the site's statement leads with no tip under it: court-first = %d, want 1", got)
	}
	in := AuditInput{Statements: []AuditStatement{site, sue}, NoStep: none,
		Notes: []AuditNote{{Slug: "entry-log", Kind: "tip", StatementKey: "n"}, {Slug: NoLawHelpNote, Kind: "page_note", StatementKey: "n"}}}
	if got := count(in); got != 0 {
		t.Errorf("the site's statement leads with a tip under it: court-first = %d, want 0", got)
	}
	in.Language, in.PageKind, in.Shape = "en", "situation", shape
	for _, f := range PageAuditChecks(in) {
		if f.Code == "note-misplaced" || f.Code == "below-tier" {
			t.Errorf("the site's statement on a no-step record: %s: %s", f.Code, f.Detail)
		}
	}
}

// A statement that cites a statute does not name a guide as the speaker.
func TestPageAuditGuideNamed(t *testing.T) {
	count := func(body string, kinds ...string) int {
		var cs []QualityCitation
		for _, k := range kinds {
			cs = append(cs, QualityCitation{SourceKind: k})
		}
		n := 0
		for _, f := range PageAuditChecks(AuditInput{Language: "en", PageKind: "situation",
			Statements: []AuditStatement{{Key: "a", Body: body, Citations: cs}}}) {
			if f.Code == "guide-named" {
				n++
			}
		}
		return n
	}
	said := "A Santa Clara County court guide says you have no right to refuse an entry."
	if got := count(said, "statute", "gov_guidance"); got != 1 {
		t.Errorf("guide named beside a statute: %d, want 1", got)
	}
	if got := count(said, "gov_guidance"); got != 0 {
		t.Errorf("guide named, guide alone: %d, want 0", got)
	}
	if got := count("You have no right to refuse an entry that follows the rules.", "statute", "gov_guidance"); got != 0 {
		t.Errorf("no guide named: %d, want 0", got)
	}
}

// A no-law record with a source on record that says something leaves the
// question open: the page says what was found. A bare record with nothing
// on the page lets the research agent search again for a guide.
func TestNoLawSaysWhatWasFound(t *testing.T) {
	in := AuditInput{
		Core:  []AuditConcept{{Slug: "lock-change-rules", Question: "Can I change my locks?"}},
		NoLaw: map[string]bool{"lock-change-rules": true},
	}
	if len(in.Gaps()) != 0 || !in.Silent("lock-change-rules") {
		t.Fatalf("bare record: gaps = %v, silent = %v", in.Gaps(), in.Silent("lock-change-rules"))
	}
	in.Guide = map[string]string{"lock-change-rules": "a legal aid guide"}
	if len(in.Gaps()) != 1 || in.Silent("lock-change-rules") {
		t.Fatalf("record and a guide: gaps = %v, silent = %v", in.Gaps(), in.Silent("lock-change-rules"))
	}
	found := false
	for _, f := range PageAuditChecks(in) {
		if f.Code == "gap" && strings.Contains(f.Detail, NoLawLegalAidNote) {
			found = true
		}
	}
	if !found {
		t.Error("the gap does not name the legal aid note")
	}
	in.Statements = []AuditStatement{{Key: "a", Concept: "lock-change-rules", Body: "A legal aid guide says to ask your landlord in writing first."}}
	if len(in.Gaps()) != 0 || in.Silent("lock-change-rules") {
		t.Errorf("a statement answers: gaps = %v", in.Gaps())
	}
}

// A topic with no section on leaving early still warns where a statement
// says the renter may end the lease, and the warning is a note, not a
// sentence.
func TestPageAuditLeaveWarningOutsideItsSection(t *testing.T) {
	law := []QualityCitation{{SourceKind: "statute", URL: "https://law.example.gov/5321", Locator: "§ 5321.04", Quote: "the tenant may terminate the rental agreement", Checked: true}}
	in := AuditInput{
		Language: "en", PageKind: "situation",
		Stages: []string{"When your landlord can come in", "If your landlord comes in without notice"},
		Statements: []AuditStatement{{Key: "a", Concept: "entry-penalties", Stage: "If your landlord comes in without notice",
			Body: "You can end your lease if your landlord enters without proper notice. If you end your lease, you must move out. If a court later decides your landlord did not break the rules, you could still owe rent. Get legal help before you decide.", Citations: law}},
	}
	codes := func() map[string]int {
		got := map[string]int{}
		for _, f := range PageAuditChecks(in) {
			if !f.Hint {
				got[f.Code]++
			}
		}
		return got
	}
	if got := codes(); got["warning-missing"] == 0 || got["warning-in-statement"] == 0 {
		t.Fatalf("the warning as a sentence and no note: %v", got)
	}
	in.Statements[0].Body = "You can end your lease if your landlord enters without proper notice. If you end your lease, you must move out."
	in.Notes = []AuditNote{{Slug: "leave-risk-owe", Kind: "page_note", Warns: "owe", StatementKey: "a"}}
	if got := codes(); got["warning-missing"] != 0 || got["warning-in-statement"] != 0 || got["note-misplaced"] != 0 {
		t.Errorf("the note under the statement: %v", got)
	}
}

// Two searches found nothing on locks: the page carries the site's own
// statement, in its fixed words, and only on that record.
func TestPageAuditNoLawStatement(t *testing.T) {
	shape := &TopicShape{
		Questions: []ShapeQuestion{{Slug: "lock-change-rules", Question: "Can I change the locks on my home?", Stage: "Your locks"}},
		Advice:    []ShapeAdvice{{Slug: "change-locks-risk", Kind: "page_note", Use: "where_it_fits"}},
	}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 3
	in := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape, Stages: []string{"Your locks"}, Title: "Can my landlord come in without notice?",
		Core:  []AuditConcept{{Slug: "lock-change-rules", Question: "Can I change the locks on my home?"}},
		NoLaw: map[string]bool{"lock-change-rules": true},
	}
	find := func(code string) []AuditFinding {
		var out []AuditFinding
		for _, f := range PageAuditChecks(in) {
			if f.Code == code && !f.Hint {
				out = append(out, f)
			}
		}
		return out
	}
	if got := find("gap"); len(got) != 1 || !strings.Contains(got[0].Detail, NoLawExample) {
		t.Fatalf("no statement: gap = %+v, want the site's example", got)
	}
	site := []QualityCitation{{SourceKind: "editorial", URL: "/editorial"}}
	in.Statements = []AuditStatement{{Key: "a", Concept: "lock-change-rules", Stage: "Your locks", Body: "We looked for a law or court ruling on changing your locks to keep your landlord out and found none.", Citations: site}}
	wantsHelp := func() int {
		n := 0
		for _, f := range find("tip-missing") {
			if strings.Contains(f.Detail, NoLawHelpNote) {
				n++
			}
		}
		return n
	}
	if wantsHelp() != 1 {
		t.Errorf("no note under the site's statement: want the help note asked for once")
	}
	in.Notes = []AuditNote{{Slug: NoLawHelpNote, Kind: "page_note", StatementKey: "a"}}
	if wantsHelp() != 0 {
		t.Errorf("the help note under it: still asked for")
	}
	// Each statement of the site's carries it: a renter may read only one.
	in.Statements = append(in.Statements, AuditStatement{Key: "z", Concept: "lock-change-rules", Stage: "Your locks", Body: "We looked again and found none.", Citations: site})
	if wantsHelp() != 1 {
		t.Errorf("the help note is under the first statement only: want it asked for under the second")
	}
	in.Statements = in.Statements[:1]
	in.Notes = []AuditNote{{Slug: "change-locks-risk", Kind: "page_note", StatementKey: "a", LinksHelp: true}, {Slug: NoLawHelpNote, Kind: "page_note", StatementKey: "a"}}
	if got := find("note-misplaced"); len(got) != 1 {
		t.Errorf("the help note beside a warning that links to help: note-misplaced = %+v, want 1", got)
	}
	in.Notes = []AuditNote{{Slug: "change-locks-risk", Kind: "page_note", StatementKey: "a", LinksHelp: true}}
	for _, f := range PageAuditChecks(in) {
		if !f.Hint {
			t.Errorf("the site's statement with its warning: %s: %s", f.Code, f.Detail)
		}
	}
	// The words are the agent's: other words that say the same pass.
	in.Statements[0].Body = "We looked for a law or court ruling on changing your locks and found none. We know of nothing that would protect you in court if you change them."
	for _, f := range PageAuditChecks(in) {
		if !f.Hint {
			t.Errorf("the site's statement in other words: %s: %s", f.Code, f.Detail)
		}
	}
	// A question with no example of its own gets the plain one.
	in.Statements = nil
	in.Core[0].Slug, in.NoLaw = "entry-notice-rules", map[string]bool{"entry-notice-rules": true}
	if got := find("gap"); len(got) != 1 || !strings.Contains(got[0].Detail, NoLawExample) {
		t.Errorf("another question: gap = %+v, want the plain example", got)
	}
	in.Core[0].Slug = "lock-change-rules"
	in.Statements = []AuditStatement{{Key: "a", Concept: "lock-change-rules", Stage: "Your locks", Body: "We looked for a law or court ruling on changing your locks to keep your landlord out and found none.", Citations: site}}
	in.NoLaw = nil
	if got := find("note-misplaced"); len(got) != 1 {
		t.Errorf("no record: note-misplaced = %+v, want 1", got)
	}
}

// Where a state has no law on what a renter can do after an entry with no
// notice, the page must search the court-made rules before it stops.
func TestBackstopQuestion(t *testing.T) {
	in := AuditInput{
		Core: []AuditConcept{{Slug: "entry-penalties", Question: "What can I do if my landlord comes in when they should not?"}},
		Statements: []AuditStatement{{Key: "a", Concept: "entry-penalties", Body: "The state courts' guide says entry is not a defense.",
			Citations: []QualityCitation{{SourceKind: "gov_guidance", URL: "https://example.gov/g"}}}},
	}
	open := func() bool {
		return slices.ContainsFunc(in.Gaps(), func(c AuditConcept) bool { return c.Slug == "quiet-enjoyment" })
	}
	if !open() {
		t.Fatal("answer rests on a guide alone: the backstop is not open")
	}
	in.NoLaw = map[string]bool{"quiet-enjoyment": true}
	if open() {
		t.Error("two searches found no ruling: the backstop is still open")
	}
	in.NoLaw, in.Guide = nil, map[string]string{"quiet-enjoyment": "the state courts' guide"}
	if open() {
		t.Error("the second search named only a guide: the backstop is still open")
	}
	in.Guide = nil
	in.Statements = append(in.Statements, AuditStatement{Key: "b", Concept: "quiet-enjoyment", Body: "A court said a landlord who keeps coming in breaks your right to live in peace.",
		Citations: []QualityCitation{{SourceKind: "court_ruling", URL: "https://example.gov/r"}}})
	if open() {
		t.Error("the page has the ruling: the backstop is still open")
	}
	in.Statements = []AuditStatement{{Key: "a", Concept: "entry-penalties", Body: "You can ask a court for money.",
		Citations: []QualityCitation{{SourceKind: "statute", URL: "https://example.gov/s"}}}}
	if open() {
		t.Error("the question is answered from a statute: the backstop is open")
	}
}

func TestSueWordings(t *testing.T) {
	for _, body := range []string{
		"It says you can file a separate court case.",
		"You can file a civil action against your landlord.",
		"You can sue your landlord.",
	} {
		if !sueRe.MatchString(body) {
			t.Errorf("not seen as sending the renter to court: %q", body)
		}
	}
}

// A statement that rests on a court ruling alone carries the site's note
// that a judge may decide the renter's case differently, once on a page.
func TestPageAuditRulingNote(t *testing.T) {
	shape := &TopicShape{Advice: []ShapeAdvice{{Slug: RulingNote, Kind: "page_note", Use: "where_it_fits"}}}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 3
	ruling := []QualityCitation{{SourceKind: "court_ruling", URL: "https://example.gov/r", Locator: "Doe v. Roe"}}
	statute := []QualityCitation{{SourceKind: "statute", URL: "https://example.gov/s", Locator: "§ 1"}}
	in := AuditInput{Language: "en", PageKind: "situation", Shape: shape, Title: "Can my landlord come in without notice?",
		Statements: []AuditStatement{
			{Key: "a", Body: "Your landlord must give you notice before coming in.", Citations: statute},
			{Key: "b", Body: "A court said a landlord who keeps coming in breaks your right to live in peace.", Citations: ruling},
			{Key: "c", Body: "A court said a landlord who comes in with no reason can owe you money.", Citations: ruling},
		}}
	count := func(code string) int {
		n := 0
		for _, f := range PageAuditChecks(in) {
			if f.Code == code && strings.Contains(f.Detail, RulingNote) {
				n++
			}
		}
		return n
	}
	if count("tip-missing") != 2 {
		t.Errorf("no note: want it asked for under each ruling statement")
	}
	in.Notes = []AuditNote{{Slug: RulingNote, Kind: "page_note", StatementKey: "c"}}
	if count("tip-missing") != 1 || count("note-misplaced") != 0 {
		t.Errorf("note under the second ruling statement only: want it asked for under the first, and nothing moved")
	}
	in.Notes = append(in.Notes, AuditNote{Slug: RulingNote, Kind: "page_note", StatementKey: "b"})
	if count("tip-missing")+count("note-misplaced") != 0 {
		t.Errorf("note under both ruling statements: still fails")
	}
	in.Notes = append(in.Notes, AuditNote{Slug: RulingNote, Kind: "page_note", StatementKey: "a"})
	if count("note-misplaced") != 1 {
		t.Errorf("note under a statute statement: want it removed there")
	}
	in.Statements = in.Statements[:1]
	in.Notes = []AuditNote{{Slug: RulingNote, Kind: "page_note", StatementKey: ""}}
	if count("note-misplaced") != 1 {
		t.Errorf("note at the top of a page with no ruling statement: want it removed")
	}
}

// The copy-of-a-letter tip fits beside the tip that says to write one.
func TestTipFitsBesideAnother(t *testing.T) {
	in := AuditInput{Language: "en", PageKind: "situation",
		Statements: []AuditStatement{{Key: "a", Concept: "entry-penalties", Body: "We looked for a step before court and found none.",
			Citations: []QualityCitation{{SourceKind: "editorial", URL: "/editorial"}}}},
		Notes: []AuditNote{{Slug: "keep-a-record", Kind: "tip", StatementKey: "a"}}}
	misplaced := func() int {
		n := 0
		for _, f := range PageAuditChecks(in) {
			if f.Code == "tip-misplaced" && strings.Contains(f.Detail, "keep-a-record") {
				n++
			}
		}
		return n
	}
	if misplaced() != 1 {
		t.Fatalf("alone under a statement that names no letter: want tip-misplaced")
	}
	in.Notes = append(in.Notes, AuditNote{Slug: "ask-notice-in-writing", Kind: "tip", StatementKey: "a"})
	if misplaced() != 0 {
		t.Errorf("beside the tip on asking in writing: still misplaced")
	}
}

// A words move that explains the rule adds the site's citation once.
func TestExplainMoveAddsTheSiteCitation(t *testing.T) {
	cur := IngestStatementParams{BodyMD: "You can say no when you have a good reason.", Sources: []IngestCitationParams{{SourceID: 7, Quote: "unreasonably deny access"}}}
	m := Move{Kind: MoveWords, Explain: true, Statement: IngestStatementParams{
		BodyMD: "You can say no when you have a good reason. A judge decides whether your reason was good enough.", Sources: []IngestCitationParams{{SourceID: 1}}}}
	next, err := statementMove(m, cur)
	if err != nil || len(next.Sources) != 2 || next.Sources[0].Quote == "" || next.Sources[1].SourceID != 1 {
		t.Fatalf("explain move: %+v, %v; want the old citation kept and the site's added", next.Sources, err)
	}
	again, err := statementMove(Move{Kind: MoveWords, Explain: true, Statement: IngestStatementParams{BodyMD: "Other words.", Sources: []IngestCitationParams{{SourceID: 1}}}}, next)
	if err != nil || len(again.Sources) != 2 {
		t.Errorf("a second explain move: %d citations, %v; want still 2", len(again.Sources), err)
	}
	m.Explain = false
	if plain, _ := statementMove(m, cur); len(plain.Sources) != 1 {
		t.Errorf("a plain words move changed the citations: %+v", plain.Sources)
	}
	m.Explain, m.Statement.Sources = true, []IngestCitationParams{{SourceID: 9, Quote: "some quote"}}
	if _, err := statementMove(m, cur); err == nil {
		t.Error("an explain move that brings a quote was accepted")
	}
}

// A page with two must questions and no law on either says so at the top.
func TestPageAuditThinLawNote(t *testing.T) {
	shape := &TopicShape{
		Questions: []ShapeQuestion{{Slug: "lock-change-rules", Question: "Can I change the locks on my home?", Stage: "Your locks"}, {Slug: "emergency-entry", Question: "Can my landlord enter in an emergency?", Stage: "Your locks"}},
		Advice:    []ShapeAdvice{{Slug: ThinLawNote, Kind: "page_note", Use: "where_it_fits"}, {Slug: NoLawHelpNote, Kind: "page_note", Use: "where_it_fits"}},
	}
	shape.Size.MaxStatements, shape.Size.MaxWords, shape.Size.MaxStatementWords, shape.Size.MaxExtras = 12, 650, 75, 3
	site := []QualityCitation{{SourceKind: "editorial", URL: "/editorial"}}
	in := AuditInput{
		Language: "en", PageKind: "situation", Shape: shape, Stages: []string{"Your locks"}, Title: "Can my landlord come in without notice?",
		Core:  []AuditConcept{{Slug: "lock-change-rules", Question: "Can I change the locks on my home?"}, {Slug: "emergency-entry", Question: "Can my landlord enter in an emergency?"}},
		NoLaw: map[string]bool{"lock-change-rules": true, "emergency-entry": true},
		Statements: []AuditStatement{
			{Key: "a", Concept: "lock-change-rules", Stage: "Your locks", Body: "We looked for a law or court ruling on changing your locks and found none. Read what your lease says.", Citations: site},
			{Key: "b", Concept: "emergency-entry", Stage: "Your locks", Body: "We looked for a law or court ruling on entry in an emergency and found none. Read what your lease says.", Citations: site},
		},
	}
	about := func(slug string) (missing, misplaced int) {
		for _, f := range PageAuditChecks(in) {
			if f.Hint || !strings.Contains(f.Detail, `"`+slug+`"`) {
				continue
			}
			switch f.Code {
			case "tip-missing":
				missing++
			case "note-misplaced":
				misplaced++
			}
		}
		return
	}
	if m, _ := about(ThinLawNote); m != 1 {
		t.Fatalf("thin page with no note: %d findings ask for it, want 1", m)
	}
	in.Notes = []AuditNote{{Slug: ThinLawNote, Kind: "page_note", LinksHelp: true}}
	if m, w := about(ThinLawNote); m+w != 0 {
		t.Errorf("note at the top: %d missing, %d misplaced, want none", m, w)
	}
	if m, _ := about(NoLawHelpNote); m != 2 {
		t.Errorf("note at the top: the short help note is asked for %d times, want it under both statements", m)
	}
	for _, k := range []string{"a", "b"} {
		in.Notes = append(in.Notes, AuditNote{Slug: NoLawHelpNote, Kind: "page_note", LinksHelp: true, StatementKey: k})
	}
	if m, w := about(NoLawHelpNote); m+w != 0 {
		t.Errorf("note at the top and one under each statement: %d missing, %d misplaced, want none", m, w)
	}
	in.Notes = []AuditNote{{Slug: ThinLawNote, Kind: "page_note", LinksHelp: true, StatementKey: "a"}}
	if _, w := about(ThinLawNote); w != 1 {
		t.Errorf("note under a statement: %d misplaced, want 1", w)
	}
	in.NoLaw = map[string]bool{"lock-change-rules": true}
	in.Notes = []AuditNote{{Slug: ThinLawNote, Kind: "page_note", LinksHelp: true}}
	if _, w := about(ThinLawNote); w != 1 {
		t.Errorf("one question with no law: %d misplaced, want 1", w)
	}
}

// Money a renter asks a court for is an award, in these words too.
func TestAwardWordings(t *testing.T) {
	for _, s := range []string{
		"If your landlord breaks the entry rules, you can ask a court for money to cover your losses.",
		"You can ask the judge for money.",
	} {
		if !promisesAward(s) {
			t.Errorf("not seen as an award: %q", s)
		}
	}
	if promisesAward("Your landlord can ask a court to order you to allow entry.") {
		t.Error("an order against the renter was seen as an award")
	}
	if promisesAward("Your landlord must return all the prepaid rent and deposit you can recover under the deposit law.") {
		t.Error("the renter's own deposit coming back was seen as an award")
	}
	for _, s := range []string{
		"If your landlord is late with your deposit, you can sue. You can recover the money due and court costs.",
		"Your landlord must return the deposit you can recover. A court can order twice the deposit if it is late.",
	} {
		if !promisesAward(s) {
			t.Errorf("not seen as an award: %q", s)
		}
	}
}

// A to-do that takes the law's citations off the answer to the topic's
// first question may make the page a short page. Nothing else may get
// worse, and a change that is not a to-do gets no such room.
func TestJudgeToDoClaimMayMakeAShortPage(t *testing.T) {
	over := AuditFinding{Code: "over-statements", Detail: "the page has 10 statements. No law here answers the topic's first question, so " + shortPageWords + " and holds 8"}
	tier := AuditFinding{Code: "below-tier", Key: "a", Detail: "statement 1 states a legal rule but cites only guidance"}
	other := AuditFinding{Code: "below-tier", Key: "b", Detail: "statement 2 states a legal rule but cites only guidance"}
	plainOver := AuditFinding{Code: "over-statements", Detail: "the page has 13 statements; the topic allows 12"}
	claim := []Move{{Kind: MoveClaim, Key: "a"}}
	if why := judge(Change{Check: CheckTodo, Moves: claim}, nil, []AuditFinding{over, tier}); why != "" {
		t.Errorf("to-do claim that makes a short page discarded: %s", why)
	}
	if why := judge(Change{Check: CheckTodo, Moves: claim}, nil, []AuditFinding{over, tier, other}); why == "" {
		t.Error("a failure on another statement kept")
	}
	if why := judge(Change{Check: CheckTodo, Moves: claim}, nil, []AuditFinding{plainOver}); why == "" {
		t.Error("a page over the ordinary cap kept")
	}
	if why := judge(Change{Check: CheckTodo, Moves: claim}, nil, []AuditFinding{tier}); why == "" {
		t.Error("a claim that only weakens the sources kept")
	}
	if why := judge(Change{Check: "voice", CheckKey: "a", Moves: claim}, nil, []AuditFinding{over, tier}); why == "" {
		t.Error("a change that is not a to-do kept")
	}
}

// A state with a full entry law that gives no step before court is not a
// place where the law says little: the record of that missing step does not
// count toward the note at the top of the page.
func TestThinLawDoesNotCountAMissingStepBeforeCourt(t *testing.T) {
	in := AuditInput{
		Shape: &TopicShape{Advice: []ShapeAdvice{{Slug: ThinLawNote, Kind: "page_note", Use: "where_it_fits"}}},
		Core:  []AuditConcept{{Slug: "lock-change-rules"}, {Slug: "entry-penalties"}},
		NoLaw: map[string]bool{"lock-change-rules": true}, NoStep: map[string]bool{"entry-penalties": true},
	}
	if in.ThinLaw() {
		t.Fatal("one question with no law and a missing step before court made the page thin")
	}
	in.NoLaw["entry-penalties"] = true
	if !in.ThinLaw() {
		t.Fatal("two questions with no law did not make the page thin")
	}
}

// "Reasonable" with nothing after it: the section says the law's number, or
// that the law gives none and who decides.
func TestReasonableIsExplained(t *testing.T) {
	law := []QualityCitation{{SourceKind: "statute", URL: "https://example.gov/s", Locator: "§ 1"}}
	in := AuditInput{Language: "en", PageKind: "playbook", Shape: &TopicShape{Slug: "landlord-entry"},
		Statements: []AuditStatement{
			{Key: "a", Stage: "When your landlord can come in", Body: "Your landlord must give reasonable notice before coming in.", Citations: law},
			{Key: "b", Stage: "When your landlord can come in", Body: "Your landlord may come in only at reasonable times.", Citations: law},
			{Key: "c", Stage: "Can you say no", Body: "You may not unreasonably refuse to let your landlord in.", Citations: law},
			{Key: "d", Stage: "If your landlord comes in without notice", Body: "A court can make you pay your landlord's reasonable attorney's fees.", Citations: law},
		}}
	keys := func() string {
		var ks []string
		for _, f := range PageAuditChecks(in) {
			if f.Code == "reasonable-unexplained" {
				ks = append(ks, f.Key)
			}
		}
		return strings.Join(ks, ",")
	}
	if got := keys(); got != "c,a" && got != "a,c" {
		t.Fatalf("flagged %q; want the first statement of each kind in its section, and not the fees", got)
	}
	in.Statements[1].Body += " The law does not set a number of hours. If you disagree, a judge decides what was reasonable."
	if got := keys(); got != "c" {
		t.Errorf("flagged %q after the section said it once; want only the refusal", got)
	}
	in.Statements[2].Body = "You can say no only if you have a good reason. The law does not say what counts as a good reason."
	if got := keys(); got != "" {
		t.Errorf("flagged %q after both were said", got)
	}
	in.Statements[1].Body = "Your landlord may come in only at reasonable times."
	in.Statements[0].Body = "Your landlord must give reasonable notice. Notice given 24 hours before is treated as reasonable."
	if got := keys(); got != "" {
		t.Errorf("flagged %q though the law's own number is said", got)
	}
	in.Shape.Slug = "security-deposits"
	in.Statements[0].Body = "Your landlord must give reasonable notice before coming in."
	if got := keys(); got != "" {
		t.Errorf("flagged %q on a topic the rule is not on for", got)
	}
}

// The section that opens with a step before court also says court is there:
// a sourced statement where the law gives a remedy, the site's note where
// none does.
func TestLastStepIsSaid(t *testing.T) {
	stage := "If your landlord comes in without notice"
	site := []QualityCitation{{SourceKind: "editorial", URL: "/editorial"}}
	law := []QualityCitation{{SourceKind: "statute", URL: "https://example.gov/s", Locator: "§ 1"}}
	in := AuditInput{Language: "en", PageKind: "playbook",
		Shape: &TopicShape{Slug: "landlord-entry",
			Questions: []ShapeQuestion{{Slug: "entry-penalties", Stage: stage}},
			Advice:    []ShapeAdvice{{Slug: LastStepNote, Kind: "page_note", Use: "where_it_fits"}}},
		Statements: []AuditStatement{
			{Key: "a", Stage: "When your landlord can come in", Body: "Your landlord must give 2 days of notice.", Citations: law},
			{Key: "b", Stage: stage, Body: "Write down each time your landlord comes in.", Citations: site},
			{Key: "c", Stage: stage, Body: "Write to your landlord and ask them to follow the notice rule.", Citations: site},
		}}
	find := func(code string) (keys []string) {
		for _, f := range PageAuditChecks(in) {
			if f.Code == code && strings.Contains(f.Detail, LastStepNote) {
				keys = append(keys, f.Key)
			}
		}
		return
	}
	if got := find("last-step-missing"); len(got) != 1 || got[0] != "c" {
		t.Fatalf("no court statement and no note: flagged %v, want the first step", got)
	}
	in.Notes = []AuditNote{{Slug: LastStepNote, Kind: "page_note", StatementKey: "c"}}
	if got := append(find("last-step-missing"), find("note-misplaced")...); len(got) != 0 {
		t.Errorf("note under the first step: still flagged %v", got)
	}
	in.Statements = append(in.Statements, AuditStatement{Key: "d", Stage: stage, Body: "If your landlord breaks the entry rules, you can ask a court for money to cover your losses.", Citations: law})
	if got := find("note-misplaced"); len(got) != 1 || got[0] != "c" {
		t.Errorf("a sourced court statement, the note under the first step: want it moved, got %v", got)
	}
	in.Notes = nil
	if got := find("last-step-missing"); len(got) != 1 || got[0] != "d" {
		t.Errorf("a sourced court statement with no warning: want it flagged, got %v", got)
	}
	in.Notes = []AuditNote{{Slug: LastStepNote, Kind: "page_note", StatementKey: "d"}}
	if got := append(find("last-step-missing"), find("note-misplaced")...); len(got) != 0 {
		t.Errorf("the note under the court statement: still flagged %v", got)
	}
}

// A statement on a question the shape sends to another page fails, by its
// label.
func TestOffSubjectStatement(t *testing.T) {
	law := []QualityCitation{{SourceKind: "statute", URL: "https://example.gov/s", Locator: "§ 1"}}
	in := AuditInput{Language: "en", PageKind: "playbook", Shape: &TopicShape{Slug: "landlord-entry"},
		Statements: []AuditStatement{
			{Key: "a", Concept: "entry-notice-period", Body: "Your landlord must give 2 days of notice.", Citations: law},
			{Key: "b", Concept: "illegal-lockout", Body: "Your landlord cannot lock you out.", Citations: law},
		}}
	var keys []string
	for _, f := range PageAuditChecks(in) {
		if f.Code == OffSubject {
			keys = append(keys, f.Key)
		}
	}
	if len(keys) != 1 || keys[0] != "b" {
		t.Fatalf("flagged %v, want only the lockout statement", keys)
	}
	in.Shape.Slug = "locked-out"
	for _, f := range PageAuditChecks(in) {
		if f.Code == OffSubject {
			t.Errorf("flagged on the topic the question belongs to")
		}
	}
}

// A statement the live site hides shows as a hint on its page.
func TestOrgHidesStatement(t *testing.T) {
	in := AuditInput{Language: "en", PageKind: "playbook",
		Statements: []AuditStatement{
			{Key: "a", Body: "Your landlord must give 2 days of notice."},
			{Key: "b", Body: "A legal aid group says you may add a lock.", HeldBy: "legalaid.example"},
		}}
	var got []AuditFinding
	for _, f := range PageAuditChecks(in) {
		if f.Code == "org-hides-statement" {
			got = append(got, f)
		}
	}
	if len(got) != 1 || got[0].Stmt != 2 || !got[0].Hint {
		t.Fatalf("got %+v, want one hint on statement 2", got)
	}
}

// A no-law search may go first when the only law an answer cites is a court
// ruling that an open to-do takes off. A statute, or a ruling no to-do
// names, keeps the question closed to it.
func TestWeakButForRuling(t *testing.T) {
	guide := QualityCitation{SourceKind: "gov_guidance", URL: "https://ag.example.gov/guide.pdf", Quote: "a landlord may enter to make repairs", Checked: true}
	ruling := QualityCitation{SourceKind: "court_ruling", URL: "https://courts.example.gov/a.pdf", Quote: "the lease allowed access", Checked: true}
	statute := QualityCitation{SourceKind: "statute", URL: "https://law.example.gov/1", Locator: "§ 1", Quote: "the landlord may enter", Checked: true}
	page := func(cites ...QualityCitation) AuditInput {
		return AuditInput{Statements: []AuditStatement{{Key: "a", Concept: "entry-allowed-reasons", Body: "A guide says your landlord may come in for repairs.", Citations: cites}}}
	}
	todo := map[string]bool{"a": true}
	if !page(guide, ruling).weakButForRuling("entry-allowed-reasons", todo) {
		t.Error("a guide plus a ruling a to-do takes off: want true")
	}
	if page(guide, ruling).weakButForRuling("entry-allowed-reasons", nil) {
		t.Error("a ruling no to-do names: want false")
	}
	if page(guide, ruling, statute).weakButForRuling("entry-allowed-reasons", todo) {
		t.Error("a statute on the question: want false")
	}
	if page(guide).weakButForRuling("entry-allowed-reasons", todo) {
		t.Error("no ruling at all is the guide-alone case, not this one: want false")
	}
}

// The section on asking for repairs opens by telling the renter to ask in
// writing. The site's own statement may say it, and it answers no question.
func TestAskInWriting(t *testing.T) {
	const stage = "How to ask your landlord for repairs"
	sh := &TopicShape{Slug: "repairs-and-habitability", Questions: []ShapeQuestion{{Slug: AskConcept, Question: "How do I ask for repairs?", Stage: stage}}}
	law := []QualityCitation{{SourceKind: "statute", Quote: "after notice", Locator: "§ 1", Checked: true}}
	site := []QualityCitation{{SourceKind: "editorial"}}
	days := AuditStatement{Key: "a", Concept: AskConcept, Stage: stage, Body: "Your landlord has 14 days to fix the problem after you tell them.", Citations: law}
	written := AuditStatement{Key: "b", Concept: AskConcept, Stage: stage, Body: "Tell your landlord about the problem in writing.", Citations: law}
	ours := AuditStatement{Key: "c", Concept: AskConcept, Stage: stage, Body: AskInWritingExample, Citations: site}
	fails := func(ss ...AuditStatement) bool {
		in := AuditInput{Language: "en", Statements: ss, Shape: sh, Core: []AuditConcept{{Slug: AskConcept}}}
		return slices.ContainsFunc(PageAuditChecks(in), func(f AuditFinding) bool { return f.Code == "ask-in-writing" })
	}
	if !fails(days) {
		t.Error("a section that opens with the deadline passed")
	}
	if !fails(days, written) {
		t.Error("a section that says in writing second passed")
	}
	if fails(written, days) {
		t.Error("a section that opens with the law's written request failed")
	}
	if fails(ours, days) {
		t.Error("a section that opens with the site's statement failed")
	}
	if !askStatement(ours) || askStatement(written) {
		t.Error("askStatement: only the site's own statement is one")
	}
	// The site's statement alone leaves the question open.
	in := AuditInput{Language: "en", Statements: []AuditStatement{ours}, Shape: sh, Core: []AuditConcept{{Slug: AskConcept}}}
	if len(in.Gaps()) != 1 {
		t.Errorf("gaps with only the site's statement = %d, want 1", len(in.Gaps()))
	}
	for _, f := range PageAuditChecks(AuditInput{Language: "en", Statements: []AuditStatement{ours, days}, Shape: sh, Core: []AuditConcept{{Slug: AskConcept}}}) {
		if f.Stmt == 1 && !f.Hint && (f.Code == "below-tier" || f.Code == "nonprofit-alone" || f.Code == "note-misplaced" || f.Code == "advice-in-statement" || f.Code == "voice" || f.Code == "plainness") {
			t.Errorf("the site's statement fails %s: %s", f.Code, f.Detail)
		}
	}
}

// Repairs: the law on paying for a repair sits in the last section, a
// statement that says no law was found does not, and the first statement
// of the section carries the section's warning.
func TestDeductSection(t *testing.T) {
	const other = "If it is still not fixed"
	stages := []string{"What your landlord has to fix", other, DeductStage}
	sh := &TopicShape{Slug: "repairs-and-habitability", Questions: []ShapeQuestion{{Slug: DeductConcept, Question: "Can I fix it myself and take it off the rent?", Stage: other}}}
	law := []QualityCitation{{SourceKind: "statute", Quote: "may repair", Locator: "§ 1942", Checked: true}}
	guide := []QualityCitation{{SourceKind: "gov_guidance", Quote: "never", Checked: true}}
	st := func(key, stage string, cs []QualityCitation) AuditStatement {
		return AuditStatement{Key: key, Concept: DeductConcept, Stage: stage, Body: "The law sets a notice and a cost limit for this.", Citations: cs}
	}
	find := func(ss []AuditStatement, notes ...AuditNote) map[string]int {
		in := AuditInput{Language: "en", PageKind: "playbook", Statements: ss, Notes: notes, Stages: stages, Shape: sh, Core: []AuditConcept{{Slug: DeductConcept}}}
		out := map[string]int{}
		for _, f := range PageAuditChecks(in) {
			if !f.Hint && (f.Code == "question-stage" || f.Code == "tip-missing" || f.Code == "note-misplaced") {
				out[f.Code]++
			}
		}
		return out
	}
	warn := func(key string) AuditNote {
		return AuditNote{Slug: DeductWarning, Kind: "page_note", Warns: "evict", StatementKey: key}
	}
	if got := find([]AuditStatement{st("a", DeductStage, law), st("b", DeductStage, law)}, warn("a")); len(got) != 0 {
		t.Errorf("the law in the last section with the warning on its first statement: %v", got)
	}
	if got := find([]AuditStatement{st("a", other, law)}); got["question-stage"] != 1 {
		t.Errorf("the law under the other heading: %v", got)
	}
	if got := find([]AuditStatement{st("a", DeductStage, law)}); got["tip-missing"] != 1 {
		t.Errorf("the section with no warning: %v", got)
	}
	if got := find([]AuditStatement{st("a", DeductStage, law), st("b", DeductStage, law)}, warn("b")); got["tip-missing"] != 1 || got["note-misplaced"] != 1 {
		t.Errorf("the warning on the second statement: %v", got)
	}
	nolaw := AuditNote{Slug: "no-law-guide-says", Kind: "page_note", StatementKey: "a", LinksHelp: true}
	if got := find([]AuditStatement{st("a", other, guide)}, nolaw); got["question-stage"] != 0 || got["tip-missing"] != 0 {
		t.Errorf("a no-law statement under the other heading: %v", got)
	}
	if got := find([]AuditStatement{st("a", DeductStage, guide)}, nolaw, warn("a")); got["question-stage"] != 1 {
		t.Errorf("a no-law statement in the last section: %v", got)
	}
}

// The warning of the repair and deduct section is placed only by its
// section's rule: a statement on holding back rent above it does not pull
// it up, and it does not stand in for that statement's own warning.
func TestDeductWarningPlacedBySection(t *testing.T) {
	const other = "If it is still not fixed"
	stages := []string{other, DeductStage}
	law := []QualityCitation{{SourceKind: "statute", Quote: "may", Locator: "§ 1942", Checked: true}}
	hold := AuditStatement{Key: "h", Concept: "rent-withholding", Stage: other, Body: "You can hold back part or all of your rent if the problem is serious.", Citations: law}
	fix := AuditStatement{Key: "d", Concept: DeductConcept, Stage: DeductStage, Body: "You can use repair and deduct only twice in any 12 months.", Citations: law}
	codes := func(notes ...AuditNote) []string {
		in := AuditInput{Language: "en", PageKind: "playbook", Statements: []AuditStatement{hold, fix}, Notes: notes, Stages: stages}
		var out []string
		for _, f := range PageAuditChecks(in) {
			if !f.Hint && (f.Code == "note-misplaced" || f.Code == "warning-missing" || f.Code == "tip-missing" || f.Code == "note-orphan") {
				out = append(out, fmt.Sprintf("%s@%d", f.Code, f.Stmt))
			}
		}
		return out
	}
	deduct := AuditNote{Slug: DeductWarning, Kind: "page_note", Warns: "evict", StatementKey: "d"}
	withhold := AuditNote{Slug: "withhold-risk-evict", Kind: "page_note", Warns: "evict", StatementKey: "h"}
	if got := codes(deduct, withhold); len(got) != 0 {
		t.Errorf("each warning under its own statement: %v", got)
	}
	if got := codes(deduct); !slices.Equal(got, []string{"warning-missing@1"}) {
		t.Errorf("only the section's warning on the page: %v", got)
	}
}

// On a topic with no section for leaving, the statement that answers
// whether a renter can move out over an unsafe home is where the leave
// warning sits, in whichever words it says so.
func TestLeaveSectionByQuestion(t *testing.T) {
	ss := []AuditStatement{
		{Key: "a", Concept: "rent-withholding", Body: "After you move out, your landlord sends the deposit."},
		{Key: "b", Concept: LeaveUnsafeConcept, Body: "If they do not fix them in a reasonable time, you may move out."},
		{Key: "c", Concept: LeaveUnsafeConcept, Body: "You cannot move out over a problem you caused."},
	}
	home, first := leaveSection(ss, []string{"If it is still not fixed"})
	if first != 1 || !slices.Equal(home, []int{1}) {
		t.Errorf("leaveSection = %v, %d; want [1], 1", home, first)
	}
}
