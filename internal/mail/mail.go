// Package mail sends the emails of the backend through go-at (goat), with a configurable provider.
//
// EMAIL_PROVIDER selects the provider: "sendgrid" (default, SENDGRID_* settings) or "brevo" (BREVO_* settings).
// Outside production nothing is sent: the email is only logged (the OTP flows log their code on their own).
package mail

import (
	"errors"
	"strings"

	"github.com/Zapharaos/go-at"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// Provider names
const (
	ProviderSendgrid = "sendgrid"
	ProviderBrevo    = "brevo"
)

// ErrInvalidRecipient is returned when the recipient is not a valid email address
var ErrInvalidRecipient = errors.New("email-invalid")

// Init installs the sender service of the configured provider as the goat global service
func Init() {
	switch provider := strings.ToLower(strings.TrimSpace(viper.GetString("EMAIL_PROVIDER"))); provider {
	case ProviderBrevo:
		goat.SetSenderService(goat.NewBrevoService(
			viper.GetString("BREVO_API_KEY"),
			viper.GetString("BREVO_SENDER_NAME"),
			viper.GetString("BREVO_SENDER_EMAIL"),
		))
		zap.L().Info("Email provider configured", zap.String("provider", ProviderBrevo))
	default:
		if provider != "" && provider != ProviderSendgrid {
			zap.L().Warn("Unknown email provider, falling back to sendgrid", zap.String("provider", provider))
		}
		goat.SetSenderService(goat.NewSendgridService(
			viper.GetString("SENDGRID_API_KEY"),
			viper.GetString("SENDGRID_SENDER_NAME"),
			viper.GetString("SENDGRID_SENDER_EMAIL"),
		))
		zap.L().Info("Email provider configured", zap.String("provider", ProviderSendgrid))
	}
}

// Send sends an email (plain text and HTML contents). Outside production, the email is only logged.
func Send(to, subject, plainTextContent, htmlContent string) error {
	if !goat.IsEmailValid(to) {
		return ErrInvalidRecipient
	}
	if viper.GetString("APP_ENV") != "production" {
		zap.L().Info("Email not sent (debug mode)", zap.String("to", to), zap.String("subject", subject))
		return nil
	}
	return goat.Send(goat.NewEmailMessage(to, subject, plainTextContent, htmlContent))
}
