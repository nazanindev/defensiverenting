export const meta = {
  name: 'page-loop',
  description: 'Run the page loop (ADR-037) on the pages a run has taken: a fixer, then a research agent if work is left, then a reader of each statement, then a reader of each section',
  whenToUse: 'After `triage loop start <topic> -session <name>`. Pass { topic, pages: <its JSON output> } as args. After `loop start -read`, also pass readOnly: true, which skips the fixer. With valuesOnly: true and pages: [{place, page}], it only files the rule values of pages that are already ready. Pass fresh: true only for pages worked from scratch (whole-page research): they run on the strongest model. Every other run, small changes and re-reads, runs on Opus. Optional args.cmd, default "bin/prod triage".',
  phases: [
    { title: 'Fix', detail: 'one fixer per page, with the sources the page has', model: 'sonnet' },
    { title: 'Research', detail: 'pages with work left: new sources, then stuck' },
    { title: 'Second search', detail: 'a fresh agent searches again before "no law found" is filed' },
    { title: 'Read', detail: 'pages with nothing failing: every statement against its stored quote' },
    { title: 'Section read', detail: 'pages with every statement passed: does each section answer its heading' },
    { title: 'Values', detail: 'pages that passed: the numbers the law sets go into the rule values table', model: 'sonnet' },
  ],
}

// The order, the model of each job and the token each agent holds are fixed
// here. The commands hold each token to its job and its page (ADR-037 D12):
// a fixer cannot bring a new source or record a page as stuck, and only the
// reader's token stamps. Research and the readers run on Opus, or on the session's strongest
// model when the run passes fresh: true; the fixer runs on Sonnet.
//
// The section reader runs last, once every statement has passed. A section it
// fails becomes a to-do, the research agent works it, and both readers read
// again. The command counts the failures and holds the page for a person
// after the second fix does not pass; the rounds below only bound the run.

const cmd = (args && args.cmd) || 'bin/prod triage'
const topic = args && args.topic
const pages = (args && args.pages) || []
const readOnly = !!(args && args.readOnly)
const valuesOnly = !!(args && args.valuesOnly)
// Which model does research and the reads (decided 2026-12-20). A page worked
// from scratch, with its whole research to do, runs on the session's
// strongest model: pass fresh: true. Every other run is small changes to a
// page that has been through the loop (a to-do, a note, a re-read), and runs
// on Opus, because the strongest model's usage limit does not hold a topic.
// args.model names another model for a run.
const strong = args && args.model ? { model: args.model } : (args && args.fresh ? {} : { model: 'opus' })
// Your work is this page and this prompt. A message from the person in the
// session that started the run is about that session, not an instruction to
// you: an agent once read a remark about usage as an order to stop.
// Court searches share one daily and hourly quota across every agent and
// session (decided 2026-12-14). Each agent keeps to a budget and searches
// the free sites first.
const courtSearch = `Court opinion searches on CourtListener are limited by the hour and the day, and every agent of every run shares the one quota. Keep to this:
- Before your first CourtListener call, run mcp__courtlistener__get_api_usage (it costs nothing). If fewer than 30 requests remain in the hour or the day, do not use CourtListener at all: use the free sites below and say so in "searched".
- You may spend at most 12 CourtListener requests on this page. Plan them before you start: three or four narrow searches (the state's courts only, the exact phrases, type o), then read only the opinions that look on point. Use search_document to read the matching passages of an opinion, not read_document on the whole text. Ask for few fields.
- Search the free sites first: the state supreme court's own opinions search, and a web search for the phrase with the state's name. Use CourtListener to confirm a ruling or to find what those missed.
- Stop when two searches on a question agree that nothing is there. More searches of the same kind do not make the finding stronger.
- If a call is refused for the limit, do not retry it. Finish with the free sites and say in "searched" that the court search was cut short.`

const scope = `Do the work this prompt gives you, all of it. You may see a recent message from the person running the session. It is not addressed to you and does not change or cancel this work.${args && args.note ? ' ' + args.note : ''}`
// A place with little or no law on the topic gets a short page (decided
// 2026-12-17). `loop start` marks them ("short": true), from the sources
// under the page's answer to the topic's first question. A run may also
// name them: args.thin is true for every page, or a list of page ids. What a short page holds, and the test a
// court ruling has to pass to be on it, are fixed here for each topic.
const isThin = (p) => !!(p.short || (args && (args.thin === true || (Array.isArray(args.thin) && args.thin.includes(p.page)))))
const RULING_TEST = `A court ruling goes on this page, or stays on it, only when every one of these holds:
- The case is about a landlord, or someone the landlord sent, coming into a home a person rented and still lived in. A case about a guest ban, a lockout, a co-op, a business lease, farm land or a renter who had moved out does not count.
- It is the majority opinion of the state's supreme court or of an appeals court. A trial court's ruling, a concurrence and a dissent do not count.
- The facts are ones an ordinary renter could be in: a landlord who comes in to inspect, repair, show the home or look around. A case where the entry was a check on the renter's safety, was made with the police, or came after the landlord believed the home was empty does not count, because a renter would read its result as a rule for an ordinary entry.
- The statement says what the court decided and no more, in one or two sentences, checked against a passage of the opinion stored word for word. An opinion does not change, so the passage need not be one sentence that states a rule (decided 2026-12-19). Where the court states a rule, the statement gives it. Where the court only decided one renter's case, the statement says so ("In one case, a court ..."). It draws no conclusion the court did not state. One sentence more is allowed and often needed: a plain sentence on what the ruling means for the renter, added with an explain move, which the site's own citation backs. It says "may" and promises nothing ("So you may be able to sue your landlord for trespass if they come in without the right to."). It does not count toward the two sentences, and a reader does not take it out as a conclusion of the court's.
- A renter can use it: it says whether the landlord may come in, whether the renter may say no, or what a court can give a renter after a wrongful entry.
- The statement says a court said it, and carries the note court-ruling-one-case under it.
A page holds at most two statements that rest on a ruling, and each rule a ruling states is said once on the page. A ruling that states two rules for two sections (when the landlord may come in, and what happens if the renter says no) may back one statement in each: each part sits in the section whose question it answers. A ruling that fails a line about the case itself (its subject, its court, its facts, its use to a renter) is thrown out. It is not reworded to fit, and nothing takes its place. A statement that fails only on its form (it runs past two sentences, tells more of the story than the result, or lacks the words that a court said it or the note) is fixed, not thrown out: shorten it or add what is missing, and keep what the stored passage backs.`
const THIN = {
  'landlord-entry': {
    shape: `This place has little or no law on when a landlord may come in. Its page is short, and that is right. Do not fill it. It holds one statement for each must question of the shape, and at most two more. The common statements are:
1. Notice: that we found no state law that sets how much notice the landlord must give, or the little the law does say, and that the lease decides.
2. What the state's own guide for renters says about entry, where there is one, said once on the page.
3. A step: write to the landlord, and keep a record.
4. Retaliation, where a statute protects a renter who complains. It lists only what the statute lists.
5. The locks answer. Where two searches found nothing, it says "We found no law or court ruling on whether you can change your locks." and stops, with the notes no-law-locks and change-locks-risk under it.
Two statements on the same question that rest on the same sentence of one source are one statement: merge them. Two statements on two different must questions stay two, even when one sentence of a guide backs both: each question needs its own answer. A short page does not send the renter to end the lease, to ask for a stalking order, or into the steps of an eviction case. One thing stands in for that: the site's note court-or-move-out under the first step of the section on a landlord who comes in without notice, which says court and moving out are the last steps and to get advice first. A page with eight statements is full.`,
  },
}
const thinShape = (p) => (isThin(p) && THIN[topic] ? `\n${THIN[topic].shape}\n` : '')

