package service

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/user/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// permit installs a security facade granting (or denying) every permission
func permit(ctrl *gomock.Controller, granted bool) {
	client := mocks.NewMockPublicSecurityServiceClient(ctrl)
	client.EXPECT().CheckPermission(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&securitypb.CheckPermissionResponse{HasPermission: granted}, nil).AnyTimes()
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(client))
}

// png is the smallest valid PNG header (enough for the content sniffing)
var png = append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 32)...)

// TestUpdateUserPreferences tests the UpdateUserPreferences service
func TestUpdateUserPreferences(t *testing.T) {
	userID := uuid.New()
	usd, hide := "USD", true
	zero, threshold, off := 0.0, 7.5, false

	tests := []struct {
		name    string
		granted bool
		request *userpb.UpdateUserPreferencesRequest
		setup   func(r *mocks.UserRepository)
		code    codes.Code
	}{
		{"invalid id", true, &userpb.UpdateUserPreferencesRequest{Id: "x"}, func(r *mocks.UserRepository) {}, codes.InvalidArgument},
		{"permission denied", false, &userpb.UpdateUserPreferencesRequest{Id: userID.String()}, func(r *mocks.UserRepository) {}, codes.PermissionDenied},
		{"invalid currency", true, &userpb.UpdateUserPreferencesRequest{Id: userID.String(), AnalysisCurrency: func() *string { s := "€€"; return &s }()}, func(r *mocks.UserRepository) {}, codes.InvalidArgument},
		{"invalid alert threshold", true, &userpb.UpdateUserPreferencesRequest{Id: userID.String(), AlertMoveThreshold: &zero}, func(r *mocks.UserRepository) {}, codes.InvalidArgument},
		{"updates alerts", true, &userpb.UpdateUserPreferencesRequest{Id: userID.String(), AlertMoveThreshold: &threshold, AlertSyncBroken: &off}, func(r *mocks.UserRepository) {
			r.EXPECT().UpdatePreferences(userID, gomock.Any()).DoAndReturn(func(_ uuid.UUID, p models.UserPreferences) error {
				assert.Equal(t, 7.5, *p.AlertMoveThreshold)
				assert.False(t, *p.AlertSyncBroken)
				assert.Nil(t, p.AlertStrongMove)
				return nil
			})
			r.EXPECT().Get(userID).Return(models.User{ID: userID, AlertMoveThreshold: 7.5}, true, nil)
		}, codes.OK},
		{"repository error", true, &userpb.UpdateUserPreferencesRequest{Id: userID.String(), HideAmounts: &hide}, func(r *mocks.UserRepository) {
			r.EXPECT().UpdatePreferences(userID, gomock.Any()).Return(errors.New("boom"))
		}, codes.Internal},
		{"updates both", true, &userpb.UpdateUserPreferencesRequest{Id: userID.String(), AnalysisCurrency: &usd, HideAmounts: &hide}, func(r *mocks.UserRepository) {
			r.EXPECT().UpdatePreferences(userID, gomock.Any()).DoAndReturn(func(_ uuid.UUID, p models.UserPreferences) error {
				assert.Equal(t, "USD", *p.AnalysisCurrency)
				assert.True(t, *p.HideAmounts)
				return nil
			})
			r.EXPECT().Get(userID).Return(models.User{ID: userID, AnalysisCurrency: "USD", HideAmounts: true}, true, nil)
		}, codes.OK},
		{"partial update", true, &userpb.UpdateUserPreferencesRequest{Id: userID.String(), HideAmounts: &hide}, func(r *mocks.UserRepository) {
			r.EXPECT().UpdatePreferences(userID, gomock.Any()).DoAndReturn(func(_ uuid.UUID, p models.UserPreferences) error {
				assert.Nil(t, p.AnalysisCurrency)
				return nil
			})
			r.EXPECT().Get(userID).Return(models.User{ID: userID}, true, nil)
		}, codes.OK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			permit(ctrl, tt.granted)
			repository := mocks.NewUserRepository(ctrl)
			tt.setup(repository)
			repositories.ReplaceGlobals(repository)

			response, err := (&Service{}).UpdateUserPreferences(context.Background(), tt.request)
			assert.Equal(t, tt.code, status.Code(err))
			if tt.code == codes.OK {
				assert.NotNil(t, response.GetUser())
			}
		})
	}
}

