package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
)

// UpdateUserPreferences godoc
//
//	@Id				UpdateUserPreferences
//
//	@Summary		Update the preferences of the authenticated user
//	@Description	Updates the analysis currency, the amounts privacy and/or the alert preferences (daily move
//	@Description	threshold in percent, ]0, 100], default 5; toggles of the strong move, broken sync, missing price
//	@Description	and expiring consent alerts). Omitted fields are left unchanged.
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Param			preferences	body	models.UserPreferences	true	"preferences (json)"
//	@Security		Bearer
//	@Success		200	{object}	models.User				"user"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request (currency-invalid, alert-threshold-invalid, date-format-invalid)"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/preferences [put]
func UpdateUserPreferences(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var prefs models.UserPreferences
	if err := json.NewDecoder(r.Body).Decode(&prefs); err != nil {
		zap.L().Warn("Preferences json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	response, err := clients.C().User().UpdateUserPreferences(r.Context(), &userpb.UpdateUserPreferencesRequest{
		Id:               userID,
		AnalysisCurrency: prefs.AnalysisCurrency,
		HideAmounts:      prefs.HideAmounts,

		AlertMoveThreshold:   prefs.AlertMoveThreshold,
		AlertStrongMove:      prefs.AlertStrongMove,
		AlertSyncBroken:      prefs.AlertSyncBroken,
		AlertMissingPrice:    prefs.AlertMissingPrice,
		AlertConsentExpiring: prefs.AlertConsentExpiring,
		RecapDaily:           prefs.RecapDaily,
		RecapWeekly:          prefs.RecapWeekly,
		RecapMonthly:         prefs.RecapMonthly,
		RecapYearly:          prefs.RecapYearly,
		DateFormat:           prefs.DateFormat,
	})
	if err != nil {
		zap.L().Error("Update preferences", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.UserFromProto(response.GetUser()))
}

// UploadUserAvatar godoc
//
//	@Id				UploadUserAvatar
//
//	@Summary		Upload the profile picture of the authenticated user
//	@Description	Uploads (or replaces) the profile picture. JPEG, PNG, WebP or GIF (type sniffed server side), 5 MB max.
//	@Tags			User
//	@Accept			multipart/form-data
//	@Produce		json
//	@Param			file	formData	file	true	"image file"
//	@Security		Bearer
//	@Success		200	{object}	models.User				"user"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request (avatar-invalid-type)"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		413	{object}	render.ErrorResponse	"Too large (avatar-too-large)"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/avatar [post]
func UploadUserAvatar(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Leave room for the multipart envelope; the exact cap is checked on the file itself
	r.Body = http.MaxBytesReader(w, r.Body, models.AvatarMaxBytes+(1<<20))
	if err := r.ParseMultipartForm(models.AvatarMaxBytes + (1 << 20)); err != nil {
		avatarTooLarge(w, r)
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		render.BadRequest(w, r, errors.New("file-required"))
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, models.AvatarMaxBytes+1))
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	if len(data) > models.AvatarMaxBytes {
		avatarTooLarge(w, r)
		return
	}

	response, err := clients.C().User().SetUserAvatar(r.Context(), &userpb.SetUserAvatarRequest{
		Id:   userID,
		Data: data,
	})
	if err != nil {
		zap.L().Error("Set avatar", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.UserFromProto(response.GetUser()))
}

func avatarTooLarge(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusRequestEntityTooLarge)
	render.JSON(w, r, render.ErrorResponse{Title: "Payload Too Large", Message: models.ErrAvatarTooLarge.Error()})
}

// GetUserAvatar godoc
//
//	@Id				GetUserAvatar
//
//	@Summary		Get the profile picture of the authenticated user
//	@Description	Streams the profile picture (authenticated endpoint).
//	@Tags			User
//	@Produce		image/jpeg
//	@Produce		image/png
//	@Produce		image/webp
//	@Produce		image/gif
//	@Security		Bearer
//	@Success		200	{file}		file					"image"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		404	{string}	string					"No profile picture"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/avatar [get]
func GetUserAvatar(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	response, err := clients.C().User().GetUserAvatar(r.Context(), &userpb.GetUserAvatarRequest{Id: userID})
	if err != nil {
		zap.L().Debug("Get avatar", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	h := w.Header()
	h.Set("Content-Type", response.GetMimeType())
	h.Set("Content-Length", strconv.Itoa(len(response.GetData())))
	// The client busts the cache with a version parameter
	h.Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(response.GetData())
}

// DeleteUserAvatar godoc
//
//	@Id				DeleteUserAvatar
//
//	@Summary		Remove the profile picture of the authenticated user
//	@Description	Removes the profile picture (idempotent).
//	@Tags			User
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/avatar [delete]
func DeleteUserAvatar(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	if _, err := clients.C().User().DeleteUserAvatar(r.Context(), &userpb.DeleteUserAvatarRequest{Id: userID}); err != nil {
		zap.L().Error("Delete avatar", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
