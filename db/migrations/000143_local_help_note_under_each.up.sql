-- The note that sends the renter to local help sits under every statement
-- that says we found no law, not once on the page (decided 2026-12-15). A
-- renter may read only one of them. The database rule that holds a page
-- note to once per page leaves it out, like the guide and legal aid notes.
CREATE OR REPLACE FUNCTION playbook_advice_shape() RETURNS trigger AS $$
DECLARE k TEXT; sl TEXT;
BEGIN
    SELECT kind, slug INTO k, sl FROM advice WHERE id = NEW.advice_id;
    IF k = 'tip' AND NEW.statement_key IS NULL THEN
        RAISE EXCEPTION 'a tip must name the statement it sits under';
    END IF;
    IF k = 'page_note'
       AND NOT (sl IN ('no-law-guide-says', 'no-law-legal-aid-says', 'no-law-ask-local-help') AND NEW.statement_key IS NOT NULL)
       AND EXISTS (
        SELECT 1 FROM playbook_advice
        WHERE playbook_id = NEW.playbook_id AND advice_id = NEW.advice_id
          AND COALESCE(statement_key::text, '') <> COALESCE(NEW.statement_key::text, '')) THEN
        RAISE EXCEPTION 'a page note is said once per page';
    END IF;
    RETURN NEW;
END $$ LANGUAGE plpgsql;
