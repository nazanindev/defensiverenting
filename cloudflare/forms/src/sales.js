// Sales pitches typed into the form by hand: domain brokers, SEO and
// link-building offers. A person filled the form in, so the honeypot and
// Turnstile pass them. Nothing is dropped here. A match only labels the
// notification subject so the inbox can sort it, because a filter that throws
// mail away will sooner or later eat a renter's message.
//
// Every pattern is a phrase a renter asking for help has no reason to write.
// Single words that renters do use ("partnership", "domain", "offer") never
// match alone.

const PATTERNS = [
  // Domain sales.
  /\batom\.com\b/i,
  /\b(sedo|afternic|dan\.com|godaddy auctions?|squadhelp|brandbucket)\b/i,
  /\bdomain\b[^?!\n]{0,60}\b(for sale|is available|purchase|acquir|offering|price|\$\s?\d)/i,
  /\b(offering|selling|available)\b[^.?!]{0,40}\b[a-z0-9-]+\.(com|org|net|io|co)\b[^.?!]{0,40}\$\s?\d/i,
  // SEO and links.
  /\bback\s?-?links?\b/i,
  /\blink[- ]building\b/i,
  /\bguest (post|posting|article)s?\b/i,
  /\bsponsored (post|article|content)s?\b/i,
  /\b(seo|search engine optimi[sz]ation) (services?|audit|agency|package|expert)s?\b/i,
  /\b(rank|ranking)\b[^.?!]{0,30}\b(first|top|page one|1st) (page|position)?\s*(of|on|in) google\b/i,
  /\bdomain authority\b/i,
];

export function likelySales(...texts) {
  const text = texts.filter(Boolean).join("\n");
  return PATTERNS.some((p) => p.test(text));
}
