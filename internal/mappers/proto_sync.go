package mappers

import (
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func syncTimestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil || t.IsZero() {
		return nil
	}
	return timestamppb.New(*t)
}

func syncTime(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil || ts.AsTime().IsZero() {
		return nil
	}
	t := ts.AsTime().UTC()
	return &t
}

// SyncProvidersToProto converts providers
func SyncProvidersToProto(providers []models.SyncProvider) []*syncpb.Provider {
	result := make([]*syncpb.Provider, len(providers))
	for i, p := range providers {
		types := make([]string, len(p.AccountTypes))
		for j, t := range p.AccountTypes {
			types[j] = string(t)
		}
		result[i] = &syncpb.Provider{
			Id: p.ID, Name: p.Name, AccountTypes: types, Available: p.Available,
			Config: &syncpb.ProviderConfig{NeedsCredentials: p.Config.NeedsCredentials, NeedsAddresses: p.Config.NeedsAddresses},
		}
	}
	return result
}

// SyncProvidersFromProto converts providers
func SyncProvidersFromProto(providers []*syncpb.Provider) []models.SyncProvider {
	result := make([]models.SyncProvider, len(providers))
	for i, p := range providers {
		types := make([]models.AccountType, len(p.GetAccountTypes()))
		for j, t := range p.GetAccountTypes() {
			types[j] = models.AccountType(t)
		}
		result[i] = models.SyncProvider{
			ID: p.GetId(), Name: p.GetName(), AccountTypes: types, Available: p.GetAvailable(),
			Config: models.SyncProviderConfig{
				NeedsCredentials: p.GetConfig().GetNeedsCredentials(),
				NeedsAddresses:   p.GetConfig().GetNeedsAddresses(),
			},
		}
	}
	return result
}

// SyncConfigToProto converts a sync config
func SyncConfigToProto(c models.SyncConfig) *syncpb.SyncConfig {
	return &syncpb.SyncConfig{Addresses: c.Addresses, Chains: c.Chains}
}

// SyncConfigFromProto converts a sync config
func SyncConfigFromProto(c *syncpb.SyncConfig) models.SyncConfig {
	return models.SyncConfig{Addresses: c.GetAddresses(), Chains: c.GetChains()}
}

// SyncRunToProto converts a run
func SyncRunToProto(r models.SyncRun) *syncpb.SyncRun {
	return &syncpb.SyncRun{
		Id:          r.ID.String(),
		AccountId:   r.AccountID.String(),
		Status:      string(r.Status),
		Trigger:     string(r.Trigger),
		StartedAt:   syncTimestamp(r.StartedAt),
		FinishedAt:  syncTimestamp(r.FinishedAt),
		Imported:    int32(r.Imported),
		Duplicates:  int32(r.Duplicates),
		ErrorCode:   r.ErrorCode,
		Attempt:     int32(r.Attempt),
		CreatedAt:   timestamppb.New(r.CreatedAt),
		AccountName: r.AccountName,
		Provider:    r.Provider,
		UserId:      uuidPtrValue(r.UserID),
		UserEmail:   r.UserEmail,
		BrokerId:    uuidPtrValue(r.BrokerID),
	}
}

// SyncRunWithDetailToProto converts a run with its error detail (detail and admin views only)
func SyncRunWithDetailToProto(r models.SyncRun) *syncpb.SyncRun {
	result := SyncRunToProto(r)
	result.ErrorDetail = r.ErrorDetail
	return result
}

