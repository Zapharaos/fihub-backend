package service

import (
	"context"
	"errors"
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

func TestTruncate(t *testing.T) {
	assert.Equal(t, "abc", truncate("abcdef", 3))
	assert.Equal(t, "abc", truncate("abc", 3))
	assert.Equal(t, "éé", truncate("ééé", 2))
}

func TestListMCPTokens(t *testing.T) {
	userID := uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	t.Cleanup(repositories.ReplaceGlobals(repository))
	service := newTestService()
	ctx := context.Background()
	now := time.Now()

	repository.EXPECT().ListMCPTokens(userID).Return([]models.MCPToken{
		{ID: uuid.New(), Name: "a", CreatedAt: now, ExpiresAt: &now, LastUsedAt: &now, RevokedAt: &now},
		{ID: uuid.New(), Name: "b", CreatedAt: now},
	}, nil)
	response, err := service.ListMCPTokens(ctx, &authpb.ListMCPTokensRequest{UserId: userID.String()})
	assert.NoError(t, err)
	assert.Len(t, response.GetTokens(), 2)
	assert.NotNil(t, response.GetTokens()[0].GetExpiresAt())
	assert.NotNil(t, response.GetTokens()[0].GetLastUsedAt())
	assert.NotNil(t, response.GetTokens()[0].GetRevokedAt())
	assert.Nil(t, response.GetTokens()[1].GetExpiresAt())

	repository.EXPECT().ListMCPTokens(userID).Return(nil, errors.New("boom"))
	_, err = service.ListMCPTokens(ctx, &authpb.ListMCPTokensRequest{UserId: userID.String()})
	assert.Equal(t, codes.Internal, status.Code(err))

	_, err = service.ListMCPTokens(ctx, &authpb.ListMCPTokensRequest{UserId: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestMCPTokenUnavailableRepository(t *testing.T) {
	t.Cleanup(repositories.ReplaceGlobals(nil))
	service := newTestService()
	ctx := context.Background()
	id := uuid.NewString()

	_, err := service.ListMCPTokens(ctx, &authpb.ListMCPTokensRequest{UserId: id})
	assert.Equal(t, codes.Unavailable, status.Code(err))
	_, err = service.CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: id})
	assert.Equal(t, codes.Unavailable, status.Code(err))
	_, err = service.RevokeMCPToken(ctx, &authpb.RevokeMCPTokenRequest{UserId: id, Id: id})
	assert.Equal(t, codes.Unavailable, status.Code(err))
	_, err = service.validatePersonalAccessToken(MCPTokenPrefix + "x")
	assert.Equal(t, codes.Unavailable, status.Code(err))
	_, err = service.ListSessions(ctx, &authpb.ListSessionsRequest{UserId: id})
	assert.Equal(t, codes.Unavailable, status.Code(err))
	_, err = service.RevokeSession(ctx, &authpb.RevokeSessionRequest{UserId: id, SessionId: id})
	assert.Equal(t, codes.Unavailable, status.Code(err))
	_, err = service.RevokeOtherSessions(ctx, &authpb.RevokeOtherSessionsRequest{UserId: id})
	assert.Equal(t, codes.Unavailable, status.Code(err))
}

func TestCreateMCPToken_Variants(t *testing.T) {
	userID := uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	notificationRepository := mocks.NewNotificationRepository(ctrl)
	notificationRepository.EXPECT().ListRules(gomock.Any()).Return(nil, nil).AnyTimes()
	t.Cleanup(repositories.ReplaceGlobals(repository))
	t.Cleanup(notifications.ReplaceGlobals(notificationRepository))
	service := newTestService()
	ctx := context.Background()

	t.Run("invalid user", func(t *testing.T) {
		_, err := service.CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: "x"})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("nil signing key", func(t *testing.T) {
		_, err := (&AuthService{}).CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: userID.String()})
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("defaults: empty name, 90 days", func(t *testing.T) {
		var stored models.MCPToken
		repository.EXPECT().CreateMCPToken(gomock.Any()).DoAndReturn(func(token models.MCPToken) error { stored = token; return nil })
		notificationRepository.EXPECT().Create(userID, models.NotificationMCPTokenNew, gomock.Any()).Return(nil)
		response, err := service.CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: userID.String(), Name: "  "})
		assert.NoError(t, err)
		assert.Equal(t, DefaultMCPTokenName, response.GetToken().GetName())
		assert.WithinDuration(t, time.Now().AddDate(0, 0, DefaultMCPTokenDays), *stored.ExpiresAt, time.Minute)
	})

	t.Run("never expires and is capped", func(t *testing.T) {
		zero, huge, negative := int32(0), int32(10000), int32(-5)
		var stored models.MCPToken
		repository.EXPECT().CreateMCPToken(gomock.Any()).DoAndReturn(func(token models.MCPToken) error { stored = token; return nil }).Times(3)
		notificationRepository.EXPECT().Create(userID, models.NotificationMCPTokenNew, gomock.Any()).Return(nil).Times(3)

		_, err := service.CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: userID.String(), ExpiresDays: &zero})
		assert.NoError(t, err)
		assert.Nil(t, stored.ExpiresAt)
		_, err = service.CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: userID.String(), ExpiresDays: &negative})
		assert.NoError(t, err)
		assert.Nil(t, stored.ExpiresAt)
		_, err = service.CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: userID.String(), ExpiresDays: &huge})
		assert.NoError(t, err)
		assert.WithinDuration(t, time.Now().AddDate(0, 0, MaxMCPTokenDays), *stored.ExpiresAt, time.Minute)
	})

	t.Run("repository error", func(t *testing.T) {
		repository.EXPECT().CreateMCPToken(gomock.Any()).Return(errors.New("boom"))
		_, err := service.CreateMCPToken(ctx, &authpb.CreateMCPTokenRequest{UserId: userID.String(), Name: strings.Repeat("x", 3)})
		assert.Equal(t, codes.Internal, status.Code(err))
	})
}

