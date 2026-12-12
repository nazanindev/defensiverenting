# ADR-037 — The agent fixes statements, the checks keep or discard, a person reviews pages

| | |
|---|---|
| Status | Accepted 2026-12-03. Built so far, on a branch: page states (D5), the keep-or-discard change with the lock (D2 to D4), to-dos and notes (D7), the claim and the step record (D10), the three screens (D6), shape proposals (D10), the `triage loop` commands and the `page-loop` skill, the rules of a run (D12). Not built: the reviewer's moves on the page screen (D8), computed format parts (D9). First pilot run on breaking a lease 2026-12-04: all three pages stuck, and the rules it showed were missing were added to D12 on 2026-12-05. |
| Date | 2026-12-03 |
| Amends | ADR-014 and ADR-021 (a change no longer waits in a queue for a person), ADR-024 (the queue page and its ranking go away), ADR-025 (page moves are steps of the loop), ADR-035 (D4 pilot places are fixed, D5 bulk edits no longer go through proposals), ADR-036 (D4: some tip placements are computed, not stored), ADR-016 (same) |
| Mock | https://claude.ai/artifact/NQ3W1j8wbRLMMiH71PbDDM (private; sample numbers) |

## Context

The topic formats are designed (ADR-036 D4). The pages do not match them, and the backfill that should make them match does not finish. Three causes:

- **The target moves.** A format rule changes after the pages exist. Each change became its own pass over 50 pages.
- **Nothing says a topic is done.** The quality map reports failures. It does not say which pages are finished, which wait on a person and which are stuck.
- **Fixes are repeated.** A whole-page fix by an agent rewrote parts that were fine. Each rerun fixed one thing and disturbed another, so pages were redone several times.

The queue has its own problem. A proposal is a replacement statement (ADR-014). The same row is used for a drift finding, a quote change, a rewording, a label change, a page move and a doubt with no fix. These come from different places and need different fixes and different review. One flat list hides that.

The main use of this design is cleaning up the existing topics. New topics are rare.

## Decision

### D1. Checks decide what is wrong. Nothing is filed.

A page is judged against its topic's shape by the computed checks. The list of pages that need work is computed each time it is read. No work item is stored, so nothing goes stale when the shape changes. A shape change reopens only the pages and statements that now fail.

### D2. The agent edits one statement at a time, in a draft

- The agent never rewrites a page and never edits a live page. A live page gets a revision draft.
- A **statement fix** changes the words or citations of one failing statement.
- A **page move** treats statements as whole blocks: remove, move, add a statement for an unanswered question, attach or detach a tip. A merge makes one new statement that carries every citation of both.
- Page moves run first, then statement fixes.

### D3. A passing statement is locked

The lock freezes a statement's words and citations. It does not freeze its place on the page. A locked statement can be moved or removed by a page move. A merged or new statement is unlocked and must pass the statement checks. A to-do on a statement (D7) unlocks it.

### D4. A change is kept only if nothing got worse

After each change the checks rerun. The change is kept if its check now passes and no other check on the page got worse. Otherwise it is discarded. Each check also limits what its fix may touch: a wording fix cannot change a citation, a quote fix cannot change the sentence, a label fix changes nothing a reader sees.

The agent gets two tries at a page move. Then it stops and records why.

### D5. A page has one of five states

| State | Meaning | Needs a person |
|---|---|---|
| Done | The live page passes every check | No |
| Ready | A draft passes every check and waits to be published | Yes |
| Being fixed | The agent has work left | No |
| Stuck | The agent stopped and gave a reason, or a to-do it could not do is open | Yes |
| Held | Left alone on purpose, with a reason and sometimes a date to look again | No |

A topic is done when every place is done or held.

ADR-038 adds a sixth state, to confirm: the agent is done and code quotes wait for a person's read.

### D6. A person reviews pages, not statements

