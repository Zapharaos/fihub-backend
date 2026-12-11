package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/enablebanking"
	"github.com/Zapharaos/fihub-backend/internal/ledger"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// BankProvider is the part of the Enable Banking client used by the service (faked in tests)
type BankProvider interface {
	GetApplication(ctx context.Context, creds enablebanking.Credentials) (enablebanking.Application, error)
	ListASPSPs(ctx context.Context, creds enablebanking.Credentials, country string) ([]enablebanking.ASPSP, error)
	StartAuth(ctx context.Context, creds enablebanking.Credentials, request enablebanking.AuthRequest) (enablebanking.AuthResponse, error)
	CreateSession(ctx context.Context, creds enablebanking.Credentials, code string) (enablebanking.Session, error)
	DeleteSession(ctx context.Context, creds enablebanking.Credentials, sessionID string) error
	Transactions(ctx context.Context, creds enablebanking.Credentials, accountUID string, from time.Time) ([]enablebanking.Transaction, error)
	Balances(ctx context.Context, creds enablebanking.Credentials, accountUID string) ([]enablebanking.Balance, error)
}

// BankConfig configures the bank connections
type BankConfig struct {
	// RedirectURL is the callback of the bank (GET /api/v1/bank/callback), declared in the user's application
	RedirectURL string
	// Thresholds are the reminders before the consent expiry, in days (14, 7, 1)
	Thresholds []int
	// StateTTL is the lifetime of an authorization state (15 minutes)
	StateTTL time.Duration
	// SyncOverlap is fetched again before the last synchronization (5 days)
	SyncOverlap time.Duration
	// InitialHistory is fetched at the first synchronization (2 years)
	InitialHistory time.Duration
	// DefaultValidity is the consent asked when the bank gives no maximum (90 days)
	DefaultValidity time.Duration
}

// DefaultBankThresholds are the default reminders (days before the expiry)
var DefaultBankThresholds = []int{14, 7, 1}

// BankManager implements the bank connections (Enable Banking, bring your own key)
type BankManager struct {
	Provider BankProvider
	Config   BankConfig
	// Now is the clock (injectable for tests)
	Now func() time.Time
	// Notify delivers an in-app notification (notifications.Notify by default)
	Notify func(userID uuid.UUID, notificationType string, data any)
	// SendMail sends an email (mail.Send by default, nil disables the emails)
	SendMail func(to, subject, plainText, html string) error
}

// NewBankManager returns a manager with the defaults applied
func NewBankManager(provider BankProvider, cfg BankConfig) *BankManager {
	if len(cfg.Thresholds) == 0 {
		cfg.Thresholds = DefaultBankThresholds
	}
	if cfg.StateTTL <= 0 {
		cfg.StateTTL = 15 * time.Minute
	}
	if cfg.SyncOverlap <= 0 {
		cfg.SyncOverlap = 5 * 24 * time.Hour
	}
	if cfg.InitialHistory <= 0 {
		cfg.InitialHistory = 730 * 24 * time.Hour
	}
	if cfg.DefaultValidity <= 0 {
		cfg.DefaultValidity = 90 * 24 * time.Hour
	}
	return &BankManager{Provider: provider, Config: cfg, Now: time.Now, Notify: notifications.Notify, SendMail: mail.Send}
}

func (m *BankManager) now() time.Time {
	if m.Now == nil {
		return time.Now().UTC()
	}
	return m.Now().UTC()
}

// credentialsAAD binds the encrypted private key to its user and provider
func credentialsAAD(userID uuid.UUID) []byte {
	return []byte("provider_credentials:" + userID.String() + ":" + models.BankProviderEnableBanking)
}

// sessionAAD binds the encrypted session id to its connection
func sessionAAD(connectionID uuid.UUID) []byte {
	return []byte("bank_connections:" + connectionID.String())
}

func randomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// keyHint identifies a key without revealing it (end of the public key fingerprint)
func keyHint(creds enablebanking.Credentials) string {
	n := hex.EncodeToString(creds.PrivateKey.N.Bytes())
	if len(n) < 4 {
		return "••••"
	}
	return "••••" + n[len(n)-4:]
}

