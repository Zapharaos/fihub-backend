-- +goose Up
-- +goose StatementBegin

-- Cache of the daily exchange rates (ECB reference rates through Frankfurter).
-- rate is the value of 1 unit of from_currency expressed in to_currency on rate_date.
CREATE TABLE IF NOT EXISTS "exchange_rates"
(
    "rate_date"     date           NOT NULL,
    "from_currency" varchar(10)    NOT NULL,
    "to_currency"   varchar(10)    NOT NULL,
    "rate"          numeric(24, 12) NOT NULL,
    "source"        varchar(32)    NOT NULL DEFAULT 'frankfurter',
    "created_at"    timestamptz    NOT NULL DEFAULT (NOW()),
    PRIMARY KEY ("rate_date", "from_currency", "to_currency"),
    CONSTRAINT "exchange_rates_rate_check" CHECK ("rate" > 0)
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS "exchange_rates";
-- +goose StatementEnd
