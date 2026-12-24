package store

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/nazanindev/defensiverenting/internal/voice"
)

// The topic audit (ADR-035 D2, D3) is one grid: a row per place, a column
// per group of checks. This file is the computed checks on one page; audit.go
// loads the pages. Like the quality map it files nothing: it reads what the
// lint, the quality checks and the publish gate already compute, and adds
// the checks no one of them makes (a warning inside a statement, a note with
// no step under it, stage order, a place name in a statement).

// Audit groups, in the order the grid shows them.
const (
	AuditCoverage   = "coverage"
	AuditWarnings   = "warnings"
	AuditActionable = "actionable"
	AuditSources    = "sources"
	AuditShape      = "shape"
	AuditVoice      = "voice"
	AuditFinished   = "finished"
)

// AuditGroups is the grid's columns.
var AuditGroups = []string{AuditCoverage, AuditWarnings, AuditActionable, AuditSources, AuditShape, AuditVoice, AuditFinished}

// AuditFinding is one failing check on one page.
type AuditFinding struct {
	Group string `json:"group"`
	Code  string `json:"code"`
	// Stmt is the 1-based statement; 0 for the page.
	Stmt   int    `json:"stmt,omitempty"`
	Key    string `json:"key,omitempty"`
	Detail string `json:"detail"`
	// Part is the part of the topic shape the finding belongs to (ADR-036
	// D4): scope, tips or size. Empty for a check the shape does not own.
	Part string `json:"part,omitempty"`
	// Hint marks a finding code cannot settle: the reader decides, and the
	// grid shows it apart from failures.
	Hint bool `json:"hint,omitempty"`
}

// AuditStatement is one statement as the audit sees it.
type AuditStatement struct {
	Key       string
	Body      string
	Stage     string
	Concept   string // the concept slug the statement is tagged with, "" for none
	Citations []QualityCitation
	// HeldBy is the host of an org the statement cites that has not agreed
	// to be listed, while the live site hides such statements (ADR-029).
	HeldBy string
}

// A place with little law on a topic gets a short page (decided
// 2026-12-17). shortPages names, for a topic, the question that decides it
// and how many statements such a page holds.
type shortPage struct {
	Concept       string
	MaxStatements int
}

// shortPageWords mark the cap finding of a short page.
const shortPageWords = "this is a short page"

var shortPages = map[string]shortPage{
	"landlord-entry": {Concept: "entry-notice-period", MaxStatements: 8},
}

// Short says the page is a short one: its topic names a deciding question,
// the page answers it, and no statute, regulation or ordinance backs that
// answer. It returns the cap too.
func (in AuditInput) Short() (int, bool) {
	// The page for the country sends the reader to their state. It is not
	// a place with little law.
	if in.Shape == nil || in.Place == "" {
		return 0, false
	}
	sp, ok := shortPages[in.Shape.Slug]
	if !ok {
		return 0, false
	}
	i := firstWithConcept(in.Statements, []string{sp.Concept})
	if i < 0 {
		return 0, false
	}
	for _, c := range in.Statements[i].Citations {
		if SourceTier(c.SourceKind) <= sourceTiers["statute"] {
			return 0, false
		}
	}
	return sp.MaxStatements, true
}

// firstSectionTips are the tips that sit under a statement of the page's
// first section, on every page that carries them.
var firstSectionTips = map[string]bool{"lease-entry-rules": true}

// AuditNote is a page note or tip on the page.
type AuditNote struct {
	Slug         string
	Kind         string // page_note or tip
	Warns        string
	StatementKey string
	// LinksHelp says the note's words link to the local help page.
	LinksHelp bool
}

// AuditInput is one page as the audit sees it.
type AuditInput struct {
	Language string
	PageKind string
	Place    string // the place's name, "" for the country
	City     bool   // a city page: the shape may allow it more statements
	Title    string
	// Intro is the page's own intro lines, without the lines its topic
	// says on every page.
	Intro      string
	Stages     []string // the topic's stage list, in order
	Plain      bool
	Statements []AuditStatement
	Notes      []AuditNote
	// Core is the topic's must-answer questions, in order (topic_questions,
	// role must). NoLaw holds the concepts the place has a "searched, no law
	// found" record for.
	Core  []AuditConcept
	NoLaw map[string]bool
	// Guide holds the concepts where two searches found no law for the
	// place and the state's own guide answers the question: the guide, its
	// address and its words. A statement on one may rest on the guide.
	Guide map[string]string
	// NoStep holds the questions where two searches found the law lets
	// the renter act and sets no step for it.
	NoStep map[string]bool
	// Shape is the topic's stored shape (ADR-036 D4): title pattern, caps,
	// extras and tip use. Nil when the caller has none; then the shape
	// checks are silent.
	Shape *TopicShape
}

// The parts of a topic shape a finding can belong to.
const (
	PartScope = "scope"
	PartTips  = "tips"
	PartSize  = "size"
)

// shapePartOf sorts the audit's codes into the parts of the topic shape.
var shapePartOf = map[string]string{
	"title-pattern":        PartScope,
	"title-not-question":   PartScope,
	"intro-days":           PartScope,
	"intro-missing":        PartScope,
	"intro-off-page":       PartScope,
	"intro-long":           PartScope,
	"tip-missing":          PartTips,
	"tip-misplaced":        PartTips,
	"advice-not-used":      PartTips,
	"warning-missing":      PartTips,
	"warning-in-statement": PartTips,
	"advice-in-statement":  PartTips,
	"shared-wording":       PartSize,
	"note-orphan":          PartTips,
	"note-misplaced":       PartTips,
	"over-statements":      PartSize,
	"over-words":           PartSize,
	"statement-over-words": PartSize,
	"over-extras":          PartSize,
	OffSubject:             PartScope,
	"over-special":         PartSize,
	"question-stage":       PartSize,
	"stage-order":          PartSize,
	"ask-in-writing":       PartSize,
	"unstaged":             PartSize,
	"long-page":            PartSize,
}

// PageShapeChecks is PageAuditChecks narrowed to one part of the topic
// shape (PartScope, PartTips or PartSize): what the Quality tab shows as a
// column beside must-answer.
func PageShapeChecks(in AuditInput, part string) []AuditFinding {
	var out []AuditFinding
	for _, f := range PageAuditChecks(in) {
		if f.Part == part {
			out = append(out, f)
		}
	}
	return out
}

// AuditConcept is one core question of a topic.
type AuditConcept struct {
	Slug     string `json:"concept"`
	Question string `json:"question"`
}

// Gaps returns the core questions the page neither answers nor has a
// no-law record for: what the research step is handed. A question with a
// no-law record and a source on record that says something on it is still
// open: the page says what was found (decided 2026-12-13).
func (in AuditInput) Gaps() []AuditConcept {
	answered := map[string]bool{}
	for _, s := range in.Statements {
		// The site's own word to ask in writing answers no question: the
		// page still says what the law gives the landlord to do.
		if s.Concept != "" && !askStatement(s) {
			answered[s.Concept] = true
		}
	}
	var out []AuditConcept
	for _, c := range in.Core {
		if !answered[c.Slug] && (!in.NoLaw[c.Slug] || in.Guide[c.Slug] != "") {
			out = append(out, c)
		}
	}
	for _, c := range in.Core {
		if b, ok := in.backstopOpen(c.Slug); ok {
			out = append(out, b)
		}
	}
	return out
}

// Backstops is the older, court-made rule a page turns to when the state
// has no law on a must question (decided 2026-12-14). Where no statute or
// ruling answers what a renter can do after an entry with no notice,
// courts still use the right to quiet enjoyment and trespass against a
// landlord who keeps coming in. The page looks for that ruling before it
// says nothing was found.
var Backstops = map[string]AuditConcept{
	"entry-penalties": {Slug: "quiet-enjoyment", Question: "Has a court used the right to quiet enjoyment (to live in your home in peace) or trespass against a landlord who came into a rented home?"},
}

// backstopOpen says the page still has to search the backstop of a must
// question: the search for the question's own law is on record, no
// statement on it rests on a statute or a ruling, and the backstop has
// neither a statement nor a record of two finished searches.
func (in AuditInput) backstopOpen(concept string) (AuditConcept, bool) {
	b, ok := Backstops[concept]
	if !ok || !in.isCore(concept) {
		return b, false
	}
	searched := in.NoLaw[concept] || in.Guide[concept] != "" || in.WeakOnly(concept)
	if !searched || in.onLaw(concept) || firstWithConcept(in.Statements, []string{b.Slug}) >= 0 {
		return b, false
	}
	// Any finished pair of searches closes it. A guide the second search
	// names is no ruling, and the page already says what the guide says
	// under the must question.
	return b, !in.NoLaw[b.Slug] && in.Guide[b.Slug] == ""
}

// onLaw says a statement on the concept rests on a statute, a regulation
// or a court ruling.
func (in AuditInput) onLaw(concept string) bool {
	for _, s := range in.Statements {
		if s.Concept != concept {
			continue
		}
		for _, c := range s.Citations {
			if SourceTier(c.SourceKind) <= sourceTiers["court_ruling"] {
				return true
			}
		}
	}
	return false
}

// Silent says two searches found no law for a must question and the page
// says nothing on it: no statement, and no other source on record. The
// research agent may then search for what a guide says.
func (in AuditInput) Silent(concept string) bool {
	return in.isCore(concept) && in.NoLaw[concept] && in.Guide[concept] == "" &&
		firstWithConcept(in.Statements, []string{concept}) < 0
}

// isCore says the topic must answer the concept.
func (in AuditInput) isCore(concept string) bool {
	return slices.ContainsFunc(in.Core, func(c AuditConcept) bool { return c.Slug == concept })
}

// WeakOnly says the page answers the concept, and every statement that
// does rests on a guide or a legal aid page: none cites the law or a
// ruling.
func (in AuditInput) WeakOnly(concept string) bool {
	n := 0
	for _, s := range in.Statements {
		if s.Concept != concept {
			continue
		}
		n++
		best := noTier
		for _, c := range s.Citations {
			best = min(best, SourceTier(c.SourceKind))
		}
		if best != sourceTiers["gov_guidance"] && best != sourceTiers["nonprofit"] {
			return false
		}
	}
	return n > 0
}

// weakButForRuling reports that a question is answered from a guide or a
// legal aid page, apart from court rulings on statements that carry an open
// to-do. todo holds the keys of those statements. A statute or regulation
// anywhere on the question, or a ruling on a statement with no to-do, makes
// it false.
func (in AuditInput) weakButForRuling(concept string, todo map[string]bool) bool {
	n, rulings := 0, 0
	for _, s := range in.Statements {
		if s.Concept != concept {
			continue
		}
		n++
		best := noTier
		for _, c := range s.Citations {
			if c.SourceKind == "court_ruling" && todo[s.Key] {
				rulings++
				continue
			}
			best = min(best, SourceTier(c.SourceKind))
		}
		if best != sourceTiers["gov_guidance"] && best != sourceTiers["nonprofit"] {
			return false
		}
	}
	return n > 0 && rulings > 0
}

// reasonableTopics is the topics whose pages must say what "reasonable"
// means for the renter. Add a topic once its pages have been read for it.
var reasonableTopics = map[string]bool{"landlord-entry": true}

var (
	// reasonableNotice is reasonable notice, time or hours.
	reasonableNotice = regexp.MustCompile(`(?i)\breasonabl[ey]\b[^.]{0,40}\b(notice|times?|hours?)\b|\b(notice|times?|hours?)\b[^.]{0,30}\b(is|are|was|be|as) reasonable\b`)
	// reasonableRefuse is the limit on a renter's refusal.
	reasonableRefuse = regexp.MustCompile(`(?i)\bunreasonabl[ey]\b[^.]{0,60}\b(refus\w*|say(ing)? no|withhold\w*|consent)\b|\b(refus\w*|say(ing)? no|withhold\w*|consent)\b[^.]{0,60}\bunreasonabl[ey]\b|\b(a|no|any) (good|fair) reason\b`)
	// countOfTime is a number of hours, days or weeks.
	countOfTime = regexp.MustCompile(`(?i)\b\d+\s*(hours?|days?|weeks?)\b`)
	// reasonableSaid is a sentence that says the law gives no measure, or
	// who decides.
	reasonableSaid = regexp.MustCompile(`(?i)\b(does|do|did) not (set|say|give|define|list|spell out)\b|\bno (law|rule|statute) (sets|says|defines|gives|lists)\b|\bno set (number|time|hours)\b|\bnot (defined|spelled out)\b|\ba (judge|court) (decides|would decide|will decide|could still|may decide)\b|\bup to a (judge|court)\b`)
)

