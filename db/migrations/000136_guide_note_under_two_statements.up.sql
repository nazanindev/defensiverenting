-- The note that an answer rests on a guide or on legal aid alone may sit
-- under more than one statement on a page (decided 2026-12-15). A page in
-- a state with little law answers two questions that way, and each needs
-- the note. Every other page note is still said once per page.
CREATE OR REPLACE FUNCTION playbook_advice_shape() RETURNS trigger AS $$
DECLARE k TEXT; sl TEXT;
BEGIN
    SELECT kind, slug INTO k, sl FROM advice WHERE id = NEW.advice_id;
    IF k = 'tip' AND NEW.statement_key IS NULL THEN
        RAISE EXCEPTION 'a tip must name the statement it sits under';
    END IF;
    IF k = 'page_note'
       AND NOT (sl IN ('no-law-guide-says', 'no-law-legal-aid-says') AND NEW.statement_key IS NOT NULL)
       AND EXISTS (
        SELECT 1 FROM playbook_advice
        WHERE playbook_id = NEW.playbook_id AND advice_id = NEW.advice_id
          AND COALESCE(statement_key::text, '') <> COALESCE(NEW.statement_key::text, '')) THEN
        RAISE EXCEPTION 'a page note is said once per page';
    END IF;
    RETURN NEW;
END $$ LANGUAGE plpgsql;