// bankError converts an error of the bank flow to a gRPC status error
func bankError(err error, internalMessage string) error {
	if _, ok := status.FromError(err); ok && err != nil {
		return err // already a status error
	}
	switch {
	case errors.Is(err, enablebanking.ErrInvalidCredentials), errors.Is(err, models.ErrBankCredentialsInvalid):
		return status.Error(codes.FailedPrecondition, models.ErrBankCredentialsInvalid.Error())
	case errors.Is(err, enablebanking.ErrInvalidPrivateKey):
		return status.Error(codes.InvalidArgument, models.ErrBankPrivateKeyInvalid.Error())
	case errors.Is(err, enablebanking.ErrSessionExpired), errors.Is(err, models.ErrBankSessionExpired):
		return status.Error(codes.FailedPrecondition, models.ErrBankSessionExpired.Error())
	case errors.Is(err, models.ErrBankCredentialsMissing):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, models.ErrBankConnectionNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, models.ErrBankStateInvalid), errors.Is(err, models.ErrBankASPSPInvalid),
		errors.Is(err, models.ErrBankCountryInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, models.ErrBankAuthorizationDenied):
		return status.Error(codes.FailedPrecondition, err.Error())
	}
	var apiErr *enablebanking.APIError
	if errors.As(err, &apiErr) || errors.Is(err, context.DeadlineExceeded) {
		return status.Error(codes.Unavailable, models.ErrBankProviderUnavailable.Error())
	}
	return status.Error(codes.Internal, internalMessage)
}

