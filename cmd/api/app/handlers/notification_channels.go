package handlers

import (
	"context"
	"encoding/json"
	"google.golang.org/grpc"
	"net/http"
	"sort"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// NotificationChannelRequest creates or updates a notification channel (type is ignored on update,
// an empty url keeps the stored one on update; the email channel has no url)
type NotificationChannelRequest struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Username  string `json:"username"`
	AvatarURL string `json:"avatar_url"`
	IconURL   string `json:"icon_url"`
	Enabled   bool   `json:"enabled"`
}

func channelFromProto(c *notificationpb.NotificationChannel) models.NotificationChannel {
	id, _ := uuid.Parse(c.GetId())
	return models.NotificationChannel{ID: id, Type: c.GetType(), Name: c.GetName(), URLMasked: c.GetUrlMasked(),
		Username: c.GetUsername(), AvatarURL: c.GetAvatarUrl(), IconURL: c.GetIconUrl(), Enabled: c.GetEnabled(),
		CreatedAt: c.GetCreatedAt().AsTime()}
}

func rulesFromProto(rules []*notificationpb.NotificationRule) []models.NotificationRule {
	out := make([]models.NotificationRule, 0, len(rules))
	for _, r := range rules {
		id, _ := uuid.Parse(r.GetChannelId())
		out = append(out, models.NotificationRule{ScopeKind: r.GetScopeKind(), ScopeKey: r.GetScopeKey(), ChannelID: id,
			Enabled: r.GetEnabled(), Frequency: r.GetFrequency()})
	}
	return out
}

func emailSettingsFromProto(e *notificationpb.EmailSettings) models.EmailSettings {
	return models.EmailSettings{EmailsEnabled: e.GetEmailsEnabled(), Provider: e.GetProvider(), SenderName: e.GetSenderName(),
		SenderEmail: e.GetSenderEmail(), APIKeySet: e.GetApiKeySet(), EffectiveProvider: e.GetEffectiveProvider(),
		Source: e.GetSource(), AppEnv: e.GetAppEnv(), SendingEnabled: e.GetSendingEnabled()}
}

// GetNotificationCatalog godoc
//
//	@Id				GetNotificationCatalog
//
//	@Summary		Notification catalog
//	@Description	Lists the categories and their event types, the channel types and the frequencies usable by the rules.
//	@Tags			Notification
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	models.NotificationCatalog	"catalog"
//	@Failure		401	{string}	string						"Permission denied"
//	@Router			/api/v1/notification/catalog [get]
func GetNotificationCatalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := U().GetUserIDFromContext(r); !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	catalog := models.NotificationCatalog{
		ChannelTypes: []string{models.ChannelEmail, models.ChannelDiscord, models.ChannelSlack, models.ChannelWebhook},
		Frequencies:  []string{models.FrequencyInstant, models.FrequencyDaily, models.FrequencyWeekly},
	}
	for key, events := range models.NotificationCategories {
		catalog.Categories = append(catalog.Categories, models.NotificationCatalogCategory{Key: key, Events: events})
	}
	sort.Slice(catalog.Categories, func(i, j int) bool { return catalog.Categories[i].Key < catalog.Categories[j].Key })
	render.JSON(w, r, catalog)
}

