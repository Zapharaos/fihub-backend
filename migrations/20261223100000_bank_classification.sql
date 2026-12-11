-- +goose Up
-- +goose StatementBegin

-- Bank transaction details (Enable Banking), kept apart from the readable notes, and the classification state:
--   type_source: "auto" (type computed by the classifier, may be recomputed at each synchronization) or "manual"
--                (type chosen by the user, never overridden)
--   paired_transaction_id: the other leg of an internal transfer between two accounts of the user
ALTER TABLE "transactions"
    ADD COLUMN "counterparty_name" varchar(200),
    ADD COLUMN "counterparty_iban" varchar(64),
    ADD COLUMN "bank_tx_code" varchar(64),
    ADD COLUMN "bank_tx_description" varchar(200),
    ADD COLUMN "merchant_category_code" varchar(8),
    ADD COLUMN "remittance_info" varchar(500),
    ADD COLUMN "credit_debit" varchar(4) CHECK ("credit_debit" IN ('CRDT', 'DBIT')),
    ADD COLUMN "type_source" varchar(10) NOT NULL DEFAULT 'auto' CHECK ("type_source" IN ('auto', 'manual')),
    ADD COLUMN "paired_transaction_id" uuid REFERENCES "transactions" ("id") ON DELETE SET NULL;

-- Types entered by hand are manual; the existing bank transactions keep their direction and their label
UPDATE "transactions" SET "type_source" = 'manual' WHERE "source" = 'manual';
UPDATE "transactions" t SET
    "credit_debit" = CASE WHEN t."transaction_type" IN ('DEPOSIT', 'INTEREST', 'TRANSFER_IN') THEN 'CRDT' ELSE 'DBIT' END,
    "remittance_info" = t."notes"
FROM "accounts" ac
WHERE ac."id" = t."account_id" AND ac."type" = 'bank' AND t."external_id" LIKE 'eb:%';

CREATE INDEX "transactions_paired_transaction_id_idx" ON "transactions" ("paired_transaction_id")
    WHERE "paired_transaction_id" IS NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS "transactions_paired_transaction_id_idx";
ALTER TABLE "transactions"
    DROP COLUMN IF EXISTS "paired_transaction_id",
    DROP COLUMN IF EXISTS "type_source",
    DROP COLUMN IF EXISTS "credit_debit",
    DROP COLUMN IF EXISTS "remittance_info",
    DROP COLUMN IF EXISTS "merchant_category_code",
    DROP COLUMN IF EXISTS "bank_tx_description",
    DROP COLUMN IF EXISTS "bank_tx_code",
    DROP COLUMN IF EXISTS "counterparty_iban",
    DROP COLUMN IF EXISTS "counterparty_name";
-- +goose StatementEnd
