package models

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// CredentialsKindAPIKey is the only supported credentials kind
const CredentialsKindAPIKey = "api_key"

// CredentialsFieldMaxLength bounds every secret field
const CredentialsFieldMaxLength = 1024

var ErrCredentialsInvalid = errors.New("credentials-invalid")

// CredentialsInput is the body of PUT /account/{id}/credentials.
// It must never be logged, returned or included in an error.
type CredentialsInput struct {
	Kind       string `json:"kind" example:"api_key"`
	APIKey     string `json:"api_key"`
	APISecret  string `json:"api_secret"`
	Passphrase string `json:"passphrase,omitempty"`
}

// String hides the secrets when the input is printed by mistake
func (c CredentialsInput) String() string {
	return "CredentialsInput{kind:" + c.Kind + ", secrets:[REDACTED]}"
}

// GoString hides the secrets when the input is printed with %#v
func (c CredentialsInput) GoString() string {
	return c.String()
}

// Normalize trims the input
func (c *CredentialsInput) Normalize() {
	c.Kind = strings.TrimSpace(c.Kind)
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.APISecret = strings.TrimSpace(c.APISecret)
	c.Passphrase = strings.TrimSpace(c.Passphrase)
}

// IsValid checks a CredentialsInput (call Normalize first)
func (c *CredentialsInput) IsValid() (bool, error) {
	if c.Kind != CredentialsKindAPIKey || c.APIKey == "" || c.APISecret == "" {
		return false, ErrCredentialsInvalid
	}
	for _, v := range []string{c.APIKey, c.APISecret, c.Passphrase} {
		if utf8.RuneCountInString(v) > CredentialsFieldMaxLength {
			return false, ErrCredentialsInvalid
		}
	}
	return true, nil
}

// Hint returns "••••" followed by the last 4 characters of the api key
// (only the mask when the key is shorter than 8 characters, to never reveal half of it)
func (c *CredentialsInput) Hint() string {
	const mask = "••••"
	runes := []rune(c.APIKey)
	if len(runes) < 8 {
		return mask
	}
	return mask + string(runes[len(runes)-4:])
}

// CredentialsStatus is the public view of an account credentials (never the secret)
type CredentialsStatus struct {
	HasCredentials bool       `json:"has_credentials"`
	Kind           string     `json:"kind,omitempty" example:"api_key"`
	Hint           string     `json:"hint,omitempty" example:"••••1234"`
	UpdatedAt      *time.Time `json:"updated_at,omitempty"`
}
