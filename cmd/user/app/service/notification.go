package service

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// NotificationService is the implementation of the NotificationService interface.
// Notifications only concern the user they belong to: the user ID is propagated by the gateway.
type NotificationService struct {
	notificationpb.UnimplementedNotificationServiceServer
}

// parseNotificationUser parses the user ID and checks the repository is available
func parseNotificationUser(id string) (uuid.UUID, notifications.Repository, error) {
	userID, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	repository := notifications.R()
	if repository == nil {
		return uuid.Nil, nil, status.Error(codes.Unavailable, "notifications unavailable")
	}
	return userID, repository, nil
}

func notificationError(err error) error {
	if errors.Is(err, models.ErrNotificationNotFound) {
		return status.Error(codes.NotFound, err.Error())
	}
	return status.Error(codes.Internal, err.Error())
}

func notificationToProto(n models.Notification) *notificationpb.Notification {
	out := &notificationpb.Notification{
		Id:        n.ID.String(),
		Type:      n.Type,
		Data:      string(n.Data),
		CreatedAt: timestamppb.New(n.CreatedAt),
	}
	if n.ReadAt != nil {
		out.ReadAt = timestamppb.New(*n.ReadAt)
	}
	if !json.Valid(n.Data) {
		out.Data = "{}"
	}
	return out
}

// ListNotifications implements the ListNotifications RPC method.
func (s *NotificationService) ListNotifications(ctx context.Context, req *notificationpb.ListNotificationsRequest) (*notificationpb.ListNotificationsResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return &notificationpb.ListNotificationsResponse{}, err
	}

	page, pageSize := int(req.GetPage()), int(req.GetPageSize())
	if page < 1 {
		page = models.DefaultPage
	}
	if pageSize < 1 {
		pageSize = models.DefaultTransactionPageSize
	}
	if pageSize > models.MaxPageSize {
		pageSize = models.MaxPageSize
	}

	items, total, err := repository.List(userID, req.GetOnlyUnread(), pageSize, (page-1)*pageSize)
	if err != nil {
		zap.L().Error("ListNotifications", zap.Error(err))
		return &notificationpb.ListNotificationsResponse{}, notificationError(err)
	}
	unread, err := repository.CountUnread(userID)
	if err != nil {
		zap.L().Error("ListNotifications.CountUnread", zap.Error(err))
		return &notificationpb.ListNotificationsResponse{}, notificationError(err)
	}

	response := &notificationpb.ListNotificationsResponse{
		Notifications: make([]*notificationpb.Notification, len(items)),
		Total:         total,
		Unread:        unread,
		Page:          int32(page),
		PageSize:      int32(pageSize),
	}
	for i, item := range items {
		response.Notifications[i] = notificationToProto(item)
	}
	return response, nil
}

// CountUnreadNotifications implements the CountUnreadNotifications RPC method.
func (s *NotificationService) CountUnreadNotifications(ctx context.Context, req *notificationpb.CountUnreadNotificationsRequest) (*notificationpb.CountUnreadNotificationsResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return &notificationpb.CountUnreadNotificationsResponse{}, err
	}
	unread, err := repository.CountUnread(userID)
	if err != nil {
		zap.L().Error("CountUnreadNotifications", zap.Error(err))
		return &notificationpb.CountUnreadNotificationsResponse{}, notificationError(err)
	}
	return &notificationpb.CountUnreadNotificationsResponse{Unread: unread}, nil
}

// MarkNotificationRead implements the MarkNotificationRead RPC method.
func (s *NotificationService) MarkNotificationRead(ctx context.Context, req *notificationpb.MarkNotificationReadRequest) (*notificationpb.MarkNotificationReadResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return &notificationpb.MarkNotificationReadResponse{}, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return &notificationpb.MarkNotificationReadResponse{}, status.Error(codes.InvalidArgument, "Invalid notification ID")
	}
	if err = repository.MarkRead(userID, id); err != nil {
		return &notificationpb.MarkNotificationReadResponse{}, notificationError(err)
	}
	return &notificationpb.MarkNotificationReadResponse{Success: true}, nil
}

// MarkAllNotificationsRead implements the MarkAllNotificationsRead RPC method.
func (s *NotificationService) MarkAllNotificationsRead(ctx context.Context, req *notificationpb.MarkAllNotificationsReadRequest) (*notificationpb.MarkAllNotificationsReadResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return &notificationpb.MarkAllNotificationsReadResponse{}, err
	}
	updated, err := repository.MarkAllRead(userID)
	if err != nil {
		return &notificationpb.MarkAllNotificationsReadResponse{}, notificationError(err)
	}
	return &notificationpb.MarkAllNotificationsReadResponse{Updated: updated}, nil
}

// DeleteNotification implements the DeleteNotification RPC method.
func (s *NotificationService) DeleteNotification(ctx context.Context, req *notificationpb.DeleteNotificationRequest) (*notificationpb.DeleteNotificationResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return &notificationpb.DeleteNotificationResponse{}, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return &notificationpb.DeleteNotificationResponse{}, status.Error(codes.InvalidArgument, "Invalid notification ID")
	}
	if err = repository.Delete(userID, id); err != nil {
		return &notificationpb.DeleteNotificationResponse{}, notificationError(err)
	}
	return &notificationpb.DeleteNotificationResponse{Success: true}, nil
}