// credentials returns the decrypted credentials of a user (ErrBankCredentialsMissing without)
func (m *BankManager) credentials(userID uuid.UUID) (enablebanking.Credentials, error) {
	stored, ok, err := repositories.Banks().GetProviderCredentials(userID, models.BankProviderEnableBanking)
	if err != nil {
		return enablebanking.Credentials{}, err
	}
	if !ok {
		return enablebanking.Credentials{}, models.ErrBankCredentialsMissing
	}
	keyring := crypto.K()
	if keyring == nil {
		return enablebanking.Credentials{}, crypto.ErrMissingKey
	}
	plaintext, err := keyring.Decrypt(stored.Envelope(), credentialsAAD(userID))
	if err != nil {
		return enablebanking.Credentials{}, err
	}
	defer wipeBytes(plaintext)
	key, err := enablebanking.ParsePrivateKey(plaintext)
	if err != nil {
		return enablebanking.Credentials{}, err
	}
	return enablebanking.Credentials{ApplicationID: stored.ApplicationID, PrivateKey: key}, nil
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// sessionID decrypts the session id of a connection
func (m *BankManager) sessionID(rec repositories.BankConnectionRecord) (string, error) {
	if !rec.HasSession() {
		return "", models.ErrBankSessionExpired
	}
	keyring := crypto.K()
	if keyring == nil {
		return "", crypto.ErrMissingKey
	}
	plaintext, err := keyring.Decrypt(rec.SessionEnvelope(), sessionAAD(rec.ID))
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// SetCredentials validates the application (GET /application) and stores the encrypted private key
func (m *BankManager) SetCredentials(ctx context.Context, userID uuid.UUID, input models.BankCredentialsInput) (models.BankCredentialsStatus, error) {
	input.Normalize()
	if ok, err := input.IsValid(); !ok {
		return models.BankCredentialsStatus{}, status.Error(codes.InvalidArgument, err.Error())
	}
	key, err := enablebanking.ParsePrivateKey([]byte(input.PrivateKey))
	if err != nil {
		return models.BankCredentialsStatus{}, status.Error(codes.InvalidArgument, models.ErrBankPrivateKeyInvalid.Error())
	}
	creds := enablebanking.Credentials{ApplicationID: input.ApplicationID, PrivateKey: key}
	if _, err := m.Provider.GetApplication(ctx, creds); err != nil {
		zap.L().Warn("Validate bank credentials", zap.String("user_id", userID.String()), zap.Error(err))
		return models.BankCredentialsStatus{}, bankError(err, "Failed to validate credentials")
	}

	keyring := crypto.K()
	if keyring == nil {
		return models.BankCredentialsStatus{}, status.Error(codes.Internal, "Failed to store credentials")
	}
	env, err := keyring.Encrypt([]byte(input.PrivateKey), credentialsAAD(userID))
	if err != nil {
		zap.L().Error("Encrypt bank credentials", zap.String("user_id", userID.String()))
		return models.BankCredentialsStatus{}, status.Error(codes.Internal, "Failed to store credentials")
	}
	hint := keyHint(creds)
	updatedAt, err := repositories.Banks().UpsertProviderCredentials(repositories.StoredProviderCredentials{
		UserID: userID, Provider: models.BankProviderEnableBanking, ApplicationID: input.ApplicationID,
		Environment: input.Environment, EncryptedPayload: env.Ciphertext, PayloadNonce: env.Nonce,
		EncryptedDEK: env.EncryptedDEK, DEKNonce: env.DEKNonce, KeyVersion: env.KeyVersion, Hint: hint,
	})
	if err != nil {
		zap.L().Error("Store bank credentials", zap.String("user_id", userID.String()), zap.Error(err))
		return models.BankCredentialsStatus{}, status.Error(codes.Internal, "Failed to store credentials")
	}
	return models.BankCredentialsStatus{HasCredentials: true, ApplicationID: input.ApplicationID,
		Environment: input.Environment, Hint: hint, UpdatedAt: &updatedAt}, nil
}

// GetCredentials returns the status of the stored credentials (never the key)
func (m *BankManager) GetCredentials(userID uuid.UUID) (models.BankCredentialsStatus, error) {
	stored, ok, err := repositories.Banks().GetProviderCredentials(userID, models.BankProviderEnableBanking)
	if err != nil {
		zap.L().Error("Get bank credentials", zap.String("user_id", userID.String()), zap.Error(err))
		return models.BankCredentialsStatus{}, status.Error(codes.Internal, "Failed to get credentials")
	}
	if !ok {
		return models.BankCredentialsStatus{HasCredentials: false}, nil
	}
	updatedAt := stored.UpdatedAt
	return models.BankCredentialsStatus{HasCredentials: true, ApplicationID: stored.ApplicationID,
		Environment: stored.Environment, Hint: stored.Hint, UpdatedAt: &updatedAt}, nil
}

// DeleteCredentials deletes the stored credentials (the connections then stop synchronizing)
func (m *BankManager) DeleteCredentials(userID uuid.UUID) error {
	if err := repositories.Banks().DeleteProviderCredentials(userID, models.BankProviderEnableBanking); err != nil {
		zap.L().Error("Delete bank credentials", zap.String("user_id", userID.String()), zap.Error(err))
		return status.Error(codes.Internal, "Failed to delete credentials")
	}
	return nil
}

func normalizeCountry(country string) (string, error) {
	country = strings.ToUpper(strings.TrimSpace(country))
	if len(country) != 2 || country[0] < 'A' || country[0] > 'Z' || country[1] < 'A' || country[1] > 'Z' {
		return "", models.ErrBankCountryInvalid
	}
	return country, nil
}

// ListASPSPs returns the banks of a country
func (m *BankManager) ListASPSPs(ctx context.Context, userID uuid.UUID, country string) ([]models.BankASPSP, error) {
	country, err := normalizeCountry(country)
	if err != nil {
		return nil, bankError(err, "")
	}
	creds, err := m.credentials(userID)
	if err != nil {
		return nil, bankError(err, "Failed to read credentials")
	}
	list, err := m.Provider.ListASPSPs(ctx, creds, country)
	if err != nil {
		zap.L().Warn("List banks", zap.Error(err))
		return nil, bankError(err, "Failed to list banks")
	}
	out := make([]models.BankASPSP, 0, len(list))
	for _, a := range list {
		psu := a.PSUTypes
		if psu == nil {
			psu = []string{}
		}
		out = append(out, models.BankASPSP{Name: a.Name, Country: a.Country, Logo: a.Logo, BIC: a.BIC, Beta: a.Beta,
			MaximumConsentValidityDays: int(a.MaximumConsentValidity / 86400), PSUTypes: psu})
	}
	return out, nil
}

// consentValidity returns the longest consent accepted by a bank (DefaultValidity when unknown)
func (m *BankManager) consentValidity(ctx context.Context, creds enablebanking.Credentials, name, country string) (time.Duration, error) {
	list, err := m.Provider.ListASPSPs(ctx, creds, country)
	if err != nil {
		return 0, err
	}
	for _, a := range list {
		if strings.EqualFold(a.Name, name) && strings.EqualFold(a.Country, country) {
			if a.MaximumConsentValidity > 0 {
				return time.Duration(a.MaximumConsentValidity) * time.Second, nil
			}
			return m.Config.DefaultValidity, nil
		}
	}
	return 0, models.ErrBankASPSPInvalid
}

// authorize stores a new state for a connection and starts the authorization at the bank
func (m *BankManager) authorize(ctx context.Context, creds enablebanking.Credentials, rec repositories.BankConnectionRecord, state string) (string, error) {
	validity, err := m.consentValidity(ctx, creds, rec.ASPSPName, rec.ASPSPCountry)
	if err != nil {
		return "", err
	}
	// a minute of margin: the bank refuses a validity above its maximum
	validUntil := m.now().Add(validity - time.Minute)
	response, err := m.Provider.StartAuth(ctx, creds, enablebanking.AuthRequest{
		Access:      enablebanking.Access{ValidUntil: validUntil},
		ASPSP:       enablebanking.ASPSPRef{Name: rec.ASPSPName, Country: rec.ASPSPCountry},
		State:       state,
		RedirectURL: m.Config.RedirectURL,
		PSUType:     "personal",
	})
	if err != nil {
		return "", err
	}
	return response.URL, nil
}

// StartConnection creates a pending connection and returns the URL of the bank
func (m *BankManager) StartConnection(ctx context.Context, userID uuid.UUID, input models.BankConnectionInput) (models.BankAuthURL, error) {
	country, err := normalizeCountry(input.ASPSPCountry)
	if err != nil {
		return models.BankAuthURL{}, bankError(err, "")
	}
	name := strings.TrimSpace(input.ASPSPName)
	if name == "" || len(name) > 100 {
		return models.BankAuthURL{}, bankError(models.ErrBankASPSPInvalid, "")
	}
	creds, err := m.credentials(userID)
	if err != nil {
		return models.BankAuthURL{}, bankError(err, "Failed to read credentials")
	}
	state, err := randomState()
	if err != nil {
		return models.BankAuthURL{}, status.Error(codes.Internal, "Failed to start connection")
	}
	expires := m.now().Add(m.Config.StateTTL)
	rec := repositories.BankConnectionRecord{ID: uuid.New(), UserID: userID, Provider: models.BankProviderEnableBanking,
		ASPSPName: name, ASPSPCountry: country, Status: models.BankStatusPending, AuthState: &state, AuthStateExpiresAt: &expires}
	if err := repositories.Banks().CreateConnection(rec); err != nil {
		zap.L().Error("Create bank connection", zap.Error(err))
		return models.BankAuthURL{}, status.Error(codes.Internal, "Failed to start connection")
	}
	url, err := m.authorize(ctx, creds, rec, state)
	if err != nil {
		zap.L().Warn("Start bank authorization", zap.String("connection_id", rec.ID.String()), zap.Error(err))
		code := errorCode(err)
		_ = repositories.Banks().UpdateStatus(rec.ID, models.BankStatusError, &code)
		return models.BankAuthURL{}, bankError(err, "Failed to start connection")
	}
	return models.BankAuthURL{URL: url, ConnectionID: rec.ID}, nil
}

// RenewConnection starts a new authorization on an existing connection (accounts and history are kept)
func (m *BankManager) RenewConnection(ctx context.Context, userID, id uuid.UUID) (models.BankAuthURL, error) {
	rec, ok, err := repositories.Banks().GetConnection(userID, id)
	if err != nil {
		return models.BankAuthURL{}, status.Error(codes.Internal, "Failed to get connection")
	}
	if !ok {
		return models.BankAuthURL{}, bankError(models.ErrBankConnectionNotFound, "")
	}
	creds, err := m.credentials(userID)
	if err != nil {
		return models.BankAuthURL{}, bankError(err, "Failed to read credentials")
	}
	state, err := randomState()
	if err != nil {
		return models.BankAuthURL{}, status.Error(codes.Internal, "Failed to renew connection")
	}
	if err := repositories.Banks().SetAuthState(userID, id, state, m.now().Add(m.Config.StateTTL)); err != nil {
		return models.BankAuthURL{}, bankError(err, "Failed to renew connection")
	}
	url, err := m.authorize(ctx, creds, rec, state)
	if err != nil {
		zap.L().Warn("Renew bank authorization", zap.String("connection_id", id.String()), zap.Error(err))
		return models.BankAuthURL{}, bankError(err, "Failed to renew connection")
	}
	return models.BankAuthURL{URL: url, ConnectionID: id}, nil
}

// errorCode is a short, secret free, description of an error (stored as last_error)
func errorCode(err error) string {
	var apiErr *enablebanking.APIError
	switch {
	case errors.Is(err, enablebanking.ErrSessionExpired):
		return models.ErrBankSessionExpired.Error()
	case errors.Is(err, enablebanking.ErrInvalidCredentials):
		return models.ErrBankCredentialsInvalid.Error()
	case errors.Is(err, models.ErrBankCredentialsMissing), errors.Is(err, models.ErrBankAuthorizationDenied),
		errors.Is(err, models.ErrBankASPSPInvalid):
		return err.Error()
	case errors.As(err, &apiErr):
		if apiErr.Code != "" {
			return "provider:" + apiErr.Code
		}
		return models.ErrBankProviderUnavailable.Error()
	}
	return models.ErrBankProviderUnavailable.Error()
}

// CompleteConnection handles the callback of the bank: the single use state identifies the connection and its
// user, the code is exchanged for a session, the accounts are linked and a first synchronization is started.
func (m *BankManager) CompleteConnection(ctx context.Context, state, code, callbackError string) (repositories.BankConnectionRecord, error) {
	state = strings.TrimSpace(state)
	if state == "" {
		return repositories.BankConnectionRecord{}, bankError(models.ErrBankStateInvalid, "")
	}
	rec, ok, err := repositories.Banks().ConsumeState(state, m.now())
	if err != nil {
		zap.L().Error("Consume bank state", zap.Error(err))
		return repositories.BankConnectionRecord{}, status.Error(codes.Internal, "Failed to complete connection")
	}
	if !ok {
		return repositories.BankConnectionRecord{}, bankError(models.ErrBankStateInvalid, "")
	}
	fail := func(err error) (repositories.BankConnectionRecord, error) {
		code := errorCode(err)
		// a failed renewal keeps the current session and status
		if rec.Status == models.BankStatusPending {
			_ = repositories.Banks().UpdateStatus(rec.ID, models.BankStatusError, &code)
		}
		return rec, bankError(err, "Failed to complete connection")
	}
	if callbackError != "" || strings.TrimSpace(code) == "" {
		return fail(models.ErrBankAuthorizationDenied)
	}

	creds, err := m.credentials(rec.UserID)
	if err != nil {
		return fail(err)
	}
	session, err := m.Provider.CreateSession(ctx, creds, code)
	if err != nil {
		zap.L().Warn("Create bank session", zap.String("connection_id", rec.ID.String()), zap.Error(err))
		return fail(err)
	}
	keyring := crypto.K()
	if keyring == nil {
		return fail(crypto.ErrMissingKey)
	}
	env, err := keyring.Encrypt([]byte(session.SessionID), sessionAAD(rec.ID))
	if err != nil {
		return fail(err)
	}
	oldSession := ""
	if rec.HasSession() {
		oldSession, _ = m.sessionID(rec)
	}
	validUntil := session.Access.ValidUntil
	if validUntil.IsZero() {
		validUntil = m.now().Add(m.Config.DefaultValidity)
	}
	if err := repositories.Banks().ActivateConnection(rec.ID, env, validUntil); err != nil {
		zap.L().Error("Activate bank connection", zap.String("connection_id", rec.ID.String()), zap.Error(err))
		return rec, status.Error(codes.Internal, "Failed to complete connection")
	}

	links := make([]repositories.BankAccountLink, 0, len(session.Accounts))
	for _, a := range session.Accounts {
		name := a.Name
		if name == "" {
			name = a.Product
		}
		links = append(links, repositories.BankAccountLink{UID: a.UID, IBAN: a.AccountID.IBAN, Name: name, Currency: a.Currency})
	}
	if _, err := repositories.Banks().LinkAccounts(rec.UserID, rec.ID, rec.ASPSPName, links); err != nil {
		zap.L().Error("Link bank accounts", zap.String("connection_id", rec.ID.String()), zap.Error(err))
		return rec, status.Error(codes.Internal, "Failed to link accounts")
	}

	// the previous session (renewal) is revoked at the bank, best effort
	if oldSession != "" && oldSession != session.SessionID {
		if err := m.Provider.DeleteSession(ctx, creds, oldSession); err != nil {
			zap.L().Warn("Revoke previous bank session", zap.String("connection_id", rec.ID.String()), zap.Error(err))
		}
	}

	// first synchronization in the background: the user is redirected without waiting for it
	go func(id uuid.UUID) {
		syncCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if _, _, err := m.SyncConnectionWithTrigger(syncCtx, uuid.Nil, id, models.SyncTriggerInitial); err != nil {
			zap.L().Warn("First bank synchronization", zap.String("connection_id", id.String()), zap.Error(err))
		}
	}(rec.ID)

	updated, _, err := repositories.Banks().GetConnection(uuid.Nil, rec.ID)
	if err != nil {
		return rec, nil
	}
	return updated, nil
}

// ListConnections returns the connections of a user
func (m *BankManager) ListConnections(userID uuid.UUID) ([]models.BankConnection, error) {
	list, err := repositories.Banks().ListConnections(userID)
	if err != nil {
		zap.L().Error("List bank connections", zap.Error(err))
		return nil, status.Error(codes.Internal, "Failed to list connections")
	}
	out := make([]models.BankConnection, 0, len(list))
	for _, rec := range list {
		out = append(out, rec.ToModel())
	}
	return out, nil
}

// SyncConnection fetches the transactions and balances of the accounts of a connection (manual trigger)
// (from the last synchronization minus SyncOverlap). userID scopes the connection unless uuid.Nil (scheduler).
func (m *BankManager) SyncConnection(ctx context.Context, userID, id uuid.UUID) (imported, duplicates int, err error) {
	return m.SyncConnectionWithTrigger(ctx, userID, id, models.SyncTriggerManual)
}

// SyncConnectionWithTrigger synchronizes a connection; every linked account gets a run in the sync history
// (sync_runs) with the given trigger, its counts and its outcome.
func (m *BankManager) SyncConnectionWithTrigger(ctx context.Context, userID, id uuid.UUID, trigger models.SyncTrigger) (imported, duplicates int, err error) {
	rec, ok, err := repositories.Banks().GetConnection(userID, id)
	if err != nil {
		return 0, 0, status.Error(codes.Internal, "Failed to get connection")
	}
	if !ok {
		return 0, 0, bankError(models.ErrBankConnectionNotFound, "")
	}
	accounts, err := repositories.Banks().ConnectionAccounts(rec.ID)
	if err != nil {
		return 0, 0, status.Error(codes.Internal, "Failed to list accounts")
	}
	runs := m.startSyncRuns(accounts, trigger)
	results := make(map[uuid.UUID]repositories.BankSyncRunResult, len(accounts))
	defer func() { m.finishSyncRuns(runs, results, err) }()

	if rec.Status == models.BankStatusExpired || rec.Status == models.BankStatusRevoked || !rec.HasSession() {
		return 0, 0, bankError(models.ErrBankSessionExpired, "")
	}
	creds, err := m.credentials(rec.UserID)
	if err != nil {
		return 0, 0, m.syncFailed(rec, err)
	}
	if _, err := m.sessionID(rec); err != nil {
		return 0, 0, m.syncFailed(rec, err)
	}

	started := m.now()
	from := started.Add(-m.Config.InitialHistory)
	if rec.LastSyncedAt != nil {
		from = rec.LastSyncedAt.Add(-m.Config.SyncOverlap)
	}
	for _, account := range accounts {
		txs, err := m.Provider.Transactions(ctx, creds, account.UID, from)
		if err != nil {
			return imported, duplicates, m.syncFailed(rec, err)
		}
		data := repositories.BankImport{Account: account, Transactions: enablebanking.MapTransactions(txs)}
		if runID, ok := runs[account.ID]; ok {
			data.SyncRunID = &runID
		}
		balances, err := m.Provider.Balances(ctx, creds, account.UID)
		if err != nil {
			return imported, duplicates, m.syncFailed(rec, err)
		}
		if amount, currency, asOf, ok := enablebanking.BookedBalance(balances); ok {
			data.Balance = &repositories.BankBalance{Amount: amount, Currency: currency, AsOf: asOf}
		}
		in, dup, err := repositories.Banks().ImportBankData(data)
		if err != nil {
			zap.L().Error("Import bank data", zap.String("account_id", account.ID.String()), zap.Error(err))
			return imported, duplicates, status.Error(codes.Internal, "Failed to store transactions")
		}
		results[account.ID] = repositories.BankSyncRunResult{Status: models.SyncRunSuccess, Imported: in, Duplicates: dup}
		imported += in
		duplicates += dup
	}
	ReclassifyBankTransactions(rec.UserID)
	if err := repositories.Banks().MarkSynced(rec.ID, started); err != nil {
		zap.L().Error("Mark bank connection synced", zap.String("connection_id", rec.ID.String()), zap.Error(err))
	}
	return imported, duplicates, nil
}

// startSyncRuns records a running sync run per account (best effort: an account without a run is not tracked)
func (m *BankManager) startSyncRuns(accounts []repositories.BankLinkedAccount, trigger models.SyncTrigger) map[uuid.UUID]uuid.UUID {
	runs := make(map[uuid.UUID]uuid.UUID, len(accounts))
	at := m.now()
	for _, account := range accounts {
		runID, ok, err := repositories.Banks().StartSyncRun(account.ID, trigger, at)
		if err != nil {
			zap.L().Warn("Start bank sync run", zap.String("account_id", account.ID.String()), zap.Error(err))
			continue
		}
		if ok {
			runs[account.ID] = runID
		}
	}
	return runs
}

// runError converts the error of a synchronization to the error code and detail of its runs
func runError(err error) (string, string) {
	code, detail := "internal", "unexpected error"
	if st, ok := status.FromError(err); ok && err != nil {
		detail = st.Message()
		if st.Code() != codes.Internal && st.Code() != codes.Unknown {
			code = st.Message()
		}
	}
	return ledger.Truncate(code, 50), detail
}

// finishSyncRuns stores the outcome of the runs: the accounts synchronized before an error succeeded, the others
// fail with the error of the synchronization
func (m *BankManager) finishSyncRuns(runs map[uuid.UUID]uuid.UUID, results map[uuid.UUID]repositories.BankSyncRunResult, syncErr error) {
	at := m.now()
	for accountID, runID := range runs {
		result, ok := results[accountID]
		if !ok {
			if syncErr == nil {
				result = repositories.BankSyncRunResult{Status: models.SyncRunSuccess}
			} else {
				code, detail := runError(syncErr)
				result = repositories.BankSyncRunResult{Status: models.SyncRunError, ErrorCode: &code, ErrorDetail: &detail}
			}
		}
		if err := repositories.Banks().FinishSyncRun(runID, at, result); err != nil {
			zap.L().Warn("Finish bank sync run", zap.String("run_id", runID.String()), zap.Error(err))
		}
	}
}

// syncFailed records a synchronization error; an expired session moves the connection to expired (and notifies)
func (m *BankManager) syncFailed(rec repositories.BankConnectionRecord, err error) error {
	code := errorCode(err)
	if errors.Is(err, enablebanking.ErrSessionExpired) {
		if uerr := repositories.Banks().UpdateStatus(rec.ID, models.BankStatusExpired, &code); uerr != nil {
			zap.L().Error("Expire bank connection", zap.Error(uerr))
		}
		if rec.LastNotifiedThreshold == nil || *rec.LastNotifiedThreshold != 0 {
			zero := 0
			_ = repositories.Banks().SetExpiryStatus(rec.ID, models.BankStatusExpired, &zero)
			m.notifyConsent(rec, models.NotificationBankConsentExpired, 0, 0)
		}
	} else if uerr := repositories.Banks().UpdateStatus(rec.ID, rec.Status, &code); uerr != nil {
		zap.L().Error("Record bank error", zap.Error(uerr))
	}
	zap.L().Warn("Bank synchronization failed", zap.String("connection_id", rec.ID.String()), zap.String("code", code))
	return bankError(err, "Failed to synchronize")
}

// DeleteConnection revokes the session at the bank (best effort) and deletes the connection (accounts are kept)
func (m *BankManager) DeleteConnection(ctx context.Context, userID, id uuid.UUID, archiveAccounts bool) error {
	rec, ok, err := repositories.Banks().GetConnection(userID, id)
	if err != nil {
		return status.Error(codes.Internal, "Failed to get connection")
	}
	if !ok {
		return bankError(models.ErrBankConnectionNotFound, "")
	}
	if rec.HasSession() && rec.Status != models.BankStatusExpired && rec.Status != models.BankStatusRevoked {
		if creds, err := m.credentials(userID); err == nil {
			if session, err := m.sessionID(rec); err == nil {
				if err := m.Provider.DeleteSession(ctx, creds, session); err != nil {
					zap.L().Warn("Revoke bank session", zap.String("connection_id", id.String()), zap.Error(err))
				}
			}
		}
	}
	if err := repositories.Banks().DeleteConnection(userID, id, archiveAccounts); err != nil {
		return bankError(err, "Failed to delete connection")
	}
	return nil
}

// ---- gRPC methods ----

func (s *Service) bank() (*BankManager, error) {
	if s.Bank == nil || repositories.Banks() == nil {
		return nil, status.Error(codes.Unavailable, models.ErrBankProviderUnavailable.Error())
	}
	return s.Bank, nil
}

func parseUser(userID string) (uuid.UUID, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	return id, nil
}

// SetBankCredentials implements the SetBankCredentials RPC method (the key is never logged nor returned)
func (s *Service) SetBankCredentials(ctx context.Context, req *transactionpb.SetBankCredentialsRequest) (*transactionpb.BankCredentialsResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.BankCredentialsResponse{}, err
	}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return &transactionpb.BankCredentialsResponse{}, err
	}
	result, err := m.SetCredentials(ctx, userID, models.BankCredentialsInput{
		ApplicationID: req.GetApplicationId(), PrivateKey: req.GetPrivateKeyPem(), Environment: req.GetEnvironment()})
	if err != nil {
		return &transactionpb.BankCredentialsResponse{}, err
	}
	return mappers.BankCredentialsStatusToProto(result), nil
}

