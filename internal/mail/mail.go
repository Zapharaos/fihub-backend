// Package mail sends the emails of the backend through go-at (goat), with a configurable provider.
//
// The configuration set by the administrators (app_settings "email" key, see internal/settings) overrides the
// environment: EMAIL_PROVIDER selects "sendgrid" (default, SENDGRID_* settings) or "brevo" (BREVO_* settings).
// It is re-read at most every cacheTTL (and right after an update in the process doing it).
// Outside production nothing is sent: the email is only logged (the OTP flows log their code on their own).
package mail

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/settings"
	"github.com/Zapharaos/go-at"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// Provider names
const (
	ProviderSendgrid = "sendgrid"
	ProviderBrevo    = "brevo"
)

// settingsKey is the app_settings key of the email configuration
const settingsKey = "email"

// cacheTTL bounds how long another process keeps an outdated configuration
const cacheTTL = 30 * time.Second

var (
	// ErrInvalidRecipient is returned when the recipient is not a valid email address
	ErrInvalidRecipient = errors.New("email-invalid")
	// ErrInvalidSettings is returned when the email settings are invalid
	ErrInvalidSettings = errors.New("email-settings-invalid")
)

// stored is the email configuration saved in app_settings (the api key is encrypted)
type stored struct {
	EmailsEnabled bool             `json:"emails_enabled"`
	Provider      string           `json:"provider"`
	SenderName    string           `json:"sender_name"`
	SenderEmail   string           `json:"sender_email"`
	APIKey        *crypto.Envelope `json:"api_key,omitempty"`
}

// config is the effective configuration
type config struct {
	enabled                       bool
	provider, name, email, apiKey string
	source                        string
	apiKeySet                     bool
}

var (
	cacheMu  sync.Mutex
	cached   *config
	cachedAt time.Time
)

// apiKeyAAD binds the encrypted api key to its setting
var apiKeyAAD = []byte("app_settings.email.api_key")

func normalizeProvider(provider string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != ProviderBrevo {
		return ProviderSendgrid
	}
	return provider
}

// envConfig reads the configuration of the environment
func envConfig() config {
	provider := normalizeProvider(viper.GetString("EMAIL_PROVIDER"))
	prefix := strings.ToUpper(provider) + "_"
	c := config{enabled: true, provider: provider, source: "env",
		name: viper.GetString(prefix + "SENDER_NAME"), email: viper.GetString(prefix + "SENDER_EMAIL"),
		apiKey: viper.GetString(prefix + "API_KEY")}
	c.apiKeySet = c.apiKey != ""
	return c
}

// load returns the effective configuration: the database values override the environment
func load() config {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if cached != nil && time.Since(cachedAt) < cacheTTL {
		return *cached
	}
	c := envConfig()
	if repository := settings.R(); repository != nil {
		var s stored
		found, err := repository.Get(settingsKey, &s)
		if err != nil {
			zap.L().Error("Load email settings", zap.Error(err))
		} else if found {
			c.source, c.enabled = "db", s.EmailsEnabled
			if s.Provider != "" {
				c.provider = normalizeProvider(s.Provider)
			}
			if s.SenderName != "" {
				c.name = s.SenderName
			}
			if s.SenderEmail != "" {
				c.email = s.SenderEmail
			}
			if s.APIKey != nil {
				if key, err := openAPIKey(*s.APIKey); err != nil {
					zap.L().Error("Decrypt email api key, using the environment one", zap.Error(err))
				} else {
					c.apiKey, c.apiKeySet = key, true
				}
			}
		}
	}
	cached, cachedAt = &c, time.Now()
	return c
}

func openAPIKey(env crypto.Envelope) (string, error) {
	keyring := crypto.K()
	if keyring == nil {
		return "", crypto.ErrMissingKey
	}
	plaintext, err := keyring.Decrypt(env, apiKeyAAD)
	return string(plaintext), err
}

// Invalidate drops the cached configuration (next send reloads it)
func Invalidate() {
	cacheMu.Lock()
	cached = nil
	cacheMu.Unlock()
}

// Init logs the effective email provider (the configuration itself is resolved on each send)
func Init() {
	Invalidate()
	c := load()
	zap.L().Info("Email provider configured", zap.String("provider", c.provider), zap.String("source", c.source))
}

// newSender builds the provider service (variable for the tests)
var newSender = func(c config) goat.SenderService {
	if c.provider == ProviderBrevo {
		return goat.NewBrevoService(c.apiKey, c.name, c.email)
	}
	return goat.NewSendgridService(c.apiKey, c.name, c.email)
}

func send(c config, to, subject, plainTextContent, htmlContent string) error {
	if !goat.IsEmailValid(to) {
		return ErrInvalidRecipient
	}
	if viper.GetString("APP_ENV") != "production" {
		zap.L().Info("Email not sent (debug mode)", zap.String("to", to), zap.String("subject", subject))
		return nil
	}
	return newSender(c).Send(goat.NewEmailMessage(to, subject, plainTextContent, htmlContent))
}

// Send sends a transactional email (OTP, password reset): always sent, whatever the emails_enabled switch.
// Outside production, the email is only logged.
func Send(to, subject, plainTextContent, htmlContent string) error {
	return send(load(), to, subject, plainTextContent, htmlContent)
}

// SendNotification sends a notification email, skipped (nil) when the administrators disabled them
func SendNotification(to, subject, plainTextContent, htmlContent string) error {
	c := load()
	if !c.enabled {
		zap.L().Info("Notification email skipped (disabled by the administrators)")
		return nil
	}
	return send(c, to, subject, plainTextContent, htmlContent)
}

// Status returns the admin view of the effective configuration (never the api key)
func Status() models.EmailSettings {
	c := load()
	appEnv := viper.GetString("APP_ENV")
	return models.EmailSettings{EmailsEnabled: c.enabled, Provider: c.provider, SenderName: c.name, SenderEmail: c.email,
		APIKeySet: c.apiKeySet, EffectiveProvider: c.provider, Source: c.source, AppEnv: appEnv, SendingEnabled: appEnv == "production"}
}

// Update saves the configuration in the database (an empty api key keeps the stored one)
func Update(input models.EmailSettingsInput) error {
	repository := settings.R()
	if repository == nil {
		return errors.New("settings unavailable")
	}
	provider := strings.ToLower(strings.TrimSpace(input.Provider))
	if (provider != ProviderSendgrid && provider != ProviderBrevo) ||
		(input.SenderEmail != "" && !goat.IsEmailValid(input.SenderEmail)) || len(input.SenderName) > 100 {
		return ErrInvalidSettings
	}
	var previous stored
	if _, err := repository.Get(settingsKey, &previous); err != nil {
		return err
	}
	s := stored{EmailsEnabled: input.EmailsEnabled, Provider: provider, SenderName: strings.TrimSpace(input.SenderName),
		SenderEmail: strings.TrimSpace(input.SenderEmail), APIKey: previous.APIKey}
	if input.APIKey != "" {
		keyring := crypto.K()
		if keyring == nil {
			return crypto.ErrMissingKey
		}
		env, err := keyring.Encrypt([]byte(input.APIKey), apiKeyAAD)
		if err != nil {
			return err
		}
		s.APIKey = &env
	}
	if err := repository.Set(settingsKey, s); err != nil {
		return err
	}
	Invalidate()
	return nil
}
