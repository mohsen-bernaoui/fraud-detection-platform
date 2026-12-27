-- Every payment the engine has seen. A row is written before the recent ones are counted.
CREATE TABLE history (
    payment_id   text PRIMARY KEY,
    card_token   text NOT NULL,
    device_id    text NOT NULL,
    category     text NOT NULL,
    country      text NOT NULL,
    amount_cents bigint NOT NULL,
    at           timestamptz NOT NULL,
    features     jsonb,
    score        int,
    action       text,
    reasons      jsonb,
    label        text
);
CREATE INDEX history_card ON history (card_token, at DESC);
CREATE INDEX history_device ON history (device_id, at DESC);
CREATE INDEX history_recent ON history (at DESC);

CREATE TABLE rules (
    id        text PRIMARY KEY,
    threshold bigint NOT NULL,
    points    int NOT NULL,
    enabled   boolean NOT NULL DEFAULT true,
    version   int NOT NULL DEFAULT 1
);

CREATE TABLE blocklist (
    kind  text NOT NULL,
    value text NOT NULL,
    at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, value)
);
