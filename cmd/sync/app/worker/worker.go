// Package worker runs the synchronization jobs: a pool of workers claims the queued runs (Postgres queue,
// FOR UPDATE SKIP LOCKED), fetches the provider data and stores it; a scheduler enqueues the automatic runs.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/sync/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/credentials"
	"github.com/Zapharaos/fihub-backend/internal/ledger"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

// Backoff is the delay before each retry of a transient failure (its length is the number of retries)
var Backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

// Config is the configuration of the workers and the scheduler
type Config struct {
	// Workers is the number of concurrent runs
	Workers int
	// PollInterval is the delay between two claims when the queue is empty
	PollInterval time.Duration
	// ScheduleEvery is the period of the scheduler
	ScheduleEvery time.Duration
	// Interval is the delay after a success before an automatic run
	Interval time.Duration
	// RunTimeout bounds the duration of a run
	RunTimeout time.Duration
	// Overlap is subtracted from the last success date when fetching (late provider records)
	Overlap time.Duration
}

// DefaultConfig returns the default configuration
func DefaultConfig() Config {
	return Config{
		Workers:       2,
		PollInterval:  5 * time.Second,
		ScheduleEvery: time.Minute,
		Interval:      6 * time.Hour,
		RunTimeout:    time.Hour,
		Overlap:       24 * time.Hour,
	}
}

// Engine executes the synchronization runs
type Engine struct {
	Registry *connector.Registry
	Config   Config
	// Now returns the current time (replaced in tests)
	Now func() time.Time
}

// New returns an engine
func New(registry *connector.Registry, cfg Config) *Engine {
	def := DefaultConfig()
	if cfg.Workers <= 0 {
		cfg.Workers = def.Workers
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = def.PollInterval
	}
	if cfg.ScheduleEvery <= 0 {
		cfg.ScheduleEvery = def.ScheduleEvery
	}
	if cfg.Interval <= 0 {
		cfg.Interval = def.Interval
	}
	if cfg.RunTimeout <= 0 {
		cfg.RunTimeout = def.RunTimeout
	}
	if cfg.Overlap <= 0 {
		cfg.Overlap = def.Overlap
	}
	return &Engine{Registry: registry, Config: cfg, Now: time.Now}
}

// RetryDelay returns whether a failed attempt (1-based) must be retried, and after which delay.
// Only transient errors are retried, at most len(Backoff) times.
func RetryDelay(err *connector.Error, attempt int) (time.Duration, bool) {
	if err == nil || !err.Transient || attempt < 1 || attempt > len(Backoff) {
		return 0, false
	}
	return Backoff[attempt-1], true
}

// ParseConfig reads the stored (public) synchronization config of an account
func ParseConfig(raw []byte) models.SyncConfig {
	var cfg models.SyncConfig
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &cfg)
	}
	return cfg
}

// ConnectorConfig builds the configuration of a fetch: public config, cursor and decrypted credentials
// (only when the provider needs them). The result must never be logged.
func (e *Engine) ConnectorConfig(account repositories.Account, provider connector.ProviderInfo, cursor string) (connector.Config, error) {
	stored := ParseConfig(account.SyncConfig)
	cfg := connector.Config{Addresses: stored.Addresses, Chains: stored.Chains, Cursor: cursor}
	if !provider.Config.NeedsCredentials {
		return cfg, nil
	}
	c, found, err := repositories.R().GetCredentials(account.ID)
	if err != nil {
		return cfg, connector.Transient(connector.CodeInternal, "credentials unavailable")
	}
	if !found {
		return cfg, connector.Permanent(models.ErrSyncCredentialsRequired.Error(), "the account has no credentials")
	}
	decrypted, err := credentials.Open(account.ID, c.Kind, c.Envelope)
	if err != nil {
		return cfg, connector.Permanent(connector.CodeCredentialsInvalid, "the stored credentials cannot be decrypted")
	}
	cfg.Credentials = &connector.Credentials{APIKey: decrypted.APIKey, APISecret: decrypted.APISecret, Passphrase: decrypted.Passphrase}
	return cfg, nil
}

