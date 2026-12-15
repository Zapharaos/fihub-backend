-- +goose Up
-- +goose StatementBegin
-- Instance settings editable from the admin panel (key / value)
CREATE TABLE IF NOT EXISTS "app_settings"
(
    "key"        varchar(64) PRIMARY KEY NOT NULL,
    "value"      text                    NOT NULL,
    "updated_at" timestamptz             NOT NULL DEFAULT (NOW())
);

INSERT INTO permissions (id, value, scope, description)
VALUES ('6c0f7b1e-8a51-4d2b-9a43-2f1d5e7c9b10', 'admin.settings.update', 'admin', 'Update instance settings')
ON CONFLICT DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM permissions WHERE value = 'admin.settings.update';
DROP TABLE IF EXISTS "app_settings";
-- +goose StatementEnd
