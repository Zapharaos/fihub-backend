-- +goose Up
-- +goose StatementBegin

-- Audit trail : authentication events (login, logout, password...) and meaningful actions
-- (administration, transactions, imports...). A user deletion keeps its events (user_id is nulled).
CREATE TABLE IF NOT EXISTS "audit_events"
(
    "id"            uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"       uuid,
    "email_hash"    varchar(64)      NOT NULL DEFAULT '',
    "event_type"    varchar(64)      NOT NULL,
    "resource_type" varchar(64)      NOT NULL DEFAULT '',
    "resource_id"   varchar(64)      NOT NULL DEFAULT '',
    "status"        varchar(16)      NOT NULL DEFAULT 'success',
    "ip_address"    varchar(64)      NOT NULL DEFAULT '',
    "user_agent"    varchar(512)     NOT NULL DEFAULT '',
    "country_code"  varchar(2)       NOT NULL DEFAULT '',
    "metadata"      jsonb            NOT NULL DEFAULT '{}',
    "occurred_at"   timestamptz      NOT NULL DEFAULT (NOW()),
    FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS "audit_events_occurred_at_idx" ON "audit_events" ("occurred_at" DESC);
CREATE INDEX IF NOT EXISTS "audit_events_user_id_idx" ON "audit_events" ("user_id", "occurred_at" DESC);
CREATE INDEX IF NOT EXISTS "audit_events_type_idx" ON "audit_events" ("event_type", "occurred_at" DESC);

-- Audit permissions : the front view and the API (superadmin and admin roles)
INSERT INTO "permissions" ("id", "value", "scope", "description")
VALUES ('6d1e4b7a-2f3c-4a58-9b0e-7c5a1d9e3f40', 'front.admin.audit', 'front', 'Admin audit view'),
       ('b2c8f5e1-4d6a-4e07-8a39-1f0d7b3c9a52', 'admin.audit.list', 'admin', 'List audit events')
ON CONFLICT ("value") DO NOTHING;

INSERT INTO "role_permissions" ("role_id", "permission_id")
SELECT r."id", p."id"
FROM "roles" r
         CROSS JOIN "permissions" p
WHERE r."name" IN ('superadmin', 'admin')
  AND p."value" IN ('front.admin.audit', 'admin.audit.list')
ON CONFLICT DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM "permissions" WHERE "value" IN ('front.admin.audit', 'admin.audit.list');
DROP TABLE IF EXISTS "audit_events";
-- +goose StatementEnd