// Provider returns the connector of an account (sync-not-configured / provider-unavailable otherwise)
func (e *Engine) Provider(account repositories.Account) (connector.ProviderInfo, error) {
	if account.SyncProvider == nil {
		return connector.ProviderInfo{}, connector.Permanent(models.ErrSyncNotConfigured.Error(), "")
	}
	p, ok := e.Registry.Get(*account.SyncProvider)
	if !ok {
		return connector.ProviderInfo{}, connector.Permanent(models.ErrSyncProviderInvalid.Error(), "")
	}
	if p.Connector == nil {
		return connector.ProviderInfo{}, connector.Permanent(models.ErrSyncProviderUnavailable.Error(), "")
	}
	return p, nil
}

// Sanitize normalizes the fetched transactions for storage: invalid ones are dropped, missing or invalid
// currencies fall back to the account currency (without price), lengths are bounded.
func Sanitize(txs []connector.NormalizedTx, accountCurrency string) []connector.NormalizedTx {
	result := make([]connector.NormalizedTx, 0, len(txs))
	seen := map[string]bool{}
	for _, t := range txs {
		t.AssetSymbol = strings.ToUpper(strings.TrimSpace(t.AssetSymbol))
		if t.ExternalID == "" || len(t.ExternalID) > models.ExternalIDMaxLength || seen[t.ExternalID] ||
			t.AssetSymbol == "" || t.Date.IsZero() {
			continue
		}
		if ok, _ := t.Type.IsValid(); !ok {
			continue
		}
		seen[t.ExternalID] = true
		t.AssetSymbol = ledger.Truncate(t.AssetSymbol, 100)
		if t.AssetName != nil {
			name := ledger.Truncate(strings.TrimSpace(*t.AssetName), ledger.AssetMaxNameLength)
			t.AssetName = &name
		}
		t.Quantity, t.Price, t.PriceUnit, t.Fee = t.Quantity.Abs(), t.Price.Abs(), t.PriceUnit.Abs(), t.Fee.Abs()
		t.Currency = models.NormalizeCurrency(t.Currency)
		if !models.IsValidCurrency(t.Currency) {
			// no usable quote currency: the transaction is kept without price
			t.Currency = accountCurrency
			t.Price, t.PriceUnit = decimal.Zero, decimal.Zero
		}
		t.FeeCurrency = models.NormalizeCurrency(t.FeeCurrency)
		if !models.IsValidCurrency(t.FeeCurrency) {
			t.FeeCurrency = t.Currency
			t.Fee = decimal.Zero
		}
		if t.Notes != nil {
			notes := ledger.Truncate(*t.Notes, models.NotesMaxLength)
			t.Notes = &notes
		}
		result = append(result, t)
	}
	return result
}

// Run executes a claimed run and records its outcome
func (e *Engine) Run(ctx context.Context, run models.SyncRun) {
	logger := zap.L().With(zap.String("run_id", run.ID.String()), zap.String("account_id", run.AccountID.String()),
		zap.Int("attempt", run.Attempt))
	ctx, cancel := context.WithTimeout(ctx, e.Config.RunTimeout)
	defer cancel()

	imported, duplicates, err := e.execute(ctx, run)
	if err == nil {
		logger.Info("Sync run succeeded", zap.Int("imported", imported), zap.Int("duplicates", duplicates))
		if imported > 0 {
			notifyRun(run.AccountID, models.NotificationSyncCompleted, map[string]string{"imported": strconv.Itoa(imported)})
		}
		return
	}
	cerr := connector.AsError(err)
	if delay, retry := RetryDelay(cerr, run.Attempt); retry {
		logger.Warn("Sync run failed, retrying", zap.String("code", cerr.Code), zap.Duration("in", delay))
		if err := repositories.R().Retry(run.ID, cerr.Code, cerr.Detail, e.Now().Add(delay)); err != nil {
			logger.Error("Requeue sync run", zap.Error(err))
		}
		return
	}
	logger.Warn("Sync run failed", zap.String("code", cerr.Code))
	if err := repositories.R().Fail(run.ID, run.AccountID, cerr.Code, cerr.Detail); err != nil {
		logger.Error("Fail sync run", zap.Error(err))
		return
	}
	notifyRun(run.AccountID, models.NotificationSyncFailed, map[string]string{"error_code": cerr.Code})
}

// notifyRun tells the owner of an account about the final outcome of a run (best effort)
func notifyRun(accountID uuid.UUID, notificationType string, data map[string]string) {
	account, found, err := repositories.R().GetAccountByID(accountID)
	if err != nil || !found {
		return
	}
	data["account_name"] = account.Name
	notifications.Notify(account.UserID, notificationType, data)
}

