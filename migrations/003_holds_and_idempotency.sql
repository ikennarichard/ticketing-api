ALTER TABLE seats
    ADD COLUMN held_by    text,
    ADD COLUMN hold_id    uuid UNIQUE,
    ADD COLUMN held_until timestamptz;

CREATE INDEX seats_active_holds ON seats (held_until) WHERE status = 'held';

CREATE TABLE idempotency_keys (
    user_id       text        NOT NULL,
    key           text        NOT NULL,
    request_hash  text        NOT NULL,
    status        text        NOT NULL CHECK (status IN ('in_progress', 'done')),
    response_code int,
    response_body bytea,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key)
);

CREATE INDEX idempotency_keys_created_at ON idempotency_keys (created_at);
