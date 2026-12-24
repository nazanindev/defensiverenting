---
name: page-loop
description: How to run the page loop (ADR-037) on a topic. An agent fixes one failing statement at a time in a draft, the checks keep or discard each change, a person reviews pages. Use when cleaning up an existing topic, running a pilot, working stuck pages, or onboarding a new topic. Triggers - run the loop, clean up a topic, pilot, fix failing pages, stuck pages.
---

# Page loop

The agent decides what to try. The command decides what is kept. Agent judgement runs in this session and its subagents. No command calls an API.

The rules of the loop are in the commands, not here. A command that refuses says why. Do not look for a way around a refusal.

Read `docs/ADRs/ADR-037-page-loop.md` once. This file is how to run it.

## Before a run

- The checks must be the same build here and on the server. Deploy a check change before a run.
- `bin/prod triage shape <topic>`: the topic's shape. A topic with no must-answer questions or caps is not ready for the loop. Write the shape first, with Nazanin.
- `bin/prod triage loop <topic>`: every place and its state.
- Pick a session name for the run, for example `loop-deposits-1203`.

## A run

The main session does three things. It does not fix pages itself.

1. `bin/prod triage loop start <topic> -session <name> -pilot` takes the pages with work left, five at most, and prints one token for each agent of each page. Drop `-pilot` once a person has passed the pilot.
2. Run the `page-loop` workflow (`.claude/workflows/page-loop.js`) with `{ topic, pages: <that output> }`. It starts, for each page: a fixer on Sonnet, then a research agent if work is left, then a reader if nothing fails, then a section reader once every statement has passed. The order, the models and the tokens are fixed in the script.
3. `bin/prod triage loop <topic>` and report done, ready, being fixed, stuck and held, with the kept and discarded counts. For more pages, start again.

A page where nothing fails and only a read is left (statements the reader has not passed, or sections not read) is taken with `loop start ... -read`. Run the workflow with `readOnly: true` added to the args: it skips the fixer and goes to the readers.

## Order for a topic

1. **Pilot**: California, Wyoming, Ohio, worked to ready or stuck. Arkansas, Georgia, Mississippi and Tennessee are set aside: `loop start` skips them unless it is run with `-code-states`, and they run as their own batch after the ordinary states.
2. **Stop.** A person reads the three pages in the authoring app at `/topics/<topic>`. Problems with a page come back as to-dos. Problems with the shape come back as shape proposals, and become a shape or check change in a session. Rerun the pilot after a change.
3. **A person passes the pilot** on the topic's screen. Until then a claim on any other place is refused. No command passes a pilot.
4. **The rest**, five pages a run. A second claim in a state is refused: agents on one state share a source site.

## The numbers of a topic

When a page is ready, the main session files its numbers in `rule_values` (ADR-034). The question pages with a 50-state table will be built from them (ADR-020). The page agents do not do this.

1. `bin/prod triage shape <topic>` marks the questions that take a number: `days` or `days_where_set`. A topic may have others, such as late fees.
2. `bin/prod triage values list -concept <slug>` shows what is stored. `bin/prod triage values input <slug>` gives the tagged statements with their stored quotes.
3. Write a JSON list. Each row has `place`, `concept`, `kind` (`days`, `dollars`, `months_of_rent`, `percent`, `count`), `value`, `url`, `locator` and `quote`. Add `condition` for any case but the base one.
4. `bin/prod triage values <file.json>`, read it, then again with `-apply`. Filing the same place, concept and condition replaces the row.

Rules:

- Use only statements the reader passed. File a number only when the stored quote itself states it, and copy the quote exactly. The command does not check that the number is in the quote.
- Hours go in as days only when they convert exactly. Say "24 hours" in `note`.
- Where no law is found, record that too. Use `loop nolaw` and `loop nolaw-check` on a page in the loop, or `triage nolaw <records.json>` outside it. Both need two searches. Not finding a number in the stored quotes is not a search.
- Where the law answers in words and sets no number ("reasonable notice"), that is not "no law found". Keep the statement, file no record, and list the place in the report.

A topic is finished when every ready page has, for each of these questions, a number, a "no law found" record, or a place on that list.

## Before the next topic

