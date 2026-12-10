-- +goose Up
-- Allocation targets of a user (portfolio analysis: drift and rebalance)
CREATE TABLE IF NOT EXISTS "allocation_targets"
(
    "user_id"    uuid          NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "dimension"  varchar(20)   NOT NULL CHECK ("dimension" IN ('asset_type', 'country', 'currency', 'asset')),
    "key"        varchar(100)  NOT NULL,
    "target"     numeric(7, 6) NOT NULL CHECK ("target" >= 0 AND "target" <= 1),
    "updated_at" timestamptz   NOT NULL DEFAULT (NOW()),
    PRIMARY KEY ("user_id", "dimension", "key")
);

-- +goose Down
DROP TABLE IF EXISTS "allocation_targets";
