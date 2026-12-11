package mappers

import (
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// AccountToProto converts a models.Account to a transactionpb.Account
func AccountToProto(a models.Account) *transactionpb.Account {
	broker := &transactionpb.AccountBroker{
		Id:       a.Broker.ID.String(),
		Name:     a.Broker.Name,
		Disabled: a.Broker.Disabled,
	}
	if a.Broker.ImageID.Valid {
		imageID := a.Broker.ImageID.UUID.String()
		broker.ImageId = &imageID
	}
	result := &transactionpb.Account{
		Id:                a.ID.String(),
		UserId:            a.UserID.String(),
		BrokerId:          a.BrokerID.String(),
		Broker:            broker,
		Name:              a.Name,
		Type:              string(a.Type),
		Currency:          a.Currency,
		ExternalRef:       a.ExternalRef,
		Archived:          a.Archived,
		HasCredentials:    a.HasCredentials,
		TransactionsCount: a.TransactionsCount,
		CreatedAt:         timestamppb.New(a.CreatedAt),
		UpdatedAt:         timestamppb.New(a.UpdatedAt),
		SyncProvider:      a.SyncProvider,
		AutoSync:          a.AutoSync,
		LastSyncStatus:    a.LastSyncStatus,
		OpenedAt:          DateToProto(a.OpenedAt),
		TrackCash:         a.TrackCash,
	}
	if a.LastSyncAt != nil {
		result.LastSyncAt = timestamppb.New(*a.LastSyncAt)
	}
	if a.BankConnectionID != nil {
		id := a.BankConnectionID.String()
		result.BankConnectionId = &id
	}
	return result
}

// AccountFromProto converts a transactionpb.Account to a models.Account
func AccountFromProto(a *transactionpb.Account) models.Account {
	result := models.Account{
		ID:                parseUUIDOrNil(a.GetId()),
		UserID:            parseUUIDOrNil(a.GetUserId()),
		BrokerID:          parseUUIDOrNil(a.GetBrokerId()),
		Name:              a.GetName(),
		Type:              models.AccountType(a.GetType()),
		Currency:          a.GetCurrency(),
		ExternalRef:       a.ExternalRef,
		Archived:          a.GetArchived(),
		HasCredentials:    a.GetHasCredentials(),
		TransactionsCount: a.GetTransactionsCount(),
		CreatedAt:         timeFromProto(a.GetCreatedAt()),
		UpdatedAt:         timeFromProto(a.GetUpdatedAt()),
		SyncProvider:      a.SyncProvider,
		AutoSync:          a.GetAutoSync(),
		LastSyncStatus:    a.LastSyncStatus,
		OpenedAt:          DateFromProto(a.OpenedAt),
		TrackCash:         a.GetTrackCash(),
	}
	if a.BankConnectionId != nil {
		if id, err := uuid.Parse(a.GetBankConnectionId()); err == nil {
			result.BankConnectionID = &id
		}
	}
	if a.GetLastSyncAt() != nil {
		lastSyncAt := a.GetLastSyncAt().AsTime().UTC()
		result.LastSyncAt = &lastSyncAt
	}
	if b := a.GetBroker(); b != nil {
		result.Broker = models.Broker{ID: parseUUIDOrNil(b.GetId()), Name: b.GetName(), Disabled: b.GetDisabled()}
		if b.ImageId != nil {
			if imageID, err := uuid.Parse(b.GetImageId()); err == nil {
				result.Broker.ImageID = uuid.NullUUID{UUID: imageID, Valid: true}
			}
		}
	}
	return result
}

// AccountsToProto converts a slice of models.Account
func AccountsToProto(accounts []models.Account) []*transactionpb.Account {
	result := make([]*transactionpb.Account, len(accounts))
	for i, a := range accounts {
		result[i] = AccountToProto(a)
	}
	return result
}

// AccountsFromProto converts a slice of transactionpb.Account
func AccountsFromProto(accounts []*transactionpb.Account) []models.Account {
	result := make([]models.Account, len(accounts))
	for i, a := range accounts {
		result[i] = AccountFromProto(a)
	}
	return result
}

// AccountInputToProto converts a models.AccountInput
func AccountInputToProto(a models.AccountInput) *transactionpb.AccountInput {
	return &transactionpb.AccountInput{
		BrokerId:    a.BrokerID.String(),
		Name:        a.Name,
		Type:        string(a.Type),
		Currency:    a.Currency,
		ExternalRef: a.ExternalRef,
		Archived:    a.Archived,
		OpenedAt:    a.OpenedAt,
		TrackCash:   a.TrackCash,
	}
}

// AccountInputFromProto converts a transactionpb.AccountInput
func AccountInputFromProto(a *transactionpb.AccountInput) models.AccountInput {
	return models.AccountInput{
		BrokerID:    parseUUIDOrNil(a.GetBrokerId()),
		Name:        a.GetName(),
		Type:        models.AccountType(a.GetType()),
		Currency:    a.GetCurrency(),
		ExternalRef: a.ExternalRef,
		Archived:    a.GetArchived(),
		OpenedAt:    a.OpenedAt,
		TrackCash:   a.GetTrackCash(),
	}
}

// ImportRecordToProto converts a models.ImportRecord
func ImportRecordToProto(r models.ImportRecord) *transactionpb.ImportRecord {
	return &transactionpb.ImportRecord{
		Id:          r.ID.String(),
		AccountId:   r.AccountID.String(),
		AccountName: r.AccountName,
		Filename:    r.Filename,
		Preset:      r.Preset,
		Imported:    int32(r.Imported),
		Skipped:     int32(r.Skipped),
		Duplicates:  int32(r.Duplicates),
		Errors:      int32(r.Errors),
		CreatedAt:   timestamppb.New(r.CreatedAt),
	}
}

// ImportRecordFromProto converts a transactionpb.ImportRecord
func ImportRecordFromProto(r *transactionpb.ImportRecord) models.ImportRecord {
	return models.ImportRecord{
		ID:          parseUUIDOrNil(r.GetId()),
		AccountID:   parseUUIDOrNil(r.GetAccountId()),
		AccountName: r.GetAccountName(),
		Filename:    r.GetFilename(),
		Preset:      r.GetPreset(),
		Imported:    int(r.GetImported()),
		Skipped:     int(r.GetSkipped()),
		Duplicates:  int(r.GetDuplicates()),
		Errors:      int(r.GetErrors()),
		CreatedAt:   timeFromProto(r.GetCreatedAt()),
	}
}

// ImportResultToProto converts a models.ImportResult
func ImportResultToProto(r models.ImportResult) *transactionpb.CommitImportResponse {
	return &transactionpb.CommitImportResponse{
		Id:            r.ID.String(),
		Imported:      int32(r.Imported),
		Skipped:       int32(r.Skipped),
		Duplicates:    int32(r.Duplicates),
		Errors:        int32(r.Errors),
		AssetsCreated: int32(r.AssetsCreated),
	}
}

// ImportResultFromProto converts a transactionpb.CommitImportResponse
func ImportResultFromProto(r *transactionpb.CommitImportResponse) models.ImportResult {
	return models.ImportResult{
		ID:            parseUUIDOrNil(r.GetId()),
		Imported:      int(r.GetImported()),
		Skipped:       int(r.GetSkipped()),
		Duplicates:    int(r.GetDuplicates()),
		Errors:        int(r.GetErrors()),
		AssetsCreated: int(r.GetAssetsCreated()),
	}
}

// CredentialsStatusToProto converts a models.CredentialsStatus
func CredentialsStatusToProto(c models.CredentialsStatus) *transactionpb.AccountCredentialsResponse {
	resp := &transactionpb.AccountCredentialsResponse{HasCredentials: c.HasCredentials, Kind: c.Kind, Hint: c.Hint}
	if c.UpdatedAt != nil {
		resp.UpdatedAt = timestamppb.New(*c.UpdatedAt)
	}
	return resp
}

// CredentialsStatusFromProto converts a transactionpb.AccountCredentialsResponse
func CredentialsStatusFromProto(c *transactionpb.AccountCredentialsResponse) models.CredentialsStatus {
	status := models.CredentialsStatus{HasCredentials: c.GetHasCredentials(), Kind: c.GetKind(), Hint: c.GetHint()}
	if c.GetUpdatedAt() != nil {
		t := timeFromProto(c.GetUpdatedAt())
		status.UpdatedAt = &t
	}
	return status
}

// DateToProto formats an optional day as YYYY-MM-DD
func DateToProto(d *time.Time) *string {
	if d == nil {
		return nil
	}
	day := d.UTC().Format(time.DateOnly)
	return &day
}

// DateFromProto parses an optional YYYY-MM-DD day (nil when absent or invalid)
func DateFromProto(s *string) *time.Time {
	if s == nil {
		return nil
	}
	d, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return nil
	}
	return &d
}
