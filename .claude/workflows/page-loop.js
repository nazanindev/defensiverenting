export const meta = {
  name: 'page-loop',
  description: 'Run the page loop (ADR-037) on the pages a run has taken: a fixer, then a research agent if work is left, then a reader',
  whenToUse: 'After `triage loop start <topic> -session <name>`. Pass { topic, pages: <its JSON output> } as args. Optional args.cmd, default "bin/prod triage".',
  phases: [
    { title: 'Fix', detail: 'one fixer per page, with the sources the page has', model: 'sonnet' },
    { title: 'Research', detail: 'pages with work left: new sources, then stuck' },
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
if (!topic || !pages.length) {
  throw new Error('args: { topic, pages: [{place, page, fixer, research, reader}] } from `triage loop start`')
}

const RESULT = {
  type: 'object',
  properties: {
    clean: { type: 'boolean', description: 'true only if `loop page` shows no failing check, no gap and no open to-do' },
    kept: { type: 'integer' },
    discarded: { type: 'integer' },
    left: { type: 'string', description: 'what still fails and what would fix it; empty when clean' },
    stuck_reason: { type: 'string', description: 'the reason recorded with `loop stuck`, if any' },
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

Read .claude/skills/page-loop/SKILL.md first. It is how the loop works.
See the page: ${cmd} loop page ${p.page}
The topic's shape: ${cmd} shape ${topic} -json

A command that refuses says why. Do not look for a way around a refusal: do not use another token, another command, or SQL. Report it instead.
Work only through these commands. Do not delete or edit files outside your own scratch files, and do not touch any cache.
Every fix is judged against the stored quote, never against what the source page says elsewhere.`

const fixer = (p) => `You are the fixer for one page of the page loop.

${common(p)}

Your token: ${p.fixer}
Try changes: ${cmd} loop change <file.json> -token ${p.fixer}   (add -apply once the dry run keeps them)

Your moves: words, label, quote, remove, merge, order, tip, untip. You work with the sources the page already has. You do not add a statement, change a source, or record the page as stuck; the command refuses those.

A statement is removed only to bring the page under a cap, one statement per change. A statement that fails a check is fixed, never removed to clear the check. When you cut, cut what a renter can least act on, and keep a statement that cites the law over one that cites guidance. If the statement you cut carries a tip, move the tip in the same change (untip, then tip under another statement that fits it).

Work until nothing fails, or until what is left needs a new source or was refused. Read the page again after every applied file.
If nothing fails: ${cmd} loop release ${p.page} -token ${p.fixer}
Otherwise leave the page as it is and say in "left" what still fails: the statement, the check, and what a source would have to say.`

const research = (p, before) => `You are the research agent for one page of the page loop. A fixer has already worked it and left this:

${(before && before.left) || 'The fixer did not report. Read the page.'}

${common(p)}

Your token: ${p.research}
Try changes: ${cmd} loop change <file.json> -token ${p.research}   (add -apply once the dry run keeps them)

You have every move, including claim and add. A new source follows the citation-research skill. Its quote is stored word for word from a source the command itself can read; your own word that you read it does not count, and the command refuses the move.

On an Arkansas, Georgia, Mississippi or Tennessee page, when no act, court opinion or government copy has the words, cite the official code by section (read .claude/skills/state-review-loop/no-free-code-states.md first). Never fetch a LexisNexis address. The quote waits for a person's read, and that is a finished page for you, not a stuck one.

A claim move keeps the statement's words and brings the source that backs them. Do not change what a statement says to fit a source you found.
A source backs an answer only if it is about renting a home. A case about a commercial lease, farm land or another kind of contract is not a source for this page. If the state has no law on a question, add nothing for it and say so in the stuck reason, with where you looked.
A statement is removed only to bring the page under a cap, one per change, and never to make room for a new one. Your two tries at a page move are your own; the fixer's do not count against you.

If nothing fails when you finish: ${cmd} loop release ${p.page} -token ${p.research}
If something still fails and no change passed: ${cmd} loop stuck ${p.page} -token ${p.research} -reason "..."
The reason is for a person: one or two short sentences in the editorial voice, what fails and why no change passed.`

const reader = (p) => `You are the reader for one page of the page loop. You did not write it. You change nothing.

Topic: ${topic}. Place: ${p.place}. Page id: ${p.page}.

List the unread statements: ${cmd} decide pass -page ${p.page}
For each one, fetch its source (${cmd} fetch <url>) and decide: does the stored quote back the sentence, all of it? PASS means the stored quote backs it. What the source says elsewhere does not count. A source that is not about renting a home (a commercial lease, farm land) does not back an answer here: leave it. A citation to a state code page on lexisnexis.com cannot be fetched and waits for a person's read of the source: judge only whether its stored quote backs the sentence. If in doubt, leave it and say why in one short sentence.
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
