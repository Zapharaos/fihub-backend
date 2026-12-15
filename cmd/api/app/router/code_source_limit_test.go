package router

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

// TestLimitByCodeSource checks that the strict email limit only applies when an email is sent
func TestLimitByCodeSource(t *testing.T) {
	run := func(t *testing.T, enabled bool, statusErr error) []int {
		ctrl := gomock.NewController(t)
		utils := mocks.NewMockApiUtils(ctrl)
		utils.EXPECT().GetUserIDFromContext(gomock.Any()).Return("user-1", true).AnyTimes()
		handlers.ReplaceGlobals(utils)
		auth := mocks.NewMockAuthServiceClient(ctrl)
		auth.EXPECT().GetTwoFactorStatus(gomock.Any(), gomock.Any()).Return(&authpb.GetTwoFactorStatusResponse{Enabled: enabled}, statusErr).AnyTimes()
		clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))

		// Email limit: 1 request per hour
		handler := limitByCodeSource(limitByClientIP(1, time.Hour))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		var statuses []int
		for i := 0; i < 3; i++ {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/user/me/password/otp", nil))
			statuses = append(statuses, w.Code)
		}
		return statuses
	}

	t.Run("email code: strict limit", func(t *testing.T) {
		assert.Equal(t, []int{200, 429, 429}, run(t, false, nil))
	})
	t.Run("authenticator code: two-factor limit", func(t *testing.T) {
		assert.Equal(t, []int{200, 200, 200}, run(t, true, nil))
	})
	t.Run("status unknown: strict limit", func(t *testing.T) {
		assert.Equal(t, []int{200, 429, 429}, run(t, false, errors.New("down")))
	})
}
