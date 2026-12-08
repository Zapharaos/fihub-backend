-- Realistic phase 0 data used to check the phase 1 migration (accounts backfill)
INSERT INTO users (id, email, password, updated_at) VALUES
  ('11111111-1111-1111-1111-111111111111', 'alice@test', 'x', NOW()),
  ('22222222-2222-2222-2222-222222222222', 'bob@test', 'x', NOW()),
  ('33333333-3333-3333-3333-333333333333', 'carol@test', 'x', NOW());

INSERT INTO brokers (id, name, disabled) VALUES
  ('aaaaaaaa-0000-0000-0000-000000000001', 'Binance', false),
  ('aaaaaaaa-0000-0000-0000-000000000002', 'Ledger', false),
  ('aaaaaaaa-0000-0000-0000-000000000003', 'Boursorama', false),
  ('aaaaaaaa-0000-0000-0000-000000000004', 'Kraken Pro', true);

-- alice: links to Binance and Boursorama; bob: Ledger link only; carol: transactions on Kraken without link
INSERT INTO user_brokers (user_id, broker_id) VALUES
  ('11111111-1111-1111-1111-111111111111', 'aaaaaaaa-0000-0000-0000-000000000001'),
  ('11111111-1111-1111-1111-111111111111', 'aaaaaaaa-0000-0000-0000-000000000003'),
  ('22222222-2222-2222-2222-222222222222', 'aaaaaaaa-0000-0000-0000-000000000002');

INSERT INTO assets (id, symbol, name, type) VALUES
  ('bbbbbbbb-0000-0000-0000-000000000001', 'BTC', 'Bitcoin', 'crypto'),
  ('bbbbbbbb-0000-0000-0000-000000000002', 'CW8', 'Amundi MSCI World', 'etf');

INSERT INTO transactions (user_id, broker_id, asset_id, date, transaction_type, quantity, price, price_unit, fee, currency, fee_currency, source, external_id) VALUES
  ('11111111-1111-1111-1111-111111111111', 'aaaaaaaa-0000-0000-0000-000000000001', 'bbbbbbbb-0000-0000-0000-000000000001', '2024-01-01T00:00:00Z', 'BUY', 0.01, 400, 40000, 0.4, 'EUR', 'EUR', 'csv', 'ext-1'),
  ('11111111-1111-1111-1111-111111111111', 'aaaaaaaa-0000-0000-0000-000000000001', 'bbbbbbbb-0000-0000-0000-000000000001', '2024-02-01T00:00:00Z', 'SELL', 0.005, 250, 50000, 0.2, 'EUR', 'EUR', 'manual', NULL),
  ('11111111-1111-1111-1111-111111111111', 'aaaaaaaa-0000-0000-0000-000000000003', 'bbbbbbbb-0000-0000-0000-000000000002', '2024-03-01T00:00:00Z', 'BUY', 3, 1350, 450, 1.5, 'EUR', 'EUR', 'manual', NULL),
  ('33333333-3333-3333-3333-333333333333', 'aaaaaaaa-0000-0000-0000-000000000004', 'bbbbbbbb-0000-0000-0000-000000000001', '2024-04-01T00:00:00Z', 'BUY', 0.1, 4000, 40000, 4, 'USD', 'USD', 'manual', 'ext-1');