What the first full topic (Breaking a Lease, finished 2026-12-11) showed. Do these before the pilot.

1. **Give the section reader this topic's headings.** `SECTION_ASKS` in `page-loop.js` lists, by topic, each heading and the question it asks. A topic needs its own lines there, and the workflow refuses a run without them. Then set `topics.section_read` before the pilot, so no page becomes ready without the read.
2. **Read the top of a pilot page as the renter would.** The checks cannot see tone. A person wrote the topic's intro frame (`topics.intro_before`, `topics.intro_after`) after reading a finished page and finding it read as a threat. Write the frame with her before the full run, not after.
3. **Read each risk class by hand once the pages pass.** A check that looks for exact words misses the next wording. Six pages promised a renter money with no warning because the rule knew "you can recover" and not "you can then recover" or "a court can order twice the deposit". After the run, list every statement that promises money, tells the renter to leave, or names a step with a risk, and read them against the notes on the page. Then widen the rule and test it with the sentences it missed.
4. **A statement can need two warnings.** The rule once gave each statement the first risk it found and stopped.
5. **Audit the topic again after any change to a note's words.** A new sentence in the small claims note made an unrelated Ohio statement look like a repeat of it.
6. **Look at what a fix took out.** A fix that adds an answer to a full page merges or cuts to stay under the caps, and a re-read can refuse a sentence an earlier reader passed. Both lose true lines without a failing check. Read the claims changed on the pages the loop fixed: South Carolina and North Carolina each lost a line this way.
7. **Look at each new statement that rests on a ruling.** The research agent finds rulings well and reports their limits (an order that says it is not precedent, a ruling that rests on a business lease). Those limits are in its report, not on the page. A person decides whether the statement stands.
8. **Changing a note at the top of a page changes every section's read.** Carry the verdicts over in the same migration when the note says nothing about a section's answer (see migration 000119).

Running it:

- One page alone first, and read its whole trail, before any batch. The first test page found four faults in the run itself.
- Then two runs of five pages in one workflow. Ten ordinary pages took about ten minutes.
- Keep the tunnel alive with a check that runs a real query. A stale tunnel keeps its port open and every command hangs.
- Court searches share one quota across every agent and session. Before a run, check it with `mcp__courtlistener__get_api_usage`: a thin state can use 30 or more requests, so do not start five pages with less than about 150 left in the hour. The prompts give each agent a budget of 12 requests a page and send it to the free court sites first.
- Agents keep their files in the scratchpad. Check `git status` for stray folders before a commit.
- A column the local command reads must be deployed before the run: push, wait for the deploy, rebuild `bin/triage`, then start.

## The agents of a page

Each holds a token for its job and its page. The command reads the job from the token.

| Agent | Model | May | May not |
|---|---|---|---|
| Fixer | Sonnet | `words`, `label`, `quote`, `remove`, `merge`, `order`, `tip`, `untip`, `intro`; release a page with nothing failing | `claim`, `add`; record the page as stuck; stamp |
| Research | the strongest | every move; release; record the page as stuck | stamp |
| Reader | the strongest | stamp statements with `triage decide pass ... -token`, once nothing on the page fails | change anything |
| Section reader | the strongest | give one verdict for each section with `triage loop sections <id> <file.json> -token`, once every statement has passed | change anything; judge sources |

### The section read

The statement reader asks whether a stored quote backs a sentence. The section reader asks whether a section answers the question in its heading. A section of true statements about something else fails. It is on for a topic when `topics.section_read` is set.

The command holds the rules:

- A read covers every section that has no standing pass, and no other.
- A verdict stands only for the section as it was read. A change to a section's statements, their order or their notes voids its verdict. A statement moved from one section to another voids both.
- A section that passed and has not changed is not read again.
- A page is ready only when every section has passed.
- A failed section becomes a to-do on its statements. The to-do gives the order of fixes: put the answer first; reword a statement to say what its quote answers; move a statement to the section whose question it answers and merge it there; find the law; propose "no law found". Each fact has one home, the section whose question it answers.
- After two fixes that do not pass, the third failure holds the page for a person, with the need "Decide".

`loop page` shows each section's standing verdict in `sections`.

