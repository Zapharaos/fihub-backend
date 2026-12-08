package handlers

import (
	"net/http"
	"strconv"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
)

// UnreadCountResponse is the response of the unread counter
type UnreadCountResponse struct {
	Unread int64 `json:"unread"`
}

// parsePositiveInt parses an optional positive integer query parameter
func parsePositiveInt(r *http.Request, key string) (int32, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 || parsed > 1<<20 {
		return 0, models.ErrPageInvalid
	}
	return int32(parsed), nil
}

// ListNotifications godoc
//
//	@Id				ListNotifications
//
//	@Summary		List the notifications of the authenticated user
//	@Description	Lists the notifications (newest first), paginated, with the unread counter.
//	@Tags			Notification
//	@Produce		json
//	@Param			unread		query	bool	false	"only the unread notifications"
//	@Param			page		query	int		false	"page (default 1)"
//	@Param			page_size	query	int		false	"page size (default 25, max 200)"
//	@Security		Bearer
//	@Success		200	{object}	models.NotificationPage	"notifications"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/notification [get]
func ListNotifications(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	page, err := parsePositiveInt(r, "page")
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	pageSize, err := parsePositiveInt(r, "page_size")
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}

	response, err := clients.C().Notification().ListNotifications(r.Context(), &notificationpb.ListNotificationsRequest{
		UserId:     userID,
		OnlyUnread: r.URL.Query().Get("unread") == "true",
		Page:       page,
		PageSize:   pageSize,
	})
	if err != nil {
		zap.L().Error("List notifications", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.NotificationPageFromProto(response))
}

// CountUnreadNotifications godoc
//
//	@Id				CountUnreadNotifications
//
//	@Summary		Count the unread notifications
//	@Description	Returns the number of unread notifications of the authenticated user.
//	@Tags			Notification
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	handlers.UnreadCountResponse	"unread counter"
//	@Failure		401	{string}	string							"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse			"Internal Server Error"
//	@Router			/api/v1/notification/unread-count [get]
func CountUnreadNotifications(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	response, err := clients.C().Notification().CountUnreadNotifications(r.Context(), &notificationpb.CountUnreadNotificationsRequest{UserId: userID})
	if err != nil {
		zap.L().Error("Count unread notifications", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, UnreadCountResponse{Unread: response.GetUnread()})
}

// MarkNotificationRead godoc
//
//	@Id				MarkNotificationRead
//
//	@Summary		Mark a notification as read
//	@Tags			Notification
//	@Param			id	path	string	true	"notification ID"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		404	{string}	string					"Notification not found"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/notification/{id}/read [put]
func MarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	_, err := clients.C().Notification().MarkNotificationRead(r.Context(), &notificationpb.MarkNotificationReadRequest{UserId: userID, Id: id.String()})
	if err != nil {
		zap.L().Error("Mark notification read", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// MarkAllNotificationsRead godoc
//
//	@Id				MarkAllNotificationsRead
//
//	@Summary		Mark every notification as read
//	@Tags			Notification
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	render.CountResponse	"number of notifications updated"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/notification/read-all [put]
func MarkAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	response, err := clients.C().Notification().MarkAllNotificationsRead(r.Context(), &notificationpb.MarkAllNotificationsReadRequest{UserId: userID})
	if err != nil {
		zap.L().Error("Mark all notifications read", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.Count(w, r, response.GetUpdated())
}

// DeleteNotification godoc
//
//	@Id				DeleteNotification
//
//	@Summary		Delete a notification
//	@Tags			Notification
//	@Param			id	path	string	true	"notification ID"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		404	{string}	string					"Notification not found"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/notification/{id} [delete]
func DeleteNotification(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	_, err := clients.C().Notification().DeleteNotification(r.Context(), &notificationpb.DeleteNotificationRequest{UserId: userID, Id: id.String()})
	if err != nil {
		zap.L().Error("Delete notification", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
