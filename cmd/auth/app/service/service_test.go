package service

import (
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"testing"
)

func TestNewAuthService(t *testing.T) {
	const strongKey = "0123456789abcdef0123456789abcdef-strong"

	tests := []struct {
		name       string
		appEnv     string
		signingKey string
		expected   string
	}{
		{"development without key uses dev key", "development", "", devSigningKey},
		{"development with short key uses dev key", "development", "short", devSigningKey},
		{"development with strong key", "development", strongKey, strongKey},
		{"production with strong key", "production", strongKey, strongKey},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Set("APP_ENV", tt.appEnv)
			viper.Set("JWT_SIGNING_KEY", tt.signingKey)
			defer viper.Set("JWT_SIGNING_KEY", "")
			defer viper.Set("APP_ENV", "")

			service := NewAuthService(nil)

			assert.Equal(t, []byte(tt.expected), service.signingKey)
			assert.Equal(t, nil, service.userClient)
		})
	}
}
