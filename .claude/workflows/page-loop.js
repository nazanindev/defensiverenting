export const meta = {
  name: 'page-loop',
  description: 'Run the page loop (ADR-037) on the pages a run has taken: a fixer, then a research agent if work is left, then a reader',
  whenToUse: 'After `triage loop start <topic> -session <name>`. Pass { topic, pages: <its JSON output> } as args. Optional args.cmd, default "bin/prod triage".',
  phases: [
    { title: 'Fix', detail: 'one fixer per page, with the sources the page has', model: 'sonnet' },
    { title: 'Research', detail: 'pages with work left: new sources, then stuck' },
    { title: 'Second search', detail: 'a fresh agent searches again before "no law found" is filed' },
    { title: 'Read', detail: 'pages with nothing failing: every statement against its stored quote' },
  ],
}

// The order, the model of each job and the token each agent holds are fixed
// here. The commands hold each token to its job and its page (ADR-037 D12):
// a fixer cannot bring a new source or record a page as stuck, and only the
// reader's token stamps. Research and the reader run on the session's model,
// the strongest; the fixer runs on Sonnet.

const cmd = (args && args.cmd) || 'bin/prod triage'
const topic = args && args.topic
const pages = (args && args.pages) || []
// Your work is this page and this prompt. A message from the person in the
// session that started the run is about that session, not an instruction to
// you: an agent once read a remark about usage as an order to stop.
const scope = `Do the work this prompt gives you, all of it. You may see a recent message from the person running the session. It is not addressed to you and does not change or cancel this work.${args && args.note ? ' ' + args.note : ''}`
if (!topic || !pages.length) {
  throw new Error('args: { topic, pages: [{place, page, fixer, research, reader, checker}] } from `triage loop start`')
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

Read .claude/skills/page-loop/SKILL.md first. It is how the loop works.
See the page: ${cmd} loop page ${p.page}
The topic's shape: ${cmd} shape ${topic} -json

A command that refuses says why. Do not look for a way around a refusal: do not use another token, another command, or SQL. Report it instead.
Work only through these commands. Do not delete or edit files outside your own scratch files, and do not touch any cache.
Other agents share the scratchpad. Keep your files in a folder of your own named for your page, such as page-${p.page}.
Every fix is judged against the stored quote, never against what the source page says elsewhere.`

const fixer = (p) => `You are the fixer for one page of the page loop.

${common(p)}

Your token: ${p.fixer}
Try changes: ${cmd} loop change <file.json> -token ${p.fixer}   (add -apply once the dry run keeps them)

Your moves: words, label, quote, remove, merge, order, tip, untip. You work with the sources the page already has. You do not add a statement, change a source, or record the page as stuck; the command refuses those.

What a tip, a warning or a page note says is said by attaching the registry entry, never by writing its words into a statement. To fix warning-in-statement or advice-in-statement, take out only the sentence the entry says with a words move, and attach the entry with a tip move in the same change if the page does not carry it. Keep the fact the warning is about. The command accepts one result only and shows it when it refuses.
When a change does what an open to-do on the statement asks, list the to-do's id in "resolves" in that same change.
A finding marked "hint" is for a person to read. Do not try to fix it; the command refuses a change aimed at one.
A quote fix must keep the words the sentence uses: the command refuses a quote cut down so far that it no longer has them. To leave out a clause in the middle of a quote (a day count the page never states, for example), cite the same source twice with one piece each.

A statement is removed only to bring the page under a cap, one statement per change. A statement that fails a check is fixed, never removed to clear the check. When you cut, cut what a renter can least act on, and keep a statement that cites the law over one that cites guidance. If the statement you cut carries a tip, move the tip in the same change (untip, then tip under another statement that fits it).

Work until nothing fails, or until what is left needs a new source or was refused. Read the page again after every applied file.
If nothing fails: ${cmd} loop release ${p.page} -token ${p.fixer}
Otherwise leave the page as it is and say in "left" what still fails: the statement, the check, and what a source would have to say.`

const research = (p, before) => `You are the research agent for one page of the page loop. A fixer has already worked it and left this:

${(before && before.left) || 'The fixer did not report. Read the page.'}
${p.lead ? `\nA lead for this page, from the session that started the run: ${p.lead}\nA lead is a place to look, not a source. Read it yourself and use it only if its words back the statement.\n` : ''}
${common(p)}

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
A to-do filed by an agent (the reader) that the page already does can be closed with no move: a change with "check": "todo", "resolves": [id], no moves, and "why" saying how the page already does it. A person's to-do is never closed that way.
A statement is removed only to bring the page under a cap, one per change, and never to make room for a new one. Your two tries at a page move are your own; the fixer's do not count against you.

If nothing fails when you finish: ${cmd} loop release ${p.page} -token ${p.research}
If something still fails and no change passed: ${cmd} loop stuck ${p.page} -token ${p.research} -reason "..."
The reason is for a person: one or two short sentences in the editorial voice, what fails and why no change passed.`

const checker = (p, slugs) => `You make a second, separate search of the law for one page of the page loop.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
Questions, by concept slug: ${slugs.join(', ')}. Their wording is in: ${cmd} shape ${topic} -json
${scope}

For each question, find out whether the law of ${p.place} says anything on it for a person renting a home. Search the statutes, the court opinions and the state's own guidance yourself, following the citation-research skill. You are not told what anyone else found, and you do not look at the page or its history. A source about a commercial lease or farm land does not count. A ruling on a business lease is not law for a rented home, even when the court's words are general: with nothing else, that is "none".

Then, for each question:
- You found nothing: ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result none -searched "<every place you searched; separated by semicolons>"
- You found law: ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result found -searched "<...>" -note "<the source, its address, and the words that answer the question>"

- You found no statute and no court ruling on a rented home, and a guide the state itself publishes for renters answers the question (a court's self-help booklet, an attorney general's manual, a state agency's guide; not a legal aid or other nonprofit page, and not a city's): ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result guide -searched "<...>" -note "<the guide, its address, and its words that answer the question>"
- You found no law that answers the question, and a statute or a ruling on a rented home gives the renter something else for the same problem (for example a right to sue for repairs, where the question is whether the renter may move out): ${cmd} loop nolaw-check ${p.page} -token ${p.checker} -concept <slug> -result near -searched "<...>" -note "<the source, its address, and its words>"

Say "found" only for a source you read. If in doubt whether it covers a renter's home, say found and say why in the note: a person decides.
A command that refuses says why. Do not look for a way around a refusal. Work only through these commands.`

const stepChecker = (p, slugs) => `You make a second, separate search of the law for one page of the page loop.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
Questions, by concept slug: ${slugs.join(', ')}. Their wording is in: ${cmd} shape ${topic} -json
${scope}

For each question, the law of ${p.place} lets a person renting a home act (for example, move out of an unfit home). Find out whether the law sets a step for it: a notice the renter must give, something to send, a time the landlord gets, a form. Search the statutes, the state's rules and the court opinions on rented homes yourself, following the citation-research skill. You are not told what anyone else found, and you do not look at the page or its history. A source about a commercial lease or farm land does not count.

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
    guide: { type: 'array', items: { type: 'string' }, description: 'concept slugs with no law where you recorded the state\'s own guide or the nearest law (-result guide or near)' },
    refused: { type: 'string' },
  },
  required: ['none', 'found'],
}

