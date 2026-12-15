package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/alerts"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Admin settings permissions
const (
	PermissionSettingsRead   = "admin.settings.read"
	PermissionSettingsUpdate = "admin.settings.update"
)

// maxRules bounds the rules of a user
const maxRules = 500

func channelError(err error) error {
	if errors.Is(err, models.ErrNotificationChannelInvalid) || errors.Is(err, mail.ErrInvalidSettings) ||
		errors.Is(err, mail.ErrInvalidRecipient) {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	return notificationError(err)
}

func channelToProto(c models.NotificationChannel) *notificationpb.NotificationChannel {
	return &notificationpb.NotificationChannel{Id: c.ID.String(), Type: c.Type, Name: c.Name, UrlMasked: c.URLMasked,
		Username: c.Username, AvatarUrl: c.AvatarURL, IconUrl: c.IconURL, Enabled: c.Enabled, CreatedAt: timestamppb.New(c.CreatedAt)}
}

// validateChannel checks a channel: chat and webhook channels need an https url, the email channel none
func validateChannel(c models.NotificationChannel, creating bool) error {
	if c.Name == "" || len(c.Name) > 100 || len(c.Username) > 100 || len(c.AvatarURL) > 500 || len(c.IconURL) > 500 || len(c.URL) > 1000 {
		return models.ErrNotificationChannelInvalid
	}
	for _, u := range []string{c.AvatarURL, c.IconURL} {
		if u != "" && !strings.HasPrefix(u, "https://") {
			return models.ErrNotificationChannelInvalid
		}
	}
	switch c.Type {
	case models.ChannelEmail:
		if c.URL != "" {
			return models.ErrNotificationChannelInvalid
		}
	case models.ChannelDiscord, models.ChannelSlack, models.ChannelWebhook:
		if (creating && c.URL == "") || (c.URL != "" && !strings.HasPrefix(c.URL, "https://")) {
			return models.ErrNotificationChannelInvalid
		}
	default:
		return models.ErrNotificationChannelInvalid
	}
	return nil
}

// ListChannels implements the ListChannels RPC method.
func (s *NotificationService) ListChannels(_ context.Context, req *notificationpb.ListChannelsRequest) (*notificationpb.ListChannelsResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	channels, err := repository.ListChannels(userID)
	if err != nil {
		return nil, channelError(err)
	}
	out := &notificationpb.ListChannelsResponse{Channels: make([]*notificationpb.NotificationChannel, 0, len(channels))}
	for _, c := range channels {
		out.Channels = append(out.Channels, channelToProto(c))
	}
	return out, nil
}

func channelFromRequest(userID uuid.UUID, req *notificationpb.SaveChannelRequest) models.NotificationChannel {
	return models.NotificationChannel{UserID: userID, Type: req.GetType(), Name: strings.TrimSpace(req.GetName()),
		URL: strings.TrimSpace(req.GetUrl()), Username: strings.TrimSpace(req.GetUsername()),
		AvatarURL: strings.TrimSpace(req.GetAvatarUrl()), IconURL: strings.TrimSpace(req.GetIconUrl()), Enabled: req.GetEnabled()}
}

// CreateChannel implements the CreateChannel RPC method.
func (s *NotificationService) CreateChannel(_ context.Context, req *notificationpb.SaveChannelRequest) (*notificationpb.NotificationChannel, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	channel := channelFromRequest(userID, req)
	channel.ID, channel.CreatedAt = uuid.New(), time.Now().UTC().Truncate(time.Millisecond)
	if err := validateChannel(channel, true); err != nil {
		return nil, channelError(err)
	}
	if err := repository.CreateChannel(channel); err != nil {
		zap.L().Error("CreateChannel", zap.Error(err))
		return nil, channelError(err)
	}
	channel.URLMasked = notifications.MaskURL(channel.URL)
	return channelToProto(channel), nil
}

// UpdateChannel implements the UpdateChannel RPC method (the type cannot change, an empty url is kept).
func (s *NotificationService) UpdateChannel(_ context.Context, req *notificationpb.SaveChannelRequest) (*notificationpb.NotificationChannel, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "Invalid channel ID")
	}
	current, err := repository.GetChannel(userID, id)
	if err != nil {
		return nil, channelError(err)
	}
	channel := channelFromRequest(userID, req)
	channel.ID, channel.Type, channel.CreatedAt = id, current.Type, current.CreatedAt
	if err := validateChannel(channel, false); err != nil {
		return nil, channelError(err)
	}
	if err := repository.UpdateChannel(channel); err != nil {
		zap.L().Error("UpdateChannel", zap.Error(err))
		return nil, channelError(err)
	}
	updated, err := repository.GetChannel(userID, id)
	if err != nil {
		return nil, channelError(err)
	}
	return channelToProto(updated), nil
}

