package store

import (
	"context"
	"time"

	"github.com/nazanindev/defensiverenting/internal/discover"
)

// Store is the data-access interface for the tenant-rights service.
// All methods are synchronous; the caller supplies context for cancellation/timeout.
type Store interface {
	// Browse
	ListCityJurisdictions(ctx context.Context) ([]Jurisdiction, error)
	ListAuthorableJurisdictions(ctx context.Context) ([]Jurisdiction, error)
	ListPublishedCityJurisdictions(ctx context.Context) ([]Jurisdiction, error)
	// ListPublishedHubJurisdictions is the hub-page inventory: every
	// jurisdiction of any kind with a published playbook of its own.
	ListPublishedHubJurisdictions(ctx context.Context) ([]Jurisdiction, error)
	GetJurisdictionBySlug(ctx context.Context, slug string) (Jurisdiction, error)
	// GetNearestTopicJurisdiction resolves a location to the closest guide up
	// its ancestor chain: city, else state, else country.
	GetNearestTopicJurisdiction(ctx context.Context, jurisdictionID, topicID int64, language string) (Jurisdiction, error)
	ListTopicsByJurisdiction(ctx context.Context, jurisdictionID int64, language string) ([]Topic, error)
	// ListNearestTopicGuides is that same walk for every topic at once: the
	// coverage set a location resolves to, with the guide each topic lands on.
	ListNearestTopicGuides(ctx context.Context, jurisdictionID int64, language string) ([]TopicGuide, error)
	GetTopicBySlug(ctx context.Context, slug string) (Topic, error)
	// ListTopicRegistry returns the whole canonical topic set, not just topics
	// already published somewhere. Drafting a new city must see the vocabulary
	// it is expected to reuse.
	ListTopicRegistry(ctx context.Context) ([]Topic, error)
	GetPlaybook(ctx context.Context, jurisdictionSlug, topicSlug, language string) (PlaybookWithStatements, error)

	// Search
	Search(ctx context.Context, query string, jurisdictionID *int64, language string) ([]SearchResult, error)

	// SEO
	ListSitemapURLs(ctx context.Context) ([]SitemapEntry, error)

	// Health
	Ping(ctx context.Context) error

	// Ingest
	UpsertJurisdiction(ctx context.Context, j UpsertJurisdictionParams) (Jurisdiction, error)
	UpsertSource(ctx context.Context, s UpsertSourceParams) (Source, error)
	UpsertTopic(ctx context.Context, t UpsertTopicParams) (Topic, error)
	IngestPlaybook(ctx context.Context, p IngestPlaybookParams) error
	GetEditorialSource(ctx context.Context) (Source, error)

	// Source discovery
	InsertCandidates(ctx context.Context, jurisdictionID int64, cands []discover.Candidate) (int, error)
	ListCandidates(ctx context.Context, jurisdictionID int64, status string) ([]SourceCandidate, error)
	GetCandidate(ctx context.Context, id int64) (SourceCandidate, error)
	SetCandidateStatus(ctx context.Context, id int64, status string, sourceID *int64) error
	CandidateCounts(ctx context.Context) ([]CandidateCountRow, error)

	// Source monitoring
	ListCitationsForCheck(ctx context.Context) ([]CitationCheckRow, error)
	CountUncheckableCitations(ctx context.Context) (int, error)
	CitationQuoteExists(ctx context.Context, url, quote string) (bool, error)
	// MarkSourceChecked records that the checker read this source and
	// examined its quotes; note says how the text was obtained.
	MarkSourceChecked(ctx context.Context, id int64, note string) error
	// MarkSourceUnreadable records an attempt that produced no text worth
	// examining, with the reason, and leaves last_checked_at alone.
	MarkSourceUnreadable(ctx context.Context, id int64, note string) error
	// MarkQuotesChecked stamps checked_at on every citation of this source
	// whose quote is in quotes — the ones a check run confirmed are still
	// present at the URL. Quotes that went missing are not stamped: their last
	// confirmation stays at the run that last actually saw them.
	MarkQuotesChecked(ctx context.Context, sourceID int64, fetch CheckReceipt, quotes []QuoteConfirmation) error
	// FileCheckerNote files a reviewer note from the automated checker
	// (ADR-024): the law around a quote moved, or a dated claim is about
	// to pass. The loop takes it from there.
	FileCheckerNote(ctx context.Context, key, note string) error
	StatementsGoingStale(ctx context.Context, within time.Duration) ([]StaleStatement, error)
	ListUnusedSources(ctx context.Context) ([]Source, error)

	// Concepts (ADR-011) and the reference layer built on them (ADR-012)
	ListConcepts(ctx context.Context) ([]Concept, error)
	ConceptHubTopics(ctx context.Context, language string) (map[string]string, error)
	ListTerms(ctx context.Context, language string) ([]Term, error)
	GetConceptPage(ctx context.Context, slug, language string) (ConceptPageData, error)
	// Rules pages, coverage records and gaps (ADR-028 D4, D5, D9).
	RulesAnswers(ctx context.Context, jurisdictionID int64, rulesTopicSlug, language string, drafts bool) ([]RulesAnswer, error)
	RulesGaps(ctx context.Context, jurisdictionSlug string) ([]PlaceGaps, error)
	ConceptAnsweredElsewhere(ctx context.Context, jurisdictionID, rulesTopicID int64, conceptSlug, language string) (string, error)
	FileCoverageRecord(ctx context.Context, p FileCoverageParams) error
	ListCoverageRecords(ctx context.Context) ([]CoverageRecord, error)
	ListSourceUsage(ctx context.Context) ([]SourceUsage, error)

	// Authoring
	AuthorListPlaybooks(ctx context.Context) ([]AuthorPlaybookRow, error)
	AuthorCoverage(ctx context.Context) ([]CoverageRow, error)
	AuthorQuality(ctx context.Context) ([]QualityPage, error)
	AuthorGetPlaybook(ctx context.Context, id int64) (PlaybookWithStatements, error)
	AuthorFindDraft(ctx context.Context, jurisdictionID, topicID int64, language string) (int64, error)
	AuthorUpdatePlaybook(ctx context.Context, p AuthorUpdatePlaybookParams) error
	AuthorPublishPlaybook(ctx context.Context, id int64, actor string) error
	AuthorUnpublishPlaybook(ctx context.Context, id int64, retireExistingDraft bool, actor string) error
	AuthorDeletePlaybook(ctx context.Context, id int64) error
	// Page issues (ADR-013): the invariants publishing enforces, surfaced on
	// drafts so the dashboard can mark what is not yet publishable.
	AuthorPlaybookIssues(ctx context.Context, id int64) ([]PageIssue, error)
	AuthorDraftIssues(ctx context.Context) (map[int64][]PageIssue, error)
	// Statement proposals (ADR-014): per-statement changes waiting for a
	// person's decision.
	FileProposal(ctx context.Context, p FileProposalParams) (int64, error)
	ListProposals(ctx context.Context, status string) ([]ProposalRow, error)
	GetProposal(ctx context.Context, id int64) (ProposalRow, error)
	CountPendingProposals(ctx context.Context) (int, error)
	DecideProposal(ctx context.Context, id int64, status, by, note string, snoozedUntil *time.Time) error
	ApproveProposal(ctx context.Context, p ApproveProposalParams) error
	LanguageOfStatementKey(ctx context.Context, key string) (string, error)
	// KeyPageLint, PageLintOf and SlotPageLint give the voice lint what it
	// needs to know about a statement's page (ADR-016): the risks the page
	// says once at the top, and whether its topic uses the plain layout.
	KeyPageLint(ctx context.Context, key string, playbookID int64) (PageLint, error)
	PageLintOf(ctx context.Context, playbookID int64) (PageLint, error)
	SlotPageLint(ctx context.Context, jurisdictionSlug, topicSlug, language string) (PageLint, error)
	// ListAdviceCitationsForCheck and MarkAdviceCitation let the source
	// checker confirm the quotes behind registry advice (ADR-016 A1).
	ListAdviceCitationsForCheck(ctx context.Context) ([]AdviceCheckRow, error)
	MarkAdviceCitation(ctx context.Context, id int64, found bool, note string) error
	// ListRuleValueCitationsForCheck and MarkRuleValueCitation let the
	// source checker confirm the quote behind each rule value (ADR-034 D2).
	ListRuleValueCitationsForCheck(ctx context.Context) ([]RuleValueCheckRow, error)
	MarkRuleValueCitation(ctx context.Context, id int64, found bool, note string) error
	// StatementByKey reads the statement as it currently stands, in the
	// shape a proposal carries, so a proposer can file "the same statement
	// with one thing changed".
	StatementByKey(ctx context.Context, key string) (ProposedStatement, error)
	// DriftAlreadyFiled reports whether a source-drift proposal for this
	// statement and missing quote is already waiting, snoozed, or was
	// rejected, so repeated check runs do not refile what a person has
	// already seen or decided.
	DriftAlreadyFiled(ctx context.Context, key, missingQuote string) (bool, error)
	// CloseDriftFoundAgain supersedes every waiting source-drift proposal
	// for this key and quote, because a check run found the quote on the
	// page again. Returns how many it closed.
	CloseDriftFoundAgain(ctx context.Context, key, quote, via string) (int, error)
	// Source proposals (ADR-014 D7): sources no page cites, filed for
	// deletion and decided on the same queue.
	FileUnusedSourceProposals(ctx context.Context, by string) (int, error)
	ListSourceProposals(ctx context.Context, status string) ([]SourceProposal, error)
	GetSourceProposal(ctx context.Context, id int64) (SourceProposal, error)
	CountPendingSourceProposals(ctx context.Context) (int, error)
	DecideSourceProposal(ctx context.Context, id int64, status, by, note string, snoozedUntil *time.Time) error
	ApproveSourceProposal(ctx context.Context, id int64, by string) error
}

