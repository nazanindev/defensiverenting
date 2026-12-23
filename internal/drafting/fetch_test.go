package drafting

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func longPage(marker string) string {
	return "<html><body><p>" + marker + " " + strings.Repeat("statute text ", 300) + "</p></body></html>"
}

func TestHTTPFetch_directSuccess(t *testing.T) {
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(longPage("DIRECT")))
	}))
	defer direct.Close()

	tb := &Toolbelt{extract: htmlStripper{}, archiveBase: "http://127.0.0.1:1/"} // archive unreachable on purpose
	got, err := tb.httpFetch(direct.URL)
	if err != nil {
		t.Fatalf("httpFetch: %v", err)
	}
	if !strings.Contains(got.Text, "DIRECT") || got.Via() != "" {
		t.Errorf("got Via=%q text=%.40q, want direct text and empty Via", got.Via(), got.Text)
	}
}

func TestHTTPFetch_retriesDefaultUserAgentOn403(t *testing.T) {
	// A host that refuses our named user agent but serves Go's default one
	// (mass.gov's regulation PDFs) is read on the direct tier.
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() == userAgent {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(longPage("RETRIED")))
	}))
	defer direct.Close()

	tb := &Toolbelt{extract: htmlStripper{}, archiveBase: "http://127.0.0.1:1/"} // archive unreachable on purpose
	got, err := tb.httpFetch(direct.URL)
	if err != nil {
		t.Fatalf("httpFetch: %v", err)
	}
	if !strings.Contains(got.Text, "RETRIED") || got.Via() != "" {
		t.Errorf("got Via=%q text=%.40q, want the retried direct text and empty Via", got.Via(), got.Text)
	}
}

func TestHTTPFetch_archiveFallbackOnBlock(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"403 block": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "Access Denied", http.StatusForbidden)
		},
		"js shell": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<html><body><div id="app"></div><script>boot()</script></body></html>`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			direct := httptest.NewServer(handler)
			defer direct.Close()
			archive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.String(), "/snap/") {
					t.Errorf("archive fallback did not use archiveBase prefix: %s", r.URL)
				}
				_, _ = w.Write([]byte(longPage("ARCHIVED")))
			}))
			defer archive.Close()

			tb := &Toolbelt{extract: htmlStripper{}, archiveBase: archive.URL + "/snap/"}
			got, err := tb.httpFetch(direct.URL)
			if err != nil {
				t.Fatalf("httpFetch: %v", err)
			}
			if !strings.Contains(got.Text, "ARCHIVED") {
				t.Errorf("text = %.60q, want archived content", got.Text)
			}
			if got.Via() != "web.archive.org snapshot" {
				t.Errorf("Via = %q, want snapshot marker", got.Via())
			}
		})
	}
}

func TestHTTPFetch_renderFallbackOnThinPage(t *testing.T) {
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body><div id="app"></div><script>boot()</script></body></html>`))
	}))
	defer direct.Close()

	tb := &Toolbelt{
		extract:     htmlStripper{},
		archiveBase: "http://127.0.0.1:1/", // unreachable: the render tier should satisfy this before archive is tried
		render: func(url string) (string, error) {
			return "RENDERED " + strings.Repeat("statute text ", 300), nil
		},
	}
	got, err := tb.httpFetch(direct.URL)
	if err != nil {
		t.Fatalf("httpFetch: %v", err)
	}
	if !strings.Contains(got.Text, "RENDERED") || got.Via() != "headless render" {
		t.Errorf("got Via=%q text=%.40q, want headless-render text and Via=%q", got.Via(), got.Text, "headless render")
	}
}