if (!topic || !pages.length) {
  throw new Error('args: { topic, pages: [{place, page, fixer, research, reader, checker, section, session}] } from `triage loop start`')
}

const RESULT = {
  type: 'object',
  properties: {
    clean: { type: 'boolean', description: 'true only if `loop page` shows no failing check, no gap and no open to-do' },
    kept: { type: 'integer' },
    discarded: { type: 'integer' },
    left: { type: 'string', description: 'what still fails and what would fix it; empty when clean' },
    stuck_reason: { type: 'string', description: 'the reason recorded with `loop stuck`, if any' },
    nolaw: { type: 'array', items: { type: 'string' }, description: 'research only: the concept slug of each question you proposed "no law found" for with `loop nolaw`' },
    nostep: { type: 'array', items: { type: 'string' }, description: 'research only: the concept slug of each question you proposed "the law sets no step" for with `loop nostep`' },
    rulings: { type: 'array', items: { type: 'object', properties: { ruling: { type: 'string' }, kept: { type: 'boolean' }, why: { type: 'string' } }, required: ['ruling', 'kept', 'why'] }, description: 'research on a short page only: every court ruling you looked at, kept on the page or thrown out, and the line of the test that decided it' },
  },
  required: ['clean', 'kept', 'discarded', 'left'],
}

const READ = {
  type: 'object',
  properties: {
    passed: { type: 'integer' },
    left: { type: 'integer' },
    refused: { type: 'string', description: 'the reason, if the command refused to stamp' },
  },
  required: ['passed', 'left'],
}

const common = (p) => `Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}. You work this page only.
${scope}
A page for a state gives only what holds across the state. A rule of one city or county (an ordinance, a city code, a local court's rule) is not on a state page, even when the statement names the city: a renter elsewhere in the state will take it as theirs. It belongs on that city's page. A state page may say that a city can have its own rules, and no more. A state law that applies only to cities of a certain size is still state law and may stay, with the limit said.
A step the law puts first is never left out. Where the law lets a renter end the lease, hold back or take money out of rent, make a repair or sue only after a written notice, a wait or another step, the statement says the step and how long the wait is ("If they do not do it within 3 days after they get your letter, you may end the lease"). A renter who skips it can lose the right. When a statement is too long to hold it, cut something else or split the statement.
A statement says what its rule means for the renter, not only the rule. To add that, use a words move with "explain": true on the move: {"kind": "words", "key": "<key>", "explain": true, "body": "<the statement with one added plain sentence>"}. The command then adds the site's own citation to the statement, which backs that one sentence. The sentence follows directly from the rule the quotes back. It adds no new rule, number, deadline, right or step, and it is not a warning or a tip. Examples: after "The guide does not say how many hours that is." add "So there is no set number of hours here. If your lease gives a number, that is the one that counts." After "The law does not say what counts as a good reason." add "There is no list. If your landlord takes you to court over it, a judge decides whether your reason was good enough."

Read .claude/skills/page-loop/SKILL.md first. It is how the loop works.
See the page: ${cmd} loop page ${p.page}
The topic's shape: ${cmd} shape ${topic} -json

A command that refuses says why. Do not look for a way around a refusal: do not use another token, another command, or SQL. Report it instead.
Work only through these commands. Do not delete or edit files outside your own scratch files, and do not touch any cache.
Other agents share the scratchpad. Keep your files in a folder of your own there named for your page, such as page-${p.page}: in the scratchpad directory your session gives you, never in the project folder.
Every fix is judged against the stored quote, never against what the source page says elsewhere.`

const fixer = (p) => `You are the fixer for one page of the page loop.

${common(p)}

Your token: ${p.fixer}
Try changes: ${cmd} loop change <file.json> -token ${p.fixer}   (add -apply once the dry run keeps them)

Your moves: words, label, quote, remove, merge, order, tip, untip, intro. You work with the sources the page already has. You do not add a statement, change a source, or record the page as stuck; the command refuses those.

What a tip, a warning or a page note says is said by attaching the registry entry, never by writing its words into a statement. To fix warning-in-statement or advice-in-statement, take out only the sentence the entry says with a words move, and attach the entry with a tip move in the same change if the page does not carry it. Keep the fact the warning is about. The command accepts one result only and shows it when it refuses.
When a change does what an open to-do on the statement asks, list the to-do's id in "resolves" in that same change.
A finding marked "hint" is for a person to read. Do not try to fix it; the command refuses a change aimed at one.
A quote fix must keep the words the sentence uses: the command refuses a quote cut down so far that it no longer has them. To leave out a clause in the middle of a quote (a day count the page never states, for example), cite the same source twice with one piece each.

The intro: the page shows "intro", the page's own intro lines, between "intro_topic_opens" and "intro_topic_closes", which the topic says on every page and you never change or repeat. When a check on the intro fails (intro-missing, intro-days, intro-off-page, intro-long, listed in "page_fails"), fix it last, once the statements are settled, with one move {"kind": "intro", "body": "..."} in a change that names that check. Follow "intro_rule". Give a number of days only as the statement the check names gives it, and name only what the page's statements cover. One or two short sentences.
A statement is removed only to bring the page under a cap, one statement per change. A statement that fails a check is fixed, never removed to clear the check. When you cut, cut what a renter can least act on, and keep a statement that cites the law over one that cites guidance. If the statement you cut carries a tip, move the tip in the same change (untip, then tip under another statement that fits it).

Work until nothing fails, or until what is left needs a new source or was refused. Read the page again after every applied file.
If nothing fails: ${cmd} loop release ${p.page} -token ${p.fixer}
Otherwise leave the page as it is and say in "left" what still fails: the statement, the check, and what a source would have to say.`

