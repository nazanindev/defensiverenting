package drafting

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// No command fetches a state code that only a person may read (ADR-038).
func TestPersonReadSourceIsNeverFetched(t *testing.T) {
	u := store.PersonReadCode("tennessee")
	if _, err := FetchExtract(u); !errors.Is(err, ErrPersonRead) {
		t.Fatalf("err = %v; the code page is not fetched", err)
	}
	v := PrefetchedQuoteCheck([]string{u}, 2)(context.Background(), 1, u, "any words")
	if v.Verified || v.Overridable || !v.PersonRead {
		t.Fatalf("verdict = %+v; the quote waits for a person, and nobody's word stands in", v)
	}
	if !store.PersonReadSource("https://advance.lexis.com/container?config=x") {
		t.Error("another LexisNexis address would be fetched")
	}
}

// A host that refuses our name and Go's default with 403 gets one try under
// a browser's name.
func TestFetchDirect_browserNameAfterTwoRefusals(t *testing.T) {
	var agents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents = append(agents, r.UserAgent())
		if !strings.HasPrefix(r.UserAgent(), "Mozilla/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("<html><body><p>" + strings.Repeat("The act as passed says this. ", 40) + "</p></body></html>"))
	}))
	defer srv.Close()
	tb := &Toolbelt{extract: htmlStripper{}}
	rc, err := tb.fetchDirect(srv.URL, TierDirect)
	if err != nil || !strings.Contains(rc.Text, "The act as passed") {
		t.Fatalf("err=%v text=%q", err, rc.Text)
	}
	if len(agents) != 3 {
		t.Errorf("tries = %q; our name, the default, then a browser's", agents)
	}
}
