-- +goose Up
-- +goose StatementBegin
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "recap_yearly" boolean NOT NULL DEFAULT false;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE "users" DROP COLUMN IF EXISTS "recap_yearly";
-- +goose StatementEnd