// GetBankCredentials implements the GetBankCredentials RPC method
func (s *Service) GetBankCredentials(ctx context.Context, req *transactionpb.GetBankCredentialsRequest) (*transactionpb.BankCredentialsResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.BankCredentialsResponse{}, err
	}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return &transactionpb.BankCredentialsResponse{}, err
	}
	result, err := m.GetCredentials(userID)
	if err != nil {
		return &transactionpb.BankCredentialsResponse{}, err
	}
	return mappers.BankCredentialsStatusToProto(result), nil
}

// DeleteBankCredentials implements the DeleteBankCredentials RPC method
func (s *Service) DeleteBankCredentials(ctx context.Context, req *transactionpb.DeleteBankCredentialsRequest) (*transactionpb.DeleteBankCredentialsResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.DeleteBankCredentialsResponse{}, err
	}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return &transactionpb.DeleteBankCredentialsResponse{}, err
	}
	return &transactionpb.DeleteBankCredentialsResponse{}, m.DeleteCredentials(userID)
}

// ListBankASPSPs implements the ListBankASPSPs RPC method
func (s *Service) ListBankASPSPs(ctx context.Context, req *transactionpb.ListBankASPSPsRequest) (*transactionpb.ListBankASPSPsResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.ListBankASPSPsResponse{}, err
	}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return &transactionpb.ListBankASPSPsResponse{}, err
	}
	list, err := m.ListASPSPs(ctx, userID, req.GetCountry())
	if err != nil {
		return &transactionpb.ListBankASPSPsResponse{}, err
	}
	return &transactionpb.ListBankASPSPsResponse{Aspsps: mappers.BankASPSPsToProto(list)}, nil
}