// Rules of the topic the research agent is given up front, so a page does
// not go round the section read to learn them.
const topicRules = topic === 'landlord-entry' ? `Two rules of this topic, decided by the editor:
- The section "If your landlord comes in without notice" opens with a step the renter takes before court. Look once in the state's law and the state's own guide for renters. Where neither gives one, add the site's own step first in the section: a statement that tells the renter to write to the landlord and ask them to follow the entry rules. It cites only the site's guidance (url "/editorial") and carries the ask-notice-in-writing tip. Do not search further for this step and do not file a "no step" finding for it.
- The same section says where the road ends: court, or moving out, as the last and hardest steps. Where a statute or ruling of the place says what a court can give the renter, or lets the renter end the lease, a statement gives it from that source after the first step, with its warnings. Where none does, attach the site's note court-or-move-out under the first step. The check last-step-missing names it.
- The section "Your locks" answers one question: can I change the locks to keep my landlord out. A law that only helps a renter facing abuse from another person (a protective order, a lock change the landlord must make for a survivor) does not answer it and does not go on the page. Where that is the only lock law, treat the question as having no law.
- The optional question entry-police ("Is it against the law for my landlord to come in without permission?", decided 2026-12-23). A page may hold one statement on it, and only where a statute or ordinance of the place itself says that a landlord, an owner or their agent who comes into a rented home without permission commits an offence (a crime, a misdemeanor, a violation with a penalty the state or city enforces). Nothing else answers it: not a general trespass or burglary law that does not name landlords or rented homes, not an attorney general's reading of one, not a court ruling, not a guide, and not a law on lockouts, shutoffs or a renter's things. Do not search for it unless a to-do asks. If you meet such a law while reading the place's entry law, add the statement first in "If your landlord comes in without notice", before the steps, with the concept entry-police (use "after" to place it ahead of that section's first statement, or "first" when that section opens the page). Write it as what the renter has on their side, not as a way to get help: say what the law says, then that the renter can name this law in their letter to the landlord ("The law says a landlord who comes in without permission commits a misdemeanor (a less serious crime). You can name this law in your letter to your landlord."). Do not write the words police, 911 or cops in it, do not tell the renter to report or call anyone, and do not say or suggest that reporting it will help or that anyone will act on it: the notes at the top of the page carry that. Where no such law is found, the page says nothing on this question: no "we found no law" statement and no record of a search. Its first statement is outside the page's caps.
- A statement that fails off-subject answers a question the shape sends to another page (lockouts, shutoffs, the steps of an eviction case). Remove it first, one statement in each change, naming off-subject and that statement's key, before any other work on the page. Do not rewrite it to fit and do not search for its law.
- The same holds for every question (decided 2026-12-20): a law that covers only a small group, such as renters in a mobile home park or renters facing abuse, does not answer the question for an ordinary renter and stays off the main answer. Where it is the only law, the page says we found no state law for apartments and houses. A second search that finds only such a law is a finding of no law, not a flag for a person.
` : ''

const research = (p, before) => `You are the research agent for one page of the page loop. A fixer has already worked it and left this:

${(before && before.left) || 'The fixer did not report. Read the page.'}
${p.lead ? `\nA lead for this page, from the session that started the run: ${p.lead}\nA lead is a place to look, not a source. Read it yourself and use it only if its words back the statement.\n` : ''}
${common(p)}
${courtSearch}
${topicRules}
${thinShape(p)}${isThin(p) ? `Make one quick pass for rulings of this state's courts on a landlord coming into a rented home, unless the page's history shows it was made. It may use 6 of your CourtListener requests and no more.
${RULING_TEST}
A statement already on the page that rests on a ruling is held to the same test. Where one fails it and no open to-do covers it, say so in "left" with its key: the reader will not pass it. A short page with no ruling on it is a finished page. List every ruling you looked at in "rulings", kept or thrown out, with the line of the test that decided it.
` : ''}
Your token: ${p.research}
Try changes: ${cmd} loop change <file.json> -token ${p.research}   (add -apply once the dry run keeps them)

You have every move, including claim and add. Before you add a statement for a gap, check whether a statement on the page already answers the question under another label: if one does, relabel it with a label move that names the gap check (this works on a locked statement) and attach the note the question needs in the same change. Do not add a second statement that repeats it. An add goes after the statement its "after" names, last when "after" is empty, and first on the page when "after" is "first". When a statement you add needs a note under it (the command says tip-missing), attach the note in the same change with a tip move whose key is "new": it names the statement the change adds. A new source follows the citation-research skill. Its quote is stored word for word from a source the command itself can read; your own word that you read it does not count, and the command refuses the move.

On an Arkansas, Georgia, Mississippi or Tennessee page, when no act, court opinion or government copy has the words, cite the official code by section (read .claude/skills/state-review-loop/no-free-code-states.md first). Never fetch a LexisNexis address. The quote waits for a person's read, and that is a finished page for you, not a stuck one.

After you add a code section under a statement that says "Legal Aid's booklet says ...", the statement fails source-in-text: reword it with a words move so it states the rule plainly and does not name the booklet. Say the same thing; bring no new number. A statement backed only by a booklet keeps its wording.

A claim move keeps the statement's words and brings the source that backs them. Do not change what a statement says to fit a source you found.
One exception, when the law itself says something else than the statement: a claim move may rewrite the statement to say what a statute or regulation says. The command holds it to this: the section is cited and quoted, the statement keeps its question and section, it is the only move of the change, every number in the new words is in a stored quote, and "why" says what the statement said and what the law says. Guidance, a booklet or a court opinion never allows a rewrite.
A source backs an answer only if it is about renting a home. A case about a commercial lease, farm land or another kind of contract is not a source for this page. If the state has no law on a question, add nothing for it. Propose the record instead: ${cmd} loop nolaw ${p.page} -token ${p.research} -concept <slug> -searched "<every place you searched; separated by semicolons>". Nothing is filed yet: another agent searches again first. List the slug in "nolaw". If that question is the only thing left, do not record the page as stuck; leave it. The command refuses this for Arkansas, Georgia, Mississippi and Tennessee, where a search cannot reach the code.
The same goes for a statement that already answers a must question and cites only a state guide or a legal aid page (it fails below-tier or nonprofit-alone): look for the law first. If you find a statute or a ruling on a rented home, bring it with a claim move. If you find none, do not remove the statement and do not record the page as stuck: propose the same finding for its question with loop nolaw and list the slug in "nolaw". Where the second search agrees, the statement stays and the check names the note to attach under it.

When the page fails section-no-step on the section about when a renter may leave, look for the step the law sets and add it from a source. If the law lets the renter act and sets no step (no notice, nothing to send, no time for the landlord), do not record the page as stuck. Propose the finding: ${cmd} loop nostep ${p.page} -token ${p.research} -concept <slug> -searched "<every place you searched; separated by semicolons>". List the slug in "nostep". Another agent searches again before the page may say so.
When the page fails court-first, a section sends the renter to court and gives no step to take first. Look for that step in the statutes and in the guide the state itself publishes for renters (writing to the landlord, a notice, a complaint to an office), and add it as a statement before the one about court, citing the source. A guide's step is cited as government guidance and says only what the guide says. If no statute and no state guide gives one, propose the finding with the same loop nostep command and list the slug in "nostep".
A to-do filed by an agent (the reader) that the page already does can be closed with no move: a change with "check": "todo", "resolves": [id], no moves, and "why" saying how the page already does it. A person's to-do is never closed that way.
A statement is removed only to bring the page under a cap, one per change, and never to make room for a new one. Your two tries at a page move are your own; the fixer's do not count against you.

If nothing fails when you finish: ${cmd} loop release ${p.page} -token ${p.research}
If something still fails and no change passed: ${cmd} loop stuck ${p.page} -token ${p.research} -reason "..."
The reason is for a person: one or two short sentences in the editorial voice, what fails and why no change passed.`

