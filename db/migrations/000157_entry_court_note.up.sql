-- Landlord entry: the court note goes under the first statement that tells
-- the renter about going to court (decided 2026-12-23).
--
-- The rule of 2026-12-20 took the note "court-or-move-out" off a page once a
-- statement named court from a source, so the pages that said most about
-- court warned least. The check now asks for the note under that statement
-- (88bb5b0). This puts it there on the 44 pages that fail the check, live
-- pages and drafts. The words are the site's own, approved on 2026-12-20.
--
-- Each row is a page and the statement the check named on 2026-12-23. A
-- row whose page or statement is gone does nothing.
--
-- A note under a statement is part of what a section read judged
-- (sectionHashSQL in internal/store). This note says what the section's
-- statements already say, that court is the last step, so a verdict that
-- stands now still stands with it: its stored hash is carried over, as in
-- 000119 and 000154.
CREATE TEMP TABLE court_note_targets (playbook_id bigint, statement_key uuid);
INSERT INTO court_note_targets VALUES
    (828, '578eeb7d-c31e-41a4-b16b-2076d1ab0cb0'::uuid),
    (837, '2f02e5a9-0336-4d69-8792-6a4d4492a842'::uuid),
    (820, '19b5b738-8d20-4775-9373-267594e66418'::uuid),
    (801, 'd777e3eb-474d-4207-b30b-10d5b71a0955'::uuid),
    (830, 'f2eae702-cac1-49bb-88af-f13c64f4c5a8'::uuid),
    (838, '174edcd5-1717-4c1d-a284-b5f5de6b8245'::uuid),
    (813, 'a63bfc2d-d177-4130-b3f2-85f02f8dd46b'::uuid),
    (839, 'a07cdecb-3cf0-4827-81a2-5ce015888da7'::uuid),
    (840, '432f201b-40ce-4864-b43c-9689146c155f'::uuid),
    (803, '274ee37e-24d5-43aa-9987-e03b01e42b61'::uuid),
    (832, '43d3ca5a-78d1-4954-a809-589b1a1d44de'::uuid),
    (831, '17e8727f-1073-4663-a8c3-f1a5cd94ee10'::uuid),
    (841, 'd98c7241-f7da-4a06-8ff4-9639a88512af'::uuid),
    (821, '44545816-191c-4e9c-bb8d-373b960f79f1'::uuid),
    (811, '48ee8a58-70db-4cfc-bffb-97b6f06fe38d'::uuid),
    (818, 'e4939044-361f-432c-b7c9-23562448d3de'::uuid),
    (823, '66851ca8-c129-41fc-981b-a0352024359b'::uuid),
    (824, '1228f3ef-9ccb-43fa-9d40-46fb9af796cf'::uuid),
    (843, '2387be61-4224-4a31-b603-9b3ea952f5a4'::uuid),
    (834, '075dd40c-fc2c-43e9-86ea-0a5dcf9d74a2'::uuid),
    (844, 'a817d43d-582d-4199-8d9a-315e3b0986c5'::uuid),
    (817, 'e30e3e55-fffb-4021-947d-5fffe80e48c1'::uuid),
    (835, 'd7ff6bc6-15bb-4b61-a408-48b422db6f29'::uuid),
    (808, '3b1db22e-1373-46a2-9468-be1f17f41947'::uuid),
    (816, 'dd440c95-eafc-4d4f-b862-5985630bc0f4'::uuid),
    (815, '6eeba391-2156-465f-9ac7-e2066f4318ce'::uuid),
    (836, 'b198d39e-e8a5-4d2d-a16f-9b08b7182408'::uuid),
    (827, '3f42d714-64f1-470f-8b0b-4f002103502b'::uuid),
    (846, '3690c03b-dd88-4023-a7fb-5ca0fa979eb8'::uuid),
    (826, '9a9cb4c4-b892-4368-b82f-1347baf6f294'::uuid),
    (802, '6feacaed-4da6-4b50-9e4e-4024ee1caa45'::uuid),
    (848, 'b5bfe091-76f2-47c9-8911-9bbd246e4bf8'::uuid),
    (819, '5d117224-6415-422e-9c7e-f92aac545823'::uuid),
    (804, 'e5c5c46b-1f5c-446d-bab0-af716702d59a'::uuid),
    (850, 'f51d2f1f-2044-491d-9675-8de841fa1937'::uuid),
    (825, '0ba06527-11c2-40b6-ac23-e8076bcdb856'::uuid),
    (812, 'e323320a-9aac-41d9-a93c-9f778b8b9938'::uuid),
    (796, '01d819c4-a799-4e5c-a9d9-468fd97bf24d'::uuid),
    (799, '4e3e2893-55ba-43ff-af2c-ac90e8b2d4f0'::uuid),
    (797, 'dca063a8-ab55-44be-8356-870041d22d5d'::uuid),
    (814, 'a156a551-7c3b-4bc6-86c4-8eeb37222a94'::uuid),
    (807, '92f5c154-402e-4e72-85f9-9cd1e4cea513'::uuid),
    (806, 'cd872f44-11ce-443d-a23c-33fc68161f9d'::uuid),
    (798, '0ed71e86-55a4-4b5b-b4fb-6e62349b563f'::uuid);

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
SELECT pb.id, a.id, s.key,
       (SELECT COALESCE(max(position), -1) + 1 FROM playbook_advice x WHERE x.playbook_id = pb.id),
       'migration-000157'
FROM court_note_targets c
JOIN playbooks pb ON pb.id = c.playbook_id AND pb.language = 'en'
JOIN topics t ON t.id = pb.topic_id AND t.slug = 'landlord-entry'
JOIN statements s ON s.key = c.statement_key
JOIN playbook_statements ps ON ps.playbook_id = pb.id AND ps.statement_id = s.id
JOIN advice a ON a.slug = 'court-or-move-out' AND a.language = 'en'
WHERE NOT EXISTS (SELECT 1 FROM playbook_advice pa WHERE pa.playbook_id = pb.id AND pa.advice_id = a.id);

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
DROP TABLE court_note_targets;
