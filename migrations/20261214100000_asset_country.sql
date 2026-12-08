-- +goose Up
-- +goose StatementBegin

-- Country of an asset (ISO 3166-1 alpha-2): the issuer country of a stock; NULL for the crypto-assets and when
-- unknown (an ETF or fund is only set by an administrator, from its domicile). The stocks are backfilled from the
-- ISIN prefix (country of the issuer), except the international prefixes (XS, EU, XA, XB, XC, XD, QS, QT).
ALTER TABLE "assets"
    ADD COLUMN "country" char(2) NULL CHECK ("country" ~ '^[A-Z]{2}$');

UPDATE "assets"
SET "country" = substring("isin" FROM 1 FOR 2)
WHERE "type" = 'stock'
  AND "isin" ~ '^[A-Z]{2}'
  AND substring("isin" FROM 1 FOR 2) NOT IN ('XS', 'EU', 'XA', 'XB', 'XC', 'XD', 'QS', 'QT');

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE "assets" DROP COLUMN IF EXISTS "country";

-- +goose StatementEnd
