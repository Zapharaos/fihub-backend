-- +goose Up
-- Date display format chosen by the user (auto = follow the language)
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "date_format" varchar(8) NOT NULL DEFAULT 'auto'
    CONSTRAINT "users_date_format_check" CHECK ("date_format" IN ('auto', 'dmy', 'mdy', 'ymd', 'long'));

-- +goose Down
ALTER TABLE "users" DROP COLUMN IF EXISTS "date_format";
