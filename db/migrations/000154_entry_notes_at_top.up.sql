-- Landlord entry: the safety note and the note on the police sit at the top
-- of every page, and the intro loses its first-steps paragraph (decided
-- 2026-12-23).
--
-- 1. The intro told the renter to start with a record and a letter. Most
--    pages say that in their own statements and tips, so the paragraph goes.
--
-- 2. The two notes stored in 000152 go at the top of every page of the
--    topic, live pages and drafts, the safety note first. They are the
--    site's own words, the same on every page, approved on 2026-12-23.
--
-- 3. A note at the top of a page is part of what a section read judged
--    (sectionHashSQL in internal/store). These notes say nothing about any
--    section's answer, so a verdict that stands now still stands with them:
--    its stored hash is carried over, as in 000119.
UPDATE topics SET
    intro_after = E'Some steps on this page carry a risk. The warnings describe the worst case, so you can plan for it. They do not mean it will happen to you.\n\nIf your landlord locked you out, shut off your utilities (water, electric, gas) or took your things, see Locked Out.'
WHERE slug = 'landlord-entry';

CREATE TEMP TABLE section_hash_before AS
SELECT ps.playbook_id, ps.stage,
       md5(string_agg(s.key::text || '|' || s.body_md || '|' || COALESCE(n.slugs, ''), E'\n' ORDER BY ps.position)
           || E'\n--\n' || COALESCE(top.slugs, '')) AS hash
FROM playbook_statements ps
JOIN statements s ON s.id = ps.statement_id
JOIN playbooks pb ON pb.id = ps.playbook_id
JOIN topics t ON t.id = pb.topic_id AND t.section_read AND t.slug = 'landlord-entry'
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

INSERT INTO playbook_advice (playbook_id, advice_id, statement_key, position, created_by)
SELECT pb.id, a.id, NULL, CASE a.slug WHEN 'landlord-scares-you' THEN -2 ELSE -1 END, 'migration-000154'
FROM playbooks pb
JOIN topics t ON t.id = pb.topic_id AND t.slug = 'landlord-entry'
JOIN advice a ON a.slug IN ('landlord-scares-you', 'police-may-not-act') AND a.language = 'en'
WHERE pb.language = 'en'
  AND NOT EXISTS (SELECT 1 FROM playbook_advice pa WHERE pa.playbook_id = pb.id AND pa.advice_id = a.id);

UPDATE section_reads r SET section_hash = h.hash
FROM (
SELECT ps.playbook_id, ps.stage,
       md5(string_agg(s.key::text || '|' || s.body_md || '|' || COALESCE(n.slugs, ''), E'\n' ORDER BY ps.position)
           || E'\n--\n' || COALESCE(top.slugs, '')) AS hash
FROM playbook_statements ps
JOIN statements s ON s.id = ps.statement_id
JOIN playbooks pb ON pb.id = ps.playbook_id
JOIN topics t ON t.id = pb.topic_id AND t.section_read AND t.slug = 'landlord-entry'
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