func parseChannelRequest(req *notificationpb.ChannelRequest) (models.NotificationChannel, notifications.Repository, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return models.NotificationChannel{}, nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return models.NotificationChannel{}, nil, status.Error(codes.InvalidArgument, "Invalid channel ID")
	}
	channel, err := repository.GetChannel(userID, id)
	if err != nil {
		return models.NotificationChannel{}, nil, channelError(err)
	}
	return channel, repository, nil
}

// DeleteChannel implements the DeleteChannel RPC method.
func (s *NotificationService) DeleteChannel(_ context.Context, req *notificationpb.ChannelRequest) (*notificationpb.DeleteNotificationResponse, error) {
	channel, repository, err := parseChannelRequest(req)
	if err != nil {
		return nil, err
	}
	if err := repository.DeleteChannel(channel.UserID, channel.ID); err != nil {
		return nil, channelError(err)
	}
	return &notificationpb.DeleteNotificationResponse{Success: true}, nil
}

// TestChannel implements the TestChannel RPC method: sends a test message now.
func (s *NotificationService) TestChannel(ctx context.Context, req *notificationpb.ChannelRequest) (*notificationpb.DeleteNotificationResponse, error) {
	channel, repository, err := parseChannelRequest(req)
	if err != nil {
		return nil, err
	}
	if err := notifications.SendTest(ctx, repository, channel); err != nil {
		zap.L().Warn("TestChannel", zap.String("channel_type", channel.Type), zap.Error(err))
		return nil, status.Error(codes.FailedPrecondition, "notification-channel-test-failed")
	}
	return &notificationpb.DeleteNotificationResponse{Success: true}, nil
}

// TestChannelConfig implements the TestChannelConfig RPC method: sends a test message to an unsaved configuration.
// With an id and an empty url, the stored url (and type) of that channel is used.
func (s *NotificationService) TestChannelConfig(ctx context.Context, req *notificationpb.SaveChannelRequest) (*notificationpb.DeleteNotificationResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	channel := channelFromRequest(userID, req)
	if req.GetId() != "" {
		id, err := uuid.Parse(req.GetId())
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "Invalid channel ID")
		}
		current, err := repository.GetChannel(userID, id)
		if err != nil {
			return nil, channelError(err)
		}
		channel.ID, channel.Type = id, current.Type
		if channel.URL == "" {
			channel.URL = current.URL
		}
	}
	if err := validateChannel(channel, true); err != nil {
		return nil, channelError(err)
	}
	if err := notifications.SendTest(ctx, repository, channel); err != nil {
		zap.L().Warn("TestChannelConfig", zap.String("channel_type", channel.Type), zap.Error(err))
		return nil, status.Error(codes.FailedPrecondition, "notification-channel-test-failed")
	}
	return &notificationpb.DeleteNotificationResponse{Success: true}, nil
}

// RecapRepository reads the portfolio snapshots of the test recaps (set by the boot, nil: sample data only)
var RecapRepository alerts.RecapRepository

// SendTestRecap implements the SendTestRecap RPC method: the recap of the last complete period, marked as a
// test, goes through the normal delivery (in-app and the channels of the rules). Nothing is recorded as sent.
func (s *NotificationService) SendTestRecap(ctx context.Context, req *notificationpb.TestRecapRequest) (*notificationpb.DeleteNotificationResponse, error) {
	userID, _, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	period := req.GetPeriod()
	if period != alerts.PeriodDaily && period != alerts.PeriodWeekly && period != alerts.PeriodMonthly {
		return nil, status.Error(codes.InvalidArgument, "recap-period-invalid")
	}
	p := alerts.LastPeriod(period, portfolio.Day(time.Now()))
	var data map[string]any
	ok := false
	if RecapRepository != nil {
		data, ok = alerts.Preview(ctx, RecapRepository, userID, p)
	}
	if !ok {
		data = alerts.SampleRecap(p)
	}
	data["test"] = true
	data["summary"] = "[Test] " + data["summary"].(string)
	notifications.Notify(userID, alerts.NotificationType(period), data)
	return &notificationpb.DeleteNotificationResponse{Success: true}, nil
}

func rulesToProto(rules []models.NotificationRule) *notificationpb.RulesResponse {
	out := &notificationpb.RulesResponse{Rules: make([]*notificationpb.NotificationRule, 0, len(rules))}
	for _, r := range rules {
		out.Rules = append(out.Rules, &notificationpb.NotificationRule{ScopeKind: r.ScopeKind, ScopeKey: r.ScopeKey,
			ChannelId: r.ChannelID.String(), Enabled: r.Enabled, Frequency: r.Frequency})
	}
	return out
}

