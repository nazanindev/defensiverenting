// Package voice enforces the editorial voice rules (.claude/skills/
// editorial-voice) as save-time invariants for renter-facing text.
// The audience may have weak reading skills and be mid-crisis; text must
// land on the first read and translate cleanly. Citation quotes are exempt
// everywhere: they must stay verbatim source text.
package voice

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// maxSentenceWords is the longest sentence the voice rules allow, for every
// supported language. Spanish prose for the same content often runs a bit
// longer than English; if that turns out to make this cap too strict once
// real Spanish drafts hit it, split it into a per-language value then, with
// evidence, rather than guessing an adjustment now.
const maxSentenceWords = 25

// MaxStatementWords is the longest a statement body may run. A statement is
// one claim a renter can act on (ADR-003); a rule with its exceptions and
// its remedy is three claims and reads as three statements. The loop of
// ADR-022 showed what happens without a cap: every fix adds a condition and
// none removes a sentence, and a statement grows into a paragraph.
//
// The cap was 90 until 2026-09-24. At 90, agents fitting a statement under
// the line reached for denser, harder words, which the voice rules exist to
// prevent. 120 is the hard stop; the agents aim for about 80 and split or cut
// a fact when a statement runs long, never trade a plain phrase for a short
// technical one.
const MaxStatementWords = 120

type bannedRule struct {
	re  *regexp.Regexp
	fix string
}

// explainRule allows an official term a renter will meet in real life (court
// papers, program applications, lease language) that has no plain drop-in
// replacement, but only when the same text block explains it in plain words:
// a parenthetical right after the term, or "<term> means ...". The same
// BLOCK, not the same page: statements are projected standalone onto concept
// pages (ADR-012), so an explanation elsewhere on the page does not travel
// with the statement.
type explainRule struct {
	term *regexp.Regexp
	// explained matches an occurrence of the term that carries its
	// explanation, so term-matches-but-explained-doesn't means a bare use.
	explained *regexp.Regexp
	hint      string
	// gloss is the explanation a save may add by itself (see Explain). It is
	// set only where one fixed wording is right in every statement. Empty
	// means the right words depend on the source, so a person writes them.
	gloss string
}

// adds marks the rule's explanation as fixed text a save may insert.
func (r explainRule) adds(gloss string) explainRule {
	r.gloss = gloss
	return r
}

// mustExplain builds an explainRule. markers is the language's alternation of
// "this term is being defined" phrases ("means|is when" / "significa|es
// cuando"); hint is a complete example of the term with its explanation,
// shown in the violation so the agent can converge in one retry.
func mustExplain(termPattern, markers, hint string) explainRule {
	return explainRule{
		term:      regexp.MustCompile(`(?i)\b(?:` + termPattern + `)\b`),
		explained: regexp.MustCompile(`(?i)\b(?:` + termPattern + `)\b[\s,]*(?:\(|(?:` + markers + `)\b)`),
		hint:      hint,
	}
}

// Definition markers per language, for mustExplain.
const (
	enMarkers = `means|is when|is where`
	esMarkers = `significa|es cuando|quiere decir`
)

// ruleset is one language's banned-word and spelled-out-number rules. The
// dash, sentence-length, and percent-needs-dollar-example checks below are
// language-agnostic and run for every supported language unconditionally.
type ruleset struct {
	banned []bannedRule
	// spelledNum flags a spelled-out count before a time/count unit, e.g.
	// "thirty days" — renter-facing numbers must be digits.
	spelledNum *regexp.Regexp
	// allowedTerms are official names a renter will meet in real life (court
	// forms, program names). They are stripped before the banned-word scan so
	// naming them, with a plain-words explanation, stays legal.
	allowedTerms *regexp.Regexp
	// moneyMultiplier + moneyWord together flag multiplied money amounts
	// ("3 times the deposit", "double the rent") that carry no worked dollar
	// example — the same failure the percent rule catches. A stressed reader
	// should never have to do the multiplication themselves.
	moneyMultiplier *regexp.Regexp
	moneyWord       *regexp.Regexp
	// riskyStep finds a statement telling the renter they can end the
	// lease, move out and stop paying, withhold rent, or take money off
	// the rent (repair and deduct, even a statement only giving its limits:
	// Nazanin 2026-10-29, a reader can act on any of them alone). Each of these is
	// decided by a court only afterwards, so the same statement must carry
	// the risk (riskWarning): it travels alone onto concept pages.
	riskyStep, riskWarning *regexp.Regexp
	// noOwe finds a statement telling the renter they owe nothing (no rent,
	// no money, no fee). A landlord can still sue, and if a court sides with
	// the landlord the renter owes after all (Nazanin 2026-10-06: never say
	// "you owe no money" without that reminder or a pointer to legal help).
	// Only a reminder about being sued, court, still owing, or legal help
	// satisfies it (noOweWarning); "you may owe rent" elsewhere does not.
	noOwe, noOweWarning *regexp.Regexp
	// inspectStep finds a statement telling the renter to call or ask for a
	// code inspection. For very bad conditions an inspector can declare the
	// home unfit and order everyone out, so the same statement must say so
	// (inspectWarning). This is editorial guidance from legal aid, not a
	// rule of law: the warning cites the site's editorial source.
	inspectStep, inspectWarning *regexp.Regexp
	// police finds a statement that mentions calling the police or 911. For
	// some renters police make things worse, and whether to call is theirs to
	// judge, so the site never instructs it (policeOrder) and offers it only
	// as a choice (policeChoice) beside a route that does not involve police
	// (policeAlt). A sentence about being in danger (policeDanger) is left as
	// it is: that is safety, not the rental dispute.
	police, policeOrder, policeChoice, policeAlt, policeDanger *regexp.Regexp
	// award finds a statement promising money a court or agency awards
	// against the landlord (a multiple of the rent or deposit, a penalty,
	// money for losses, a lawsuit). A renter reads that as money that simply
	// arrives, so the same statement says it comes only if they win
	// (awardWin) and the landlord actually pays (awardPaid). A duty the
	// landlord owes without any case (returning a deposit, deposit interest)
	// is not an award.
	award, awardToYou, awardWin, awardPaid *regexp.Regexp
	// timeSpan matches one time period ("30 days"); three or more in one
	// block with no ordering cue (orderCue) is a pile of deadlines nobody can
	// act on: either the steps happen in an order that must be written out,
	// or they are separate cases that belong in separate statements.
	timeSpan *regexp.Regexp
	orderCue *regexp.Regexp
	// explain lists official terms that must carry a plain-words explanation
	// in the same text block (see explainRule). Unlike allowedTerms, which
	// only permits a name, these are permitted-if-explained.
	explain []explainRule
}

