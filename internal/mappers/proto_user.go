package mappers

import (
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
	"time"
)

// UserToProto converts a models.User to a userpb.User
func UserToProto(user models.User) *userpb.User {
	return &userpb.User{
		Id:        user.ID.String(),
		Email:     user.Email,
		CreatedAt: timestamppb.New(user.CreatedAt),
		UpdatedAt: timestamppb.New(user.UpdatedAt),

		FirstName:        user.FirstName,
		LastName:         user.LastName,
		AnalysisCurrency: user.AnalysisCurrency,
		HideAmounts:      user.HideAmounts,
		HasAvatar:        user.HasAvatar,
		AvatarUpdatedAt:  optionalTimestamp(user.AvatarUpdatedAt),

		AlertMoveThreshold:   user.AlertMoveThreshold,
		AlertStrongMove:      user.AlertStrongMove,
		AlertSyncBroken:      user.AlertSyncBroken,
		AlertMissingPrice:    user.AlertMissingPrice,
		AlertConsentExpiring: user.AlertConsentExpiring,
		RecapDaily:           user.RecapDaily,
		RecapWeekly:          user.RecapWeekly,
		RecapMonthly:         user.RecapMonthly,
		RecapYearly:          user.RecapYearly,
		DateFormat:           user.DateFormat,
	}
}

func optionalTimestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func optionalTime(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

// UserFromProto converts a userpb.User to a models.User
func UserFromProto(user *userpb.User) models.User {
	return models.User{
		ID:        uuid.MustParse(user.GetId()),
		Email:     user.GetEmail(),
		CreatedAt: user.GetCreatedAt().AsTime(),
		UpdatedAt: user.GetUpdatedAt().AsTime(),

		FirstName:        user.GetFirstName(),
		LastName:         user.GetLastName(),
		AnalysisCurrency: user.GetAnalysisCurrency(),
		HideAmounts:      user.GetHideAmounts(),
		HasAvatar:        user.GetHasAvatar(),
		AvatarUpdatedAt:  optionalTime(user.GetAvatarUpdatedAt()),

		AlertMoveThreshold:   user.GetAlertMoveThreshold(),
		AlertStrongMove:      user.GetAlertStrongMove(),
		AlertSyncBroken:      user.GetAlertSyncBroken(),
		AlertMissingPrice:    user.GetAlertMissingPrice(),
		AlertConsentExpiring: user.GetAlertConsentExpiring(),
		RecapDaily:           user.GetRecapDaily(),
		RecapWeekly:          user.GetRecapWeekly(),
		RecapMonthly:         user.GetRecapMonthly(),
		RecapYearly:          user.GetRecapYearly(),
		DateFormat:           user.GetDateFormat(),
	}
}

// UsersToProto converts a slice of models.User to a slice of userpb.User
func UsersToProto(users models.Users) []*userpb.User {
	protoUsers := make([]*userpb.User, len(users))
	for i, user := range users {
		protoUsers[i] = UserToProto(user)
	}
	return protoUsers
}

// UsersFromProto converts a slice of userpb.User to a slice of models.User
func UsersFromProto(users []*userpb.User) models.Users {
	protoUsers := make(models.Users, len(users))
	for i, user := range users {
		protoUsers[i] = UserFromProto(user)
	}
	return protoUsers
}
