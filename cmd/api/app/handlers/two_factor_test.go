package handlers_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestGetToken_TwoFactorChallenge(t *testing.T) {
	ctrl := gomock.NewController(t)
	auth := mocks.NewMockAuthServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))
	auth.EXPECT().GenerateToken(gomock.Any(), gomock.Any()).Return(&authpb.GenerateTokenResponse{TwoFactorRequired: true, ChallengeToken: "chal"}, nil)

	body, _ := json.Marshal(models.UserWithPassword{Password: "p", User: models.User{Email: "e"}})
	rec := serveAs(t, http.MethodPost, "/token", "/token", handlers.GetToken, body, "application/json", "", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, rec.Result().Cookies(), "no session cookie before the second factor")
	var out models.TokenResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.True(t, out.TwoFactorRequired)
	assert.Equal(t, "chal", out.ChallengeToken)
	assert.Empty(t, out.Token)
}

func TestVerifyTwoFactorLoginHandler(t *testing.T) {
	ctrl := gomock.NewController(t)
	auth := mocks.NewMockAuthServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))

	// Missing fields
	rec := serveAs(t, http.MethodPost, "/2fa", "/2fa", handlers.VerifyTwoFactorLogin, []byte(`{"code":"1"}`), "application/json", "", "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Expired challenge
	auth.EXPECT().VerifyTwoFactorLogin(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Unauthenticated, "two-factor-challenge-expired"))
	rec = serveAs(t, http.MethodPost, "/2fa", "/2fa", handlers.VerifyTwoFactorLogin, []byte(`{"challenge_token":"c","code":"123456"}`), "application/json", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Success sets the cookie
	auth.EXPECT().VerifyTwoFactorLogin(gomock.Any(), &authpb.VerifyTwoFactorLoginRequest{ChallengeToken: "c", Code: "123456", UserAgent: "", IpAddress: "192.0.2.1"}).
		Return(&authpb.GenerateTokenResponse{Token: "jwt"}, nil)
	rec = serveAs(t, http.MethodPost, "/2fa", "/2fa", handlers.VerifyTwoFactorLogin, []byte(`{"challenge_token":"c","code":"123456"}`), "application/json", "", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotEmpty(t, rec.Result().Cookies())
}

func TestTwoFactorSettingsHandlers(t *testing.T) {
	userID := uuid.New().String()
	ctrl := gomock.NewController(t)
	auth := mocks.NewMockAuthServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))

	// Unauthenticated
	rec := serveAs(t, http.MethodGet, "/", "/", handlers.GetTwoFactorStatus, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Status
	enabledAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	auth.EXPECT().GetTwoFactorStatus(gomock.Any(), &authpb.GetTwoFactorStatusRequest{UserId: userID}).
		Return(&authpb.GetTwoFactorStatusResponse{Enabled: true, EnabledAt: timestamppb.New(enabledAt), RecoveryCodesRemaining: 9}, nil)
	rec = serveAs(t, http.MethodGet, "/", "/", handlers.GetTwoFactorStatus, nil, "", userID, "")
	require.Equal(t, http.StatusOK, rec.Code)
	var st models.TwoFactorStatus
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &st))
	assert.True(t, st.Enabled)
	assert.Equal(t, 9, st.RecoveryCodesRemaining)

	// Setup
	auth.EXPECT().BeginTwoFactorSetup(gomock.Any(), &authpb.BeginTwoFactorSetupRequest{UserId: userID}).
		Return(&authpb.BeginTwoFactorSetupResponse{Secret: "S", OtpauthUri: "otpauth://totp/x", QrCode: "data:image/png;base64,x"}, nil)
	rec = serveAs(t, http.MethodPost, "/setup", "/setup", handlers.BeginTwoFactorSetup, nil, "", userID, "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

	// Confirm: empty code refused before any call
	rec = serveAs(t, http.MethodPost, "/confirm", "/confirm", handlers.ConfirmTwoFactorSetup, []byte(`{}`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	auth.EXPECT().ConfirmTwoFactorSetup(gomock.Any(), &authpb.ConfirmTwoFactorSetupRequest{UserId: userID, Code: "123456"}).
		Return(&authpb.RecoveryCodesResponse{RecoveryCodes: []string{"aaaaa-bbbbb"}}, nil)
	rec = serveAs(t, http.MethodPost, "/confirm", "/confirm", handlers.ConfirmTwoFactorSetup, []byte(`{"code":"123456"}`), "application/json", userID, "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "aaaaa-bbbbb")

	// Disable with a wrong code
	auth.EXPECT().DisableTwoFactor(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "two-factor-code-invalid"))
	rec = serveAs(t, http.MethodPost, "/disable", "/disable", handlers.DisableTwoFactor, []byte(`{"code":"000000"}`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Disable
	auth.EXPECT().DisableTwoFactor(gomock.Any(), gomock.Any()).Return(&authpb.DisableTwoFactorResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodPost, "/disable", "/disable", handlers.DisableTwoFactor, []byte(`{"code":"123456"}`), "application/json", userID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	// Regenerate
	auth.EXPECT().RegenerateRecoveryCodes(gomock.Any(), gomock.Any()).Return(&authpb.RecoveryCodesResponse{RecoveryCodes: []string{"x"}}, nil)
	rec = serveAs(t, http.MethodPost, "/rc", "/rc", handlers.RegenerateRecoveryCodes, []byte(`{"code":"123456"}`), "application/json", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
}
