-- +goose Up
-- +goose StatementBegin

-- 1. Accounts: a user can hold several accounts at the same provider (broker)
CREATE TABLE "accounts"
(
    "id"           uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"      uuid             NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "broker_id"    uuid             NOT NULL REFERENCES "brokers" ("id") ON DELETE CASCADE,
    "name"         varchar(100)     NOT NULL CHECK (char_length("name") >= 1),
    "type"         varchar(20)      NOT NULL DEFAULT 'brokerage',
    "currency"     varchar(10)      NOT NULL DEFAULT 'EUR',
    "external_ref" varchar(200)     NULL,
    "archived"     boolean          NOT NULL DEFAULT FALSE,
    "created_at"   timestamptz      NOT NULL DEFAULT (NOW()),
    "updated_at"   timestamptz      NOT NULL DEFAULT (NOW()),
    CONSTRAINT "accounts_type_check" CHECK ("type" IN ('bank', 'brokerage', 'exchange', 'wallet', 'other')),
    CONSTRAINT "accounts_user_name_key" UNIQUE ("user_id", "name")
);
CREATE INDEX "accounts_user_id_idx" ON "accounts" ("user_id");
CREATE INDEX "accounts_broker_id_idx" ON "accounts" ("broker_id");

-- Backfill: one account per (user, broker) pair found in user_brokers or in transactions,
-- named after the broker, type deduced from the broker name
INSERT INTO "accounts" ("user_id", "broker_id", "name", "type")
SELECT pairs."user_id",
       pairs."broker_id",
       b."name",
       CASE
           WHEN lower(b."name") ~ '(binance|kraken|coinbase)' THEN 'exchange'
           WHEN lower(b."name") ~ 'ledger' THEN 'wallet'
           ELSE 'brokerage'
           END
FROM (SELECT "user_id", "broker_id" FROM "user_brokers"
      UNION
      SELECT DISTINCT "user_id", "broker_id" FROM "transactions") AS pairs
         JOIN "brokers" b ON b."id" = pairs."broker_id";

-- 2. Imports (a row is a pending preview until committed_at is set)
CREATE TABLE "imports"
(
    "id"           uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"      uuid             NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "account_id"   uuid             NOT NULL REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "filename"     varchar(255)     NOT NULL,
    "preset"       varchar(50)      NOT NULL,
    "format"       varchar(10)      NOT NULL,
    "preview"      jsonb            NULL,
    "imported"     integer          NOT NULL DEFAULT 0,
    "skipped"      integer          NOT NULL DEFAULT 0,
    "duplicates"   integer          NOT NULL DEFAULT 0,
    "errors"       integer          NOT NULL DEFAULT 0,
    "assets_created" integer        NOT NULL DEFAULT 0,
    "expires_at"   timestamptz      NOT NULL,
    "committed_at" timestamptz      NULL,
    "created_at"   timestamptz      NOT NULL DEFAULT (NOW())
);
CREATE INDEX "imports_user_id_created_at_idx" ON "imports" ("user_id", "created_at" DESC);

-- 3. Transactions belong to an account (broker_id stays, denormalized from the account)
ALTER TABLE "transactions"
    ADD COLUMN "account_id" uuid NULL,
    ADD COLUMN "import_id"  uuid NULL;

UPDATE "transactions" t
SET "account_id" = a."id"
FROM "accounts" a
WHERE a."user_id" = t."user_id"
  AND a."broker_id" = t."broker_id";

ALTER TABLE "transactions"
    ALTER COLUMN "account_id" SET NOT NULL,
    ADD CONSTRAINT "transactions_account_id_fkey"
        FOREIGN KEY ("account_id") REFERENCES "accounts" ("id") ON DELETE CASCADE,
    ADD CONSTRAINT "transactions_import_id_fkey"
        FOREIGN KEY ("import_id") REFERENCES "imports" ("id") ON DELETE SET NULL;

DROP INDEX IF EXISTS "transactions_user_broker_external_id_key";
CREATE UNIQUE INDEX "transactions_account_external_id_key"
    ON "transactions" ("account_id", "external_id")
    WHERE "external_id" IS NOT NULL;
CREATE INDEX "transactions_account_id_idx" ON "transactions" ("account_id");
CREATE INDEX "transactions_import_id_idx" ON "transactions" ("import_id") WHERE "import_id" IS NOT NULL;

-- 4. Encrypted account credentials (envelope encryption, see internal/crypto)
CREATE TABLE "account_credentials"
(
    "account_id"        uuid PRIMARY KEY NOT NULL REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "kind"              varchar(20)      NOT NULL,
    "encrypted_payload" bytea            NOT NULL,
    "payload_nonce"     bytea            NOT NULL,
    "encrypted_dek"     bytea            NOT NULL,
    "dek_nonce"         bytea            NOT NULL,
    "key_version"       integer          NOT NULL,
    "hint"              varchar(20)      NOT NULL,
    "created_at"        timestamptz      NOT NULL DEFAULT (NOW()),
    "updated_at"        timestamptz      NOT NULL DEFAULT (NOW()),
    CONSTRAINT "account_credentials_kind_check" CHECK ("kind" IN ('api_key'))
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE "account_credentials";

DROP INDEX IF EXISTS "transactions_import_id_idx";
DROP INDEX IF EXISTS "transactions_account_id_idx";
DROP INDEX IF EXISTS "transactions_account_external_id_key";

-- Restore the phase 0 uniqueness; external ids duplicated across accounts of the same broker are cleared
UPDATE "transactions" t
SET "external_id" = NULL
WHERE t."external_id" IS NOT NULL
  AND EXISTS (SELECT 1
              FROM "transactions" o
              WHERE o."user_id" = t."user_id"
                AND o."broker_id" = t."broker_id"
                AND o."external_id" = t."external_id"
                AND o."id" < t."id");
CREATE UNIQUE INDEX "transactions_user_broker_external_id_key"
    ON "transactions" ("user_id", "broker_id", "external_id")
    WHERE "external_id" IS NOT NULL;

ALTER TABLE "transactions"
    DROP CONSTRAINT IF EXISTS "transactions_import_id_fkey",
    DROP CONSTRAINT IF EXISTS "transactions_account_id_fkey",
    DROP COLUMN "import_id",
    DROP COLUMN "account_id";

DROP TABLE "imports";

-- Keep the (user, broker) links of accounts created after the migration
INSERT INTO "user_brokers" ("user_id", "broker_id")
SELECT DISTINCT "user_id", "broker_id"
FROM "accounts"
ON CONFLICT DO NOTHING;

DROP TABLE "accounts";

-- +goose StatementEnd
