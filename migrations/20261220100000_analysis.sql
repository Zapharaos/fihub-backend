-- +goose Up
-- +goose StatementBegin

-- 1. Benchmark indices: assets flagged is_benchmark are priced by the pricing service even without transactions
ALTER TABLE "assets"
    ADD COLUMN IF NOT EXISTS "is_benchmark" boolean NOT NULL DEFAULT FALSE;

INSERT INTO "assets" ("symbol", "name", "type", "quote_currency", "price_source", "price_source_id", "country", "is_benchmark")
VALUES ('^FCHI', 'CAC 40', 'other', 'EUR', 'yahoo', '^FCHI', 'FR', TRUE),
       ('^GSPC', 'S&P 500', 'other', 'USD', 'yahoo', '^GSPC', 'US', TRUE),
       ('URTH', 'MSCI World (iShares URTH)', 'etf', 'USD', 'yahoo', 'URTH', NULL, TRUE),
       ('^STOXX50E', 'Euro Stoxx 50', 'other', 'EUR', 'yahoo', '^STOXX50E', NULL, TRUE),
       ('^STOXX', 'Stoxx Europe 600', 'other', 'EUR', 'yahoo', '^STOXX', NULL, TRUE),
       ('EEM', 'MSCI Emerging Markets (iShares EEM)', 'etf', 'USD', 'yahoo', 'EEM', NULL, TRUE),
       ('^NDX', 'Nasdaq 100', 'other', 'USD', 'yahoo', '^NDX', 'US', TRUE),
       ('BTC', 'Bitcoin', 'crypto', 'USD', 'coingecko', 'bitcoin', NULL, TRUE)
-- idempotent: an existing asset with the same symbol (e.g. a user's BTC) is only flagged
ON CONFLICT ("symbol", COALESCE("isin", '')) DO UPDATE SET "is_benchmark" = TRUE;

-- 2. Benchmark chosen by a user for an asset (default: derived from the country / type of the asset)
CREATE TABLE IF NOT EXISTS "asset_benchmarks"
(
    "user_id"            uuid        NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "asset_id"           uuid        NOT NULL REFERENCES "assets" ("id") ON DELETE CASCADE,
    "benchmark_asset_id" uuid        NOT NULL REFERENCES "assets" ("id") ON DELETE CASCADE,
    "updated_at"         timestamptz NOT NULL DEFAULT (NOW()),
    PRIMARY KEY ("user_id", "asset_id")
);

-- 3. Thresholds of the analysis rules (users without a row use the defaults)
CREATE TABLE IF NOT EXISTS "analysis_settings"
(
    "user_id"               uuid PRIMARY KEY NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "underperf_threshold"   numeric(8, 4)    NOT NULL DEFAULT 0.10,
    "overweight_threshold"  numeric(8, 4)    NOT NULL DEFAULT 0.15,
    "drawdown_threshold"    numeric(8, 4)    NOT NULL DEFAULT 0.30,
    "duplicate_correlation" numeric(8, 4)    NOT NULL DEFAULT 0.95,
    "outperf_threshold"     numeric(8, 4)    NOT NULL DEFAULT 0.15,
    "idle_cash_threshold"   numeric(8, 4)    NOT NULL DEFAULT 0.05,
    "notify_critical"       boolean          NOT NULL DEFAULT TRUE,
    "updated_at"            timestamptz      NOT NULL DEFAULT (NOW())
);

-- 4. Signals of the last evaluation of a user (replaced after each recomputation of its snapshots)
CREATE TABLE IF NOT EXISTS "analysis_signals"
(
    "id"         uuid PRIMARY KEY NOT NULL,
    "user_id"    uuid             NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "asset_id"   uuid             NULL,
    "account_id" uuid             NULL,
    "rule"       varchar(40)      NOT NULL,
    "severity"   varchar(20)      NOT NULL,
    "title_key"  varchar(100)     NOT NULL,
    "params"     jsonb            NOT NULL DEFAULT '{}',
    "signal_date" date            NOT NULL,
    "created_at" timestamptz      NOT NULL DEFAULT (NOW()),
    CONSTRAINT "analysis_signals_severity_check" CHECK ("severity" IN ('critical', 'warning', 'positive', 'info'))
);
CREATE INDEX IF NOT EXISTS "analysis_signals_user_idx" ON "analysis_signals" ("user_id", "severity");

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS "analysis_signals";
DROP TABLE IF EXISTS "analysis_settings";
DROP TABLE IF EXISTS "asset_benchmarks";
-- the seeded indices are kept (they may be used by transactions or prices), only the flag is dropped
ALTER TABLE "assets" DROP COLUMN IF EXISTS "is_benchmark";

-- +goose StatementEnd
