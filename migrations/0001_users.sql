-- Accounts. Every self-registered user is a customer; only an admin can make
-- someone staff or admin, and the first admin is created with
-- `go run ./cmd/createadmin`.
CREATE TABLE users (
    id            BIGSERIAL    PRIMARY KEY,
    name          VARCHAR(120) NOT NULL,
    email         VARCHAR(255) NOT NULL,
    password_hash TEXT         NOT NULL,
    role          VARCHAR(20)  NOT NULL DEFAULT 'customer'
                  CHECK (role IN ('customer', 'staff', 'admin')),
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now()
);

-- Emails are stored lower-cased by the service, so a plain unique index is
-- enough to stop duplicates, even when two sign-ups race.
CREATE UNIQUE INDEX users_email_key ON users (email);

-- Refresh tokens are stored as SHA-256 hashes only; a leaked table cannot be
-- used to log in. Each token is used once and then replaced (rotation).
CREATE TABLE refresh_tokens (
    id         BIGSERIAL   PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash CHAR(64)    NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX refresh_tokens_user_id_idx ON refresh_tokens (user_id);
