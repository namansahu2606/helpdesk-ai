-- Why the last triage run failed, shown to staff so they know whether a
-- re-run is worth it. NULL while pending or after a successful run.
ALTER TABLE tickets ADD COLUMN triage_error TEXT;

-- Drafts written by the triage agent. A ticket can collect several over
-- time (each re-run adds one); the newest is the one staff review.
CREATE TABLE ai_drafts (
    id                 BIGSERIAL    PRIMARY KEY,
    ticket_id          BIGINT       NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    suggested_category VARCHAR(20)  NOT NULL
                       CHECK (suggested_category IN ('billing', 'technical', 'account', 'other')),
    suggested_priority VARCHAR(10)  NOT NULL
                       CHECK (suggested_priority IN ('low', 'medium', 'high', 'urgent')),
    reply              TEXT         NOT NULL,
    summary            TEXT         NOT NULL DEFAULT '',
    status             VARCHAR(20)  NOT NULL DEFAULT 'pending_review'
                       CHECK (status IN ('pending_review', 'approved', 'rejected')),
    -- If the reviewer's account is deleted the review still counts; only
    -- the link to the user is cleared.
    reviewed_by        BIGINT       REFERENCES users (id) ON DELETE SET NULL,
    reviewed_at        TIMESTAMPTZ,
    reject_reason      TEXT         NOT NULL DEFAULT '',
    model              VARCHAR(100) NOT NULL DEFAULT '',
    steps              INT          NOT NULL DEFAULT 0,
    duration_ms        BIGINT       NOT NULL DEFAULT 0,
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT now()
);

-- "Latest draft for a ticket" is the common lookup.
CREATE INDEX ai_drafts_ticket_idx ON ai_drafts (ticket_id, id DESC);
