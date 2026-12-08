package mappers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func Test_AuditEventRoundTrip(t *testing.T) {
	userID := uuid.New()
	email, name := "a@b.c", "Al"
	event := models.AuditEvent{
		ID: uuid.New(), UserID: &userID, UserEmail: &email, UserName: &name,
		EventType: "login_success", ResourceType: "session", ResourceID: "r1", Status: "success",
		IPAddress: "1.2.3.4", UserAgent: "ua", CountryCode: "FR",
		Metadata: json.RawMessage(`{"k":"v"}`), OccurredAt: time.Now().UTC().Truncate(time.Second),
	}
	proto := AuditEventToProto(event)
	assert.Equal(t, userID.String(), proto.UserId)
	assert.Equal(t, "a@b.c", proto.UserEmail)
	assert.Equal(t, `{"k":"v"}`, proto.MetadataJson)

	back := AuditEventFromProto(proto)
	assert.Equal(t, event.ID, back.ID)
	assert.Equal(t, userID, *back.UserID)
	assert.Equal(t, email, *back.UserEmail)
	assert.Equal(t, name, *back.UserName)
	assert.Equal(t, event.EventType, back.EventType)
	assert.JSONEq(t, `{"k":"v"}`, string(back.Metadata))
	assert.True(t, event.OccurredAt.Equal(back.OccurredAt))
}

func Test_AuditEvent_NilsAndInvalidMetadata(t *testing.T) {
	proto := AuditEventToProto(models.AuditEvent{ID: uuid.New(), OccurredAt: time.Now()})
	assert.Empty(t, proto.UserId)
	assert.Empty(t, proto.UserEmail)

	back := AuditEventFromProto(&auditpb.AuditEvent{Id: uuid.NewString(), MetadataJson: "not json", OccurredAt: proto.OccurredAt})
	assert.Nil(t, back.UserID)
	assert.Nil(t, back.UserEmail)
	assert.Nil(t, back.UserName)
	assert.JSONEq(t, "{}", string(back.Metadata))
}

func Test_AuditEventsToProto(t *testing.T) {
	events := []models.AuditEvent{{ID: uuid.New()}, {ID: uuid.New()}}
	result := AuditEventsToProto(events)
	assert.Len(t, result, 2)
	assert.Equal(t, events[1].ID.String(), result[1].Id)
	assert.Empty(t, AuditEventsToProto(nil))
}

func Test_AuditEventPageFromProto(t *testing.T) {
	page := AuditEventPageFromProto(&auditpb.ListEventsResponse{
		Events: []*auditpb.AuditEvent{{Id: uuid.NewString(), MetadataJson: "{}"}},
		Total:  5, Page: 2, PageSize: 1,
	})
	assert.Len(t, page.Items, 1)
	assert.Equal(t, 2, page.Page)
	assert.Equal(t, 1, page.PageSize)
	assert.EqualValues(t, 5, page.Total)
}

func Test_LoginCountriesFromProto(t *testing.T) {
	result := LoginCountriesFromProto([]*auditpb.LoginCountry{{CountryCode: "FR", Count: 3, SuspiciousCount: 1}})
	assert.Len(t, result, 1)
	assert.Equal(t, "FR", result[0].CountryCode)
	assert.EqualValues(t, 3, result[0].Count)
	assert.EqualValues(t, 1, result[0].SuspiciousCount)
	assert.NotNil(t, LoginCountriesFromProto(nil))
}
