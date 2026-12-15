package service

import (
	"context"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSignupSettings(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	t.Cleanup(repositories.ReplaceGlobals(repository))
	s := NewAuthService(nil)

	// Default: enabled
	repository.EXPECT().GetSetting(signupSettingKey).Return("", false, nil)
	got, err := s.GetSignupSettings(context.Background(), nil)
	assert.NoError(t, err)
	assert.True(t, got.GetEnabled())

	// Disabled by the admin
	repository.EXPECT().SetSetting(signupSettingKey, "false").Return(nil)
	repository.EXPECT().GetSetting(signupSettingKey).Return("false", true, nil).Times(2)
	got, err = s.SetSignupEnabled(context.Background(), &authpb.SetSignupEnabledRequest{Enabled: false})
	assert.NoError(t, err)
	assert.False(t, got.GetEnabled())
	assert.Equal(t, ErrSignupDisabled, requireSignupEnabled())

	// Locked by the configuration: the database is not read, the admin cannot enable
	viper.Set("SIGNUP_ENABLED", false)
	t.Cleanup(func() { viper.Set("SIGNUP_ENABLED", true) })
	got, err = s.GetSignupSettings(context.Background(), nil)
	assert.NoError(t, err)
	assert.True(t, got.GetLocked())
	assert.False(t, got.GetEnabled())
	_, err = s.SetSignupEnabled(context.Background(), &authpb.SetSignupEnabledRequest{Enabled: true})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func TestGenerateExternalToken_UnknownUserWithSignupsDisabled(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	repository.EXPECT().GetSetting(signupSettingKey).Return("false", true, nil)
	t.Cleanup(repositories.ReplaceGlobals(repository))

	userClient := mocks.NewMockUserServiceClient(ctrl)
	userClient.EXPECT().GetByEmail(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "User not found"))
	// No CreateUser call expected

	_, err := NewAuthService(userClient).GenerateExternalToken(context.Background(),
		&authpb.GenerateExternalTokenRequest{Email: "new@test.com"})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestGenerateExternalToken_EmailRequired(t *testing.T) {
	_, err := NewAuthService(nil).GenerateExternalToken(context.Background(), &authpb.GenerateExternalTokenRequest{Email: " "})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}