var enRuleset = ruleset{
	banned: []bannedRule{
		// Legal jargon: say what happens instead.
		{regexp.MustCompile(`(?i)\bvoid\b`), `say what happens: "the court will not enforce it" or "does not count, even if you signed it"`},
		{regexp.MustCompile(`(?i)\bunenforceable\b`), `say what happens: "the court will not enforce it"`},
		{regexp.MustCompile(`(?i)\bwaiv(e|es|ed|er|ers|ing)\b`), `use "give up"`},
		// A stressed renter cannot tell from "exempt" or "exception" whether
		// they are covered: name who is left out (Nazanin, 2026-09-23).
		{regexp.MustCompile(`(?i)\bexempt(s|ed|ion|ions)?\b`), `say who the rule does not cover: "this rule does not apply to ..."`},
		{regexp.MustCompile(`(?i)\bexceptions?\b`), `name who or what is left out: "this rule does not apply to ..." or "... unless ..."`},
		{regexp.MustCompile(`(?i)\bremed(y|ies)\b`), `use "what you can do about it" or name the options`},
		{regexp.MustCompile(`(?i)\bpursuant\b`), `use "under" or "because of"`},
		{regexp.MustCompile(`(?i)\bprovisions?\b`), `use "part of the lease" or "rule"`},
		{regexp.MustCompile(`(?i)\bnotwithstanding\b`), `use "even if" or "despite"`},
		{regexp.MustCompile(`(?i)\b(herein|hereby|thereof|aforementioned|forthwith)\b`), `plain words only`},
		{regexp.MustCompile(`(?i)\bprior to\b`), `use "before"`},
		{regexp.MustCompile(`(?i)\butiliz(e|es|ed|ing)\b`), `use "use"`},
		{regexp.MustCompile(`(?i)\bshall\b`), `use "must"`},
		{regexp.MustCompile(`(?i)\bcommenc(e|es|ed|ing|ement)\b`), `use "start"`},
		{regexp.MustCompile(`(?i)\bterminat(e|es|ed|ing|ion)\b`), `use "end", like "end your lease" or "a notice ending your tenancy"`},
		{regexp.MustCompile(`(?i)\bdwellings?\b`), `use "home"`},
		{regexp.MustCompile(`(?i)\bpremises\b`), `use "the home" or "the property"`},
		{regexp.MustCompile(`(?i)\bin the event (that|of)\b`), `use "if"`},
		{regexp.MustCompile(`(?i)\b(thereafter|subsequently|subsequent to)\b`), `use "after" or "after that"`},
		{regexp.MustCompile(`(?i)\bin accordance with\b`), `use "under"`},
		{regexp.MustCompile(`(?i)\bremit(s|ted|ting|tance)?\b`), `use "pay" or "send"`},
		{regexp.MustCompile(`(?i)\bmonies\b`), `use "money"`},
		{regexp.MustCompile(`(?i)\bhabitab(le|ility)\b`), `use "fit to live in" (naming the warranty of habitability once, with a plain explanation, stays legal)`},
		{regexp.MustCompile(`(?i)\bfacilitat(e|es|ed|ing)\b`), `use "help"`},
		{regexp.MustCompile(`(?i)\bendeavor(s|ed|ing)?\b`), `use "try"`},
		// "damages" hides two meanings; English splits them for free. Harm to
		// the home is "damage" (no s), so bare "damages" is the legal-award
		// sense wearing a costume.
		{regexp.MustCompile(`(?i)\bdamages\b`), `two meanings, pick one: for money a court awards say "money the landlord must pay you"; for harm to the home use "damage" (no s)`},
		{regexp.MustCompile(`(?i)\beligib(le|ility)\b`), `use "qualify": "you may qualify" or "who can get this"`},
		{regexp.MustCompile(`(?i)\b(collections? (process|agenc(y|ies))|to collections?)\b`), `say what happens: "a debt collector may contact you, and it can hurt your credit"`},
		{regexp.MustCompile(`(?i)\bpartial payments?\b`), `use "paying part of the rent" or "part of your rent"`},
		{regexp.MustCompile(`(?i)\bperiods? of \d+`), `drop "period of": say the count directly, like "30 days"`},
		// Figurative language: breaks in translation.
		{regexp.MustCompile(`(?i)\bmental model\b`), `figurative; say "this page explains"`},
		{regexp.MustCompile(`(?i)\bnavigat(e|es|ed|ing|ion)\b`), `figurative; name the concrete action`},
		{regexp.MustCompile(`(?i)\blandscape\b`), `figurative; name the concrete thing`},
		{regexp.MustCompile(`(?i)\bleverag(e|es|ed|ing)\b`), `figurative; use "use"`},
		{regexp.MustCompile(`(?i)\bempower(s|ed|ing|ment)?\b`), `figurative; say what the reader can do`},
		{regexp.MustCompile(`(?i)\bjourney\b`), `figurative; name the concrete process`},
		{regexp.MustCompile(`(?i)\brule of thumb\b`), `figurative; state the rule plainly`},
		// Slang: plain is not casual. A renter reading a legal right should
		// read it in the words the law and the lease use, kept simple.
		{regexp.MustCompile(`(?i)\b(rent )?hikes?\b`), `slang; say "rent increase"`},
		{regexp.MustCompile(`\b(OK|ok|okay|Okay)\b`), `slang; say "permission", "agreement" or "approval"`},
		{regexp.MustCompile(`(?i)\bfridges?\b`), `slang; say "refrigerator"`},
		{regexp.MustCompile(`(?i)\bkick(s|ed|ing)? (you |them |someone )?out\b`), `slang; say "make you leave" or "evict"`},
		{regexp.MustCompile(`(?i)\b(cops?|stuff|gonna|a bunch of|tons of|pricey)\b`), `slang; use the plain standard word`},
		{regexp.MustCompile(`(?i)\bbug problems?\b`), `slang; say "insects" or "pests"`},
		{regexp.MustCompile(`(?i)\bkeep in mind\b`), `drop it; state the fact directly`},
		{regexp.MustCompile(`(?i)\bas the law sets out\b`), `drop it; say the rule itself`},
		{regexp.MustCompile(`(?i)(^|[^.\w])net\b`), `banned word "net": say what is left, like "the rent the landlord gets, minus the costs of renting it again"`},
	},
	spelledNum:      regexp.MustCompile(`(?i)\b(two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|twenty|thirty|sixty|ninety)[- ](day|week|month|year|hour|time)s?\b`),
	allowedTerms:    regexp.MustCompile(`(?i)\b(fee waivers?|warrant(y|ies)? of habitability)\b`),
	moneyMultiplier: regexp.MustCompile(`(?i)\b(double|triple|twice|\d+\s*(x|times))\b`),
	riskyStep:       regexp.MustCompile(`(?i)\byou (can|may|could)( also)? (end|terminate|break|cancel) (your|the) (lease|tenancy|rental agreement)|\b(move|moving) out and stop (paying|owing)|\byou (can|may|could)( also)? (stop paying|withhold|hold back|pay less)( your| the| full| part of your)? rent|\brent withholding\b|\byou (can|may|could)( also)? (hold back|withhold) (part|some|all|part or all|some or all|any)( of)?( your| the)? rent|\byou (can|may|could)\b[^.]{0,80}\b(take|subtract|deduct)\b[^.]{0,25}\b(cost|amount|payment)s?\b[^.]{0,30}\b(off|out of|from) (your|the|their)( next| monthly| future)? rent|\b(law|act|\d+),? (that )?(lets?|allows?) (you|many tenants|tenants|renters)\b[^.]{0,60}\b(take|subtract|deduct)\b[^.]{0,40}\b(off|out of|from) (your|their|the)( next| monthly| future)? rent|\byou (can|may|could)( also)? (use )?repair and deduct\b|\boption: fix it yourself and (subtract|take|deduct)\b|\brepair and deduct\b|\b(take|taking|took|subtract|subtracting|deduct|deducting|deducts)\b[^.]{0,40}\b(off|out of|from) (your|the|their)( next| monthly| future)? rent\b|\brent (is |can be |will be )?abated\b|\b(choose|use|get|ask for) (a )?rent abatement\b|\b(your )?rent (can|will) go down\b|\b(stop|stops) owing rent\b|\byou (do not|don't) have to pay (your )?(regular |full )?rent\b|\bskip (paying )?(the |your )?rent\b|\bpay less rent\b|\b(offset|set off)\b[^.]{0,30}\brent\b`),
	noOwe:           regexp.MustCompile(`(?i)\byou (do not|don't|will not|won't|would not|wouldn't) owe (any|more|the|future|further|that)?\s*(rent|money|fees?|penalt(y|ies))\b|\b(owe|owes) (no|nothing)\b|\bowe little or no\b|\b(released|free|freed) (without penalty )?from (any |all )?(further |future |more )?(rent|payments?)\b`),
	noOweWarning:    regexp.MustCompile(`(?i)\b(sues?|sued|suing|lawsuit|court|legal help|legal aid|lawyer)\b|\bstill owe\b`),
	police:          regexp.MustCompile(`(?i)\b(police|911|cops?)\b`),
	policeOrder:     regexp.MustCompile(`(?i)(^|[.!?]\s+)(then |first |also )?(call|contact|phone|get) (the )?(police|911|cops)\b`),
	policeChoice:    regexp.MustCompile(`(?i)\b(if you feel safe|you can (choose|decide|ask)|you may (choose|want)|your choice|it is up to you|you decide|if you call the police)\b`),
	policeAlt:       regexp.MustCompile(`(?i)\b(legal aid|lawyer|write down|photos?|videos?|tenant (hotline|helpline|union)|311|keep (a )?records?|witness|ask someone to stay|the steps on this page)`),
	policeDanger:    regexp.MustCompile(`(?i)\b(in danger|unsafe right now|you are hurt|threatens? you with (harm|violence)|emergency)\b`),
	award:           regexp.MustCompile(`(?i)\b(\d+ times|double|triple|twice) (the|your|a|that|what)\b|\bup to \$[\d,]+|\b(civil )?penalt(y|ies)\b|\bmoney (for your losses|the landlord must pay you)|\b(sue|lawsuit|small claims)\b[^.]{0,80}\b(money|\$[\d,]+|rent|deposit|damage)`),
	awardToYou:      regexp.MustCompile(`(?i)\b(pay|pays|paid|owes?|award|give)s? you\b|\byou (can|may|could|might) ((also|then|still|later|only|now) )?(get|recover|collect|win|receive|be owed|sue)\b`),
	awardWin:        regexp.MustCompile(`(?i)\b(if|when|only if) (you|the court|a court|a judge|the (agency|commission)) (win|wins|finds|rules|decides|orders)|\bwin (your|the) case\b`),
	awardPaid:       regexp.MustCompile(`(?i)\b(landlord|they) (actually )?pays?\b|\bcollect(ing)? (the|this|that) money\b|\bget paid\b`),
	inspectStep:     regexp.MustCompile(`(?i)\b(call|ask|request|report|contact|file a complaint with|complain to)\b(?:D\.C\.|[^.]){0,80}\b(inspect(or|ion)s?|code enforcement|code office|code department|building department|department of buildings|health department|housing code)\b`),
	inspectWarning:  regexp.MustCompile(`(?i)\b(condemn(s|ed)?|order (everyone|you) (to leave|out)|make everyone leave|unfit to live in|have to move out|must move out)`),
	riskWarning:     regexp.MustCompile(`(?i)\b(you (can|could|may|might|would) (still |then )?owe|risks?\b|risky|sue you|evict you|eviction case|legal help|lawyer|legal aid|take (legal action|you to court)|court (later )?(rules|disagrees|decides))`),
	moneyWord:       regexp.MustCompile(`(?i)\b(deposit|rent|damages|amount|penalty)\b`),
	timeSpan:        regexp.MustCompile(`(?i)\b\d+\s*(business\s+)?(day|days|hour|hours|week|weeks|month|months)\b`),
	orderCue:        regexp.MustCompile(`(?i)\b(first|then|next|after|before|step|until|once|start(s|ing)?|count(s|ing)?)\b`),
	// Official terms a renter WILL meet on court papers, program
	// applications, and leases. Paraphrasing them away hurts ("rental
	// assistance" is the phrase that finds the program), so name them, but
	// never bare.
	explain: []explainRule{
		mustExplain(`(money |eviction )?judge?ments?`, enMarkers, `"a judgment (the court's final decision in your case)"`).adds(`the court's final decision in your case`),
		mustExplain(`mediations?`, enMarkers, `"mediation (a meeting with a neutral person who helps you and your landlord reach an agreement)"`).adds(`a meeting with a neutral person who helps you and your landlord reach an agreement`),
		mustExplain(`rental assistance`, enMarkers, `"rental assistance (money to help pay rent)"`).adds(`money to help pay rent`),
		// One gloss everywhere (Nazanin, 2026-10-06): "materially (seriously)".
		{
			term:      regexp.MustCompile(`(?i)\bmaterially\b`),
			explained: regexp.MustCompile(`(?i)\bmaterially\s*\(seriously\)`),
			hint:      `"materially (seriously)"`,
			gloss:     `seriously`,
		},
		// Common in general English, opaque in its housing sense.
		// The noun it describes stays with it, so the explanation follows
		// "utility shutoff" and does not split it.
		mustExplain(`utilit(?:y|ies)(?: (?:shut-?offs?|compan(?:y|ies)|bills?|services?|providers?))?`, enMarkers, `"utilities (water, electric, gas)"`).adds(`water, electric, gas`),
		// No examples in the hint: faded paint and nail holes are not in the
		// statutes, and a gloss must say only what a stored quote says.
		mustExplain(`(normal |ordinary )?wear and tear`, enMarkers, `"normal wear and tear (normal use over time)"; add examples only if a quote gives them`),
		mustExplain(`harassment`, enMarkers, `"harassment (unwanted, hostile treatment)"; a gloss must not add a legal test the source does not state`),
		mustExplain(`grace periods?`, enMarkers, `"a grace period (extra days to pay before late fees start)"`).adds(`extra days to pay before late fees start`),
		// A renter does not know which side has to prove what.
		mustExplain(`(rebuttable )?presum(e|es|ed|ption|ptions)`, enMarkers, `"presumed (the court treats it as true unless your landlord proves it is not)", naming who has to prove what`),
	},
}