// errStorage wraps the storage errors (logged, never stored with their detail)
var errStorage = errors.New("storage")

func (e *Engine) execute(ctx context.Context, run models.SyncRun) (int, int, error) {
	repo := repositories.R()
	account, found, err := repo.GetAccountByID(run.AccountID)
	if err != nil {
		zap.L().Error("Load sync account", zap.String("account_id", run.AccountID.String()), zap.Error(err))
		return 0, 0, connector.Transient(connector.CodeInternal, "account unavailable")
	}
	if !found {
		return 0, 0, connector.Permanent(models.ErrSyncNotConfigured.Error(), "account deleted")
	}
	provider, err := e.Provider(account)
	if err != nil {
		return 0, 0, err
	}
	if !provider.SupportsAccountType(account.Type) {
		return 0, 0, connector.Permanent(models.ErrSyncProviderInvalid.Error(), "account type not supported")
	}
	state, err := repo.GetState(account.ID)
	if err != nil {
		zap.L().Error("Load sync state", zap.String("account_id", account.ID.String()), zap.Error(err))
		return 0, 0, connector.Transient(connector.CodeInternal, "state unavailable")
	}
	cursor := ""
	if state.Cursor != nil {
		cursor = *state.Cursor
	}
	cfg, err := e.ConnectorConfig(account, provider, cursor)
	if err != nil {
		return 0, 0, err
	}

	startedAt := e.Now().UTC()
	if run.StartedAt != nil {
		startedAt = run.StartedAt.UTC()
	}
	var since time.Time
	if state.LastSuccessAt != nil {
		since = state.LastSuccessAt.Add(-e.Config.Overlap)
	}
	result, err := provider.Connector.Fetch(ctx, cfg, since)
	cfg.Credentials = nil
	if err != nil {
		return 0, 0, err
	}

	imported, duplicates, err := repo.Complete(repositories.Completion{
		Run:          run,
		Account:      account,
		Provider:     provider.ID,
		Transactions: Sanitize(result.Transactions, account.Currency),
		Balances:     result.Balances,
		Cursor:       result.Cursor,
		StartedAt:    startedAt,
	})
	if err != nil {
		zap.L().Error("Store sync result", zap.String("run_id", run.ID.String()), zap.Error(err))
		return 0, 0, connector.Transient(connector.CodeInternal, "%s", errStorage.Error())
	}
	return imported, duplicates, nil
}

// Schedule recovers the stale runs and enqueues the due automatic runs
func (e *Engine) Schedule() {
	repo := repositories.R()
	if repo == nil {
		return
	}
	stale := e.Config.RunTimeout + 5*time.Minute
	if n, err := repo.RecoverStale(stale, len(Backoff)+1, e.Now().Add(Backoff[0])); err != nil {
		zap.L().Error("Recover stale sync runs", zap.Error(err))
	} else if n > 0 {
		zap.L().Warn("Recovered stale sync runs", zap.Int64("count", n))
	}
	if n, err := repo.ScheduleDue(e.Config.Interval); err != nil {
		zap.L().Error("Schedule sync runs", zap.Error(err))
	} else if n > 0 {
		zap.L().Info("Scheduled sync runs", zap.Int64("count", n))
	}
}

// ClaimAndRun claims a run and executes it; it reports whether a run was found
func (e *Engine) ClaimAndRun(ctx context.Context) bool {
	repo := repositories.R()
	if repo == nil {
		return false
	}
	run, err := repo.ClaimNext()
	if err != nil {
		zap.L().Error("Claim sync run", zap.Error(err))
		return false
	}
	if run == nil {
		return false
	}
	e.Run(ctx, *run)
	return true
}

// Start runs the workers and the scheduler until ctx is done; the returned function waits for them
func (e *Engine) Start(ctx context.Context) func() {
	var wg sync.WaitGroup
	for i := 0; i < e.Config.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if e.ClaimAndRun(ctx) {
					continue
				}
				select {
				case <-ctx.Done():
				case <-time.After(e.Config.PollInterval):
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(e.Config.ScheduleEvery)
		defer ticker.Stop()
		e.Schedule()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.Schedule()
			}
		}
	}()
	return wg.Wait
}
