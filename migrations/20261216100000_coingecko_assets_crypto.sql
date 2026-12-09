-- +goose Up
-- An asset priced by CoinGecko is a crypto-asset: fix those created with the default type "other".
UPDATE assets SET type = 'crypto', updated_at = now() WHERE price_source = 'coingecko' AND type = 'other';

-- +goose Down
-- Nothing to undo: the previous type ("other") was a default, not a choice.
