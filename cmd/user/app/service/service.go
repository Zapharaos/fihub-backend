package service

import (
	"context"
	"github.com/Zapharaos/fihub-backend/cmd/user/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"net/http"
	"strings"
)

// Service is the implementation of the UserService interface.
type Service struct {
	userpb.UnimplementedUserServiceServer
}

// CreateUser implements the CreateUser RPC method.
func (s *Service) CreateUser(ctx context.Context, req *userpb.CreateUserRequest) (*userpb.CreateUserResponse, error) {
	// Construct the user input object
	userInputCreate := models.UserInputCreate{
		UserInputPassword: models.UserInputPassword{
			UserWithPassword: models.UserWithPassword{
				User: models.User{
					ID:        uuid.New(),
					Email:     req.GetEmail(),
					FirstName: strings.TrimSpace(req.GetFirstName()),
					LastName:  strings.TrimSpace(req.GetLastName()),
				},
				Password: req.GetPassword(),
			},
			Confirmation: req.GetConfirmation(),
		},
		Checkbox: req.GetCheckbox(),
	}

	// Validate user
	if ok, err := userInputCreate.IsValid(); !ok {
		zap.L().Warn("User is not valid", zap.Error(err))
		return &userpb.CreateUserResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	// Convert to UserWithPassword
	userWithPassword := userInputCreate.UserWithPassword

	// Verify user existence
	exists, err := repositories.R().Exists(userWithPassword.Email)
	if err != nil {
		zap.L().Error("Check user exists", zap.Error(err))
		return &userpb.CreateUserResponse{}, status.Error(codes.Internal, err.Error())
	}
	if exists {
		zap.L().Warn("User already exists", zap.String("email", userWithPassword.Email))
		return &userpb.CreateUserResponse{}, status.Error(codes.AlreadyExists, "email-used")
	}

	// Create user
	userID, err := repositories.R().Create(userWithPassword)
	if err != nil {
		zap.L().Error("PostUser.Create", zap.Error(err))
		return &userpb.CreateUserResponse{}, status.Error(codes.Internal, err.Error())
	}

	// Get user back from database
	user, found, err := repositories.R().Get(userID)
	if err != nil {
		zap.L().Error("Cannot get user", zap.String("uuid", userID.String()), zap.Error(err))
		return &userpb.CreateUserResponse{}, status.Error(codes.Internal, err.Error())
	}
	if !found {
		zap.L().Error("User not found after creation", zap.String("uuid", userID.String()))
		return &userpb.CreateUserResponse{}, status.Error(codes.Internal, "User not found after creation")
	}

	return &userpb.CreateUserResponse{
		User: mappers.UserToProto(user),
	}, nil
}

// GetUser implements the GetUser RPC method.
func (s *Service) GetUser(ctx context.Context, req *userpb.GetUserRequest) (*userpb.GetUserResponse, error) {
	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetId()), zap.Error(err))
		return &userpb.GetUserResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	// Check user permissions
	err = security.Facade().CheckPermission(ctx, "admin.users.read", userID)
	if err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return &userpb.GetUserResponse{}, err
	}

	// the user default accessible data
	user, found, err := repositories.R().Get(userID)
	if err != nil {
		zap.L().Error("GetUser.Get", zap.Error(err))
		return &userpb.GetUserResponse{}, status.Error(codes.Internal, err.Error())
	}
	if !found {
		zap.L().Warn("User not found", zap.String("uuid", userID.String()))
		return &userpb.GetUserResponse{}, status.Error(codes.NotFound, "User not found")
	}

	return &userpb.GetUserResponse{
		User: mappers.UserToProto(user),
	}, nil
}

// GetByEmail implements the GetByEmail RPC method.
func (s *Service) GetByEmail(ctx context.Context, req *userpb.GetByEmailRequest) (*userpb.GetByEmailResponse, error) {
	user, found, err := repositories.R().GetByEmail(req.GetEmail())
	if err != nil {
		zap.L().Error("GetByEmail.GetByEmail", zap.Error(err))
		return &userpb.GetByEmailResponse{}, status.Error(codes.Internal, err.Error())
	}
	if !found {
		zap.L().Warn("User not found", zap.String("email", req.GetEmail()))
		return &userpb.GetByEmailResponse{}, status.Error(codes.NotFound, "User not found")
	}

	return &userpb.GetByEmailResponse{
		User: mappers.UserToProto(user),
	}, nil
}

