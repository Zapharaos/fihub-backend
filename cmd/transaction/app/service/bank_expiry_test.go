package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func intPtr(v int) *int { return &v }

func TestEvaluateExpiry(t *testing.T) {
	now := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	thresholds := []int{14, 7, 1}
	day := 24 * time.Hour
	tests := []struct {
		name         string
		validUntil   time.Time
		lastNotified *int
		want         ExpiryDecision
	}{
		{"far away", now.Add(30 * day), nil, ExpiryDecision{Status: models.BankStatusActive, Threshold: -1, DaysLeft: 30}},
		{"J-14 first reminder", now.Add(14 * day), nil, ExpiryDecision{Status: models.BankStatusExpiring, Threshold: 14, Notify: true, DaysLeft: 14}},
		{"J-13 already reminded at 14", now.Add(13 * day), intPtr(14), ExpiryDecision{Status: models.BankStatusExpiring, Threshold: 14, DaysLeft: 13}},
		{"J-7 second reminder", now.Add(7 * day), intPtr(14), ExpiryDecision{Status: models.BankStatusExpiring, Threshold: 7, Notify: true, DaysLeft: 7}},
		{"J-3 skipped check catches up on 7", now.Add(3 * day), nil, ExpiryDecision{Status: models.BankStatusExpiring, Threshold: 7, Notify: true, DaysLeft: 3}},
		{"J-1 last reminder (rounded up)", now.Add(10 * time.Hour), intPtr(7), ExpiryDecision{Status: models.BankStatusExpiring, Threshold: 1, Notify: true, DaysLeft: 1}},
		{"J-1 reminded once", now.Add(5 * time.Hour), intPtr(1), ExpiryDecision{Status: models.BankStatusExpiring, Threshold: 1, DaysLeft: 1}},
		{"expired", now.Add(-time.Minute), intPtr(1), ExpiryDecision{Status: models.BankStatusExpired, Threshold: 0, Notify: true}},
		{"expired, already notified", now.Add(-day), intPtr(0), ExpiryDecision{Status: models.BankStatusExpired, Threshold: 0}},
		{"exactly at the expiry", now, nil, ExpiryDecision{Status: models.BankStatusExpired, Threshold: 0, Notify: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, EvaluateExpiry(tt.validUntil, now, thresholds, tt.lastNotified))
		})
	}
}

// fakeBanks is an in-memory BankRepository covering the expiry check
type fakeBanks struct {
	repositories.BankRepository
	mu          sync.Mutex
	connections map[uuid.UUID]repositories.BankConnectionRecord
}

func (f *fakeBanks) ListConnectionsByStatus(statuses []string) ([]repositories.BankConnectionRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []repositories.BankConnectionRecord
	for _, c := range f.connections {
		for _, s := range statuses {
			if c.Status == s {
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func (f *fakeBanks) SetExpiryStatus(id uuid.UUID, status string, threshold *int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.connections[id]
	c.Status, c.LastNotifiedThreshold = status, threshold
	f.connections[id] = c
	return nil
}

func (f *fakeBanks) ActivateConnection(id uuid.UUID, _ crypto.Envelope, validUntil time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.connections[id]
	c.Status, c.ValidUntil, c.LastNotifiedThreshold = models.BankStatusActive, &validUntil, nil
	f.connections[id] = c
	return nil
}

func (f *fakeBanks) UserContact(uuid.UUID) (string, bool, error) {
	return "user@example.com", true, nil
}

type sentNotification struct {
	kind string
	data BankConsentData
}

func TestCheckExpiry_RemindersOncePerThreshold(t *testing.T) {
	now := time.Date(2025, 1, 1, 8, 0, 0, 0, time.UTC)
	validUntil := now.Add(15 * 24 * time.Hour)
	id, userID := uuid.New(), uuid.New()
	repo := &fakeBanks{connections: map[uuid.UUID]repositories.BankConnectionRecord{
		id: {ID: id, UserID: userID, ASPSPName: "Mock ASPSP", Status: models.BankStatusActive, ValidUntil: &validUntil},
	}}
	defer repositories.ReplaceBankGlobals(repo)()

	var notified []sentNotification
	var emails []string
	m := NewBankManager(nil, BankConfig{})
	m.Now = func() time.Time { return now }
	m.Notify = func(u uuid.UUID, kind string, data any) {
		assert.Equal(t, userID, u)
		notified = append(notified, sentNotification{kind, data.(BankConsentData)})
	}
	m.SendMail = func(to, subject, plain, html string) error {
		emails = append(emails, subject)
		return nil
	}

	// run the daily check for 17 days (twice a day: the reminders must not be duplicated)
	for i := 0; i < 34; i++ {
		require.NoError(t, m.CheckExpiry(context.Background()))
		now = now.Add(12 * time.Hour)
	}

	require.Len(t, notified, 4)
	assert.Equal(t, models.NotificationBankConsentExpiring, notified[0].kind)
	assert.Equal(t, 14, notified[0].data.Threshold)
	assert.Equal(t, 7, notified[1].data.Threshold)
	assert.Equal(t, 1, notified[2].data.Threshold)
	assert.Equal(t, models.NotificationBankConsentExpired, notified[3].kind)
	assert.Equal(t, id.String(), notified[3].data.ConnectionID)
	assert.Equal(t, "Mock ASPSP", notified[3].data.BankName)
	assert.Equal(t, validUntil.Format(time.RFC3339), notified[3].data.ValidUntil)
	assert.Len(t, emails, 4)
	assert.Equal(t, models.BankStatusExpired, repo.connections[id].Status)

	// a renewal resets the reminders
	renewed := now.Add(10 * 24 * time.Hour)
	require.NoError(t, repo.ActivateConnection(id, crypto.Envelope{}, renewed))
	require.NoError(t, m.CheckExpiry(context.Background()))
	require.Len(t, notified, 5)
	assert.Equal(t, 14, notified[4].data.Threshold)
	assert.Equal(t, models.BankStatusExpiring, repo.connections[id].Status)
}

func TestBuildBankConsentEmail(t *testing.T) {
	data := BankConsentData{BankName: "Mock ASPSP", ValidUntil: "2025-01-15T00:00:00Z", DaysLeft: 7}
	subject, plain, html := BuildBankConsentEmail(language.English, models.NotificationBankConsentExpiring, data)
	assert.Contains(t, subject, "Mock ASPSP")
	assert.Contains(t, subject, "7")
	assert.Contains(t, plain, "2025-01-15")
	assert.NotEmpty(t, html)

	subject, _, _ = BuildBankConsentEmail(language.English, models.NotificationBankConsentExpired, data)
	assert.Contains(t, subject, "Mock ASPSP")
}