// ListRules implements the ListRules RPC method.
func (s *NotificationService) ListRules(_ context.Context, req *notificationpb.ListChannelsRequest) (*notificationpb.RulesResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	rules, err := repository.ListRules(userID)
	if err != nil {
		return nil, channelError(err)
	}
	return rulesToProto(rules), nil
}

// ReplaceRules implements the ReplaceRules RPC method (the whole list is replaced).
func (s *NotificationService) ReplaceRules(_ context.Context, req *notificationpb.ReplaceRulesRequest) (*notificationpb.RulesResponse, error) {
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if len(req.GetRules()) > maxRules {
		return nil, status.Error(codes.InvalidArgument, models.ErrNotificationChannelInvalid.Error())
	}
	rules := make([]models.NotificationRule, 0, len(req.GetRules()))
	for _, r := range req.GetRules() {
		channelID, err := uuid.Parse(r.GetChannelId())
		rule := models.NotificationRule{ScopeKind: r.GetScopeKind(), ScopeKey: r.GetScopeKey(), ChannelID: channelID,
			Enabled: r.GetEnabled(), Frequency: r.GetFrequency()}
		if err != nil || rule.Validate() != nil {
			return nil, status.Error(codes.InvalidArgument, models.ErrNotificationChannelInvalid.Error())
		}
		rules = append(rules, rule)
	}
	if err := repository.ReplaceRules(userID, rules); err != nil {
		return nil, channelError(err)
	}
	return rulesToProto(rules), nil
}

func emailSettingsToProto(e models.EmailSettings) *notificationpb.EmailSettings {
	return &notificationpb.EmailSettings{EmailsEnabled: e.EmailsEnabled, Provider: e.Provider, SenderName: e.SenderName,
		SenderEmail: e.SenderEmail, ApiKeySet: e.APIKeySet, EffectiveProvider: e.EffectiveProvider, Source: e.Source,
		AppEnv: e.AppEnv, SendingEnabled: e.SendingEnabled}
}

func checkAdmin(ctx context.Context, permission string) error {
	if err := security.Facade().CheckPermission(ctx, permission); err != nil {
		zap.L().Warn("CheckPermission", zap.String("permission", permission), zap.Error(err))
		return err
	}
	return nil
}

// GetEmailSettings implements the GetEmailSettings RPC method (permission admin.settings.read).
func (s *NotificationService) GetEmailSettings(ctx context.Context, _ *notificationpb.EmailSettingsRequest) (*notificationpb.EmailSettings, error) {
	if err := checkAdmin(ctx, PermissionSettingsRead); err != nil {
		return nil, err
	}
	return emailSettingsToProto(mail.Status()), nil
}

// UpdateEmailSettings implements the UpdateEmailSettings RPC method (permission admin.settings.update).
func (s *NotificationService) UpdateEmailSettings(ctx context.Context, req *notificationpb.UpdateEmailSettingsRequest) (*notificationpb.EmailSettings, error) {
	if err := checkAdmin(ctx, PermissionSettingsUpdate); err != nil {
		return nil, err
	}
	err := mail.Update(models.EmailSettingsInput{EmailsEnabled: req.GetEmailsEnabled(), Provider: req.GetProvider(),
		SenderName: req.GetSenderName(), SenderEmail: req.GetSenderEmail(), APIKey: req.GetApiKey()})
	if err != nil {
		zap.L().Error("UpdateEmailSettings", zap.Error(err))
		return nil, channelError(err)
	}
	return emailSettingsToProto(mail.Status()), nil
}

// SendTestEmail implements the SendTestEmail RPC method (permission admin.settings.update): a notification-style
// email to the administrator's own address, sent even when notification emails are disabled.
func (s *NotificationService) SendTestEmail(ctx context.Context, req *notificationpb.EmailSettingsRequest) (*notificationpb.DeleteNotificationResponse, error) {
	if err := checkAdmin(ctx, PermissionSettingsUpdate); err != nil {
		return nil, err
	}
	userID, repository, err := parseNotificationUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	email, err := repository.UserEmail(userID)
	if err != nil {
		return nil, channelError(err)
	}
	if err := mail.Send(email, "Fihub test email", "Your Fihub email settings work.", "<p>Your Fihub email settings work.</p>"); err != nil {
		zap.L().Warn("SendTestEmail", zap.Error(err))
		return nil, status.Error(codes.FailedPrecondition, "email-test-failed")
	}
	return &notificationpb.DeleteNotificationResponse{Success: true}, nil
}