// esRuleset is a first-pass Spanish translation of enRuleset's intent, not a
// ruleset an editor has signed off on. Treat every fix message here as a
// draft to correct rather than a finished rule:
//   - "recurso legal" and "disposición" are narrowed to the legal-jargon
//     phrase where possible, because their bare forms ("recurso", "disposición")
//     are ordinary Spanish words far more often than they are legal jargon —
//     even narrowed, they may still over-fire.
//   - "aprovechar" (leverage) and "trayectoria" (journey) are guesses at where
//     English figurative language lands in Spanish; either may turn out to be
//     plain, common Spanish that shouldn't be flagged at all.
//   - allowedTerms guesses "exención de cuota/tarifa" for "fee waiver"; the
//     actual term varies by state court form and needs confirming.
//
// A Spanish-speaking editor should read this list against real drafted text
// before trusting its rejections at face value, the same way the English
// list above reflects editorial judgment this project already trusts.
var esRuleset = ruleset{
	banned: []bannedRule{
		// Legal jargon: say what happens instead.
		{regexp.MustCompile(`(?i)\bnulo\b`), `say what happens: "el tribunal no lo hará valer" or "no cuenta, aunque usted lo haya firmado"`},
		{regexp.MustCompile(`(?i)\binaplicable\b`), `say what happens: "el tribunal no lo hará valer"`},
		{regexp.MustCompile(`(?i)\brenunci(a|ar|ando|ado|as|an)\b`), `use "usted deja de tener este derecho" or "usted pierde este derecho"`},
		{regexp.MustCompile(`(?i)\brecursos? legales?\b`), `use "lo que usted puede hacer al respecto" or name the options`},
		{regexp.MustCompile(`(?i)\bde conformidad con\b`), `use "según" or "de acuerdo con"`},
		{regexp.MustCompile(`(?i)\bdisposici(ón|ones) del contrato\b`), `use "parte del contrato" or "regla"`},
		{regexp.MustCompile(`(?i)\bno obstante\b`), `use "aunque" or "aun así"`},
		{regexp.MustCompile(`(?i)\b(en lo sucesivo|por la presente|antes mencionado|anteriormente citado)\b`), `plain words only`},
		{regexp.MustCompile(`(?i)\b(previo a|con anterioridad a)\b`), `use "antes de"`},
		{regexp.MustCompile(`(?i)\butiliz(ar|a|an|ando|ado)\b`), `use "usar"`},
		// Twins of the English damages/eligibility/collections/partial-
		// payment/period-of bans, same first-pass caveat as the whole ruleset.
		{regexp.MustCompile(`(?i)\bdaños y perjuicios\b`), `use "dinero que el propietario tiene que pagarle", or name the exact amount`},
		{regexp.MustCompile(`(?i)\belegib(le|les|ilidad)\b`), `use "puede recibir": "usted puede recibir esta ayuda" or "quién puede recibirla"`},
		{regexp.MustCompile(`(?i)\b(agencias? de cobros?|proceso de cobranza|enviad[oa] a cobranza)\b`), `say what happens: "un cobrador de deudas puede contactarlo, y puede dañar su crédito"`},
		{regexp.MustCompile(`(?i)\bpagos? parcial(es)?\b`), `use "pagar una parte de la renta"`},
		{regexp.MustCompile(`(?i)\bper[ií]odos? de \d+`), `drop "período de": say the count directly, like "30 días"`},
		// Figurative language: breaks in translation.
		{regexp.MustCompile(`(?i)\bmodelo mental\b`), `figurative; say "esta página explica"`},
		{regexp.MustCompile(`(?i)\bnavegar\b`), `figurative (unless literally about navigation); name the concrete action`},
		{regexp.MustCompile(`(?i)\bpanorama\b`), `figurative; name the concrete thing`},
		{regexp.MustCompile(`(?i)\baprovechar\b`), `figurative; use "usar" — verify this isn't just plain Spanish before trusting the flag`},
		{regexp.MustCompile(`(?i)\bempoderar\b`), `figurative; say what the reader can do`},
		{regexp.MustCompile(`(?i)\btrayectoria\b`), `figurative; name the concrete process`},
		{regexp.MustCompile(`(?i)\bregla general\b`), `figurative; state the rule plainly`},
		{regexp.MustCompile(`(?i)\btenga (en cuenta|presente)\b`), `drop it; state the fact directly`},
	},
	spelledNum:   regexp.MustCompile(`(?i)\b(dos|tres|cuatro|cinco|seis|siete|ocho|nueve|diez|once|doce|veinte|treinta|sesenta|noventa)[- ](día|días|semana|semanas|mes|meses|año|años|hora|horas|vez|veces)\b`),
	allowedTerms: regexp.MustCompile(`(?i)\bexenci(ón|ones) de (cuota|cuotas|tarifa|tarifas)\b`),
	// Same draft-quality caveat as the rest of this ruleset: these mirror the
	// English money-example and deadline-pile rules and need a native
	// speaker's read against real drafts.
	moneyMultiplier: regexp.MustCompile(`(?i)\b(el doble|el triple|\d+\s*veces)\b`),
	moneyWord:       regexp.MustCompile(`(?i)\b(depósito|renta|alquiler|fianza|monto|multa)\b`),
	timeSpan:        regexp.MustCompile(`(?i)\b\d+\s*(día|días|hora|horas|semana|semanas|mes|meses|días hábiles)\b`),
	orderCue:        regexp.MustCompile(`(?i)\b(primero|luego|después|antes|paso|hasta|una vez|desde|a partir de)\b`),
	// Twins of the English explain rules; the terms and hints need the same
	// native-speaker read as the rest of this ruleset ("sentencia" and
	// "acoso" especially, both ordinary words in other contexts).
	explain: []explainRule{
		mustExplain(`sentencias?( de desalojo)?`, esMarkers, `"una sentencia (la decisión final del tribunal en su caso)"`),
		mustExplain(`mediaci(ón|ones)`, esMarkers, `"mediación (una reunión con una persona neutral que ayuda a usted y a su arrendador a llegar a un acuerdo)"`),
		mustExplain(`asistencia (de renta|de alquiler|para (la renta|el alquiler))|ayuda para (la renta|el alquiler)`, esMarkers, `"asistencia de renta (dinero para ayudar a pagar la renta)"`),
		mustExplain(`desgaste (normal|natural)|uso y desgaste`, esMarkers, `"desgaste normal (uso normal con el tiempo, como pintura gastada o pequeños agujeros de clavos)"`),
		mustExplain(`acosos?`, esMarkers, `"acoso (presión repetida para hacer que usted se mude)"`),
		mustExplain(`per[ií]odos? de gracia`, esMarkers, `"un período de gracia (días adicionales para pagar antes de que empiecen los recargos)"`),
	},
}