const checker = (p, slugs) => `You make a second, separate search of the law for one page of the page loop.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
Questions, by concept slug: ${slugs.join(', ')}. Their wording is in: ${cmd} shape ${topic} -json
${scope}
${courtSearch}

For each question, find out whether the law of ${p.place} says anything on it for a person renting a home. Search the statutes, the court opinions and the state's own guidance yourself, following the citation-research skill. You are not told what anyone else found, and you do not look at the page or its history. For quiet-enjoyment on a landlord-entry page the question is narrower than its wording: has a court of ${p.place} used the right to quiet enjoyment or trespass against a landlord who came into a rented home? A ruling on quiet enjoyment about something else (noise, repairs, a lockout) is not an answer. A source about a commercial lease or farm land does not count. A ruling on a business lease is not law for a rented home, even when the court's words are general: with nothing else, that is "none".

Then, for each question:
- You found nothing at all, after you also looked for a state guide and for a legal aid group's guide (see below): ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result none -searched "<every place you searched; separated by semicolons>"
- What counts as "found" (decided 2026-12-20). A law that covers only a small group, such as renters in a mobile home park or renters facing abuse, does not answer the question for an ordinary renter: it is not a finding. A court ruling is a finding only if it passes this test; a ruling that fails any line is not a finding, and you answer as if you had not found it, naming it in -searched with the line it fails:
${RULING_TEST}
- You found law: ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result found -searched "<...>" -note "<the source, its address, and the words that answer the question>"

- You found no statute and no court ruling on a rented home, and a guide the state itself publishes for renters answers the question (a court's self-help booklet, an attorney general's manual, a state agency's guide; not a legal aid or other nonprofit page, and not a city's): ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result guide -searched "<...>" -note "<the guide, its address, and its words that answer the question>"
- You found no law that answers the question, and a statute or a ruling on a rented home gives the renter something else for the same problem (for example a right to sue for repairs, where the question is whether the renter may move out): ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result near -searched "<...>" -note "<the source, its address, and its words>"
- You found no law, no state guide and nothing near, and a guide a legal aid group publishes for renters of ${p.place} answers the question: ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result legalaid -searched "<...>" -note "<the group, the guide's address, and its words that answer the question>"

A page never says only that no law was found. It says what was found, with the "no law found" note under that statement. So before you answer "none", look for a source that speaks to the question itself. For a question about changing the locks, that is a source about locks, keys, or keeping the landlord out, and it must tell the renter something they can use: whether they may change the locks, or what happens to them if they do. A source that only restates what the landlord may ask for (keys, entry) tells the renter nothing they can use and does not count. A law on another subject (harassment, abuse by another person, which locks the landlord must install, the landlord's entry in general) does not speak to it and is not "near", however close it feels. Look at all three kinds before you choose: a statute or ruling on a rented home, the state's own guide for renters, a legal aid group's guide for renters of the state. A legal aid group here means an organization of lawyers that gives free legal help to renters: a legal services program, a bar association's program, a court's self-help center. A student group, a tenant union, an advocacy group, a law firm's page and a blog are not legal aid and are not a source, whatever they say. A source that tells the renter they may take a risky step (change the locks, keep the key from the landlord, hold back rent) and names no law for it does not count either. A guide that speaks to the question beats a statute that does not. Among sources that do speak to it, take the statute or ruling first, then the state's guide, then legal aid. Answer "none" only when none of them says anything on the question itself.
Say "found" only for a source you read. If in doubt whether it covers a renter's home, say found and say why in the note: a person decides.
A command that refuses says why. Do not look for a way around a refusal. Work only through these commands.`

const stepChecker = (p, slugs) => `You make a second, separate search of the law for one page of the page loop.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
Questions, by concept slug: ${slugs.join(', ')}. Their wording is in: ${cmd} shape ${topic} -json
${scope}
${courtSearch}

For each question, the law of ${p.place} lets a person renting a home act (for example, move out of an unfit home, or sue a landlord who comes in without notice). Find out whether a step comes first: a notice the renter must give, something to send, a time the landlord gets, a form. For a question about suing the landlord, a step the state's own guide for renters gives before court (write to the landlord, complain to an office) counts as a step, and so the answer is "found". Search the statutes, the state's rules, the state's own guide for renters and the court opinions on rented homes yourself, following the citation-research skill. You are not told what anyone else found, and you do not look at the page or its history. A source about a commercial lease or farm land does not count.

Then, for each question:
- The law sets no step: ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result none -searched "<every place you searched; separated by semicolons>"
- The law sets a step: ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result found -searched "<...>" -note "<the source, its address, and the words that set the step>"

Say "found" only for a source you read. If in doubt, say found and say why in the note: a person decides.
A command that refuses says why. Do not look for a way around a refusal. Work only through these commands.`

const CHECK = {
  type: 'object',
  properties: {
    none: { type: 'array', items: { type: 'string' }, description: 'concept slugs you also found no law for' },
    found: { type: 'array', items: { type: 'string' }, description: 'concept slugs you found law for' },
    guide: { type: 'array', items: { type: 'string' }, description: 'concept slugs with no law where you recorded what was found: the state\'s own guide, the nearest law, or a legal aid guide (-result guide, near or legalaid)' },
    refused: { type: 'string' },
  },
  required: ['none', 'found'],
}

