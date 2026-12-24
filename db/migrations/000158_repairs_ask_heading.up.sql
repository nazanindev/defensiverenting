-- Repairs: the heading "Ask in writing" becomes "How to ask your landlord
-- for repairs" (decided 2026-12-23). The old heading stated a rule that not
-- every state has. The new one says what the section answers. The section
-- still opens by telling the renter to ask in writing: the ask-in-writing
-- check in internal/store holds that, with a statement of the site's own
-- where no law says the request is written.
--
-- Rows only, no schema change. Draft pages take the new heading here, and
-- their section reads keep standing: a section's hash does not hold its
-- heading. A live page keeps the old heading until its draft is published
-- (stageFolds in internal/store maps it on the next save).

UPDATE topics SET
    stages = array_replace(stages, 'Ask in writing', 'How to ask your landlord for repairs'),
    order_rules = array_replace(order_rules,
        'Ask in writing holds the request, the time the law gives the landlord to fix it, and keeping a record.',
        'How to ask your landlord for repairs opens by telling the renter to ask in writing, whether or not a law says the request must be written. Then it gives the time the law gives the landlord to fix the problem, and keeping a record.')
WHERE slug = 'repairs-and-habitability';

UPDATE topic_questions tq SET stage = 'How to ask your landlord for repairs'
FROM topics t
WHERE t.id = tq.topic_id AND t.slug = 'repairs-and-habitability' AND tq.stage = 'Ask in writing';

UPDATE playbook_statements ps SET stage = 'How to ask your landlord for repairs'
FROM playbooks pb, topics t
WHERE pb.id = ps.playbook_id AND t.id = pb.topic_id
  AND t.slug = 'repairs-and-habitability' AND pb.status = 'draft' AND ps.stage = 'Ask in writing';

UPDATE section_reads r SET stage = 'How to ask your landlord for repairs'
FROM playbooks pb, topics t
WHERE pb.id = r.playbook_id AND t.id = pb.topic_id
  AND t.slug = 'repairs-and-habitability' AND pb.status = 'draft' AND r.stage = 'Ask in writing';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM topics
                   WHERE slug = 'repairs-and-habitability'
                     AND stages = ARRAY['What your landlord has to fix', 'How to ask your landlord for repairs', 'If it is still not fixed']) THEN
        RAISE EXCEPTION 'repairs headings are not the three expected';
    END IF;
    IF EXISTS (SELECT 1 FROM topic_questions tq JOIN topics t ON t.id = tq.topic_id
               WHERE t.slug = 'repairs-and-habitability' AND tq.role = 'must' AND NOT (tq.stage = ANY (t.stages))) THEN
        RAISE EXCEPTION 'a repairs must question sits under a heading the topic does not have';
    END IF;
END $$;
