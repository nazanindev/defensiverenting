-- The job of the agent that made each step of the page loop (ADR-037 D12):
-- fixer or research. The two tries at a page move are counted per job.
ALTER TABLE page_steps ADD COLUMN role text NOT NULL DEFAULT '';
