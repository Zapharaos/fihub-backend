package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/go-at/webhook"
	"github.com/google/uuid"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// DigestHour is the hour (UTC) at which the daily and weekly (Monday) digests are sent
const DigestHour = 8

// DefaultUsername is the display name of the chat messages when the channel sets none
const DefaultUsername = "Fihub"

// eventTitles are the English titles of the events (the in-app client translates them on its own)
var eventTitles = map[string]string{
	models.NotificationLoginNewDevice:        "New device login",
	models.NotificationPasswordChange:        "Password changed",
	models.NotificationBrokerLinked:          "Broker linked",
	models.NotificationMCPTokenNew:           "MCP token created",
	models.NotificationSyncCompleted:         "Synchronization completed",
	models.NotificationSyncFailed:            "Synchronization failed",
	models.NotificationAlertStrongMove:       "Strong price move",
	models.NotificationAlertSyncBroken:       "Synchronization broken",
	models.NotificationAlertMissingPrice:     "Missing price",
	models.NotificationAlertConsentExpiring:  "Consent expiring",
	models.NotificationBankConsentExpiring:   "Bank consent expiring",
	models.NotificationBankConsentExpired:    "Bank consent expired",
	models.NotificationAnalysisCritical:      "Critical analysis signal",
	models.NotificationTwoFactorEnabled:      "Two-factor authentication enabled",
	models.NotificationTwoFactorDisabled:     "Two-factor authentication disabled",
	models.NotificationTwoFactorRecoveryUsed: "Recovery code used",
	models.NotificationEmailChanged:          "Email address changed",
	models.NotificationRecapDaily:            "Daily portfolio recap",
	models.NotificationRecapWeekly:           "Weekly portfolio recap",
	models.NotificationRecapMonthly:          "Monthly portfolio recap",
	models.NotificationRecapYearly:           "Yearly portfolio recap",
}

// Resolve returns, per channel, the rule applying to an event: the most specific rule wins
// (event > category > global). Channels whose winning rule is disabled, or without rule, are absent.
// Recaps are opt-in per channel: only their event rules apply.
func Resolve(rules []models.NotificationRule, eventType string) map[uuid.UUID]models.NotificationRule {
	category := models.NotificationCategory(eventType)
	rank := func(r models.NotificationRule) int {
		switch {
		case r.ScopeKind == models.ScopeEvent && r.ScopeKey == eventType:
			return 3
		case category == models.NotificationCategoryRecaps:
			return 0
		case r.ScopeKind == models.ScopeCategory && category != "" && r.ScopeKey == category:
			return 2
		case r.ScopeKind == models.ScopeGlobal:
			return 1
		}
		return 0
	}
	best := map[uuid.UUID]models.NotificationRule{}
	for _, r := range rules {
		if rank(r) > 0 && rank(r) > rank(best[r.ChannelID]) {
			best[r.ChannelID] = r
		}
	}
	for id, r := range best {
		if !r.Enabled {
			delete(best, id)
		}
	}
	return best
}

// NextDue returns when a delivery of the frequency is due: now (instant), the next DigestHour (daily),
// or the next Monday at DigestHour (weekly).
func NextDue(frequency string, now time.Time) time.Time {
	now = now.UTC()
	if frequency != models.FrequencyDaily && frequency != models.FrequencyWeekly {
		return now
	}
	due := time.Date(now.Year(), now.Month(), now.Day(), DigestHour, 0, 0, 0, time.UTC)
	if !due.After(now) {
		due = due.AddDate(0, 0, 1)
	}
	if frequency == models.FrequencyWeekly {
		due = due.AddDate(0, 0, (int(time.Monday)-int(due.Weekday())+7)%7)
	}
	return due
}

// route queues the external deliveries of an event (best effort, the sync worker sends them)
func route(repository Repository, userID uuid.UUID, notificationType string, data any, now time.Time) {
	rules, err := repository.ListRules(userID)
	if err != nil {
		zap.L().Error("Cannot load notification rules", zap.Error(err))
		return
	}
	resolved := Resolve(rules, notificationType)
	if len(resolved) == 0 {
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return
	}
	for channelID, rule := range resolved {
		item := QueuedNotification{UserID: userID, ChannelID: channelID, Type: notificationType, Data: payload,
			Frequency: rule.Frequency, DueAt: NextDue(rule.Frequency, now), CreatedAt: now}
		if err := repository.Enqueue(item); err != nil {
			zap.L().Error("Cannot queue notification", zap.String("type", notificationType), zap.Error(err))
		}
	}
}

// Render returns the plain English title and line of an event
func Render(notificationType string, data json.RawMessage) (string, string) {
	title := eventTitles[notificationType]
	if title == "" {
		title = strings.ReplaceAll(notificationType, "_", " ")
	}
	var fields map[string]any
	_ = json.Unmarshal(data, &fields)
	// events carrying a ready-made English summary (recaps) are sent as is
	if summary, ok := fields["summary"].(string); ok && summary != "" {
		if link, ok := fields["url"].(string); ok && link != "" {
			summary += "\nDetails: " + link
		}
		return title, summary
	}
	keys := make([]string, 0, len(fields))
	for k, v := range fields {
		switch v.(type) {
		case string, float64, bool:
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %v", strings.ReplaceAll(k, "_", " "), fields[k]))
	}
	line := strings.Join(parts, ", ")
	if len(line) > 300 {
		line = line[:300] + "..."
	}
	return title, line
}

// MaskURL hides the secret part of a webhook url (scheme, host and the last 4 characters are kept)
func MaskURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "****"
	}
	tail := raw
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	return u.Scheme + "://" + u.Host + "/****" + tail
}

