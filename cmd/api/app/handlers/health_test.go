package handlers

import (
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/gen/go/healthpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHealthCheckHandler tests the HealthCheckHandler function
func TestHealthCheckHandler(t *testing.T) {
	apiBasePath := viper.GetString("API_BASE_PATH")
	w := httptest.NewRecorder()
	r := httptest.NewRequest("PUT", apiBasePath+"/health", nil)

	// Set up a mock controller and a mock HealthServiceClient
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	hc := mocks.NewMockHealthServiceClient(ctrl)
	hc.EXPECT().CheckHealth(gomock.Any(), gomock.Any()).Return(&healthpb.HealthStatus{
		Status: "SERVING",
	}, nil).Times(len(healthCheckedServices))
	clients.ReplaceGlobals(clients.NewClients(
		clients.WithHealthClient(hc),
	))

	// Call the HealthCheckHandler function
	HealthCheckHandler(w, r)
	response := w.Result()
	defer response.Body.Close()

	assert.Equal(t, http.StatusOK, response.StatusCode)
}

// TestHealthCheckHandlerUnhealthy tests that a failing or not serving service makes /health unavailable
func TestHealthCheckHandlerUnhealthy(t *testing.T) {
	for name, setup := range map[string]func(hc *mocks.MockHealthServiceClient){
		"not serving": func(hc *mocks.MockHealthServiceClient) {
			hc.EXPECT().CheckHealth(gomock.Any(), gomock.Any()).Return(&healthpb.HealthStatus{Status: "NOT_SERVING"}, nil)
		},
		"error": func(hc *mocks.MockHealthServiceClient) {
			hc.EXPECT().CheckHealth(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Unavailable, "down"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			hc := mocks.NewMockHealthServiceClient(ctrl)
			setup(hc)
			clients.ReplaceGlobals(clients.NewClients(clients.WithHealthClient(hc)))

			w := httptest.NewRecorder()
			HealthCheckHandler(w, httptest.NewRequest("GET", "/health", nil))
			assert.Equal(t, http.StatusServiceUnavailable, w.Result().StatusCode)
		})
	}
}