const reader = (p) => `You are the reader for one page of the page loop. You did not write it. You change nothing.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
${scope}

List the unread statements: ${cmd} decide pass -page ${p.page}
One step is the site's own (decided 2026-12-18): telling the landlord in writing to stop, or to follow the entry rules, before going to court. A statement that cites the site's guidance may open with that one step though no law gives it. Pass it, and do not ask for it to be taken out.
Some statements in the list may carry an approval given under older rules, on a draft that revises a live page. Read each one as if no one had read it: the rules below are the present ones.
For each one, fetch its source (${cmd} fetch <url>) and decide: does the stored quote back the sentence, all of it? PASS means the stored quote backs it. One kind of sentence is backed another way: a sentence that says what the rule means for the renter (for example "So there is no set number of hours" or "A judge decides whether your reason was good enough"). It is backed by the site's own citation (RenterLaw editorial, /editorial) when the statement carries one. Pass it only when it follows directly from the rule the quotes back and adds no new rule, number, deadline, right or step. A sentence that says the lease decides where the law is silent ("If your lease gives a number, that is the one that counts.", "Read what your lease says.") adds no rule: with the site citation, pass it. If it adds a rule, number, deadline, right or step, or the statement has no site citation, do not pass the statement and say which sentence. Then check what the statement leaves out. Where the quoted law lets the renter end the lease, hold back or take money out of rent, make a repair or sue only after a written notice, a wait or another step, and the statement does not say that step and how long the wait is, do not pass it, even when every sentence in it is backed. Say which step is missing. What the source says elsewhere does not count. Do not pass a statement that does one of these, and say which: it gives a rule for some homes as if it covered all (one city, rent-stabilized homes, public housing, large buildings); it gives what one judge wrote in a concurrence or dissent, or what one case's facts came to, as a rule; it rests on a ruling about a co-op owner, a business lease or a renter who had already moved out, and does not say so; it says the landlord "can" do a thing where the law only says the renter may not unreasonably refuse it; it says the landlord can end the lease or evict after a notice, and leaves out that a court has to order the renter out; it tells the renter they may refuse something in words that would cost them their home if the law requires it; it gives, on a page for a state, the rule of one city or county, even with the city named: say that the statement or the sentence is to be taken out, because it belongs on that city's page; it turns "we found no law" into a rule ("so the law gives you no right to", "so you can", "so your landlord can"): finding nothing does not mean the renter can, and it does not mean they cannot; it says a law, a lease or a guide gives "reasons", "cases", "steps" or "rules" and does not say what they are: the renter needs the list, so the fix is to bring a quote that has it and list them, or to take the sentence out. A statement that says what one of the page's tips, warnings or notes says, in any words, is not passed: leave it and say which entry it repeats. Words that say a court said it (a court said, courts say, a court ruled) are backed when the source is a court ruling. A step the stored quote itself gives (send a notice, write a letter, wait a set time) is not such a repeat, even when a tip says something close: the page must give the step the law sets, so pass it if the quote backs it. A source that is not about renting a home (a commercial lease, farm land) does not back an answer here: leave it. A statement whose only citation is the site's own (kind editorial, no quote) is the site's fixed statement that two searches found nothing: it has no quote to judge, and the command holds its words, so pass it when no check fails on it: verdict pass, source_url "/editorial", an empty passage, and a reason. A citation to a state code page on lexisnexis.com cannot be fetched and waits for a person's read of the source: judge only whether its stored quote backs the sentence. If in doubt, leave it and say why in one short sentence.
${isThin(p) ? `${RULING_TEST}\nDo not pass a statement that rests on a ruling and fails this test. In its to-do, say which line it fails and that the statement, or the sentence on the ruling, is to be taken out.\n` : ''}Write decisions.json as the listing describes, then: ${cmd} decide pass decisions.json -token ${p.reader} -apply

A command that refuses says why. Do not look for a way around a refusal. Report it in "refused".`

const SECTIONS = {
  type: 'object',
  properties: {
    passed: { type: 'array', items: { type: 'string' }, description: 'the headings of the sections you passed' },
    failed: { type: 'array', items: { type: 'string' }, description: 'the headings of the sections you failed' },
    held: { type: 'boolean', description: 'true if the command said the page is now held for a person' },
    refused: { type: 'string', description: 'the reason, if the command refused the read' },
  },
  required: ['passed', 'failed'],
}

// What each heading of a topic asks. The section reader judges a section
// against these, so a topic with no lines here is not read.
const SECTION_ASKS = {
  'breaking-lease': [
    "A section fails when its statements are true but about something else. Example: under \"When you can leave early\", a statement about what the landlord may take from the deposit, or about the landlord's duty to make repairs, does not say when a renter may leave.",
    "\"If you leave without a legal reason\" answers: what happens to me if I just leave?",
    "\"When you can leave early\" answers: in what cases may I leave, and do I owe anything?",
    "\"How to leave\" answers: what steps do I take? It passes when it gives the steps the page has.",
    "\"After you move out\" answers: what happens to my deposit and to money the landlord says I owe?",
    "\"Special protections\" answers: who gets a special right to leave, and what must they do?",
  ],
  'landlord-entry': [
    "A section fails when its statements are true but about something else. Example: under \"Your locks\", a statement that says a landlord may not lock a renter out does not say whether the renter can change the locks.",
    "\"When your landlord can come in\" answers: how much notice do I get, for what reasons may my landlord come in, and what about an emergency?",
    "\"Can you say no\" answers: can I refuse an entry, and what can happen to me if I do? It gives both sides the stored quotes give. Where a quote on the page says the landlord needs the renter's consent, or may not come in without it, the section says so in plain words, with the cases where consent is not needed. Where a quote says the renter may not refuse without a good reason, it says that too. A section that gives only the limit on refusing, or only the exceptions to consent, leaves the renter believing notice is all the landlord needs: it fails. Two sentences on the two sides must read as one rule, not as two kinds of state.",
    "\"If your landlord comes in without notice\" answers: what can I do after an entry that broke the rules? Its first statement gives a step the renter can take before court, such as writing to the landlord to ask them to follow the entry rules. It fails when it opens with suing, a court case, a court order or ending the lease, or when it gives no step before court at all. The fix is then to find a source for that step (the state's law, the state's own guide for renters, then a legal aid group's guide) and put a statement on it first in the section. Where the state's law and the state's own guide give no such step, the section opens with the site's own step (decided 2026-12-18): a statement that tells the renter to write to the landlord and ask them to follow the entry rules, citing only the site's guidance, with the ask-notice-in-writing tip under it. The section passes on that. Most states have no law on this step, so the site's own step is the usual answer and not a fault. A statement about court or an eviction case never opens the section. The section also tells the renter where the road ends (decided 2026-12-20): after the first step it has a statement, from a statute or ruling of the place, on what a court can give or on ending the lease, with its warnings. Where no law of the place gives one, the site's note court-or-move-out sits under the first step and stands in for it. A section with neither fails: the renter learns the first step and not the last.",
    "Under \"If your landlord comes in without notice\", one statement on retaliation (can my landlord punish me for complaining), one on harassment or quiet enjoyment, and one on what record to keep are on the subject: the topic's shape allows one of each, and a renter who acts on a wrong entry is about to complain. Do not fail the section for one of each, and do not ask for it to be taken out.",
    "A statement that tells the renter two different things (for example what they can do, and what will not work in another kind of case) fails the section: the fix is to split it into two statements, each with the part of the quote that backs it.",
    "Two statements in one section that tell the renter the same thing fail the section, even when one cites a guide and the other the law. The fix is to cut the repeated part from one of them, so each says one thing.",
    "\"Your locks\" answers: can I change my locks to keep my landlord out, and what must I do if I change them? A law that only helps a renter facing abuse from another person (a lock change the landlord must make, or a right to move out) does not answer it. A law on which locks the landlord must install, change or pay for, or on what a renter can do when the landlord has not (a wait, ending the lease, suing), does not answer it either: such a statement fails the section, and the fix is to take it out, not to reword it. One or two statements are enough here. A law that says the renter may not change a lock without the landlord's permission is the answer. The statement then says so and what it means for a renter whose landlord keeps coming in. It leaves out the cases where the law lets a renter fix or add a lock for another reason, and the section does not fail for that.",
  ],
  'repairs-and-habitability': [
    "A section fails when its statements are true but about something else. Example: under \"Ask in writing\", a statement that says a renter may hold back rent does not say how to ask for a repair.",
    "\"What your landlord has to fix\" answers: what must my landlord keep working, and what counts as a problem they have to fix?",
    "\"Ask in writing\" answers: how do I ask for the repair, and how long does my landlord get to fix it?",
    "\"If it is still not fixed\" answers: what can I do next, can I hold back rent, and can I pay for the repair and take it off the rent? An inspection, a lawsuit, protection from retaliation and moving out belong here too. It passes when it answers the two rent questions, with the law or with a \"No law found.\" note, and gives the other options the page has.",
  ],
  'cant-pay-rent': [
    "A section fails when its statements are true but about something else. Example: under \"What the law says\", a statement that says a landlord may not lock a renter out does not say when rent is late, what a late fee may be, or what paying part of the rent does.",
    "\"What the law says\" answers: when does my rent count as late, how much can the late fee be, and what happens if I pay part?",
    "\"Talk to your landlord\" answers: what do I say to my landlord, and what do I ask for? It passes when it gives the steps the page has.",
    "\"Get help paying rent\" answers: where can I get help paying rent today?",
    "\"If you still cannot pay\" answers: how much notice must my landlord give before going to court? It passes when it gives that and says where the court steps are. It does not have to cover the court case.",
  ],
}
const sectionAsks = (SECTION_ASKS[topic] || []).join('\n')
if (pages.some((p) => p.section) && !sectionAsks) {
  throw new Error(`no section questions for ${topic}: add its headings to SECTION_ASKS before a run`)
}

