// Package credentials seals and opens the API credentials of an account (envelope encryption bound to
// the account id, see internal/crypto). It is shared by the transaction service (storage) and the sync
// service (use by the connectors). Decrypted credentials must never be logged, returned or put in errors.
package credentials

import (
	"encoding/json"

	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// payload is the encrypted content of api key credentials
type payload struct {
	APIKey     string `json:"api_key"`
	APISecret  string `json:"api_secret"`
	Passphrase string `json:"passphrase,omitempty"`
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// Seal encrypts credentials for an account with the global keyring
func Seal(accountID uuid.UUID, input models.CredentialsInput) (crypto.Envelope, error) {
	keyring := crypto.K()
	if keyring == nil {
		return crypto.Envelope{}, crypto.ErrMissingKey
	}
	plaintext, err := json.Marshal(payload{APIKey: input.APIKey, APISecret: input.APISecret, Passphrase: input.Passphrase})
	if err != nil {
		return crypto.Envelope{}, err
	}
	defer wipe(plaintext)
	return keyring.Encrypt(plaintext, []byte(accountID.String()))
}

// Open decrypts the credentials of an account with the global keyring
func Open(accountID uuid.UUID, kind string, env crypto.Envelope) (models.CredentialsInput, error) {
	keyring := crypto.K()
	if keyring == nil {
		return models.CredentialsInput{}, crypto.ErrMissingKey
	}
	plaintext, err := keyring.Decrypt(env, []byte(accountID.String()))
	if err != nil {
		return models.CredentialsInput{}, err
	}
	defer wipe(plaintext)
	var p payload
	if err := json.Unmarshal(plaintext, &p); err != nil {
		return models.CredentialsInput{}, crypto.ErrDecrypt
	}
	return models.CredentialsInput{Kind: kind, APIKey: p.APIKey, APISecret: p.APISecret, Passphrase: p.Passphrase}, nil
}
