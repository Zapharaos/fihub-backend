-- +goose Up
-- +goose StatementBegin

-- 1. Dates are instants stored in UTC (existing naive values are interpreted as UTC)
ALTER TABLE "transactions"
    ALTER COLUMN "date" TYPE timestamptz USING "date" AT TIME ZONE 'UTC';

-- 1b. The previous UI sent "date only" entries as local midnight (Europe/Paris), e.g. 2024-12-01T23:00Z
--     for 2024-12-02. The new convention is midnight UTC of the chosen day: normalise those rows so
--     they keep their calendar day.
UPDATE "transactions"
SET "date" = (("date" AT TIME ZONE 'Europe/Paris')::date)::timestamp AT TIME ZONE 'UTC'
WHERE ("date" AT TIME ZONE 'Europe/Paris')::time = '00:00:00';

-- 2. Assets catalog
CREATE TABLE "assets"
(
    "id"         uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "symbol"     varchar(100)     NOT NULL,
    "name"       varchar(255)     NOT NULL,
    "type"       varchar(20)      NOT NULL DEFAULT 'other',
    "isin"       varchar(12)      NULL CHECK ("isin" IS NULL OR char_length("isin") = 12),
    "created_at" timestamptz      NOT NULL DEFAULT (NOW()),
    "updated_at" timestamptz      NOT NULL DEFAULT (NOW()),
    CONSTRAINT "assets_type_check"
        CHECK ("type" IN ('crypto', 'stock', 'etf', 'fund', 'bond', 'cash', 'other'))
);

-- symbol is unique together with isin (a missing isin counts as one value)
CREATE UNIQUE INDEX "assets_symbol_isin_key" ON "assets" ("symbol", COALESCE("isin", ''));
CREATE UNIQUE INDEX "assets_isin_key" ON "assets" ("isin") WHERE "isin" IS NOT NULL;

-- Backfill: one asset of type "other" per distinct legacy transactions.asset value
INSERT INTO "assets" ("symbol", "name", "type")
SELECT DISTINCT t."asset", t."asset", 'other'
FROM "transactions" t;

ALTER TABLE "transactions"
    ADD COLUMN "asset_id" uuid NULL;

UPDATE "transactions" t
SET "asset_id" = a."id"
FROM "assets" a
WHERE a."symbol" = t."asset"
  AND a."isin" IS NULL;

ALTER TABLE "transactions"
    ALTER COLUMN "asset_id" SET NOT NULL,
    ADD CONSTRAINT "transactions_asset_id_fkey"
        FOREIGN KEY ("asset_id") REFERENCES "assets" ("id") ON DELETE RESTRICT,
    DROP COLUMN "asset";

-- 3. Currencies, source, external id, notes, audit timestamps
ALTER TABLE "transactions"
    ADD COLUMN "currency"     varchar(10)  NOT NULL DEFAULT 'EUR',
    ADD COLUMN "fee_currency" varchar(10)  NULL,
    ADD COLUMN "source"       varchar(20)  NOT NULL DEFAULT 'manual',
    ADD COLUMN "external_id"  varchar(255) NULL,
    ADD COLUMN "notes"        varchar(500) NULL,
    ADD COLUMN "created_at"   timestamptz  NOT NULL DEFAULT (NOW()),
    ADD COLUMN "updated_at"   timestamptz  NOT NULL DEFAULT (NOW());

UPDATE "transactions"
SET "fee_currency" = "currency";

ALTER TABLE "transactions"
    ALTER COLUMN "fee_currency" SET NOT NULL,
    ADD CONSTRAINT "transactions_source_check" CHECK ("source" IN ('manual', 'csv', 'api'));

-- 4. Indexes
CREATE UNIQUE INDEX "transactions_user_broker_external_id_key"
    ON "transactions" ("user_id", "broker_id", "external_id")
    WHERE "external_id" IS NOT NULL;
CREATE INDEX "transactions_user_id_date_idx" ON "transactions" ("user_id", "date" DESC);
CREATE INDEX "transactions_broker_id_idx" ON "transactions" ("broker_id");
CREATE INDEX "transactions_asset_id_idx" ON "transactions" ("asset_id");

-- 5. Asset administration permissions
INSERT INTO "permissions" ("id", "value", "scope", "description")
VALUES ('5f0b8a52-6c1e-4f43-9d2a-0f6a3c9b7e11', 'admin.assets.update', 'admin', 'Update asset'),
       ('8a3d2c41-1b7e-4e0f-a5c9-3e2b6d4f8a22', 'admin.assets.delete', 'admin', 'Delete asset')
ON CONFLICT ("value") DO NOTHING;

INSERT INTO "role_permissions" ("role_id", "permission_id")
SELECT r."id", p."id"
FROM "roles" r
         CROSS JOIN "permissions" p
WHERE r."name" IN ('superadmin', 'admin')
  AND p."value" IN ('admin.assets.update', 'admin.assets.delete')
ON CONFLICT DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- 5. Permissions (role_permissions rows cascade)
DELETE FROM "permissions"
WHERE "value" IN ('admin.assets.update', 'admin.assets.delete');

-- 4. Indexes
DROP INDEX IF EXISTS "transactions_asset_id_idx";
DROP INDEX IF EXISTS "transactions_broker_id_idx";
DROP INDEX IF EXISTS "transactions_user_id_date_idx";
DROP INDEX IF EXISTS "transactions_user_broker_external_id_key";

-- 3. New columns (currency, source, external id, notes and audit timestamps are lost)
ALTER TABLE "transactions"
    DROP CONSTRAINT IF EXISTS "transactions_source_check",
    DROP COLUMN "updated_at",
    DROP COLUMN "created_at",
    DROP COLUMN "notes",
    DROP COLUMN "external_id",
    DROP COLUMN "source",
    DROP COLUMN "fee_currency",
    DROP COLUMN "currency";

-- 2. Restore the legacy asset column from the asset symbol
ALTER TABLE "transactions"
    ADD COLUMN "asset" varchar(100) NULL;

UPDATE "transactions" t
SET "asset" = a."symbol"
FROM "assets" a
WHERE a."id" = t."asset_id";

ALTER TABLE "transactions"
    ALTER COLUMN "asset" SET NOT NULL,
    DROP CONSTRAINT IF EXISTS "transactions_asset_id_fkey",
    DROP COLUMN "asset_id";

DROP TABLE "assets";

-- 1b. Restore the previous convention for date-only entries (midnight Europe/Paris)
UPDATE "transactions"
SET "date" = (("date" AT TIME ZONE 'UTC')::date)::timestamp AT TIME ZONE 'Europe/Paris'
WHERE ("date" AT TIME ZONE 'UTC')::time = '00:00:00';

-- 1. Back to naive timestamps expressed in UTC
ALTER TABLE "transactions"
    ALTER COLUMN "date" TYPE timestamp USING "date" AT TIME ZONE 'UTC';

-- +goose StatementEnd
