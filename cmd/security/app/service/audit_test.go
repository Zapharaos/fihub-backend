package service

import (
	"context"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/geoip"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeGeoIP string

func (f fakeGeoIP) CountryForIP(string) string { return string(f) }

// allowPermission mocks the permission check
func allowPermission(t *testing.T, ctrl *gomock.Controller, allowed bool) {
	client := mocks.NewMockPublicSecurityServiceClient(ctrl)
	client.EXPECT().CheckPermission(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&securitypb.CheckPermissionResponse{HasPermission: allowed}, nil).AnyTimes()
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(client))
}

func TestAuditService_RecordEvent(t *testing.T) {
	userID := uuid.New()
	tests := []struct {
		name    string
		request *auditpb.RecordEventRequest
		code    codes.Code
	}{
		{"valid", &auditpb.RecordEventRequest{UserId: userID.String(), EventType: models.AuditTransactionAdd, IpAddress: "1.2.3.4", MetadataJson: `{"a":1}`}, codes.OK},
		{"anonymous failure", &auditpb.RecordEventRequest{EventType: models.AuditLogout, Status: models.AuditStatusFailure}, codes.OK},
		{"unknown type", &auditpb.RecordEventRequest{EventType: "hack"}, codes.InvalidArgument},
		{"invalid status", &auditpb.RecordEventRequest{EventType: models.AuditLogout, Status: "maybe"}, codes.InvalidArgument},
		{"invalid metadata", &auditpb.RecordEventRequest{EventType: models.AuditLogout, MetadataJson: `{`}, codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := mocks.NewAuditRepository(ctrl)
			t.Cleanup(audit.ReplaceGlobals(repository))
			t.Cleanup(geoip.ReplaceGlobals(fakeGeoIP("FR")))
			if tt.code == codes.OK {
				repository.EXPECT().Create(gomock.Any()).DoAndReturn(func(e models.AuditEvent) error {
					assert.Equal(t, tt.request.GetEventType(), e.EventType)
					assert.Equal(t, "FR", e.CountryCode)
					return nil
				})
			}
			_, err := (&AuditService{}).RecordEvent(context.Background(), tt.request)
			assert.Equal(t, tt.code, status.Code(err))
		})
	}
}

func TestAuditService_ListEvents(t *testing.T) {
	userID := uuid.New()
	now := time.Now().UTC()

	t.Run("permission denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		allowPermission(t, ctrl, false)
		_, err := (&AuditService{}).ListEvents(context.Background(), &auditpb.ListEventsRequest{})
		assert.Equal(t, codes.PermissionDenied, status.Code(err))
	})

	t.Run("invalid filters", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		allowPermission(t, ctrl, true)
		for _, req := range []*auditpb.ListEventsRequest{
			{UserId: "x"}, {Types: []string{"nope"}}, {Status: "maybe"}, {PageSize: 1000}, {Page: -1},
		} {
			_, err := (&AuditService{}).ListEvents(context.Background(), req)
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
		}
	})

	t.Run("filters are applied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		allowPermission(t, ctrl, true)
		repository := mocks.NewAuditRepository(ctrl)
		t.Cleanup(audit.ReplaceGlobals(repository))
		repository.EXPECT().List(gomock.Any()).DoAndReturn(func(f models.AuditEventFilter) ([]models.AuditEvent, int64, error) {
			assert.Equal(t, userID, *f.UserID)
			assert.Equal(t, []string{models.AuditLoginSuccess}, f.Types)
			assert.Equal(t, models.DefaultAuditPageSize, f.PageSize)
			assert.Equal(t, 1, f.Page)
			assert.True(t, f.From.Equal(now))
			assert.Nil(t, f.To)
			return []models.AuditEvent{{ID: uuid.New(), EventType: models.AuditLoginSuccess, OccurredAt: now}}, 1, nil
		})
		response, err := (&AuditService{}).ListEvents(context.Background(), &auditpb.ListEventsRequest{
			UserId: userID.String(), Types: []string{models.AuditLoginSuccess}, From: timestamppb.New(now),
		})
		assert.NoError(t, err)
		assert.Len(t, response.GetEvents(), 1)
		assert.Equal(t, int64(1), response.GetTotal())
	})
}

func TestAuditService_SuspiciousLoginsAndCountries(t *testing.T) {
	ctrl := gomock.NewController(t)
	allowPermission(t, ctrl, true)
	repository := mocks.NewAuditRepository(ctrl)
	t.Cleanup(audit.ReplaceGlobals(repository))
	service := &AuditService{}

	repository.EXPECT().ListSuspiciousLogins(gomock.Nil(), gomock.Nil(), 1, models.DefaultAuditPageSize).Return([]models.AuditEvent{}, int64(0), nil)
	response, err := service.ListSuspiciousLogins(context.Background(), &auditpb.ListSuspiciousLoginsRequest{})
	assert.NoError(t, err)
	assert.Empty(t, response.GetEvents())

	_, err = service.ListSuspiciousLogins(context.Background(), &auditpb.ListSuspiciousLoginsRequest{PageSize: 5000})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	repository.EXPECT().CountLoginsByCountry(gomock.Nil()).Return([]models.LoginCountryStats{{CountryCode: "FR", Count: 2, SuspiciousCount: 1}}, nil)
	countries, err := service.ListLoginCountries(context.Background(), &auditpb.ListLoginCountriesRequest{})
	assert.NoError(t, err)
	assert.Equal(t, int64(2), countries.GetCountries()[0].GetCount())

	_, err = service.ListLoginCountries(context.Background(), &auditpb.ListLoginCountriesRequest{UserId: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}
