-- +goose Up
-- +goose StatementBegin

-- Login sessions : one row per issued JWT, keyed by its "jti" claim.
-- A revoked (or expired) session invalidates the JWT immediately.
CREATE TABLE IF NOT EXISTS "user_sessions"
(
    "id"           uuid PRIMARY KEY NOT NULL,
    "user_id"      uuid             NOT NULL,
    "user_agent"   varchar(512)     NOT NULL DEFAULT '',
    "ip_address"   varchar(64)      NOT NULL DEFAULT '',
    "created_at"   timestamptz      NOT NULL DEFAULT (NOW()),
    "last_seen_at" timestamptz      NOT NULL DEFAULT (NOW()),
    "expires_at"   timestamptz      NOT NULL,
    "revoked_at"   timestamptz,
    FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS "user_sessions_user_id_idx" ON "user_sessions" ("user_id", "last_seen_at" DESC);

-- Personal access tokens (MCP clients). Only the keyed hash of the token is stored.
CREATE TABLE IF NOT EXISTS "mcp_tokens"
(
    "id"           uuid PRIMARY KEY NOT NULL DEFAULT (gen_random_uuid()),
    "user_id"      uuid             NOT NULL,
    "name"         varchar(120)     NOT NULL,
    "token_hash"   varchar(128)     NOT NULL UNIQUE,
    "created_at"   timestamptz      NOT NULL DEFAULT (NOW()),
    "expires_at"   timestamptz,
    "last_used_at" timestamptz,
    "revoked_at"   timestamptz,
    FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS "mcp_tokens_user_id_idx" ON "mcp_tokens" ("user_id");

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS "mcp_tokens";
DROP TABLE IF EXISTS "user_sessions";
-- +goose StatementEnd
