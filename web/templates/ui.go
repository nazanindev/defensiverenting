package templates

import (
	"fmt"
	"time"

	"github.com/nazanindev/defensiverenting/internal/store"
)

// UI chrome strings for the language-routed pages (ADR-007 D2's content
// routes: guide (playbook), jurisdiction hub, topic hub, 404, and the shared footer).
// Statements are translated by the drafting pipeline; this table is for the
// furniture around them, so a Spanish page never wraps Spanish law in English
// chrome. The Spanish register is usted, matching the translated statements.
//
// Lookup rules: a missing language falls back to English; a missing key
// renders the key itself, which is deliberately ugly so it cannot ship
// unnoticed. English-only chrome (/, /search, the reference layer) keeps its
// strings inline in the templates; only strings a Spanish page renders live
// here.
var uiStrings = map[string]map[string]string{
	// Shared header and footer
	"search-placeholder": {"en": "Search by situation…", "es": "Busque su situación…"},
	"search":             {"en": "Search", "es": "Buscar"},
	"choose-location":    {"en": "Choose your location", "es": "Elija su lugar"},
	"your-location":      {"en": "Your location", "es": "Su lugar"},
	"you-rent-in":        {"en": "You rent in", "es": "Usted renta en"},
	"go":                 {"en": "Go", "es": "Ir"},
	"header-terms":       {"en": "Legal terms", "es": "Términos legales"},
	"footer-promise":     {"en": "Each answer links to where it comes from. We check those sources every week.", "es": "Cada respuesta enlaza a su origen. Revisamos esas fuentes cada semana."},
	"footer-guides":      {"en": "Guides", "es": "Guías"},
	"footer-about-us":    {"en": "About us", "es": "Quiénes somos"},
	"footer-disclaimer": {
		"en": "This site gives general information. It is not a substitute for a lawyer.",
		"es": "Este sitio ofrece información general. No reemplaza a un abogado.",
	},
	"not-legal-advice": {"en": "Not legal advice.", "es": "Esto no es asesoría legal."},
	"footer-locations": {"en": "All locations", "es": "Todos los lugares"},
	"footer-about":     {"en": "About", "es": "Acerca de"},
	"footer-support":   {"en": "Support this project", "es": "Apoye este proyecto"},
	"footer-editorial": {"en": "Editorial standards", "es": "Normas editoriales"},
	"footer-report":    {"en": "Report a problem", "es": "Reporte un problema"},
	"footer-contact":   {"en": "Contact us", "es": "Contacto"},
	"footer-privacy":   {"en": "Privacy", "es": "Privacidad"},
	"footer-owner":     {"en": "Made by 2 people, not a company.", "es": "Hecho por 2 personas, no por una empresa."},
	"home":             {"en": "Home", "es": "Inicio"},

	// Playbook page
	"nationwide":  {"en": "Nationwide", "es": "Todo el país"},
	"reviewed-by": {"en": "Published by", "es": "Publicado por"},
	"page-disclaimer-help": {
		"en": "Many places have a legal aid office with free lawyers.",
		"es": "Muchos lugares tienen una oficina de ayuda legal con abogados gratis.",
	},
	"legal-note-lead": {"en": "This is not legal advice.", "es": "Esto no es asesoría legal."},
	"tip":             {"en": "Tip", "es": "Consejo"},
	"legal-note-general": {
		"en": "We explain what the law says. We cannot tell you what to do in your situation. For that, talk to a lawyer.",
		"es": "Explicamos lo que dice la ley. No podemos decirle qué hacer en su situación. Para eso, hable con un abogado.",
	},
	"legal-note-help":    {"en": "Find free legal and rent help in %s", "es": "Busque ayuda legal y para la renta gratis en %s"},
	"legal-note-groups":  {"en": "Some of the groups below can help.", "es": "Algunos de los grupos de abajo pueden ayudar."},
	"org-kind-gov":       {"en": "Government office", "es": "Oficina del gobierno"},
	"org-kind-nonprofit": {"en": "Nonprofit group", "es": "Organización sin fines de lucro"},
	"call-number":        {"en": "Call %s", "es": "Llame al %s"},
	"or":                 {"en": "or", "es": "o"},
	"visit-website":      {"en": "Visit website", "es": "Visite el sitio web"},
	"see-instead":        {"en": "See %s instead", "es": "Vea %s"},
	"source":             {"en": "Source", "es": "Fuente"},
	"sources":            {"en": "Sources", "es": "Fuentes"},
	// What kind of document a source is, in plain words after the citation
	// (ADR-032 D2). Words, not color or glyph, say what backs a statement.
	"kind-statute":      {"en": "Law", "es": "Ley"},
	"kind-regulation":   {"en": "An agency rule", "es": "Una regla de agencia"},
	"kind-gov":          {"en": "A government guide", "es": "Una guía del gobierno"},
	"kind-nonprofit":    {"en": "A nonprofit group", "es": "Un grupo sin fines de lucro"},
	"kind-court":        {"en": "A court decision", "es": "Una decisión judicial"},
	"kind-other":        {"en": "A source", "es": "Una fuente"},
	"editorial-rules":   {"en": "Our editorial rules", "es": "Nuestras reglas editoriales"},
	"from":              {"en": "From", "es": "De"},
	"sources-checked":   {"en": "Sources checked", "es": "Fuentes verificadas el"},
	"person-read":       {"en": "A person read this section on %s. This state's code cannot be checked automatically.", "es": "Una persona leyó esta sección el %s. El código de este estado no se puede verificar automáticamente."},
	"rule-depends":      {"en": "This rule depends on where you live.", "es": "Esta regla depende de dónde vive."},
	"rule-everywhere":   {"en": "See the rule in every place we cover.", "es": "Vea la regla en cada lugar que cubrimos."},
	"full-guides":       {"en": "We have full guides on this.", "es": "Tenemos guías completas sobre esto."},
	"see-guides":        {"en": "See our %s guides.", "es": "Vea nuestras guías de %s."},
	"no-statements":     {"en": "This guide has no statements yet.", "es": "Esta guía aún no tiene contenido."},
	"report-question":   {"en": "Is something on this page wrong or out of date?", "es": "¿Algo en esta página está mal o desactualizado?"},
	"report-tell-us":    {"en": "Tell us", "es": "Avísenos"},
	"helpful-question":  {"en": "Did this page help?", "es": "¿Le ayudó esta página?"},
	"helpful-yes":       {"en": "Yes", "es": "Sí"},
	"helpful-no":        {"en": "No", "es": "No"},
	"helpful-thanks":    {"en": "Thank you for telling us.", "es": "Gracias por decirnos."},
	"more-nationwide":   {"en": "More nationwide tenant rights guides", "es": "Más guías nacionales de derechos del inquilino"},
	"more-rights-in":    {"en": "More tenant rights in %s", "es": "Más derechos del inquilino en %s"},
	"where-do-you-rent": {"en": "Where do you rent?", "es": "¿Dónde renta usted?"},
	"law-is-local": {
		"en": "Most tenant law is set by your state and city. Pick your place for the exact rules and deadlines. The guide below covers what applies everywhere.",
		"es": "La mayoría de las leyes de inquilinos las fija su estado y su ciudad. Elija su lugar para ver las reglas y los plazos exactos. La guía de abajo cubre lo que aplica en todo el país.",
	},
	"all-cities-topic":      {"en": "All cities for this topic →", "es": "Todas las ciudades para este tema →"},
	"guide-for":             {"en": "For %s.", "es": "Para %s."},
	"change-place":          {"en": "Change", "es": "Cambiar"},
	"sources-checked-lower": {"en": "sources checked", "es": "fuentes verificadas el"},

	// Jurisdiction hub
	"whats-your-situation": {"en": "What’s your situation?", "es": "¿Cuál es su situación?"},
	"hub-lede": {
		"en": "Search your situation, or pick a topic below. Each answer links to where it comes from.",
		"es": "Busque su situación o elija un tema abajo. Cada afirmación enlaza a la ley de donde viene.",
	},
	"hub-search-placeholder": {"en": "e.g. heat stopped working…", "es": "por ejemplo: la calefacción no funciona…"},
	"nationwide-guides":      {"en": "Nationwide guides", "es": "Guías nacionales"},
	"statewide-rules":        {"en": "For all of %s", "es": "Para todo %s"},
	"place-law":              {"en": "%s law", "es": "Ley de %s"},
	"pick-a-topic":           {"en": "Or pick a topic", "es": "Elija un tema"},
	"cities-in":              {"en": "Cities in %s", "es": "Ciudades en %s"},
	"ordinances-stack": {
		"en": "City rules add to %s law. If we cover your city, start there.",
		"es": "Las reglas de la ciudad se suman a la ley de %s. Si cubrimos su ciudad, empiece por ahí.",
	},
	"no-playbooks-yet":  {"en": "No guides for %s yet.", "es": "Aún no hay guías para %s."},
	"see-all-locations": {"en": "See all locations →", "es": "Vea todos los lugares →"},

	// Topic hub
	"topic-hub-lede": {
		"en": "The rules on this topic depend on your state and city. Pick your place for the guide that applies to you.",
		"es": "Las reglas de este tema dependen de su estado y su ciudad. Elija su lugar para ver la guía que le aplica.",
	},
	"choose-your-city": {"en": "Choose your city", "es": "Elija su ciudad"},
	"covered-count":    {"en": "(%d covered)", "es": "(%d cubiertas)"},
	"other-group":      {"en": "Other", "es": "Otros"},
	"dont-see-city": {
		"en": "Don’t see your city? We add new places one at a time. Your state’s guide still applies to you.",
		"es": "¿No ve su ciudad? Agregamos lugares nuevos uno por uno. La guía de su estado igual le aplica.",
	},
	"statewide-guides": {"en": "Statewide guides", "es": "Guías estatales"},
	"national-guide":   {"en": "Nationwide guide", "es": "Guía nacional"},
	"national-applies": {
		"en": "This guide explains the rules that apply in every state. Your state and city can add more protections on top.",
		"es": "Esta guía explica las reglas que aplican en todos los estados. Su estado y su ciudad pueden sumar más protecciones.",
	},

	// 404
	"nf-no-guide-for":    {"en": "No %s guide for %s yet", "es": "Aún no hay guía de %s para %s"},
	"nf-other-guides":    {"en": "We have other guides for %s, but not this one yet.", "es": "Tenemos otras guías para %s, pero esta todavía no."},
	"nf-no-topic-guides": {"en": "No %s guides yet", "es": "Aún no hay guías de %s"},
	"nf-none-published":  {"en": "No guides are published for this topic yet.", "es": "Aún no hay guías publicadas para este tema."},
	"nf-uncovered":       {"en": "We don’t cover this place yet", "es": "Aún no cubrimos este lugar"},
	"nf-one-at-a-time":   {"en": "RenterLaw adds new places one at a time.", "es": "RenterLaw agrega lugares nuevos uno por uno."},
	"nf-not-found":       {"en": "We can’t find that page", "es": "No encontramos esa página"},
	"nf-moved":           {"en": "The link may be wrong, or the page may have moved.", "es": "El enlace puede estar mal, o la página pudo haber cambiado de lugar."},
	"nf-nearest-covers":  {"en": "The %s guide covers this", "es": "La guía de %s cubre esto"},
	"nf-nearest-applies": {"en": "%s law applies in %s. Start there until we write the %s guide.", "es": "La ley de %s aplica en %s. Empiece ahí mientras escribimos la guía de %s."},
	"nf-topic-in":        {"en": "%s in %s", "es": "%s en %s"},
	"nf-where-instead":   {"en": "Where to go instead", "es": "A dónde ir mientras tanto"},
	"nf-everything-for":  {"en": "Everything we have for %s", "es": "Todo lo que tenemos para %s"},
	"nf-all-places":      {"en": "All the places we cover", "es": "Todos los lugares que cubrimos"},
	"nf-search-home":     {"en": "Search from the homepage", "es": "Busque desde la página principal"},
	"nf-why-missing":     {"en": "Why some pages are missing", "es": "Por qué faltan algunas páginas"},
	"nf-why-body": {
		"en": "We check every answer against where it comes from. A person puts every guide online. That is why coverage grows one place and one topic at a time. If we do not cover your city yet, your state’s guide and the nationwide guides still apply to you.",
		"es": "Verificamos cada respuesta contra su origen. Una persona publica cada guía. Por eso la cobertura crece lugar por lugar y tema por tema. Si aún no cubrimos su ciudad, la guía de su estado y las guías nacionales igual aplican para usted.",
	},
	"nf-ask-cover": {"en": "Ask us to cover your city →", "es": "Pídanos cubrir su ciudad →"},
}