var rulesets = map[string]ruleset{"en": enRuleset, "es": esRuleset}

// Supported returns the language codes Lint has a ruleset for, sorted. This
// is the canonical list of languages the drafting toolbelt accepts — see
// drafting.ResolveLanguage — so a language gains support in one place.
func Supported() []string {
	return []string{"en", "es"} // keep sorted; extend rulesets above first
}

// languageLabels renders each supported code as prose, for prompt text and
// UI labels. Extend alongside Supported() and the rulesets above when a new
// language is added.
var languageLabels = map[string]string{"en": "English", "es": "Spanish"}

// Label renders a language code as a human-readable name ("es" -> "Spanish"),
// falling back to the code itself for anything Supported doesn't recognize.
func Label(code string) string {
	if l, ok := languageLabels[code]; ok {
		return l
	}
	return code
}

var (
	dashRe      = regexp.MustCompile(`[—–]`)
	percentRe   = regexp.MustCompile(`%|(?i)\bpercent\b`)
	dollarRe    = regexp.MustCompile(`\$\d`)
	sentenceEnd = regexp.MustCompile(`[.!?]\s`)
	wordRe      = regexp.MustCompile(`\S+`)
)

// linkTarget matches the address half of a markdown link.
var linkTarget = regexp.MustCompile(`\]\([^)]*\)`)