// TestSetUserAvatar tests the SetUserAvatar service
func TestSetUserAvatar(t *testing.T) {
	userID := uuid.New()
	tests := []struct {
		name  string
		data  []byte
		setup func(r *mocks.UserRepository)
		code  codes.Code
	}{
		{"empty", nil, func(r *mocks.UserRepository) {}, codes.InvalidArgument},
		{"too large", bytes.Repeat([]byte{1}, models.AvatarMaxBytes+1), func(r *mocks.UserRepository) {}, codes.InvalidArgument},
		{"not an image", []byte("<html>not an image</html>"), func(r *mocks.UserRepository) {}, codes.InvalidArgument},
		{"repository error", png, func(r *mocks.UserRepository) {
			r.EXPECT().SetAvatar(userID, "image/png", gomock.Any()).Return(errors.New("boom"))
		}, codes.Internal},
		{"stores the sniffed type", png, func(r *mocks.UserRepository) {
			r.EXPECT().SetAvatar(userID, "image/png", gomock.Any()).Return(nil)
			r.EXPECT().Get(userID).Return(models.User{ID: userID, HasAvatar: true}, true, nil)
		}, codes.OK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			permit(ctrl, true)
			repository := mocks.NewUserRepository(ctrl)
			tt.setup(repository)
			repositories.ReplaceGlobals(repository)

			response, err := (&Service{}).SetUserAvatar(context.Background(), &userpb.SetUserAvatarRequest{Id: userID.String(), Data: tt.data})
			assert.Equal(t, tt.code, status.Code(err))
			if tt.code == codes.OK {
				assert.True(t, response.GetUser().GetHasAvatar())
			}
		})
	}
}

// TestGetAndDeleteUserAvatar tests the GetUserAvatar and DeleteUserAvatar services
func TestGetAndDeleteUserAvatar(t *testing.T) {
	userID := uuid.New()
	ctrl := gomock.NewController(t)
	permit(ctrl, true)
	repository := mocks.NewUserRepository(ctrl)
	repositories.ReplaceGlobals(repository)
	service := &Service{}
	ctx := context.Background()

	repository.EXPECT().GetAvatar(userID).Return(models.UserAvatar{MimeType: "image/png", Data: png}, true, nil)
	response, err := service.GetUserAvatar(ctx, &userpb.GetUserAvatarRequest{Id: userID.String()})
	assert.NoError(t, err)
	assert.Equal(t, "image/png", response.GetMimeType())
	assert.Equal(t, png, response.GetData())

	repository.EXPECT().GetAvatar(userID).Return(models.UserAvatar{}, false, nil)
	_, err = service.GetUserAvatar(ctx, &userpb.GetUserAvatarRequest{Id: userID.String()})
	assert.Equal(t, codes.NotFound, status.Code(err))

	repository.EXPECT().DeleteAvatar(userID).Return(nil)
	deleted, err := service.DeleteUserAvatar(ctx, &userpb.DeleteUserAvatarRequest{Id: userID.String()})
	assert.NoError(t, err)
	assert.True(t, deleted.GetSuccess())

	repository.EXPECT().DeleteAvatar(userID).Return(errors.New("boom"))
	_, err = service.DeleteUserAvatar(ctx, &userpb.DeleteUserAvatarRequest{Id: userID.String()})
	assert.Equal(t, codes.Internal, status.Code(err))
}

// TestUpdateUser_Names tests that the names are validated and forwarded
func TestUpdateUser_Names(t *testing.T) {
	userID := uuid.New()
	ctrl := gomock.NewController(t)
	permit(ctrl, true)
	repository := mocks.NewUserRepository(ctrl)
	repositories.ReplaceGlobals(repository)

	_, err := (&Service{}).UpdateUser(context.Background(), &userpb.UpdateUserRequest{
		Id: userID.String(), Email: "a@example.com", FirstName: string(bytes.Repeat([]byte("a"), models.NameMaxLength+1)),
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	repository.EXPECT().Update(gomock.Any()).DoAndReturn(func(u models.User) error {
		assert.Equal(t, "Ada", u.FirstName)
		assert.Equal(t, "Lovelace", u.LastName)
		return nil
	})
	repository.EXPECT().Get(userID).Return(models.User{ID: userID, FirstName: "Ada", LastName: "Lovelace"}, true, nil)
	response, err := (&Service{}).UpdateUser(context.Background(), &userpb.UpdateUserRequest{
		Id: userID.String(), Email: "a@example.com", FirstName: "  Ada ", LastName: "Lovelace",
	})
	assert.NoError(t, err)
	assert.Equal(t, "Ada", response.GetUser().GetFirstName())
}
