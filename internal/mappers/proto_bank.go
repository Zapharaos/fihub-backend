package mappers

import (
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func optionalTimeToProto(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func optionalTimeFromProto(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil {
		return nil
	}
	t := timeFromProto(ts)
	return &t
}

// BankCredentialsStatusToProto converts a models.BankCredentialsStatus
func BankCredentialsStatusToProto(s models.BankCredentialsStatus) *transactionpb.BankCredentialsResponse {
	return &transactionpb.BankCredentialsResponse{
		HasCredentials: s.HasCredentials, ApplicationId: s.ApplicationID, Environment: s.Environment, Hint: s.Hint,
		UpdatedAt: optionalTimeToProto(s.UpdatedAt),
	}
}

// BankCredentialsStatusFromProto converts a transactionpb.BankCredentialsResponse
func BankCredentialsStatusFromProto(s *transactionpb.BankCredentialsResponse) models.BankCredentialsStatus {
	return models.BankCredentialsStatus{
		HasCredentials: s.GetHasCredentials(), ApplicationID: s.GetApplicationId(), Environment: s.GetEnvironment(),
		Hint: s.GetHint(), UpdatedAt: optionalTimeFromProto(s.GetUpdatedAt()),
	}
}

// BankASPSPsToProto converts banks
func BankASPSPsToProto(list []models.BankASPSP) []*transactionpb.BankASPSP {
	out := make([]*transactionpb.BankASPSP, 0, len(list))
	for _, a := range list {
		out = append(out, &transactionpb.BankASPSP{
			Name: a.Name, Country: a.Country, Logo: a.Logo, Bic: a.BIC, Beta: a.Beta,
			MaximumConsentValidityDays: int32(a.MaximumConsentValidityDays), PsuTypes: a.PSUTypes,
		})
	}
	return out
}

// BankASPSPsFromProto converts banks
func BankASPSPsFromProto(list []*transactionpb.BankASPSP) []models.BankASPSP {
	out := make([]models.BankASPSP, 0, len(list))
	for _, a := range list {
		psu := a.GetPsuTypes()
		if psu == nil {
			psu = []string{}
		}
		out = append(out, models.BankASPSP{
			Name: a.GetName(), Country: a.GetCountry(), Logo: a.GetLogo(), BIC: a.GetBic(), Beta: a.GetBeta(),
			MaximumConsentValidityDays: int(a.GetMaximumConsentValidityDays()), PSUTypes: psu,
		})
	}
	return out
}

// BankConnectionToProto converts a models.BankConnection
func BankConnectionToProto(c models.BankConnection) *transactionpb.BankConnection {
	return &transactionpb.BankConnection{
		Id: c.ID.String(), AspspName: c.ASPSPName, AspspCountry: c.ASPSPCountry, Status: c.Status,
		ValidUntil: optionalTimeToProto(c.ValidUntil), LastSyncedAt: optionalTimeToProto(c.LastSyncedAt),
		LastError: c.LastError, CreatedAt: timestamppb.New(c.CreatedAt), AccountsCount: int32(c.AccountsCount),
	}
}

// BankConnectionFromProto converts a transactionpb.BankConnection
func BankConnectionFromProto(c *transactionpb.BankConnection) models.BankConnection {
	id, _ := uuid.Parse(c.GetId())
	return models.BankConnection{
		ID: id, ASPSPName: c.GetAspspName(), ASPSPCountry: c.GetAspspCountry(), Status: c.GetStatus(),
		ValidUntil: optionalTimeFromProto(c.GetValidUntil()), LastSyncedAt: optionalTimeFromProto(c.GetLastSyncedAt()),
		LastError: c.LastError, CreatedAt: timeFromProto(c.GetCreatedAt()), AccountsCount: int(c.GetAccountsCount()),
	}
}

// BankConnectionsFromProto converts connections
func BankConnectionsFromProto(list []*transactionpb.BankConnection) []models.BankConnection {
	out := make([]models.BankConnection, 0, len(list))
	for _, c := range list {
		out = append(out, BankConnectionFromProto(c))
	}
	return out
}
