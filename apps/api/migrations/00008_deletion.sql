-- +goose Up
-- One row per completed deletion on request. It holds no selector value, no
-- hash of one and no visitor id; the key id has no foreign key because the
-- row outlives the key.
CREATE TABLE deletion_log (
    id           char(26) PRIMARY KEY,
    api_key_id   uuid NULL,
    kind         text NOT NULL,
    actor        text NOT NULL,
    follow_nonce boolean NOT NULL DEFAULT false,
    counts       jsonb NOT NULL,
    request_id   text NULL,
    created_at   timestamptz NOT NULL
);
CREATE INDEX deletion_log_created_idx ON deletion_log (created_at);
-- +goose Down
DROP TABLE deletion_log;
