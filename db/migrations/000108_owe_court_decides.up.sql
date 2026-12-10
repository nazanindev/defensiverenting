-- A note under the statement on what a renter owes after leaving early
-- (decided 2026-12-09).
--
-- That statement gives the rule: the rent that is left, or less when the
-- home is rented again. A renter can read it as the bill they will get.
-- In practice the landlord sends their own number, and when the two
-- differ a court settles it. The note says so, in the site's voice. It is
-- true in every state, so it carries no state quote.

INSERT INTO advice (slug, kind, site_voice, body_md) VALUES (
    'owe-court-decides', 'page_note', true,
    'This is the rule the law sets. If your landlord disagrees about how much you owe, they can sue you. Then a court decides the amount.'
);

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'breaking-lease' AND a.slug = 'owe-court-decides' AND a.language = 'en';

-- The page gives the special protections four statements at most, and each
-- section that answers a must question gives the renter something to do
-- (decided 2026-12-09). The command holds both; the shape says so.
UPDATE topics SET order_rules = order_rules || ARRAY[
    'Special protections holds four statements at most. Statements on the same protection are merged, and no protection is cut.',
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one.']
WHERE slug = 'breaking-lease';
