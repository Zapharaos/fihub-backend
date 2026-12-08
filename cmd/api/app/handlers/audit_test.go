package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestListAuditEvents(t *testing.T) {
	userID := uuid.New().String()

	t.Run("filters are forwarded and the page is mapped", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		client := mocks.NewMockAuditServiceClient(ctrl)
		clients.ReplaceGlobals(clients.NewClients(clients.WithAuditClient(client)))
		client.EXPECT().ListEvents(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ interface{}, req *auditpb.ListEventsRequest, _ ...interface{}) (*auditpb.ListEventsResponse, error) {
				assert.Equal(t, userID, req.GetUserId())
				assert.Equal(t, []string{"login_success", "logout", "role_change"}, req.GetTypes())
				assert.Equal(t, "failure", req.GetStatus())
				assert.Equal(t, int32(2), req.GetPage())
				assert.Equal(t, int32(10), req.GetPageSize())
				assert.Equal(t, "2026-01-01T00:00:00Z", req.GetFrom().AsTime().Format(time.RFC3339))
				assert.Equal(t, "2026-01-31T23:59:59Z", req.GetTo().AsTime().Format("2006-01-02T15:04:05Z"))
				return &auditpb.ListEventsResponse{
					Events: []*auditpb.AuditEvent{{
						Id: uuid.New().String(), UserId: userID, UserEmail: "a@b.c", EventType: "login_success",
						CountryCode: "FR", MetadataJson: `{"a":1}`, OccurredAt: timestamppb.Now(),
					}},
					Total: 11, Page: 2, PageSize: 10,
				}, nil
			})

		url := "/audit/events?user_id=" + userID + "&type=login_success,logout&type=role_change&status=failure" +
			"&page=2&page_size=10&from=2026-01-01T00:00:00Z&to=2026-01-31T23:59:59Z"
		w := httptest.NewRecorder()
		handlers.ListAuditEvents(w, httptest.NewRequest(http.MethodGet, url, nil))

		assert.Equal(t, http.StatusOK, w.Code)
		var page models.AuditEventPage
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
		assert.Equal(t, int64(11), page.Total)
		assert.Len(t, page.Items, 1)
		assert.Equal(t, "FR", page.Items[0].CountryCode)
		assert.Equal(t, userID, page.Items[0].UserID.String())
	})

	t.Run("invalid parameters", func(t *testing.T) {
		clients.ReplaceGlobals(clients.NewClients())
		for _, url := range []string{
			"/audit/events?user_id=x", "/audit/events?from=yesterday", "/audit/events?to=x", "/audit/events?page=-1",
			"/audit/events?page_size=abc",
		} {
			w := httptest.NewRecorder()
			handlers.ListAuditEvents(w, httptest.NewRequest(http.MethodGet, url, nil))
			assert.Equal(t, http.StatusBadRequest, w.Code, url)
		}
	})

	t.Run("permission denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		client := mocks.NewMockAuditServiceClient(ctrl)
		clients.ReplaceGlobals(clients.NewClients(clients.WithAuditClient(client)))
		client.EXPECT().ListEvents(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.PermissionDenied, "denied"))
		w := httptest.NewRecorder()
		handlers.ListAuditEvents(w, httptest.NewRequest(http.MethodGet, "/audit/events", nil))
		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})
}

func TestListSuspiciousLoginsAndCountries(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := mocks.NewMockAuditServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuditClient(client)))

	client.EXPECT().ListSuspiciousLogins(gomock.Any(), gomock.Any()).Return(&auditpb.ListEventsResponse{Total: 0, Page: 1, PageSize: 25}, nil)
	w := httptest.NewRecorder()
	handlers.ListSuspiciousLogins(w, httptest.NewRequest(http.MethodGet, "/audit/suspicious-logins", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"items":[]`)

	w = httptest.NewRecorder()
	handlers.ListSuspiciousLogins(w, httptest.NewRequest(http.MethodGet, "/audit/suspicious-logins?page=0x", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)

	client.EXPECT().ListLoginCountries(gomock.Any(), gomock.Any()).Return(&auditpb.ListLoginCountriesResponse{
		Countries: []*auditpb.LoginCountry{{CountryCode: "FR", Count: 3, SuspiciousCount: 1}},
	}, nil)
	w = httptest.NewRecorder()
	handlers.ListLoginCountries(w, httptest.NewRequest(http.MethodGet, "/audit/logins-by-country", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	var stats []models.LoginCountryStats
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &stats))
	assert.Equal(t, []models.LoginCountryStats{{CountryCode: "FR", Count: 3, SuspiciousCount: 1}}, stats)

	w = httptest.NewRecorder()
	handlers.ListLoginCountries(w, httptest.NewRequest(http.MethodGet, "/audit/logins-by-country?user_id=x", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}