// Explain adds the fixed explanation after the first bare use of each
// official term that has one, and returns the new text with what it added,
// like "utilities (water, electric, gas)". Text that already explains the
// term comes back unchanged. Terms whose explanation depends on the source
// (wear and tear, harassment, presumed) are left for the lint to refuse.
func Explain(lang, text string) (string, []string) {
	rs, ok := rulesets[lang]
	if !ok {
		return text, nil
	}
	var added []string
	for _, r := range rs.explain {
		if r.gloss == "" || r.explained.MatchString(text) {
			continue
		}
		// A term inside a web address or a link target is not prose.
		var skip [][]int
		skip = append(skip, webAddress.FindAllStringIndex(text, -1)...)
		skip = append(skip, linkTarget.FindAllStringIndex(text, -1)...)
		for _, loc := range r.term.FindAllStringIndex(text, -1) {
			inside := false
			for _, sk := range skip {
				if loc[0] < sk[1] && loc[1] > sk[0] {
					inside = true
					break
				}
			}
			if inside {
				continue
			}
			with := text[loc[0]:loc[1]] + " (" + r.gloss + ")"
			text = text[:loc[0]] + with + text[loc[1]:]
			added = append(added, with)
			break
		}
	}
	return text, added
}

// Lint checks one piece of renter-facing text (a title, intro, or statement
// body) against the voice rules for lang. It returns one message per
// violation; empty means the text passes. Never call it on citation quotes.
// lang must be one of Supported(); callers validate that upstream (see
// drafting.resolveLanguage) so an unsupported lang here falls back to "en"
// defensively rather than skipping the lint entirely.
func Lint(lang, text string) []string {
	rs, ok := rulesets[lang]
	if !ok {
		rs = enRuleset
	}

	var out []string
	text = rs.allowedTerms.ReplaceAllString(text, " ")

	if dashRe.MatchString(text) {
		out = append(out, `contains an em or en dash: use a period, a comma, a colon, or "to" for ranges`)
	}

	for _, s := range sentenceEnd.Split(text, -1) {
		if n := len(wordRe.FindAllString(s, -1)); n > maxSentenceWords {
			out = append(out, fmt.Sprintf("sentence with %d words (max %d), split it: %q", n, maxSentenceWords, truncate(s, 80)))
		}
	}

	for _, r := range rs.banned {
		if m := r.re.FindString(text); m != "" {
			out = append(out, fmt.Sprintf("banned word %q: %s", m, r.fix))
		}
	}

	// Official terms may be named, but never bare: the same block must
	// explain them, because a statement travels alone onto concept pages.
	for _, r := range rs.explain {
		if m := r.term.FindString(text); m != "" && !r.explained.MatchString(text) {
			out = append(out, fmt.Sprintf("official term %q needs a plain-words explanation next to it, like %s", m, r.hint))
		}
	}

	if percentRe.MatchString(text) && !dollarRe.MatchString(text) {
		out = append(out, `mentions a percentage with no worked dollar example: add one, like "5% of $1,000 rent is $50"`)
	}

	// Multiplied money is arithmetic the reader should never have to do:
	// "3 times the deposit" means nothing at 2am; "$4,500 on a $1,500
	// deposit" means everything.
	if rs.moneyMultiplier != nil && rs.moneyMultiplier.MatchString(text) &&
		rs.moneyWord.MatchString(text) && !dollarRe.MatchString(text) {
		out = append(out, `multiplies a money amount with no worked dollar example: add one, like "3 times a $1,000 deposit is $3,000"`)
	}

	// A pile of deadlines with no ordering words is unactionable. Either the
	// periods happen in a sequence, which must be written out, or they are
	// separate cases, which belong in separate statements.
	if rs.timeSpan != nil {
		if n := len(rs.timeSpan.FindAllString(text, -1)); n >= 3 && !rs.orderCue.MatchString(text) {
			out = append(out, fmt.Sprintf("%d time periods in one block with no ordering words: if they happen in sequence, write the order (first, then, after that) and say what starts each clock; if they are separate cases, split them into separate statements", n))
		}
	}

	if m := rs.spelledNum.FindString(text); m != "" {
		out = append(out, fmt.Sprintf("spelled-out number %q: use digits", m))
	}

	return out
}

// LintAll lints several labeled texts against lang's ruleset and returns
// violations prefixed with their label, capped so a rejection message stays
// readable.
var rentWithholdingAct = regexp.MustCompile(`(?i)\brent withholding act\b`)

// negatedStep is a gloss in parentheses, a sentence telling the renter (or
// landlord) what they may not do, or a
// step a court approves first ("you can sue ... to take the cost off your
// rent"): it names the step without telling them to take it alone.
var negatedStep = regexp.MustCompile(`(?i)\(([^()]*)\)|(^|[.!?,;:]\s*|\b(means|that|so|and|but|then|also) )(you|your landlord|the landlord|landlords?|tenants?|renters?)( also)? (cannot|can't|can not|may not|could not|must not)\b[^.]*|\b(does|do|did) not (let|allow)\b[^.]*|\bno [^.]{0,40}\blaw (gives|lets|allows)\b[^.]*|\byou (can|may) (then |also )?(sue|ask (a|the) court)\b[^.]*|\bcourt\b[^.]{0,40}\border you to\b[^.]*|\b(gets|get|has|have) no\b[^.]*`)