// ListNotificationChannels godoc
//
//	@Id				ListNotificationChannels
//
//	@Summary		List the notification channels
//	@Description	Lists the external channels of the authenticated user (webhook urls are masked).
//	@Tags			Notification
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{array}		models.NotificationChannel	"channels"
//	@Failure		401	{string}	string						"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse		"Internal Server Error"
//	@Router			/api/v1/notification/channels [get]
func ListNotificationChannels(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Notification().ListChannels(r.Context(), &notificationpb.ListChannelsRequest{UserId: userID})
	if err != nil {
		zap.L().Error("List notification channels", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	channels := make([]models.NotificationChannel, 0, len(response.GetChannels()))
	for _, c := range response.GetChannels() {
		channels = append(channels, channelFromProto(c))
	}
	render.JSON(w, r, channels)
}

// saveNotificationChannel decodes the body and creates (id empty) or updates the channel
func saveNotificationChannel(w http.ResponseWriter, r *http.Request, id string, test ...bool) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body NotificationChannelRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		render.BadRequest(w, r, models.ErrNotificationChannelInvalid)
		return
	}
	request := &notificationpb.SaveChannelRequest{UserId: userID, Id: id, Type: body.Type, Name: body.Name, Url: body.URL,
		Username: body.Username, AvatarUrl: body.AvatarURL, IconUrl: body.IconURL, Enabled: body.Enabled}
	if len(test) > 0 && test[0] {
		if _, err := clients.C().Notification().TestChannelConfig(r.Context(), request); err != nil {
			zap.L().Warn("Test notification channel config", zap.Error(err))
			render.ErrorCodesCodeToHttpCode(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var (
		response *notificationpb.NotificationChannel
		err      error
	)
	if id == "" {
		response, err = clients.C().Notification().CreateChannel(r.Context(), request)
	} else {
		response, err = clients.C().Notification().UpdateChannel(r.Context(), request)
	}
	if err != nil {
		zap.L().Warn("Save notification channel", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, channelFromProto(response))
}

// CreateNotificationChannel godoc
//
//	@Id				CreateNotificationChannel
//
//	@Summary		Create a notification channel
//	@Description	Creates an email, discord, slack or webhook channel. Chat and webhook channels need an https url (stored encrypted, never returned).
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			channel	body	handlers.NotificationChannelRequest	true	"channel (json)"
//	@Security		Bearer
//	@Success		200	{object}	models.NotificationChannel	"created channel"
//	@Failure		400	{object}	render.ErrorResponse		"Bad Request"
//	@Failure		401	{string}	string						"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse		"Internal Server Error"
//	@Router			/api/v1/notification/channels [post]
func CreateNotificationChannel(w http.ResponseWriter, r *http.Request) {
	saveNotificationChannel(w, r, "")
}

// UpdateNotificationChannel godoc
//
//	@Id				UpdateNotificationChannel
//
//	@Summary		Update a notification channel
//	@Description	Updates a channel (its type cannot change; an empty url keeps the stored one).
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			id		path	string								true	"channel ID"
//	@Param			channel	body	handlers.NotificationChannelRequest	true	"channel (json)"
//	@Security		Bearer
//	@Success		200	{object}	models.NotificationChannel	"updated channel"
//	@Failure		400	{object}	render.ErrorResponse		"Bad Request"
//	@Failure		401	{string}	string						"Permission denied"
//	@Failure		404	{string}	string						"Channel not found"
//	@Failure		500	{object}	render.ErrorResponse		"Internal Server Error"
//	@Router			/api/v1/notification/channels/{id} [put]
func UpdateNotificationChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	saveNotificationChannel(w, r, id.String())
}

// DeleteNotificationChannel godoc
//
//	@Id				DeleteNotificationChannel
//
//	@Summary		Delete a notification channel
//	@Description	Deletes a channel with its rules and pending deliveries.
//	@Tags			Notification
//	@Param			id	path	string	true	"channel ID"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		404	{string}	string					"Channel not found"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/notification/channels/{id} [delete]
func DeleteNotificationChannel(w http.ResponseWriter, r *http.Request) {
	channelAction(w, r, clients.C().Notification().DeleteChannel)
}

// TestNotificationChannelConfig godoc
//
//	@Id				TestNotificationChannelConfig
//
//	@Summary		Test a notification channel configuration
//	@Description	Sends a test message to a configuration before it is saved. With an id and an empty url, the stored url of that channel is used.
//	@Tags			Notification
//	@Accept			json
//	@Param			id		query	string							false	"stored channel ID (its url is used when url is empty)"
//	@Param			channel	body	handlers.NotificationChannelRequest	true	"channel (json)"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error (delivery failed)"
//	@Router			/api/v1/notification/channels/test [post]
func TestNotificationChannelConfig(w http.ResponseWriter, r *http.Request) {
	saveNotificationChannel(w, r, r.URL.Query().Get("id"), true)
}

// TestNotificationChannel godoc
//
//	@Id				TestNotificationChannel
//
//	@Summary		Test a notification channel
//	@Description	Sends a test message to the channel now.
//	@Tags			Notification
//	@Param			id	path	string	true	"channel ID"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		404	{string}	string					"Channel not found"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error (delivery failed)"
//	@Router			/api/v1/notification/channels/{id}/test [post]
func TestNotificationChannel(w http.ResponseWriter, r *http.Request) {
	channelAction(w, r, clients.C().Notification().TestChannel)
}

// channelAction calls a channel RPC (delete, test) and answers 204
func channelAction[O any](w http.ResponseWriter, r *http.Request,
	call func(ctx context.Context, in *notificationpb.ChannelRequest, opts ...grpc.CallOption) (O, error)) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	if _, err := call(r.Context(), &notificationpb.ChannelRequest{UserId: userID, Id: id.String()}); err != nil {
		zap.L().Warn("Notification channel action", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SendTestRecap godoc
//
//	@Id				SendTestRecap
//
//	@Summary		Send an example recap
//	@Description	Sends now the recap of the last complete period (daily, weekly, monthly or yearly), marked as a test, in-app and
//	@Description	to the channels of the rules. Without portfolio data, sample figures are used.
//	@Tags			Notification
//	@Param			period	query	string	true	"daily, weekly, monthly or yearly"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Router			/api/v1/notification/recaps/test [post]
func SendTestRecap(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	request := &notificationpb.TestRecapRequest{UserId: userID, Period: r.URL.Query().Get("period")}
	if _, err := clients.C().Notification().SendTestRecap(r.Context(), request); err != nil {
		zap.L().Warn("Send test recap", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListNotificationRules godoc
//
//	@Id				ListNotificationRules
//
//	@Summary		List the notification rules
//	@Description	Lists the routing rules. The most specific rule wins (event > category > global); without rule a channel receives nothing.
//	@Tags			Notification
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{array}		models.NotificationRule	"rules"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/notification/rules [get]
func ListNotificationRules(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Notification().ListRules(r.Context(), &notificationpb.ListChannelsRequest{UserId: userID})
	if err != nil {
		zap.L().Error("List notification rules", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, rulesFromProto(response.GetRules()))
}

// ReplaceNotificationRules godoc
//
//	@Id				ReplaceNotificationRules
//
//	@Summary		Replace the notification rules
//	@Description	Replaces the whole list of routing rules (scope_kind global|category|event, frequency instant|daily|weekly).
//	@Tags			Notification
//	@Accept			json
//	@Produce		json
//	@Param			rules	body	[]models.NotificationRule	true	"rules (json)"
//	@Security		Bearer
//	@Success		200	{array}		models.NotificationRule	"saved rules"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/notification/rules [put]
func ReplaceNotificationRules(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body []models.NotificationRule
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		render.BadRequest(w, r, models.ErrNotificationChannelInvalid)
		return
	}
	request := &notificationpb.ReplaceRulesRequest{UserId: userID}
	for _, rule := range body {
		request.Rules = append(request.Rules, &notificationpb.NotificationRule{ScopeKind: rule.ScopeKind, ScopeKey: rule.ScopeKey,
			ChannelId: rule.ChannelID.String(), Enabled: rule.Enabled, Frequency: rule.Frequency})
	}
	response, err := clients.C().Notification().ReplaceRules(r.Context(), request)
	if err != nil {
		zap.L().Warn("Replace notification rules", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, rulesFromProto(response.GetRules()))
}

// GetEmailSettings godoc
//
//	@Id				GetEmailSettings
//
//	@Summary		Get the email settings
//	@Description	Email configuration (database values override the environment) and its effective status; the api key is never returned. (Permission: <b>admin.settings.read</b>)
//	@Tags			Admin
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	models.EmailSettings	"email settings"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/admin/settings/email [get]
func GetEmailSettings(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Notification().GetEmailSettings(r.Context(), &notificationpb.EmailSettingsRequest{UserId: userID})
	if err != nil {
		zap.L().Warn("Get email settings", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, emailSettingsFromProto(response))
}

// UpdateEmailSettings godoc
//
//	@Id				UpdateEmailSettings
//
//	@Summary		Update the email settings
//	@Description	Saves the email configuration. An empty api_key keeps the stored one. emails_enabled only blocks the notification emails (OTP and password reset are always sent). (Permission: <b>admin.settings.update</b>)
//	@Tags			Admin
//	@Accept			json
//	@Produce		json
//	@Param			settings	body	models.EmailSettingsInput	true	"email settings (json)"
//	@Security		Bearer
//	@Success		200	{object}	models.EmailSettings	"email settings"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/admin/settings/email [put]
func UpdateEmailSettings(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body models.EmailSettingsInput
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		render.BadRequest(w, r, models.ErrNotificationChannelInvalid)
		return
	}
	response, err := clients.C().Notification().UpdateEmailSettings(r.Context(), &notificationpb.UpdateEmailSettingsRequest{
		UserId: userID, EmailsEnabled: body.EmailsEnabled, Provider: body.Provider, SenderName: body.SenderName,
		SenderEmail: body.SenderEmail, ApiKey: body.APIKey})
	if err != nil {
		zap.L().Warn("Update email settings", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, emailSettingsFromProto(response))
}

// SendTestEmail godoc
//
//	@Id				SendTestEmail
//
//	@Summary		Send a test email
//	@Description	Sends a test email to the authenticated administrator (only really sent in production). (Permission: <b>admin.settings.update</b>)
//	@Tags			Admin
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error (sending failed)"
//	@Router			/api/v1/admin/settings/email/test [post]
func SendTestEmail(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if _, err := clients.C().Notification().SendTestEmail(r.Context(), &notificationpb.EmailSettingsRequest{UserId: userID}); err != nil {
		zap.L().Warn("Send test email", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
