// Package service implements the SyncService gRPC server
package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/sync/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/sync/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestTimeout bounds a connection test
const TestTimeout = 30 * time.Second

// Service implements syncpb.SyncServiceServer
type Service struct {
	syncpb.UnimplementedSyncServiceServer
	Engine *worker.Engine
}

func parseIDs(userID, accountID string) (uuid.UUID, uuid.UUID, error) {
	user, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, uuid.Nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	account, err := uuid.Parse(accountID)
	if err != nil {
		return uuid.Nil, uuid.Nil, status.Error(codes.InvalidArgument, "Invalid account ID")
	}
	return user, account, nil
}

// ownedAccount returns an account of the user (NotFound for another user's account)
func ownedAccount(userID, accountID string) (repositories.Account, error) {
	user, account, err := parseIDs(userID, accountID)
	if err != nil {
		return repositories.Account{}, err
	}
	a, found, err := repositories.R().GetAccount(user, account)
	if err != nil {
		zap.L().Error("Get sync account", zap.String("account_id", account.String()), zap.Error(err))
		return repositories.Account{}, status.Error(codes.Internal, "Failed to get account")
	}
	if !found {
		return repositories.Account{}, status.Error(codes.NotFound, models.ErrAccountNotFound.Error())
	}
	return a, nil
}

func internal(err error, message string, accountID uuid.UUID) error {
	zap.L().Error(message, zap.String("account_id", accountID.String()), zap.Error(err))
	return status.Error(codes.Internal, message)
}

// ListProviders implements the ListProviders RPC method
func (s *Service) ListProviders(ctx context.Context, req *syncpb.ListProvidersRequest) (*syncpb.ListProvidersResponse, error) {
	return &syncpb.ListProvidersResponse{Providers: mappers.SyncProvidersToProto(s.Engine.Registry.List())}, nil
}

// settings builds the synchronization settings of an account
func settings(account repositories.Account) (models.SyncSettings, error) {
	repo := repositories.R()
	result := models.SyncSettings{Provider: account.SyncProvider, AutoSync: account.AutoSync, Config: worker.ParseConfig(account.SyncConfig)}
	state, err := repo.GetState(account.ID)
	if err != nil {
		return result, err
	}
	result.LastSuccessAt = state.LastSuccessAt
	if result.LastRun, err = repo.LastRun(account.ID); err != nil {
		return result, err
	}
	active, err := repo.ActiveRun(account.ID)
	if err != nil {
		return result, err
	}
	result.Running = active != nil
	return result, nil
}

// GetSyncSettings implements the GetSyncSettings RPC method
func (s *Service) GetSyncSettings(ctx context.Context, req *syncpb.GetSyncSettingsRequest) (*syncpb.SyncSettingsResponse, error) {
	account, err := ownedAccount(req.GetUserId(), req.GetAccountId())
	if err != nil {
		return &syncpb.SyncSettingsResponse{}, err
	}
	result, err := settings(account)
	if err != nil {
		return &syncpb.SyncSettingsResponse{}, internal(err, "Failed to get sync settings", account.ID)
	}
	return mappers.SyncSettingsToProto(result), nil
}

