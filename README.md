**RenterLaw** is a nationwide, free database of tenant law in plain language. It covers all 50 states, Washington, DC, and federal law, with city pages for 10 cities. Every sentence a renter reads is backed by a verbatim quote from the statute, regulation, or agency text it rests on, and every page is published by a person.

https://renterlaw.org

Repo and internal codename: Defensive Renting.

## What it is

Tenant law is public and nearly unreadable in a crisis. It is spread across 50 state codes, city ordinances, and agency PDFs written for lawyers.

RenterLaw is a structured database of that law, rendered as a website:

- **Guides.** About 435 published pages, one per place and situation: eviction, repairs, deposits, rent increases, landlord entry, can't pay rent, locked out, breaking a lease, and more. Each guide is a short sequence of statements. Each statement ends with its source line; open it and you are reading the law, not a summary of it.
- **Statements, not articles.** The unit of content is a single cited claim with a stable key. Statements are tagged with the question they answer, and the numbers a law sets (days, dollars) are stored as rule values, one per place and question.
- **Places that inherit.** Jurisdictions nest. A city page inherits its state's rules and the federal ones, so Boston shows Massachusetts law without repeating it.
- **Who can help.** Directory pages list legal aid offices, tenant unions, and agencies for each place, cited to their own sites.

## Language rigor

The reader may be under stress, reading on a phone, and in a second language. The writing rules are enforced in code (`internal/voice`), not left to prompts. A statement that breaks one blocks its page from being published:

- At most 120 words, and a Dale-Chall readability score under 6.5 (about grade 7).
- Every word outside an everyday-English word list is rejected, unless it is an official term a renter will meet (a judgment, a notice to quit) followed at once by a plain explanation in parentheses. The explanation travels with the statement, because statements also appear alone on concept pages.
- Short sentences, numbers as digits, no em dashes, no idioms that break in translation.
- Any percentage or multiplied amount carries a worked dollar example.
- An edit that makes a statement harder to read is refused, even if it makes it shorter.
- A statement that tells a renter they can end the lease or hold back rent must say the risk in the same statement.

The full style guide is in `.claude/skills/editorial-voice`.

## How a claim gets published

One rule: a claim reaches the public only if every citation carries a quote that is a verbatim substring of text the system itself fetched, a reader agent passed the statement on its stored quote, and a person published the page.

Pages are made and fixed by the page loop (ADR-037). Each topic has a shape (ADR-036): the questions a page must answer, its sections, and caps on its size. Computed checks judge every page against its shape each time it is read. Nothing is filed as a work item, so a change to the shape reopens only the pages it breaks.

```mermaid
flowchart LR
    C[Checks fail] --> F[Fixer: one change]
    F --> G{Page better,\nnothing worse?}
    G -- yes --> K[Kept]
    G -- no --> X[Discarded]
    X --> F
    K --> C
    F -- needs a source --> R[Research agent]
    R --> G
    R -- no change passed --> S[Stuck: a person]
    K -- nothing fails --> RD[Reader stamps statements]
    RD --> SR[Section reader]
    SR --> Ready[Ready]
    Ready --> P[Person publishes]
    P --> L[Public page]
    L --> V[Weekly re-check]
    V -- law changed --> C
```

The loop works one draft at a time, and never a live page. An agent makes one change at a time: reword a statement, fix a quote, cut, merge, reorder, add a statement, or attach a tip. The command reruns the checks. It keeps the change only if the check it names got better and no other check got worse. Otherwise it discards the change and says why. A statement that passes is locked.

The rules of a run live in the commands, not in prompts (`internal/store/looprules.go`). Each agent holds a token for one job on one page, and the command reads the job from the token:

- **Fixer** (Sonnet). Words, quotes, labels, cuts, merges, order, tips. It may not bring in a new source.
- **Research agent.** Finds new law and adds statements. Only it can record a page as stuck, with a reason a person can act on.
- **Reader.** Stamps each statement once nothing on the page fails, and only when the stored quote backs the sentence. The reader is never the writer.
- **Section reader.** Reads each section as a renter would and asks whether it answers the question in its heading. A change to a section voids its verdict.

Some of the rules the commands hold:

- Every new quote is fetched live by the command. No quote goes in on an agent's word.
- A statement leaves a page only to meet a size cap, one at a time. A failing statement is fixed, never removed to clear its check.
- "No law found" takes two separate searches. The second agent is told only the place and the question.
- A warning or tip is attached from the registry, never written into a statement's words.
- A rule from a court ruling says a court said it. A ruling on a business lease never goes on a renter's page.
- Two discarded tries at a page move, and the agent stops.
- Each topic starts with a pilot (California, Wyoming, Ohio). A person reads the pilot pages and passes the pilot before the loop may take any other state. One run holds five pages at most, and one page per state.

