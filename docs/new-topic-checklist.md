# Starting a topic with the page loop

The path a topic takes from no shape to published, and who does each step. Written after the first full topic, Breaking a Lease, was published on 2026-12-11.

How the loop works is in `docs/ADRs/ADR-037-page-loop.md`. How an agent runs it is in `.claude/skills/page-loop/SKILL.md`. This page is the order of work.

## 1. Write the topic's shape

Who: a person and a session.

A topic cannot run until its shape is filled. `bin/prod triage shape` lists every topic and the parts it is missing. As of 2026-12-11 Breaking a Lease, Facing Eviction, Landlord Entry and Repairs are filled.

The shape has four parts:

- The title and what the page covers.
- The questions every page must answer, and the heading each one sits under.
- The tips and warnings the topic uses, and whether each goes on every page or only where it fits.
- The size limits and the order of the sections.

This is the biggest step. The rest follows the same path each time.

## 2. Set up the readers

Who: a session.

- Give the section reader this topic's headings and the question each heading asks, with one example of a statement that is true and sits under the wrong heading. They are listed by topic in `SECTION_ASKS` in `.claude/workflows/page-loop.js`. A run for a topic with no lines there is refused.
- A warning that states a consequence needs a government or nonprofit quote from the page's place, or a national one, before a page publishes with it. Find the quotes for the pilot states before the pilot.
- Set `topics.section_read` for the topic, so no page becomes ready before its sections are read.
- Deploy before any run. The checks must be the same build on the laptop and on the server.

## 3. Run the pilot

Who: a session.

California, Wyoming and Ohio. Run one page alone and read its whole trail before the other two.

```
bin/prod triage loop start <topic> -session <name> -pilot
```

Then the `page-loop` workflow with that output.

## 4. Read the pilot

Who: a person.

Read the three pages in the authoring app at `/topics/<topic>`, as a renter would. The checks cannot see tone.

- Write the topic's intro now: the lines every page opens with and closes its intro with (`topics.intro_before`, `topics.intro_after`).
- A problem with a page comes back as a to-do on it.
- A problem with the shape becomes a change to the shape or to a check. Then the pilot runs again.

## 5. Pass the pilot

Who: a person, on the topic's screen.

No command passes a pilot. Until it is passed, a run outside the three pilot states is refused.

## 6. Run the rest

Who: a session.

Ten pages at a time, as two runs of five in one workflow. A page where nothing fails and only a read is left is taken with `-read`.

```
bin/prod triage loop start <topic> -session <name>
bin/prod triage loop start <topic> -session <name> -read
bin/prod triage loop <topic>
```

## 7. Sweep by hand

Who: a session, then a person.

The checks match words. A person reads meaning.

- Read every statement that promises the renter money, tells the renter to leave, or names a risky step, against the warnings on its page. Widen the rule with each sentence it missed.
- List what each fix took out. A fix that adds an answer to a full page merges or cuts to fit.
- List each new statement that rests on a court ruling, with the limits the research agent reported.

A person looks at both lists.

## 8. Clear the dashboard

Who: a person and the editor.

A held page says what it needs: read a law, add a source, decide, or confirm quotes.

## 9. Publish

Who: a person.

One step for every ready page, from the topic's screen.

## 10. The four code states

Who: a session, later.

Arkansas, Georgia, Mississippi and Tennessee run as their own batch with `-code-states`, after the ordinary states. Their code is read only by a person.

## 11. Check the site copy

Who: a session, then a person.

If the topic changed how guides work, the Editorial page says so. Its words are agreed before they change.
