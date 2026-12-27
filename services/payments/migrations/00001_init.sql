-- +goose Up
-- IF NOT EXISTS: YugabyteDB keeps tables made by a transaction that rolled back, so an
-- interrupted migration has to be able to run again.
CREATE TABLE IF NOT EXISTS payments (
    id              text PRIMARY KEY,
    merchant_id     text NOT NULL,
    idempotency_key text NOT NULL,
    request_hash    bytea NOT NULL,
    card_token      text NOT NULL,
    card_last4      text NOT NULL,
    device_id       text NOT NULL,
    category        text NOT NULL,
    country         text NOT NULL,
    amount_cents    bigint NOT NULL CHECK (amount_cents > 0),
    created_at      timestamptz NOT NULL,
    -- Empty until the engine has answered.
    action          text CHECK (action IN ('approve', 'review', 'decline')),
    score           int,
    reasons         jsonb,
    UNIQUE (merchant_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS outbox (
    id          bigserial PRIMARY KEY,
    routing_key text NOT NULL,
    payload     jsonb NOT NULL,
    headers     jsonb NOT NULL
);
