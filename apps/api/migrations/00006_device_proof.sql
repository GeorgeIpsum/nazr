-- +goose Up
CREATE TABLE widget_visitors (
    id          char(26) PRIMARY KEY,
    api_key_id  uuid NOT NULL REFERENCES api_keys (id) ON DELETE CASCADE,
    first_seen  timestamptz NOT NULL,
    last_seen   timestamptz NOT NULL,
    token_count bigint NOT NULL DEFAULT 0
);
CREATE INDEX widget_visitors_last_seen_idx ON widget_visitors (last_seen);
CREATE TABLE widget_visitor_hashes (
    api_key_id  uuid NOT NULL REFERENCES api_keys (id) ON DELETE CASCADE,
    visitor_id  char(26) NOT NULL REFERENCES widget_visitors (id) ON DELETE CASCADE,
    device_hash text NOT NULL,
    first_seen  timestamptz NOT NULL,
    last_seen   timestamptz NOT NULL,
    PRIMARY KEY (visitor_id, device_hash)
);
CREATE INDEX widget_visitor_hashes_key_hash_idx ON widget_visitor_hashes (api_key_id, device_hash, last_seen DESC);
ALTER TABLE widget_reports
    ADD COLUMN device_hash text NULL,
    ADD COLUMN visitor_id char(26) NULL,
    ADD COLUMN visitor_source text NULL,
    ADD COLUMN bind text NULL;
-- +goose Down
ALTER TABLE widget_reports
    DROP COLUMN bind,
    DROP COLUMN visitor_source,
    DROP COLUMN visitor_id,
    DROP COLUMN device_hash;
DROP TABLE widget_visitor_hashes;
DROP TABLE widget_visitors;