// rightMarker is a statement that gives the renter a right, a limit on the
// landlord, or a consequence, in the words the guides use.
var rightMarker = regexp.MustCompile(`(?i)\byou (can|may|could|do not have to|don't have to|have (a|the) right|are entitled|get|keep|owe|lose|still owe)\b|\b(your|the|a) landlord (can|cannot|can't|must|may|has to|is not allowed)\b|\b(a|the) (court|judge) (can|may|must|will)\b|\b(illegal|against the law|not allowed)\b`)

// auditGroupOf sorts the quality-check codes into the audit's groups.
var auditGroupOf = map[string]string{
	"below-tier":        AuditSources,
	"nonprofit-alone":   AuditSources,
	"archive-url":       AuditSources,
	"browser-tier-only": AuditSources,
	"no-locator":        AuditSources,
	"unchecked":         AuditSources,
	"plainness":         AuditVoice,
	"first-step":        AuditActionable,
	"deadline-number":   AuditActionable,
	"somewhere-to-go":   AuditActionable,
	"risks-paired":      AuditWarnings,
}

// auditHints are quality checks the audit shows as hints: ADR-027 calls the
// deadline check "a computed hint, read to confirm", and a browser-only
// source is not a fault of the page.
var auditHints = map[string]bool{"deadline-number": true, "browser-tier-only": true}

// warnWords names each risk in the words a finding uses.
var warnWords = map[string]string{
	"owe":     "you can still owe the rent",
	"evict":   "you can owe the rent and face eviction",
	"award":   "you get the money only if you win and the landlord pays",
	"condemn": "an inspector can condemn the home",
}