- The dashboard is one number and a table of topics. Each row has six counts: law changed, done, ready, being fixed, stuck, held. Law changed, stuck and ready stand out. The rest are grey. There are no totals across topics.
- The topic screen is the Pages table filtered to one topic: place, state, reason, last updated. Rows that need a person sort first. It has one Publish button for every ready page.
- The page screen is one screen for every state. The top line gives the state and the action that fits it. The body is the statements in order, with their tips, warning notes and notes.
- Where a live version exists, the page screen shows it beside the draft. A statement whose claim changed is marked: new, source changed, or removed. Rewording, labels, moves and tips are shown and not marked.
- "Claims changed" is a guide to where to look. It does not block publishing. Publish on the topic screen takes every ready page. A newly placed tip is not a claim changed.
- New claims go live on the strength of the checks, the reader pass and the pilot. A person does not read each one.

### D7. Two kinds of note

- A **to-do** asks for a change, on a statement or on the whole page. It holds the page from publishing until closed. The agent tries it on the next run. If it cannot, the page is stuck with the to-do as the reason. A to-do filed on a ready or live page moves it to being fixed.
- A **note** is for reference. It never blocks and never changes the page's state.

Today's reviewer notes and the reader agent's doubts become to-dos.

### D8. A reviewer has every move the agent has

Edit, merge, split, move, add a tip, remove, add a statement, change the question, change the source. A person and the agent use the same code for each move. A person's save on a draft is never refused (ADR-013). The checks rerun and the page shows what still fails.

There is no per-page exception to a rule. If a rule is wrong for a topic, the shape changes. The "searched, no law found" record (ADR-028 D5) stays.

### D9. Format parts that can be computed are not stored on pages

The title pattern, section headings, order within a section, notes at the top of a page and tips keyed on a question are computed when the page is shown. A change to any of them reaches every page at once and needs no fix pass. Answers, and tips keyed on an action, stay stored. This reverses the 2026-11-13 line in ADR-036 D4 that every tip placement is stored on a statement, for question-keyed tips only.

### D10. Session and portal

| Where | Work |
|---|---|
| A local session | Write or change a shape. Change a check. Start a run. |
| The authoring app | Read pilot pages. Clear stuck pages. Read the before and after. Publish. File a to-do or a note. Propose a shape change. |

- The agent runs only in a local session (no API call in any command). It reads and writes prod over the tunnel. The authoring app only reads the database.
- A retry asked for in the app waits for the next local run. The button says so.
- A shape change proposed in the app is a note on the topic. The change itself is made in a session.
- A page carries a claim while a session works it, and a last-worked line: when, and how many changes were kept and discarded.
- The checks must be the same build in the session and on the server. A check change is deployed before a run.

### D11. The pilot is California, Wyoming and Ohio

One state with detailed law, one with thin law, one ordinary state: California, Wyoming and Ohio. The same three for every topic.

Until 2026-12-06 the third was Tennessee, as the state with no free official code. The pilot on breaking a lease showed that those states are not a test of the common case: their pages were written from booklets and need rewriting, and each ends waiting on a person's read (ADR-038). Arkansas, Georgia, Mississippi and Tennessee are now set aside. A claim there is refused unless the run opens them with `-code-states`, and they run as their own batch after the ordinary states. This closes the open question in ADR-035. If a topic comes back with many stuck pages after a clean pilot, one of the three is swapped for that topic.

### D12. The rules of a run are in the commands

A rule an agent could skip is enforced by the command, not written in the skill.

