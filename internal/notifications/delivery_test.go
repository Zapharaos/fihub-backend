package notifications_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

// TestResolve tests the precedence of the rules: event > category > global, disabled wins when most specific
func TestResolve(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	rules := []models.NotificationRule{
		{ScopeKind: models.ScopeGlobal, ChannelID: a, Enabled: true, Frequency: models.FrequencyDaily},
		{ScopeKind: models.ScopeCategory, ScopeKey: models.NotificationCategorySync, ChannelID: a, Enabled: true, Frequency: models.FrequencyInstant},
		{ScopeKind: models.ScopeEvent, ScopeKey: models.NotificationSyncFailed, ChannelID: a, Enabled: true, Frequency: models.FrequencyWeekly},
		{ScopeKind: models.ScopeGlobal, ChannelID: b, Enabled: true, Frequency: models.FrequencyInstant},
		{ScopeKind: models.ScopeCategory, ScopeKey: models.NotificationCategorySync, ChannelID: b, Enabled: false, Frequency: models.FrequencyInstant},
		{ScopeKind: models.ScopeEvent, ScopeKey: models.NotificationLoginNewDevice, ChannelID: c, Enabled: true, Frequency: models.FrequencyInstant},
	}

	failed := notifications.Resolve(rules, models.NotificationSyncFailed)
	assert.Equal(t, models.FrequencyWeekly, failed[a].Frequency) // event rule
	assert.NotContains(t, failed, b)                             // category disables the global rule
	assert.NotContains(t, failed, c)                             // no rule: disabled

	completed := notifications.Resolve(rules, models.NotificationSyncCompleted)
	assert.Equal(t, models.FrequencyInstant, completed[a].Frequency) // category rule

	analysis := notifications.Resolve(rules, models.NotificationAnalysisCritical)
	assert.Equal(t, models.FrequencyDaily, analysis[a].Frequency) // global rule
	assert.Contains(t, analysis, b)
	assert.Len(t, notifications.Resolve(rules, models.NotificationLoginNewDevice), 3)
	assert.Empty(t, notifications.Resolve(nil, models.NotificationSyncFailed))

	// recaps ignore the global and category rules: only a channel linked to the recap gets it
	rules = append(rules, models.NotificationRule{ScopeKind: models.ScopeEvent, ScopeKey: models.NotificationRecapWeekly, ChannelID: c, Enabled: true, Frequency: models.FrequencyInstant})
	weekly := notifications.Resolve(rules, models.NotificationRecapWeekly)
	assert.Len(t, weekly, 1)
	assert.Contains(t, weekly, c)
	assert.Empty(t, notifications.Resolve(rules, models.NotificationRecapDaily))
}

// TestNextDue tests the due time of the deliveries
func TestNextDue(t *testing.T) {
	wednesdayEarly := time.Date(2026, 12, 16, 6, 30, 0, 0, time.UTC)
	wednesdayLate := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	mondayEarly := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	mondayAtHour := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)

	assert.Equal(t, wednesdayLate, notifications.NextDue(models.FrequencyInstant, wednesdayLate))
	assert.Equal(t, time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC), notifications.NextDue(models.FrequencyDaily, wednesdayEarly))
	assert.Equal(t, time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC), notifications.NextDue(models.FrequencyDaily, wednesdayLate))
	assert.Equal(t, time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC), notifications.NextDue(models.FrequencyWeekly, wednesdayLate))
	assert.Equal(t, mondayAtHour, notifications.NextDue(models.FrequencyWeekly, mondayEarly))
	assert.Equal(t, time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC), notifications.NextDue(models.FrequencyWeekly, mondayAtHour))
}

// TestNotifyQueues tests that Notify queues the resolved deliveries after the in-app notification
func TestNotifyQueues(t *testing.T) {
	userID, channelID := uuid.New(), uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewNotificationRepository(ctrl)
	t.Cleanup(notifications.ReplaceGlobals(repository))

	repository.EXPECT().Create(userID, models.NotificationSyncFailed, nil).Return(nil)
	repository.EXPECT().ListRules(userID).Return([]models.NotificationRule{
		{ScopeKind: models.ScopeGlobal, ChannelID: channelID, Enabled: true, Frequency: models.FrequencyDaily}}, nil)
	repository.EXPECT().Enqueue(gomock.Any()).DoAndReturn(func(item notifications.QueuedNotification) error {
		assert.Equal(t, channelID, item.ChannelID)
		assert.Equal(t, models.FrequencyDaily, item.Frequency)
		assert.Equal(t, notifications.DigestHour, item.DueAt.Hour())
		assert.JSONEq(t, `{}`, string(item.Data))
		return nil
	})
	notifications.Notify(userID, models.NotificationSyncFailed, nil)
}

// TestRenderAndMask tests the text rendering and the url masking
func TestRenderAndMask(t *testing.T) {
	title, line := notifications.Render(models.NotificationSyncFailed, json.RawMessage(`{"account_name":"Binance","error_code":"auth","nested":{"x":1}}`))
	assert.Equal(t, "Synchronization failed", title)
	assert.Equal(t, "account name: Binance, error code: auth", line)

	_, line = notifications.Render(models.NotificationRecapDaily, json.RawMessage(`{"summary":"Portfolio up.","url":"https://app/dashboard?period=1D"}`))
	assert.Equal(t, "Portfolio up.\nDetails: https://app/dashboard?period=1D", line)

	masked := notifications.MaskURL("https://discord.com/api/webhooks/123/secret-token")
	assert.Equal(t, "https://discord.com/****oken", masked)
	assert.NotContains(t, masked, "secret")
	assert.Equal(t, "", notifications.MaskURL(""))
}
