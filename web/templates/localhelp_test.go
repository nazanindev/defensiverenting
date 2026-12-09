package templates_test

import (
	"html/template"
	"strings"
	"testing"

	"github.com/nazanindev/defensiverenting/internal/content"
	tmpl "github.com/nazanindev/defensiverenting/web/templates"
)

// A note's link to Local Help goes to the place's own page, and shows as
// plain words where the place has none.
func TestLinkLocalHelp(t *testing.T) {
	body := content.RenderMarkdown("Ask [a local tenant rights group or a lawyer](" + tmpl.LocalHelpHref + ") about your situation.")
	if !strings.Contains(string(body), `href="`+tmpl.LocalHelpHref+`"`) {
		t.Fatalf("rendered note = %q; the placeholder link is not there to rewrite", body)
	}
	page := func(path string) tmpl.PlaybookPage {
		p := tmpl.PlaybookPage{
			LocalHelpPath: path,
			PageNotes:     []tmpl.AdviceLine{{BodyHTML: body}},
			Statements:    []tmpl.RenderedStatement{{Notes: []tmpl.AdviceLine{{BodyHTML: body}}}},
		}
		p.LinkLocalHelp()
		return p
	}
	with := page("/idaho/resource-directory")
	for _, got := range []template.HTML{with.PageNotes[0].BodyHTML, with.Statements[0].Notes[0].BodyHTML} {
		if !strings.Contains(string(got), `<a href="/idaho/resource-directory">a local tenant rights group or a lawyer</a>`) {
			t.Errorf("note = %q; the link goes to the place's Local Help page", got)
		}
	}
	without := page("")
	got := string(without.PageNotes[0].BodyHTML)
	if strings.Contains(got, "<a ") || !strings.Contains(got, "Ask a local tenant rights group or a lawyer about your situation.") {
		t.Errorf("note = %q; with no Local Help page the words stay and the link goes", got)
	}
}
