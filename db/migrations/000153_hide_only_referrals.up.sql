-- An org that has not agreed to be listed hides only the statements that
-- send a renter to it for help (decided 2026-12-23; amends ADR-029 D3).
--
-- The rule hid every statement that cited such an org, also one that cited
-- an article the org published as the source of a legal point. On short
-- pages, where no statute answers, those statements are the answer: ten
-- live landlord entry pages had lost statements, one of them 8 of 11.
--
-- Citing a public article sends nobody to the org. A statement is held
-- only where it is a referral, and that is read from the data, not from
-- its wording: it carries a question of the Local Help topic (free legal
-- help, help lines), or it sits on a Local Help page.
CREATE OR REPLACE FUNCTION statement_held_by(sid BIGINT) RETURNS TEXT
LANGUAGE sql STABLE AS $$
    SELECT source_host(src.url)
    FROM citations c
    JOIN sources src ON src.id = c.source_id
    LEFT JOIN help_orgs o ON o.host = source_host(src.url)
    WHERE c.statement_id = sid
      AND src.kind = 'nonprofit'
      AND (o.host IS NULL OR (o.type = 'contact_first' AND o.status <> 'ok'))
      AND (EXISTS (SELECT 1 FROM statements s
                     JOIN concepts co ON co.id = s.concept_id
                     JOIN topics t ON t.id = co.topic_id
                    WHERE s.id = sid AND t.slug = 'resource-directory')
           OR EXISTS (SELECT 1 FROM playbook_statements ps
                        JOIN playbooks p ON p.id = ps.playbook_id
                        JOIN topics t ON t.id = p.topic_id
                       WHERE ps.statement_id = sid AND t.slug = 'resource-directory'))
    ORDER BY source_host(src.url)
    LIMIT 1
$$;
