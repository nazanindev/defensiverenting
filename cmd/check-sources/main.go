// Command check-sources re-fetches every cited primary source and flags any
// whose content changed since it was last reviewed, for the author to reconcile
// in the authoring dashboard. Run on a cadence (cron) or on demand.
//
// DB: DATABASE_URL (or -db). No API key needed — this is a plain fetch + quote match.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/nazanindev/defensiverenting/internal/codewatch"
	"github.com/nazanindev/defensiverenting/internal/drafting"
	"github.com/nazanindev/defensiverenting/internal/sourcecheck"
	"github.com/nazanindev/defensiverenting/internal/store"
)

func main() {
	log.SetFlags(0)
	dsn := flag.String("db", os.Getenv("DATABASE_URL"), "Postgres DSN")
	adviceOnly := flag.Bool("advice-only", false, "confirm only the quotes behind registry advice (ADR-016)")
	flag.Parse()
	if *dsn == "" {
		log.Fatal("check-sources: DATABASE_URL (or -db) is required")
	}

	ctx := context.Background()
	pg, err := store.New(ctx, *dsn)
	if err != nil {
		log.Fatalf("check-sources: connect db: %v", err)
	}
	defer pg.Close()

	logf := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}
	if *adviceOnly {
		var res sourcecheck.Result
		if err := sourcecheck.RunAdvice(ctx, pg, drafting.FetchExtract, logf, &res); err != nil {
			log.Fatalf("check-sources: %v", err)
		}
		fmt.Printf("advice: %d quote(s) confirmed, %d missing from their source\n", res.AdviceConfirmed, res.AdviceDrifted)
		return
	}
	res, err := sourcecheck.Run(ctx, pg, drafting.FetchExtract, logf)
	if err != nil {
		log.Fatalf("check-sources: %v", err)
	}
	fmt.Printf("checked %d sources — %d with a cited quote missing (%d proposal(s) filed for review), %d failed to fetch\n", res.Sources, res.Drifted, res.Proposed, res.Failed)
	if res.Errored > 0 {
		fmt.Printf("%d source(s) hit an error while being checked and were skipped; see the log lines marked ✗\n", res.Errored)
	}
	if res.Unreadable > 0 {
		fmt.Printf("%d source(s) answered with text too thin to examine (a script shell or bot-check page) — nothing about their quotes was concluded\n", res.Unreadable)
	}
	if res.Incomparable > 0 {
		fmt.Printf("%d citation(s) not found, but confirmed under a better extractor than this machine has — not filed as drift; run the check where pdftotext is installed\n", res.Incomparable)
	}
	if res.AdviceConfirmed+res.AdviceDrifted > 0 {
		fmt.Printf("advice: %d quote(s) confirmed, %d missing from their source\n", res.AdviceConfirmed, res.AdviceDrifted)
	}
	if res.ValuesConfirmed+res.ValuesDrifted > 0 {
		fmt.Printf("rule values: %d quote(s) confirmed, %d missing from their source\n", res.ValuesConfirmed, res.ValuesDrifted)
	}
	// The states whose code only a person can read (ADR-038): no page of
	// their code is fetched. Their legislatures' new acts are read instead,
	// and an act that names a cited section sends its quotes back to a
	// person.
	acts, err := codewatch.Run(ctx, pg, codewatch.Web{Raw: drafting.FetchRaw, Text: drafting.TextOf}, time.Now(), logf)
	if err != nil {
		log.Fatalf("check-sources: new acts: %v", err)
	}
	if acts.States > 0 {
		fmt.Printf("new acts: %d state(s) watched, %d new act(s) name a cited code section, %d state(s) could not be read\n", acts.States, acts.New, acts.Failed)
	}
	if res.Skipped > 0 {
		// Reported on its own line, and last, because it is the number that
		// silently made previous runs look clean: these citations were never
		// examined at all. Backfilling their quotes is what brings them in.
		fmt.Printf("NOT CHECKED: %d citation(s) have no verbatim quote — nothing about them was verified\n", res.Skipped)
	}
}
