-- +goose Up
-- +goose StatementBegin

-- Country of the session (ISO 3166-1 alpha-2, resolved from the IP address at login, empty when unknown)
ALTER TABLE "user_sessions" ADD COLUMN IF NOT EXISTS "country_code" varchar(2) NOT NULL DEFAULT '';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE "user_sessions" DROP COLUMN IF EXISTS "country_code";
-- +goose StatementEnd