A page goes to a person as stuck only after the research agent has tried it. A stuck page waits for a person's retry. The one exception: when a page stuck on a fault in the command and that fault is now fixed, the session that runs the loop clears it with `bin/prod triage loop retry <draft-id> -reason "<what was fixed>"`. Never use it for a page that stuck on its content or its sources.

## One page

1. `bin/prod triage loop page <draft-id>`: statements, which are locked, the failing checks on each, page checks, gaps, to-dos, tips, and the last discarded tries with the reason.
2. Write changes to a file and try them: `bin/prod triage loop change <file.json> -token <token>`. Without `-apply` it judges and writes nothing. Add `-apply` when the dry run keeps them.
3. Read the page again after every applied file. Keys of new statements and the list of failing checks change.
4. When nothing fails: `bin/prod triage loop release <draft-id> -token <token>`. A page with a failing check or an open to-do is not released.
5. The fixer, when work is left: leave the page and return what still fails: the statement, the check, and what a source would have to say.
6. The research agent, when no change passed: `bin/prod triage loop stuck <draft-id> -token <token> -reason "..."`. One or two short sentences a person can act on, in the editorial voice. Say what fails and why no change passed.

## Rules of a change

- A change names one failing check (`check`, and `key` when the check sits on a statement) and carries one or more moves. All its moves are judged together.
- It is kept only if that check got better and no other check got worse. A discarded change says why. Read the reason before the next try.
- A change comes only from an agent of the run that holds the page.
- **Old approvals are read again.** When a run takes a draft, every statement approved before the reader's present rules (`LoopReadSince` in `pageloop.go`) counts as unread. A page with nothing failing is put back with `bin/prod triage loop reread <draft-id>...`, then taken with `-read`. A page is called ready to a person only after one more agent, told nothing of the run, has read it whole.
- **The strongest model reads.** Run the workflow without `model`, so research, second searches and readers use the session's model. Only the fixer is on Sonnet.
- **The numbers go into the rule values table as the loop goes.** The workflow's last step, for a page that came through whole, files a row in `rule_values` for each number a statute, regulation or ordinance sets on a question that takes one (`triage values`). A page with no number files nothing: the table shows it as answered in words or as no law found. For pages that were ready before this step existed, run the workflow with `valuesOnly: true` and `pages: [{place, page}]`.
- **A state page holds statewide law.** A city's rule goes on the city's page. **A place with no law on the topic's first question gets a short page**: `loop page` and `loop start` say `"short": true`, the cap is lower, and a court ruling has to pass the test in the workflow to be on it.
- **A statement that holds a question and does not answer it.** Once the section reader has failed its section, the research agent may propose "no law found" for that question. When the second search agrees, take the statement out and add the site's own in one change.
- **One to-do, one change.** A to-do closes with the first change that names it. Work that takes two changes (two removals, or a removal and a rewording) is filed as two to-dos, or the second half is refused.
- **Cuts first.** While the page is over its size, a statement fix for another check is discarded. Cut or merge to size, then fix statements.
- A locked statement passes every check and has no to-do. `words`, `quote`, `label` and `claim` moves on it are refused. `remove`, `merge`, `order`, `add`, `tip` and `untip` may act on it.
- Each kind may touch only its own part:
  - `words`: the body. Citations and tags are kept for you.
  - `quote`: quotes and locators from the same sources. Every quote is fetched live and must be verbatim. The new quotes keep every word the sentence shares with the old ones; to drop a clause in the middle, cite the source twice with one piece each.
  - `label`: `concept` and `stage`.
  - `claim`: new citations under the same words. Use it when the source changes. It shows as a changed claim to the reviewer.
  - `merge`: the merged statement keeps every citation of both.