var esMonths = [...]string{"enero", "febrero", "marzo", "abril", "mayo", "junio",
	"julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}

// UIString returns the chrome string for a language, falling back to English,
// then to the bare key (ugly on purpose: a typo'd key must be visible).
func UIString(lang, key string) string {
	byLang, ok := uiStrings[key]
	if !ok {
		return key
	}
	if s, ok := byLang[lang]; ok {
		return s
	}
	return byLang["en"]
}

// UIStringf is UIString for strings with fmt verbs.
func UIStringf(lang, key string, args ...any) string {
	return fmt.Sprintf(UIString(lang, key), args...)
}

// UIDate renders a date the way the page's language writes one.
func UIDate(lang string, t time.Time) string {
	if lang == "es" {
		return fmt.Sprintf("%d de %s de %d", t.Day(), esMonths[t.Month()-1], t.Year())
	}
	return t.Format("January 2, 2006")
}

// pageLang reports the language a page renders in, for templates shared
// across page types (the footer, the header search). English-only pages fall
// through to "en" without needing a language field of their own.
// Header is what the shared site header needs from a page. Most pages need
// nothing but their language; see headerFor.
type Header struct {
	Lang string
	// SignedIn is known server-side only on the uncached account page. On
	// every other page the footer script flips "Sign in" from the cookie.
	SignedIn bool

	// The site-wide place picker (ADR-031 as amended 2026-10-11): one
	// select in the header on every page, states A to Z with their cities
	// under them, the nationwide hub last. Places and National come from
	// PlaceList; a nil PlaceList (template tests) leaves them empty.
	Places   []StateGroup
	National []store.Jurisdiction
	// Place is the page's own place on a guide or hub, shown selected, and
	// Topic is a guide's topic. A pick on a guide goes to the same topic in
	// the new place: the form submits to the topic hub, which resolves ?j=
	// to the nearest guide server-side. Elsewhere it goes to the place hub.
	Place     string
	PlaceName string
	Topic     string
	// ID is the select's element id; a page that renders the picker twice
	// (a nationwide guide) gives the second one its own with WithID.
	ID string
}

// PlaceList supplies the picker's places. The handlers set it at startup
// to a cached read of the published hubs, so the header ships the list on
// every page without a query per render.
var PlaceList func() (groups []StateGroup, national []store.Jurisdiction)

// Action is the picker form's target: the topic hub on a guide, else the
// /go redirect to the place's hub.
func (h Header) Action() string {
	if h.Topic != "" {
		return store.LangPrefix(h.Lang) + "/t/" + h.Topic
	}
	return "/go"
}

// Asking returns the picker data for a second picker on the page that asks
// the question instead of showing the page's place: the nationwide guide's
// box under the title, with its own select id.
func (h Header) Asking(id string) Header {
	h.ID = id
	h.Place, h.PlaceName = "", ""
	return h
}

// headerFor derives the header's inputs from a page, the way pageLang derives
// its language, so each template calls one line instead of repeating the
// header's markup.
func headerFor(v any) Header {
	h := Header{Lang: pageLang(v), ID: "header-j"}
	if PlaceList != nil {
		h.Places, h.National = PlaceList()
	}
	switch p := v.(type) {
	case AccountPage:
		h.SignedIn = p.SignedIn
	case PlaybookPage:
		h.Place, h.PlaceName, h.Topic = p.Jurisdiction.Slug, p.Jurisdiction.Name, p.Topic.Slug
	case JurisdictionPage:
		h.Place, h.PlaceName = p.Jurisdiction.Slug, p.Jurisdiction.Name
	}
	return h
}

func pageLang(v any) string {
	switch p := v.(type) {
	case PlaybookPage:
		if p.Playbook.Language != "" {
			return p.Playbook.Language
		}
	case JurisdictionPage:
		if p.Language != "" {
			return p.Language
		}
	case TopicHubPage:
		if p.Language != "" {
			return p.Language
		}
	case NotFoundPage:
		if p.Language != "" {
			return p.Language
		}
	}
	return "en"
}
