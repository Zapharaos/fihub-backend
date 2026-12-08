package mappers

import (
	"encoding/json"

	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// AuditEventToProto converts a models.AuditEvent to an auditpb.AuditEvent
func AuditEventToProto(e models.AuditEvent) *auditpb.AuditEvent {
	event := &auditpb.AuditEvent{
		Id:           e.ID.String(),
		UserEmail:    derefString(e.UserEmail),
		UserName:     derefString(e.UserName),
		EventType:    e.EventType,
		ResourceType: e.ResourceType,
		ResourceId:   e.ResourceID,
		Status:       e.Status,
		IpAddress:    e.IPAddress,
		UserAgent:    e.UserAgent,
		CountryCode:  e.CountryCode,
		MetadataJson: string(e.Metadata),
		OccurredAt:   timestamppb.New(e.OccurredAt),
	}
	if e.UserID != nil {
		event.UserId = e.UserID.String()
	}
	return event
}

// AuditEventsToProto converts models.AuditEvent to auditpb.AuditEvent
func AuditEventsToProto(events []models.AuditEvent) []*auditpb.AuditEvent {
	result := make([]*auditpb.AuditEvent, len(events))
	for i, e := range events {
		result[i] = AuditEventToProto(e)
	}
	return result
}

// AuditEventFromProto converts an auditpb.AuditEvent to a models.AuditEvent
func AuditEventFromProto(e *auditpb.AuditEvent) models.AuditEvent {
	id, _ := uuid.Parse(e.GetId())
	metadata := json.RawMessage(e.GetMetadataJson())
	if !json.Valid(metadata) {
		metadata = json.RawMessage("{}")
	}
	event := models.AuditEvent{
		ID:           id,
		UserEmail:    optionalString(e.GetUserEmail()),
		UserName:     optionalString(e.GetUserName()),
		EventType:    e.GetEventType(),
		ResourceType: e.GetResourceType(),
		ResourceID:   e.GetResourceId(),
		Status:       e.GetStatus(),
		IPAddress:    e.GetIpAddress(),
		UserAgent:    e.GetUserAgent(),
		CountryCode:  e.GetCountryCode(),
		Metadata:     metadata,
		OccurredAt:   e.GetOccurredAt().AsTime(),
	}
	if userID, err := uuid.Parse(e.GetUserId()); err == nil {
		event.UserID = &userID
	}
	return event
}

// AuditEventPageFromProto converts an auditpb.ListEventsResponse to a models.AuditEventPage
func AuditEventPageFromProto(r *auditpb.ListEventsResponse) models.AuditEventPage {
	items := make([]models.AuditEvent, len(r.GetEvents()))
	for i, e := range r.GetEvents() {
		items[i] = AuditEventFromProto(e)
	}
	return models.AuditEventPage{Items: items, Total: r.GetTotal(), Page: int(r.GetPage()), PageSize: int(r.GetPageSize())}
}

// LoginCountriesFromProto converts auditpb.LoginCountry to models.LoginCountryStats (never nil)
func LoginCountriesFromProto(countries []*auditpb.LoginCountry) []models.LoginCountryStats {
	result := make([]models.LoginCountryStats, len(countries))
	for i, c := range countries {
		result[i] = models.LoginCountryStats{CountryCode: c.GetCountryCode(), Count: c.GetCount(), SuspiciousCount: c.GetSuspiciousCount()}
	}
	return result
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
