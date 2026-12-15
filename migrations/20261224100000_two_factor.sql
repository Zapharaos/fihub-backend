-- +goose Up
-- +goose StatementBegin

-- TOTP two-factor authentication (RFC 6238), one row per user having started or completed the setup.
-- The shared secret is stored with envelope encryption (internal/crypto, AAD bound to the user id).
-- enabled_at is NULL while the setup is pending (secret generated, first code not confirmed yet).
CREATE TABLE IF NOT EXISTS "user_two_factor"
(
    "user_id"        uuid PRIMARY KEY NOT NULL,
    "ciphertext"     bytea            NOT NULL,
    "nonce"          bytea            NOT NULL,
    "encrypted_dek"  bytea            NOT NULL,
    "dek_nonce"      bytea            NOT NULL,
    "key_version"    integer          NOT NULL,
    "last_used_step" bigint           NOT NULL DEFAULT 0, -- replay protection: last accepted TOTP time step
    "created_at"     timestamptz      NOT NULL DEFAULT (NOW()),
    "enabled_at"     timestamptz,
    FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE
);

-- Single use recovery codes. Only a keyed hash of each code is stored.
CREATE TABLE IF NOT EXISTS "user_recovery_codes"
(
    "id"         uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"    uuid             NOT NULL,
    "code_hash"  varchar(128)     NOT NULL,
    "created_at" timestamptz      NOT NULL DEFAULT (NOW()),
    "used_at"    timestamptz,
    FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE,
    UNIQUE ("user_id", "code_hash")
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS "user_recovery_codes";
DROP TABLE IF EXISTS "user_two_factor";
-- +goose StatementEnd
