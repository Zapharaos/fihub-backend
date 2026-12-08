-- +goose Up
-- +goose StatementBegin

-- Profile (names) and preferences (analysis currency, amounts privacy) of the user
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "first_name" varchar(100) NOT NULL DEFAULT '';
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "last_name" varchar(100) NOT NULL DEFAULT '';
-- Currency all the amounts of the statistics are converted into (daily rate of each transaction)
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "analysis_currency" varchar(10) NOT NULL DEFAULT 'EUR';
-- When true, the UI replaces every amount by asterisks
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "hide_amounts" boolean NOT NULL DEFAULT false;

-- Profile picture (single image per user, replaced on each upload)
CREATE TABLE IF NOT EXISTS "user_avatars"
(
    "user_id"    uuid PRIMARY KEY NOT NULL,
    "mime_type"  varchar(50)      NOT NULL,
    "data"       bytea            NOT NULL,
    "updated_at" timestamptz      NOT NULL DEFAULT (NOW()),
    FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS "user_avatars";
ALTER TABLE "users" DROP COLUMN IF EXISTS "hide_amounts";
ALTER TABLE "users" DROP COLUMN IF EXISTS "analysis_currency";
ALTER TABLE "users" DROP COLUMN IF EXISTS "last_name";
ALTER TABLE "users" DROP COLUMN IF EXISTS "first_name";
-- +goose StatementEnd
