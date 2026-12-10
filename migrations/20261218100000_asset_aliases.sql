-- +goose Up
-- Custom display name of an asset for a user (the assets are shared by every user)
CREATE TABLE "asset_aliases"
(
    "user_id"    uuid         NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "asset_id"   uuid         NOT NULL REFERENCES "assets" ("id") ON DELETE CASCADE,
    "alias"      varchar(100) NOT NULL CHECK (char_length(btrim("alias")) > 0),
    "updated_at" timestamptz  NOT NULL DEFAULT (NOW()),
    PRIMARY KEY ("user_id", "asset_id")
);

-- +goose Down
DROP TABLE IF EXISTS "asset_aliases";
