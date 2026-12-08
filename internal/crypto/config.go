package crypto

import (
	"errors"
	"sync"

	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// developmentKey is the fixed master key used outside production when ENCRYPTION_KEY is not set.
// Never use it for real secrets.
var developmentKey = []byte("fihub-development-only-key-32byt")

// ErrMissingKey is returned in production when ENCRYPTION_KEY is not set
var ErrMissingKey = errors.New("ENCRYPTION_KEY (FIHUB_ENCRYPTION_KEY, 32 bytes base64) is required in production")

// LoadKeyring builds the keyring from the configuration:
//   - ENCRYPTION_KEY: current master key (32 bytes, base64), required in production
//   - ENCRYPTION_KEY_VERSION: version of the current master key (default 1)
//   - ENCRYPTION_PREVIOUS_KEYS: retired master keys still needed to decrypt, "version:base64key,..."
//
// Outside production, a fixed development key is used (with a warning) when ENCRYPTION_KEY is empty.
// Key values are never logged.
func LoadKeyring() (*Keyring, error) {
	production := viper.GetString("APP_ENV") == "production"

	version := viper.GetInt("ENCRYPTION_KEY_VERSION")
	if version == 0 {
		version = 1
	}
	if version < 1 {
		return nil, errors.New("ENCRYPTION_KEY_VERSION must be >= 1")
	}

	var current []byte
	if encoded := viper.GetString("ENCRYPTION_KEY"); encoded != "" {
		key, err := DecodeKey(encoded)
		if err != nil {
			return nil, err
		}
		current = key
	} else {
		if production {
			return nil, ErrMissingKey
		}
		zap.L().Warn("ENCRYPTION_KEY is not set: using the fixed development key, secrets are NOT protected")
		current = developmentKey
	}

	keys, err := ParsePreviousKeys(viper.GetString("ENCRYPTION_PREVIOUS_KEYS"))
	if err != nil {
		return nil, err
	}
	keys[version] = current

	return NewKeyring(version, keys)
}

var (
	_globalKeyringMu sync.RWMutex
	_globalKeyring   *Keyring
)

// K returns the global keyring
func K() *Keyring {
	_globalKeyringMu.RLock()
	defer _globalKeyringMu.RUnlock()
	return _globalKeyring
}

// ReplaceGlobals sets the global keyring and returns a function restoring the previous one
func ReplaceGlobals(k *Keyring) func() {
	_globalKeyringMu.Lock()
	defer _globalKeyringMu.Unlock()
	prev := _globalKeyring
	_globalKeyring = k
	return func() { ReplaceGlobals(prev) }
}