// UpdateUser implements the UpdateUser RPC method.
func (s *Service) UpdateUser(ctx context.Context, req *userpb.UpdateUserRequest) (*userpb.UpdateUserResponse, error) {
	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetId()), zap.Error(err))
		return &userpb.UpdateUserResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	err = security.Facade().CheckPermission(ctx, "admin.users.update", userID)
	if err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return &userpb.UpdateUserResponse{}, err
	}

	// Construct the user object
	user := models.User{
		ID:        userID,
		Email:     req.GetEmail(),
		FirstName: strings.TrimSpace(req.GetFirstName()),
		LastName:  strings.TrimSpace(req.GetLastName()),
	}

	// Validate user
	if ok, err := user.IsValid(); !ok {
		zap.L().Warn("User is not valid", zap.Error(err))
		return &userpb.UpdateUserResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	// Update user
	err = repositories.R().Update(user)
	if err != nil {
		zap.L().Error("PutUser.Update", zap.Error(err))
		return &userpb.UpdateUserResponse{}, status.Error(codes.Internal, err.Error())
	}

	// Get user back from database
	user, found, err := repositories.R().Get(userID)
	if err != nil {
		zap.L().Error("Cannot get user", zap.String("uuid", userID.String()), zap.Error(err))
		return &userpb.UpdateUserResponse{}, status.Error(codes.Internal, err.Error())
	}
	if !found {
		zap.L().Error("User not found after update", zap.String("uuid", userID.String()))
		return &userpb.UpdateUserResponse{}, status.Error(codes.Internal, "User not found after update")
	}

	return &userpb.UpdateUserResponse{
		User: mappers.UserToProto(user),
	}, nil
}

// UpdateUserPassword implements the UpdateUserPassword RPC method.
func (s *Service) UpdateUserPassword(ctx context.Context, req *userpb.UpdateUserPasswordRequest) (*userpb.UpdateUserPasswordResponse, error) {
	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetId()), zap.Error(err))
		return &userpb.UpdateUserPasswordResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	err = security.Facade().CheckPermission(ctx, "admin.users.update", userID)
	if err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return &userpb.UpdateUserPasswordResponse{}, err
	}

	// Construct the user input object
	userInputPassword := models.UserInputPassword{
		UserWithPassword: models.UserWithPassword{
			User: models.User{
				ID: userID,
			},
			Password: req.GetPassword(),
		},
		Confirmation: req.GetConfirmation(),
	}

	// Validate password
	if ok, err := userInputPassword.IsValidPassword(); !ok {
		zap.L().Warn("User is not valid", zap.Error(err))
		return &userpb.UpdateUserPasswordResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	// Update password
	err = repositories.R().UpdateWithPassword(userInputPassword.UserWithPassword)
	if err != nil {
		zap.L().Error("PutUser.UpdatePassword", zap.Error(err))
		return &userpb.UpdateUserPasswordResponse{}, status.Error(codes.Internal, err.Error())
	}

	return &userpb.UpdateUserPasswordResponse{
		Success: true,
	}, nil
}

// DeleteUser implements the DeleteUser RPC method.
func (s *Service) DeleteUser(ctx context.Context, req *userpb.DeleteUserRequest) (*userpb.DeleteUserResponse, error) {
	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetId()), zap.Error(err))
		return &userpb.DeleteUserResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	err = security.Facade().CheckPermission(ctx, "admin.users.delete", userID)
	if err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return &userpb.DeleteUserResponse{}, err
	}

	err = repositories.R().Delete(userID)
	if err != nil {
		zap.L().Error("DeleteUser.Delete", zap.Error(err))
		return &userpb.DeleteUserResponse{}, status.Error(codes.Internal, err.Error())
	}

	return &userpb.DeleteUserResponse{
		Success: true,
	}, nil
}