// Actor names for the non-human write paths, recorded in updated_by and
// checked_by beside the people's first names. Constants so the same path
// cannot stamp two spellings of itself.
const (
	// ActorDraftingAgent marks writes from the AI drafting pipeline — the MCP
	// save_draft_playbook tool and the portal's generate button both save
	// through it.
	ActorDraftingAgent = "drafting agent"
	// ActorSourceCheck marks quote confirmations stamped by the automated
	// check-sources run, as opposed to a person saving or attesting.
	ActorSourceCheck = "source check"
	// ActorReviewAgent marks decisions an agent makes in the review queue
	// (ADR-021). It approves through the same path a person does, under this
	// name, and like the other non-human writers it never counts as review:
	// a statement it changes stays unreviewed until a person reads it.
	ActorReviewAgent = "review agent"
	// ActorPageLoop marks changes the page loop makes to a draft (ADR-037):
	// one failing statement at a time, each kept only if the checks say the
	// page is no worse. Like the other agents it never counts as review.
	ActorPageLoop = "page loop"
)

type AuthorUpdatePlaybookParams struct {
	ID             int64
	JurisdictionID int64
	TopicID        int64
	Language       string
	Slug           string
	Title          string
	IntroMD        string
	PageKind       string
	AuthorNotes    string
	// UpdatedBy is who is saving: the signed-in person's first name, or an
	// Actor* constant. Overwrites the previous value — "last edited by", not
	// a history.
	UpdatedBy  string
	Statements []IngestStatementParams
	// Approval marks a save that applies one decided proposal (ADR-021 D6).
	// On a live page the gate then ignores the other pending queue items:
	// the decision is about this change, and the rest stay pending, visible,
	// and still blocking Done and publish. Every other check runs in full.
	Approval bool
}

