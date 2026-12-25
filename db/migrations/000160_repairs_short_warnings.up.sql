-- The two eviction warnings on a Repairs page were long and said the same
-- four things, so they read as one (decided 2026-12-24). Each now says
-- only the risk of its own step.
--
-- The repair and deduct warning is on draft pages only, so its words
-- change in place.
--
-- withhold-risk-evict is on published pages, where it also covers repair
-- and deduct, and live pages stay human. So the short warning on holding
-- back rent is a new entry. The Repairs drafts take it in place of the old
-- one, and the Repairs shape stops using the old one, so the loop swaps it
-- on each page it drafts. The old entry keeps its words on live pages
-- until the new pages replace them.
--
-- A section's read follows which notes sit under its statements. Swapping
-- one eviction warning for another says nothing new about a section's
-- answer, so standing verdicts are carried over (as in 000119).
--
-- Rows only, no schema change.

UPDATE advice SET
    body_md = 'Your landlord can treat the amount as unpaid rent and file for eviction. If you missed one step the law sets, you can lose the case and the money you spent on the repair. Keep every receipt and get legal help before you spend any money.'
WHERE slug = 'repair-deduct-risk-evict';

INSERT INTO advice (slug, kind, warns, site_voice, lead, tone, body_md) VALUES
    ('hold-back-rent-risk-evict', 'page_note', 'evict', true,
     'Holding back rent can get you evicted.', 'severe',
     'Your landlord can file for eviction for unpaid rent. If the judge rules for your landlord, you can owe the rent and court costs and have to move out. Get legal help before you hold back any rent.');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'repairs-and-habitability' AND a.slug = 'hold-back-rent-risk-evict' AND a.language = 'en';

UPDATE topic_advice ta SET use = 'never'
FROM topics t, advice a
WHERE t.id = ta.topic_id AND a.id = ta.advice_id
  AND t.slug = 'repairs-and-habitability' AND a.slug = 'withhold-risk-evict';

CREATE TEMP TABLE section_hash_before AS
SELECT ps.playbook_id, ps.stage,
       md5(string_agg(s.key::text || '|' || s.body_md || '|' || COALESCE(n.slugs, ''), E'\n' ORDER BY ps.position)
           || E'\n--\n' || COALESCE(top.slugs, '')) AS hash
FROM playbook_statements ps
JOIN statements s ON s.id = ps.statement_id
JOIN playbooks pb ON pb.id = ps.playbook_id AND pb.status = 'draft'
JOIN topics t ON t.id = pb.topic_id AND t.slug = 'repairs-and-habitability'
LEFT JOIN LATERAL (
    SELECT string_agg(a.slug, ',' ORDER BY a.slug) AS slugs
    FROM playbook_advice pa JOIN advice a ON a.id = pa.advice_id
    WHERE pa.playbook_id = ps.playbook_id AND pa.statement_key = s.key) n ON true
LEFT JOIN LATERAL (
    SELECT string_agg(a.slug, ',' ORDER BY a.slug) AS slugs
    FROM playbook_advice pa JOIN advice a ON a.id = pa.advice_id
    WHERE pa.playbook_id = ps.playbook_id AND pa.statement_key IS NULL) top ON true
WHERE ps.stage <> ''
GROUP BY ps.playbook_id, ps.stage, top.slugs;

CREATE TEMP TABLE section_reads_standing AS
SELECT r.id FROM section_reads r
JOIN section_hash_before h ON h.playbook_id = r.playbook_id AND h.stage = r.stage AND h.hash = r.section_hash;

UPDATE playbook_advice pa SET advice_id = n.id
FROM advice o, advice n, playbooks pb, topics t
WHERE o.id = pa.advice_id AND o.slug = 'withhold-risk-evict'
  AND n.slug = 'hold-back-rent-risk-evict'
  AND pb.id = pa.playbook_id AND pb.status = 'draft'
  AND t.id = pb.topic_id AND t.slug = 'repairs-and-habitability';

UPDATE section_reads r SET section_hash = h.hash
FROM (
    SELECT ps.playbook_id, ps.stage,
           md5(string_agg(s.key::text || '|' || s.body_md || '|' || COALESCE(n.slugs, ''), E'\n' ORDER BY ps.position)
               || E'\n--\n' || COALESCE(top.slugs, '')) AS hash
    FROM playbook_statements ps
    JOIN statements s ON s.id = ps.statement_id
    JOIN playbooks pb ON pb.id = ps.playbook_id AND pb.status = 'draft'
    JOIN topics t ON t.id = pb.topic_id AND t.slug = 'repairs-and-habitability'
    LEFT JOIN LATERAL (
        SELECT string_agg(a.slug, ',' ORDER BY a.slug) AS slugs
        FROM playbook_advice pa JOIN advice a ON a.id = pa.advice_id
        WHERE pa.playbook_id = ps.playbook_id AND pa.statement_key = s.key) n ON true
    LEFT JOIN LATERAL (
        SELECT string_agg(a.slug, ',' ORDER BY a.slug) AS slugs
        FROM playbook_advice pa JOIN advice a ON a.id = pa.advice_id
        WHERE pa.playbook_id = ps.playbook_id AND pa.statement_key IS NULL) top ON true
    WHERE ps.stage <> ''
    GROUP BY ps.playbook_id, ps.stage, top.slugs
) h
WHERE r.id IN (SELECT id FROM section_reads_standing)
  AND h.playbook_id = r.playbook_id AND h.stage = r.stage;

DROP TABLE section_reads_standing;
DROP TABLE section_hash_before;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM playbook_advice pa
               JOIN advice a ON a.id = pa.advice_id AND a.slug = 'withhold-risk-evict'
               JOIN playbooks pb ON pb.id = pa.playbook_id AND pb.status = 'draft'
               JOIN topics t ON t.id = pb.topic_id AND t.slug = 'repairs-and-habitability') THEN
        RAISE EXCEPTION 'a repairs draft still carries the old holding back rent warning';
    END IF;
END $$;