// riskViolation is the statement-only rule for riskyStep. A page intro may
// name the step ("when you can end your lease"); a statement that tells the
// renter they can take it must say the risk too.
func riskViolation(lang, text string, page Page) string {
	rs, ok := rulesets[lang]
	if !ok || rs.riskyStep == nil {
		return ""
	}
	// Naming a law is not telling the renter to act under it.
	named := negatedStep.ReplaceAllString(rentWithholdingAct.ReplaceAllString(text, " "), " ")
	m := rs.riskyStep.FindString(named)
	if m == "" {
		// No step named, but the renter has left: an eviction warning
		// still does not fit.
		if lang == "en" && leftHome.MatchString(named) && !stayStep.MatchString(movesOut.ReplaceAllString(named, " ")) {
			if e := evictionRisk.FindString(text); e != "" {
				return fmt.Sprintf(`%q does not fit a renter who has moved out: they cannot be evicted. Say the real risk, like "If a court later disagrees, you can still owe the rent. Get legal help first."`, e)
			}
		}
		return ""
	}
	// The risk depends on the step. A renter who stays and pays less can be
	// evicted; a renter who ends the lease and moves out (constructive
	// eviction included) has already left, so the risk is owing the rent.
	stays := lang == "en" && stayStep.MatchString(movesOut.ReplaceAllString(named, " "))
	if lang == "en" && !stays {
		if e := evictionRisk.FindString(text); e != "" {
			return fmt.Sprintf(`%q does not fit %q: a renter who has moved out cannot be evicted. Say the real risk, like "If a court later disagrees, you can still owe the rent. Get legal help first."`, e, m)
		}
	}
	// The page says the risk once at the top (ADR-016 A3): the statement
	// need not, when the page's warning fits the step.
	if (stays && page.Warns["evict"]) || (!stays && page.Warns["owe"]) {
		return ""
	}
	if !rs.riskWarning.MatchString(text) {
		if lang == "en" && !stays {
			return fmt.Sprintf(`%q is a step a court judges only afterwards: say the risk in this statement, like "If a court later disagrees, you can still owe the rent. Get legal help first."`, m)
		}
		return fmt.Sprintf(`%q is a step a court judges only afterwards: say the risk in this statement, like "If a court later disagrees, you can owe the rent and face eviction. Get legal help first."`, m)
	}
	return ""
}

// stayStep is a risky step taken while the renter stays in the home.
var stayStep = regexp.MustCompile(`(?i)\b(stop paying|withhold|hold back|pay less|subtract|subtracting|deduct|deducting|deducts|offset|set off|abated|abatement)\b|\brent (can|will) go down\b|\bskip (paying )?(the |your )?rent\b|\b(do not|don't) have to pay (your )?(regular |full )?rent\b|\brent withholding\b|\b(take|taking|took)\b[^.]{0,40}\b(off|out of|from) (your|the|their)( next| monthly| future)? rent\b`)

// movesOut is the move-out step, whose "stop paying" is not staying.
var movesOut = regexp.MustCompile(`(?i)\b(move|moving) out and stop (paying|owing)`)

// leftHome is a statement about a renter who has moved out.
var leftHome = regexp.MustCompile(`(?i)\b(move|moved|moving) out\b|\bafter you leave\b|\byou (leave|left) (early|because)\b`)

// evictionRisk is an eviction warning, which only fits a renter who stays.
var evictionRisk = regexp.MustCompile(`(?i)\b(face|risk|risking) (an )?eviction\b`)

var ifOweNothing = regexp.MustCompile(`(?i)\b(if|when|unless) you (move out )?(owe|owing) (no|nothing)[^.,]*|\bargue (that )?you (do not|don't) owe\b`)

// noOweViolation is the statement-only rule for noOwe: telling a renter
// they owe nothing must come with the reminder that a landlord can sue and
// win, or a pointer to legal help.
func noOweViolation(lang, text string, page Page) string {
	rs, ok := rulesets[lang]
	if !ok || rs.noOwe == nil || page.Warns["owe"] {
		return ""
	}
	// "If you owe no rent, ..." is a condition, not a promise.
	stripped := ifOweNothing.ReplaceAllString(text, " ")
	if m := rs.noOwe.FindString(stripped); m != "" && !rs.noOweWarning.MatchString(text) {
		return fmt.Sprintf(`%q tells the renter they owe nothing: say in this statement that a landlord can still sue, like "If your landlord sues and wins, you can still owe the money. Get legal help first."`, m)
	}
	return ""
}

// policeViolation is the statement-only rule for police. Sentences about
// immediate danger are set aside first; what remains may offer the police
// only as the renter's choice, beside a route that does not involve them.
func policeViolation(lang, text string) string {
	rs, ok := rulesets[lang]
	if !ok || rs.police == nil {
		return ""
	}
	var rest []string
	for _, s := range sentenceEnd.Split(text, -1) {
		if !rs.policeDanger.MatchString(s) {
			rest = append(rest, s)
		}
	}
	body := strings.Join(rest, ". ")
	if !rs.police.MatchString(body) {
		return ""
	}
	if rs.policeOrder.MatchString(body) {
		return `tells the renter to call the police: offer it as their choice, like "If you feel safe doing so, you can ask the police to write a report", and name a route without police (legal aid, photos, writing down what happened); a sentence about being in danger may say "call 911" as it is`
	}
	if !rs.policeChoice.MatchString(body) || !rs.policeAlt.MatchString(body) {
		return `mentions the police: make it the renter's choice ("if you feel safe", "you can choose") and name a route without police in the same statement (legal aid, photos, writing down what happened)`
	}
	return ""
}

var depositInspection = regexp.MustCompile(`(?i)\b(initial|pre-move-out|move-?out|move-?in|joint|walk[- ]?through|final)\s+(inspection|walk[- ]?through)s?\b`)

var notAnAward = regexp.MustCompile(`(?i)[^.]*\b(assistance|program|grant|fund|benefit|voucher)s?\b[^.]*\.?|\bsue you\b|\blate (fee|penalt(y|ies))s?\b`)

// A statement about an assistance program with no case in it is about aid,
// not an award.
var (
	assistanceProgram = regexp.MustCompile(`(?i)\b(assistance|program|grant|fund)s?\b`)
	caseWord          = regexp.MustCompile(`(?i)\b(court|judge|sue|lawsuit|small claims|hearing)\b`)
)

// awardViolation is the statement-only rule for award money. A page that
// says once at the top that awarded money comes only if you win and the
// landlord pays (the "award" note, ADR-016 A3) covers every statement on it.
func awardViolation(lang, text string, page Page) string {
	rs, ok := rulesets[lang]
	if !ok || rs.award == nil || page.Warns["award"] {
		return ""
	}
	// Assistance programs pay out without a case, and a suit against the
	// renter is not money to the renter.
	if assistanceProgram.MatchString(text) && !caseWord.MatchString(text) {
		return ""
	}
	text = notAnAward.ReplaceAllString(text, " ")
	m := rs.award.FindString(text)
	if m == "" || !rs.awardToYou.MatchString(text) {
		return "" // money the renter owes, or no money to the renter at all
	}
	if !rs.awardWin.MatchString(text) || !rs.awardPaid.MatchString(text) {
		return fmt.Sprintf(`%q is money a court or agency awards: say in this statement that you get it only if you win your case and your landlord pays, like "You get this money only if you win your case and your landlord pays."`, m)
	}
	return ""
}