func TestRevokeMCPToken_Errors(t *testing.T) {
	userID, id := uuid.New(), uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	t.Cleanup(repositories.ReplaceGlobals(repository))
	service := newTestService()
	ctx := context.Background()

	_, err := service.RevokeMCPToken(ctx, &authpb.RevokeMCPTokenRequest{UserId: "x", Id: id.String()})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = service.RevokeMCPToken(ctx, &authpb.RevokeMCPTokenRequest{UserId: userID.String(), Id: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	repository.EXPECT().RevokeMCPToken(userID, id).Return(errors.New("boom"))
	_, err = service.RevokeMCPToken(ctx, &authpb.RevokeMCPTokenRequest{UserId: userID.String(), Id: id.String()})
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestValidatePersonalAccessToken_Errors(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	t.Cleanup(repositories.ReplaceGlobals(repository))
	service := newTestService()
	raw := MCPTokenPrefix + "abc"

	repository.EXPECT().GetMCPTokenByHash(service.hashToken(raw)).Return(models.MCPToken{}, false, errors.New("boom"))
	_, err := service.validatePersonalAccessToken(raw)
	assert.Equal(t, codes.Internal, status.Code(err))

	// A failure to record the usage does not reject the token
	token := models.MCPToken{ID: uuid.New(), UserID: uuid.New()}
	repository.EXPECT().GetMCPTokenByHash(service.hashToken(raw)).Return(token, true, nil)
	repository.EXPECT().TouchMCPToken(token.ID).Return(errors.New("boom"))
	got, err := service.validatePersonalAccessToken(raw)
	assert.NoError(t, err)
	assert.Equal(t, token.ID, got.ID)
}

func TestSessionRPCs_Errors(t *testing.T) {
	userID, sessionID := uuid.New(), uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	t.Cleanup(repositories.ReplaceGlobals(repository))
	service := newTestService()
	ctx := context.Background()
	boom := errors.New("boom")

	repository.EXPECT().ListSessions(userID).Return(nil, boom)
	_, err := service.ListSessions(ctx, &authpb.ListSessionsRequest{UserId: userID.String()})
	assert.Equal(t, codes.Internal, status.Code(err))

	_, err = service.RevokeSession(ctx, &authpb.RevokeSessionRequest{UserId: "x", SessionId: sessionID.String()})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	repository.EXPECT().RevokeSession(userID, sessionID).Return(boom)
	_, err = service.RevokeSession(ctx, &authpb.RevokeSessionRequest{UserId: userID.String(), SessionId: sessionID.String()})
	assert.Equal(t, codes.Internal, status.Code(err))

	_, err = service.RevokeOtherSessions(ctx, &authpb.RevokeOtherSessionsRequest{UserId: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = service.RevokeOtherSessions(ctx, &authpb.RevokeOtherSessionsRequest{UserId: userID.String(), CurrentSessionId: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	repository.EXPECT().RevokeOtherSessions(userID, uuid.Nil).Return(int64(0), boom)
	_, err = service.RevokeOtherSessions(ctx, &authpb.RevokeOtherSessionsRequest{UserId: userID.String()})
	assert.Equal(t, codes.Internal, status.Code(err))
}
