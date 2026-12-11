package service

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp/templates"
	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/go-at"
	"go.uber.org/zap"
	"golang.org/x/text/language"
)

// ExpiryDecision is the result of the expiry check of a connection
type ExpiryDecision struct {
	// Status is the new status (active, expiring or expired)
	Status string
	// Threshold is the reminder reached (days), 0 when expired, -1 when none
	Threshold int
	// Notify tells whether a notification must be sent (a reminder is sent once per threshold)
	Notify bool
	// DaysLeft is the number of days before the expiry (rounded up, 0 when expired)
	DaysLeft int
}

// EvaluateExpiry decides the status of a consent valid until validUntil at now. thresholds are the reminders in
// days (e.g. 14, 7, 1); lastNotified is the last reminder sent (nil: none, 0: expiry notified).
func EvaluateExpiry(validUntil, now time.Time, thresholds []int, lastNotified *int) ExpiryDecision {
	if !now.Before(validUntil) {
		return ExpiryDecision{Status: models.BankStatusExpired, Threshold: 0, DaysLeft: 0,
			Notify: lastNotified == nil || *lastNotified != 0}
	}
	daysLeft := int(math.Ceil(validUntil.Sub(now).Hours() / 24))
	sorted := append([]int(nil), thresholds...)
	sort.Ints(sorted)
	for _, t := range sorted { // the tightest threshold reached
		if t > 0 && daysLeft <= t {
			notify := lastNotified == nil || *lastNotified <= 0 || t < *lastNotified
			return ExpiryDecision{Status: models.BankStatusExpiring, Threshold: t, Notify: notify, DaysLeft: daysLeft}
		}
	}
	return ExpiryDecision{Status: models.BankStatusActive, Threshold: -1, DaysLeft: daysLeft}
}

// CheckExpiry updates the status of the active and expiring connections and sends the reminders
// (in-app and email) at the configured thresholds, then once at the expiry.
func (m *BankManager) CheckExpiry(ctx context.Context) error {
	list, err := repositories.Banks().ListConnectionsByStatus([]string{models.BankStatusActive, models.BankStatusExpiring})
	if err != nil {
		return err
	}
	now := m.now()
	for _, rec := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if rec.ValidUntil == nil {
			continue
		}
		d := EvaluateExpiry(*rec.ValidUntil, now, m.Config.Thresholds, rec.LastNotifiedThreshold)
		threshold := rec.LastNotifiedThreshold
		if d.Notify {
			t := d.Threshold
			threshold = &t
		}
		if d.Status == rec.Status && !d.Notify {
			continue
		}
		if err := repositories.Banks().SetExpiryStatus(rec.ID, d.Status, threshold); err != nil {
			zap.L().Error("Update bank connection expiry", zap.String("connection_id", rec.ID.String()), zap.Error(err))
			continue
		}
		if !d.Notify {
			continue
		}
		if d.Status == models.BankStatusExpired {
			m.notifyConsent(rec, models.NotificationBankConsentExpired, 0, 0)
		} else {
			m.notifyConsent(rec, models.NotificationBankConsentExpiring, d.DaysLeft, d.Threshold)
		}
	}
	return nil
}

// SyncAll synchronizes the active and expiring connections (scheduler)
func (m *BankManager) SyncAll(ctx context.Context) {
	list, err := repositories.Banks().ListConnectionsByStatus([]string{models.BankStatusActive, models.BankStatusExpiring})
	if err != nil {
		zap.L().Error("List bank connections to synchronize", zap.Error(err))
		return
	}
	for _, rec := range list {
		if ctx.Err() != nil {
			return
		}
		imported, duplicates, err := m.SyncConnectionWithTrigger(ctx, rec.UserID, rec.ID, models.SyncTriggerSchedule)
		if err != nil {
			continue // recorded on the connection
		}
		zap.L().Info("Bank connection synchronized", zap.String("connection_id", rec.ID.String()),
			zap.Int("imported", imported), zap.Int("duplicates", duplicates))
	}
}

// BankConsentData is the data of the consent notifications
type BankConsentData struct {
	ConnectionID string `json:"connectionId"`
	BankName     string `json:"bankName"`
	ValidUntil   string `json:"validUntil"`
	DaysLeft     int    `json:"daysLeft,omitempty"`
	Threshold    int    `json:"threshold,omitempty"`
}

// notifyConsent sends the in-app notification and, when enabled by the user, the email
func (m *BankManager) notifyConsent(rec repositories.BankConnectionRecord, notificationType string, daysLeft, threshold int) {
	data := BankConsentData{ConnectionID: rec.ID.String(), BankName: rec.ASPSPName, DaysLeft: daysLeft, Threshold: threshold}
	if rec.ValidUntil != nil {
		data.ValidUntil = rec.ValidUntil.UTC().Format(time.RFC3339)
	}
	if m.Notify != nil {
		m.Notify(rec.UserID, notificationType, data)
	}
	if m.SendMail == nil || repositories.Banks() == nil {
		return
	}
	email, enabled, err := repositories.Banks().UserContact(rec.UserID)
	if err != nil || !enabled || email == "" {
		return
	}
	subject, plainText, html := BuildBankConsentEmail(i18n.DefaultLanguage(), notificationType, data)
	if err := m.SendMail(email, subject, plainText, html); err != nil {
		zap.L().Warn("Send bank consent email", zap.String("connection_id", rec.ID.String()), zap.Error(err))
	}
}

const bankConsentHTML = `
<h1>
	{{.Greeting}}
</h1>
<p>
	{{.MainContent}}
</p>
`

// BuildBankConsentEmail renders the consent reminder (expiring) or expiry email, translated with lingo
func BuildBankConsentEmail(lang language.Tag, notificationType string, data BankConsentData) (subject, plainText, html string) {
	tag := i18n.Normalize(lang)
	params := map[string]any{"BankName": data.BankName, "DaysLeft": data.DaysLeft, "ValidUntil": data.ValidUntil}
	if len(data.ValidUntil) >= 10 {
		params["ValidUntil"] = data.ValidUntil[:10]
	}
	if notificationType == models.NotificationBankConsentExpired {
		subject = i18n.T(tag, "EmailBankConsentExpiredTitle", "Reconnect your bank {{.BankName}}", params)
		plainText = i18n.T(tag, "EmailBankConsentExpiredContent",
			"The access of Fihub to your bank {{.BankName}} has expired. Reconnect it from the bank connections settings to resume the synchronization.", params)
	} else {
		subject = i18n.T(tag, "EmailBankConsentExpiringTitle", "Your bank connection {{.BankName}} expires in {{.DaysLeft}} day(s)", params)
		plainText = i18n.T(tag, "EmailBankConsentExpiringContent",
			"The access of Fihub to your bank {{.BankName}} expires on {{.ValidUntil}}. Renew it from the bank connections settings to keep your accounts synchronized.", params)
	}
	content := goat.Template{
		Name:       "bank_consent",
		ContentRaw: bankConsentHTML,
		Data: struct {
			Greeting    string
			MainContent string
		}{Greeting: i18n.T(tag, "EmailGreeting", "Hello!", nil), MainContent: plainText},
	}
	labels := templates.LayoutLabels{
		Help:       i18n.T(tag, "EmailFooterHelp", "Need help? Contact us at", nil),
		Copyrights: i18n.T(tag, "EmailFooterCopyrights", "Copyright © {{.Year}}. All rights reserved.", map[string]int{"Year": time.Now().Year()}),
	}
	rendered, err := templates.Build(content, labels)
	if err != nil {
		rendered = plainText
	}
	return subject, plainText, rendered
}
