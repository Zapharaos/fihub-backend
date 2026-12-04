-- Fails when the phase 1 backfill is not as expected
DO $$
DECLARE n integer;
BEGIN
  SELECT COUNT(*) INTO n FROM accounts;
  IF n <> 4 THEN RAISE EXCEPTION 'expected 4 accounts, got %', n; END IF;

  SELECT COUNT(*) INTO n FROM accounts WHERE
    (user_id = '11111111-1111-1111-1111-111111111111' AND name = 'Binance' AND type = 'exchange') OR
    (user_id = '11111111-1111-1111-1111-111111111111' AND name = 'Boursorama' AND type = 'brokerage') OR
    (user_id = '22222222-2222-2222-2222-222222222222' AND name = 'Ledger' AND type = 'wallet') OR
    (user_id = '33333333-3333-3333-3333-333333333333' AND name = 'Kraken Pro' AND type = 'exchange');
  IF n <> 4 THEN RAISE EXCEPTION 'unexpected accounts names/types (% matching)', n; END IF;

  SELECT COUNT(*) INTO n FROM transactions t JOIN accounts a ON a.id = t.account_id
    WHERE a.user_id = t.user_id AND a.broker_id = t.broker_id;
  IF n <> 4 THEN RAISE EXCEPTION 'expected 4 transactions linked to their account, got %', n; END IF;

  SELECT COUNT(*) INTO n FROM user_brokers;
  IF n < 3 THEN RAISE EXCEPTION 'user_brokers must be kept, got %', n; END IF;
END $$;
