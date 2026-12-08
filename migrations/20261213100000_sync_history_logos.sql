-- +goose Up
-- +goose StatementBegin

-- 1. Traceability of the synchronized transactions: the run which inserted them (kept NULL for the other sources,
--    and set back to NULL when the run is deleted with its account)
ALTER TABLE "transactions"
    ADD COLUMN "sync_run_id" uuid NULL REFERENCES "sync_runs" ("id") ON DELETE SET NULL;
CREATE INDEX "transactions_sync_run_id_idx" ON "transactions" ("sync_run_id") WHERE "sync_run_id" IS NOT NULL;

-- 2. Logo of an asset (CoinGecko image, or set by an administrator); NULL: the UI shows the initials
ALTER TABLE "assets"
    ADD COLUMN "logo_url" varchar(500) NULL;

-- 3. Global history of the synchronization runs (admin list and statistics)
CREATE INDEX IF NOT EXISTS "sync_runs_created_at_idx" ON "sync_runs" ("created_at" DESC);

-- 4. Admin synchronization permissions: the front view and the API (superadmin and admin roles)
INSERT INTO "permissions" ("id", "value", "scope", "description")
VALUES ('3f8a1c52-7b9e-4d06-a1c4-5e2b9d7f0a61', 'front.admin.sync', 'front', 'Admin synchronization view'),
       ('9c4e2b71-0d5a-4f38-b6e9-2a7c1f8d3e54', 'admin.sync.read', 'admin', 'Read the synchronization runs of every user')
ON CONFLICT ("value") DO NOTHING;

INSERT INTO "role_permissions" ("role_id", "permission_id")
SELECT r."id", p."id"
FROM "roles" r
         CROSS JOIN "permissions" p
WHERE r."name" IN ('superadmin', 'admin')
  AND p."value" IN ('front.admin.sync', 'admin.sync.read')
ON CONFLICT DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DELETE FROM "permissions" WHERE "value" IN ('front.admin.sync', 'admin.sync.read');
DROP INDEX IF EXISTS "sync_runs_created_at_idx";
ALTER TABLE "assets" DROP COLUMN IF EXISTS "logo_url";
DROP INDEX IF EXISTS "transactions_sync_run_id_idx";
ALTER TABLE "transactions" DROP COLUMN IF EXISTS "sync_run_id";

-- +goose StatementEnd
