UPDATE topics SET
    covers = 'What you may still owe. The landlord''s duty to look for a new renter. Leaving over an unlivable home. Giving notice. Special protections (abuse, military). The deposit after leaving early.',
    order_rules = ARRAY[
        'The two debt collector statements close After you move out, in the same words on every page. They are not counted in the caps.',
        'The common case leads each section. Abuse and military exits never lead.',
        'How to leave holds steps and no must-answer question: give notice in writing, what the notice says.',
        'A page may also hold the deposit after leaving early, the notice steps, and one local rule.']
WHERE slug = 'breaking-lease';

DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'sue-in-small-claims');
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'sue-in-small-claims');
DELETE FROM advice WHERE slug = 'sue-in-small-claims';

DELETE FROM topic_questions
WHERE topic_id = (SELECT id FROM topics WHERE slug = 'breaking-lease')
  AND concept_id IN (SELECT id FROM concepts WHERE slug IN ('deduction-itemization', 'lease-buyout', 'subletting'));

UPDATE statements SET concept_id = NULL
WHERE concept_id IN (SELECT id FROM concepts WHERE slug IN ('lease-buyout', 'subletting'));
DELETE FROM concepts WHERE slug IN ('lease-buyout', 'subletting');
