-- +goose Up
-- +goose StatementBegin

-- 1. Daily snapshots of the positions (account, asset), computed by the portfolio service (internal/portfolio).
-- The "_base" amounts are in the analysis currency of the user; cost_basis / average_cost are in "currency"
-- (quote currency of the asset) and market_value in "price_currency". realized_pnl, income and fees are cumulative.
CREATE TABLE "position_snapshots"
(
    "user_id"           uuid            NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "account_id"        uuid            NOT NULL REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "asset_id"          uuid            NOT NULL REFERENCES "assets" ("id") ON DELETE CASCADE,
    "snapshot_date"     date            NOT NULL,
    "quantity"          numeric(38, 18) NOT NULL,
    "currency"          varchar(10)     NOT NULL,
    "cost_basis"        numeric(38, 10) NOT NULL,
    "average_cost"      numeric(38, 10) NOT NULL,
    "cost_basis_base"   numeric(38, 10) NOT NULL,
    "average_cost_base" numeric(38, 10) NOT NULL,
    "price"             numeric(38, 10) NOT NULL,
    "price_currency"    varchar(10)     NOT NULL,
    "priced"            boolean         NOT NULL,
    "market_value"      numeric(38, 10) NOT NULL,
    "market_value_base" numeric(38, 10) NOT NULL,
    "unrealized_pnl"    numeric(38, 10) NOT NULL,
    "realized_pnl"      numeric(38, 10) NOT NULL,
    "income"            numeric(38, 10) NOT NULL,
    "fees"              numeric(38, 10) NOT NULL,
    PRIMARY KEY ("account_id", "asset_id", "snapshot_date")
);
CREATE INDEX "position_snapshots_user_date_idx" ON "position_snapshots" ("user_id", "snapshot_date");
CREATE INDEX "position_snapshots_user_asset_date_idx" ON "position_snapshots" ("user_id", "asset_id", "snapshot_date");

-- 2. Daily snapshots of the accounts, in the analysis currency of the user (base_currency).
-- net_external_flow, income (dividends + interest + staking), fees and realized_pnl are the amounts of the day.
CREATE TABLE "account_snapshots"
(
    "user_id"           uuid            NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "account_id"        uuid            NOT NULL REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "snapshot_date"     date            NOT NULL,
    "base_currency"     varchar(10)     NOT NULL,
    "market_value"      numeric(38, 10) NOT NULL,
    "cash"              numeric(38, 10) NOT NULL,
    "cash_by_currency"  jsonb           NOT NULL DEFAULT '{}',
    "cost_basis"        numeric(38, 10) NOT NULL,
    "net_external_flow" numeric(38, 10) NOT NULL,
    "income"            numeric(38, 10) NOT NULL,
    "dividends"         numeric(38, 10) NOT NULL,
    "interest"          numeric(38, 10) NOT NULL,
    "staking"           numeric(38, 10) NOT NULL,
    "fees"              numeric(38, 10) NOT NULL,
    "realized_pnl"      numeric(38, 10) NOT NULL,
    PRIMARY KEY ("account_id", "snapshot_date")
);
CREATE INDEX "account_snapshots_user_date_idx" ON "account_snapshots" ("user_id", "snapshot_date");

-- 3. Accounts whose snapshots must be recomputed from from_date. version is bumped by every new mark so that a
-- worker only clears the marks it has processed; claimed_at is the lease of the worker processing the user.
CREATE TABLE "portfolio_dirty"
(
    "account_id" uuid        NOT NULL PRIMARY KEY REFERENCES "accounts" ("id") ON DELETE CASCADE,
    "user_id"    uuid        NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE,
    "from_date"  date        NOT NULL,
    "version"    bigint      NOT NULL DEFAULT 1,
    "claimed_at" timestamptz NULL,
    "updated_at" timestamptz NOT NULL DEFAULT (NOW())
);
CREATE INDEX "portfolio_dirty_user_idx" ON "portfolio_dirty" ("user_id");
CREATE INDEX "portfolio_dirty_pending_idx" ON "portfolio_dirty" ("updated_at") WHERE "claimed_at" IS NULL;

-- 4. Dirty marking. Triggers cover every write path (manual transactions, imports and their deletion, automatic
-- synchronization through internal/ledger, account deletion cascades) and the arrival of new closes.
-- An account being deleted is skipped (its snapshots are deleted by the cascade).
CREATE FUNCTION "portfolio_mark_dirty_rows"() RETURNS trigger AS
$$
BEGIN
    IF TG_OP IN ('UPDATE', 'DELETE') THEN
        INSERT INTO "portfolio_dirty" ("account_id", "user_id", "from_date")
        SELECT o."account_id", o."user_id", MIN((o."date" AT TIME ZONE 'UTC')::date)
        FROM "old_rows" o
        WHERE EXISTS (SELECT 1 FROM "accounts" a WHERE a."id" = o."account_id")
        GROUP BY o."account_id", o."user_id"
        ON CONFLICT ("account_id") DO UPDATE
            SET "from_date"  = LEAST("portfolio_dirty"."from_date", EXCLUDED."from_date"),
                "version"    = "portfolio_dirty"."version" + 1,
                "updated_at" = NOW();
    END IF;
    IF TG_OP IN ('UPDATE', 'INSERT') THEN
        INSERT INTO "portfolio_dirty" ("account_id", "user_id", "from_date")
        SELECT n."account_id", n."user_id", MIN((n."date" AT TIME ZONE 'UTC')::date)
        FROM "new_rows" n
        WHERE EXISTS (SELECT 1 FROM "accounts" a WHERE a."id" = n."account_id")
        GROUP BY n."account_id", n."user_id"
        ON CONFLICT ("account_id") DO UPDATE
            SET "from_date"  = LEAST("portfolio_dirty"."from_date", EXCLUDED."from_date"),
                "version"    = "portfolio_dirty"."version" + 1,
                "updated_at" = NOW();
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER "transactions_portfolio_dirty_insert"
    AFTER INSERT ON "transactions" REFERENCING NEW TABLE AS "new_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "portfolio_mark_dirty_rows"();