// StartBankConnection implements the StartBankConnection RPC method
func (s *Service) StartBankConnection(ctx context.Context, req *transactionpb.StartBankConnectionRequest) (*transactionpb.BankAuthResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.BankAuthResponse{}, err
	}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return &transactionpb.BankAuthResponse{}, err
	}
	result, err := m.StartConnection(ctx, userID, models.BankConnectionInput{ASPSPName: req.GetAspspName(), ASPSPCountry: req.GetAspspCountry()})
	if err != nil {
		return &transactionpb.BankAuthResponse{}, err
	}
	return &transactionpb.BankAuthResponse{Url: result.URL, ConnectionId: result.ConnectionID.String()}, nil
}

// RenewBankConnection implements the RenewBankConnection RPC method
func (s *Service) RenewBankConnection(ctx context.Context, req *transactionpb.RenewBankConnectionRequest) (*transactionpb.BankAuthResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.BankAuthResponse{}, err
	}
	userID, id, err := parseIDs(req.GetUserId(), req.GetId(), "connection")
	if err != nil {
		return &transactionpb.BankAuthResponse{}, err
	}
	result, err := m.RenewConnection(ctx, userID, id)
	if err != nil {
		return &transactionpb.BankAuthResponse{}, err
	}
	return &transactionpb.BankAuthResponse{Url: result.URL, ConnectionId: result.ConnectionID.String()}, nil
}