// AppURL is the public url of the UI (PUBLIC_URL, else the first CORS origin), "" when unknown
func AppURL() string {
	origin := strings.TrimSpace(viper.GetString("PUBLIC_URL"))
	if origin == "" {
		origin = strings.TrimSpace(strings.Split(viper.GetString("CORS_ALLOWED_ORIGIN"), ",")[0])
	}
	if origin == "*" {
		return ""
	}
	return strings.TrimRight(origin, "/")
}

// IconURL is the default avatar / icon of the chat messages: the Fihub icon of the UI
func IconURL() string {
	if origin := AppURL(); origin != "" {
		return origin + "/icons/icon-192.png"
	}
	return ""
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// webhookPayload is the JSON body of the generic webhooks
type webhookPayload struct {
	Type      string    `json:"type"`
	Title     string    `json:"title"`
	Text      string    `json:"text"`
	Data      any       `json:"data"`
	CreatedAt time.Time `json:"created_at"`
	Username  string    `json:"username,omitempty"`
	IconURL   string    `json:"icon_url,omitempty"`
}

// deliver sends a message to a channel (payload is the generic webhook body)
func deliver(ctx context.Context, repository Repository, channel models.NotificationChannel, payload webhookPayload) error {
	message := webhook.Message{Title: payload.Title, Text: orDefault(payload.Text, payload.Title)}
	var notifier webhook.Notifier
	switch channel.Type {
	case models.ChannelEmail:
		email, err := repository.UserEmail(channel.UserID)
		if err != nil {
			return err
		}
		htmlContent := "<p><strong>" + html.EscapeString(payload.Title) + "</strong></p><p>" +
			strings.ReplaceAll(html.EscapeString(payload.Text), "\n", "<br>") + "</p>"
		return mail.SendNotification(email, "Fihub: "+payload.Title, payload.Title+"\n\n"+payload.Text, htmlContent)
	case models.ChannelDiscord:
		d, err := webhook.NewDiscord(channel.URL)
		if err != nil {
			return err
		}
		notifier = d.WithUsername(orDefault(channel.Username, DefaultUsername)).WithAvatarURL(orDefault(channel.AvatarURL, IconURL()))
	case models.ChannelSlack:
		s, err := webhook.NewSlack(channel.URL)
		if err != nil {
			return err
		}
		notifier = s.WithUsername(orDefault(channel.Username, DefaultUsername)).WithIconURL(orDefault(channel.IconURL, IconURL()))
	case models.ChannelWebhook:
		payload.Username, payload.IconURL = orDefault(channel.Username, DefaultUsername), orDefault(channel.IconURL, IconURL())
		n, err := webhook.NewGeneric(channel.URL, func(webhook.Message) any { return payload })
		if err != nil {
			return err
		}
		notifier = n
	default:
		return models.ErrNotificationChannelInvalid
	}
	return notifier.Notify(ctx, message)
}

// SendTest sends a test message to a channel
func SendTest(ctx context.Context, repository Repository, channel models.NotificationChannel) error {
	return deliver(ctx, repository, channel, webhookPayload{Type: "test", Title: "Fihub test notification",
		Text: "This channel is correctly configured.", Data: map[string]any{}, CreatedAt: time.Now().UTC()})
}

// FlushDue sends the due deliveries, one message per channel (best effort: failures are logged and dropped)
func FlushDue(ctx context.Context, now time.Time) {
	repository := R()
	if repository == nil {
		return
	}
	items, err := repository.PopDue(now)
	if err != nil {
		zap.L().Error("Cannot read the notification queue", zap.Error(err))
		return
	}
	groups := map[uuid.UUID][]QueuedNotification{}
	for _, item := range items {
		groups[item.ChannelID] = append(groups[item.ChannelID], item)
	}
	for channelID, group := range groups {
		channel, err := repository.GetChannel(group[0].UserID, channelID)
		if err != nil || !channel.Enabled {
			continue
		}
		if err := deliver(ctx, repository, channel, digestPayload(group, now)); err != nil {
			zap.L().Warn("Notification delivery failed", zap.String("channel_type", channel.Type), zap.Error(err))
		}
	}
}

// digestPayload builds the message of a group of deliveries (one event, or a digest)
func digestPayload(group []QueuedNotification, now time.Time) webhookPayload {
	if len(group) == 1 {
		title, line := Render(group[0].Type, group[0].Data)
		return webhookPayload{Type: group[0].Type, Title: title, Text: line, Data: group[0].Data, CreatedAt: group[0].CreatedAt}
	}
	lines := make([]string, 0, len(group))
	events := make([]map[string]any, 0, len(group))
	for _, item := range group {
		title, line := Render(item.Type, item.Data)
		if line != "" {
			title += ": " + line
		}
		lines = append(lines, "- "+title+" ("+item.CreatedAt.UTC().Format("2006-01-02 15:04")+" UTC)")
		events = append(events, map[string]any{"type": item.Type, "data": item.Data, "created_at": item.CreatedAt})
	}
	text := strings.Join(lines, "\n")
	if len(text) > 1800 { // Discord rejects messages over 2000 characters
		text = text[:1800] + "\n..."
	}
	return webhookPayload{Type: "digest", Title: fmt.Sprintf("Fihub digest: %d notifications", len(group)), Text: text,
		Data: events, CreatedAt: now}
}

// ErrChannelURLRequired is returned when a chat or webhook channel has no url
var ErrChannelURLRequired = errors.New("notification-channel-url-required")
