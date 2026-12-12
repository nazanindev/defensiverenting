DELETE FROM page_agents WHERE role = 'section';
ALTER TABLE page_agents DROP CONSTRAINT page_agents_role_check;
ALTER TABLE page_agents ADD CONSTRAINT page_agents_role_check
    CHECK (role IN ('fixer', 'research', 'reader', 'checker'));
DROP TABLE section_reads;
ALTER TABLE topics DROP COLUMN section_read;
