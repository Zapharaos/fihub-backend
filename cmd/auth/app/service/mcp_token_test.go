package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestCreateMCPToken tests that only the hash of the token is stored and the plaintext returned once
func TestCreateMCPToken(t *testing.T) {
	userID := uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	notificationRepository := mocks.NewNotificationRepository(ctrl)
	notificationRepository.EXPECT().ListRules(gomock.Any()).Return(nil, nil).AnyTimes()
	t.Cleanup(repositories.ReplaceGlobals(repository))
	t.Cleanup(notifications.ReplaceGlobals(notificationRepository))
	service := newTestService()

	var stored models.MCPToken
	repository.EXPECT().CreateMCPToken(gomock.Any()).DoAndReturn(func(token models.MCPToken) error {
		stored = token
		return nil
	})
	notificationRepository.EXPECT().Create(userID, models.NotificationMCPTokenNew, gomock.Any()).Return(nil)

	days := int32(30)
	response, err := service.CreateMCPToken(context.Background(), &authpb.CreateMCPTokenRequest{
		UserId: userID.String(), Name: "  Claude  ", ExpiresDays: &days,
	})
	assert.NoError(t, err)
	assert.True(t, strings.HasPrefix(response.GetPlaintext(), MCPTokenPrefix))
	assert.Equal(t, "Claude", response.GetToken().GetName())
	assert.Equal(t, service.hashToken(response.GetPlaintext()), stored.TokenHash)
	assert.NotContains(t, stored.TokenHash, response.GetPlaintext())
	assert.NotNil(t, stored.ExpiresAt)
	assert.WithinDuration(t, time.Now().AddDate(0, 0, 30), *stored.ExpiresAt, time.Minute)

	// Name too long
	_, err = service.CreateMCPToken(context.Background(), &authpb.CreateMCPTokenRequest{
		UserId: userID.String(), Name: strings.Repeat("x", models.MCPTokenNameMaxLength+1),
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

// TestValidateToken_PersonalAccessToken tests the acceptance of personal access tokens
func TestValidateToken_PersonalAccessToken(t *testing.T) {
	userID := uuid.New()
	service := newTestService()
	raw := MCPTokenPrefix + "abcdef"
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	active := models.MCPToken{ID: uuid.New(), UserID: userID}

	tests := []struct {
		name     string
		token    models.MCPToken
		found    bool
		wantCode codes.Code
	}{
		{"active", active, true, codes.OK},
		{"not expired", models.MCPToken{ID: uuid.New(), UserID: userID, ExpiresAt: &future}, true, codes.OK},
		{"expired", models.MCPToken{ID: uuid.New(), UserID: userID, ExpiresAt: &past}, true, codes.Unauthenticated},
		{"revoked", models.MCPToken{ID: uuid.New(), UserID: userID, RevokedAt: &past}, true, codes.Unauthenticated},
		{"unknown", models.MCPToken{}, false, codes.Unauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := mocks.NewAuthRepository(ctrl)
			t.Cleanup(repositories.ReplaceGlobals(repository))
			repository.EXPECT().GetMCPTokenByHash(service.hashToken(raw)).Return(tt.token, tt.found, nil)
			if tt.wantCode == codes.OK {
				repository.EXPECT().TouchMCPToken(tt.token.ID).Return(nil)
			}

			response, err := service.ValidateToken(context.Background(), &authpb.ValidateTokenRequest{Token: raw})
			if tt.wantCode == codes.OK {
				assert.NoError(t, err)
				assert.Equal(t, userID.String(), response.GetUserId())
				assert.True(t, response.GetPersonalAccessToken())
				assert.Empty(t, response.GetSessionId())
				return
			}
			assert.Equal(t, tt.wantCode, status.Code(err))
		})
	}
}

// TestRevokeMCPToken tests the revocation of a token
func TestRevokeMCPToken(t *testing.T) {
	userID, id := uuid.New(), uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	t.Cleanup(repositories.ReplaceGlobals(repository))
	service := newTestService()

	repository.EXPECT().RevokeMCPToken(userID, id).Return(nil)
	_, err := service.RevokeMCPToken(context.Background(), &authpb.RevokeMCPTokenRequest{UserId: userID.String(), Id: id.String()})
	assert.NoError(t, err)

	repository.EXPECT().RevokeMCPToken(userID, id).Return(models.ErrMCPTokenNotFound)
	_, err = service.RevokeMCPToken(context.Background(), &authpb.RevokeMCPTokenRequest{UserId: userID.String(), Id: id.String()})
	assert.Equal(t, codes.NotFound, status.Code(err))
}
