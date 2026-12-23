CREATE OR REPLACE FUNCTION statement_held_by(sid BIGINT) RETURNS TEXT
LANGUAGE sql STABLE AS $$
    SELECT source_host(src.url)
    FROM citations c
    JOIN sources src ON src.id = c.source_id
    LEFT JOIN help_orgs o ON o.host = source_host(src.url)
    WHERE c.statement_id = sid
      AND src.kind = 'nonprofit'
      AND (o.host IS NULL OR (o.type = 'contact_first' AND o.status <> 'ok'))
    ORDER BY source_host(src.url)
    LIMIT 1
$$;