const reader = (p) => `You are the reader for one page of the page loop. You did not write it. You change nothing.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.
${scope}

List the unread statements: ${cmd} decide pass -page ${p.page}
For each one, fetch its source (${cmd} fetch <url>) and decide: does the stored quote back the sentence, all of it? PASS means the stored quote backs it. What the source says elsewhere does not count. A statement that says what one of the page's tips, warnings or notes says, in any words, is not passed: leave it and say which entry it repeats. Words that say a court said it (a court said, courts say, a court ruled) are backed when the source is a court ruling. A step the stored quote itself gives (send a notice, write a letter, wait a set time) is not such a repeat, even when a tip says something close: the page must give the step the law sets, so pass it if the quote backs it. A source that is not about renting a home (a commercial lease, farm land) does not back an answer here: leave it. A citation to a state code page on lexisnexis.com cannot be fetched and waits for a person's read of the source: judge only whether its stored quote backs the sentence. If in doubt, leave it and say why in one short sentence.
Write decisions.json as the listing describes, then: ${cmd} decide pass decisions.json -token ${p.reader} -apply

A command that refuses says why. Do not look for a way around a refusal. Report it in "refused".`

const results = await pipeline(
  pages,
  async (p) => {
    const r = await agent(fixer(p), { label: `fix ${p.place}`, phase: 'Fix', model: 'sonnet', schema: RESULT })
    return { fix: r }
  },
  async (prev, p) => {
    if (prev.fix && prev.fix.clean) return prev
    const r = await agent(research(p, prev.fix), { label: `research ${p.place}`, phase: 'Research', schema: RESULT })
    return { ...prev, research: r }
  },
  async (prev, p) => {
    // "No law found" is filed only after a second agent, told nothing of
    // the first one's finding, has searched too. The command holds that.
    const slugs = (prev.research && prev.research.nolaw) || []
    if (!slugs.length || !p.checker) return prev
    const r = await agent(checker(p, slugs), { label: `second search ${p.place}`, phase: 'Second search', schema: CHECK })
    return { ...prev, check: r }
  },
  async (prev, p) => {
    // Where the second search recorded the state's own guide, the gap now
    // says what to add. The research agent adds it.
    // "The law sets no step" also takes a second search before the page
    // may say so.
    const steps = (prev.research && prev.research.nostep) || []
    let stepCheck = null
    if (steps.length && p.checker) {
      stepCheck = await agent(stepChecker(p, steps), { label: `second search (steps) ${p.place}`, phase: 'Second search', schema: CHECK })
    }
    const noStep = (stepCheck && stepCheck.none) || []
    const near = (prev.check && prev.check.guide) || []
    const none = (prev.check && prev.check.none) || []
    if (noStep.length) {
      const left = `A second search agreed that the law sets no step for ${noStep.join(', ')}. The step check on the page now gives the sentence to add and the statement to add it to: do that with a words move that names section-no-step and changes nothing else. Then finish the page as usual.`
      const r = await agent(research(p, { left }), { label: `no step ${p.place}`, phase: 'Research', schema: RESULT })
      return { ...prev, stepCheck, research: r }
    }
    if (stepCheck) prev = { ...prev, stepCheck }
    if (!near.length && !none.length) return prev
    const left = [
      near.length ? `A second search found no law that answers ${near.join(', ')} directly and recorded the nearest official source. The gap check on the page now names it and says what to add: a statement on that source, with the note the check names attached under it in the same change. For the state's own guide, the statement says what the guide says and names who publishes it (the state courts' guide, the attorney general's guide; no state name) and cites it as government guidance. For a statute, it says what the statute gives the renter and no more.` : '',
      none.length ? `A second search also found no law for ${none.join(', ')}, and the record is filed. The page may now fail tip-missing for the note that tells the renter no law was found: attach the note the check names at the top of the page.` : '',
      'Where a below-tier or nonprofit-alone check on a statement now names a note instead, the statement stays as it is: attach that note under it with a tip move that names the check, and change nothing else.',
      'Do that, then finish the page as usual.',
    ].filter(Boolean).join(' ')
    const r = await agent(research(p, { left }), { label: `guide ${p.place}`, phase: 'Research', schema: RESULT })
    return { ...prev, research: r }
  },
  async (prev, p) => {
    // The reader runs unless the page was recorded as stuck. Whether
    // anything still fails is the command's call, not the agent's word: the
    // reader's token is refused while a check fails.
    const last = prev.research || prev.fix
    if (!last || last.stuck_reason) return prev
    const r = await agent(reader(p), { label: `read ${p.place}`, phase: 'Read', schema: READ })
    return { ...prev, read: r }
  },
)

return pages.map((p, i) => ({ place: p.place, page: p.page, ...(results[i] || { failed: true }) }))