// PageAuditChecks runs the computed audit checks over one page.
func PageAuditChecks(in AuditInput) []AuditFinding {
	var out []AuditFinding
	add := func(group, code string, stmt int, hint bool, detail string) {
		key := ""
		if stmt > 0 {
			key = in.Statements[stmt-1].Key
		}
		out = append(out, AuditFinding{Group: group, Code: code, Part: shapePartOf[code], Stmt: stmt, Key: key, Detail: detail, Hint: hint})
	}

	// Coverage: every core question answered, or recorded as no law found.
	for _, c := range in.Gaps() {
		detail := fmt.Sprintf("no statement answers %q (%s), and no record says the law was searched", c.Question, c.Slug)
		if !in.isCore(c.Slug) {
			detail = fmt.Sprintf("this place has no statute or ruling on a must question of this page, so the page turns to the older rule courts use: %q (%s). Search the court opinions for a ruling on a rented home. If one says so, add a statement on it that says a court said it, in the section of the question it backs up. If you find none, propose no law found for %s; a second search confirms it", c.Question, c.Slug, c.Slug)
		}
		if g := in.Guide[c.Slug]; g != "" {
			detail = fmt.Sprintf("no statement answers %q (%s). Two searches found no law that answers it directly, and recorded what was found: %s. Add a statement on that source, with a note under it in the same change. If the source is the state's own guide: say what the guide says, name who publishes it, cite the guide, and attach %q. If it is a legal aid group's guide: say what it says, name the group, cite it, and attach %q.", c.Question, c.Slug, g, NoLawGuideNote, NoLawLegalAidNote)
			if n := noLawNotes[c.Slug]; n != "" {
				detail += fmt.Sprintf(" If it is a statute or a ruling on a rented home: say what it gives the renter and no more, cite it, and attach %q.", n)
			}
		}
		add(AuditCoverage, "gap", 0, false, detail)
	}

	// Two searches found nothing that helps the renter with a question:
	// the page says so in a statement of the site's own (decided
	// 2026-12-14). The statement must exist; its words are the agent's,
	// with the site's example as a guide. It stands only on that record.
	stageOf := map[string]string{}
	if in.Shape != nil {
		for _, sq := range in.Shape.Questions {
			stageOf[sq.Slug] = sq.Stage
		}
	}
	for _, c := range in.Core {
		if !in.Silent(c.Slug) {
			continue
		}
		add(AuditCoverage, "gap", 0, false,
			fmt.Sprintf("two searches found nothing that helps the renter with %q (%s), and the page says nothing on it. Add a statement of the site's own with an add move that names gap: concept %q, stage %q, one citation {\"kind\": \"editorial\"} with no quote. It says we found no law or court ruling on this question, in words that fit the question. Keep it short and plain: the warnings under it carry the risk, so the statement does not. It says the lease may answer the question and to read it, unless a warning under the statement already says so. It does not tell the renter to take a step and it names no source. Write it in your own plain words. An example to go by: %q", c.Question, c.Slug, c.Slug, stageOf[c.Slug], NoLawExample))
	}
	for i, s := range in.Statements {
		if noLawStatement(s) && !in.siteMaySay(s.Concept) {
			add(AuditWarnings, "note-misplaced", i+1, false,
				fmt.Sprintf("statement %d says the site found no law on %s, and no record of two searches that found nothing stands for this place and question: remove it", i+1, s.Concept))
		}
	}
	// The renter who reads that we found nothing is sent to local help
	// (decided 2026-12-14). A warning under the statement that links there
	// does it; where none does, the site's short note goes under it.
	helpAt, otherHelp := map[string]bool{}, map[string]bool{}
	for _, n := range in.Notes {
		switch {
		case n.Slug == NoLawHelpNote:
			helpAt[n.StatementKey] = true
		case n.LinksHelp && n.StatementKey != "":
			otherHelp[n.StatementKey] = true
		}
	}
	// A page where the law is thin says so once at the top. The short note
	// stays under each statement that says we found nothing: a renter may
	// read only that one (decided 2026-12-15).
	thinAt := map[string]bool{}
	for _, n := range in.Notes {
		if n.Slug == ThinLawNote {
			thinAt[n.StatementKey] = true
		}
	}
	thin := in.ThinLaw()
	switch {
	case thin && len(thinAt) == 0:
		add(AuditWarnings, "tip-missing", 0, false,
			fmt.Sprintf("two searches found no law for %d of the questions this page must answer, and the page does not say so at the top: attach %q with a tip move that has no key.", in.thinCount(), ThinLawNote))
	case !thin && len(thinAt) > 0:
		add(AuditWarnings, "note-misplaced", 0, false,
			fmt.Sprintf("the note %q is on the page, and fewer than %d of the questions the page must answer have no law on record: remove it", ThinLawNote, thinLawQuestions))
	case thin && !thinAt[""]:
		add(AuditWarnings, "note-misplaced", 0, false,
			fmt.Sprintf("the note %q sits under a statement: it goes at the top of the page (untip it, then a tip move with no key)", ThinLawNote))
	}
	for i, s := range in.Statements {
		site := noLawStatement(s) && in.siteMaySay(s.Concept)
		switch {
		case site && !helpAt[s.Key] && !otherHelp[s.Key]:
			add(AuditWarnings, "tip-missing", i+1, false,
				fmt.Sprintf("statement %d says we found no law, and no note under it sends the renter to local help: attach %q under it", i+1, NoLawHelpNote))
		case helpAt[s.Key] && !site:
			add(AuditWarnings, "note-misplaced", i+1, false,
				fmt.Sprintf("the note %q sits under statement %d, which is not the site's statement that we found no law: remove it", NoLawHelpNote, i+1))
		case helpAt[s.Key] && otherHelp[s.Key]:
			add(AuditWarnings, "note-misplaced", i+1, false,
				fmt.Sprintf("the note %q sits under statement %d beside a warning that already links to local help: remove it", NoLawHelpNote, i+1))
		}
	}
	if helpAt[""] {
		add(AuditWarnings, "note-misplaced", 0, false,
			fmt.Sprintf("the note %q sits at the top of the page: it goes only under the site's statement that we found no law", NoLawHelpNote))
	}

	page := voice.Page{Warns: map[string]bool{}, Tips: map[string]bool{}, Plain: in.Plain}
	for _, n := range in.Notes {
		if n.Kind == "tip" {
			page.Tips[n.Slug] = true
		} else if n.Warns != "" {
			page.Warns[n.Warns] = true
		}
	}

	// The quality checks, sorted into groups. risks-paired is renamed: the
	// audit says which warning is missing.
	q := QualityInput{Language: in.Language, PageKind: in.PageKind, Warns: page.Warns}
	for _, s := range in.Statements {
		q.Statements = append(q.Statements, QualityStatement{Body: s.Body, Citations: s.Citations, SiteWords: noLawStatement(s) || askStatement(s)})
	}
	// A statement may rest on the state's own guide where two searches
	// found no law (2026-12-09). The site's note that no law was found sits
	// under it, and the note sits nowhere else.
	// A statement may rest on the state's own guide, or on a legal aid
	// group's, where two searches found no law (decided 2026-12-09 and
	// 2026-12-10). Each has its own note, and the note sits under that
	// statement and nowhere else.
	noteAt := map[string]map[string]bool{NoLawGuideNote: {}, NoLawLegalAidNote: {}, NoLawDisagreeNote: {}}
	for _, n := range in.Notes {
		if at, ok := noteAt[n.Slug]; ok {
			at[n.StatementKey] = true
		}
	}
	bestTier := func(s AuditStatement) int {
		best := noTier
		for _, c := range s.Citations {
			best = min(best, SourceTier(c.SourceKind))
		}
		return best
	}
	// rulingOn says another statement answers the same question from a
	// court ruling or the law: the page then says both, and the guide's
	// note is the one for sources that disagree.
	rulingOn := map[string]bool{}
	for _, s := range in.Statements {
		if s.Concept != "" && bestTier(s) <= sourceTiers["court_ruling"] {
			rulingOn[s.Concept] = true
		}
	}
	// weakNote names the note a statement needs: its best source is a guide
	// or a legal aid page, and two searches found no law for its question.
	weakNote := func(s AuditStatement) string {
		if in.Guide[s.Concept] == "" || len(s.Citations) == 0 {
			return ""
		}
		switch bestTier(s) {
		case sourceTiers["gov_guidance"]:
			if rulingOn[s.Concept] {
				return NoLawDisagreeNote
			}
			return NoLawGuideNote
		case sourceTiers["nonprofit"]:
			return NoLawLegalAidNote
		}
		return ""
	}
	// The note is said once for a question: under the first statement that
	// rests on the guide. A later one on the same question, such as an
	// example, is covered by it.
	noted := map[string]bool{}
	for _, s := range in.Statements {
		if slug := weakNote(s); slug != "" && noteAt[slug][s.Key] {
			noted[s.Concept+"|"+slug] = true
		}
	}
	weakWords := map[string]string{NoLawGuideNote: "the state's guide", NoLawLegalAidNote: "a legal aid group's guide", NoLawDisagreeNote: "the state's guide, beside a court ruling that says otherwise,"}
	for _, slug := range []string{NoLawGuideNote, NoLawLegalAidNote, NoLawDisagreeNote} {
		for i, s := range in.Statements {
			if noteAt[slug][s.Key] && weakNote(s) != slug {
				add(AuditWarnings, "note-misplaced", i+1, false,
					fmt.Sprintf("the note %q sits under statement %d, which does not rest on %s alone where two searches found no law: remove it", slug, i+1, weakWords[slug]))
			}
		}
		if noteAt[slug][""] {
			add(AuditWarnings, "note-misplaced", 0, false,
				fmt.Sprintf("the note %q sits at the top of the page: it goes under the statement that rests on %s, or it goes", slug, weakWords[slug]))
		}
	}
	// A rule whose strongest source is a court ruling says a court said it
	// (decided 2026-12-10). The source line names the court, but a renter
	// should not have to read it to know the rule is a court's and not a
	// statute's. A worked example under the rule is left alone, and so is a
	// ruling cited only because it quotes the statute.
	example := map[string]bool{}
	for _, n := range in.Notes {
		if n.Slug == "money-example" {
			example[n.StatementKey] = true
		}
	}
	for i, s := range in.Statements {
		body := strings.TrimSpace(s.Body)
		if sharedStatement(s.Citations) || example[s.Key] || strings.HasPrefix(body, "For example") || courtSaid.MatchString(body) {
			continue
		}
		if restsOnRuling(s) {
			add(AuditSources, "ruling-unsaid", i+1, false,
				fmt.Sprintf("statement %d states a rule that rests on a court ruling, with no law or government guide beside it, and does not say so: say a court said it, in a few words (\"A court said\", \"Courts say\"), keep the words no stronger than the ruling, and change nothing else", i+1))
		}
	}
	// "Reasonable" with nothing after it (decided 2026-12-20). A statement
	// that says reasonable notice or reasonable hours, or that the renter may
	// not refuse unreasonably or without a good reason, gives the renter a
	// word and no way to use it. The section says what it means: the law's
	// own number where there is one, or a plain sentence that the law sets
	// none and who decides. Once in a section for each kind is enough.
	if in.Shape != nil && reasonableTopics[in.Shape.Slug] {
		type at struct {
			first int
			said  bool
		}
		seen := map[string]*at{}
		var order []string
		for i, s := range in.Statements {
			body := strings.TrimSpace(s.Body)
			said := reasonableSaid.MatchString(body)
			for kind, hit := range map[string]bool{
				"notice": reasonableNotice.MatchString(body),
				"refuse": reasonableRefuse.MatchString(body),
			} {
				if !hit {
					continue
				}
				k := s.Stage + "\x00" + kind
				a := seen[k]
				if a == nil {
					a = &at{first: i + 1}
					seen[k] = a
					order = append(order, k)
				}
				if said || (kind == "notice" && countOfTime.MatchString(body)) {
					a.said = true
				}
			}
		}
		slices.Sort(order)
		for _, k := range order {
			a := seen[k]
			if a.said {
				continue
			}
			what := "says \"reasonable\" notice, time or hours and gives no number"
			fix := "Where the stored quote gives a number or a presumption, say it. Where the law gives none, add one plain sentence with a words move that has \"explain\": true, such as: \"The law does not set a number of hours. If you and your landlord disagree, a judge decides what was reasonable.\""
			if strings.HasSuffix(k, "refuse") {
				what = "says the renter may not refuse unreasonably, or without a good reason, and does not say what that means"
				fix = "Where the stored quote says what counts, say it. Where the law does not, add one plain sentence with a words move that has \"explain\": true, such as: \"The law does not say what unreasonable means. If you and your landlord disagree, a judge decides.\" Keep the law's own word (\"you may not say no unreasonably\"): \"only if you have a good reason\" is a stricter rule than the law sets, because offering another time can be reasonable"
			}
			add(AuditActionable, "reasonable-unexplained", a.first, false,
				fmt.Sprintf("statement %d %s, and no statement in its section does. %s A number from a guide or legal aid is said as theirs, not as the law's. Change nothing else.", a.first, what, fix))
		}
	}
	// What a page says when no law answers a question directly (decided
	// 2026-12-09): the site's note for that question. It sits under the
	// statement on what the law does give, when two searches recorded one.
	// It sits at the top when the place has a "no law found" record and so
	// no statement. It sits nowhere else.
	uses := map[string]bool{}
	if in.Shape != nil {
		for _, a := range in.Shape.Advice {
			uses[a.Slug] = a.Use != "never"
		}
	}
	noteKey := map[string]string{}
	noteOn := map[string]bool{}
	for _, n := range in.Notes {
		noteKey[n.Slug], noteOn[n.Slug] = n.StatementKey, true
	}
	// A statement that rests on a court ruling, with no statute beside it,
	// tells the renter what one court decided for one person (decided
	// 2026-12-14). The site's note says a judge may decide their case
	// differently. It sits under every such statement (decided 2026-12-20;
	// before, once on a page): a renter reads the statement they came for,
	// and the second one on a page had no warning.
	if uses[RulingNote] || noteOn[RulingNote] {
		under := map[string]bool{}
		top := false
		for _, n := range in.Notes {
			if n.Slug == RulingNote {
				under[n.StatementKey] = true
				top = top || n.StatementKey == ""
			}
		}
		any := false
		for i, st := range in.Statements {
			rests := restsOnRuling(st)
			any = any || rests
			switch {
			case rests && !under[st.Key]:
				add(AuditWarnings, "tip-missing", i+1, false,
					fmt.Sprintf("statement %d rests on a court ruling with no statute beside it, and does not carry %q: attach it under statement %d", i+1, RulingNote, i+1))
			case !rests && under[st.Key]:
				add(AuditWarnings, "note-misplaced", i+1, false,
					fmt.Sprintf("the note %q sits under statement %d, which does not rest on a court ruling alone: remove it there", RulingNote, i+1))
			}
		}
		if top || (!any && noteOn[RulingNote]) {
			add(AuditWarnings, "note-misplaced", 0, false,
				fmt.Sprintf("the page carries %q where no statement rests on a court ruling alone: it goes under each statement that does, and nowhere else. Remove it", RulingNote))
		}
	}
	concepts := make([]string, 0, len(noLawNotes))
	for c := range noLawNotes {
		concepts = append(concepts, c)
	}
	slices.Sort(concepts)
	for _, concept := range concepts {
		slug := noLawNotes[concept]
		if !uses[slug] && !noteOn[slug] {
			continue
		}
		i := firstWithConcept(in.Statements, []string{concept})
		onLaw := false
		if i >= 0 {
			best := noTier
			for _, c := range in.Statements[i].Citations {
				best = min(best, SourceTier(c.SourceKind))
			}
			onLaw = best <= sourceTiers["court_ruling"]
		}
		switch {
		case in.NoLaw[concept] && i < 0:
			// A "no law found" note tells the reader about a statement. With
			// no statement on the question the page carries no note: the
			// record alone answers the gap (decided 2026-12-13).
			if noteOn[slug] {
				add(AuditWarnings, "note-misplaced", 0, false,
					fmt.Sprintf("the page carries %q and no statement here answers %s: remove it. A \"no law found\" note sits only under a statement", slug, concept))
			}
		case in.Guide[concept] != "" && onLaw:
			if !noteOn[slug] {
				add(AuditWarnings, "tip-missing", i+1, false,
					fmt.Sprintf("two searches found no law that answers %s directly, and statement %d says what the law does give: attach %q under statement %d", concept, i+1, slug, i+1))
			} else if noteKey[slug] != in.Statements[i].Key {
				add(AuditWarnings, "note-misplaced", i+1, false,
					fmt.Sprintf("the note %q goes under statement %d, which says what the law does give", slug, i+1))
			}
		case noteOn[slug]:
			add(AuditWarnings, "note-misplaced", 0, false,
				fmt.Sprintf("the page carries %q, and no record says two searches found no law for %s: remove it", slug, concept))
		}
	}
	for _, c := range PageQualityChecks(q) {
		if c.Code == "risks-paired" {
			continue // said below, with the kind of warning
		}
		if (c.Code == "below-tier" || c.Code == "nonprofit-alone") && c.Stmt > 0 {
			s := in.Statements[c.Stmt-1]
			if slug := weakNote(s); slug != "" {
				if noted[s.Concept+"|"+slug] {
					continue
				}
				c.Detail += fmt.Sprintf(". Two searches found no law here and %s answers: attach %q under statement %d", weakWords[slug], slug, c.Stmt)
			} else if in.Guide[s.Concept] == "" && in.isCore(s.Concept) {
				c.Detail += ". If you find no law that answers this, propose that finding with loop nolaw: where a second search agrees, the statement stays with the site's note under it"
			}
		}
		add(auditGroupOf[c.Code], c.Code, c.Stmt, auditHints[c.Code], c.Detail)
	}

	evictElsewhere := slices.ContainsFunc(in.Notes, func(n AuditNote) bool { return n.Warns == "evict" && n.Slug != DeductWarning })
	// Warnings. needs[i] is the risk statement i relies on the page to say.
	needs := make([]string, len(in.Statements))
	firstNeeding := map[string]int{} // risk -> 0-based statement
	for i, s := range in.Statements {
		w := voice.NeedsWarning(in.Language, s.Body)
		needs[i] = w
		// The section on paying for a repair has its own warning, placed
		// by its own rule below. A statement in it asks for no other
		// eviction warning, and its warning answers for no statement
		// outside the section.
		if w == "evict" && s.Stage == DeductStage && slices.Contains(in.Stages, DeductStage) {
			w = ""
		}
		if w != "" {
			if _, ok := firstNeeding[w]; !ok {
				firstNeeding[w] = i
			}
			if !page.Warns[w] || (w == "evict" && !evictElsewhere) {
				add(AuditWarnings, "warning-missing", i+1, false,
					fmt.Sprintf("statement %d names a step whose risk the page never says (%s): attach the note", i+1, warnWords[w]))
			}
		}
		// The lint's award words miss "can order your landlord to pay" and
		// "owes you": money a court makes the landlord pay is an award too.
		// A statement can carry two risks: the lint names one (ending a
		// lease, say), and the money a court awards is still a second.
		// The note sits under the first statement that promises the money,
		// in whichever words (decided 2026-12-15: Ohio's sat three
		// statements below the first promise).
		if _, ok := firstNeeding["award"]; !ok && promisesAward(s.Body) {
			firstNeeding["award"] = i
		}
		if w != "award" && !page.Warns["award"] && promisesAward(s.Body) &&
			!slices.Contains(voice.SaidOnceKinds(in.Language, s.Body), "award") {
			add(AuditWarnings, "warning-missing", i+1, false,
				fmt.Sprintf("statement %d says the landlord can owe the renter money and the page never says it is not automatic: attach the award note", i+1))
		}
		// A statement states the rule. It does not report what a booklet
		// says. The pages of the states whose code could not be cited were
		// written as "Legal Aid's booklet says ...", because the booklet
		// was the only source. Where the statement now cites the law, that
		// framing goes. A step reported at second hand ("It says to check
		// with a lawyer") is written as the step, whatever the source.
		if why := sourceInText(s); why != "" {
			add(AuditVoice, "source-in-text", i+1, false, fmt.Sprintf("statement %d %s", i+1, why))
		}
		// The shared statements read the same on every page (the shape's
		// order rule). The topic's wording is held here.
		if want := sharedWording(s); want != "" && collapseWS(s.Body) != want {
			add(AuditShape, "shared-wording", i+1, false,
				fmt.Sprintf("statement %d is a statement every page shares, and it does not read as the topic words it. Use these words: %q", i+1, want))
		}
		// A12, for every warning (2026-12-05): a warning is a page note,
		// never a sentence. The shared statements are held to it too: the
		// fix is the same words on every page, made page by page.
		said := map[string]bool{}
		for _, k := range voice.SaidOnceKinds(in.Language, s.Body) {
			said[k] = true
			add(AuditWarnings, "warning-in-statement", i+1, false,
				fmt.Sprintf("statement %d says the %q warning as a sentence: take the sentence out and attach the page note", i+1, k))
		}
		// The same rule for every tip and note the topic uses: what the
		// registry says is said by attaching the entry, not by writing its
		// words into a statement.
		tipSaid := map[string]bool{}
		for _, slug := range voice.RepeatedTips(in.Language, s.Body) {
			tipSaid[slug] = true
			add(AuditWarnings, "advice-in-statement", i+1, false,
				fmt.Sprintf("statement %d says what the tip %q says: take the sentence out and attach the tip", i+1, slug))
		}
		if in.Shape != nil {
			for _, a := range in.Shape.Advice {
				if tipSaid[a.Slug] {
					continue
				}
				// A warning the lint above caught is one finding, not two.
				if a.Use == "never" || (len(said) > 0 && a.Kind != "tip") {
					continue
				}
				// The statement that answers a warning's own question may
				// say the consequence as law. Ohio's statute lists what a
				// landlord can do when a renter refuses a lawful entry; that
				// sentence is the answer, with its source, and the note
				// under it is the caution. Taking it out would lose the law.
				if r := tipRules[a.Slug]; r.needed && slices.Contains(r.concepts, s.Concept) && bestTier(s) <= sourceTiers["court_ruling"] {
					continue
				}
				if sent := repeatsAdvice(s.Body, a.Body); sent != "" {
					add(AuditWarnings, "advice-in-statement", i+1, false,
						fmt.Sprintf("statement %d says what %q says (%q): take the sentence out and attach %q", i+1, a.Slug, sent, a.Slug))
				}
			}
		}
	}
	keyPos := map[string]int{}
	for i, s := range in.Statements {
		keyPos[s.Key] = i
	}
	everyPage := map[string]bool{}
	if in.Shape != nil {
		for _, a := range in.Shape.Advice {
			everyPage[a.Slug] = a.Use == "every_page"
		}
	}
	// The warning for leaving early sits where the page says the renter may
	// leave (decided 2026-12-11): under a statement in that section, never
	// under a special protection and never only at the top. The rule goes
	// by the section, so "your lease ends" counts like "you may move out".
	leaveHome, leaveFirst := leaveSection(in.Statements, in.Stages)
	if leaveFirst >= 0 {
		carried := false
		for _, n := range in.Notes {
			if !leaveNotes[n.Slug] {
				continue
			}
			carried = true
			at, on := keyPos[n.StatementKey]
			if on && slices.Contains(leaveHome, at) {
				continue
			}
			// A note that follows another moves with it: the pair rule
			// below says where.
			if lead, paired := notePairs[n.Slug]; paired && slices.ContainsFunc(in.Notes, func(o AuditNote) bool { return o.Slug == lead }) {
				continue
			}
			where := "at the top of the page"
			if on {
				where = fmt.Sprintf("under statement %d", at+1)
			}
			detail := fmt.Sprintf("the note %q sits %s; it goes in the section that says when the renter may leave: move it under statement %d", n.Slug, where, leaveFirst+1)
			for follower, lead := range notePairs {
				if lead == n.Slug && slices.ContainsFunc(in.Notes, func(o AuditNote) bool { return o.Slug == follower }) {
					detail += fmt.Sprintf(", and move %q there in the same change", follower)
				}
			}
			add(AuditWarnings, "note-misplaced", leaveFirst+1, false, detail)
		}
		if !carried {
			add(AuditWarnings, "warning-missing", leaveFirst+1, false,
				fmt.Sprintf("statement %d says the renter may leave early and the page never says the risk beside it: attach the leave warning this place's source backs under statement %d (%q, or %q with %q after it; where no source of this place backs either, %q alone)", leaveFirst+1, leaveFirst+1, "leave-risk-owe", "leave-owe-short", "leave-court-may-disagree", "leave-court-may-disagree"))
		}
	}
	for _, n := range in.Notes {
		if n.Kind == "tip" || n.Warns == "" {
			continue
		}
		if leaveNotes[n.Slug] && leaveFirst >= 0 {
			continue // placed by the rule above
		}
		if n.Slug == DeductWarning {
			continue // placed by the rule of its section
		}
		first, needed := firstNeeding[n.Warns]
		// A statement that says the risk itself still counts as the note's
		// reason: the fix there is to strip the sentence, not the note.
		if !needed {
			for i, s := range in.Statements {
				if slices.Contains(voice.SaidOnceKinds(in.Language, s.Body), n.Warns) ||
					(n.Warns == "award" && promisesAward(s.Body)) {
					first, needed = i, true
					break
				}
			}
		}
		// Where a warning sits (decided 2026-12-08): under the first
		// statement that names its step. When no statement names it, at
		// the top of the page.
		switch {
		case !needed && everyPage[n.Slug]:
			// The shape puts this note on every page of the topic, so it
			// is not an orphan. No statement names its step: the top.
			if n.StatementKey != "" {
				add(AuditWarnings, "note-misplaced", keyPos[n.StatementKey]+1, false,
					fmt.Sprintf("the note %q sits under a statement, and no statement on the page names its step: move it to the top of the page", n.Slug))
			}
		case !needed:
			add(AuditWarnings, "note-orphan", 0, false,
				fmt.Sprintf("the page carries the note %q but no statement names a step that needs it", n.Slug))
		case n.StatementKey == "":
			detail := fmt.Sprintf("the note %q sits at the top of the page, and statement %d names its step: move it under statement %d", n.Slug, first+1, first+1)
			for follower, lead := range notePairs {
				if lead == n.Slug && slices.ContainsFunc(in.Notes, func(o AuditNote) bool { return o.Slug == follower }) {
					detail += fmt.Sprintf(", and move %q there in the same change", follower)
				}
			}
			add(AuditWarnings, "note-misplaced", first+1, false, detail)
		default:
			at, on := keyPos[n.StatementKey]
			if !on {
				add(AuditWarnings, "note-misplaced", 0, false,
					fmt.Sprintf("the note %q sits under a statement that left the page: move it under statement %d", n.Slug, first+1))
			} else if at != first {
				add(AuditWarnings, "note-misplaced", at+1, false,
					fmt.Sprintf("the note %q sits under statement %d; the first statement that needs it is %d", n.Slug, at+1, first+1))
			}
		}
	}

	// A note that completes another sits where that one sits.
	where := map[string]string{}
	for _, n := range in.Notes {
		where[n.Slug] = n.StatementKey
	}
	for _, n := range in.Notes {
		lead, paired := notePairs[n.Slug]
		at, on := where[lead]
		if !paired || !on || at == n.StatementKey {
			continue
		}
		to := "to the top of the page"
		if i, ok := keyPos[at]; ok {
			to = fmt.Sprintf("under statement %d", i+1)
		}
		add(AuditWarnings, "note-misplaced", 0, false,
			fmt.Sprintf("the note %q is read together with %q and sits apart from it: move it %s", n.Slug, lead, to))
	}

	// Tips (D8). A tip sits under a statement that names its step, and the
	// court papers tip is on every page that tells the renter to answer or
	// appear. A statement may carry more than one tip when each fits it.
	hasAnswer := slices.ContainsFunc(in.Statements, func(s AuditStatement) bool { return s.Concept == "answer-the-case" })
	for _, n := range in.Notes {
		rule, ok := tipRules[n.Slug]
		if n.Kind != "tip" && !rule.needed {
			continue
		}
		at, on := keyPos[n.StatementKey]
		if rule.needed && rule.says != nil {
			home := rule.homeFor(in.Statements)
			switch {
			case len(home) == 0:
				add(AuditWarnings, "tip-misplaced", 0, false,
					fmt.Sprintf("the page carries %q and no statement names %s: remove it", n.Slug, rule.what))
			case !on || !slices.Contains(home, at):
				add(AuditWarnings, "tip-misplaced", 0, false,
					fmt.Sprintf("%q sits apart from the statement it is for: move it under statement %d, which names %s", n.Slug, home[0]+1, rule.what))
			}
			continue
		}
		if !on && rule.needed {
			if i := firstWithConcept(in.Statements, rule.concepts); i >= 0 {
				add(AuditWarnings, "tip-misplaced", 0, false,
					fmt.Sprintf("%q sits apart from the statement it is for: move it under statement %d", n.Slug, i+1))
			}
			continue
		}
		if !on {
			continue // tip-orphan is a gate issue already
		}
		if !ok {
			continue
		}
		st := in.Statements[at]
		// A tip fits when one sentence names its step and that sentence is
		// not the excluded kind (paying into court, a court filing).
		fits := slices.Contains(rule.concepts, st.Concept)
		if !fits && rule.under != nil {
			for _, sent := range strings.SplitAfter(st.Body, ". ") {
				if rule.under.MatchString(sent) && (rule.not == nil || !rule.not.MatchString(sent)) {
					fits = true
					break
				}
			}
		}
		// A tip also fits beside the tip that names its step: the copy of a
		// letter belongs with the tip that says to write one.
		if !fits && rule.beside != "" {
			fits = slices.ContainsFunc(in.Notes, func(o AuditNote) bool {
				return o.Slug == rule.beside && o.StatementKey == n.StatementKey
			})
		}
		if n.Slug == "answer-court-papers" && st.Concept == "default-judgment" {
			add(AuditWarnings, "tip-misplaced", at+1, false,
				fmt.Sprintf("the court papers tip sits under statement %d, which says what happens if the renter misses court: that statement already says it, move the tip to the statement on answering court papers", at+1))
			continue
		}
		if n.Slug == "answer-court-papers" && hasAnswer && st.Concept != "answer-the-case" {
			add(AuditWarnings, "tip-misplaced", at+1, false,
				fmt.Sprintf("the court papers tip sits under statement %d, and the page has a statement on answering court papers: move the tip there", at+1))
			continue
		}
		if !fits {
			add(AuditWarnings, "tip-misplaced", at+1, false,
				fmt.Sprintf("the tip %q sits under statement %d, which does not name %s", n.Slug, at+1, rule.what))
		}
	}
	// Which tips and notes the topic uses comes from its shape: one every
	// page carries, one no page carries.
	if in.Shape != nil {
		onPage := map[string]bool{}
		for _, n := range in.Notes {
			onPage[n.Slug] = true
		}
		// A tip the reader needs before anything else sits in the page's
		// first section (decided 2026-12-17): where the law is thin, the
		// lease is the first thing to read.
		if len(in.Statements) > 0 {
			first := in.Statements[0].Stage
			for _, n := range in.Notes {
				if !firstSectionTips[n.Slug] || n.StatementKey == "" {
					continue
				}
				for i, st := range in.Statements {
					if st.Key == n.StatementKey && st.Stage != first {
						add(AuditWarnings, "note-misplaced", i+1, false,
							fmt.Sprintf("the tip %q sits under statement %d and goes in the first section, %q: move it under the first statement there that it fits, with an untip and a tip move in one change", n.Slug, i+1, first))
					}
				}
			}
		}
		for _, a := range in.Shape.Advice {
			switch {
			case a.Use == "every_page" && !onPage[a.Slug]:
				// A tip sits under a statement that names its step. On a
				// page where no statement does (Wyoming's entry page, where
				// no law was found on what to do after a wrong entry), the
				// tip has no place, so it is not asked for.
				if r, ok := tipRules[a.Slug]; ok && a.Kind == "tip" && !r.fitsAny(in.Statements) {
					continue
				}
				at := 0
				for i, s := range in.Statements {
					if slices.Contains(tipRules[a.Slug].concepts, s.Concept) {
						at = i + 1
						break
					}
				}
				detail := fmt.Sprintf("every page of this topic carries %q and this page does not", a.Slug)
				if at > 0 {
					detail += fmt.Sprintf(": attach it under statement %d", at)
				}
				add(AuditWarnings, "tip-missing", at, false, detail)
			case a.Use == "where_it_fits" && tipRules[a.Slug].needed && !onPage[a.Slug]:
				// An entry that goes with one question: the page carries
				// it wherever it answers that question.
				i := firstWithConcept(in.Statements, tipRules[a.Slug].concepts)
				if r := tipRules[a.Slug]; r.says != nil {
					i = -1
					if home := r.homeFor(in.Statements); len(home) > 0 {
						i = home[0]
					}
				}
				if i >= 0 {
					add(AuditWarnings, "tip-missing", i+1, false,
						fmt.Sprintf("statement %d names %s and the page does not carry %q: attach it under statement %d", i+1, tipRules[a.Slug].what, a.Slug, i+1))
				} else if c := noLawSaid(in, tipRules[a.Slug].concepts); c != "" && tipRules[a.Slug].says == nil {
					// Two searches found no law on the question. The risk
					// of the step is the same, so the warning sits at the
					// top of the page.
					add(AuditWarnings, "tip-missing", 0, false,
						fmt.Sprintf("two searches found no law on %s and the page does not carry %q: attach it at the top of the page (a tip move with no key)", c, a.Slug))
				}
			case a.Use == "never" && onPage[a.Slug]:
				add(AuditWarnings, "advice-not-used", 0, false,
					fmt.Sprintf("the page carries %q, which this topic never uses: remove it", a.Slug))
			}
		}
	}

	// Actionable and shape, per statement.
	stageAt := func(name string) int { return slices.Index(in.Stages, name) }
	lastStage := -1
	var placeRe *regexp.Regexp
	if in.Place != "" {
		p := regexp.QuoteMeta(in.Place)
		placeRe = regexp.MustCompile(`\bIn ` + p + `,|\bUnder ` + p + ` law\b|\b` + p + ` law (says|gives|lets|requires|does)\b`)
	}
	words := 0
	for i, s := range in.Statements {
		n := i + 1
		body := strings.TrimSpace(s.Body)
		if !sharedStatement(s.Citations) {
			n := len(strings.Fields(body))
			// A special protections statement may run long (MaxSpecialWords).
			// The extra words are not counted against the page, so the
			// allowance does not crowd out the common case.
			if in.Shape != nil && runsLong(in.Statements, i) && in.Shape.Size.MaxStatementWords > 0 {
				n = min(n, in.Shape.Size.MaxStatementWords)
			}
			words += n
		}
		if s.HeldBy != "" {
			// The page can pass every check and still lose this statement
			// on the live site. A person asks the org, or the statement
			// rests on another source.
			add(AuditSources, "org-hides-statement", n, true,
				fmt.Sprintf("statement %d cites %s, an org that has not agreed to be listed: the live site hides this statement and the notes under it", n, s.HeldBy))
		}
		if voice.BareDeadline(body) {
			add(AuditActionable, "deadline-shape", n, false,
				fmt.Sprintf("statement %d gives a number of days without saying what they count from", n))
		}
		if in.PageKind == "playbook" && !tellsAStep(body) && !legalMarker.MatchString(body) &&
			!helpPlace.MatchString(body) && !rightMarker.MatchString(body) {
			add(AuditActionable, "renter-use", n, true,
				fmt.Sprintf("statement %d gives no step, right, limit, number or place to get help: read it for renter use", n))
		}
		if len(in.Stages) > 0 && in.PageKind == "playbook" {
			switch at := stageAt(s.Stage); {
			case s.Stage == "":
				add(AuditShape, "unstaged", n, false, fmt.Sprintf("statement %d has no stage", n))
			case at < 0:
				add(AuditShape, "unstaged", n, false, fmt.Sprintf("statement %d has the stage %q, which the topic does not list", n, s.Stage))
			case at < lastStage:
				add(AuditShape, "stage-order", n, false,
					fmt.Sprintf("statement %d (%s) comes after a later stage (%s)", n, s.Stage, in.Stages[lastStage]))
			default:
				lastStage = at
			}
		}
		if placeRe != nil {
			if m := placeRe.FindString(body); m != "" {
				add(AuditShape, "place-in-statement", n, false, fmt.Sprintf("statement %d names the place (%q): the page already says where", n, m))
			}
		}
		if m := voice.SectionRef(body); m != "" {
			add(AuditShape, "section-number", n, false, fmt.Sprintf("statement %d names a code section (%q): the source line names it", n, m))
		}
		// A special protections statement may run longer (MaxSpecialWords).
		stPage := page
		stPage.Long = in.Shape != nil && runsLong(in.Statements, i)
		for _, v := range voice.LintOn(in.Language, map[string]string{"body_md": in.withoutNoStep(s)}, stPage) {
			// The risk rules are said once, under warnings.
			if strings.Contains(v, "a court judges only afterwards") || strings.Contains(v, "tells the renter they owe nothing") {
				continue
			}
			add(AuditVoice, "voice", n, false, fmt.Sprintf("statement %d: %s", n, strings.TrimPrefix(v, "body_md: ")))
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(in.Title), "?") {
		add(AuditShape, "title-not-question", 0, false, fmt.Sprintf("the title is not a question: %q", in.Title))
	}
	if sh := in.Shape; sh != nil {
		if sh.Scope.TitlePattern != "" {
			if want := sh.Title(in.Place); strings.TrimSpace(in.Title) != want {
				add(AuditShape, "title-pattern", 0, false, fmt.Sprintf("the title is %q; the topic's title is %q", in.Title, want))
			}
		}
		for _, d := range introFindings(in) {
			add(AuditShape, d[0], 0, false, d[1])
		}
		// Caps. A statement on a never-cut extra (a defense with its
		// exceptions) may run long: that is a hint, read against the
		// topic's order rules.
		must := map[string]string{} // concept -> stage
		for _, q := range sh.Questions {
			must[q.Slug] = q.Stage
		}
		neverCut := map[string]bool{}
		for _, q := range sh.Size.Extras {
			neverCut[q.Slug] = q.NeverCut
		}
		maxStatements, maxExtras := sh.Size.MaxStatements, sh.Size.MaxExtras
		if in.City {
			maxStatements += sh.Size.CityMore
			maxExtras += sh.Size.CityMore
		}
		// The statements every page shares in the same words are not
		// counted in any cap: no page can cut them.
		counted := 0
		for _, s := range in.Statements {
			if !sharedStatement(s.Citations) {
				counted++
			}
		}
		shortCap, short := in.Short()
		if short && !in.City && shortCap < maxStatements {
			maxStatements = shortCap
		}
		if sh.Size.MaxStatements > 0 && counted > maxStatements {
			detail := fmt.Sprintf("the page has %d statements, not counting the shared ones; the topic allows %d", counted, maxStatements)
			if short && maxStatements == shortCap {
				detail = fmt.Sprintf("the page has %d statements. No law here answers the topic's first question, so "+shortPageWords+" and holds %d: merge statements that rest on the same sentence of one source, and cut what a renter can least use", counted, maxStatements)
			}
			add(AuditShape, "over-statements", 0, false, detail)
		}
		// A must question may have a second statement under a later stage
		// (the judgment, after the hearing). It fails only when none of its
		// statements sits under the question's own stage.
		inStage := map[string]bool{}
		for _, s := range in.Statements {
			if must[s.Concept] == s.Stage {
				inStage[s.Concept] = true
			}
		}
		longDefense := false
		extras := 0
		keptOnce := map[string]bool{}
		for i, s := range in.Statements {
			n := len(strings.Fields(in.withoutNoStep(s)))
			maxWords := sh.Size.MaxStatementWords
			if maxWords > 0 && runsLong(in.Statements, i) {
				// Four statements hold every protection a state gives. At
				// the usual length they dropped what a renter must do to
				// qualify (decided 2026-12-10).
				maxWords = max(maxWords, MaxSpecialWords)
			}
			if maxWords > 0 && n > maxWords {
				longDefense = longDefense || neverCut[s.Concept]
				add(AuditShape, "statement-over-words", i+1, neverCut[s.Concept],
					fmt.Sprintf("statement %d runs %d words; the topic allows %d", i+1, n, maxWords))
			}
			stage, isMust := must[s.Concept]
			if sharedStatement(s.Citations) {
				continue
			}
			if !isMust {
				// A named extra that is never cut is not one of the open
				// places: its first statement is not counted.
				if neverCut[s.Concept] && !keptOnce[s.Concept] {
					keptOnce[s.Concept] = true
				} else {
					extras++
				}
			} else if s.Stage != "" && s.Stage != stage && !inStage[s.Concept] && (s.Concept != DeductConcept || s.Stage != DeductStage) {
				add(AuditShape, "question-stage", i+1, false,
					fmt.Sprintf("statement %d answers a %q question and sits under %q", i+1, stage, s.Stage))
			}
		}
		if sh.Size.MaxWords > 0 && words > sh.Size.MaxWords {
			// A page with a long never-cut defense may bend the cap: a hint.
			add(AuditShape, "over-words", 0, longDefense,
				fmt.Sprintf("the page runs %d words; the topic allows %d", words, sh.Size.MaxWords))
		}
		if len(sh.Questions) > 0 && extras > maxExtras {
			add(AuditShape, "over-extras", 0, false,
				fmt.Sprintf("the page has %d statements beyond the must-answer questions; the topic allows %d", extras, maxExtras))
		}
		// One section does not crowd the page (decided 2026-12-09). The
		// special protections are for a few renters. Spread over many
		// short statements they took half of a page and left the common
		// case thin. They are merged, never cut: a protection stays.
		special := 0
		for _, s := range in.Statements {
			if s.Stage == StageSpecial && !sharedStatement(s.Citations) {
				special++
			}
		}
		if len(sh.Questions) > 0 && special > MaxSpecial {
			add(AuditShape, "over-special", 0, false,
				fmt.Sprintf("the page has %d statements under %q; a page holds %d at most. Merge statements on the same protection into one. Do not cut a protection", special, StageSpecial, MaxSpecial))
		}
		// A statement says the law sets no step only where two searches
		// found that. One agent not finding a step is not a finding.
		for i, s := range in.Statements {
			if strings.Contains(collapseWS(s.Body), NoStepSentence) && !in.NoStep[s.Concept] {
				add(AuditSources, "no-step-unconfirmed", i+1, false,
					fmt.Sprintf("statement %d says the law sets no step, and no second search is on record for it: take the sentence out, or propose the finding with loop nostep", i+1))
			}
		}
		// Each section that answers a must question gives the renter
		// something to do (decided 2026-12-09): a step in a statement, or a
		// tip under one. A section that only says what the law is leaves
		// the renter with nothing to act on.
		tipped := map[string]bool{}
		for _, n := range in.Notes {
			if (n.Kind == "tip" || tipRules[n.Slug].step) && n.StatementKey != "" {
				tipped[n.StatementKey] = true
			}
		}
		checked := map[string]bool{}
		for _, q := range sh.Questions {
			if q.Stage == "" || q.Stage == StageSpecial || checked[q.Stage] {
				continue
			}
			checked[q.Stage] = true
			first, acts := 0, false
			for i, s := range in.Statements {
				if s.Stage != q.Stage || sharedStatement(s.Citations) {
					continue
				}
				if first == 0 {
					first = i + 1
				}
				// Where the question is whether the renter may leave, a
				// tip is not enough: the renter needs the step the law
				// sets (decided 2026-12-10).
				if tellsAStep(s.Body) || (tipped[s.Key] && !stepFromLaw[q.Slug]) {
					acts = true
					break
				}
				// Where two searches found the law sets no step, the
				// statement says so, as a fact about the law.
				if in.NoStep[q.Slug] && strings.Contains(collapseWS(s.Body), NoStepSentence) {
					acts = true
					break
				}
			}
			switch {
			case first > 0 && !acts && in.NoStep[q.Slug] && stepFromLaw[q.Slug]:
				add(AuditActionable, "section-no-step", first, false,
					fmt.Sprintf("the section %q gives no step, and two searches found the law sets none. Say so in statement %d with a words move that adds this sentence at the end and changes nothing else: %q", q.Stage, first, NoStepSentence))
			case first > 0 && !acts && stepFromLaw[q.Slug]:
				add(AuditActionable, "section-no-step", first, false,
					fmt.Sprintf("the section %q says when the renter may leave and gives no step. Add what the law says the renter does (who to tell, what to send, how long the landlord gets), from a source. A tip does not count here. If the law sets no step, propose that finding with loop nostep; a second search confirms it before the page may say so", q.Stage))
			case first > 0 && !acts:
				add(AuditActionable, "section-no-step", first, false,
					fmt.Sprintf("the section %q tells the renter nothing to do: no statement in it gives a step and none carries a tip. Add the step the law gives (who to tell, what to send, by when), from a source. If the law gives none, attach a tip that fits statement %d", q.Stage, first))
			}
		}
	}
	// A section that sends the renter to court gives a step short of court
	// first (decided 2026-12-13): write to the landlord, complain to an
	// office. A page that goes straight to "you can sue" skips what most
	// renters do first. The step comes from a source. Where two searches
	// found none, a tip in the section stands in.
	if sh := in.Shape; sh != nil {
		tipIn, tipUnder := map[string]bool{}, map[string]bool{}
		stageOf := map[string]string{}
		for _, s := range in.Statements {
			stageOf[s.Key] = s.Stage
		}
		for _, n := range in.Notes {
			if n.Kind == "tip" && n.StatementKey != "" {
				tipIn[stageOf[n.StatementKey]] = true
				tipUnder[n.StatementKey] = true
			}
		}
		seen := map[string]bool{}
		for _, q := range sh.Questions {
			if !stepBeforeCourt[q.Slug] || q.Stage == "" || seen[q.Stage] {
				continue
			}
			seen[q.Stage] = true
			stepped := false
			for i, s := range in.Statements {
				if s.Stage != q.Stage || sharedStatement(s.Citations) {
					continue
				}
				if beforeCourtRe.MatchString(s.Body) {
					stepped = true
				}
				if !sueRe.MatchString(s.Body) || stepped {
					continue
				}
				if in.NoStep[q.Slug] {
					// Two searches found no step short of court. The section
					// then opens with the site's own statement that says so,
					// and a tip under it gives the renter something to do
					// (decided 2026-12-14). A statement about court never
					// leads the section.
					head := slices.IndexFunc(in.Statements, func(h AuditStatement) bool { return h.Stage == q.Stage })
					switch {
					case !noLawStatement(in.Statements[head]):
						add(AuditActionable, "court-first", i+1, false,
							fmt.Sprintf("the section %q sends the renter to court in statement %d, and two searches found no step to take first. Open the section with a statement of the site's own, in an add move that names court-first: concept %q, stage %q, one citation {\"kind\": \"editorial\"} with no quote, placed before statement %d. It says we looked for a law or court ruling that gives the renter something to do short of court and found none, and that the lease may say what the landlord must do. Write it in your own short plain words. An example: %q In the same change attach under it (key \"new\") a tip that gives the renter something to do, such as the one on writing down each entry. Attach %q under the new statement too", q.Stage, i+1, q.Slug, q.Stage, head+1, NoStepExample, NoLawHelpNote))
					case !tipUnder[in.Statements[head].Key]:
						add(AuditActionable, "court-first", head+1, false,
							fmt.Sprintf("the section %q opens with the site's statement that no step short of court was found, and no tip sits under it. Attach a tip that fits statement %d, so the renter has something to do before court", q.Stage, head+1))
					}
					break
				}
				add(AuditActionable, "court-first", i+1, false,
					fmt.Sprintf("the section %q tells the renter to go to court in statement %d and gives no step to take first. Add a statement before it with the step a source gives: writing to the landlord, a notice, a complaint to an office. The state's own guide for renters is a source for this. If no statute and no state guide gives one, propose that finding with loop nostep for %s; a second search confirms it", q.Stage, i+1, q.Slug))
				break
			}
		}
	}
	// The section on asking for repairs opens by telling the renter to ask
	// in writing, whether or not a law says the request must be written
	// (decided 2026-12-23). Where the law says it, the statement cites the
	// law. Where it does not, the site says it in a statement of its own.
	if sh := in.Shape; sh != nil {
		for _, q := range sh.Questions {
			if q.Slug != AskConcept || q.Stage == "" {
				continue
			}
			head := slices.IndexFunc(in.Statements, func(h AuditStatement) bool { return h.Stage == q.Stage })
			if head < 0 || saysInWriting.MatchString(in.Statements[head].Body) {
				continue
			}
			add(AuditActionable, "ask-in-writing", head+1, false,
				fmt.Sprintf("the section %q opens with statement %d, which does not tell the renter to ask in writing. If a statement in the section already says so from its source, move it to the head of the section with an order move. If the quote of statement %d says the request is written, say so with a words move. If no source on the page says it, open the section with a statement of the site's own, in an add move that names ask-in-writing: concept %q, stage %q, one citation {\"kind\": \"editorial\"} with no quote, placed before statement %d. It tells the renter to ask in writing and says nothing about what the law requires. Write it in your own short plain words. An example: %q", q.Stage, head+1, head+1, q.Slug, q.Stage, head+1, AskInWritingExample))
		}
	}
	// Repairs has a last section for paying for a repair and taking it off
	// the rent (decided 2026-12-24). It shows only where the law lets the
	// renter do it: a statement that says no law was found stays with the
	// other options. The first statement of the section carries the
	// section's own warning, whatever its words say, and the warning sits
	// nowhere else.
	if slices.Contains(in.Stages, DeductStage) {
		noLaw, warnAt := map[string]bool{}, map[string]bool{}
		for _, n := range in.Notes {
			if strings.HasPrefix(n.Slug, "no-law-") {
				noLaw[n.StatementKey] = true
			}
			if n.Slug == DeductWarning {
				warnAt[n.StatementKey] = true
			}
		}
		other := ""
		if sh := in.Shape; sh != nil {
			for _, q := range sh.Questions {
				if q.Slug == DeductConcept {
					other = q.Stage
				}
			}
		}
		head := -1
		for i, s := range in.Statements {
			none := noLaw[s.Key] || noLawStatement(s)
			switch {
			case s.Stage == DeductStage && s.Concept != DeductConcept:
				add(AuditShape, "question-stage", i+1, false,
					fmt.Sprintf("statement %d sits under %q and does not answer whether the renter can pay for a repair and take it off the rent: move it to the section whose question it answers with a label move that sets its stage, and an order move in the same change", i+1, DeductStage))
			case s.Stage == DeductStage && none:
				add(AuditShape, "question-stage", i+1, false,
					fmt.Sprintf("statement %d says no law was found on paying for a repair, and it sits under %q: that section is only for a place whose law allows it. Move it under %q with a label move that sets its stage, and an order move in the same change", i+1, DeductStage, other))
			case s.Stage != DeductStage && s.Stage != "" && s.Concept == DeductConcept && !none && !sharedStatement(s.Citations) && bestTier(s) <= sourceTiers["court_ruling"]:
				add(AuditShape, "question-stage", i+1, false,
					fmt.Sprintf("statement %d gives the law on paying for a repair and taking it off the rent, and it sits under %q: it goes under %q, the last section of the page. Use a label move that sets its stage and an order move that puts it after every other section, in one change", i+1, s.Stage, DeductStage))
			}
			if s.Stage == DeductStage && head < 0 {
				head = i
			}
		}
		if head >= 0 && !warnAt[in.Statements[head].Key] {
			add(AuditWarnings, "tip-missing", head+1, false,
				fmt.Sprintf("statement %d opens the section %q and does not carry %q: attach it under statement %d", head+1, DeductStage, DeductWarning, head+1))
		}
		for key := range warnAt {
			if head >= 0 && key == in.Statements[head].Key {
				continue
			}
			at := slices.IndexFunc(in.Statements, func(s AuditStatement) bool { return s.Key == key })
			add(AuditWarnings, "note-misplaced", at+1, false,
				fmt.Sprintf("the note %q goes only under the first statement of the section %q: remove it from where it sits", DeductWarning, DeductStage))
		}
	}
	// A statement on another topic's question (decided 2026-12-21). The
	// shape says what is not here. The old drafts of some topics are full
	// of it, and a statement could leave only to meet a cap, so a page of
	// nine lockout statements could not be cleared. The label decides.
	if sh := in.Shape; sh != nil {
		for i, s := range in.Statements {
			if home := offSubject[sh.Slug][s.Concept]; home != "" && !sharedStatement(s.Citations) {
				add(AuditShape, OffSubject, i+1, false,
					fmt.Sprintf("statement %d answers a question that belongs on the %s page, not here: remove it, in a change that names %s with this statement's key. Move a note under it that another statement needs in the same change. If its words do answer a question of this page, give it that label instead", i+1, home, OffSubject))
			}
		}
	}
	// Where the road ends (decided 2026-12-20). The section that opens with
	// a step before court also tells the renter that court is there, as the
	// last and hardest step. Where the law of the place gives a remedy, a
	// statement says so from its source, and the site's note sits under the
	// first such statement (2026-12-23). Where none does, the note sits
	// under the first step: the site cannot say what a court will do.
	if sh := in.Shape; sh != nil && slices.ContainsFunc(sh.Advice, func(a ShapeAdvice) bool { return a.Slug == LastStepNote }) {
		noteUnder := map[string]bool{}
		for _, n := range in.Notes {
			if n.Slug == LastStepNote {
				noteUnder[n.StatementKey] = true
			}
		}
		seen := map[string]bool{}
		for _, q := range sh.Questions {
			if !stepBeforeCourt[q.Slug] || q.Stage == "" || seen[q.Stage] {
				continue
			}
			seen[q.Stage] = true
			head, step, court, noted := -1, -1, -1, -1
			for i, s := range in.Statements {
				if s.Stage != q.Stage {
					continue
				}
				if head < 0 {
					head = i
				}
				if step < 0 && beforeCourtRe.MatchString(s.Body) {
					step = i
				}
				if court < 0 && courtIsThere.MatchString(s.Body) {
					court = i
				}
				if noteUnder[s.Key] {
					noted = i
				}
			}
			if head < 0 {
				continue
			}
			if step < 0 {
				step = head
			}
			switch {
			case court < 0 && noted < 0:
				add(AuditActionable, "last-step-missing", step+1, false,
					fmt.Sprintf("the section %q never tells the renter that court is there as the last step. Where a statute or ruling of this place says what a court can give, or that the renter may end the lease, add a statement on it from that source, after the first step. Where none does, attach the note %q under statement %d", q.Stage, LastStepNote, step+1))
			case court >= 0 && noted < 0:
				// A statement that sends the renter to court carries the
				// warning too (decided 2026-12-23). Before, the note left
				// the page once a statement named court from a source, so
				// the pages that said most about court warned least.
				add(AuditActionable, "last-step-missing", court+1, false,
					fmt.Sprintf("statement %d tells the renter about going to court and no warning sits under it: attach the note %q under statement %d", court+1, LastStepNote, court+1))
			case court >= 0 && noted != court:
				add(AuditWarnings, "note-misplaced", noted+1, false,
					fmt.Sprintf("the note %q sits under statement %d, and statement %d is the first that tells the renter about court: move the note under statement %d (untip it and tip it there, in one change)", LastStepNote, noted+1, court+1, court+1))
			}
		}
		if noteUnder[""] {
			add(AuditWarnings, "note-misplaced", 0, false,
				fmt.Sprintf("the note %q sits at the top of the page: it goes under the first step of its section, or nowhere", LastStepNote))
		}
	}
	// A statement that cites a statute speaks as the law (decided
	// 2026-12-13). Naming a guide as the one speaking ("A county court
	// guide says") makes the rule read as someone's opinion. A statement
	// that rests on a guide alone names it, under the no-law note.
	underNoLaw := map[string]bool{}
	for _, n := range in.Notes {
		if strings.HasPrefix(n.Slug, "no-law-") {
			underNoLaw[n.StatementKey] = true
		}
	}
	for i, s := range in.Statements {
		if sharedStatement(s.Citations) || underNoLaw[s.Key] || !guideSaysRe.MatchString(s.Body) {
			continue
		}
		if slices.ContainsFunc(s.Citations, func(c QualityCitation) bool {
			return c.SourceKind == "statute" || c.SourceKind == "regulation"
		}) {
			add(AuditSources, "guide-named", i+1, false,
				fmt.Sprintf("statement %d cites a statute and says a guide says it. Say the rule as the law's, with a words move that takes out the words naming the guide and changes nothing else. Put what the statute says first", i+1))
		}
	}
	// The caps gate plain-layout topics already (finished group). On other
	// topics they are a hint until the topic's spec sets its own.
	if in.Shape == nil && !in.Plain && in.PageKind == "playbook" {
		if len(in.Statements) > PlainMaxStatements {
			add(AuditShape, "long-page", 0, true, fmt.Sprintf("the page has %d statements (the plain layout allows %d)", len(in.Statements), PlainMaxStatements))
		} else if words > PlainMaxPageWords {
			add(AuditShape, "long-page", 0, true, fmt.Sprintf("the page runs %d words (the plain layout allows %d)", words, PlainMaxPageWords))
		}
	}
	return out
}

// awardOwedRe is money a court makes the landlord pay the renter, in the
// words the lint's award rule does not know.
var awardOwedRe = regexp.MustCompile(`(?i)\b(court|judge) can (order|make) your landlord (to )?pay|\borders your landlord to pay\b|\bmust pay you\b|\bcan owe you\b|\bowes you (your|up to|\d)|\byou can ((also|then|still|later|only|now) )?(recover|ask for \d+ times)\b|\bmoney you may recover\b|\bcan be taken to court for the harm\b|\b(court|judge|it) (may|can) (also )?award\b|\baward (you )?(costs|money|damages)\b|\bcourt[^.]*\bmust refund\b` +
	// Found by reading every Breaking a Lease page (2026-12-11): a court
	// that "may end your lease and order your landlord to pay", a court
	// that "can order twice the deposit", "make your landlord pay you",
	// "you are owed $2,000", and "your landlord owes double".
	`|\b(court|judge) (can|may)\b[^.]{0,60}\border your landlord to pay\b|\b(court|judge) can (also )?order (twice|double|triple|\d+ times|court costs)\b` +
	`|\bmake your landlord pay you\b|\byou are owed \$[\d,]+|\blandlord owes (double|twice|triple|\d+ times)\b` +
	// Found on Ohio's landlord entry page (2026-12-15): "you can ask a
	// court for money to cover your losses".
	`|\bask (a|the) (court|judge) for money\b|\bmoney to cover your (losses|costs)\b` +
	// Found on Indiana's landlord entry page (2026-12-23): "the court may
	// decide how much money is owed for harm done".
	`|\b(court|judge) (may|can) decide how much money\b|\bhow much money is owed\b`)

// ownMoney is the renter's own deposit or rent, described as money they can
// get back: "return the deposit you can recover under the deposit law". The
// landlord owes it without a court, so it is not an award (decided
// 2026-12-15: Nebraska's note moved off the statement on suing).
var ownMoney = regexp.MustCompile(`(?i)\b(deposit|rent) (that )?you can (also )?recover\b`)

// promisesAward says a statement promises money a court makes the landlord
// pay. The renter's own money coming back does not count; a second promise
// in the same statement still does.
func promisesAward(body string) bool {
	return awardOwedRe.MatchString(ownMoney.ReplaceAllString(body, "$1"))
}

var (
	// namesSource is a booklet or brochure named in a statement's words.
	namesSource = regexp.MustCompile(`(?i)\b(?:booklet|brochure)s?\b`)
	// reportedStep is a step told at second hand.
	reportedStep = regexp.MustCompile(`(?i)\b(?:it|the (?:booklet|brochure|guide)) says to\b`)
)

// sourceInText says why a statement fails source-in-text, or "".
func sourceInText(s AuditStatement) string {
	if m := reportedStep.FindString(s.Body); m != "" {
		return fmt.Sprintf("reports a step at second hand (%q): write the step itself", m)
	}
	if m := namesSource.FindString(s.Body); m != "" {
		for _, c := range s.Citations {
			if (c.SourceKind == "statute" || c.SourceKind == "regulation") && strings.TrimSpace(c.Quote) != "" {
				return fmt.Sprintf("names a %s in its words though it cites the law: state the rule plainly and let the citation carry the source", strings.ToLower(m))
			}
		}
	}
	return ""
}

// payAndBenefits is the wording of the shared statement on pay and
// benefits. 2026-12-06: "In most cases" was added, because the CFPB quote
// behind it says most creditors, and the sentences that repeated the court
// papers tip were cut.
const payAndBenefits = "In most cases, your landlord can take money from your pay or benefits only after winning in court. The court must issue a judgment (the court's final decision) that you owe the debt."

var payAndBenefitsRe = regexp.MustCompile(`(?i)\bpay or benefits\b`)

// sharedWording returns the words a shared statement must read, or "" for
// a statement that is not one of them.
func sharedWording(s AuditStatement) string {
	if sharedStatement(s.Citations) && payAndBenefitsRe.MatchString(s.Body) {
		return payAndBenefits
	}
	return ""
}

// NoLawExample shows an agent what the site's own statement says where two
// searches found no law, no ruling and no guide that helps the renter with
// a question (decided 2026-12-14). The statement must be on the page. Its
// words are the agent's: the example is a guide, not a fixed text.
const NoLawExample = "We looked for a law or court ruling on this and found none. Where the law says nothing, your lease may answer it. Read what your lease says."

// RulingNote is the site's note under a statement that rests on a court
// ruling: the ruling decided one case, and a judge may decide the renter's
// case differently.
const RulingNote = "court-ruling-one-case"

// restsOnRuling says the statement's rule is a court's: it cites a ruling,
// and beside it only the site's own rules or a legal aid page, which are
// not law. A statute, a regulation, a ruling that quotes the statute or a
// government guide beside the ruling carries the statement instead: a
// complaint procedure from an agency's guide is not a court's rule because a
// ruling is cited with it (decided 2026-12-14). The words "a court said" and
// the note that a ruling decides one case use this one test.
func restsOnRuling(s AuditStatement) bool {
	if sharedStatement(s.Citations) {
		return false
	}
	rulings := 0
	for _, c := range s.Citations {
		switch {
		case c.SourceKind == "court_ruling" && !quotesStatute.MatchString(c.Locator):
			rulings++
		case c.SourceKind == "court_ruling", SourceTier(c.SourceKind) <= sourceTiers["gov_guidance"]:
			return false
		}
	}
	return rulings > 0
}

// The Repairs section on paying for a repair and taking it off the rent:
// its question, its heading and the warning its first statement carries.
const (
	DeductConcept = "repair-and-deduct"
	DeductStage   = "Paying for a repair yourself"
	DeductWarning = "repair-deduct-risk-evict"
)

// AskConcept is the question on how to ask for a repair. Its section opens
// with a statement that tells the renter to ask in writing.
const AskConcept = "repair-request-in-writing"

// AskInWritingExample shows an agent the site's own statement that opens
// the section where no source on the page says the request is written.
const AskInWritingExample = "Ask your landlord in writing to fix the problem. A letter, an email or a text all count. Say what is wrong and put the date on it."

var saysInWriting = regexp.MustCompile(`(?i)\b(in writing|written (notice|request|letter)|a letter|write to your landlord)\b`)

// askStatement says the statement is the site's own word to ask in
// writing: it cites only the site, sits on the asking question and says so.
func askStatement(s AuditStatement) bool {
	if s.Concept != AskConcept || len(s.Citations) == 0 || !saysInWriting.MatchString(s.Body) {
		return false
	}
	for _, c := range s.Citations {
		if c.SourceKind != "editorial" {
			return false
		}
	}
	return true
}

// NoStepExample shows an agent the site's statement that opens a section
// where two searches found no step short of court.
const NoStepExample = "We looked for a law or court ruling that gives you a step to take before court when your landlord comes in without notice. We found none. Your lease may say when your landlord can come in. Read what it says."

// siteMaySay says the site's own "we found none" statement may stand on
// the question: two searches found nothing the renter can use, or two
// searches found no step short of court for it.
func (in AuditInput) siteMaySay(concept string) bool {
	return (in.NoLaw[concept] && in.Guide[concept] == "") || (stepBeforeCourt[concept] && in.NoStep[concept])
}

// ThinLawNote is the site's note at the top of a page where two searches
// found no law for thinLawQuestions or more of the questions the topic
// must answer. A topic uses it once the note is in its shape.
const (
	ThinLawNote      = "thin-law"
	thinLawQuestions = 2
)

// thinCount is how many must questions have no law on record: both
// searches found none, whether or not a guide then answered. A record that
// the law gives no step before court is not counted: most states give
// none, and a state with a full entry law is not a place where the law
// says little.
func (in AuditInput) thinCount() int {
	n := 0
	for _, c := range in.Core {
		if in.NoLaw[c.Slug] {
			n++
		}
	}
	return n
}

// ThinLaw says the page carries the note at its top.
func (in AuditInput) ThinLaw() bool {
	return in.Shape != nil && slices.ContainsFunc(in.Shape.Advice, func(a ShapeAdvice) bool { return a.Slug == ThinLawNote }) &&
		in.thinCount() >= thinLawQuestions
}

// NoLawHelpNote is the site's note under a statement that says we found no
// law: it sends the renter to local help. A warning under the statement
// that already links there stands in for it.
const NoLawHelpNote = "no-law-ask-local-help"

var foundNoLaw = regexp.MustCompile(`(?i)\bfound (no|none)\b`)

// noLawStatement says the statement is the site's own word that nothing
// was found: it cites only the site and says we found no law or ruling.
func noLawStatement(s AuditStatement) bool {
	if len(s.Citations) == 0 || !foundNoLaw.MatchString(s.Body) {
		return false
	}
	for _, c := range s.Citations {
		if c.SourceKind != "editorial" {
			return false
		}
	}
	return true
}

// SharedWording is sharedWording for a statement as a save carries it: the
// words a words move must bring when it fixes shared-wording.
func SharedWording(body string) string {
	if payAndBenefitsRe.MatchString(body) {
		return payAndBenefits
	}
	return ""
}

// repeatsAdvice returns the sentence of a statement that says what a
// registry entry says, or "". It is a word-level test and a strict one: a
// sentence repeats an entry only when it and one sentence of the entry
// have nearly the same content words, each way. A statement that touches a
// tip's subject shares some of its words and is not flagged; a first try
// that asked for less flagged plain rules of law ("The law gives your
// landlord 30 days to send it").
func repeatsAdvice(body, advice string) string {
	split := func(text string) []string {
		return strings.FieldsFunc(text, func(r rune) bool { return r == '.' || r == '!' || r == '?' })
	}
	for _, entry := range split(advice) {
		ew := sentenceWords(entry)
		if len(ew) < 3 {
			continue
		}
		for _, sent := range split(body) {
			sw := sentenceWords(sent)
			if len(sw) < 3 {
				continue
			}
			shared := 0
			for w := range sw {
				if ew[w] {
					shared++
				}
			}
			// Three shared words out of four is not a repeat: "Get your
			// landlord's permission in writing first" shares landlord,
			// writing and first with a tip about asking for money back, and
			// says something else. Three count only when they are the
			// whole of both sentences.
			if shared == 3 && (len(sw) > 3 || len(ew) > 3) {
				continue
			}
			if shared >= 3 && shared*4 >= len(sw)*3 && shared*4 >= len(ew)*3 {
				return strings.TrimSpace(sent)
			}
		}
	}
	return ""
}

// tipRule says which statement a tip may sit under (ADR-035 D8): one tagged
// with one of the concepts, or one whose words match under and not not.
// StageLeave is the section that says when a renter may leave early.
const StageLeave = "When you can leave early"

// leaveNotes is the warnings for leaving early: the renter may have the
// right, and can still owe the rent if a court sees it differently.
// The site's own line, that a court might disagree, is one too: a place
// whose source backs no more carries it alone.
var leaveNotes = map[string]bool{"leave-risk-owe": true, "leave-owe-short": true, "leave-repairs-sue-rent": true, "leave-court-may-disagree": true}

// leaveRight matches words that tell a renter they may leave or that the
// lease ends. leaveBar matches a statement that says when they may not.
var (
	leaveRight = regexp.MustCompile(`(?i)\b(move out|moving out|moved out|you leave|leave over|end(s|ed|ing)? (your|the|a|that) (lease|rental agreement|agreement|rental|tenancy)|(your|the) (lease|rental agreement|agreement|tenancy) (ends|is ended|will end|may end|can end|can stop|is over|does not end)|lease (or agreement )?ended|terminat\w+|cancel\w* (your|the) lease|constructive(ly)? evict\w*|forced out)\b`)
	leaveBar   = regexp.MustCompile(`(?i)^(you cannot|you can not|you may not|a court will not|this does not|it does not)\b`)
)

// leaveSection returns where the leave warning may sit and where it is
// asked for. home is every statement in the leave section but the ones that
// say when a renter may not leave. first is the first of them whose words
// say the renter may leave, or -1: a section that only says what the
// landlord owes, or how to sue for repairs, promises no exit and needs no
// warning.
//
// A topic with no such section goes by the words (decided 2026-12-13): a
// statement that says the renter may end the lease is where the warning
// sits, whatever its section.
func leaveSection(ss []AuditStatement, stages []string) (home []int, first int) {
	first = -1
	hasSection := slices.Contains(stages, StageLeave) ||
		slices.ContainsFunc(ss, func(s AuditStatement) bool { return s.Stage == StageLeave })
	if !hasSection {
		for i, s := range ss {
			// The statement that answers whether a renter can move out
			// over an unsafe home is one too, in whichever words it says
			// so: "you may move out" was missed (2026-12-24).
			byQuestion := s.Concept == LeaveUnsafeConcept && leaveRight.MatchString(s.Body) && !leaveBar.MatchString(strings.TrimSpace(s.Body))
			if s.Stage != StageSpecial && (renterEndsLease.MatchString(s.Body) || byQuestion) {
				home = append(home, i)
				if first < 0 {
					first = i
				}
			}
		}
		return home, first
	}
	for i, s := range ss {
		if s.Stage != StageLeave {
			continue
		}
		body := strings.TrimSpace(s.Body)
		if leaveBar.MatchString(body) {
			continue
		}
		home = append(home, i)
		if first < 0 && leaveRight.MatchString(body) {
			first = i
		}
	}
	return home, first
}

// LeaveUnsafeConcept is the question on moving out because the home is not
// safe to live in.
const LeaveUnsafeConcept = "constructive-eviction"

// renterEndsLease is a statement that tells the renter they may end the
// lease or move out early.
var renterEndsLease = regexp.MustCompile(`(?i)\byou (can|may|could) (then |also )?(end|terminate|cancel|break|get out of) (your|the|this) (lease|rental agreement|agreement|tenancy)\b|\byou (can|may|could) (then |also )?(move out|leave) (early|before (your|the) lease ends)\b`)

// notePairs names the note each of these is read together with. The short
// rent warning is backed by a state's source; the line that a court might
// disagree is the site's own and follows it (000070).
var notePairs = map[string]string{"leave-court-may-disagree": "leave-owe-short"}

// NoLawGuideNote is the site's note under a statement that rests on the
// state's own guide because no law was found.
const NoLawGuideNote = "no-law-guide-says"

// courtSaid matches a statement that says its rule is a court's.
var courtSaid = regexp.MustCompile(`(?i)\b(courts?|judges?|ruling|rulings|ruled)\b`)

// quotesStatute matches the locator of a ruling cited because it quotes the
// statute, where the statute's own site cannot be read.
var quotesStatute = regexp.MustCompile(`(?i)\bquoting (IC \d|[^,;]*§|[^,;]*\bCode\b)`)

// NoLawDisagreeNote is the site's note under a statement that rests on
// the state's guide where a lower court's ruling on a rented home, in a
// statement of its own, says otherwise.
const NoLawDisagreeNote = "no-law-sources-disagree"

// NoLawLegalAidNote is the site's note under a statement that rests on a
// legal aid group's guide because no law was found.
const NoLawLegalAidNote = "no-law-legal-aid-says"

// StageSpecial is the section for protections a few renters have: abuse,
// military service, age or disability. MaxSpecial is how many statements a
// page gives it.
const (
	StageSpecial = "Special protections"
	MaxSpecial   = 4
	// MaxSpecialWords is how long one of those statements may run.
	MaxSpecialWords = voice.PlainLongWords
)

// withoutNoStep returns a statement's words without the site's sentence
// that the law sets no step, where two searches confirmed it. The sentence
// is the site's own and fixed, so it does not count toward the statement's
// length: a statement at the cap could otherwise never take it.
func (in AuditInput) withoutNoStep(s AuditStatement) string {
	body := strings.TrimSpace(s.Body)
	if in.NoStep[s.Concept] && strings.HasSuffix(collapseWS(body), NoStepSentence) {
		return strings.TrimSpace(strings.TrimSuffix(collapseWS(body), NoStepSentence))
	}
	return body
}

// NoStepSentence is what a statement says where the law lets the renter
// act and sets no step for it.
const NoStepSentence = "The law does not set a notice you must give or a time you must wait."

// stepFromLaw is the questions whose section needs a step in a statement:
// a tip under one is not enough.
var stepFromLaw = map[string]bool{"constructive-eviction": true}

// stepBeforeCourt is the questions whose section may send the renter to
// court only after a step short of court.
var stepBeforeCourt = map[string]bool{"entry-penalties": true}

// NeedsStepSearch says a "no step" finding can be proposed for the question.
func NeedsStepSearch(concept string) bool { return stepFromLaw[concept] || stepBeforeCourt[concept] }

// OffSubject is the check on a statement that answers another topic's
// question.
const OffSubject = "off-subject"

// offSubject is, for a topic, the questions its shape sends to another
// page, and the page each goes to.
var offSubject = map[string]map[string]string{
	"landlord-entry": {
		"illegal-lockout":             "Locked Out",
		"utility-shutoff-protection":  "Locked Out",
		"abandoned-property":          "Locked Out",
		"court-eviction-only":         "Eviction",
		"time-to-move-after-judgment": "Eviction",
		"just-cause-eviction":         "Eviction",
	},
}

// LastStepNote is the site's note that court and moving out are the last
// steps, for a section where no law of the place gives a court remedy.
const LastStepNote = "court-or-move-out"

// courtIsThere is a statement that tells the renter a court is an option:
// suing, a court order, money a court can award.
var courtIsThere = regexp.MustCompile(`(?i)\b(sue|suing|small claims|lawsuit)\b|\b(a|the) (court|judge) (can|may|could|must|will)\b|\b(ask|go to|take .{0,30} to) (a |the )?(court|judge)\b|\bin court\b|\bcourt order\b`)

// sueRe is a statement sending the renter to court.
var sueRe = regexp.MustCompile(`(?i)\byou (can|may|could) (then |also )?(sue|take (your|the) landlord to court|file (a|an) ([a-z]+ ){0,2}(case|lawsuit|claim|suit|action))\b|\bsue (your|the) landlord\b|\bsmall claims\b|\bif you win in court\b|\byou (can|may|could) (then |also )?(ask|go to) (a |the )?(court|judge)\b`)

// beforeCourtRe is a step short of court: the renter writes, tells, asks
// or complains.
var beforeCourtRe = regexp.MustCompile(`(?i)\b(write|send|give|tell|ask|talk to|call|email|notify) (to )?(your|the) landlord\b|\b(write|writing|wrote) to (them|him|her|your landlord|the landlord)\b|\b(a|your) (letter|written (notice|objection|request|complaint))\b|\bin writing\b|\b(complain|report (it|this|the)|file a complaint)\b`)

// guideSaysRe is a statement that names a guide as the one speaking.
var guideSaysRe = regexp.MustCompile(`(?i)\b(guide|handout|handbook|booklet|brochure|pamphlet|fact sheet)\b[^.]{0,30}\b(says?|explains?|states?)\b`)

// noLawNotes is the site's note for each question, by concept, that a page
// carries when no law answers the question directly.
var noLawNotes = map[string]string{
	"constructive-eviction": "no-law-unsafe-home",
	"duty-to-mitigate":      "no-law-new-renter",
	"entry-notice-period":   "no-law-entry-notice",
	"lock-change-rules":     "no-law-locks",
	"rent-withholding":      "no-law-withhold-rent",
	"repair-and-deduct":     "no-law-repair-deduct",
	"grace-period":          "no-law-grace-period",
	"late-fees":             "no-law-late-fees",
	"partial-payments":      "no-law-part-rent",
}

// LongListConcept is the question whose answer is a list: what a landlord
// must keep working. The first statement on it that holds a list may run
// to MaxSpecialWords, so the list is not cut to fit (decided 2026-12-11).
const LongListConcept = "habitability-standard"

// runsLong says whether statement i may run to MaxSpecialWords: a special
// protections statement, or the page's one list of what must work. The
// words past the usual cap are not counted against the page.
func runsLong(ss []AuditStatement, i int) bool {
	if ss[i].Stage == StageSpecial {
		return true
	}
	isList := func(s AuditStatement) bool {
		return s.Concept == LongListConcept && strings.Contains(s.Body, "\n- ")
	}
	if !isList(ss[i]) {
		return false
	}
	for _, s := range ss[:i] {
		if isList(s) {
			return false
		}
	}
	return true
}

// noLawSaid returns the first of the concepts the place has a "no law
// found" record for and the site has a note for, or "".
func noLawSaid(in AuditInput, concepts []string) string {
	for _, c := range concepts {
		if in.NoLaw[c] && noLawNotes[c] != "" {
			return c
		}
	}
	return ""
}

// firstWithConcept is the position of the first statement tagged with one
// of the concepts, or -1.
func firstWithConcept(ss []AuditStatement, concepts []string) int {
	return slices.IndexFunc(ss, func(s AuditStatement) bool { return slices.Contains(concepts, s.Concept) })
}

type tipRule struct {
	concepts []string
	// needed: a page that answers one of the concepts carries the entry
	// under that statement, on every topic that uses it.
	needed bool
	under  *regexp.Regexp
	not    *regexp.Regexp
	// says narrows a needed entry to the statement whose words it is
	// about: one that answers the concept, or sits in the same section,
	// and matches. Where no such statement is on the page, the entry is
	// not needed and has nowhere to sit.
	says *regexp.Regexp
	// step: the entry tells the renter what to do, so the statement it
	// sits under gives its section a step (a page note is otherwise not
	// counted as one).
	step bool
	// beside: another tip this one may sit next to, under any statement.
	beside string
	what   string
}

// homeFor is the statements a needed entry with says may sit under, in page
// order: those that answer one of its concepts, or share a section with one
// that does, and whose words match.
func (r tipRule) homeFor(ss []AuditStatement) []int {
	stages := map[string]bool{}
	for _, s := range ss {
		if slices.Contains(r.concepts, s.Concept) {
			stages[s.Stage] = true
		}
	}
	var out []int
	for i, s := range ss {
		if (slices.Contains(r.concepts, s.Concept) || stages[s.Stage]) && r.says.MatchString(s.Body) {
			out = append(out, i)
		}
	}
	return out
}

// fitsAny says some statement on the page can carry the tip: it answers one
// of the tip's concepts, or one of its sentences names the tip's step.
func (r tipRule) fitsAny(ss []AuditStatement) bool {
	for _, st := range ss {
		if slices.Contains(r.concepts, st.Concept) {
			return true
		}
		if r.under == nil {
			continue
		}
		for _, sent := range strings.SplitAfter(st.Body, ". ") {
			if r.under.MatchString(sent) && (r.not == nil || !r.not.MatchString(sent)) {
				return true
			}
		}
	}
	return false
}

var tipRules = map[string]tipRule{
	// Landlord entry (decided 2026-12-11). Saying no to an entry and
	// changing the locks can each break the lease, so the statement that
	// answers either question carries the eviction warning, whatever its
	// words say. The rule goes by the question and not by the wording: a
	// rule that looks for exact words misses the next wording.
	"refuse-entry-risk": {
		concepts: []string{"refuse-entry"},
		needed:   true,
		step:     true,
		what:     "saying no to an entry",
	},
	"change-locks-risk": {
		concepts: []string{"lock-change-rules"},
		needed:   true,
		step:     true,
		what:     "changing the locks",
	},
	"entry-log": {
		concepts: []string{"entry-penalties", "records-and-evidence", "landlord-harassment"},
		what:     "what to do after an entry that broke the rules",
	},
	// A first step that needs no law: asking the landlord in writing for
	// notice (decided 2026-12-15).
	"ask-notice-in-writing": {
		concepts: []string{"entry-penalties", "entry-notice-period"},
		what:     "notice, or what to do after an entry with no notice",
	},
	"lease-entry-rules": {
		concepts: []string{"entry-notice-period", "entry-allowed-reasons"},
		what:     "notice or the reasons a landlord may come in",
	},
	"sue-in-small-claims": {
		concepts: []string{"deduction-itemization"},
		needed:   true,
		what:     "what the landlord may take from the deposit",
	},
	"owe-court-decides": {
		// The statement on what a renter owes after leaving early gives
		// the rule. The landlord may claim more, and a court settles it.
		// It goes under the statement that says what the renter owes,
		// not under one that only says the landlord must re-rent
		// (decided 2026-12-10).
		concepts: []string{"duty-to-mitigate"},
		needed:   true,
		says:     regexp.MustCompile(`(?i)\bowe[sd]?\b|\bclaim\b|\bsue you\b|\blosses\b|\bloss\b|money lost|take money|get from you|get money from you|pay the rest|hold you responsible|have to pay`),
		what:     "what you may owe after leaving early",
	},
	"answer-court-papers": {
		// rent-debt-collection is the shared statement on being sued for a
		// debt: on a topic with no eviction case it is the one statement
		// that names court papers.
		concepts: []string{"answer-the-case", "eviction-court-process", "rent-debt-collection"},
		what:     "answering court papers or going to court",
	},
	"ask-for-a-receipt": {
		under: regexp.MustCompile(`(?i)\bpay(s|ing|ment)?\b|\bpaid\b|\boffer`),
		not:   regexp.MustCompile(`(?i)into (the )?court|court registry|to the (court )?clerk`),
		what:  "paying the landlord",
	},
	"plan-in-writing": {
		under: regexp.MustCompile(`(?i)\bagree|\baccept|payment plan|\bsettle|\bmediat`),
		what:  "an agreement with the landlord",
	},
	"keep-a-record": {
		under:  regexp.MustCompile(`(?i)(complain|ask|tell|write|notice|letter|request)[^.]*\blandlord\b|\blandlord\b[^.]*(in writing|written notice)|\b(ask(ed|ing)?|request)\b[^.]*\brepairs?\b|\b(written|repair) (notice|request)\b`),
		not:    regexp.MustCompile(`(?i)\b(file|filed|filing)\b[^.]*\b(court|answer|objection)`),
		beside: "ask-notice-in-writing",
		what:   "writing or complaining to the landlord",
	},
}

// MaxIntroWords is how long a page's own intro lines may run. The topic's
// lines before and after them are not counted.
const MaxIntroWords = 60

var introDayRe = regexp.MustCompile(`(?i)\b(\d+)(?:[ -](?:full|business|calendar|working|court))?[ -]days?\b`)

// introLeft is what a page's own intro lines may name only while a
// statement on the page still covers it. Pages lose statements that belong
// to another topic, and the intro went on promising them.
var introLeft = []struct {
	what string
	re   *regexp.Regexp
}{
	{"lockouts", regexp.MustCompile(`(?i)\block(ed|s|ing)? (you )?out\b|\blockouts?\b|\bchang(e|es|ing) (the|your) locks\b`)},
	{"utility shutoffs", regexp.MustCompile(`(?i)\bshut(s|ting)? ?offs?\b|\butilit(y|ies)\b`)},
	{"court steps", regexp.MustCompile(`(?i)\bcourt papers\b|\bhearings?\b|\bjudgments?\b|\bcourt orders? (a|the) (renter|tenant) out\b`)},
	{"the deposit", regexp.MustCompile(`(?i)\bdeposits?\b`)},
}

// introFindings checks a page's own intro lines on a topic whose shape says
// what they give (ADR-036 D4, part 1). Each finding is a code and a detail.
//
// The lines give the number of days in the statement that answers the
// topic's named question, and no other number of days: the intro and the
// statement cannot disagree. They name nothing the page no longer covers.
func introFindings(in AuditInput) [][2]string {
	sh := in.Shape
	if sh == nil || sh.Scope.IntroGives == "" || in.Language != "en" {
		return nil
	}
	var out [][2]string
	intro := strings.TrimSpace(in.Intro)
	days := func(text string) []string {
		var ns []string
		for _, m := range introDayRe.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(ns, m[1]) {
				ns = append(ns, m[1])
			}
		}
		return ns
	}
	if intro == "" {
		// The page's own lines were cleared when the topic got its lines
		// (decided 2026-12-12). The loop writes them page by page.
		return [][2]string{{"intro-missing", "the page has no intro lines of its own: write them with an intro move, as the topic's intro rule says"}}
	}
	said := days(intro)
	var want []string
	i := firstWithConcept(in.Statements, []string{sh.Scope.IntroGives})
	if i >= 0 {
		want = days(in.Statements[i].Body)
	}
	switch {
	case i >= 0 && len(want) > 0 && len(said) == 0:
		out = append(out, [2]string{"intro-days", fmt.Sprintf("the intro does not say how many days statement %d gives (%s days): say it in the page's own intro lines, with an intro move", i+1, strings.Join(want, ", "))})
	default:
		for _, n := range said {
			if !slices.Contains(want, n) {
				where := "no statement on the page answers that question"
				if i >= 0 {
					where = fmt.Sprintf("statement %d, which answers that question, does not give that number", i+1)
				}
				out = append(out, [2]string{"intro-days", fmt.Sprintf("the intro says %s days and %s: the intro gives only the days that statement gives", n, where)})
			}
		}
	}
	for _, l := range introLeft {
		if !l.re.MatchString(intro) {
			continue
		}
		on := false
		for _, s := range in.Statements {
			if l.re.MatchString(s.Body) {
				on = true
				break
			}
		}
		if !on {
			out = append(out, [2]string{"intro-off-page", fmt.Sprintf("the intro names %s and no statement on the page covers that: the intro says only what the page covers", l.what)})
		}
	}
	if n := len(strings.Fields(intro)); n > MaxIntroWords {
		out = append(out, [2]string{"intro-long", fmt.Sprintf("the page's own intro lines run %d words; they may run %d", n, MaxIntroWords)})
	}
	return out
}
