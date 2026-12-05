DROP TABLE nolaw_proposals;
DELETE FROM page_agents WHERE role = 'checker';
ALTER TABLE page_agents DROP CONSTRAINT page_agents_role_check;
ALTER TABLE page_agents ADD CONSTRAINT page_agents_role_check
    CHECK (role IN ('fixer', 'research', 'reader'));
