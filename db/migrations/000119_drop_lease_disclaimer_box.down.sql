UPDATE topic_advice ta SET use = 'every_page'
FROM topics t, advice a
WHERE t.id = ta.topic_id AND a.id = ta.advice_id
  AND t.slug = 'breaking-lease' AND a.slug = 'breaking-lease-disclaimer';

INSERT INTO playbook_advice (playbook_id, advice_id, created_by)
SELECT pb.id, a.id, 'migration'
FROM playbooks pb
JOIN topics t ON t.id = pb.topic_id AND t.slug = 'breaking-lease'
JOIN advice a ON a.slug = 'breaking-lease-disclaimer' AND a.language = pb.language
ON CONFLICT DO NOTHING;

UPDATE topics SET
    intro_after = E'The warnings describe the worst case, so you can plan for it. A lawsuit is your landlord''s choice, not an automatic step. A landlord who sees that you have good records may decide not to sue.\n\nIf it is safe, tell your landlord early and in writing, and keep a copy. Trying to work it out first makes the rest easier, whether or not you end up in court.'
WHERE slug = 'breaking-lease';