type UpsertJurisdictionParams struct {
	ParentID *int64
	Kind     string
	Name     string
	Slug     string
}

type UpsertSourceParams struct {
	URL            string
	Publisher      string
	JurisdictionID *int64
	Kind           string
}

type UpsertTopicParams struct {
	Slug string
	Name string
}

type IngestPlaybookParams struct {
	JurisdictionID int64
	TopicID        int64
	Language       string
	Slug           string
	Title          string
	IntroMD        string
	PageKind       string // "playbook"|"directory"|"faq"|"checklist"; defaults to "playbook"
	Statements     []IngestStatementParams
	Status         string // "draft" | "published"; defaults to "published" if empty
	// UpdatedBy is who is saving; see AuthorUpdatePlaybookParams.UpdatedBy.
	UpdatedBy string
	// AllowIncomplete captures a person's part-finished draft (ADR-013):
	// statements may lack citations and statute locators go unvalidated, with
	// the gaps surfacing as page issues that block publishing instead of the
	// save. Only valid with Status "draft". The drafting agent and the seeding
	// tools leave it false — their output has no excuse to be incomplete.
	AllowIncomplete bool
	// PageNote is the saver's doubt about the page as a whole, filed as a
	// page flag (ADR-025, amended 2026-10-03). Empty files nothing.
	PageNote string
}

