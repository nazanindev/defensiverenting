package sitecopy

import (
	"html/template"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	termHeading = regexp.MustCompile(`<h2>(.*?)</h2>`)
	termEntry   = regexp.MustCompile(`(?s)<p><strong>(.*?)</strong>(.*?)</p>`)
	termRun     = regexp.MustCompile(`(?s)(?:<div class="term">.*?</div>\s*)+`)
	termGloss   = regexp.MustCompile(`(?s)^\(([^()]*)\)\.?\s*(.*)$`)
	notSlug     = regexp.MustCompile(`[^a-z0-9]+`)
)

// RenderTerms converts the legal terms page. It is written like any other page,
// one paragraph a word with the word in bold first, and shown as a word list:
// the word on its own line, its meaning under it, and a link to each section at
// the top. A meaning that opens in parentheses, as the voice rules ask for an
// official term, reads as a sentence once it has a line of its own.
func RenderTerms(body string) (template.HTML, error) {
	raw, err := Render(body)
	if err != nil {
		return "", err
	}
	out := termEntry.ReplaceAllStringFunc(string(raw), func(s string) string {
		m := termEntry.FindStringSubmatch(s)
		word := strings.TrimRight(strings.TrimSpace(m[1]), ".:")
		meaning := strings.TrimSpace(m[2])
		if g := termGloss.FindStringSubmatch(meaning); g != nil {
			meaning = strings.TrimSpace(upperFirst(g[1]) + ". " + g[2])
		}
		return `<div class="term"><dt>` + word + `</dt><dd>` + meaning + `</dd></div>`
	})
	out = termRun.ReplaceAllStringFunc(out, func(s string) string {
		return `<dl class="term-list">` + strings.TrimSpace(s) + "</dl>\n"
	})

	var nav strings.Builder
	out = termHeading.ReplaceAllStringFunc(out, func(s string) string {
		name := termHeading.FindStringSubmatch(s)[1]
		id := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(htmlTag.ReplaceAllString(name, "")), "-"), "-")
		nav.WriteString(`<li><a href="#` + id + `">` + name + `</a></li>`)
		return `<h2 id="` + id + `">` + name + `</h2>`
	})
	if i := strings.Index(out, "<h2 "); i >= 0 {
		out = out[:i] + `<nav class="term-nav" aria-label="Sections"><ul>` + nav.String() + "</ul></nav>\n" + out[i:]
	}
	//nolint:gosec // Render escapes raw HTML; this only rearranges its output.
	return template.HTML(`<div class="terms">` + out + `</div>`), nil
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}
