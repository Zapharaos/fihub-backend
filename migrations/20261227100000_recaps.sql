-- +goose Up
-- +goose StatementBegin

-- Periodic portfolio recaps (opt-in), built by the portfolio service and delivered as notifications
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "recap_daily" boolean NOT NULL DEFAULT false;
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "recap_weekly" boolean NOT NULL DEFAULT false;
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "recap_monthly" boolean NOT NULL DEFAULT false;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE "users" DROP COLUMN IF EXISTS "recap_monthly";
ALTER TABLE "users" DROP COLUMN IF EXISTS "recap_weekly";
ALTER TABLE "users" DROP COLUMN IF EXISTS "recap_daily";
-- +goose StatementEnd
