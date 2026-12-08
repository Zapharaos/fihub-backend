// Package crypto implements envelope encryption of secrets (AES-256-GCM).
//
// Each secret is encrypted with a random data encryption key (DEK); the DEK is itself encrypted with
// the master key (key encryption key) identified by a version number, so that master keys can be rotated
// (Keyring.Rewrap) without decrypting the stored payloads with a new DEK.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// KeySize is the size of master keys and DEKs (AES-256)
const KeySize = 32

var (
	// ErrDecrypt is returned when a ciphertext cannot be decrypted (altered data, wrong key or associated data)
	ErrDecrypt = errors.New("crypto: decryption failed")
	// ErrUnknownKeyVersion is returned when an envelope references a master key absent from the keyring
	ErrUnknownKeyVersion = errors.New("crypto: unknown key version")
	// ErrInvalidKey is returned when a master key is not 32 bytes long
	ErrInvalidKey = errors.New("crypto: master key must be 32 bytes")
)

// Envelope is an encrypted secret and its encrypted DEK
type Envelope struct {
	Ciphertext   []byte // payload encrypted with the DEK
	Nonce        []byte // nonce of the payload encryption
	EncryptedDEK []byte // DEK encrypted with the master key
	DEKNonce     []byte // nonce of the DEK encryption
	KeyVersion   int    // version of the master key used to encrypt the DEK
}

// Keyring holds the master keys by version; new envelopes use the current version
type Keyring struct {
	current int
	keys    map[int][]byte
}

// NewKeyring builds a keyring. The current key must be present in keys and every key must be 32 bytes.
func NewKeyring(current int, keys map[int][]byte) (*Keyring, error) {
	if len(keys) == 0 {
		return nil, ErrInvalidKey
	}
	copied := make(map[int][]byte, len(keys))
	for version, key := range keys {
		if len(key) != KeySize {
			return nil, fmt.Errorf("%w (version %d)", ErrInvalidKey, version)
		}
		copied[version] = append([]byte(nil), key...)
	}
	if _, ok := copied[current]; !ok {
		return nil, ErrUnknownKeyVersion
	}
	return &Keyring{current: current, keys: copied}, nil
}

// CurrentVersion returns the version used for new envelopes
func (k *Keyring) CurrentVersion() int {
	return k.current
}

// Versions returns the known key versions, sorted
func (k *Keyring) Versions() []int {
	versions := make([]int, 0, len(k.keys))
	for v := range k.keys {
		versions = append(versions, v)
	}
	sort.Ints(versions)
	return versions
}

// GenerateKey returns a random 32 bytes key
func GenerateKey() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// seal encrypts plaintext with key (AES-256-GCM) and a random nonce
func seal(key, plaintext, aad []byte) (ciphertext, nonce []byte, err error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nonce, nil
}

// open decrypts a ciphertext sealed by seal
func open(key, ciphertext, nonce, aad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, ErrDecrypt
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// dekAAD binds an encrypted DEK to its key version and to the caller associated data
func dekAAD(version int, aad []byte) []byte {
	return append([]byte("dek:v"+strconv.Itoa(version)+":"), aad...)
}

// Encrypt encrypts plaintext with a new random DEK, itself encrypted with the current master key.
// aad (e.g. the owning account id) is authenticated: decrypting with another aad fails.
func (k *Keyring) Encrypt(plaintext, aad []byte) (Envelope, error) {
	dek, err := GenerateKey()
	if err != nil {
		return Envelope{}, err
	}
	defer wipe(dek)

	ciphertext, nonce, err := seal(dek, plaintext, aad)
	if err != nil {
		return Envelope{}, err
	}
	encryptedDEK, dekNonce, err := seal(k.keys[k.current], dek, dekAAD(k.current, aad))
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{
		Ciphertext:   ciphertext,
		Nonce:        nonce,
		EncryptedDEK: encryptedDEK,
		DEKNonce:     dekNonce,
		KeyVersion:   k.current,
	}, nil
}

// unwrapDEK decrypts the DEK of an envelope
func (k *Keyring) unwrapDEK(env Envelope, aad []byte) ([]byte, error) {
	master, ok := k.keys[env.KeyVersion]
	if !ok {
		return nil, ErrUnknownKeyVersion
	}
	return open(master, env.EncryptedDEK, env.DEKNonce, dekAAD(env.KeyVersion, aad))
}

// Decrypt decrypts an envelope (ErrDecrypt when any part was altered)
func (k *Keyring) Decrypt(env Envelope, aad []byte) ([]byte, error) {
	dek, err := k.unwrapDEK(env, aad)
	if err != nil {
		return nil, err
	}
	defer wipe(dek)
	return open(dek, env.Ciphertext, env.Nonce, aad)
}

// Rewrap re-encrypts the DEK of an envelope with the current master key (key rotation).
// The payload ciphertext is unchanged. It returns the envelope as-is when it already uses the current key.
func (k *Keyring) Rewrap(env Envelope, aad []byte) (Envelope, error) {
	if env.KeyVersion == k.current {
		return env, nil
	}
	dek, err := k.unwrapDEK(env, aad)
	if err != nil {
		return Envelope{}, err
	}
	defer wipe(dek)
	encryptedDEK, dekNonce, err := seal(k.keys[k.current], dek, dekAAD(k.current, aad))
	if err != nil {
		return Envelope{}, err
	}
	env.EncryptedDEK = encryptedDEK
	env.DEKNonce = dekNonce
	env.KeyVersion = k.current
	return env, nil
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// DecodeKey decodes a base64 (standard or URL, padded or not) 32 bytes key
func DecodeKey(encoded string) ([]byte, error) {
	encoded = strings.TrimSpace(encoded)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if key, err := enc.DecodeString(encoded); err == nil {
			if len(key) != KeySize {
				return nil, ErrInvalidKey
			}
			return key, nil
		}
	}
	return nil, ErrInvalidKey
}

// ParsePreviousKeys parses "version:base64key" pairs separated by commas (retired master keys kept for rotation)
func ParsePreviousKeys(value string) (map[int][]byte, error) {
	keys := map[int][]byte{}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		versionStr, encoded, ok := strings.Cut(part, ":")
		if !ok {
			return nil, errors.New("crypto: previous keys must be formatted as version:base64key")
		}
		version, err := strconv.Atoi(strings.TrimSpace(versionStr))
		if err != nil || version < 1 {
			return nil, errors.New("crypto: invalid previous key version")
		}
		key, err := DecodeKey(encoded)
		if err != nil {
			return nil, fmt.Errorf("%w (version %d)", err, version)
		}
		keys[version] = key
	}
	return keys, nil
}
