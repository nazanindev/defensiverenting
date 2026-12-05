# ADR-038 — A state code only a person can read is cited, and a person confirms it

| | |
|---|---|
| Status | Accepted 2026-12-05. Built. |
| Date | 2026-12-05 |
| Amends | The 2026-10-02 rule for states with no fetchable code (`.claude/skills/state-review-loop/no-free-code-states.md`): the official code may now be cited. ADR-037 (a sixth page state, to confirm). ADR-018 D5 (a person's attestation, used here on purpose and with a date to read again). |

## Context

Arkansas, Georgia, Mississippi and Tennessee publish their official code only on a LexisNexis site. The site's terms do not allow software to read it. Since 2026-10-02 these states were written from government copies, acts as passed and court opinions, and the code itself was never cited.

That left their pages thin. Tennessee rests on a Legal Aid booklet with no section numbers. Mississippi's attorney general copy is out of date for many sections. In the second pilot of the page loop the Tennessee page could not move: the rules exist in the code, and no page that software can read quotes them.

These are states with few renter protections and little free help. A held page helps nobody there.

Tested 2026-12-05:

- No current independent copy of these codes exists. Public.Resource.Org has no Tennessee copy, and its Georgia, Mississippi and Arkansas copies are from 2019, 2013 and 2012.
- Tennessee's acts site serves its public chapters only to a browser's name.
- Another site in this field verifies these four states the same way: on acts, opinions and agency pages, with code-only statements held back and left out of its weekly check.

## Decision

### D1. The code may be cited in these four states

A statement on an Arkansas, Georgia, Mississippi or Tennessee page may cite the official code by section. The source is the state's public-access page:

| State | Page |
|---|---|
| Arkansas | https://www.lexisnexis.com/hottopics/arcode/ |
| Georgia | https://www.lexisnexis.com/hottopics/gacode/ |
| Mississippi | https://www.lexisnexis.com/hottopics/mscode/ |
| Tennessee | https://www.lexisnexis.com/hottopics/tncode/ |

The citation is a statute. It names the section and carries the words. No other LexisNexis address is a source, and no other state cites its code this way.

An act as passed, a court opinion or a government copy is still preferred when it has the words, because software can read those.

### D2. No command fetches the code page

Every fetch path refuses a LexisNexis address: the quote check, the agents' fetch tool, the headless render, the archive fallback and the weekly source check. The terms block software, and we do not work around them.

An agent that needs the words reads a code mirror as a research lead, the same way a lawyer's article is read (2026-08-21 rule). The mirror is never cited.

### D3. The quote waits for a person

A code quote is stored unconfirmed. Nobody's word stands in for the read, the agent's included. The page cannot be published while a code quote waits.

A person opens the section on the state's page in a browser and presses Confirm on the page screen. That stamps who read it and when.

A read stands for 180 days. After that the quote waits again, on live pages too, because nothing watches these sections for changes.

### D4. A sixth page state: to confirm

| State | Meaning |
|---|---|
| Stuck | The agent tried and stopped. Someone has to work out why. |
| To confirm | The agent is done. A person's read is the planned next step. |

A page is to confirm when nothing fails, every statement is read, and one or more code quotes wait. A page that is also stuck shows as stuck. The topics table has a count for it, the topic screen says how many quotes wait, and the page screen has one Confirm button per statement.

A waiting quote never counts for or against a change in the loop, and it does not unlock a statement. It is not the agent's to fix.

### D5. The reader is told

Under a code citation the public page says: "A person read this section on [date]. This state's code cannot be checked automatically."

### D6. A browser's name for a host that refuses ours

When a host answers both our named user agent and Go's default with 403, the fetcher tries once more with a browser's name. This reads Tennessee's public chapters. It does not apply to a LexisNexis address (D2).

## Not built

- Watching each legislature's list of new acts for the sections these pages cite. Until then the 180-day read is the only check for change.
- A list of every waiting quote across topics. Today they are found page by page.
