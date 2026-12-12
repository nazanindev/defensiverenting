-- Can't Pay Rent pages show only the topic's approved intro lines for now
-- (decided 2026-12-12). Each page's own lines were written before the topic
-- had a shape and described a page that is changing. They are cleared, kept
-- here in a table so the step can be undone, and the loop writes new ones
-- page by page. A page with no lines of its own fails intro-missing.
CREATE TABLE IF NOT EXISTS cant_pay_rent_old_intros AS
SELECT pb.id AS playbook_id, pb.intro_md
FROM playbooks pb JOIN topics t ON t.id = pb.topic_id
WHERE t.slug = 'cant-pay-rent' AND pb.language = 'en' AND pb.intro_md <> '';

UPDATE playbooks pb SET intro_md = ''
FROM topics t
WHERE t.id = pb.topic_id AND t.slug = 'cant-pay-rent' AND pb.language = 'en';
