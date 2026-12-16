package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		method, pattern string
		eventType       string
		ok              bool
	}{
		{"POST", "/api/v1/transaction/", models.AuditTransactionAdd, true},
		{"PUT", "/api/v1/transaction/{id}/", models.AuditTransactionEdit, true},
		{"DELETE", "/api/v1/transaction/{id}/", models.AuditTransactionDel, true},
		{"POST", "/api/v1/import/{id}/commit/", models.AuditTransactionImp, true},
		{"DELETE", "/api/v1/import/{id}/", models.AuditTransactionDel, true},
		{"POST", "/api/v1/import/preview/", "", false},
		{"GET", "/api/v1/import/", "", false},
		{"POST", "/api/v1/account/", models.AuditAccountChange, true},
		{"PUT", "/api/v1/account/{id}/credentials/", models.AuditAccountChange, true},
		{"GET", "/api/v1/account/", "", false},
		{"PUT", "/api/v1/account/{id}/sync/", models.AuditAccountSync, true},
		{"DELETE", "/api/v1/account/{id}/sync/", models.AuditAccountSync, true},
		{"POST", "/api/v1/account/{id}/sync/run/", models.AuditAccountSync, true},
		{"POST", "/api/v1/account/{id}/sync/test/", "", false},
		{"GET", "/api/v1/account/{id}/sync/", "", false},
		{"GET", "/api/v1/transaction/export/", models.AuditTransactionExp, true},
		{"GET", "/api/v1/transaction/", "", false},
		{"GET", "/api/v1/transaction/{id}/", "", false},
		{"POST", "/api/v1/broker/", models.AuditBrokerChange, true},
		{"POST", "/api/v1/broker/{id}/image/", models.AuditBrokerChange, true},
		{"DELETE", "/api/v1/broker/{id}/user/", models.AuditUserBrokerChange, true},
		{"POST", "/api/v1/broker/user/", models.AuditUserBrokerChange, true},
		{"GET", "/api/v1/broker/", "", false},
		{"PUT", "/api/v1/security/role/{id}/permission/", models.AuditRoleChange, true},
		{"DELETE", "/api/v1/security/permission/{id}/", models.AuditPermissionChange, true},
		{"GET", "/api/v1/security/role/", "", false},
		{"PUT", "/api/v1/user/me/", models.AuditUserUpdate, true},
		{"DELETE", "/api/v1/user/me/", models.AuditUserDelete, true},
		{"DELETE", "/api/v1/user/{id}/", models.AuditUserDelete, true},
		{"PUT", "/api/v1/user/me/password/", models.AuditPasswordChange, true},
		{"POST", "/api/v1/user/me/password/otp/", "", false},
		{"POST", "/api/v1/user/me/password/otp/validate/", "", false},
		{"DELETE", "/api/v1/user/me/sessions/{id}/", models.AuditSessionRevoke, true},
		{"POST", "/api/v1/user/me/mcp/tokens/", models.AuditMCPTokenCreate, true},
		{"DELETE", "/api/v1/user/me/avatar/", models.AuditAvatarDelete, true},
		{"POST", "/api/v1/user/me/avatar/", models.AuditAvatarUpdate, true},
		{"POST", "/api/v1/auth/register/", models.AuditUserRegister, true},
		{"POST", "/api/v1/auth/register/otp/", "", false},
		{"PUT", "/api/v1/auth/password/reset/", models.AuditPasswordReset, true},
		{"POST", "/api/v1/auth/logout/", models.AuditLogout, true},
		{"PUT", "/api/v1/asset/{id}/", models.AuditAssetChange, true},
		{"PUT", "/api/v1/notification/read-all/", "", false},
		{"GET", "/api/v1/admin/audit/events/", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.pattern, func(t *testing.T) {
			eventType, _, ok := Classify(tt.method, tt.pattern, "/api/v1")
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.eventType, eventType)
		})
	}
}

func newRouter(t *testing.T, handler http.HandlerFunc) (*chi.Mux, chan *auditpb.RecordEventRequest) {
	ctrl := gomock.NewController(t)
	client := mocks.NewMockAuditServiceClient(ctrl)
	events := make(chan *auditpb.RecordEventRequest, 4)
	client.EXPECT().RecordEvent(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req *auditpb.RecordEventRequest, _ ...grpc.CallOption) (*auditpb.RecordEventResponse, error) {
			events <- req
			return &auditpb.RecordEventResponse{}, nil
		}).AnyTimes()
	t.Cleanup(clients.ReplaceGlobals(clients.NewClients(clients.WithAuditClient(client))))

	router := chi.NewRouter()
	router.Route("/transaction", func(r chi.Router) {
		r.Use(Middleware)
		r.Post("/", handler)
		r.Delete("/{id}", handler)
		r.Get("/", handler)
	})
	return router, events
}

func TestMiddleware_RecordsTheMeaningfulRequests(t *testing.T) {
	router, events := newRouter(t, func(w http.ResponseWriter, r *http.Request) {
		Annotate(r, "count", 3)
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodDelete, "/transaction/abc", nil)
	req.Header.Set("User-Agent", "agent")
	req = req.WithContext(context.WithValue(req.Context(), app.ContextKeyUserID, "user-1"))
	router.ServeHTTP(httptest.NewRecorder(), req)

	event := <-events
	assert.Equal(t, models.AuditTransactionDel, event.GetEventType())
	assert.Equal(t, "user-1", event.GetUserId())
	assert.Equal(t, "abc", event.GetResourceId())
	assert.Equal(t, models.AuditStatusSuccess, event.GetStatus())
	assert.Equal(t, "agent", event.GetUserAgent())
	assert.JSONEq(t, `{"count":3}`, event.GetMetadataJson())
}

func TestMiddleware_FailureAndSkip(t *testing.T) {
	failing, events := newRouter(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusConflict) })
	failing.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/transaction", nil))
	event := <-events
	assert.Equal(t, models.AuditTransactionAdd, event.GetEventType())
	assert.Equal(t, models.AuditStatusFailure, event.GetStatus())
	assert.JSONEq(t, `{"http_status":409}`, event.GetMetadataJson())

	skipped, events := newRouter(t, func(w http.ResponseWriter, r *http.Request) { Skip(r) })
	skipped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/transaction", nil))
	reads, _ := newRouter(t, func(w http.ResponseWriter, r *http.Request) {})
	reads.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/transaction", nil))
	assert.Len(t, events, 0)
}

func TestMiddleware_PublicRouteUser(t *testing.T) {
	router, events := newRouter(t, func(w http.ResponseWriter, r *http.Request) { SetUser(r, "user-2") })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/transaction", nil))
	assert.Equal(t, "user-2", (<-events).GetUserId())
}

func TestAnnotateOutsideMiddleware(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	assert.NotPanics(t, func() { Annotate(r, "a", 1); Skip(r); SetUser(r, "u") })
}
