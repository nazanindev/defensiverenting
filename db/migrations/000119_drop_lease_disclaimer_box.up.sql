-- The "Get legal help early" box leaves Breaking a Lease pages. The intro
-- now says the topic is complicated, and "This is not legal advice" sends the
-- renter to a lawyer. The two things only the box said move into the intro's
-- last paragraph: get safe first if in danger, and talk to legal aid before
-- moving out or stopping rent.
UPDATE topics SET
    intro_after = E'The warnings describe the worst case, so you can plan for it. A lawsuit is your landlord''s choice, not an automatic step. A landlord who sees that you have good records may decide not to sue.\n\nIf you are in danger, leave and get safe first. If not, talk to legal aid before you move out or stop paying rent. Tell your landlord early and in writing, and keep a copy. Trying to work it out first makes the rest easier, whether or not you end up in court.'
WHERE slug = 'breaking-lease';

-- A note at the top of a page is part of what a section read judged (see
-- sectionHashSQL in internal/store). This note says nothing about any
-- section's answer, so a verdict that stands now still stands once the note
-- is gone: its stored hash is carried over to the page without the note.
CREATE TEMP TABLE section_hash_before AS
SELECT ps.playbook_id, ps.stage,
       md5(string_agg(s.key::text || '|' || s.body_md || '|' || COALESCE(n.slugs, ''), E'\n' ORDER BY ps.position)
           || E'\n--\n' || COALESCE(top.slugs, '')) AS hash
FROM playbook_statements ps
JOIN statements s ON s.id = ps.statement_id
JOIN playbooks pb ON pb.id = ps.playbook_id
JOIN topics t ON t.id = pb.topic_id AND t.section_read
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

DELETE FROM playbook_advice pa
USING advice a, playbooks pb, topics t
WHERE a.id = pa.advice_id AND a.slug = 'breaking-lease-disclaimer'
  AND pb.id = pa.playbook_id AND t.id = pb.topic_id AND t.slug = 'breaking-lease';

UPDATE topic_advice ta SET use = 'never'
FROM topics t, advice a
WHERE t.id = ta.topic_id AND a.id = ta.advice_id
  AND t.slug = 'breaking-lease' AND a.slug = 'breaking-lease-disclaimer';

UPDATE section_reads r SET section_hash = h.hash
FROM (
    SELECT ps.playbook_id, ps.stage,
           md5(string_agg(s.key::text || '|' || s.body_md || '|' || COALESCE(n.slugs, ''), E'\n' ORDER BY ps.position)
               || E'\n--\n' || COALESCE(top.slugs, '')) AS hash
    FROM playbook_statements ps
    JOIN statements s ON s.id = ps.statement_id
    JOIN playbooks pb ON pb.id = ps.playbook_id
    JOIN topics t ON t.id = pb.topic_id AND t.section_read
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