// ListUsers implements the ListUsers RPC method.
func (s *Service) ListUsers(ctx context.Context, req *userpb.ListUsersRequest) (*userpb.ListUsersResponse, error) {
	// Check user permissions
	err := security.Facade().CheckPermission(ctx, "admin.users.list")
	if err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return &userpb.ListUsersResponse{}, err
	}

	// List users
	users, err := repositories.R().List()
	if err != nil {
		zap.L().Error("GetUsers.List", zap.Error(err))
		return &userpb.ListUsersResponse{}, status.Error(codes.Internal, err.Error())
	}

	return &userpb.ListUsersResponse{
		Users: mappers.UsersToProto(users),
	}, nil
}

// AuthenticateUser implements the AuthenticateUser RPC method.
func (s *Service) AuthenticateUser(ctx context.Context, req *userpb.AuthenticateUserRequest) (*userpb.AuthenticateUserResponse, error) {
	// Try to authenticate the user
	user, found, err := repositories.R().Authenticate(req.Email, req.Password)
	if err != nil || !found {
		zap.L().Error("AuthenticateUser", zap.Error(err))
		return &userpb.AuthenticateUserResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	return &userpb.AuthenticateUserResponse{
		User: mappers.UserToProto(user),
	}, nil
}

// parseSelfUserID parses the user ID of a request and checks that the caller may update this user
func parseSelfUserID(ctx context.Context, id string, permission string) (uuid.UUID, error) {
	userID, err := uuid.Parse(id)
	if err != nil {
		zap.L().Error("Invalid user ID", zap.String("user_id", id), zap.Error(err))
		return uuid.Nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	if err = security.Facade().CheckPermission(ctx, permission, userID); err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return uuid.Nil, err
	}
	return userID, nil
}

// getUserOrError reads a user back from the database
func getUserOrError(userID uuid.UUID) (models.User, error) {
	user, found, err := repositories.R().Get(userID)
	if err != nil {
		zap.L().Error("Cannot get user", zap.String("uuid", userID.String()), zap.Error(err))
		return models.User{}, status.Error(codes.Internal, err.Error())
	}
	if !found {
		return models.User{}, status.Error(codes.NotFound, "User not found")
	}
	return user, nil
}

// UpdateUserPreferences implements the UpdateUserPreferences RPC method.
func (s *Service) UpdateUserPreferences(ctx context.Context, req *userpb.UpdateUserPreferencesRequest) (*userpb.UpdateUserPreferencesResponse, error) {
	userID, err := parseSelfUserID(ctx, req.GetId(), "admin.users.update")
	if err != nil {
		return &userpb.UpdateUserPreferencesResponse{}, err
	}

	prefs := models.UserPreferences{}
	if req.AnalysisCurrency != nil {
		currency := models.NormalizeCurrency(req.GetAnalysisCurrency())
		if !models.IsValidCurrency(currency) {
			return &userpb.UpdateUserPreferencesResponse{}, status.Error(codes.InvalidArgument, models.ErrCurrencyInvalid.Error())
		}
		prefs.AnalysisCurrency = &currency
	}
	if req.HideAmounts != nil {
		hide := req.GetHideAmounts()
		prefs.HideAmounts = &hide
	}
	if req.AlertMoveThreshold != nil {
		threshold := req.GetAlertMoveThreshold()
		if !models.IsValidAlertMoveThreshold(threshold) {
			return &userpb.UpdateUserPreferencesResponse{}, status.Error(codes.InvalidArgument, models.ErrAlertThresholdInvalid.Error())
		}
		prefs.AlertMoveThreshold = &threshold
	}
	prefs.AlertStrongMove = req.AlertStrongMove
	prefs.AlertSyncBroken = req.AlertSyncBroken
	prefs.AlertMissingPrice = req.AlertMissingPrice
	prefs.AlertConsentExpiring = req.AlertConsentExpiring
	prefs.RecapDaily, prefs.RecapWeekly, prefs.RecapMonthly = req.RecapDaily, req.RecapWeekly, req.RecapMonthly
	prefs.RecapYearly = req.RecapYearly
	if req.DateFormat != nil {
		format := req.GetDateFormat()
		if !models.IsValidDateFormat(format) {
			return &userpb.UpdateUserPreferencesResponse{}, status.Error(codes.InvalidArgument, models.ErrDateFormatInvalid.Error())
		}
		prefs.DateFormat = &format
	}

	if err = repositories.R().UpdatePreferences(userID, prefs); err != nil {
		zap.L().Error("UpdateUserPreferences", zap.Error(err))
		return &userpb.UpdateUserPreferencesResponse{}, status.Error(codes.Internal, err.Error())
	}

	user, err := getUserOrError(userID)
	if err != nil {
		return &userpb.UpdateUserPreferencesResponse{}, err
	}
	return &userpb.UpdateUserPreferencesResponse{User: mappers.UserToProto(user)}, nil
}

// SetUserAvatar implements the SetUserAvatar RPC method.
func (s *Service) SetUserAvatar(ctx context.Context, req *userpb.SetUserAvatarRequest) (*userpb.SetUserAvatarResponse, error) {
	userID, err := parseSelfUserID(ctx, req.GetId(), "admin.users.update")
	if err != nil {
		return &userpb.SetUserAvatarResponse{}, err
	}

	// The MIME type is sniffed from the bytes: the client-supplied type is never trusted
	data := req.GetData()
	if len(data) == 0 || len(data) > models.AvatarMaxBytes {
		return &userpb.SetUserAvatarResponse{}, status.Error(codes.InvalidArgument, models.ErrAvatarTooLarge.Error())
	}
	switch mimeType := http.DetectContentType(data); mimeType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		if err = repositories.R().SetAvatar(userID, mimeType, data); err != nil {
			zap.L().Error("SetUserAvatar", zap.Error(err))
			return &userpb.SetUserAvatarResponse{}, status.Error(codes.Internal, err.Error())
		}
	default:
		return &userpb.SetUserAvatarResponse{}, status.Error(codes.InvalidArgument, models.ErrAvatarInvalidType.Error())
	}

	user, err := getUserOrError(userID)
	if err != nil {
		return &userpb.SetUserAvatarResponse{}, err
	}
	return &userpb.SetUserAvatarResponse{User: mappers.UserToProto(user)}, nil
}

