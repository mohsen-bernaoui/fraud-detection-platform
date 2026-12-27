-- +goose Up
CREATE TABLE analysts (
    username      text PRIMARY KEY,
    password_hash text NOT NULL,
    role          text NOT NULL CHECK (role IN ('analyst', 'admin'))
);

-- This service's own copy of every scored payment, built from events.
CREATE TABLE payments (
    id           text PRIMARY KEY,
    merchant_id  text NOT NULL,
    category     text NOT NULL,
    card_token   text NOT NULL,
    card_last4   text NOT NULL,
    device_id    text NOT NULL,
    country      text NOT NULL,
    amount_cents bigint NOT NULL,
    at           timestamptz NOT NULL,
    action       text NOT NULL CHECK (action IN ('approve', 'review', 'decline')),
    score        int NOT NULL,
    reasons      jsonb NOT NULL
);
CREATE INDEX payments_at ON payments (at DESC);
CREATE INDEX payments_card ON payments (card_token, at DESC);
CREATE INDEX payments_device ON payments (device_id, at DESC);

CREATE TABLE cases (
    payment_id  text PRIMARY KEY REFERENCES payments (id),
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'fraud', 'legitimate')),
    version     int NOT NULL DEFAULT 1,
    opened_at   timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    resolved_by text REFERENCES analysts (username)
);
CREATE INDEX cases_status ON cases (status, opened_at DESC);

CREATE TABLE outbox (
    id          bigserial PRIMARY KEY,
    routing_key text NOT NULL,
    payload     jsonb NOT NULL,
    headers     jsonb NOT NULL
);
