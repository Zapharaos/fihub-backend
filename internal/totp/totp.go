// Package totp implements time-based one-time passwords (RFC 6238, built on HOTP / RFC 4226).
//
// The parameters are the ones every mainstream authenticator app supports (Google Authenticator,
// Microsoft Authenticator, Aegis, 1Password, ...): HMAC-SHA1, 6 digits, 30 seconds period.
// Everything is computed locally: no third-party service is involved.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // HMAC-SHA1 is the RFC 6238 default and the only algorithm every authenticator app supports
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	// Digits is the length of a code
	Digits = 6
	// Period is the validity window of a code
	Period = 30 * time.Second
	// Skew is the number of periods accepted before and after the current one (clock drift tolerance)
	Skew = 1
	// SecretSize is the size of a generated secret (160 bits, as recommended by RFC 4226)
	SecretSize = 20
	// Algorithm is the HMAC algorithm advertised in the otpauth URI
	Algorithm = "SHA1"
)

// ErrInvalidSecret is returned when a secret is not valid base32
var ErrInvalidSecret = errors.New("totp: invalid secret")

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateSecret returns a new random secret, base32 encoded without padding (the format authenticator apps expect)
func GenerateSecret() (string, error) {
	secret := make([]byte, SecretSize)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return b32.EncodeToString(secret), nil
}

// decodeSecret accepts a base32 secret, case insensitive, with or without spaces and padding
func decodeSecret(secret string) ([]byte, error) {
	cleaned := strings.ToUpper(strings.ReplaceAll(strings.TrimRight(secret, "="), " ", ""))
	key, err := b32.DecodeString(cleaned)
	if err != nil || len(key) == 0 {
		return nil, ErrInvalidSecret
	}
	return key, nil
}

// Step returns the time step (counter) of t
func Step(t time.Time) int64 {
	return t.Unix() / int64(Period/time.Second)
}

// hotp computes the RFC 4226 code of a counter
func hotp(key []byte, counter int64) string {
	msg := make([]byte, 8)
	binary.BigEndian.PutUint64(msg, uint64(counter))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg)
	sum := mac.Sum(nil)

	// Dynamic truncation
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff

	mod := uint32(1)
	for i := 0; i < Digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", Digits, value%mod)
}

// CodeAt returns the code of a secret at a given time
func CodeAt(secret string, t time.Time) (string, error) {
	key, err := decodeSecret(secret)
	if err != nil {
		return "", err
	}
	return hotp(key, Step(t)), nil
}

// NormalizeCode removes the separators users commonly type ("123 456", "123-456")
func NormalizeCode(code string) string {
	return strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code))
}

// Validate checks a code against a secret at time t, within the allowed skew.
// It returns the matched time step so that the caller can reject its reuse (replay protection):
// a code is only accepted when its step is strictly greater than lastUsedStep.
func Validate(secret, code string, t time.Time, lastUsedStep int64) (int64, bool) {
	code = NormalizeCode(code)
	if len(code) != Digits {
		return 0, false
	}
	key, err := decodeSecret(secret)
	if err != nil {
		return 0, false
	}

	current := Step(t)
	matched, ok := int64(0), false
	// Every candidate is compared (constant time) to avoid leaking which window matched
	for delta := int64(-Skew); delta <= Skew; delta++ {
		step := current + delta
		if subtle.ConstantTimeCompare([]byte(hotp(key, step)), []byte(code)) == 1 && step > lastUsedStep && !ok {
			matched, ok = step, true
		}
	}
	return matched, ok
}

// URI builds the otpauth:// URI encoded in the QR code
// (https://github.com/google/google-authenticator/wiki/Key-Uri-Format)
func URI(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	values := url.Values{}
	values.Set("secret", secret)
	values.Set("issuer", issuer)
	values.Set("algorithm", Algorithm)
	values.Set("digits", fmt.Sprint(Digits))
	values.Set("period", fmt.Sprint(int(Period/time.Second)))
	return "otpauth://totp/" + label + "?" + values.Encode()
}

// QRCodeDataURI renders an otpauth URI as a PNG QR code, returned as a data: URI ready for an <img> tag.
// The image is generated in process: the secret never leaves the server to a QR code service.
func QRCodeDataURI(uri string) (string, error) {
	png, err := qrcode.Encode(uri, qrcode.Medium, 256)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}