func TestHTTPFetch_renderFailureFallsThroughToArchive(t *testing.T) {
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body><div id="app"></div><script>boot()</script></body></html>`))
	}))
	defer direct.Close()
	archive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(longPage("ARCHIVED")))
	}))
	defer archive.Close()

	tb := &Toolbelt{
		extract:     htmlStripper{},
		archiveBase: archive.URL + "/snap/",
		render: func(url string) (string, error) {
			return "", errors.New("no local chrome found")
		},
	}
	got, err := tb.httpFetch(direct.URL)
	if err != nil {
		t.Fatalf("httpFetch: %v", err)
	}
	if !strings.Contains(got.Text, "ARCHIVED") || got.Via() != "web.archive.org snapshot" {
		t.Errorf("got Via=%q text=%.40q, want archive text when render fails", got.Via(), got.Text)
	}
}

func TestHTTPFetch_renderNotConsultedWhenDirectSucceeds(t *testing.T) {
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(longPage("DIRECT")))
	}))
	defer direct.Close()

	tb := &Toolbelt{
		extract:     htmlStripper{},
		archiveBase: "http://127.0.0.1:1/",
		render: func(url string) (string, error) {
			t.Fatal("render should not be called when the direct fetch already succeeded")
			return "", nil
		},
	}
	if _, err := tb.httpFetch(direct.URL); err != nil {
		t.Fatalf("httpFetch: %v", err)
	}
}

func TestHTTPFetch_errorWhenBothFail(t *testing.T) {
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer direct.Close()

	tb := &Toolbelt{extract: htmlStripper{}, archiveBase: "http://127.0.0.1:1/"}
	if _, err := tb.httpFetch(direct.URL); err == nil {
		t.Fatal("httpFetch = nil error, want failure when direct is blocked and archive is down")
	}
}

func TestFetchNoArchive_renderFallbackOn403(t *testing.T) {
	// The class of bug this guards against: a reviewer pastes a quote from a
	// source behind Cloudflare-style bot detection. The direct fetch that backs
	// the quote verifier and checkSources must not give up at the 403 when a
	// render would clear it, the way httpFetch already does for fetch_source.
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Access Denied", http.StatusForbidden)
	}))
	defer direct.Close()

	tb := &Toolbelt{
		extract: htmlStripper{},
		render: func(url string) (string, error) {
			return "RENDERED " + strings.Repeat("statute text ", 300), nil
		},
	}
	got, err := tb.fetchNoArchive(direct.URL)
	if err != nil {
		t.Fatalf("fetchNoArchive: %v", err)
	}
	if !strings.Contains(got.Text, "RENDERED") || got.Tier != TierRender || !got.Readable() {
		t.Errorf("receipt = tier %q readable %v text %.40q, want readable rendered content", got.Tier, got.Readable(), got.Text)
	}
}

func TestFetchNoArchive_neverFallsBackToArchive(t *testing.T) {
	// FetchExtract backs drift detection and quote verification, both of which
	// need the live page; a Toolbelt with no archiveBase set proves this path
	// never reaches for one even when direct and render both fail.
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Access Denied", http.StatusForbidden)
	}))
	defer direct.Close()

	tb := &Toolbelt{
		extract: htmlStripper{},
		render: func(url string) (string, error) {
			return "", errors.New("no local chrome found")
		},
	}
	if _, err := tb.fetchNoArchive(direct.URL); err == nil {
		t.Fatal("fetchNoArchive = nil error, want the original 403 when render also fails")
	}
}

func TestIsPDF(t *testing.T) {
	if !isPDF("application/pdf", nil) || !isPDF("", []byte("%PDF-1.7 rest")) {
		t.Error("isPDF should detect content-type and magic bytes")
	}
	if isPDF("text/html", []byte("<html>")) {
		t.Error("isPDF false positive on html")
	}
}

func TestStripAllWS_fusedPDFQuoteMatch(t *testing.T) {
	cached := "THELANDLORDANDTENANTACTOF1951 Relatingtotherights,obligationsandliabilities"
	quote := "THE LANDLORD AND TENANT ACT OF 1951"
	if !strings.Contains(stripAllWS(cached), stripAllWS(quote)) {
		t.Error("spaced quote should match fused PDF text with whitespace stripped")
	}
	if strings.Contains(stripAllWS(cached), stripAllWS("THE TENANT LANDLORD ACT")) {
		t.Error("reordered words must not match")
	}
}

func TestFetchNoArchive_thinPageComesBackAsUnreadableReceipt(t *testing.T) {
	// The class of bug this guards against: a bot-check interstitial or a
	// script-only shell answers 200 with a few hundred characters. The
	// checker used to compare every cited quote against that shell and file
	// each one as drift. The text still comes back — a quote found in it is
	// found — but the receipt says a quote missing from it means nothing.
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body><p>Checking your browser before accessing the site.</p></body></html>`))
	}))
	defer direct.Close()

	tb := &Toolbelt{
		extract: htmlStripper{},
		render: func(url string) (string, error) {
			return "", errors.New("no local chrome found")
		},
	}
	got, err := tb.fetchNoArchive(direct.URL)
	if err != nil {
		t.Fatalf("fetchNoArchive: %v", err)
	}
	if !got.Thin || got.Readable() || got.Tier != TierDirect || got.Extractor != ExtractorHTML {
		t.Errorf("receipt = %+v, want a thin, unreadable direct/html receipt", got)
	}
	if !strings.Contains(got.Describe(), "thin") {
		t.Errorf("Describe() = %q, want it to say the page was thin", got.Describe())
	}
}

func TestDecodeHTMLWindows1252(t *testing.T) {
	// NRS 118A as leg.state.nv.us serves it: “ and ” as 0x93 and 0x94.
	body := []byte("the landlord\x92s \x93security\x94 deposit")
	if got, want := decodeHTML(body), "the landlord’s “security” deposit"; got != want {
		t.Errorf("decodeHTML = %q, want %q", got, want)
	}
	if got := decodeHTML([]byte("already “utf-8”")); got != "already “utf-8”" {
		t.Errorf("valid UTF-8 changed: %q", got)
	}
}

// A quote that runs across a PDF page break has the page's running footer
// in the middle of it. The matcher skips a footer that repeats down the
// document, and nothing else.
func TestQuoteAppearsIn_skipsARepeatingPageFooter(t *testing.T) {
	doc := "A. First section text.\n" +
		"Oklahoma Statutes - Title 41. Landlord and Tenant        Page 21\n\f" +
		"B. Second section text.\n" +
		"Oklahoma Statutes - Title 41. Landlord and Tenant        Page 22\n\f" +
		"D. Unless the tenant has abandoned or surrendered the premises, a landlord has no\n" +
		"Oklahoma Statutes - Title 41. Landlord and Tenant        Page 23\n\f" +
		"other right of access during a tenancy except as is provided in this act.\n"
	quote := "a landlord has no other right of access during a tenancy except as is provided in this act."
	if !QuoteAppearsIn(doc, quote) {
		t.Error("a quote across a page break with a repeating footer should match")
	}
	// Words that are not in the document still do not match.
	if QuoteAppearsIn(doc, "a landlord has every other right of access during a tenancy") {
		t.Error("a quote with other words must not match")
	}
	// A line that ends in a page number once is part of the text, not a footer.
	once := "The rule is on\nsee the summary on Page 3\nand it applies to all renters."
	if QuoteAppearsIn(once, "The rule is on and it applies to all renters.") {
		t.Error("a single line ending in a page number is not page furniture and must not be skipped")
	}
}