CREATE TRIGGER "transactions_portfolio_dirty_update"
    AFTER UPDATE ON "transactions" REFERENCING OLD TABLE AS "old_rows" NEW TABLE AS "new_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "portfolio_mark_dirty_rows"();
CREATE TRIGGER "transactions_portfolio_dirty_delete"
    AFTER DELETE ON "transactions" REFERENCING OLD TABLE AS "old_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "portfolio_mark_dirty_rows"();

-- New, changed or deleted closes: the accounts holding the asset, from the earliest day changed
CREATE FUNCTION "portfolio_mark_dirty_prices"() RETURNS trigger AS
$$
BEGIN
    INSERT INTO "portfolio_dirty" ("account_id", "user_id", "from_date")
    SELECT t."account_id", t."user_id", MIN(p."from_date")
    FROM (SELECT "asset_id", MIN("price_date") AS "from_date" FROM "changed_rows" GROUP BY "asset_id") p
             JOIN "transactions" t ON t."asset_id" = p."asset_id"
    GROUP BY t."account_id", t."user_id"
    ON CONFLICT ("account_id") DO UPDATE
        SET "from_date"  = LEAST("portfolio_dirty"."from_date", EXCLUDED."from_date"),
            "version"    = "portfolio_dirty"."version" + 1,
            "updated_at" = NOW();
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER "asset_prices_portfolio_dirty_insert"
    AFTER INSERT ON "asset_prices" REFERENCING NEW TABLE AS "changed_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "portfolio_mark_dirty_prices"();
CREATE TRIGGER "asset_prices_portfolio_dirty_update"
    AFTER UPDATE ON "asset_prices" REFERENCING NEW TABLE AS "changed_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "portfolio_mark_dirty_prices"();
CREATE TRIGGER "asset_prices_portfolio_dirty_delete"
    AFTER DELETE ON "asset_prices" REFERENCING OLD TABLE AS "changed_rows"
    FOR EACH STATEMENT EXECUTE FUNCTION "portfolio_mark_dirty_prices"();

-- Settings changing the computation: cash tracking or type of an account, analysis currency of a user
CREATE FUNCTION "portfolio_mark_dirty_settings"() RETURNS trigger AS
$$
BEGIN
    INSERT INTO "portfolio_dirty" ("account_id", "user_id", "from_date")
    SELECT t."account_id", t."user_id", MIN((t."date" AT TIME ZONE 'UTC')::date)
    FROM "transactions" t
    WHERE (TG_TABLE_NAME = 'accounts' AND t."account_id" = NEW."id")
       OR (TG_TABLE_NAME = 'users' AND t."user_id" = NEW."id")
    GROUP BY t."account_id", t."user_id"
    ON CONFLICT ("account_id") DO UPDATE
        SET "from_date"  = LEAST("portfolio_dirty"."from_date", EXCLUDED."from_date"),
            "version"    = "portfolio_dirty"."version" + 1,
            "updated_at" = NOW();
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER "accounts_portfolio_dirty"
    AFTER UPDATE OF "track_cash", "type" ON "accounts"
    FOR EACH ROW
    WHEN (OLD."track_cash" IS DISTINCT FROM NEW."track_cash" OR OLD."type" IS DISTINCT FROM NEW."type")
EXECUTE FUNCTION "portfolio_mark_dirty_settings"();
CREATE TRIGGER "users_portfolio_dirty"
    AFTER UPDATE OF "analysis_currency" ON "users"
    FOR EACH ROW
    WHEN (OLD."analysis_currency" IS DISTINCT FROM NEW."analysis_currency")
EXECUTE FUNCTION "portfolio_mark_dirty_settings"();

-- 5. Initial computation of the existing portfolios
INSERT INTO "portfolio_dirty" ("account_id", "user_id", "from_date")
SELECT "account_id", "user_id", MIN(("date" AT TIME ZONE 'UTC')::date)
FROM "transactions"
GROUP BY "account_id", "user_id"
ON CONFLICT ("account_id") DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TRIGGER IF EXISTS "users_portfolio_dirty" ON "users";
DROP TRIGGER IF EXISTS "accounts_portfolio_dirty" ON "accounts";
DROP TRIGGER IF EXISTS "asset_prices_portfolio_dirty_delete" ON "asset_prices";
DROP TRIGGER IF EXISTS "asset_prices_portfolio_dirty_update" ON "asset_prices";
DROP TRIGGER IF EXISTS "asset_prices_portfolio_dirty_insert" ON "asset_prices";
DROP TRIGGER IF EXISTS "transactions_portfolio_dirty_delete" ON "transactions";
DROP TRIGGER IF EXISTS "transactions_portfolio_dirty_update" ON "transactions";
DROP TRIGGER IF EXISTS "transactions_portfolio_dirty_insert" ON "transactions";
DROP FUNCTION IF EXISTS "portfolio_mark_dirty_settings"();
DROP FUNCTION IF EXISTS "portfolio_mark_dirty_prices"();
DROP FUNCTION IF EXISTS "portfolio_mark_dirty_rows"();
DROP TABLE IF EXISTS "portfolio_dirty";
DROP TABLE IF EXISTS "account_snapshots";
DROP TABLE IF EXISTS "position_snapshots";

-- +goose StatementEnd
