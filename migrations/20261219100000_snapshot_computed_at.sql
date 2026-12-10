-- +goose Up
-- Time of the computation of a snapshot (the "up to date" time shown with the last day)
ALTER TABLE "account_snapshots" ADD COLUMN "computed_at" timestamptz NOT NULL DEFAULT (NOW());

-- +goose Down
ALTER TABLE "account_snapshots" DROP COLUMN IF EXISTS "computed_at";