- **A statement leaves only to meet a cap.** A `remove` names `over-statements`, `over-words` or `over-extras` (or does a to-do), one statement per change. A statement that fails a check is fixed, never removed to clear it. A page over a cap by two comes down in two changes; each cut is kept while the page gets smaller.
- **A to-do that removes a statement may open a gap.** When a person finds a statement does not answer its question, the removal is kept though the question is then open. File the no-law proposal after the removal, not before: the command takes it only for an open question.
- **A question the topic never cuts.** The shape names extras a page keeps when it has them (`triage shape <topic>` marks them "never cut"). The first statement on one does not count toward the extras cap, and the page's only statement on one is not removed for any cap. Cut something else. The rule guards against the caps only: a change that does a to-do on that statement may remove it.
- **When taking a warning out leaves a statement too hard to read.** Take the sentence out anyway, in its own change that names `warning-in-statement` or `advice-in-statement`. The command keeps it though the statement now fails `plainness`. Then fix `plainness` on that statement with a `words` move in the next change: shorter sentences, everyday words, the same facts.
- **The special protections section holds four statements.** A page over that fails `over-special`. A statement in that section may run to 110 words, so a merged statement keeps who qualifies, what proof to send, every deadline and every warning. The words past 75 are not counted against the page. Merge statements on the same protection into one (who qualifies and what to send; the deadline and when it takes effect; what is still owed). A `remove` that names `over-special` is refused: no protection is cut to make room.
- **Each section gives the renter something to do.** A section that answers a must question and gives no step fails `section-no-step`. Add the step the law gives (who to tell, what to send, by when), from a source. Where the law gives none, attach a tip that fits a statement in the section. The section on when a renter may leave is stricter: a tip does not count there. It needs what the law says the renter does. If the law lets the renter act and sets no step, the research agent proposes that finding: `bin/prod triage loop nostep <draft-id> -token <research> -concept <slug> -searched "..."`. A second, separate search confirms it. Then the step check names one sentence to add at the end of the statement, with a `words` move that changes nothing else: "The law does not set a notice you must give or a time you must wait." The command refuses that sentence on a page with no confirmed finding.
- **Ask in writing.** On Repairs, the section on asking for repairs opens with a statement that tells the renter to ask in writing, or it fails `ask-in-writing`. Where a source on the page says the request is written, that statement leads. Where none does, the section opens with a statement of the site's own (one citation `{"kind": "editorial"}`, no quote) that says to ask in writing and says nothing about what the law requires. It does not answer the question: the page still says what the law gives the landlord to do.
- **Paying for a repair yourself.** On Repairs, a statement that gives the law on paying for a repair and taking it off the rent sits under the last section, "Paying for a repair yourself", or it fails `question-stage`: move it with a `label` move that sets its stage and an `order` move, in one change. A statement that says no law was found stays under "If it is still not fixed". The first statement of the section carries `repair-deduct-risk-evict`, and that note sits nowhere else.
- **A step before court.** A section that sends the renter to court fails `court-first` until a statement before it gives a step short of court, from a statute or the state's own guide for renters. If neither gives one, the research agent proposes that with `loop nostep`; after a second search agrees, a tip in the section stands in.
- **A statement that cites a statute speaks as the law.** `guide-named` fails a statement that cites a statute and says a guide says it. Take out the words naming the guide. A statement under a no-law note keeps them.
- **Where a warning sits.** Under the first statement that names its step. When no statement names it, at the top of the page: a `tip` move with no `key`. To move a note, `untip` it where it is and `tip` it where it goes, in one change. Two notes read together (the short rent warning and the line that a court might disagree) move in the same change.
- If the statement you cut carries a tip, move the tip in the same change (`untip`, then `tip`).
- **The intro.** A page's intro is the topic's opening lines, the page's own lines, and the topic's closing lines. The loop changes only the page's own, with an `intro` move (`body`) in a change that names a check on the intro: `intro-missing`, `intro-days`, `intro-off-page` or `intro-long`. On a topic that names a question for its intro (`topics.intro_gives`), the page's own lines give the number of days that question's statement gives and no other number of days, and name nothing the page no longer covers. The topic's lines are written and approved by a person, and they show on live pages as soon as they are set.
- **Answer a gap with the statement that already answers it.** Before you `add` a statement for a gap, read the page: a statement under another label may already say it (a deposit deadline statement that also says what the landlord may keep). Then use a `label` move that names the `gap` check and sets the statement's concept to the open question, with the note the question needs attached in the same change. This works on a locked statement, because its words do not change. Add a second statement only when no statement on the page answers the question. The shape gives the deposit one statement.
- **Where a new statement goes.** An `add` move puts the statement after the one its `after` names, or last when `after` is empty. `"after": "first"` puts it first on the page, for a page with no statement yet in its first section.
- **A note the new statement needs.** Some notes must sit under a statement, such as the small claims note under the deposit statement. When you `add` that statement, attach the note in the same change with a `tip` move whose `key` is `"new"`. It names the statement the change adds. A change with that move holds exactly one `add`.
- **No law, and the state's guide answers.** When two separate searches find no statute and no court ruling on a rented home, and a guide the state itself publishes for renters answers the question, the second search records the guide (`loop nolaw-check ... -result guide`). The gap check then names the guide. The research agent adds a statement that says what the guide says and names who publishes it, cites the guide, and attaches `no-law-guide-says` under it with a `tip` move whose `key` is `"new"`. The command accepts guidance alone for a legal rule only there. A legal aid page or a city's guide is not the state's guide.
- **No law, and the page already answers from a guide or legal aid.** A statement on a must question that cites only a state guide or a legal aid page fails `below-tier` or `nonprofit-alone`. The research agent looks for the law. If there is none, it proposes the finding with `loop nolaw` for that question, and the statement stays on the page. When the second search also finds no law, the check names the note to attach under the statement: `no-law-guide-says` for a state guide, `no-law-legal-aid-says` for legal aid. Without the two searches on record, the check still fails.
- **The state's guide and a lower court disagree.** Where no state law settles a question, the guide answers one way and a lower court's ruling on a rented home answers the other, the page says both: the guide's statement, then the ruling in a statement of its own. The note under the guide's statement is then `no-law-sources-disagree`, not `no-law-guide-says`. One note covers the question: a later statement on the same guide, such as an example, needs none. A second search that came back in doubt is settled by a person (`loop settle`).
- **A rule from a court ruling says so.** A statement that cites a court ruling, with no statute, regulation or government guide beside it, fails `ruling-unsaid` until its words say a court said it ("A court said", "Courts say"). A legal aid page beside the ruling does not change this. The fix adds those few words, keeps them no stronger than the ruling, and changes nothing else. A worked example under the rule and a ruling cited because it quotes the statute are left alone.
- **No law answers the question directly.** The site has a note for that question (`no-law-unsafe-home`, `no-law-new-renter`). The note tells the reader about a statement, so it sits only under one. When a statute or a ruling on a rented home gives the renter something else for the same problem, the second search records it (`-result near`), the research agent adds a statement that says what it gives and no more, and the note goes under that statement. A page never says only that no law was found: it says what was found. The second search looks, in order, for a near statute or ruling, the state's own guide, then a legal aid group's guide (`-result near`, `guide`, `legalaid`), and the page gets a statement on it with the note under it. Only when none of them says anything the renter can use is the bare record filed. The page then carries no note. The gap check then asks for a statement of the site's own on any must question, citing only the site. It says we found no law or court ruling on the question and no more: the warnings under it carry the risk. It says the lease may answer the question, unless a warning under it already says so. It does not tell the renter to take a step. A note under it links to local help: a warning that already links there, or else `no-law-ask-local-help`. The check gives an example (`NoLawExample` in `auditrules.go`); the words are the agent's. The statement stands only on the record of the two searches. A ruling on a business lease is never put on a renter's page.
- **No step before court was found.** On a question that needs a step before court (`stepBeforeCourt`), once two searches record that none exists, the section opens with the site's own statement that says so and points to the lease, with a tip under it that gives the renter something to do and the local help note. A statement about court never leads that section.
- **A statement says what its rule means for the renter.** A statement that states a fact and stops fails its section's read. The fix is a `words` move with `"explain": true`, which adds one plain sentence on what the rule means and makes the statement also cite the site (`/editorial`). The reader passes that sentence only when it follows from the quoted rule and adds no new rule, number, deadline, right or step.
- **A page where the law is thin says so at the top.** When two searches found no law for two or more of the questions a topic must answer, the page carries `thin-law` at its top (a `tip` move with no `key`). `no-law-ask-local-help` still sits under each statement that says we found nothing, unless a warning under that statement links to local help. A topic uses the note once it is in the topic's shape, with words that name the topic.
- **A step the law puts first is never left out.** Where the law lets a renter end the lease, hold back rent, make a repair or sue only after a notice, a wait or another step, the statement says the step and the wait. The reader does not pass a statement that leaves it out, even when every sentence is backed. Found on Texas landlord entry: "You may end the lease" left out the written request and the 3 days.
- **Two statements on a page do not disagree.** The section reader reads the whole page and fails a section whose statement tells the renter something different from another statement on the same question.
- **A ruling decided one case.** A page with a statement that rests on a court ruling, with no statute, regulation or government guide beside it (the same test as `ruling-unsaid`), carries the note `court-ruling-one-case` once, under the first such statement. The check names where it goes.
- **A state with no law on the question turns to the court-made rule.** Where no statute or ruling says what a renter can do after an entry with no notice, the gap check opens a second question: has a court used quiet enjoyment or trespass against a landlord who came into a rented home (`Backstops` in `auditrules.go`). The research agent searches the opinions and adds the ruling as a statement that says a court said it, or proposes no law found for it. Only after that does the page say nothing was found.
- **A `claim` move keeps the words**, with one exception. When a statute or regulation says something else than the statement, a `claim` move may rewrite the statement to the law's words. The command checks: the section is cited and quoted, same question and section, the only move of its change, every number in the new words is in a stored quote, and `why` says what changed. A note with the old words is left on the statement. Guidance, a booklet or a court opinion never allows a rewrite.
- **No law found takes two searches.** The research agent proposes it: `triage loop nolaw <id> -token <research> -concept <slug> -searched "a; b"`. A second agent with the checker token, told only the place and the question, searches again and answers with `triage loop nolaw-check`. The record is filed only if both find nothing. If the second finds law, it becomes a to-do on the page. Not available in Arkansas, Georgia, Mississippi and Tennessee.
- **A code only a person reads.** On an Arkansas, Georgia, Mississippi or Tennessee page a statement may cite the official code (ADR-038; see `state-review-loop/no-free-code-states.md`). The command stores the quote unconfirmed and the page goes to a person as "to confirm". Use it when no act, opinion or government copy has the words. Copy the section's words exactly from a mirror you read as a lead.
- **No quote on an agent's word.** The command reads every new quote from the live source itself. A quote it cannot find or cannot read is not tried.
- Two discarded page moves for one check on one page and the command says STOP. The fixer and the research agent each have their own two. Once the tries at a cut are used, statement fixes are open again.
- A to-do is a change with `"check": "todo"` and `resolves` (statement to-dos) or `resolves_page_todos` (page to-dos) listing the ids it does.
- A new answer needs research. Follow the `citation-research` skill. The quote is stored verbatim from the live source.
- Every body follows the `editorial-voice` skill. The voice lint is one of the checks.

