-- +goose Up
-- +goose StatementBegin

-- In-app notifications. "type" identifies the event (translated by the client), "data" carries its parameters.
CREATE TABLE IF NOT EXISTS "notifications"
(
    "id"         uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"    uuid             NOT NULL,
    "type"       varchar(50)      NOT NULL,
    "data"       jsonb            NOT NULL DEFAULT '{}'::jsonb,
    "read_at"    timestamptz,
    "created_at" timestamptz      NOT NULL DEFAULT (NOW()),
    FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS "notifications_user_created_idx" ON "notifications" ("user_id", "created_at" DESC);
CREATE INDEX IF NOT EXISTS "notifications_user_unread_idx" ON "notifications" ("user_id") WHERE "read_at" IS NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS "notifications";
-- +goose StatementEnd
