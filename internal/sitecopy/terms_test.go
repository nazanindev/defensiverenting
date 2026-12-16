package sitecopy

import (
	"strings"
	"testing"
)

func TestRenderTerms(t *testing.T) {
	h, err := RenderTerms("Some words.\n\n## Rent and fees\n\n**Arrears.** Rent you owe.\n\n**Utilities** (water, electric, gas). Your lease says who pays.\n\n## Notices\n\n**Notice.** A letter. <b>x</b>")
	if err != nil {
		t.Fatal(err)
	}
	got := string(h)
	for _, want := range []string{
		`<li><a href="#rent-and-fees">Rent and fees</a></li>`,
		`<h2 id="notices">Notices</h2>`,
		`<dl class="term-list"><div class="term"><dt>Arrears</dt><dd>Rent you owe.</dd></div>`,
		`<dt>Utilities</dt><dd>Water, electric, gas. Your lease says who pays.</dd>`,
		`<p>Some words.</p>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
	if n := strings.Count(got, "<dl "); n != 2 {
		t.Errorf("%d lists, want one for each section", n)
	}
	if strings.Contains(got, "<b>") {
		t.Error("raw HTML was not escaped")
	}
	// Every bold entry of the built-in page becomes a word in the list.
	p := Default("terms")
	full, err := RenderTerms(p.Body)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := strings.Count(string(full), "<dt>"), strings.Count(p.Body, "\n**"); a != b {
		t.Errorf("%d words shown, %d written", a, b)
	}
}