| Rule | How it is held |
|---|---|
| Pilot first | A claim outside the three pilot states is refused until a person passes the topic's pilot. The pilot is passed in the authoring app. No command passes it, and it cannot be passed while a pilot page is being fixed. |
| A change comes from the run that holds the page | A change without a live claim is refused. |
| One agent in a state | A claim is refused while any run holds another page in that state. |
| Five pages at a time | A run holds five pages at most. |
| Cuts before statement fixes | While a page is over its size, a statement fix for another check is discarded. |
| A page ends one of two ways | A page with a failing check or an open to-do is not released. It is fixed or recorded as stuck. Only the run that holds it records it as stuck, and only while something fails. |
| Each agent has one job | A run gives each agent a token for its job and its page: fixer, research, reader or checker. A command reads the job from the token. |
| A new source is research | The fixer's `claim` and `add` moves are refused. |
| Research before a person | Only the research agent records a page as stuck. |
| The reader is not the writer | A page the loop works is stamped only with its reader's token, and only once no check on it fails. An open to-do does not stop the reader: it files one for a statement it will not pass and still stamps the others. |
| An agent's to-do the page already does | The research agent may close it with no move and a reason. A person's to-do is done by a change or closed by a person. |
| A shared statement reads the same everywhere | The topic's wording of a statement every page shares is held in the check (`shared-wording`). A words move that fixes it must bring those words exactly. |
| A statement leaves only to meet a cap | A removal names a size check that fails, or a to-do, and takes one statement. Removing a failing statement to clear its own check is refused. |
| A new source backs the words as written | A `claim` move that changes the statement's words is discarded, with one exception: a rewrite toward the law. The new words must be backed by a statute or regulation that is cited and quoted. The statement keeps its question and section. The rewrite is the only move of its change. Every number in the new words is in a stored quote. The agent says what changed, and that is left as a note on the statement. (2026-12-05: without this, a page written from a booklet could not be corrected to the code.) |
| A hint is left for a person | A change that names a check which is only a hint on the page is discarded. |
| A quote fix keeps the sentence backed | A `quote` move is discarded when the new quotes lose a word the sentence shared with the old ones. It is a word-level floor. The reader still judges whether the quote backs the sentence. |
| No law found takes two searches | The research agent proposes the record with where it looked. A second agent, with its own token and told only the place and the question, searches again. The record is filed only when both find nothing. If the second finds law, it becomes a to-do on the page. Refused in the four states whose code no command can read (ADR-038). The record needs no person's confirm and is shown on the page screen. |
| No quote on an agent's word | The loop reads every new quote from the live source itself. A source this machine cannot read is not a source for a change. |
| Each job has its own tries | The two tries at a page move are counted per job. Once the tries at a cut are used, the cuts-first rule yields. |
| The order and the models | The run is a script (`.claude/workflows/page-loop.js`): for each page a fixer on Sonnet, then a research agent if work is left, then a reader if nothing fails. The session does not choose. |

The gate is one step for an agent and three stages inside (2026-12-06): who is asking, is the change well formed, and did the page get better, with the fix each check accepts looked up between the last two. Each rule is one named entry in `internal/store/looprules.go`: a name, a sentence a person can read, and the code that holds it. Adding a rule means adding an entry; the gate does not change.

`triage loop start` takes the pages and gives out the tokens. Its output is the script's input.

The limit: every agent runs on the same laptop with the same database access. The tokens stop an agent that is careless or looking for a shortcut through the commands. They do not stop one that writes SQL. The agents are told not to, and the step record shows what each token did.

What the first pilot showed (2026-12-04, breaking a lease). The count of failing checks rewards deleting: a failing statement removed is a failure gone. The research agent took the first source that passed the tier check, including cases about other kinds of lease, and changed one claim to fit its source. Six quotes went in on the agent's word because the quote check could not read a PDF. The four rules above come from that run. Two check changes come from it too: the shared CFPB statements are not held to the source tier, since their words and source are fixed for the topic, and the court papers tip may sit under the shared statement on being sued for a debt.

A rule from reading the pilot pages (2026-12-05): what a tip, a warning or a page note says is said by attaching the registry entry, never by writing its words into a statement. The checks held this for the "owe" and "evict" warnings only. They now hold it for every warning (`warning-in-statement`) and for the known line of every tip (`advice-in-statement`). The shared statements are held to it too: the pay-and-benefits statement ended with the court papers tip in other words, and the fix is the same cut on every page, made page by page in drafts. The court money note no longer needs a quote from the page's own state (migration 000102): it only speaks where a page names an award, and what it says is true everywhere. The test is by known phrases plus a strict near-copy match; a looser word match was tried and flagged plain rules of law. A tip said in other words is for the reader to catch.