// SetSyncSettings implements the SetSyncSettings RPC method: the provider must match the account type,
// be available, and its configuration valid (addresses format, credentials stored for binance)
func (s *Service) SetSyncSettings(ctx context.Context, req *syncpb.SetSyncSettingsRequest) (*syncpb.SyncSettingsResponse, error) {
	account, err := ownedAccount(req.GetUserId(), req.GetAccountId())
	if err != nil {
		return &syncpb.SyncSettingsResponse{}, err
	}
	providerID := strings.ToLower(strings.TrimSpace(req.GetProvider()))
	provider, found := s.Engine.Registry.Get(providerID)
	if !found || !provider.SupportsAccountType(account.Type) {
		return &syncpb.SyncSettingsResponse{}, status.Error(codes.InvalidArgument, models.ErrSyncProviderInvalid.Error())
	}
	if !provider.Available {
		return &syncpb.SyncSettingsResponse{}, status.Error(codes.InvalidArgument, models.ErrSyncProviderUnavailable.Error())
	}
	cfg, err := NormalizeConfig(providerID, mappers.SyncConfigFromProto(req.GetConfig()))
	if err != nil {
		return &syncpb.SyncSettingsResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	if provider.Config.NeedsCredentials {
		has, err := repositories.R().HasCredentials(account.ID)
		if err != nil {
			return &syncpb.SyncSettingsResponse{}, internal(err, "Failed to set sync settings", account.ID)
		}
		if !has {
			return &syncpb.SyncSettingsResponse{}, status.Error(codes.InvalidArgument, models.ErrSyncCredentialsRequired.Error())
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return &syncpb.SyncSettingsResponse{}, internal(err, "Failed to set sync settings", account.ID)
	}
	if err := repositories.R().SaveSettings(account.ID, providerID, raw, req.GetAutoSync()); err != nil {
		return &syncpb.SyncSettingsResponse{}, internal(err, "Failed to set sync settings", account.ID)
	}
	account.SyncProvider, account.SyncConfig, account.AutoSync = &providerID, raw, req.GetAutoSync()
	result, err := settings(account)
	if err != nil {
		return &syncpb.SyncSettingsResponse{}, internal(err, "Failed to get sync settings", account.ID)
	}
	return mappers.SyncSettingsToProto(result), nil
}

// DisableSync implements the DisableSync RPC method (the transactions are kept)
func (s *Service) DisableSync(ctx context.Context, req *syncpb.DisableSyncRequest) (*syncpb.DisableSyncResponse, error) {
	account, err := ownedAccount(req.GetUserId(), req.GetAccountId())
	if err != nil {
		return &syncpb.DisableSyncResponse{}, err
	}
	if err := repositories.R().DisableSync(account.ID); err != nil {
		return &syncpb.DisableSyncResponse{}, internal(err, "Failed to disable sync", account.ID)
	}
	return &syncpb.DisableSyncResponse{}, nil
}

// TriggerSync implements the TriggerSync RPC method: a manual run is queued. A run waiting for a retry is
// made runnable now; a running run is a conflict (sync-already-running).
func (s *Service) TriggerSync(ctx context.Context, req *syncpb.TriggerSyncRequest) (*syncpb.SyncRunResponse, error) {
	account, err := ownedAccount(req.GetUserId(), req.GetAccountId())
	if err != nil {
		return &syncpb.SyncRunResponse{}, err
	}
	if account.SyncProvider == nil {
		return &syncpb.SyncRunResponse{}, status.Error(codes.FailedPrecondition, models.ErrSyncNotConfigured.Error())
	}
	repo := repositories.R()
	run, err := repo.Enqueue(account.ID, models.SyncTriggerManual)
	if errors.Is(err, models.ErrSyncAlreadyRunning) {
		active, aerr := repo.ActiveRun(account.ID)
		if aerr != nil {
			return &syncpb.SyncRunResponse{}, internal(aerr, "Failed to trigger sync", account.ID)
		}
		if active == nil || active.Status != models.SyncRunQueued {
			return &syncpb.SyncRunResponse{}, status.Error(codes.Aborted, models.ErrSyncAlreadyRunning.Error())
		}
		run, err = repo.Expedite(active.ID)
	}
	if errors.Is(err, models.ErrSyncAlreadyRunning) {
		return &syncpb.SyncRunResponse{}, status.Error(codes.Aborted, err.Error())
	}
	if err != nil {
		return &syncpb.SyncRunResponse{}, internal(err, "Failed to trigger sync", account.ID)
	}
	return &syncpb.SyncRunResponse{Run: mappers.SyncRunToProto(run)}, nil
}

// TestSync implements the TestSync RPC method: the connector checks the stored configuration with a light
// call. Failures are InvalidArgument errors carrying the connector code (never its detail).
func (s *Service) TestSync(ctx context.Context, req *syncpb.TestSyncRequest) (*syncpb.TestSyncResponse, error) {
	account, err := ownedAccount(req.GetUserId(), req.GetAccountId())
	if err != nil {
		return &syncpb.TestSyncResponse{}, err
	}
	fail := func(err error) (*syncpb.TestSyncResponse, error) {
		e := connector.AsError(err)
		zap.L().Info("Sync test failed", zap.String("account_id", account.ID.String()), zap.String("code", e.Code))
		return &syncpb.TestSyncResponse{}, status.Error(codes.InvalidArgument, e.Code)
	}
	provider, err := s.Engine.Provider(account)
	if err != nil {
		return fail(err)
	}
	cfg, err := s.Engine.ConnectorConfig(account, provider, "")
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(ctx, TestTimeout)
	defer cancel()
	err = provider.Connector.Validate(ctx, cfg)
	cfg.Credentials = nil
	if err != nil {
		return fail(err)
	}
	return &syncpb.TestSyncResponse{Ok: true}, nil
}

// ListSyncRuns implements the ListSyncRuns RPC method
func (s *Service) ListSyncRuns(ctx context.Context, req *syncpb.ListSyncRunsRequest) (*syncpb.ListSyncRunsResponse, error) {
	account, err := ownedAccount(req.GetUserId(), req.GetAccountId())
	if err != nil {
		return &syncpb.ListSyncRunsResponse{}, err
	}
	page, pageSize, err := models.NormalizePagination(int(req.GetPage()), int(req.GetPageSize()), models.DefaultSyncRunPageSize, models.MaxPageSize)
	if err != nil {
		return &syncpb.ListSyncRunsResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	runs, total, err := repositories.R().ListRuns(account.ID, page, pageSize)
	if err != nil {
		return &syncpb.ListSyncRunsResponse{}, internal(err, "Failed to list sync runs", account.ID)
	}
	result := make([]*syncpb.SyncRun, len(runs))
	for i, r := range runs {
		result[i] = mappers.SyncRunToProto(r)
	}
	return &syncpb.ListSyncRunsResponse{Runs: result, Total: total, Page: int32(page), PageSize: int32(pageSize)}, nil
}

// ListBalances implements the ListBalances RPC method
func (s *Service) ListBalances(ctx context.Context, req *syncpb.ListBalancesRequest) (*syncpb.ListBalancesResponse, error) {
	account, err := ownedAccount(req.GetUserId(), req.GetAccountId())
	if err != nil {
		return &syncpb.ListBalancesResponse{}, err
	}
	balances, err := repositories.R().ListBalances(account.ID)
	if err != nil {
		return &syncpb.ListBalancesResponse{}, internal(err, "Failed to list balances", account.ID)
	}
	return &syncpb.ListBalancesResponse{Balances: mappers.BalancesToProto(balances)}, nil
}