// CompleteBankConnection implements the CompleteBankConnection RPC method (callback of the bank)
func (s *Service) CompleteBankConnection(ctx context.Context, req *transactionpb.CompleteBankConnectionRequest) (*transactionpb.CompleteBankConnectionResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.CompleteBankConnectionResponse{}, err
	}
	rec, err := m.CompleteConnection(ctx, req.GetState(), req.GetCode(), req.GetError())
	if err != nil {
		return &transactionpb.CompleteBankConnectionResponse{}, err
	}
	return &transactionpb.CompleteBankConnectionResponse{ConnectionId: rec.ID.String(), UserId: rec.UserID.String()}, nil
}

// ListBankConnections implements the ListBankConnections RPC method
func (s *Service) ListBankConnections(ctx context.Context, req *transactionpb.ListBankConnectionsRequest) (*transactionpb.ListBankConnectionsResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.ListBankConnectionsResponse{}, err
	}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return &transactionpb.ListBankConnectionsResponse{}, err
	}
	list, err := m.ListConnections(userID)
	if err != nil {
		return &transactionpb.ListBankConnectionsResponse{}, err
	}
	out := make([]*transactionpb.BankConnection, 0, len(list))
	for _, c := range list {
		out = append(out, mappers.BankConnectionToProto(c))
	}
	return &transactionpb.ListBankConnectionsResponse{Connections: out}, nil
}