// inspectViolation is the statement-only rule for inspectStep. A page that
// carries the condemnation caution once at the top (the "condemn" note)
// covers every statement on it.
func inspectViolation(lang, text string, page Page) string {
	rs, ok := rulesets[lang]
	if !ok || rs.inspectStep == nil || page.Warns["condemn"] {
		return ""
	}
	// A landlord's move-in or move-out deposit inspection is not a code
	// inspection and carries no condemnation risk.
	text = depositInspection.ReplaceAllString(text, " ")
	if m := rs.inspectStep.FindString(text); m != "" && !rs.inspectWarning.MatchString(text) {
		return fmt.Sprintf(`%q sends the renter to an inspector: say in this statement that for very bad conditions an inspector can condemn the home and make everyone leave (editorial guidance; cite the editorial source)`, m)
	}
	return ""
}

// A renter told to send something by certified or registered mail is also
// told that texts and emails they keep are a record: few renters buy postage
// with a receipt, and most of their contact with a landlord is by phone. A
// sentence about the landlord's, court's or clerk's own mailing duty is not
// advice to the renter and is left alone.
var (
	postalMail    = regexp.MustCompile(`(?i)\b(certified|registered) mail\b`)
	notRenterMail = regexp.MustCompile(`(?i)\b(landlord|lessor|owner|court|clerk|sheriff|they)\b`)
	digitalRecord = regexp.MustCompile(`(?i)\b(texts?|text messages?|e-?mails?)\b`)
)

// mailRecordViolation is the statement-only rule for postal mail advice. A
// page that shows the keep-a-record tip already tells the renter that texts
// and emails are a record.
func mailRecordViolation(lang, text string, page Page) string {
	if lang != "en" || digitalRecord.MatchString(text) || page.Tips["keep-a-record"] {
		return ""
	}
	for _, sent := range sentenceEnd.Split(text, -1) {
		if m := postalMail.FindString(sent); m != "" && !notRenterMail.MatchString(sent) {
			return fmt.Sprintf(`%q: keep it if the law asks for it, and say in this statement that texts and emails you save are a record too, like "Save texts and emails as well; they are also a record of what you sent."`, m)
		}
	}
	return ""
}

// Page is what the lint knows about the page a statement sits on.
type Page struct {
	// Warns holds the risks the page says once at the top ("owe", "evict"),
	// from its advice page notes (ADR-016 A3).
	Warns map[string]bool
	// Tips holds the slugs of the tips the page shows under its statements
	// (ADR-016 A2): a habit the page says once need not be repeated.
	Tips map[string]bool
	// Plain says the page's topic uses the plain layout (the Arizona
	// pattern), switched on per topic.
	Plain bool
	// Long says the statement being checked may run to PlainLongWords: it
	// sits in a section the topic's shape lets run longer.
	Long bool
}

// repeatedWarning is a warning sentence a statement carried before the page
// said it once at the top.
var repeatedWarning = regexp.MustCompile(`(?i)[^.]*\b(if a court later (disagrees|decides|finds|rules|says)|if your landlord sues and wins|ending a lease early is risky)\b[^.]*\.(\s*Get legal help (first|before you (decide|leave|move out|act))\.)?`)

// warningKind says which risk a repeated warning names: a renter who stays
// and pays less can be evicted ("evict"); otherwise the risk is still owing
// the rent ("owe"). Each is repeated only when its own note is on the page.
func warningKind(sentence string) string {
	if evictionRisk.MatchString(sentence) {
		return "evict"
	}
	return "owe"
}

// repeatedWarnings lists the warning sentences in text whose risk the page
// says once at the top.
func repeatedWarnings(text string, page Page) []string {
	var out []string
	for _, m := range repeatedWarning.FindAllString(text, -1) {
		if page.Warns[warningKind(m)] {
			out = append(out, m)
		}
	}
	return out
}

// Sentences a page note or tip says once, which a statement on that page
// must not repeat: keyed by the note's warns kind or the tip's slug.
var repeatedOnce = map[string]*regexp.Regexp{
	"award":         regexp.MustCompile(`(?i)[^.]*\byou get this money only if you win\b[^.]*\.`),
	"condemn":       regexp.MustCompile(`(?i)[^.]*\b(an )?inspector can condemn the home\b[^.]*\.`),
	"keep-a-record": regexp.MustCompile(`(?i)[^.]*\bsave texts and emails\b[^.]*\.`),
	// The shared pay-and-benefits statement ended with the court papers
	// tip in other words, and then carried the tip (2026-12-05).
	"answer-court-papers": regexp.MustCompile(`(?i)[^.]*\bif you are sued, do not ignore it\b[^.]*\.(\s*You can lose the case if you do not go to court\.)?`),
}

// SaidOnceKinds reports the risks a statement already warns of in the
// repeated words a page note replaces ("owe", "evict", "award", "condemn"):
// a statement carrying the line is one the page's note is for.
func SaidOnceKinds(lang, text string) []string {
	if lang != "en" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, m := range repeatedWarning.FindAllString(text, -1) {
		add(warningKind(m))
	}
	for _, k := range []string{"award", "condemn"} {
		if repeatedOnce[k].MatchString(text) {
			add(k)
		}
	}
	return out
}