// GetUserAvatar implements the GetUserAvatar RPC method.
func (s *Service) GetUserAvatar(ctx context.Context, req *userpb.GetUserAvatarRequest) (*userpb.GetUserAvatarResponse, error) {
	userID, err := parseSelfUserID(ctx, req.GetId(), "admin.users.read")
	if err != nil {
		return &userpb.GetUserAvatarResponse{}, err
	}

	avatar, found, err := repositories.R().GetAvatar(userID)
	if err != nil {
		zap.L().Error("GetUserAvatar", zap.Error(err))
		return &userpb.GetUserAvatarResponse{}, status.Error(codes.Internal, err.Error())
	}
	if !found {
		return &userpb.GetUserAvatarResponse{}, status.Error(codes.NotFound, "Avatar not found")
	}
	return &userpb.GetUserAvatarResponse{
		MimeType:  avatar.MimeType,
		Data:      avatar.Data,
		UpdatedAt: timestamppb.New(avatar.UpdatedAt),
	}, nil
}

// DeleteUserAvatar implements the DeleteUserAvatar RPC method.
func (s *Service) DeleteUserAvatar(ctx context.Context, req *userpb.DeleteUserAvatarRequest) (*userpb.DeleteUserAvatarResponse, error) {
	userID, err := parseSelfUserID(ctx, req.GetId(), "admin.users.update")
	if err != nil {
		return &userpb.DeleteUserAvatarResponse{}, err
	}
	if err = repositories.R().DeleteAvatar(userID); err != nil {
		zap.L().Error("DeleteUserAvatar", zap.Error(err))
		return &userpb.DeleteUserAvatarResponse{}, status.Error(codes.Internal, err.Error())
	}
	return &userpb.DeleteUserAvatarResponse{Success: true}, nil
}
