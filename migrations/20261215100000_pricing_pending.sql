-- +goose Up
-- +goose StatementBegin

-- 1. Assets priced by a provider whose history must be backfilled promptly by the pricing worker (instead of
-- waiting for the daily refresh). version is bumped by every new mark so that the worker only clears the marks it
-- has processed; claimed_at is the lease of the worker processing the asset (retried once expired).
CREATE TABLE "pricing_pending"
(
    "asset_id"   uuid        NOT NULL PRIMARY KEY REFERENCES "assets" ("id") ON DELETE CASCADE,
    "version"    bigint      NOT NULL DEFAULT 1,
    "claimed_at" timestamptz NULL,
    "updated_at" timestamptz NOT NULL DEFAULT (NOW())
);
CREATE INDEX "pricing_pending_updated_idx" ON "pricing_pending" ("updated_at");

-- 2. Last successful runs of the pricing jobs (daily refresh), to catch up a missed run after a restart
CREATE TABLE "pricing_runs"
(
    "name"        varchar(50) NOT NULL PRIMARY KEY,
    "last_run_at" timestamptz NOT NULL
);

-- 3. Marking. Transactions (every write path: manual, imports, synchronization through internal/ledger) of a
-- provider priced asset whose closes do not cover their date yet: first transaction or backdated one.
CREATE FUNCTION "pricing_mark_pending_transactions"() RETURNS trigger AS
$$
BEGIN
    INSERT INTO "pricing_pending" ("asset_id")
    SELECT n."asset_id"
    FROM (SELECT "asset_id", MIN(("date" AT TIME ZONE 'UTC')::date) AS "first_date"
          FROM "new_rows" WHERE "asset_id" IS NOT NULL GROUP BY "asset_id") n
             JOIN "assets" a ON a."id" = n."asset_id"
    WHERE a."price_source" IN ('yahoo', 'coingecko')
      AND a."price_source_id" IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM "asset_prices" p WHERE p."asset_id" = n."asset_id" AND p."price_date" <= n."first_date")
    ON CONFLICT ("asset_id") DO UPDATE
        SET "version"    = "pricing_pending"."version" + 1,
            "updated_at" = NOW();
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER "transactions_pricing_pending_insert"
    AFTER INSERT ON "transactions" REFERENCING NEW TABLE AS "new_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "pricing_mark_pending_transactions"();
CREATE TRIGGER "transactions_pricing_pending_update"
    AFTER UPDATE ON "transactions" REFERENCING NEW TABLE AS "new_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "pricing_mark_pending_transactions"();

-- Assets created with, or remapped to, a provider price mapping
CREATE FUNCTION "pricing_mark_pending_asset"() RETURNS trigger AS
$$
BEGIN
    INSERT INTO "pricing_pending" ("asset_id") VALUES (NEW."id")
    ON CONFLICT ("asset_id") DO UPDATE
        SET "version"    = "pricing_pending"."version" + 1,
            "updated_at" = NOW();
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER "assets_pricing_pending_insert"
    AFTER INSERT ON "assets"
    FOR EACH ROW
    WHEN (NEW."price_source" IN ('yahoo', 'coingecko') AND NEW."price_source_id" IS NOT NULL)
EXECUTE FUNCTION "pricing_mark_pending_asset"();
CREATE TRIGGER "assets_pricing_pending_update"
    AFTER UPDATE OF "price_source", "price_source_id" ON "assets"
    FOR EACH ROW
    WHEN (NEW."price_source" IN ('yahoo', 'coingecko') AND NEW."price_source_id" IS NOT NULL
        AND (OLD."price_source" IS DISTINCT FROM NEW."price_source"
            OR OLD."price_source_id" IS DISTINCT FROM NEW."price_source_id"))
EXECUTE FUNCTION "pricing_mark_pending_asset"();

-- 4. Held provider priced assets without any close yet
INSERT INTO "pricing_pending" ("asset_id")
SELECT DISTINCT a."id"
FROM "assets" a JOIN "transactions" t ON t."asset_id" = a."id"
WHERE a."price_source" IN ('yahoo', 'coingecko') AND a."price_source_id" IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM "asset_prices" p WHERE p."asset_id" = a."id")
ON CONFLICT ("asset_id") DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TRIGGER IF EXISTS "assets_pricing_pending_update" ON "assets";
DROP TRIGGER IF EXISTS "assets_pricing_pending_insert" ON "assets";
DROP TRIGGER IF EXISTS "transactions_pricing_pending_update" ON "transactions";
DROP TRIGGER IF EXISTS "transactions_pricing_pending_insert" ON "transactions";
DROP FUNCTION IF EXISTS "pricing_mark_pending_asset"();
DROP FUNCTION IF EXISTS "pricing_mark_pending_transactions"();
DROP TABLE IF EXISTS "pricing_runs";
DROP TABLE IF EXISTS "pricing_pending";

-- +goose StatementEnd
