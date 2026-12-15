CREATE OR REPLACE FUNCTION playbook_advice_shape() RETURNS trigger AS $$
DECLARE k TEXT;
BEGIN
    SELECT kind INTO k FROM advice WHERE id = NEW.advice_id;
    IF k = 'tip' AND NEW.statement_key IS NULL THEN
        RAISE EXCEPTION 'a tip must name the statement it sits under';
    END IF;
    IF k = 'page_note' AND EXISTS (
        SELECT 1 FROM playbook_advice
        WHERE playbook_id = NEW.playbook_id AND advice_id = NEW.advice_id
          AND COALESCE(statement_key::text, '') <> COALESCE(NEW.statement_key::text, '')) THEN
        RAISE EXCEPTION 'a page note is said once per page';
    END IF;
    RETURN NEW;
END $$ LANGUAGE plpgsql;
