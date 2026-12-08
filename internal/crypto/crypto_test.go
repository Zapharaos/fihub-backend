package crypto

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	k, err := GenerateKey()
	require.NoError(t, err)
	return k
}

func TestEncryptDecrypt(t *testing.T) {
	ring, err := NewKeyring(1, map[int][]byte{1: mustKey(t)})
	require.NoError(t, err)

	secret := []byte(`{"api_key":"abc","api_secret":"s3cr3t"}`)
	aad := []byte("account-1")
	env, err := ring.Encrypt(secret, aad)
	require.NoError(t, err)
	assert.Equal(t, 1, env.KeyVersion)
	assert.False(t, bytes.Contains(env.Ciphertext, []byte("s3cr3t")))
	assert.Len(t, env.Nonce, 12)

	plain, err := ring.Decrypt(env, aad)
	require.NoError(t, err)
	assert.Equal(t, secret, plain)

	// Two encryptions of the same secret differ (random DEK and nonces)
	env2, err := ring.Encrypt(secret, aad)
	require.NoError(t, err)
	assert.NotEqual(t, env.Ciphertext, env2.Ciphertext)
	assert.NotEqual(t, env.EncryptedDEK, env2.EncryptedDEK)
}

func TestTamperingFails(t *testing.T) {
	ring, err := NewKeyring(1, map[int][]byte{1: mustKey(t)})
	require.NoError(t, err)
	aad := []byte("account-1")
	env, err := ring.Encrypt([]byte("secret"), aad)
	require.NoError(t, err)

	flip := func(b []byte) []byte {
		c := append([]byte(nil), b...)
		c[0] ^= 0x01
		return c
	}

	cases := map[string]func(e Envelope) Envelope{
		"ciphertext":    func(e Envelope) Envelope { e.Ciphertext = flip(e.Ciphertext); return e },
		"nonce":         func(e Envelope) Envelope { e.Nonce = flip(e.Nonce); return e },
		"encrypted dek": func(e Envelope) Envelope { e.EncryptedDEK = flip(e.EncryptedDEK); return e },
		"dek nonce":     func(e Envelope) Envelope { e.DEKNonce = flip(e.DEKNonce); return e },
		"short nonce":   func(e Envelope) Envelope { e.Nonce = e.Nonce[:4]; return e },
	}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ring.Decrypt(alter(env), aad)
			assert.ErrorIs(t, err, ErrDecrypt)
		})
	}

	t.Run("other associated data", func(t *testing.T) {
		_, err := ring.Decrypt(env, []byte("account-2"))
		assert.ErrorIs(t, err, ErrDecrypt)
	})
	t.Run("unknown key version", func(t *testing.T) {
		e := env
		e.KeyVersion = 9
		_, err := ring.Decrypt(e, aad)
		assert.ErrorIs(t, err, ErrUnknownKeyVersion)
	})
	t.Run("wrong master key", func(t *testing.T) {
		other, err := NewKeyring(1, map[int][]byte{1: mustKey(t)})
		require.NoError(t, err)
		_, err = other.Decrypt(env, aad)
		assert.ErrorIs(t, err, ErrDecrypt)
	})
	t.Run("key version relabelled", func(t *testing.T) {
		// The DEK is bound to its key version: claiming another version with the same key fails
		k := mustKey(t)
		r, err := NewKeyring(2, map[int][]byte{1: k, 2: k})
		require.NoError(t, err)
		e, err := r.Encrypt([]byte("x"), aad)
		require.NoError(t, err)
		e.KeyVersion = 1
		_, err = r.Decrypt(e, aad)
		assert.ErrorIs(t, err, ErrDecrypt)
	})
}

