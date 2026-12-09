-- +goose Up
-- +goose StatementBegin

-- 1. Accounts: French wrappers (PEA, PEA-PME, CTO, life insurance, PER, savings) and their settings
ALTER TABLE "accounts" DROP CONSTRAINT IF EXISTS "accounts_type_check";
ALTER TABLE "accounts"
    ADD CONSTRAINT "accounts_type_check" CHECK ("type" IN ('bank', 'brokerage', 'exchange', 'wallet', 'other',
                                                           'pea', 'pea_pme', 'cto', 'assurance_vie', 'per', 'savings')),
    -- Opening date (PEA 5 years rule, life insurance seniority)
    ADD COLUMN "opened_at"  date    NULL,
    -- When true, the external flows are the deposits and withdrawals and the cash is valued
    ADD COLUMN "track_cash" boolean NOT NULL DEFAULT FALSE;

-- 2. Assets: quotation and price mapping
ALTER TABLE "assets"
    ADD COLUMN "quote_currency"  varchar(10)  NULL,
    ADD COLUMN "exchange"        varchar(50)  NULL,
    ADD COLUMN "price_source"    varchar(20)  NOT NULL DEFAULT 'none',
    ADD COLUMN "price_source_id" varchar(100) NULL,
    ADD COLUMN "last_price_date" date         NULL,
    ADD CONSTRAINT "assets_price_source_check" CHECK ("price_source" IN ('yahoo', 'coingecko', 'manual', 'none'));

-- 3. Daily closes of the assets (cache of the providers, or prices entered by the users for the manual assets).
-- Days without quotation hold the last known close.
CREATE TABLE "asset_prices"
(
    "asset_id"   uuid            NOT NULL REFERENCES "assets" ("id") ON DELETE CASCADE,
    "price_date" date            NOT NULL,
    "close"      numeric(28, 10) NOT NULL,
    "currency"   varchar(10)     NOT NULL,
    "source"     varchar(20)     NOT NULL,
    "created_at" timestamptz     NOT NULL DEFAULT (NOW()),
    PRIMARY KEY ("asset_id", "price_date"),
    CONSTRAINT "asset_prices_close_check" CHECK ("close" >= 0)
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS "asset_prices";
ALTER TABLE "assets"
    DROP CONSTRAINT IF EXISTS "assets_price_source_check",
    DROP COLUMN IF EXISTS "last_price_date",
    DROP COLUMN IF EXISTS "price_source_id",
    DROP COLUMN IF EXISTS "price_source",
    DROP COLUMN IF EXISTS "exchange",
    DROP COLUMN IF EXISTS "quote_currency";
-- Accounts of the new types fall back to the generic types
UPDATE "accounts" SET "type" = 'brokerage' WHERE "type" IN ('pea', 'pea_pme', 'cto', 'assurance_vie', 'per');
UPDATE "accounts" SET "type" = 'bank' WHERE "type" = 'savings';
ALTER TABLE "accounts"
    DROP CONSTRAINT IF EXISTS "accounts_type_check",
    DROP COLUMN IF EXISTS "track_cash",
    DROP COLUMN IF EXISTS "opened_at";
ALTER TABLE "accounts"
    ADD CONSTRAINT "accounts_type_check" CHECK ("type" IN ('bank', 'brokerage', 'exchange', 'wallet', 'other'));

-- +goose StatementEnd
