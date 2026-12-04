package utils

import (
	"crypto/rand"
	"math/big"
)

const (
	digitsCharset = "0123456789"
	charset       = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ" + digitsCharset
)

// RandStringWithCharset generates a cryptographically secure random string with a specific charset.
// It panics if the system's secure random source fails, as continuing would be unsafe.
func RandStringWithCharset(length int, charset string) string {
	b := make([]byte, length)
	max := big.NewInt(int64(len(charset)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic("crypto/rand failure: " + err.Error())
		}
		b[i] = charset[n.Int64()]
	}
	return string(b)
}

// RandString generate a random string with the default charset ([A-Za-z0-9])
func RandString(length int) string {
	return RandStringWithCharset(length, charset)
}

// RandDigitString generate a random string with the default digits charset ([0-9])
func RandDigitString(length int) string {
	return RandStringWithCharset(length, digitsCharset)
}
