-- Knowledge-base articles: the team's help pages and policies.
CREATE TABLE kb_articles (
    id         BIGSERIAL    PRIMARY KEY,
    title      VARCHAR(200) NOT NULL,
    body       TEXT         NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT now()
);

-- Full-text search without embeddings. Each GIN index is on exactly the
-- expression the search queries use, so PostgreSQL can answer them from the
-- index instead of scanning every row.
CREATE INDEX kb_articles_fts ON kb_articles
    USING GIN (to_tsvector('english', title || ' ' || body));

CREATE INDEX tickets_fts ON tickets
    USING GIN (to_tsvector('english', subject || ' ' || body));