Amended 2026-12-11: the section read. Every check so far judged a statement, or counted that a question had a statement tagged for it. Nothing asked whether a section answers the question in its heading. North Carolina's section on when a renter may leave held a deposit rule and a repair duty, both true and sourced, and neither said when a renter may leave. A second reader now reads each section as a renter would, once every statement has passed, and gives one verdict for it. A topic takes the read when `topics.section_read` is set; Breaking a Lease is the first.

| Rule | How it is held |
|---|---|
| A read covers what waits | `loop sections` refuses a file without a verdict for every section that has no standing pass. |
| A changed section is read again | A verdict is stored with a hash of the section: its statements in order, their words and the notes under them. A verdict with another hash does not count. A statement moved between sections changes both hashes. |
| A passed section is left alone | A verdict for a section that passed and has not changed is refused. A second reader could disagree with the first about the same words, and that would send a sound section back to be fixed. |
| Ready means every section passed | A draft is ready only when no section is unread or failed. |
| Each fact has one home | A failed section becomes a to-do whose words the command writes: put the answer first, reword to what the quote answers, move a statement to the section whose question it answers and merge it there, find the law, propose "no law found". A "No law found." note that leads a section is an answer. |
| Two fixes, then a person | The third failure of a section holds the page with the need "Decide". |

The section reader has its own token and changes nothing. It does not judge sources.

## The workflow

For an existing topic:

1. Write the shape in a session.
2. The checks run. The dashboard shows what fails.
3. A local run makes revision drafts for the three pilot states.
4. A person reads the three before and afters in the app. A problem with a page gets a to-do. A problem with the shape gets a shape proposal, which becomes a shape or check change in a session. The pilot reruns.
5. Nazanin passes the pilot on the topic's screen.
6. A local run does the other 48.
7. A person clears the stuck pages: edits, leaves a to-do and asks for a retry, or holds. If several are stuck on one check, the shape changes.
8. A person publishes.

Upkeep: a changed source puts the page in the Law changed column and the next run drafts a revision. A shape change reopens only what it breaks. A to-do on a live page moves it to being fixed.

A new topic differs in two steps. In step 3 the agent drafts the pages with research. In step 4 the pilot read is a full read, since nothing is live to compare with.

## What goes away

- The proposal queue page (`/queue`) and its ranking.
- A proposal as something that waits for a person.
- Per-rule backfill passes over a topic.

The Quality tab stays a monitor. The per-page statement view stays and becomes the page screen.

## Order of work

Nothing moves until Nazanin says go.

1. Page states (D5), computed from what exists: checks, stamps, notes, page flags, drafts. The dashboard table and the topic table read them.
2. To-dos and notes (D7), the page-level to-do, the claim and the last-worked line (D10).
3. The loop: a command that lists a topic's failing pages with what is unlocked, and an apply step with the lock (D3) and the keep-or-discard rule (D4).
4. The page screen (D6): the top line per state, the before and after, claims changed.
5. The reviewer's moves (D8).
6. Computed format parts (D9).
7. Shape proposals from the app (D10).
8. One existing topic end to end, starting with one that has a shape (eviction or breaking a lease).
9. Last: an audit of the revision drafts and pending proposals already on prod, and a decision to publish them or drop them. `/queue` is removed after that.

## Not verified

- Which of the moves in D8 the edit form already offers a person.

Settled in the build: a change does not go through the proposal table. It uses the same page save, the same quote check and the same merge rule as an approval, inside one transaction that is rolled back when the page comes out worse. A partial fix is kept: a change that lowers the count of a check on a statement is progress even when the check still fails there, and the statement stays unlocked for the next change.

## Deferred

- Answers as stored rows with children (ADR-036 D8). This design does not need it. It removes the last repeated work: one answer fixed once for every page that shows it.
- A scheduled local run, if the laptop becomes the bottleneck.
- Sorting topics by law changed, if the number of topics grows.

## Open questions

- Whether the Statements tab stays in the top navigation. Open notes become stuck rows and a changed source becomes the Law changed column. Only the by-concept view has no replacement.