## The change file

```json
[
  {"page": 155, "check": "voice", "key": "<statement-key>", "why": "plain words",
   "moves": [{"kind": "words", "key": "<statement-key>", "body": "The landlord must send your deposit back within 30 days after you move out."}]},

  {"page": 155, "check": "over-statements", "why": "repeats the 30 day rule",
   "moves": [{"kind": "remove", "key": "<key-a>"}]},

  {"page": 155, "check": "gap", "why": "answers the interest question",
   "moves": [{"kind": "add", "after": "<key>", "statement": {
      "body_md": "...", "concept": "deposit-interest", "stage": "...",
      "citations": [{"url": "https://...", "publisher": "...", "kind": "statute", "locator": "...", "quote": "..."}]}}]},

  {"page": 155, "check": "tip-missing",
   "moves": [{"kind": "tip", "key": "<key>", "advice": "photos-when-you-leave"}]},

  {"page": 155, "check": "todo", "resolves": [412],
   "moves": [{"kind": "merge", "key": "<keep>", "merge_key": "<fold-in>", "statement": {"body_md": "...", "citations": [...]}}]}
]
```

Other moves: `intro` takes `body`; `quote` takes `citations`; `label` takes `concept` and `stage`; `order` takes `order`, every key on the page; `untip` takes `key` and `advice`.

## A refusal

Report it. Do not use another token, another command, or SQL to get past it.
