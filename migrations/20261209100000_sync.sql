-- +goose Up
-- +goose StatementBegin

-- 1. Synchronization settings of an account (sync_config only holds public data: addresses, chains)
ALTER TABLE "accounts"
    ADD COLUMN "sync_provider" varchar(30) NULL,
    ADD COLUMN "sync_config"   jsonb       NOT NULL DEFAULT '{}',
    ADD COLUMN "auto_sync"     boolean     NOT NULL DEFAULT FALSE;
CREATE INDEX "accounts_auto_sync_idx" ON "accounts" ("id") WHERE "auto_sync" AND "sync_provider" IS NOT NULL;

-- 2. Synchronization state of an account
CREATE TABLE "sync_state"
(
    "account_id"      uuid PRIMARY KEY NOT NULL REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "last_success_at" timestamptz      NULL,
    "cursor"          text             NULL,
    "last_error_code" varchar(50)      NULL,
    "updated_at"      timestamptz      NOT NULL DEFAULT (NOW())
);

-- 3. Synchronization runs: a Postgres job queue (claimed with FOR UPDATE SKIP LOCKED)
CREATE TABLE "sync_runs"
(
    "id"              uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "account_id"      uuid             NOT NULL REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "status"          varchar(10)      NOT NULL DEFAULT 'queued',
    "trigger"         varchar(10)      NOT NULL,
    "started_at"      timestamptz      NULL,
    "finished_at"     timestamptz      NULL,
    "imported"        integer          NOT NULL DEFAULT 0,
    "duplicates"      integer          NOT NULL DEFAULT 0,
    "error_code"      varchar(50)      NULL,
    "error_detail"    varchar(500)     NULL,
    "attempt"         integer          NOT NULL DEFAULT 0,
    "next_attempt_at" timestamptz      NOT NULL DEFAULT (NOW()),
    "created_at"      timestamptz      NOT NULL DEFAULT (NOW()),
    CONSTRAINT "sync_runs_status_check" CHECK ("status" IN ('queued', 'running', 'success', 'error')),
    CONSTRAINT "sync_runs_trigger_check" CHECK ("trigger" IN ('manual', 'schedule'))
);
-- A single active run per account
CREATE UNIQUE INDEX "sync_runs_account_active_key" ON "sync_runs" ("account_id") WHERE "status" IN ('queued', 'running');
CREATE INDEX "sync_runs_queue_idx" ON "sync_runs" ("next_attempt_at") WHERE "status" = 'queued';
CREATE INDEX "sync_runs_account_created_at_idx" ON "sync_runs" ("account_id", "created_at" DESC);

-- 4. Balances reported by the providers: one row per change (the latest row per asset is the current balance)
CREATE TABLE "account_balances"
(
    "id"         uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "account_id" uuid             NOT NULL REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "asset_id"   uuid             NOT NULL REFERENCES "assets" ("id") ON DELETE CASCADE,
    "quantity"   numeric          NOT NULL,
    "as_of"      timestamptz      NOT NULL,
    "source"     varchar(30)      NOT NULL,
    "created_at" timestamptz      NOT NULL DEFAULT (NOW())
);
CREATE INDEX "account_balances_latest_idx" ON "account_balances" ("account_id", "asset_id", "as_of" DESC, "created_at" DESC);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE "account_balances";
DROP TABLE "sync_runs";
DROP TABLE "sync_state";
DROP INDEX IF EXISTS "accounts_auto_sync_idx";
ALTER TABLE "accounts"
    DROP COLUMN "auto_sync",
    DROP COLUMN "sync_config",
    DROP COLUMN "sync_provider";

-- +goose StatementEnd