// RepeatedTips reports the tips whose own line a statement says, by slug
// ("keep-a-record"). A tip is said by attaching it, not by writing its
// words into a statement. The warnings have SaidOnceKinds.
func RepeatedTips(lang, text string) []string {
	if lang != "en" {
		return nil
	}
	var out []string
	for k, re := range repeatedOnce {
		if k == "award" || k == "condemn" {
			continue
		}
		if re.MatchString(text) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// StripRepeated removes from a statement every sentence that a warning, a
// tip or a note says (the lines SaidOnceKinds and RepeatedTips find),
// whether or not the page carries the entry yet. It is the whole fix for a
// statement that writes a registry entry's words into its text: nothing
// else in the statement changes.
func StripRepeated(lang, text string) string {
	if lang != "en" {
		return text
	}
	for _, m := range repeatedWarning.FindAllString(text, -1) {
		text = strings.Replace(text, m, " ", 1)
	}
	for _, re := range repeatedOnce {
		for {
			m := re.FindString(text)
			if m == "" {
				break
			}
			text = strings.Replace(text, m, " ", 1)
		}
	}
	return strings.TrimSpace(strings.Join(strings.Fields(text), " "))
}

// StripSaidOnce removes from a statement the sentences its page now says
// once: the owe or evict warning (with its "Get legal help first" tail) when
// the page carries that note, and the lines behind the page's other notes
// and tips (ADR-016 A9). It returns the text and the sentences removed.
func StripSaidOnce(lang, text string, page Page) (string, []string) {
	if lang != "en" {
		return text, nil
	}
	var removed []string
	cut := func(re *regexp.Regexp) {
		for {
			m := re.FindString(text)
			if m == "" {
				return
			}
			removed = append(removed, strings.TrimSpace(m))
			text = strings.Replace(text, m, " ", 1)
		}
	}
	for _, m := range repeatedWarnings(text, page) {
		removed = append(removed, strings.TrimSpace(m))
		text = strings.Replace(text, m, " ", 1)
	}
	for k, re := range repeatedOnce {
		if page.Warns[k] || page.Tips[k] {
			cut(re)
		}
	}
	return strings.TrimSpace(strings.Join(strings.Fields(text), " ")), removed
}

// warnedTwice flags a statement that repeats the page's own warning, or a
// sentence the page's note or tip already says.
func warnedTwice(lang, text string, page Page) string {
	if lang != "en" {
		return ""
	}
	if ms := repeatedWarnings(text, page); len(ms) > 0 {
		return fmt.Sprintf(`%q: the page says this once at the top; drop it from the statement`, strings.TrimSpace(ms[0]))
	}
	for k, re := range repeatedOnce {
		if page.Warns[k] || page.Tips[k] {
			if m := re.FindString(text); m != "" {
				return fmt.Sprintf(`%q: the page says this once; drop it from the statement`, strings.TrimSpace(m))
			}
		}
	}
	return ""
}

// NeedsWarning reports the risk a statement relies on its page to say
// ("owe", "evict", "award" or "condemn"), or "" when it names no risky step and promises nothing,
// or says the risk itself. A page that shows the statement away from its home
// (a concept page, a rules page) brings that warning along (ADR-016 A3).
func NeedsWarning(lang, text string) string {
	rs, ok := rulesets[lang]
	if !ok || rs.riskyStep == nil {
		return ""
	}
	named := negatedStep.ReplaceAllString(rentWithholdingAct.ReplaceAllString(text, " "), " ")
	if rs.riskyStep.FindString(named) != "" && !rs.riskWarning.MatchString(text) {
		if lang == "en" && stayStep.MatchString(movesOut.ReplaceAllString(named, " ")) {
			return "evict"
		}
		return "owe"
	}
	if rs.noOwe != nil && rs.noOwe.FindString(ifOweNothing.ReplaceAllString(text, " ")) != "" && !rs.noOweWarning.MatchString(text) {
		return "owe"
	}
	if awardViolation(lang, text, Page{}) != "" {
		return "award"
	}
	if inspectViolation(lang, text, Page{}) != "" {
		return "condemn"
	}
	return ""
}

// PlainMaxWords caps a statement on a plain-layout topic (the Arizona
// pattern, 2026-10-11): enough for a rule, its deadline and its main
// exception. The page caps in the publish gate keep agents from meeting it
// by splitting.
const PlainMaxWords = 75

// PlainLongWords caps a statement in a section the shape lets run longer.
const PlainLongWords = 110

// sectionRef is a code section named in statement text. The source chip
// names the section; the sentence says what it does.
var sectionRef = regexp.MustCompile(`(?i)\b(?:A\.R\.S\.|MCL|RCW|W\.S\.|G\.S\.|O\.C\.G\.A\.|N\.J\.S\.A\.|ORS|KRS|ILCS|Utah Code|U\.S\.C\.|C\.F\.R\.|section|sections|subsection|§)\s*\d[\w.\-()]*`)

// dayCount is a number of days; dayStart is what a deadline counts from.
var (
	dayCount = regexp.MustCompile(`(?i)\b\d+\s+(?:business |calendar |working )?days?\b`)
	dayStart = regexp.MustCompile(`(?i)\b(after|before|from|since|start|starts|starting|begin|begins|counting|count back|of the|in a row)\b`)
)

// plainViolations holds a statement on a plain-layout page to the Arizona
// pattern: short, no section numbers, and every deadline says when it
// starts. Pages not yet moved to the layout are not held to it.
func plainViolations(lang, text string, page Page) []string {
	if lang != "en" || !page.Plain {
		return nil
	}
	var out []string
	maxWords := PlainMaxWords
	if page.Long {
		maxWords = PlainLongWords
	}
	if n := len(wordRe.FindAllString(text, -1)); n > maxWords {
		out = append(out, fmt.Sprintf("statement runs %d words (max %d on a plain-layout page): keep only the rule the renter acts on, or move a habit to a tip; merge or cut before you split, the page holds at most 12 statements", n, maxWords))
	}
	if m := sectionRef.FindString(text); m != "" {
		out = append(out, fmt.Sprintf("%q names a code section: the source chip names it; say what the rule does, like \"the repair law\"", m))
	}
	if dayCount.MatchString(text) && !dayStart.MatchString(text) {
		out = append(out, `a deadline must say who gets the days, from when, and what happens, like "The law gives your landlord 10 days after they get your notice to fix it. If they do not fix it, your lease ends."`)
	}
	return out
}

// LintAll lints statement text as if its page carried no advice.
func LintAll(lang string, labeled map[string]string) []string {
	return LintOn(lang, labeled, Page{})
}

// LintOn lints statement text on a page whose advice the lint can see.
func LintOn(lang string, labeled map[string]string, page Page) []string {
	const maxViolations = 10
	var out []string
	for _, label := range sortedKeys(labeled) {
		if strings.HasSuffix(label, "body_md") {
			if n := len(wordRe.FindAllString(labeled[label], -1)); n > MaxStatementWords {
				out = append(out, fmt.Sprintf("%s: statement runs %d words (max %d); split it into separate statements, one claim each, or cut a fact. Do not swap in harder words to make it shorter", label, n, MaxStatementWords))
			}
			if v := riskViolation(lang, labeled[label], page); v != "" {
				out = append(out, label+": "+v)
			}
			if v := noOweViolation(lang, labeled[label], page); v != "" {
				out = append(out, label+": "+v)
			}
			if v := warnedTwice(lang, labeled[label], page); v != "" {
				out = append(out, label+": "+v)
			}
			for _, v := range plainViolations(lang, labeled[label], page) {
				out = append(out, label+": "+v)
			}
			if v := inspectViolation(lang, labeled[label], page); v != "" {
				out = append(out, label+": "+v)
			}
			if v := policeViolation(lang, labeled[label]); v != "" {
				out = append(out, label+": "+v)
			}
			if v := awardViolation(lang, labeled[label], page); v != "" {
				out = append(out, label+": "+v)
			}
			if v := mailRecordViolation(lang, labeled[label], page); v != "" {
				out = append(out, label+": "+v)
			}
			for _, v := range readabilityViolations(lang, labeled[label]) {
				out = append(out, label+": "+v)
			}
		}
		for _, v := range Lint(lang, labeled[label]) {
			if len(out) == maxViolations {
				out = append(out, "…and more; fix these first and retry")
				return out
			}
			out = append(out, label+": "+v)
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// insertion sort; the map is tiny
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// SectionRef returns the first code section a statement names in its text
// ("A.R.S. 33-1324", "section 504B.161"), or "". The source line names the
// section; the sentence says what the rule does.
func SectionRef(text string) string {
	if m := sectionRef.FindString(text); m != "" {
		return m
	}
	return upperSectionRef.FindString(text)
}

// upperSectionRef is a code named by capitals alone ("AS 34.03.100"), which
// a case-blind pattern would confuse with the word "as".
var upperSectionRef = regexp.MustCompile(`\bAS \d+\.\d+[\w.\-()]*`)

// BareDeadline reports a number of days with no word saying what it counts
// from ("after", "before", "from"): a deadline the renter cannot act on.
func BareDeadline(text string) bool {
	return dayCount.MatchString(text) && !dayStart.MatchString(text)
}
