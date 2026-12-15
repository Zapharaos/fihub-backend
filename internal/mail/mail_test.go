package mail

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/settings"
	"github.com/Zapharaos/go-at"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

// fakeSender records the sent messages
type fakeSender struct {
	sent []*goat.EmailMessage
	err  error
	last config
}

func (f *fakeSender) Send(m *goat.EmailMessage) error {
	f.sent = append(f.sent, m)
	return f.err
}

func (f *fakeSender) SendWithResult(m *goat.EmailMessage) (goat.SendResult, error) {
	return goat.SendResult{}, f.Send(m)
}

func useSender(f *fakeSender) func() {
	prev := newSender
	newSender = func(c config) goat.SenderService { f.last = c; return f }
	Invalidate()
	return func() { newSender = prev; Invalidate() }
}

// memorySettings is an in-memory settings.Repository
type memorySettings map[string][]byte

func (m memorySettings) Get(key string, out any) (bool, error) {
	raw, ok := m[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m memorySettings) Set(key string, value any) error {
	raw, err := json.Marshal(value)
	m[key] = raw
	return err
}

func TestSend(t *testing.T) {
	sender := &fakeSender{}
	defer useSender(sender)()
	defer viper.Set("APP_ENV", viper.Get("APP_ENV"))

	// Invalid recipient
	assert.ErrorIs(t, Send("nope", "s", "p", "h"), ErrInvalidRecipient)

	// Development: logged, never sent
	viper.Set("APP_ENV", "development")
	assert.NoError(t, Send("john@example.com", "subject", "plain", "<p>html</p>"))
	assert.Empty(t, sender.sent)

	// Production: sent through goat
	viper.Set("APP_ENV", "production")
	assert.NoError(t, Send("john@example.com", "subject", "plain", "<p>html</p>"))
	if assert.Len(t, sender.sent, 1) {
		assert.Equal(t, "john@example.com", sender.sent[0].To)
		assert.Equal(t, "<p>html</p>", sender.sent[0].HTMLContent)
	}

	// Provider failure
	sender.err = errors.New("provider down")
	assert.Error(t, Send("john@example.com", "subject", "plain", "<p>html</p>"))
}

func TestSettingsOverrideAndSwitch(t *testing.T) {
	sender := &fakeSender{}
	defer useSender(sender)()
	defer viper.Set("APP_ENV", viper.Get("APP_ENV"))
	viper.Set("APP_ENV", "production")
	viper.Set("EMAIL_PROVIDER", "sendgrid")
	viper.Set("SENDGRID_API_KEY", "env-key")
	defer viper.Set("SENDGRID_API_KEY", "")
	keyring, _ := crypto.NewKeyring(1, map[int][]byte{1: []byte("0123456789abcdef0123456789abcdef")})
	defer crypto.ReplaceGlobals(keyring)()
	store := memorySettings{}
	defer settings.ReplaceGlobals(store)()

	// Environment fallback
	assert.Equal(t, "env", Status().Source)

	// Invalid provider
	assert.ErrorIs(t, Update(models.EmailSettingsInput{Provider: "smtp"}), ErrInvalidSettings)

	// Database override, api key encrypted and never exposed
	assert.NoError(t, Update(models.EmailSettingsInput{EmailsEnabled: false, Provider: "brevo", SenderEmail: "a@b.com", APIKey: "db-key"}))
	assert.NotContains(t, string(store[settingsKey]), "db-key")
	status := Status()
	assert.Equal(t, "db", status.Source)
	assert.Equal(t, ProviderBrevo, status.EffectiveProvider)
	assert.True(t, status.APIKeySet)

	// Notification emails are blocked, transactional ones are always sent
	assert.NoError(t, SendNotification("john@example.com", "s", "p", "h"))
	assert.Empty(t, sender.sent)
	assert.NoError(t, Send("john@example.com", "s", "p", "h"))
	assert.Len(t, sender.sent, 1)
	assert.Equal(t, "db-key", sender.last.apiKey)

	// An empty api key keeps the stored one
	assert.NoError(t, Update(models.EmailSettingsInput{EmailsEnabled: true, Provider: "brevo"}))
	assert.NoError(t, SendNotification("john@example.com", "s", "p", "h"))
	assert.Equal(t, "db-key", sender.last.apiKey)
}

func TestInit(t *testing.T) {
	for _, provider := range []string{"", "sendgrid", "brevo", "BREVO", "unknown"} {
		viper.Set("EMAIL_PROVIDER", provider)
		Init()
		assert.Contains(t, []string{ProviderSendgrid, ProviderBrevo}, Status().Provider, provider)
	}
	viper.Set("EMAIL_PROVIDER", "")
}
