-- +goose Up
-- +goose StatementBegin

-- 1. Application settings set by the administrators (the "email" key overrides the EMAIL_* / SENDGRID_* / BREVO_* env)
CREATE TABLE IF NOT EXISTS "app_settings"
(
    "key"        varchar(100) PRIMARY KEY NOT NULL,
    "value"      jsonb                    NOT NULL,
    "updated_at" timestamptz              NOT NULL DEFAULT now()
);

-- 2. External notification channels of a user (the url is encrypted in config, bound to the channel id)
CREATE TABLE "notification_channels"
(
    "id"         uuid PRIMARY KEY NOT NULL,
    "user_id"    uuid             NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "type"       varchar(20)      NOT NULL CHECK ("type" IN ('email', 'discord', 'slack', 'webhook')),
    "name"       varchar(100)     NOT NULL,
    "config"     jsonb            NULL,
    "username"   varchar(100)     NOT NULL DEFAULT '',
    "avatar_url" varchar(500)     NOT NULL DEFAULT '',
    "icon_url"   varchar(500)     NOT NULL DEFAULT '',
    "enabled"    boolean          NOT NULL DEFAULT true,
    "created_at" timestamptz      NOT NULL DEFAULT now()
);
CREATE INDEX "notification_channels_user_id_idx" ON "notification_channels" ("user_id");

-- 3. Routing rules: the most specific scope wins (event > category > global), no rule means disabled
CREATE TABLE "notification_rules"
(
    "user_id"    uuid         NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "scope_kind" varchar(20)  NOT NULL CHECK ("scope_kind" IN ('global', 'category', 'event')),
    "scope_key"  varchar(100) NOT NULL DEFAULT '',
    "channel_id" uuid         NOT NULL REFERENCES "notification_channels" ("id") ON DELETE CASCADE,
    "enabled"    boolean      NOT NULL DEFAULT true,
    "frequency"  varchar(20)  NOT NULL DEFAULT 'instant' CHECK ("frequency" IN ('instant', 'daily', 'weekly')),
    PRIMARY KEY ("user_id", "scope_kind", "scope_key", "channel_id")
);

-- 4. Pending external deliveries (instant ones are due immediately), flushed by the sync worker
CREATE TABLE "notification_digest_queue"
(
    "id"         uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"    uuid             NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "channel_id" uuid             NOT NULL REFERENCES "notification_channels" ("id") ON DELETE CASCADE,
    "type"       varchar(100)     NOT NULL,
    "data"       jsonb            NOT NULL,
    "frequency"  varchar(20)      NOT NULL,
    "due_at"     timestamptz      NOT NULL,
    "created_at" timestamptz      NOT NULL DEFAULT now()
);
CREATE INDEX "notification_digest_queue_due_at_idx" ON "notification_digest_queue" ("due_at");

-- 5. Admin settings permissions (superadmin and admin roles)
INSERT INTO "permissions" ("id", "value", "scope", "description")
VALUES ('6d2f9a41-3c7e-4b58-9e1a-0f4c8b2d7e63', 'front.admin.settings', 'front', 'Admin settings view'),
       ('b7e3c592-1a4d-4f6e-8c20-5d9a3f1e7b84', 'admin.settings.read', 'admin', 'Read the application settings'),
       ('e1a84c37-9b2f-4d05-a6c8-3f7d2e5b9a10', 'admin.settings.update', 'admin', 'Update the application settings')
ON CONFLICT ("value") DO NOTHING;

INSERT INTO "role_permissions" ("role_id", "permission_id")
SELECT r."id", p."id"
FROM "roles" r
         CROSS JOIN "permissions" p
WHERE r."name" IN ('superadmin', 'admin')
  AND p."value" IN ('front.admin.settings', 'admin.settings.read', 'admin.settings.update')
ON CONFLICT DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DELETE FROM "permissions" WHERE "value" IN ('front.admin.settings', 'admin.settings.read');
DROP TABLE IF EXISTS "notification_digest_queue";
DROP TABLE IF EXISTS "notification_rules";
DROP TABLE IF EXISTS "notification_channels";
-- app_settings is kept: other migrations may share it

-- +goose StatementEnd