// SyncBankConnection implements the SyncBankConnection RPC method
func (s *Service) SyncBankConnection(ctx context.Context, req *transactionpb.SyncBankConnectionRequest) (*transactionpb.SyncBankConnectionResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.SyncBankConnectionResponse{}, err
	}
	userID, id, err := parseIDs(req.GetUserId(), req.GetId(), "connection")
	if err != nil {
		return &transactionpb.SyncBankConnectionResponse{}, err
	}
	imported, duplicates, err := m.SyncConnection(ctx, userID, id)
	if err != nil {
		return &transactionpb.SyncBankConnectionResponse{}, err
	}
	response := &transactionpb.SyncBankConnectionResponse{Imported: int32(imported), Duplicates: int32(duplicates)}
	if rec, ok, err := repositories.Banks().GetConnection(userID, id); err == nil && ok {
		response.Connection = mappers.BankConnectionToProto(rec.ToModel())
	}
	return response, nil
}

// DeleteBankConnection implements the DeleteBankConnection RPC method
func (s *Service) DeleteBankConnection(ctx context.Context, req *transactionpb.DeleteBankConnectionRequest) (*transactionpb.DeleteBankConnectionResponse, error) {
	m, err := s.bank()
	if err != nil {
		return &transactionpb.DeleteBankConnectionResponse{}, err
	}
	userID, id, err := parseIDs(req.GetUserId(), req.GetId(), "connection")
	if err != nil {
		return &transactionpb.DeleteBankConnectionResponse{}, err
	}
	return &transactionpb.DeleteBankConnectionResponse{}, m.DeleteConnection(ctx, userID, id, req.GetArchiveAccounts())
}

// ReclassifyBankTransactions recomputes the classification of the bank transactions of a user (interest, fees,
// internal transfers between their accounts); a failure is logged, the synchronization itself succeeded
func ReclassifyBankTransactions(userID uuid.UUID) {
	updated, err := repositories.Banks().ReclassifyBankTransactions(userID)
	if err != nil {
		zap.L().Error("Reclassify bank transactions", zap.String("user_id", userID.String()), zap.Error(err))
		return
	}
	if updated > 0 {
		zap.L().Info("Reclassified bank transactions", zap.String("user_id", userID.String()), zap.Int("updated", updated))
	}
}

// ReclassifyAllBankTransactions runs the classification for every user owning bank transactions (startup pass:
// the transactions imported before the classifier existed are classified once, the next passes change nothing)
func ReclassifyAllBankTransactions() {
	users, err := repositories.Banks().BankUsers()
	if err != nil {
		zap.L().Error("List bank users", zap.Error(err))
		return
	}
	for _, userID := range users {
		ReclassifyBankTransactions(userID)
	}
}
