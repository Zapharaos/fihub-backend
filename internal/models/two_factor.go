package models

import (
	"time"

	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/google/uuid"
)

// TwoFactor is the TOTP configuration of a user. The secret is stored encrypted (envelope encryption).
type TwoFactor struct {
	UserID       uuid.UUID  `db:"user_id"`
	Ciphertext   []byte     `db:"ciphertext"`
	Nonce        []byte     `db:"nonce"`
	EncryptedDEK []byte     `db:"encrypted_dek"`
	DEKNonce     []byte     `db:"dek_nonce"`
	KeyVersion   int        `db:"key_version"`
	LastUsedStep int64      `db:"last_used_step"`
	CreatedAt    time.Time  `db:"created_at"`
	EnabledAt    *time.Time `db:"enabled_at"`
}

// Enabled reports whether the setup was confirmed
func (t TwoFactor) Enabled() bool {
	return t.EnabledAt != nil
}

// Envelope returns the encrypted secret
func (t TwoFactor) Envelope() crypto.Envelope {
	return crypto.Envelope{
		Ciphertext:   t.Ciphertext,
		Nonce:        t.Nonce,
		EncryptedDEK: t.EncryptedDEK,
		DEKNonce:     t.DEKNonce,
		KeyVersion:   t.KeyVersion,
	}
}

// SetEnvelope stores an encrypted secret
func (t *TwoFactor) SetEnvelope(env crypto.Envelope) {
	t.Ciphertext = env.Ciphertext
	t.Nonce = env.Nonce
	t.EncryptedDEK = env.EncryptedDEK
	t.DEKNonce = env.DEKNonce
	t.KeyVersion = env.KeyVersion
}

// TwoFactorStatus is the public 2FA state of a user
type TwoFactorStatus struct {
	Enabled                bool       `json:"enabled"`
	EnabledAt              *time.Time `json:"enabled_at,omitempty"`
	RecoveryCodesRemaining int        `json:"recovery_codes_remaining"`
}

// TwoFactorSetup holds what the user needs to configure an authenticator app
type TwoFactorSetup struct {
	Secret     string `json:"secret"`      // base32, for manual entry
	OtpauthURI string `json:"otpauth_uri"` // otpauth://totp/... encoded in the QR code
	QRCode     string `json:"qr_code"`     // data:image/png;base64,...
}

// TwoFactorCodeInput carries an authenticator code (or, where accepted, a recovery code)
type TwoFactorCodeInput struct {
	Code string `json:"code"`
}

// TwoFactorRecoveryCodes is returned once, when recovery codes are (re)generated
type TwoFactorRecoveryCodes struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

// TwoFactorLoginInput completes a login requiring a second factor
type TwoFactorLoginInput struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

// TokenResponse is returned by the login endpoint. When two-factor authentication is enabled,
// Token is empty and TwoFactorRequired is true: the client must then post the code with ChallengeToken.
type TokenResponse struct {
	Token             string `json:"token,omitempty"`
	TwoFactorRequired bool   `json:"two_factor_required"`
	ChallengeToken    string `json:"challenge_token,omitempty"`
}

// AuthConfig are the public authentication settings shown by the login page
type AuthConfig struct {
	SignupEnabled    bool   `json:"signup_enabled"`
	SignupLocked     bool   `json:"signup_locked"` // disabled by the configuration: the admin setting has no effect
	OIDCEnabled      bool   `json:"oidc_enabled"`
	OIDCProviderName string `json:"oidc_provider_name"`
	OIDCIconURL      string `json:"oidc_icon_url"`
}

// SignupSettingsInput is the admin signup setting
type SignupSettingsInput struct {
	Enabled *bool `json:"enabled"`
}

// OIDCSettings are the single sign-on settings of the admin panel. ClientSecret is write only: empty keeps the
// stored one, ClientSecretSet tells whether one is stored.
type OIDCSettings struct {
	Enabled           bool     `json:"enabled"`
	ProviderName      string   `json:"provider_name"`
	IssuerURL         string   `json:"issuer_url"`
	ClientID          string   `json:"client_id"`
	ClientSecret      string   `json:"client_secret,omitempty"`
	ClientSecretSet   bool     `json:"client_secret_set"`
	RedirectURL       string   `json:"redirect_url"`
	AdditionalScopes  []string `json:"additional_scopes"`
	RoleClaim         string   `json:"role_claim"`
	AllowedRoles      []string `json:"allowed_roles"`
	AdminRoles        []string `json:"admin_roles"`
	RoleMapping       []string `json:"role_mapping"`
	SkipEmailVerified bool     `json:"skip_email_verified"`
	SkipIssuerCheck   bool     `json:"skip_issuer_check"`
	IconURL           string   `json:"icon_url"`
}
