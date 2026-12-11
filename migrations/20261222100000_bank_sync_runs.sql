-- +goose Up
-- +goose StatementBegin

-- 1. The stub "bank" sync provider is removed (the bank accounts synchronize through their bank connection)
UPDATE "accounts" SET "sync_provider" = NULL, "sync_config" = '{}', "auto_sync" = FALSE WHERE "sync_provider" = 'bank';

-- 2. The bank connection synchronizations are recorded in the sync runs: "initial" is the first synchronization
--    right after the authorization of a connection
ALTER TABLE "sync_runs" DROP CONSTRAINT "sync_runs_trigger_check";
ALTER TABLE "sync_runs" ADD CONSTRAINT "sync_runs_trigger_check" CHECK ("trigger" IN ('manual', 'schedule', 'initial'));

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM "sync_runs" WHERE "trigger" = 'initial';
ALTER TABLE "sync_runs" DROP CONSTRAINT "sync_runs_trigger_check";
ALTER TABLE "sync_runs" ADD CONSTRAINT "sync_runs_trigger_check" CHECK ("trigger" IN ('manual', 'schedule'));
-- +goose StatementEnd
