-- +goose Up
-- +goose StatementBegin
-- historical transactions added for depth: listed and analysed, but left out of the computed balances
ALTER TABLE "transactions" ADD COLUMN IF NOT EXISTS "exclude_from_balance" boolean NOT NULL DEFAULT false;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE "transactions" DROP COLUMN IF EXISTS "exclude_from_balance";
-- +goose StatementEnd
