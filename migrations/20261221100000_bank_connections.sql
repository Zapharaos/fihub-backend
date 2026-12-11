-- +goose Up
-- +goose StatementBegin

-- 1. Bring-your-own-key credentials of an aggregator (one set per user and provider).
-- The private key is encrypted with the envelope encryption of internal/crypto (bound to the user and provider).
CREATE TABLE "provider_credentials"
(
    "user_id"           uuid         NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "provider"          varchar(30)  NOT NULL,
    "application_id"    varchar(100) NOT NULL,
    "environment"       varchar(20)  NOT NULL DEFAULT 'production',
    "encrypted_payload" bytea        NOT NULL,
    "payload_nonce"     bytea        NOT NULL,
    "encrypted_dek"     bytea        NOT NULL,
    "dek_nonce"         bytea        NOT NULL,
    "key_version"       integer      NOT NULL,
    "hint"              varchar(20)  NOT NULL,
    "created_at"        timestamptz  NOT NULL DEFAULT (NOW()),
    "updated_at"        timestamptz  NOT NULL DEFAULT (NOW()),
    PRIMARY KEY ("user_id", "provider"),
    CONSTRAINT "provider_credentials_provider_check" CHECK ("provider" IN ('enablebanking')),
    CONSTRAINT "provider_credentials_environment_check" CHECK ("environment" IN ('sandbox', 'production'))
);

-- 2. Bank connections: one row per consent (Enable Banking session).
-- The session id is encrypted (bound to the connection id); auth_state is the single use nonce of the callback.
CREATE TABLE "bank_connections"
(
    "id"                      uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"                 uuid             NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "provider"                varchar(30)      NOT NULL DEFAULT 'enablebanking',
    "aspsp_name"              varchar(100)     NOT NULL,
    "aspsp_country"           varchar(2)       NOT NULL,
    "session_payload"         bytea            NULL,
    "session_nonce"           bytea            NULL,
    "session_dek"             bytea            NULL,
    "session_dek_nonce"       bytea            NULL,
    "session_key_version"     integer          NULL,
    "status"                  varchar(20)      NOT NULL DEFAULT 'pending',
    "valid_until"             timestamptz      NULL,
    "auth_state"              varchar(64)      NULL,
    "auth_state_expires_at"   timestamptz      NULL,
    "last_synced_at"          timestamptz      NULL,
    "last_error"              varchar(200)     NULL,
    "last_notified_threshold" integer          NULL,
    "created_at"              timestamptz      NOT NULL DEFAULT (NOW()),
    "updated_at"              timestamptz      NOT NULL DEFAULT (NOW()),
    CONSTRAINT "bank_connections_status_check"
        CHECK ("status" IN ('pending', 'active', 'expiring', 'expired', 'revoked', 'error'))
);
CREATE INDEX "bank_connections_user_id_idx" ON "bank_connections" ("user_id");
CREATE INDEX "bank_connections_status_idx" ON "bank_connections" ("status");
CREATE UNIQUE INDEX "bank_connections_auth_state_key" ON "bank_connections" ("auth_state") WHERE "auth_state" IS NOT NULL;

-- 3. Accounts fed by a bank connection (external_ref holds the Enable Banking account uid,
-- the IBAN matches the accounts again after a renewal, the uid may change)
ALTER TABLE "accounts"
    ADD COLUMN "bank_connection_id" uuid        NULL REFERENCES "bank_connections" ("id") ON DELETE SET NULL,
    ADD COLUMN "iban"               varchar(34) NULL;
CREATE INDEX "accounts_bank_connection_id_idx" ON "accounts" ("bank_connection_id") WHERE "bank_connection_id" IS NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS "accounts_bank_connection_id_idx";
ALTER TABLE "accounts"
    DROP COLUMN IF EXISTS "iban",
    DROP COLUMN IF EXISTS "bank_connection_id";
DROP TABLE IF EXISTS "bank_connections";
DROP TABLE IF EXISTS "provider_credentials";

-- +goose StatementEnd