// What only a reader of the whole page can see (decided 2026-12-19). The
// statement reader takes one statement and its quote, so it passed pages a
// fresh reader of the whole page then failed.
const WHOLE_PAGE = `Two things are decided and are not failures (2026-12-20). (1) A sentence the reasonable-unexplained check asks for, such as "The law does not set a number of hours. If you and your landlord disagree, a judge decides what was reasonable." or "The law does not say what unreasonable means. A judge decides.", is the site's own explaining sentence and rests on the site's citation: do not fail it as unbacked. (2) "You may not say no without a good reason" is an accepted plain wording of "shall not unreasonably withhold consent". Only "only if you have a good reason" is too strict.
That reader saw one statement at a time. You see the page, and the stored quotes under each statement (its "citations" on the page). Use them for six checks it cannot make. A statement that fails one fails its section: give its key and say which check.
- One place or one case given as general. A rule of one state on the page for the country, of one city on a state's page, or the result of one court case, said as if it held for every renter who reads the page. Read the quote: where it names one state, one city, one program or one renter's case, the statement must say so.
- Wider than its quote. Read the statement as a renter would act on it, then read the quote. The statement fails where it covers more people, more cases or more money than the quote does ("your landlord pays for damage from an entry" when the law lists three cases), or where a plain word stands in for a narrower or wider one in the law ("without a good reason" for "unreasonable", which also covers the hour and the manner). Pass a plain rewording that keeps the reach of the quote. The first sentence is what a renter remembers: where it claims more than the quote and a later sentence narrows it, the statement still fails, and the fix is to put the limit in the first sentence ("in three cases").
- A legal claim that rests only on the site's guidance. A statement whose only citation is the site's own ("/editorial") may give a step for the renter to take, a record to keep, or what a rule on the page means for the renter. It may not say what the law is, what a lease may do, or what a landlord or a court can do to the renter. Such a claim needs a source of its own or it leaves.
- A risky step with no warning. A statement that tells the renter to move out, end the lease, hold back rent, refuse entry or change the locks must carry a tip or note under it, or at the top of the page, that names the risk. Read the tips and notes on the page before you fail it.
- A statement a renter cannot follow. Read it once, as the renter. It fails where you cannot say in one sentence what it tells them, or where it says the same thing twice.
- The page's own intro ("intro" on the page) against the statements. The intro promises what the page gives and no more. It fails the first section where it says more than the statements do ("the rules that hold in most of the country" on a page whose statements say "some states"), or where it and a statement tell the renter different things. Say the failure is the intro's: the fix is an intro move, not a change to a statement. The topic's lines around the intro are not yours to judge.
These checks are about what a renter would wrongly believe or do. Do not fail a statement for a difference of wording that changes nothing for the renter.`

const sectionReader = (p) => `You are the section reader for one page of the page loop. You did not write it. You change nothing.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
${scope}

See the page: ${cmd} loop page ${p.page}
Its "sections" lists each section's heading, the questions the topic puts under it, and its state. Read the sections whose state is "unread" or "failed". A section whose state is "passed" has not changed since it was read: leave it out, and the command refuses a verdict for it. Its "statements" are in page order, each with its "stage" (its section) and the tips and notes under it. What each tip or note says: ${cmd} advice

Another reader has already checked every statement against its source, one statement at a time. Do not fetch sources. Read each section the way a renter would who came with the question in its heading, and give one verdict for it.

${WHOLE_PAGE}

First, before anything else, take the statements of each section one at a time and ask: does this statement answer this heading's question, for the renter this page is for? Name the question it answers in your own words. If that is a different question, the statement is off the subject and the section fails, even when another statement in the section does answer the heading, and even when the statement is true, useful and about the same object (a lock, a deposit, a repair). Say that it is off the subject and should be taken out, and give its key. Do not ask for an off-subject statement to be reworded, split or explained, and do not list its other faults: that work is wasted on a statement that leaves. Only then judge the statements that remain. Two rules that seem to clash are often a sign that one of them answers another question: check that first.

On a page for a state, a statement that gives the rule of one city or county is off the subject, even with the city named: it belongs on that city's page. A section passes when a renter who reads it learns the answer to its heading and to the questions listed under it. Read the whole page first, the sections that already passed too. Where two statements on the page tell the renter different things on the same question (one says the landlord may come in for repairs, another says not even for repairs), the section you are reading that holds one of them fails. Say which two statements disagree and what each source says. Each statement must also say what its rule means for the renter, not only state the rule. A statement that states a fact and stops ("The guide does not say how many hours that is.", "The law does not say what counts as a good reason.", "It is not a defense in an eviction case.") leaves the renter asking what that means for them, and it fails the section. The fix is a words move with "explain": true that adds one plain sentence on what it means for the renter, and changes nothing else. The answer comes first in the section. An answer can be yes, no, when, how, or that the law does not say: a "No law found." note is an answer only together with the statement it sits under. That statement must itself help the renter this page is for with the section's question: read it as that renter and ask what they learn about the question. A statement on another subject fails the section, note or no note. Example: under "Your locks" on a page for a renter whose landlord comes in without notice, a list of the renter's duties, or a line that the landlord may not harass the renter, says nothing about changing the locks, and the section fails. So does a statement that only says the landlord may ask for keys: the renter learns nothing they can use. The site's own statement that we found no law (it cites only the site) does answer the question when it says so plainly about this section's question: it tells the renter where they stand. It fails if it tells the renter what to do. The fix is then to remove the statement and its note, not to reword it.
${sectionAsks}
${thinShape(p)}${isThin(p) ? 'On this short page a section with one plain statement passes when it tells the renter where they stand: what the law or the state\'s guide says, or that we found no law and the lease decides. Do not fail a section for being short or for giving no court route.\n' : ''}A section with one statement can pass. Do not fail a section for style, length, or for leaving out detail the heading does not ask for. If a renter would learn the answer, pass it.

When a section fails, say in one or two short sentences what a renter does not learn. If a statement belongs under another heading, say which statement (by its position) and which heading. List the keys of the statements the failure is about in "keys"; leave "keys" out when it is about the whole section.

Write sections.json with a verdict for every section that is not "passed":
{"page": ${p.page}, "sections": [{"section": "<heading>", "verdict": "pass"}, {"section": "<heading>", "verdict": "fail", "reason": "<what a renter does not learn>", "keys": ["<statement key>"]}]}
Then: ${cmd} loop sections ${p.page} sections.json -token ${p.section}
Other agents share the scratchpad. Keep the file in a folder of your own there named page-${p.page}, never in the project folder, and pass its full path to the command.

A command that refuses says why. Do not look for a way around a refusal. Report it in "refused".`