func uuidPtrValue(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func uuidPtrFromValue(s string) *uuid.UUID {
	id, err := uuid.Parse(s)
	if err != nil {
		return nil
	}
	return &id
}

// SyncFilterToProto converts a run filter
func SyncFilterToProto(f models.SyncRunFilter) *syncpb.SyncRunFilter {
	result := &syncpb.SyncRunFilter{Providers: f.Providers, ErrorCodes: f.ErrorCodes,
		From: syncTimestamp(f.From), To: syncTimestamp(f.To)}
	for _, s := range f.Statuses {
		result.Statuses = append(result.Statuses, string(s))
	}
	for _, t := range f.Triggers {
		result.Triggers = append(result.Triggers, string(t))
	}
	for _, id := range f.AccountIDs {
		result.AccountIds = append(result.AccountIds, id.String())
	}
	return result
}

// SyncStatsFromProto converts the run statistics
func SyncStatsFromProto(r *syncpb.AdminSyncStatsResponse) models.SyncStats {
	counts := func(in []*syncpb.SyncStatsCount) []models.SyncStatsCount {
		out := make([]models.SyncStatsCount, len(in))
		for i, c := range in {
			out[i] = models.SyncStatsCount{Key: c.GetKey(), Total: c.GetTotal(), Success: c.GetSuccess(), Error: c.GetError()}
		}
		return out
	}
	return models.SyncStats{From: timeFromProto(r.GetFrom()), To: timeFromProto(r.GetTo()), Total: r.GetTotal(),
		Success: r.GetSuccess(), Error: r.GetError(), Active: r.GetActive(), SuccessRate: r.GetSuccessRate(),
		AverageDurationMs: r.GetAverageDurationMs(), Imported: r.GetImported(), ByProvider: counts(r.GetByProvider()),
		ByErrorCode: counts(r.GetByErrorCode()), ByDay: counts(r.GetByDay())}
}

// SyncStatsToProto converts the run statistics
func SyncStatsToProto(s models.SyncStats) *syncpb.AdminSyncStatsResponse {
	counts := func(in []models.SyncStatsCount) []*syncpb.SyncStatsCount {
		out := make([]*syncpb.SyncStatsCount, len(in))
		for i, c := range in {
			out[i] = &syncpb.SyncStatsCount{Key: c.Key, Total: c.Total, Success: c.Success, Error: c.Error}
		}
		return out
	}
	return &syncpb.AdminSyncStatsResponse{From: timestamppb.New(s.From), To: timestamppb.New(s.To), Total: s.Total,
		Success: s.Success, Error: s.Error, Active: s.Active, SuccessRate: s.SuccessRate,
		AverageDurationMs: s.AverageDurationMs, Imported: s.Imported, ByProvider: counts(s.ByProvider),
		ByErrorCode: counts(s.ByErrorCode), ByDay: counts(s.ByDay)}
}

// SyncRunFromProto converts a run
func SyncRunFromProto(r *syncpb.SyncRun) models.SyncRun {
	result := models.SyncRun{
		ID:          parseUUIDOrNil(r.GetId()),
		AccountID:   parseUUIDOrNil(r.GetAccountId()),
		Status:      models.SyncRunStatus(r.GetStatus()),
		Trigger:     models.SyncTrigger(r.GetTrigger()),
		StartedAt:   syncTime(r.GetStartedAt()),
		FinishedAt:  syncTime(r.GetFinishedAt()),
		Imported:    int(r.GetImported()),
		Duplicates:  int(r.GetDuplicates()),
		ErrorCode:   r.ErrorCode,
		Attempt:     int(r.GetAttempt()),
		CreatedAt:   timeFromProto(r.GetCreatedAt()),
		ErrorDetail: r.ErrorDetail,
		AccountName: r.GetAccountName(),
		Provider:    r.Provider,
		UserID:      uuidPtrFromValue(r.GetUserId()),
		UserEmail:   r.UserEmail,
		BrokerID:    uuidPtrFromValue(r.GetBrokerId()),
	}
	result.ComputeDuration()
	return result
}

// SyncRunsFromProto converts runs (never nil)
func SyncRunsFromProto(runs []*syncpb.SyncRun) []models.SyncRun {
	result := make([]models.SyncRun, len(runs))
	for i, r := range runs {
		result[i] = SyncRunFromProto(r)
	}
	return result
}

// SyncSettingsToProto converts settings
func SyncSettingsToProto(s models.SyncSettings) *syncpb.SyncSettingsResponse {
	resp := &syncpb.SyncSettingsResponse{
		Provider:      s.Provider,
		Config:        SyncConfigToProto(s.Config),
		AutoSync:      s.AutoSync,
		LastSuccessAt: syncTimestamp(s.LastSuccessAt),
		Running:       s.Running,
	}
	if s.LastRun != nil {
		resp.LastRun = SyncRunToProto(*s.LastRun)
	}
	return resp
}

// SyncSettingsFromProto converts settings
func SyncSettingsFromProto(s *syncpb.SyncSettingsResponse) models.SyncSettings {
	result := models.SyncSettings{
		Provider:      s.Provider,
		Config:        SyncConfigFromProto(s.GetConfig()),
		AutoSync:      s.GetAutoSync(),
		LastSuccessAt: syncTime(s.GetLastSuccessAt()),
		Running:       s.GetRunning(),
	}
	if s.GetLastRun() != nil {
		run := SyncRunFromProto(s.GetLastRun())
		result.LastRun = &run
	}
	return result
}

// BalancesToProto converts balances
func BalancesToProto(balances []models.AccountBalance) []*syncpb.Balance {
	result := make([]*syncpb.Balance, len(balances))
	for i, b := range balances {
		result[i] = &syncpb.Balance{
			Asset: &syncpb.BalanceAsset{
				Id: b.Asset.ID.String(), Symbol: b.Asset.Symbol, Name: b.Asset.Name, Type: string(b.Asset.Type),
				Isin: b.Asset.ISIN, CreatedAt: timestamppb.New(b.Asset.CreatedAt), UpdatedAt: timestamppb.New(b.Asset.UpdatedAt),
			},
			Quantity: b.Quantity.String(),
			AsOf:     timestamppb.New(b.AsOf),
			Source:   b.Source,
		}
	}
	return result
}

// BalancesFromProto converts balances (never nil)
func BalancesFromProto(balances []*syncpb.Balance) []models.AccountBalance {
	result := make([]models.AccountBalance, len(balances))
	for i, b := range balances {
		quantity, _ := decimal.NewFromString(b.GetQuantity())
		a := b.GetAsset()
		result[i] = models.AccountBalance{
			Asset: models.Asset{
				ID: parseUUIDOrNil(a.GetId()), Symbol: a.GetSymbol(), Name: a.GetName(), Type: models.AssetType(a.GetType()),
				ISIN: a.Isin, CreatedAt: timeFromProto(a.GetCreatedAt()), UpdatedAt: timeFromProto(a.GetUpdatedAt()),
			},
			Quantity: quantity,
			AsOf:     timeFromProto(b.GetAsOf()),
			Source:   b.GetSource(),
		}
	}
	return result
}
