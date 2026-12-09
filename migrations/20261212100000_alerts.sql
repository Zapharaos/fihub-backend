-- +goose Up
-- +goose StatementBegin

-- Alert preferences of the user (evaluated by the portfolio service, delivered as in-app notifications)
-- Daily move (percent, absolute value) above which a position or the whole portfolio raises an alert
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "alert_move_threshold" numeric(6, 2) NOT NULL DEFAULT 5
    CONSTRAINT "users_alert_move_threshold_check" CHECK ("alert_move_threshold" > 0 AND "alert_move_threshold" <= 100);
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "alert_strong_move" boolean NOT NULL DEFAULT true;
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "alert_sync_broken" boolean NOT NULL DEFAULT true;
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "alert_missing_price" boolean NOT NULL DEFAULT true;
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "alert_consent_expiring" boolean NOT NULL DEFAULT true;

-- Alerts already emitted: at most one alert per (kind, target, day) and user
CREATE TABLE IF NOT EXISTS "alerts_sent"
(
    "user_id"    uuid         NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "kind"       varchar(30)  NOT NULL,
    "target"     varchar(100) NOT NULL,
    "alert_date" date         NOT NULL,
    "created_at" timestamptz  NOT NULL DEFAULT (NOW()),
    PRIMARY KEY ("user_id", "kind", "target", "alert_date")
);
CREATE INDEX IF NOT EXISTS "alerts_sent_date_idx" ON "alerts_sent" ("alert_date");

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS "alerts_sent";
ALTER TABLE "users" DROP COLUMN IF EXISTS "alert_consent_expiring";
ALTER TABLE "users" DROP COLUMN IF EXISTS "alert_missing_price";
ALTER TABLE "users" DROP COLUMN IF EXISTS "alert_sync_broken";
ALTER TABLE "users" DROP COLUMN IF EXISTS "alert_strong_move";
ALTER TABLE "users" DROP COLUMN IF EXISTS "alert_move_threshold";
-- +goose StatementEnd
