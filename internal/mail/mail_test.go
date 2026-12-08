package mail

import (
	"errors"
	"testing"

	"github.com/Zapharaos/go-at"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

// fakeSender records the sent messages
type fakeSender struct {
	sent []*goat.EmailMessage
	err  error
}

func (f *fakeSender) Send(m *goat.EmailMessage) error {
	f.sent = append(f.sent, m)
	return f.err
}

func (f *fakeSender) SendWithResult(m *goat.EmailMessage) (goat.SendResult, error) {
	return goat.SendResult{}, f.Send(m)
}

func TestSend(t *testing.T) {
	sender := &fakeSender{}
	defer goat.SetSenderService(sender)()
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
		assert.Equal(t, "subject", sender.sent[0].Subject)
		assert.Equal(t, "<p>html</p>", sender.sent[0].HTMLContent)
	}

	// Provider failure
	sender.err = errors.New("provider down")
	assert.Error(t, Send("john@example.com", "subject", "plain", "<p>html</p>"))
}

func TestInit(t *testing.T) {
	defer goat.SetSenderService(goat.GetSenderService())()
	for _, provider := range []string{"", "sendgrid", "brevo", "BREVO", "unknown"} {
		viper.Set("EMAIL_PROVIDER", provider)
		Init()
		assert.NotNil(t, goat.GetSenderService(), provider)
	}
	viper.Set("EMAIL_PROVIDER", "")
}