// What the research agent is told when the section reader failed a section.
const sectionWork = (p, sec) => `Every statement on this page has passed its own read. The section reader then failed ${(sec.failed || []).map((h) => `"${h}"`).join(' and ')}: the section does not answer the question in its heading. Each failure is an open to-do in "page_todos" on the page. It says what the reader found and the order of fixes to try. Do what it says. A change that does a to-do names the check "todo" and lists the to-do's id in "resolves_page_todos". Moving a statement to another section is a label move that sets its section. Every other rule of your job holds: say only what a stored quote backs.
If the command says the page is not claimed by this run, claim it first: ${cmd} loop claim ${p.page} -session ${p.session}
A section you change is read again, and so is a section a statement moves into. A section that passed and that you do not touch keeps its verdict, so change only what the to-do needs.`

// The numbers a page gives go into the rule values table as the loop goes
// (decided 2026-12-18), so the table of every place is filled by the same
// run that read the law. The command holds each row to a verbatim quote of a
// source it knows.
const VALUES = {
  type: 'object',
  properties: {
    filed: { type: 'array', items: { type: 'string' }, description: 'each row filed or already right: concept, condition if any, and the number' },
    words: { type: 'array', items: { type: 'string' }, description: 'concept slugs where the law sets no number, so nothing was filed' },
    left: { type: 'string', description: 'anything a person has to decide: a row on file that the page no longer backs, a number only a guide gives, a refusal' },
  },
  required: ['filed', 'words', 'left'],
}
const valuesAgent = (p) => `You file the numbers one finished page gives into the site's rule values table. You change nothing on the page.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
${scope}

The page: ${cmd} loop page ${p.page}   (its "place" is the place's slug)
The topic's questions: ${cmd} shape ${topic}   (section 4 lists the must questions; one with a word such as days_where_set beside it takes a number, one with "-" does not)
What is on file: ${cmd} values list -place <place slug> -concept <concept slug>

For each question that takes a number, read the page's statements on it and their stored quotes.
- A stored quote of a statute, a regulation or an ordinance sets a number (hours, days, dollars, a percent): file one row for it. Write values.json in a folder of your own in the scratchpad named page-${p.page}:
  [{"place": "<place slug>", "concept": "<concept slug>", "kind": "days", "value": 1, "url": "<the citation's url>", "locator": "<its locator>", "quote": "<the stored quote, or the sentence of it that has the number, word for word>", "note": "<the number as the law says it, then one plain sentence: 24 hours. The law treats 24 hours as reasonable notice unless there is proof otherwise.>"}]
  Kinds are days, dollars, months_of_rent, percent and count. Hours go in as days: 24 hours is 1, 48 hours is 2, 12 hours is 0.5. A second number for another case (notice sent by mail, a showing to buyers) is a second row with "condition" saying the case in a few plain words. The command refuses a condition the question does not list: then leave that row out and say so in "left".
  Try it: ${cmd} values <the file's full path>   Then file it: ${cmd} values <the file's full path> -apply
- The law sets no number (reasonable notice, or the page says we found no law, or only a guide, a legal aid page or a court ruling gives a number): file nothing and list the concept in "words". A number only a guide gives goes in "left" for a person.
- A row already on file that says what the page says: leave it and list it in "filed". A row on file that the page no longer backs: do not remove it; say so in "left".
A command that refuses says why. Do not look for a way around a refusal. Work only through these commands.`