A page is done, ready, being fixed, stuck, held, or to confirm. "To confirm" is for the four states whose code no command can read (Arkansas, Georgia, Mississippi, Tennessee). There a person reads the code section and confirms the quote (ADR-038).

Agent judgement runs in a local Claude Code session and its subagents (`.claude/workflows/page-loop.js`). No command calls an API. How to run it is in `.claude/skills/page-loop`.

Publishing is a person's click. It runs the gate inside the transaction: every statement cited, every quote confirmed, every statement stamped, every section passed, no open to-do. Drafts save freely; the gate only refuses publishing.

After publishing, a checker re-fetches every cited source and confirms each quote still appears. Every fetch carries a receipt: which tier and extractor produced the text, and its hash. The checker runs every Monday (`.github/workflows/check-sources.yml`). A quote that is gone from a readable, comparable fetch marks the page "law changed", and the next run drafts a revision. Live pages are changed only by a person's publish.

## The authoring service

The authoring service is where a person reviews pages and publishes them. It reads the database; the loop runs in a local session.

The dashboard is a table of topics, with a count for each page state. Law changed, stuck and ready stand out. The topic screen lists every place, with the pages that need a person first, and one Publish button for every ready page.

The page screen shows the statements in order, with their tips and notes. Where a live version exists, the draft sits beside it, and each claim that changed is marked: new, source changed, or removed. A person can leave a to-do, which holds the page and goes to the next run, or a note, which never blocks. A stuck page can be edited, sent back for a retry, or held.

## Stack

- **Go**, one binary per service, about 12 MB images, cold starts around 1.5 s on Fly.io
- **PostgreSQL**, full-text search with `tsvector`, no external search service
- **Server-rendered HTML**, vanilla JS only where the authoring form needs it
- **Fly.io**, two apps: the public site (`fly.toml`) and the authoring service (`fly.authoring.toml`), deployed by GitHub Actions on push
- **Claude Code** runs the page loop locally over the `triage` commands; the drafting tools are also exposed as an MCP server (`cmd/mcp`)
- **Cloudflare Worker** for reader reports and contact (`cloudflare/forms`): Turnstile, D1, Email Routing. Unverified reader text never enters the content database

## Data model

Seven tables carry the rule. A citation is a quote, not a link. A statement has a key that survives every save, so a proposal or a stamp can name it. A playbook has one live row and at most one draft per slot. Jurisdictions nest, so a city inherits its state and country.

```mermaid
erDiagram
    jurisdictions {
        bigint id PK
        bigint parent_id FK "city inherits state inherits country"
        text kind "country|state|city"
        text slug
    }
    topics {
        bigint id PK
        text slug UK
    }
    playbooks {
        bigint id PK
        bigint jurisdiction_id FK
        bigint topic_id FK
        text language
        text status "draft|published|superseded"
        text updated_by
    }
    statements {
        bigint id PK
        uuid key "survives saves"
        bigint jurisdiction_id FK
        bigint concept_id FK "closed registry"
        text body_md
    }
    citations {
        bigint statement_id FK
        bigint source_id FK
        text quote "verbatim substring of the source"
        text locator
        timestamptz checked_at
        text checked_by
    }
    sources {
        bigint id PK
        text url UK
        text kind "statute|regulation|gov_guidance|..."
        text content_hash
        timestamptz last_checked_at
    }
    statement_proposals {
        bigint id PK
        uuid statement_key "names the claim"
        text reason "source-drift|agent-pass|source-quality"
        jsonb proposed
        jsonb evidence
        text status "pending|approved|rejected|snoozed"
        text decided_by
    }

    jurisdictions ||--o{ jurisdictions : "parent"
    jurisdictions ||--o{ playbooks : "scopes"
    topics ||--o{ playbooks : ""
    playbooks ||--o{ statements : "orders (playbook_statements)"
    statements ||--|{ citations : "at least one"
    sources ||--o{ citations : ""
    statements ||--o{ statement_proposals : "by key"
```

Known gaps:

- Fetched text is not persisted. The receipt records its hash and the passage around each quote, not the whole page.
- Two maintenance commands, promote and ingest, write through the same save path but skip the publish gate. A page they publish is stamped whole by the person running them.

---

_Not legal advice. If you are facing eviction or a housing dispute, contact a lawyer or your local legal aid organization._
