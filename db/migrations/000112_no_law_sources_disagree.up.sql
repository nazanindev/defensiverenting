-- When no state law settles a question, and the state's guide and a lower
-- court's ruling on a rented home disagree (decided 2026-12-10).
--
-- A lower court's ruling is not the law of the state, and it is not
-- nothing. Where the state's own guide answers one way and such a ruling
-- answers the other, the page says both: the guide's answer, then the
-- ruling in a statement of its own. The note for the state's guide says no
-- court ruling was found, which is not true there, so this case has its
-- own note. It sits under the statement on the guide.

INSERT INTO advice (slug, kind, site_voice, body_md) VALUES (
    'no-law-sources-disagree', 'page_note', true,
    'No state law settles this. The state''s guide and a court ruling disagree. Other courts do not have to follow a county court''s ruling. Ask [a local tenant rights group or a lawyer](/local-help) about your situation.'
);

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT DISTINCT tq.topic_id, a.id, 'where_it_fits'
FROM topic_questions tq, advice a
WHERE a.slug = 'no-law-sources-disagree' AND a.language = 'en';
