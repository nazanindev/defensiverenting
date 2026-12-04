DROP TABLE IF EXISTS page_agents;
DROP TABLE IF EXISTS topic_pilots;
DROP TABLE IF EXISTS shape_proposals;
DROP TABLE IF EXISTS statement_notes;
ALTER TABLE page_flags DROP COLUMN IF EXISTS look_again;
DROP SEQUENCE IF EXISTS page_change_seq;
DROP TABLE IF EXISTS page_steps;
DROP TABLE IF EXISTS page_work;
