-- Repairs gets a fourth and last section, "Paying for a repair yourself"
-- (decided 2026-12-24). Paying for a repair and taking it off the rent is
-- a step up from the other options, so it comes after them. The section
-- shows only on a page whose law lets the renter do it. Where no law was
-- found, the one statement that says so stays under "If it is still not
-- fixed" with its note. The question's own heading in topic_questions is
-- therefore unchanged: the checks in internal/store place the statements.
--
-- The section has its own warning. It sits under the first statement of
-- the section on every page that has the section, and nowhere else. The
-- editor wrote its words.
--
-- Rows only, no schema change. No statement is changed here: the loop moves
-- a page's statements into the new section, page by page.

INSERT INTO advice (slug, kind, warns, site_voice, lead, tone, body_md) VALUES
    ('repair-deduct-risk-evict', 'page_note', 'evict', true,
     'Taking repair costs out of your rent can get you evicted.', 'severe',
     'Your landlord can treat the amount you took off as unpaid rent and file for eviction. If you missed one step the law sets (the notice, the wait or the cost limit), the judge can rule for your landlord. Then you can owe the rent and court costs and have to move out. You also may not get back what you paid for the repair. Keep every receipt, follow each step exactly, and talk to a lawyer or legal aid before you spend any money.');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'repairs-and-habitability' AND a.slug = 'repair-deduct-risk-evict' AND a.language = 'en';

UPDATE topics SET
    stages = stages || ARRAY['Paying for a repair yourself'],
    order_rules = array_replace(order_rules,
        'If it is still not fixed goes from least to most risk: an inspection, then holding back rent, repair and deduct, suing for repairs, retaliation, and moving out last.',
        'If it is still not fixed goes from least to most risk: an inspection, then holding back rent, suing for repairs, retaliation, and moving out last. Where no law was found on paying for a repair and taking it off the rent, the one statement that says so sits here too.')
        || ARRAY['Paying for a repair yourself is the last section. It shows only where the law lets the renter pay for a repair and take it off the rent. It holds the notice, the wait, the cost limit and how often, in 2 statements at most. Its first statement carries the section''s own warning.']
WHERE slug = 'repairs-and-habitability';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM topics
                   WHERE slug = 'repairs-and-habitability'
                     AND stages = ARRAY['What your landlord has to fix', 'How to ask your landlord for repairs', 'If it is still not fixed', 'Paying for a repair yourself']
                     AND array_length(order_rules, 1) = 10) THEN
        RAISE EXCEPTION 'repairs headings or order rules are not as expected';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM topic_advice ta JOIN topics t ON t.id = ta.topic_id JOIN advice a ON a.id = ta.advice_id
                   WHERE t.slug = 'repairs-and-habitability' AND a.slug = 'repair-deduct-risk-evict') THEN
        RAISE EXCEPTION 'the repair and deduct warning is not in the repairs shape';
    END IF;
END $$;