type IngestStatementParams struct {
	BodyMD   string
	Language string
	// Key carries the statement's durable identity (ADR-014 D1) onto the row
	// this save writes. "" lets the save choose: a statement in the same slot
	// with an identical body lends its key, and otherwise a fresh one is
	// minted. Callers that edited the body must pass the key they read, or
	// the edit reads as a new claim.
	Key string
	// ConceptSlug tags the statement with a registry concept (ADR-011); ""
	// leaves it untagged. An unknown slug fails the save — the registry is
	// closed, and silently dropping a tag would hide the mistake.
	ConceptSlug string
	// StaleAfter is the date the claim stops being true, for a claim that
	// depends on one: a sunset, a figure set for one year, a program with an
	// end date (ADR-024). Nil when the claim does not depend on a date.
	StaleAfter *time.Time
	// TopicRefSlug marks the statement as a whole-topic summary (ADR-011 D7),
	// pointing at a registry topic. Mutually exclusive with ConceptSlug; the
	// save fails when both are set rather than picking one silently.
	TopicRefSlug string
	// Stage is the statement's stage heading on the page (ADR-028 D10). ""
	// keeps the stage the statement with this key already has in the slot,
	// so saves that never heard of stages do not wipe them. A stage that is
	// not one of the topic's fails the save.
	Stage string
	// ReviewerNote is what the drafting agent was unsure of about this claim
	// (ADR-018 D1): an inferred reading, a simplification, guidance-only
	// support, a figure that will go stale. The save files it as a work-item
	// proposal against the statement's key so the doubt reaches the review
	// queue instead of a document beside the portal. "" files nothing.
	ReviewerNote string
	Sources      []IngestCitationParams
}

// IngestCitationParams pairs a source row (already upserted) with its locator
// and the verbatim source line (quote) backing the citation.
type IngestCitationParams struct {
	SourceID int64
	Locator  string
	Quote    string
	// ManuallyVerified marks a citation a reviewer attested to by hand because
	// the automated fetch could not reach the source at all.
	ManuallyVerified bool
	// CheckedNow says this save confirmed the quote against the source: the
	// drafting guardrail matched it against fetched text, the authoring form
	// fetched the source live, or a reviewer attested to it by hand. When
	// false the insert inherits the newest checked_at already stored for the
	// same (source, quote) — a stored identical quote got there through a
	// verified path, but the verification happened then, not now.
	CheckedNow bool
	// CheckedBy is who confirmed the quote when CheckedNow is set: the person
	// saving, or an Actor* constant. When CheckedNow is false it is ignored —
	// the insert inherits checked_by along with checked_at, naming whoever
	// actually confirmed the quote back then.
	CheckedBy string
	// Checked is how the confirmation was made when CheckedNow is set: the
	// fetch that produced the text and the passage the quote sat in. Zero
	// for a hand attestation, which fetched nothing. Inherited alongside
	// checked_at when CheckedNow is false.
	Checked CheckReceipt
}

// CheckReceipt is the record of one confirmation: the fetch tier and
// extractor that produced the text the quote was found in, the hash of that
// normalized text, and the passage around the quote. The checker compares a
// later fetch against it (equal hash means unchanged; a differing extractor
// means the comparison may not be valid), and a drift proposal shows Context
// beside the passage that replaced it.
type CheckReceipt struct {
	Via       string // "direct" | "render"; "" when nothing was fetched
	Extractor string // "html" | "render" | "pdftotext" | "pdfgo"
	Hash      string
	Context   string
}

// QuoteConfirmation is one quote the checker found in a fetch, with the
// passage around it, for MarkQuotesChecked.
type QuoteConfirmation struct {
	Quote   string
	Context string
}
