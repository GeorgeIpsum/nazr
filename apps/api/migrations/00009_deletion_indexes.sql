-- +goose NO TRANSACTION
-- +goose Up
-- Built concurrently, so writes to the tables go on during the build. An
-- interrupted concurrent build leaves an invalid index that IF NOT EXISTS
-- would keep, so each index is dropped before it is built.
DROP INDEX CONCURRENTLY IF EXISTS widget_visitors_api_key_idx;
CREATE INDEX CONCURRENTLY widget_visitors_api_key_idx ON widget_visitors (api_key_id);
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_visitor_idx;
CREATE INDEX CONCURRENTLY widget_reports_visitor_idx ON widget_reports (visitor_id) WHERE visitor_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_device_hash_idx;
CREATE INDEX CONCURRENTLY widget_reports_device_hash_idx ON widget_reports (api_key_id, device_hash) WHERE device_hash IS NOT NULL;
-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_device_hash_idx;
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_visitor_idx;
DROP INDEX CONCURRENTLY IF EXISTS widget_visitors_api_key_idx;