func TestRotation(t *testing.T) {
	k1, k2 := mustKey(t), mustKey(t)
	aad := []byte("account-1")

	ringV1, err := NewKeyring(1, map[int][]byte{1: k1})
	require.NoError(t, err)
	env, err := ringV1.Encrypt([]byte("secret"), aad)
	require.NoError(t, err)

	// New current key v2, v1 kept as previous key: old envelopes still decrypt
	ringV2, err := NewKeyring(2, map[int][]byte{1: k1, 2: k2})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 2}, ringV2.Versions())
	plain, err := ringV2.Decrypt(env, aad)
	require.NoError(t, err)
	assert.Equal(t, []byte("secret"), plain)

	// Rewrap moves the DEK to v2, payload untouched
	rewrapped, err := ringV2.Rewrap(env, aad)
	require.NoError(t, err)
	assert.Equal(t, 2, rewrapped.KeyVersion)
	assert.Equal(t, env.Ciphertext, rewrapped.Ciphertext)

	// Once v1 is retired, only the rewrapped envelope decrypts
	ringOnlyV2, err := NewKeyring(2, map[int][]byte{2: k2})
	require.NoError(t, err)
	plain, err = ringOnlyV2.Decrypt(rewrapped, aad)
	require.NoError(t, err)
	assert.Equal(t, []byte("secret"), plain)
	_, err = ringOnlyV2.Decrypt(env, aad)
	assert.ErrorIs(t, err, ErrUnknownKeyVersion)

	// Rewrap of a current envelope is a no-op
	same, err := ringOnlyV2.Rewrap(rewrapped, aad)
	require.NoError(t, err)
	assert.Equal(t, rewrapped, same)
}

func TestNewKeyringErrors(t *testing.T) {
	_, err := NewKeyring(1, nil)
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, err = NewKeyring(1, map[int][]byte{1: []byte("short")})
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, err = NewKeyring(2, map[int][]byte{1: mustKey(t)})
	assert.ErrorIs(t, err, ErrUnknownKeyVersion)
}

func TestDecodeKeyAndPreviousKeys(t *testing.T) {
	k := mustKey(t)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawURLEncoding} {
		decoded, err := DecodeKey(enc.EncodeToString(k))
		require.NoError(t, err)
		assert.Equal(t, k, decoded)
	}
	_, err := DecodeKey(base64.StdEncoding.EncodeToString([]byte("too short")))
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, err = DecodeKey("%%%")
	assert.ErrorIs(t, err, ErrInvalidKey)

	keys, err := ParsePreviousKeys(" 1:" + base64.StdEncoding.EncodeToString(k) + " ,")
	require.NoError(t, err)
	assert.Equal(t, k, keys[1])
	for _, bad := range []string{"nokey", "x:abc", "0:" + base64.StdEncoding.EncodeToString(k), "1:abc"} {
		_, err := ParsePreviousKeys(bad)
		assert.Error(t, err, bad)
	}
}

func TestLoadKeyring(t *testing.T) {
	defer viper.Reset()
	k1, k2 := mustKey(t), mustKey(t)

	t.Run("production without key is refused", func(t *testing.T) {
		viper.Reset()
		viper.Set("APP_ENV", "production")
		_, err := LoadKeyring()
		assert.True(t, errors.Is(err, ErrMissingKey))
	})
	t.Run("development falls back to the fixed key", func(t *testing.T) {
		viper.Reset()
		viper.Set("APP_ENV", "development")
		ring, err := LoadKeyring()
		require.NoError(t, err)
		assert.Equal(t, 1, ring.CurrentVersion())
	})
	t.Run("current and previous keys", func(t *testing.T) {
		viper.Reset()
		viper.Set("APP_ENV", "production")
		viper.Set("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(k2))
		viper.Set("ENCRYPTION_KEY_VERSION", 2)
		viper.Set("ENCRYPTION_PREVIOUS_KEYS", "1:"+base64.StdEncoding.EncodeToString(k1))
		ring, err := LoadKeyring()
		require.NoError(t, err)
		assert.Equal(t, 2, ring.CurrentVersion())
		assert.Equal(t, []int{1, 2}, ring.Versions())
	})
	t.Run("invalid key", func(t *testing.T) {
		viper.Reset()
		viper.Set("ENCRYPTION_KEY", "short")
		_, err := LoadKeyring()
		assert.Error(t, err)
	})
	t.Run("globals", func(t *testing.T) {
		ring, err := NewKeyring(1, map[int][]byte{1: k1})
		require.NoError(t, err)
		restore := ReplaceGlobals(ring)
		assert.Same(t, ring, K())
		restore()
	})
}