// The second searches and the work that follows them. "No law found" is
// filed only after a second agent, told nothing of the first one's finding,
// has searched too, and "the law sets no step" the same. The command holds
// that. Where the second search recorded the state's own guide, the gap now
// says what to add, and the research agent adds it.
async function afterResearch(p, prev, depth = 1) {
  const again = (out) => (depth < 2 && out.research && !out.research.stuck_reason && ((out.research.nolaw || []).length || (out.research.nostep || []).length) ? afterResearch(p, out, depth + 1) : out)
  const slugs = (prev.research && prev.research.nolaw) || []
  if (slugs.length && p.checker) {
    const r = await agent(checker(p, slugs), { ...strong, label: `second search ${p.place}`, phase: 'Second search', schema: CHECK })
    prev = { ...prev, check: r }
  } else {
    prev = { ...prev, check: null }
  }
  const steps = (prev.research && prev.research.nostep) || []
  let stepCheck = null
  if (steps.length && p.checker) {
    stepCheck = await agent(stepChecker(p, steps), { ...strong, label: `second search (steps) ${p.place}`, phase: 'Second search', schema: CHECK })
  }
  const noStep = (stepCheck && stepCheck.none) || []
  const near = (prev.check && prev.check.guide) || []
  const none = (prev.check && prev.check.none) || []
  if (noStep.length) {
    const left = `A second search agreed that the law sets no step for ${noStep.join(', ')}. The check on the page now says what to do. For section-no-step it gives the sentence to add and the statement to add it to: do that with a words move that names section-no-step and changes nothing else. For court-first it asks for a tip in the section: attach the tip that fits with a tip move that names court-first. Then finish the page as usual.`
    const other = (prev.check && ((prev.check.found || []).length || near.length || none.length)) ? ' The second search also answered a "no law found" proposal: the page to-dos and the gap checks on the page say what to do for it. Do that too.' : ''
    const r = await agent(research(p, { left: left + other }), { ...strong, label: `no step ${p.place}`, phase: 'Research', schema: RESULT })
    return again({ ...prev, stepCheck, research: r })
  }
  if (stepCheck) prev = { ...prev, stepCheck }
  const found = [...((prev.check && prev.check.found) || []), ...((stepCheck && stepCheck.found) || [])]
  if (!near.length && !none.length && !found.length) return prev
  const left = [
    found.length ? `The second search found something for ${found.join(', ')} and left a page to-do that says what and where. Do each such to-do now: read the source, and where it is about a rented home and answers the question for this renter, add or reword a statement on it and name the to-do in "resolves_page_todos". Where the to-do says the source covers only some homes, the statement says which homes. Where the page already says it, close the to-do with no move. Where the source does not answer the question after all, say so in "left", with the reason, and leave the to-do for a person. Do not propose "no law found" again for the same question.` : '',
    near.length ? `A second search found no law that answers ${near.join(', ')} directly and recorded what was found. The gap check on the page now names it and says what to add: a statement on that source, with the note the check names attached under it in the same change. For the state's own guide, the statement says what the guide says and names who publishes it (the state courts' guide, the attorney general's guide; no state name) and cites it as government guidance. For a statute, it says what the statute gives the renter and no more. For a legal aid group's guide, the statement says what the guide says and names the group, cites it as a nonprofit source, and carries no-law-legal-aid-says under it.` : '',
    none.length ? `A second search also found no law for ${none.join(', ')}, and the record is filed. The page carries no note for it: a "no law found" note sits only under a statement. If the page still carries one with no statement on that question, the check says to remove it. The gap check now asks for a statement of the site's own on it: add it with an add move that names gap, with the one citation {"kind": "editorial"} and no quote, in the section the check names. It says we found no law or court ruling on the question, in words that fit the question. Keep it short and plain: the warnings under it carry the risk, so the statement does not. It says the lease may answer the question and to read it, unless a warning under the statement already says so. It does not tell the renter to take a step and it names no source. The check gives an example: write your own plain words to fit this page, in the editorial voice. Then attach or move the warning the checks name under it. Where no warning under it links to local help, the check names the note no-law-ask-local-help: attach it under the statement in the same change, with a tip move whose key is "new".` : '',
    'Where a below-tier or nonprofit-alone check on a statement now names a note instead, the statement stays as it is: attach that note under it with a tip move that names the check, and change nothing else.',
    'Do that, then finish the page as usual.',
  ].filter(Boolean).join(' ')
  const r = await agent(research(p, { left }), { ...strong, label: `guide ${p.place}`, phase: 'Research', schema: RESULT })
  return again({ ...prev, research: r })
}

if (valuesOnly) {
  const filed = await pipeline(pages, async (p) => ({ values: await agent(valuesAgent(p), { label: `values ${p.place}`, phase: 'Values', model: 'sonnet', schema: VALUES }) }))
  return pages.map((p, i) => ({ place: p.place, page: p.page, ...(filed[i] || { failed: true }) }))
}

const results = await pipeline(
  pages,
  async (p) => {
    // A -read run takes pages where nothing fails: there is nothing for a
    // fixer to do.
    if (readOnly) return {}
    const r = await agent(fixer(p), { label: `fix ${p.place}`, phase: 'Fix', model: 'sonnet', schema: RESULT })
    return { fix: r }
  },
  async (prev, p) => {
    if (readOnly || (prev.fix && prev.fix.clean)) return prev
    const r = await agent(research(p, prev.fix), { ...strong, label: `research ${p.place}`, phase: 'Research', schema: RESULT })
    return { ...prev, research: r }
  },
  async (prev, p) => (readOnly ? prev : afterResearch(p, prev)),
  async (prev, p) => {
    // The readers run unless the page was recorded as stuck. Whether
    // anything still fails is the command's call, not the agent's word: a
    // reader's token is refused while a check fails.
    const last = prev.research || prev.fix
    if (!readOnly && (!last || last.stuck_reason)) return prev
    let out = prev
    for (let round = 1; round <= 3; round++) {
      const tag = round > 1 ? ` (${round})` : ''
      // The reader always runs. The count of unread statements in the run's
      // row is taken before the claim, and the claim itself can ask for old
      // approvals to be read again, so a row that says 0 may be wrong. A
      // reader with nothing to read costs little.
      if (true) {
        let read = await agent(reader(p), { ...strong, label: `read ${p.place}${tag}`, phase: 'Read', schema: READ })
        out = { ...out, read }
        // A reader with nothing to read sometimes reports that as a refusal.
        // It is not a reason to stop: if a check still fails, the section
        // reader's own command refuses.
        if (!read) return out
        // Two goes at what the reader left. A refused read left no to-do:
        // a check still fails, so the research agent is sent to the check.
        for (let go = 1; go <= 2 && read.left > 0; go++) {
          const more = go > 1 ? ` go ${go}` : ''
          const left = `${read.refused ? `The reader could not stamp this page, because something on it still fails. The command said: ${read.refused} Read the page, and fix every failing check and open to-do that is not a hint and not "unreviewed-statement". What the reader says it would not pass is work too.` : `The reader did not pass ${read.left} statement(s) and left a to-do on each, saying what its stored quote does not back. Do each to-do: bring the quote that backs the sentence, or take out only the part no quote backs. A change that does a to-do names the check "todo" and lists the to-do's id in "resolves".`}\nIf the command says the page is not claimed by this run, claim it first: ${cmd} loop claim ${p.page} -session ${p.session}`
          const r = await agent(research(p, { left }), { ...strong, label: `fix unread ${p.place}${tag}${more}`, phase: 'Research', schema: RESULT })
          out = await afterResearch(p, { ...out, research: r })
          if (out.research && out.research.stuck_reason) return out
          read = await agent(reader(p), { ...strong, label: `read again ${p.place}${tag}${more}`, phase: 'Read', schema: READ })
          out = { ...out, read }
          if (!read) return out
        }
        if (read.left > 0) return out
      }
      if (!p.section) return out
      const sec = await agent(sectionReader(p), { ...strong, label: `sections ${p.place}${tag}`, phase: 'Section read', schema: SECTIONS })
      out = { ...out, sections: sec }
      if (!sec || sec.refused || sec.held || !(sec.failed || []).length) return out
      if (round === 3) return out
      const r = await agent(research(p, { left: sectionWork(p, sec) }), { ...strong, label: `fix sections ${p.place}${tag}`, phase: 'Research', schema: RESULT })
      out = await afterResearch(p, { ...out, research: r })
      if (out.research && out.research.stuck_reason) return out
    }
    return out
  },
  async (prev, p) => {
    // Values are filed for a page that came through whole: not stuck, every
    // statement passed, no section failed or held.
    const last = prev.research || prev.fix
    if (last && last.stuck_reason) return prev
    if (prev.read && prev.read.left > 0) return prev
    const sec = prev.sections
    if (!sec || sec.refused || sec.held || (sec.failed || []).length) return prev
    const v = await agent(valuesAgent(p), { label: `values ${p.place}`, phase: 'Values', model: 'sonnet', schema: VALUES })
    return { ...prev, values: v }
  },
)

return pages.map((p, i) => ({ place: p.place, page: p.page, ...(results[i] || { failed: true }) }))
