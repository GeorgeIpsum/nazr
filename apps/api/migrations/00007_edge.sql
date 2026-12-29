-- +goose Up
ALTER TABLE events ADD COLUMN edge_trusted boolean NULL;
ALTER TABLE events ADD COLUMN client_port integer NULL;
ALTER TABLE events ADD COLUMN edge_tls text NULL;
ALTER TABLE widget_reports ADD COLUMN edge_trusted boolean NULL;
ALTER TABLE widget_reports ADD COLUMN client_port integer NULL;
-- +goose Down
ALTER TABLE widget_reports DROP COLUMN client_port;
ALTER TABLE widget_reports DROP COLUMN edge_trusted;
ALTER TABLE events DROP COLUMN edge_tls;
ALTER TABLE events DROP COLUMN client_port;
ALTER TABLE events DROP COLUMN edge_trusted;
